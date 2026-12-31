package core

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"time"
)

const tlsRecordTypeHandshake = 0x16

// SplitOptions controls how a TLS ClientHello is divided across TCP writes.
type SplitOptions struct {
	// Segments is the number of TCP write segments for the ClientHello.
	// 2 is the standard two-segment split; values above 2 split the
	// ClientHello into finer, evenly sized pieces.
	Segments int
	// Delay is waited between consecutive segment writes.
	Delay time.Duration
	// Randomize varies the cut points, the chunk count and the inter-chunk
	// timing slightly on every connection so each TLS ClientHello gets a
	// different split pattern. When false the split is fully deterministic.
	Randomize bool
}

func (o SplitOptions) normalized() SplitOptions {
	if o.Segments < MinSplitSize {
		o.Segments = DefaultSplitSize
	}
	if o.Segments > MaxSplitSize {
		o.Segments = MaxSplitSize
	}
	if o.Delay < 0 {
		o.Delay = 0
	}
	return o
}

// SplitHello divides a ClientHello record into chunks intended for separate
// TCP writes. With two segments the cut lands inside the SNI host name (when
// present) so neither segment carries the complete host name. With more
// segments the record is divided into evenly sized pieces.
func SplitHello(hello []byte, segments int) [][]byte {
	n := len(hello)
	if n == 0 {
		return nil
	}
	if segments < MinSplitSize {
		segments = DefaultSplitSize
	}
	if segments > MaxSplitSize {
		segments = MaxSplitSize
	}
	if segments > n {
		segments = n
	}
	if segments <= 1 {
		return [][]byte{hello}
	}

	points := make([]int, 0, segments-1)
	if segments == 2 {
		cut := sniSplitPoint(hello)
		if cut <= 0 || cut >= n {
			cut = n / 2
		}
		points = append(points, cut)
	} else {
		for i := 1; i < segments; i++ {
			cut := n * i / segments
			if cut <= 0 || cut >= n {
				continue
			}
			if len(points) > 0 && cut <= points[len(points)-1] {
				continue
			}
			points = append(points, cut)
		}
	}

	chunks := make([][]byte, 0, len(points)+1)
	prev := 0
	for _, cut := range points {
		chunks = append(chunks, hello[prev:cut])
		prev = cut
	}
	chunks = append(chunks, hello[prev:])
	return chunks
}

// SplitHelloWithOptions returns the chunks for hello together with the wait
// before each chunk after the first. With opts.Randomize it delegates to
// SplitHelloRandomized; otherwise the split is the deterministic
// SplitHello(hello, opts.Segments) with opts.Delay between every chunk.
func SplitHelloWithOptions(hello []byte, opts SplitOptions) ([][]byte, []time.Duration) {
	opts = opts.normalized()
	if opts.Randomize {
		return SplitHelloRandomized(hello, opts)
	}
	chunks := SplitHello(hello, opts.Segments)
	if len(chunks) <= 1 {
		return chunks, nil
	}
	delays := make([]time.Duration, len(chunks)-1)
	for i := range delays {
		delays[i] = opts.Delay
	}
	return chunks, delays
}

// SplitHelloRandomized divides a TLS ClientHello with a per-connection random
// pattern: the first cut lands at a random position inside the SNI host name
// (or the middle third of the record when no SNI is present), the chunk count
// varies slightly around the configured split size (2-4 chunks for the default
// two-segment split) and each gap gets only a tiny sub-millisecond random
// jitter (0-249 µs, v0.5.8 — previously 0-2 ms) on top of opts.Delay, so the
// randomized split no longer adds milliseconds of delay per connection. Every
// chunk is a slice of the original record, so reassembling them reproduces
// hello byte for byte.
func SplitHelloRandomized(hello []byte, opts SplitOptions) ([][]byte, []time.Duration) {
	opts = opts.normalized()
	n := len(hello)
	if n == 0 {
		return nil, nil
	}
	base := opts.Segments
	count := base
	if base == 2 {
		count = 2 + rand.IntN(3) // 2, 3 or 4 chunks
	} else {
		count = base + rand.IntN(3) - 1 // base-1 .. base+1
	}
	if count < 2 {
		count = 2
	}
	if count > MaxSplitSize {
		count = MaxSplitSize
	}
	if count > n {
		count = n
	}
	if count <= 1 {
		return [][]byte{hello}, nil
	}
	cuts := randomSplitCuts(hello, count)
	if len(cuts) == 0 {
		return [][]byte{hello}, nil
	}
	chunks := make([][]byte, 0, len(cuts)+1)
	prev := 0
	for _, cut := range cuts {
		chunks = append(chunks, hello[prev:cut])
		prev = cut
	}
	chunks = append(chunks, hello[prev:])
	delays := make([]time.Duration, len(chunks)-1)
	for i := range delays {
		// v0.5.8: keep the timing slightly variable but cut the old 0-2 ms
		// extra jitter down to 0-249 µs so the randomized split does not add
		// milliseconds to every connection.
		delays[i] = opts.Delay + time.Duration(rand.IntN(250))*time.Microsecond
	}
	return chunks, delays
}

