package core

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"sync/atomic"
)

// Built-in ad and tracker blocking.
//
// The domain list is a deduplicated snapshot of the ShadowWhisperer BlockLists
// Ads, Tracking, Malware and Scam lists (Unlicense / public domain,
// https://github.com/ShadowWhisperer/BlockLists). It is gzip-embedded so
// blocking works offline from the very first launch with no network delay.
// The matcher is NetMode's own MIT-licensed Go code with zero external
// dependencies: an exact map plus a parent-domain walk.

//go:embed data/blocklist.txt.gz
var embeddedBlocklistGZ []byte

// Ad blocking constants.
const (
	// AdBlockProbeDomain is a well-known advertising domain that the embedded
	// blocklist covers. The protection self-check probes it locally.
	AdBlockProbeDomain = "doubleclick.net"
	// AdBlockTTL is the TTL in seconds returned for blocked A/AAAA answers.
	AdBlockTTL = 60
	// AdBlockSinkIPv4 and AdBlockSinkIPv6 are the sinkhole addresses returned
	// for blocked A and AAAA queries.
	AdBlockSinkIPv4 = "0.0.0.0"
	AdBlockSinkIPv6 = "::"
)

var (
	blocklistOnce   sync.Once
	blocklistDomain map[string]struct{}
	blocklistErr    error
)

// loadBlocklist parses the embedded gzip blocklist once and shares the
// read-only domain set across every AdBlocker instance.
func loadBlocklist() (map[string]struct{}, error) {
	blocklistOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(embeddedBlocklistGZ))
		if err != nil {
			blocklistErr = err
			return
		}
		defer zr.Close()
		domains := make(map[string]struct{}, 200000)
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.ToLower(strings.TrimSpace(sc.Text()))
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			domains[line] = struct{}{}
		}
		if err := sc.Err(); err != nil {
			blocklistErr = err
			return
		}
		blocklistDomain = domains
	})
	return blocklistDomain, blocklistErr
}

// WarmBlocklist loads the embedded blocklist in the background. Callers use
// it right after construction so the first blocked lookup does not pay the
// decompression and parse cost. It never blocks.
func WarmBlocklist() {
	go func() {
		_, _ = loadBlocklist()
	}()
}

// BlocklistSize returns the number of domains in the loaded blocklist, or 0
// when the list could not be loaded.
func BlocklistSize() int {
	domains, err := loadBlocklist()
	if err != nil {
		return 0
	}
	return len(domains)
}

// BlocklistMatch reports whether host (or one of its parent domains) is in
// the embedded blocklist. It performs no network access, ignores any engine's
// on/off switch and does not touch a counter, so it is safe for a local
// self-check.
func BlocklistMatch(host string) bool {
	domains, err := loadBlocklist()
	if err != nil || len(domains) == 0 {
		return false
	}
	h := normalizeBlockHost(host)
	if h == "" || len(h) > 253 || net.ParseIP(h) != nil {
		return false
	}
	for {
		if _, ok := domains[h]; ok {
			return true
		}
		dot := strings.IndexByte(h, '.')
		if dot < 0 {
			return false
		}
		h = h[dot+1:]
		if !strings.Contains(h, ".") {
			return false
		}
	}
}

// ProbeBlocklist reports whether the embedded blocklist covers the given ad
// domain. It is a pure local lookup (no network traffic) used by the CLI's
// --adblock-probe self-check.
func ProbeBlocklist(host string) bool { return BlocklistMatch(host) }

// AdBlocker is a thread-safe domain matcher with an atomic on/off switch and
// a blocked counter. Each engine instance owns one so counters are per
// connection session; the domain set itself is shared read-only.
type AdBlocker struct {
	enabled atomic.Bool
	count   atomic.Uint64
}

// NewAdBlocker returns an ad blocker with the embedded ShadowWhisperer list
// and the given initial enabled state.
func NewAdBlocker(enabled bool) *AdBlocker {
	b := &AdBlocker{}
	b.enabled.Store(enabled)
	return b
}

// SetEnabled switches blocking on or off atomically.
func (b *AdBlocker) SetEnabled(enabled bool) {
	if b == nil {
		return
	}
	b.enabled.Store(enabled)
}