// randomSplitCuts picks count-1 ascending cut offsets strictly inside
// (0, len(hello)) so every resulting chunk is non-empty.
func randomSplitCuts(hello []byte, count int) []int {
	n := len(hello)
	if count <= 1 || n < 2 {
		return nil
	}
	if count > n {
		count = n
	}
	cuts := make([]int, 0, count-1)

	first := 0
	if host, start, end, err := parseClientHelloSNI(hello); err == nil && host != "" && start >= 1 && end <= n && end-start >= 2 {
		lo, hi := start+1, end-1
		if hi >= lo {
			first = lo + rand.IntN(hi-lo+1)
		}
	}
	if first <= 0 || first >= n {
		lo := n / 3
		if lo < 1 {
			lo = 1
		}
		hi := 2 * n / 3
		if hi < lo {
			hi = lo
		}
		if hi >= n {
			hi = n - 1
		}
		first = lo + rand.IntN(hi-lo+1)
	}
	if first <= 0 || first >= n {
		return nil
	}
	cuts = append(cuts, first)

	// Remaining boundaries: spread over the rest of the record with a small
	// random jitter per step while leaving at least one byte for each
	// remaining chunk. Larger split sizes are still honored approximately.
	left := count - 1
	pos := first
	for left > 1 {
		remaining := n - pos
		avg := remaining / left
		if avg < 2 {
			break
		}
		jitter := avg / 4
		if jitter > 12 {
			jitter = 12
		}
		step := avg - jitter + rand.IntN(2*jitter+1)
		if step < 1 {
			step = 1
		}
		cut := pos + step
		maxCut := n - (left - 1)
		if cut > maxCut {
			cut = maxCut
		}
		if cut <= pos {
			break
		}
		if cut < n {
			cuts = append(cuts, cut)
		}
		pos = cut
		left--
	}
	return cuts
}

// WriteSplitHello writes hello to w as split chunks and waits the per-chunk
// delay between them. With opts.Randomize the layout and timing vary on every
// call; otherwise the deterministic SplitHello layout is used.
func WriteSplitHello(w io.Writer, hello []byte, opts SplitOptions) error {
	chunks, delays := SplitHelloWithOptions(hello, opts)
	for i, chunk := range chunks {
		if i > 0 {
			if d := delays[i-1]; d > 0 {
				time.Sleep(d)
			}
		}
		n, err := w.Write(chunk)
		if err != nil {
			return err
		}
		if n != len(chunk) {
			return io.ErrShortWrite
		}
	}
	return nil
}

func sniSplitPoint(hello []byte) int {
	host, start, end, err := parseClientHelloSNI(hello)
	if err != nil || host == "" || start <= 0 || end > len(hello) || start >= end {
		return len(hello) / 2
	}
	cut := start + (end-start)/2
	if cut <= start {
		cut = start + 1
	}
	if cut >= end {
		cut = end - 1
	}
	if cut <= 0 || cut >= len(hello) {
		return len(hello) / 2
	}
	return cut
}

// ParseClientHelloSNI extracts the SNI host name from a complete TLS
// ClientHello record.
func ParseClientHelloSNI(record []byte) (string, error) {
	host, _, _, err := parseClientHelloSNI(record)
	return host, err
}

// parseClientHelloSNI returns the SNI host name and its byte offsets inside
// record so callers can split exactly inside the host name.
func parseClientHelloSNI(record []byte) (host string, hostStart, hostEnd int, err error) {
	if len(record) < 5 {
		return "", 0, 0, errors.New("tls: record shorter than 5-byte header")
	}
	if record[0] != tlsRecordTypeHandshake {
		return "", 0, 0, fmt.Errorf("tls: not a handshake record (type 0x%02x)", record[0])
	}
	recLen := int(binary.BigEndian.Uint16(record[3:5]))
	if recLen == 0 || 5+recLen > len(record) {
		return "", 0, 0, fmt.Errorf("tls: incomplete handshake record (want %d bytes after header, have %d)", recLen, len(record)-5)
	}
	hs := record[5 : 5+recLen]
	if len(hs) < 4 {
		return "", 0, 0, errors.New("tls: handshake header truncated")
	}
	if hs[0] != 0x01 {
		return "", 0, 0, fmt.Errorf("tls: not a ClientHello (handshake type 0x%02x)", hs[0])
	}
	hsLen := int(hs[1])<<16 | int(hs[2])<<8 | int(hs[3])
	if hsLen > len(hs)-4 {
		return "", 0, 0, fmt.Errorf("tls: ClientHello truncated (%d bytes declared, %d available)", hsLen, len(hs)-4)
	}
	b := hs[4 : 4+hsLen]
	pos := 0

	// legacy_version (2 bytes) + random (32 bytes)
	if pos+2+32 > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated at random")
	}
	pos += 2 + 32

	// session_id
	if pos >= len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated at session id")
	}
	sidLen := int(b[pos])
	pos++
	if pos+sidLen > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated in session id")
	}
	pos += sidLen

	// cipher_suites
	if pos+2 > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated at cipher suites")
	}
	csLen := int(binary.BigEndian.Uint16(b[pos : pos+2]))
	pos += 2
	if pos+csLen > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated in cipher suites")
	}
	pos += csLen

	// compression_methods
	if pos >= len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated at compression methods")
	}
	cmLen := int(b[pos])
	pos++
	if pos+cmLen > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated in compression methods")
	}
	pos += cmLen

	if pos == len(b) {
		return "", 0, 0, errors.New("tls: ClientHello has no extensions")
	}
	if pos+2 > len(b) {
		return "", 0, 0, errors.New("tls: ClientHello truncated at extensions length")
	}
	extLen := int(binary.BigEndian.Uint16(b[pos : pos+2]))
	pos += 2
	extEnd := pos + extLen
	if extEnd > len(b) {
		extEnd = len(b)
	}

	for pos+4 <= extEnd {
		extType := binary.BigEndian.Uint16(b[pos : pos+2])
		extSize := int(binary.BigEndian.Uint16(b[pos+2 : pos+4]))
		pos += 4
		if pos+extSize > extEnd {
			break
		}
		if extType == 0x0000 { // server_name
			data := b[pos : pos+extSize]
			if len(data) < 2 {
				break
			}
			listLen := int(binary.BigEndian.Uint16(data[0:2]))
			limit := 2 + listLen
			if limit > len(data) {
				limit = len(data)
			}
			q := 2
			for q+3 <= limit {
				nameType := data[q]
				nameLen := int(binary.BigEndian.Uint16(data[q+1 : q+3]))
				q += 3
				if q+nameLen > limit {
					break
				}
				if nameType == 0x00 && nameLen > 0 {
					start := 9 + pos + q
					return string(data[q : q+nameLen]), start, start + nameLen, nil
				}
				q += nameLen
			}
		}
		pos += extSize
	}
	return "", 0, 0, errors.New("tls: SNI extension not found")
}

// SplitConn wraps a net.Conn and splits its first Write (normally the TLS
// ClientHello) into multiple TCP writes. Later writes pass through unchanged.
type SplitConn struct {
	net.Conn
	opts      SplitOptions
	mu        sync.Mutex
	splitDone bool
}

// NewSplitConn wraps conn so that the first Write is split according to opts.
func NewSplitConn(conn net.Conn, opts SplitOptions) *SplitConn {
	return &SplitConn{Conn: conn, opts: opts.normalized()}
}

// Write splits the first write into opts.Segments chunks and writes them one
// after another, waiting opts.Delay between chunks.
func (c *SplitConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.splitDone {
		return c.Conn.Write(p)
	}
	c.splitDone = true
	if len(p) == 0 {
		return 0, nil
	}
	chunks, delays := SplitHelloWithOptions(p, c.opts)
	total := 0
	for i, chunk := range chunks {
		if i > 0 {
			if d := delays[i-1]; d > 0 {
				time.Sleep(d)
			}
		}
		n, err := c.Conn.Write(chunk)
		total += n
		if err != nil {
			return total, err
		}
		if n != len(chunk) {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

// readFirstTLSRecord reads a single TLS handshake record from r. If the
// stream does not begin with a TLS handshake record it returns the bytes
// already consumed with isTLS false so the caller can forward them unchanged.
func readFirstTLSRecord(r io.Reader) (data []byte, isTLS bool, err error) {
	header := make([]byte, 5)
	n, err := io.ReadFull(r, header)
	if err != nil {
		return header[:n], false, err
	}
	if header[0] != tlsRecordTypeHandshake || header[1] != 0x03 {
		return header, false, nil
	}
	recLen := int(binary.BigEndian.Uint16(header[3:5]))
	if recLen == 0 || recLen > 16384+2048 {
		return header, false, nil
	}
	out := make([]byte, 5+recLen)
	copy(out, header)
	if _, err := io.ReadFull(r, out[5:]); err != nil {
		return out, true, err
	}
	return out, true, nil
}

// relaySplitTunnel relays bytes from client to upstream, splitting the first
// TLS ClientHello across multiple writes. The reverse direction is copied by
// the caller.
func relaySplitTunnel(client net.Conn, upstream net.Conn, opts SplitOptions) error {
	opts = opts.normalized()
	first, isTLS, err := readFirstTLSRecord(client)
	if len(first) > 0 {
		if isTLS {
			if werr := WriteSplitHello(upstream, first, opts); werr != nil {
				return werr
			}
		} else if _, werr := upstream.Write(first); werr != nil {
			return werr
		}
	}
	if err != nil {
		return err
	}
	_, err = copyBuffered(upstream, client)
	return err
}