// Enabled reports whether blocking is on.
func (b *AdBlocker) Enabled() bool {
	if b == nil {
		return false
	}
	return b.enabled.Load()
}

// BlockedCount returns how many lookups or connections this blocker has
// blocked since it was created.
func (b *AdBlocker) BlockedCount() int64 {
	if b == nil {
		return 0
	}
	return int64(b.count.Load())
}

// ResetCount sets the blocked counter back to zero.
func (b *AdBlocker) ResetCount() {
	if b == nil {
		return
	}
	b.count.Store(0)
}

// normalizeBlockHost lowercases a host name and strips trailing dots and
// brackets.
func normalizeBlockHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.Trim(h, "[]")
	h = strings.TrimRight(h, ".")
	return h
}

// Match reports whether host or any of its parent domains is in the blocklist
// without touching the counter. Enabled state is still honored.
func (b *AdBlocker) Match(host string) bool {
	if b == nil || !b.enabled.Load() {
		return false
	}
	return BlocklistMatch(host)
}

// Probe reports whether the blocker would block host right now (enabled and
// covered by the embedded list) without changing the blocked counter.
func (b *AdBlocker) Probe(host string) bool { return b.Match(host) }

// ShouldBlock reports whether host is blocked and, when it is, increments the
// blocked counter.
func (b *AdBlocker) ShouldBlock(host string) bool {
	if !b.Match(host) {
		return false
	}
	b.count.Add(1)
	return true
}

// blockedJSONRecords returns the synthetic JSON DoH answer for a blocked
// name: 0.0.0.0 for A, :: for AAAA with a short 60 second TTL. Other record
// types get an empty NOERROR answer so the client stops waiting without
// retry storms.
func blockedJSONRecords(name string, qtype int) []DNSRecord {
	switch qtype {
	case TypeA:
		return []DNSRecord{{Name: name, Type: TypeA, TTL: AdBlockTTL, Data: AdBlockSinkIPv4}}
	case TypeAAAA:
		return []DNSRecord{{Name: name, Type: TypeAAAA, TTL: AdBlockTTL, Data: AdBlockSinkIPv6}}
	default:
		return []DNSRecord{}
	}
}

// DNSQuestionName returns the lower-cased first question name and type of a
// raw DNS query message.
func DNSQuestionName(query []byte) (string, int, bool) {
	key, _, ok := parseDNSQuestion(query)
	if !ok {
		return "", 0, false
	}
	return key.host, int(key.qtype), true
}

// BlockedDNSResponse builds a DNS wire response for a blocked query: an A
// answer with 0.0.0.0 or an AAAA answer with :: (TTL 60), or an empty NOERROR
// answer for any other type. The query's ID and RD bit are preserved.
func BlockedDNSResponse(query []byte) []byte {
	key, qEnd, ok := parseDNSQuestion(query)
	if !ok || qEnd > len(query) || qEnd < 12 {
		return nil
	}
	var rdata []byte
	var qtype, qclass uint16 = key.qtype, key.qclass
	if qclass == 0 {
		qclass = 1 // IN
	}
	switch qtype {
	case TypeA:
		rdata = []byte{0, 0, 0, 0}
	case TypeAAAA:
		rdata = make([]byte, 16)
	default:
		rdata = nil
	}
	answerCount := uint16(0)
	if rdata != nil {
		answerCount = 1
	}
	out := make([]byte, 0, 12+(qEnd-12)+16+len(rdata))
	out = append(out, query[:12]...)
	out[2] = 0x80 | (query[2] & 0x01) // QR=1, keep RD
	out[3] = 0x80                     // RA=1, rcode NOERROR
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], answerCount)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, query[12:qEnd]...)
	if rdata != nil {
		// Answer name: compression pointer to the question name at offset 12.
		out = append(out, 0xC0, 0x0C)
		var fixed [10]byte
		binary.BigEndian.PutUint16(fixed[0:2], qtype)
		binary.BigEndian.PutUint16(fixed[2:4], qclass)
		binary.BigEndian.PutUint32(fixed[4:8], AdBlockTTL)
		binary.BigEndian.PutUint16(fixed[8:10], uint16(len(rdata)))
		out = append(out, fixed[:]...)
		out = append(out, rdata...)
	}
	return out
}
