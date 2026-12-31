package tunnel

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

// ---------------------------------------------------------------------------
// Fake TUN device wired to a peer gVisor stack (no kernel TUN required)
// ---------------------------------------------------------------------------

type pipeDevice struct {
	inCh     chan []byte
	closed   chan struct{}
	closeOne sync.Once
	peerLink *channel.Endpoint
}

func newPipeDevice(peerLink *channel.Endpoint) *pipeDevice {
	return &pipeDevice{
		inCh:     make(chan []byte, 1024),
		closed:   make(chan struct{}),
		peerLink: peerLink,
	}
}

func (d *pipeDevice) ReadPacket(buf []byte) (int, error) {
	select {
	case pkt := <-d.inCh:
		return copy(buf, pkt), nil
	case <-d.closed:
		return 0, io.EOF
	}
}

func (d *pipeDevice) WritePacket(pkt []byte) (int, error) {
	data := append([]byte(nil), pkt...)
	var proto tcpip.NetworkProtocolNumber
	switch pkt[0] >> 4 {
	case 4:
		proto = header.IPv4ProtocolNumber
	case 6:
		proto = header.IPv6ProtocolNumber
	default:
		return len(pkt), nil
	}
	pb := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
	d.peerLink.InjectInbound(proto, pb)
	return len(pkt), nil
}

func (d *pipeDevice) Close() error {
	d.closeOne.Do(func() { close(d.closed) })
	return nil
}

func (d *pipeDevice) push(pkt []byte) {
	select {
	case d.inCh <- pkt:
	case <-d.closed:
	}
}

type testPeer struct {
	stack  *stack.Stack
	link   *channel.Endpoint
	device *pipeDevice
	cancel context.CancelFunc
}

func newTestPeer(t *testing.T) *testPeer {
	t.Helper()
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(1024, 1500, "")
	if err := s.CreateNIC(1, link); err != nil {
		t.Fatalf("peer CreateNIC: %s", err)
	}
	if err := s.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom4([4]byte{10, 0, 0, 1}),
			PrefixLen: 24,
		},
	}, stack.AddressProperties{}); err != nil {
		t.Fatalf("peer IPv4 address: %s", err)
	}
	if err := s.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol: ipv6.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom16([16]byte{0xfd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2}),
			PrefixLen: 64,
		},
	}, stack.AddressProperties{}); err != nil {
		t.Fatalf("peer IPv6 address: %s", err)
	}
	s.SetRouteTable([]tcpip.Route{
		{Destination: header.IPv4EmptySubnet, NIC: 1},
		{Destination: header.IPv6EmptySubnet, NIC: 1},
	})

	dev := newPipeDevice(link)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			view := pkt.ToView()
			data := append([]byte(nil), view.AsSlice()...)
			view.Release()
			pkt.DecRef()
			dev.push(data)
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = dev.Close()
		link.Close()
		<-done
		s.Close()
		s.Wait()
	})
	return &testPeer{stack: s, link: link, device: dev, cancel: cancel}
}

func dialPeerTCP(t *testing.T, peer *testPeer, dst string) *gonet.TCPConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(dst)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", dst, err)
	}
	port, _ := strconv.Atoi(portStr)
	ip := net.ParseIP(host)
	if ip == nil {
		t.Fatalf("bad IP in %q", dst)
	}
	proto := ipv4.ProtocolNumber
	addr := tcpip.AddrFromSlice(ip.To4())
	if ip.To4() == nil {
		proto = ipv6.ProtocolNumber
		addr = tcpip.AddrFrom16Slice(ip.To16())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := gonet.DialContextTCP(ctx, peer.stack, tcpip.FullAddress{NIC: 1, Addr: addr, Port: uint16(port)}, proto)
	if err != nil {
		t.Fatalf("peer dial %s: %v", dst, err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func dialPeerUDP(t *testing.T, peer *testPeer, dst string) *gonet.UDPConn {
	t.Helper()
	host, portStr, err := net.SplitHostPort(dst)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", dst, err)
	}
	port, _ := strconv.Atoi(portStr)
	ip := net.ParseIP(host)
	if ip == nil {
		t.Fatalf("bad IP in %q", dst)
	}
	proto := ipv4.ProtocolNumber
	addr := tcpip.AddrFromSlice(ip.To4())
	if ip.To4() == nil {
		proto = ipv6.ProtocolNumber
		addr = tcpip.AddrFrom16Slice(ip.To16())
	}
	conn, err := gonet.DialUDP(peer.stack, nil, &tcpip.FullAddress{NIC: 1, Addr: addr, Port: uint16(port)}, proto)
	if err != nil {
		t.Fatalf("peer dial udp %s: %v", dst, err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// ---------------------------------------------------------------------------
// DoH test server (RFC 8484 wire POST; the legacy JSON GET branch always
// answers 405 in v0.5.8 and must never be used)
// ---------------------------------------------------------------------------

type dohTestServer struct {
	server     *httptest.Server
	wireCalls  atomic.Int64
	jsonCalls  atomic.Int64
	lastQTypes sync.Map
}

func buildDNSQuery(id uint16, name string, qtype uint16) []byte {
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[0:2], id)
	binary.BigEndian.PutUint16(msg[2:4], 0x0100) // RD
	binary.BigEndian.PutUint16(msg[4:6], 1)
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[0:2], qtype)
	binary.BigEndian.PutUint16(tail[2:4], 1)
	return append(msg, tail[:]...)
}

func parseQuestionForTest(query []byte) (string, uint16, int) {
	pos := 12
	var labels []string
	for pos < len(query) && query[pos] != 0 {
		l := int(query[pos])
		pos++
		if pos+l > len(query) {
			break
		}
		labels = append(labels, string(query[pos:pos+l]))
		pos += l
	}
	pos++
	qtype := binary.BigEndian.Uint16(query[pos : pos+2])
	return strings.Join(labels, "."), qtype, pos + 4
}

func makeDNSResponse(query []byte, ttl uint32) []byte {
	name, qtype, qend := parseQuestionForTest(query)
	resp := make([]byte, qend)
	copy(resp, query[:qend])
	resp[2] = 0x81
	resp[3] = 0x80
	binary.BigEndian.PutUint16(resp[6:8], 1)
	if name == "big.example" {
		binary.BigEndian.PutUint16(resp[6:8], 100)
		for i := 0; i < 100; i++ {
			resp = append(resp, 0xC0, 0x0C)
			var rr [10]byte
			binary.BigEndian.PutUint16(rr[0:2], 1)
			binary.BigEndian.PutUint16(rr[2:4], 1)
			binary.BigEndian.PutUint32(rr[4:8], ttl)
			binary.BigEndian.PutUint16(rr[8:10], 4)
			resp = append(resp, rr[:]...)
			resp = append(resp, 93, 184, 216, byte(i+1))
		}
		return resp
	}
	resp = append(resp, 0xC0, 0x0C) // pointer to question name
	var rr [10]byte
	binary.BigEndian.PutUint16(rr[0:2], qtype)
	binary.BigEndian.PutUint16(rr[2:4], 1)
	binary.BigEndian.PutUint32(rr[4:8], ttl)
	if qtype == 28 { // AAAA
		binary.BigEndian.PutUint16(rr[8:10], 16)
		resp = append(resp, rr[:]...)
		resp = append(resp, 0x26, 0x06, 0x28, 0x00, 0x02, 0x20, 0x00, 0x01, 0, 0, 0, 0, 0, 0, 0, 1)
		return resp
	}
	binary.BigEndian.PutUint16(rr[8:10], 4)
	resp = append(resp, rr[:]...)
	resp = append(resp, 93, 184, 216, 34)
	return resp
}

// waitForPrewarm waits until the engine's background DoH prewarm has issued
// its single probe query (a wire POST in v0.5.8) and returns the current wire
// call count.
func waitForPrewarm(t *testing.T, doh *dohTestServer) int64 {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if calls := doh.wireCalls.Load(); calls > 0 {
			// Give any in-flight duplicate probe a moment to settle.
			time.Sleep(20 * time.Millisecond)
			return doh.wireCalls.Load()
		}
		if time.Now().After(deadline) {
			t.Fatal("DoH prewarm did not issue a wire query within 2s")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func newDoHTestServer(t *testing.T) *dohTestServer {
	t.Helper()
	d := &dohTestServer{}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			d.jsonCalls.Add(1)
			name := r.URL.Query().Get("name")
			qtype := r.URL.Query().Get("type")
			d.lastQTypes.Store(name+"/"+qtype, true)
			w.Header().Set("Content-Type", "application/dns-json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Status": 0,
				"Answer": []map[string]any{{
					"name": name,
					"type": 65,
					"TTL":  60,
					"Data": `1 . alpn="h2" ech="AEn+"`,
				}},
			})
			return
		}
		d.wireCalls.Add(1)
		if ct := r.Header.Get("Content-Type"); ct != "application/dns-message" {
			http.Error(w, "bad content type", http.StatusUnsupportedMediaType)
			return
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		name, qtype, _ := parseQuestionForTest(query)
		d.lastQTypes.Store(name+"/"+strconv.Itoa(int(qtype)), true)
		ttl := uint32(60)
		if qtype == 65 {
			// Return a small HTTPS record so ECH checks are not exercised here.
			ttl = 60
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(makeDNSResponse(query, ttl))
	}))
	t.Cleanup(d.server.Close)
	return d
}

// ---------------------------------------------------------------------------
// Engine test helpers
// ---------------------------------------------------------------------------

func startTestEngine(t *testing.T, cfg Config, dohURL string, prepare func(*Engine)) (*Engine, *testPeer, *dohTestServer) {
	t.Helper()
	doh := newDoHTestServer(t)
	if dohURL == "" {
		dohURL = doh.server.URL
	}
	cfg.DoHURL = dohURL
	// Tests use an explicit fake DoH server, so disable real-time DNS switching.
	cfg.AutoDNS = false
	engine, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if prepare != nil {
		prepare(engine)
	}
	peer := newTestPeer(t)
	if err := engine.Start(peer.device); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = engine.Stop() })
	return engine, peer, doh
}

func startTCPEchoServer(t *testing.T) (string, func() int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	var received atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 64*1024)
				for {
					n, err := c.Read(buf)
					if n > 0 {
						received.Add(int64(n))
						if _, werr := c.Write(buf[:n]); werr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return ln.Addr().String(), received.Load
}

func startUDPEchoServer(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	go func() {
		buf := make([]byte, 65535)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	t.Cleanup(func() { _ = conn.Close() })
	return conn.LocalAddr().String()
}

// buildClientHello builds a minimal TLS ClientHello record with SNI host.
func buildClientHello(host string) []byte {
	var body []byte
	body = append(body, 0x03, 0x03) // legacy version TLS 1.2
	body = append(body, make([]byte, 32)...)
	body = append(body, 0) // session id
	body = append(body, 0, 2, 0x13, 0x01)
	body = append(body, 1, 0) // compression methods

	var sni []byte
	sni = append(sni, 0, 0) // server_name list length placeholder
	sni = append(sni, 0)    // name type host_name
	sni = append(sni, byte(len(host)>>8), byte(len(host)))
	sni = append(sni, host...)
	binary.BigEndian.PutUint16(sni[0:2], uint16(len(sni)-2))

	var ext []byte
	ext = append(ext, 0, 0) // server_name extension type
	ext = append(ext, byte(len(sni)>>8), byte(len(sni)))
	ext = append(ext, sni...)

	var exts []byte
	exts = append(exts, byte(len(ext)>>8), byte(len(ext)))
	exts = append(exts, ext...)
	body = append(body, exts...)

	var hs []byte
	hs = append(hs, 0x01) // ClientHello
	hs = append(hs, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	hs = append(hs, body...)

	record := make([]byte, 5, 5+len(hs))
	record[0] = 0x16
	record[1] = 0x03
	record[2] = 0x01
	binary.BigEndian.PutUint16(record[3:5], uint16(len(hs)))
	return append(record, hs...)
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestUDPDNSInterceptAndCache(t *testing.T) {
	engine, peer, doh := startTestEngine(t, DefaultConfig(), "", nil)
	conn := dialPeerUDP(t, peer, "10.0.0.2:53")

	prewarmed := waitForPrewarm(t, doh)
	q1 := buildDNSQuery(0x1234, "example.com", 1)
	if _, err := conn.Write(q1); err != nil {
		t.Fatalf("write DNS query: %v", err)
	}
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read DNS response: %v", err)
	}
	resp := buf[:n]
	if len(resp) < 12+4+16 {
		t.Fatalf("short DNS response (%d bytes)", len(resp))
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x1234 {
		t.Errorf("transaction ID = %#x, want 0x1234", binary.BigEndian.Uint16(resp[0:2]))
	}
	if resp[2]&0x80 == 0 {
		t.Errorf("QR bit is not set in response flags %#x", resp[2])
	}
	if got := binary.BigEndian.Uint16(resp[6:8]); got != 1 {
		t.Errorf("ANCOUNT = %d, want 1", got)
	}
	if !bytes.HasSuffix(resp, []byte{93, 184, 216, 34}) {
		t.Errorf("answer does not carry expected A record: %v", resp)
	}

	// Same question with a different transaction ID must be answered from the
	// in-memory TTL cache without another DoH request.
	q2 := buildDNSQuery(0x5678, "example.com", 1)
	if _, err := conn.Write(q2); err != nil {
		t.Fatalf("write second DNS query: %v", err)
	}
	n, err = conn.Read(buf)
	if err != nil {
		t.Fatalf("read second DNS response: %v", err)
	}
	if binary.BigEndian.Uint16(buf[0:2]) != 0x5678 {
		t.Errorf("cached response ID = %#x, want 0x5678", binary.BigEndian.Uint16(buf[0:2]))
	}
	if calls := doh.wireCalls.Load(); calls != prewarmed+1 {
		t.Errorf("DoH wire calls = %d, want %d (one query; the second question should hit cache)", calls, prewarmed+1)
	}
	st := engine.Stats()
	if st.DNSQueries != 2 {
		t.Errorf("Stats.DNSQueries = %d, want 2", st.DNSQueries)
	}
}

func TestUDPDNSTruncatesOversizedAnswer(t *testing.T) {
	_, peer, _ := startTestEngine(t, DefaultConfig(), "", nil)
	conn := dialPeerUDP(t, peer, "10.0.0.2:53")
	q := buildDNSQuery(0x4242, "big.example", 1)
	if _, err := conn.Write(q); err != nil {
		t.Fatalf("write DNS query: %v", err)
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read DNS response: %v", err)
	}
	resp := buf[:n]
	if len(resp) > MaxDNSResponseSize {
		t.Errorf("response size = %d, want <= %d", len(resp), MaxDNSResponseSize)
	}
	if resp[2]&0x02 == 0 {
		t.Errorf("TC bit not set on truncated response (flags %#x)", resp[2])
	}
	if got := binary.BigEndian.Uint16(resp[6:8]); got != 0 {
		t.Errorf("truncated ANCOUNT = %d, want 0", got)
	}
}

func TestTCPForwardEchoAndModeDoH(t *testing.T) {
	echoAddr, _ := startTCPEchoServer(t)
	var targets []string
	var mu sync.Mutex
	engine, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			targets = append(targets, address)
			mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "198.51.100.10:443")
	if _, err := conn.Write([]byte("hello-tcp")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 9)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != "hello-tcp" {
		t.Errorf("echo = %q, want %q", string(buf), "hello-tcp")
	}
	mu.Lock()
	gotTargets := append([]string(nil), targets...)
	mu.Unlock()
	if len(gotTargets) == 0 || gotTargets[0] != "198.51.100.10:443" {
		t.Errorf("upstream dial targets = %v, want [198.51.100.10:443]", gotTargets)
	}
	if st := engine.Stats(); st.TCPFlows < 1 {
		t.Errorf("Stats.TCPFlows = %d, want >= 1", st.TCPFlows)
	}
}

func TestTCPIPv6Forwarding(t *testing.T) {
	echoAddr, _ := startTCPEchoServer(t)
	var mu sync.Mutex
	var targets []string
	_, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			targets = append(targets, address)
			mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "[2001:db8::10]:443")
	if _, err := conn.Write([]byte("v6")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != "v6" {
		t.Errorf("echo = %q, want %q", string(buf), "v6")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(targets) == 0 || targets[0] != "[2001:db8::10]:443" {
		t.Errorf("upstream dial targets = %v, want [[2001:db8::10]:443]", targets)
	}
}

func TestTCPSplitModeDeliversClientHelloIntact(t *testing.T) {
	hello := buildClientHello("example.com")
	echoAddr, _ := startTCPEchoServer(t)
	cfg := DefaultConfig()
	cfg.Mode = core.ModeSplit
	cfg.SplitSize = 2
	cfg.SplitDelay = time.Millisecond
	_, peer, _ := startTestEngine(t, cfg, "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "198.51.100.10:443")
	if _, err := conn.Write(hello); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	echoed := make([]byte, len(hello))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatalf("read echoed hello: %v", err)
	}
	if !bytes.Equal(echoed, hello) {
		t.Errorf("split mode altered ClientHello bytes")
	}
}

func TestTCPECHModeChecksHTTPSRecord(t *testing.T) {
	hello := buildClientHello("example.com")
	echoAddr, _ := startTCPEchoServer(t)
	cfg := DefaultConfig()
	cfg.Mode = core.ModeECH
	_, peer, doh := startTestEngine(t, cfg, "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "198.51.100.10:443")
	if _, err := conn.Write(hello); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	echoed := make([]byte, len(hello))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatalf("read echoed hello: %v", err)
	}
	if !bytes.Equal(echoed, hello) {
		t.Errorf("ECH mode altered ClientHello bytes")
	}
	if doh.wireCalls.Load() < 1 {
		t.Errorf("ECH mode did not query HTTPS/SVCB records through the RFC 8484 wire DoH resolver")
	}
	if _, ok := doh.lastQTypes.Load("example.com/65"); !ok {
		t.Errorf("ECH check did not request type 65 (HTTPS) for example.com")
	}
}

func TestDNSOverTCPUsesDoH(t *testing.T) {
	_, peer, doh := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			t.Errorf("DNS over TCP must not dial upstream %s", address)
			return nil, fmt.Errorf("unexpected dial")
		}
	})
	conn := dialPeerTCP(t, peer, "198.51.100.10:53")
	query := buildDNSQuery(0x7777, "tcp.example", 1)
	msg := make([]byte, 2+len(query))
	binary.BigEndian.PutUint16(msg[:2], uint16(len(query)))
	copy(msg[2:], query)
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("write TCP DNS query: %v", err)
	}
	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		t.Fatalf("read length prefix: %v", err)
	}
	resp := make([]byte, int(binary.BigEndian.Uint16(lenBuf[:])))
	if _, err := io.ReadFull(conn, resp); err != nil {
		t.Fatalf("read DNS response: %v", err)
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x7777 {
		t.Errorf("TCP DNS response ID = %#x, want 0x7777", binary.BigEndian.Uint16(resp[0:2]))
	}
	if doh.wireCalls.Load() < 1 {
		t.Errorf("TCP DNS did not use DoH wire endpoint")
	}
}

func TestUDPForwardEchoAndIdleCleanup(t *testing.T) {
	echoAddr := startUDPEchoServer(t)
	cfg := DefaultConfig()
	cfg.UDPIdleTimeout = 200 * time.Millisecond
	var mu sync.Mutex
	var targets []string
	engine, peer, _ := startTestEngine(t, cfg, "", func(e *Engine) {
		e.udpDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			targets = append(targets, address)
			mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerUDP(t, peer, "198.51.100.20:5353")
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("ping-udp")); err != nil {
		t.Fatalf("write UDP: %v", err)
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read UDP echo: %v", err)
	}
	if string(buf[:n]) != "ping-udp" {
		t.Errorf("UDP echo = %q, want %q", string(buf[:n]), "ping-udp")
	}
	mu.Lock()
	gotTargets := append([]string(nil), targets...)
	mu.Unlock()
	if len(gotTargets) == 0 || gotTargets[0] != "198.51.100.20:5353" {
		t.Errorf("UDP dial targets = %v, want [198.51.100.20:5353]", gotTargets)
	}
	if st := engine.Stats(); st.UDPFlows < 1 {
		t.Errorf("Stats.UDPFlows = %d, want >= 1", st.UDPFlows)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		engine.mu.Lock()
		open := len(engine.closers)
		engine.mu.Unlock()
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("idle UDP flow was not cleaned up (%d closers still open)", open)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestUDPIPv6Forwarding(t *testing.T) {
	echoAddr := startUDPEchoServer(t)
	_, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.udpDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})
	conn := dialPeerUDP(t, peer, "[2001:db8::20]:5353")
	if _, err := conn.Write([]byte("v6udp")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 32)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf[:n]) != "v6udp" {
		t.Errorf("echo = %q, want %q", string(buf[:n]), "v6udp")
	}
}

func TestStopIsIdempotentAndClosesSocket(t *testing.T) {
	engine, _, _ := startTestEngine(t, DefaultConfig(), "", nil)
	if err := engine.Stop(); err != nil {
		t.Fatalf("first Stop: %v", err)
	}
	if err := engine.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if engine.Stats().DNSQueries != 0 {
		t.Errorf("unexpected DNS counter after idle engine: %+v", engine.Stats())
	}
}

func TestBuildUDPDNSPacketChecksumAndParse(t *testing.T) {
	query := buildDNSQuery(0x1111, "example.com", 1)
	orig := udpDNSPacket{
		ipVersion: 4,
		srcIP:     net.IPv4(10, 0, 0, 1).To4(),
		dstIP:     net.IPv4(10, 0, 0, 2).To4(),
		srcPort:   50000,
		dstPort:   53,
		payload:   query,
	}
	resp := buildUDPDNSPacket(orig, query)
	if len(resp) != 20+8+len(query) {
		t.Fatalf("packet length = %d, want %d", len(resp), 28+len(query))
	}
	if net.IP(resp[12:16]).String() != "10.0.0.2" || net.IP(resp[16:20]).String() != "10.0.0.1" {
		t.Errorf("addresses were not swapped: src=%s dst=%s", net.IP(resp[12:16]), net.IP(resp[16:20]))
	}
	if got := checksum16(resp[:20]); got != 0 {
		t.Errorf("IPv4 header checksum verification = %#x, want 0", got)
	}
	// Verify the UDP checksum over the pseudo header.
	udp := resp[20:]
	var pseudo [12]byte
	copy(pseudo[0:4], resp[12:16])
	copy(pseudo[4:8], resp[16:20])
	pseudo[9] = 17
	binary.BigEndian.PutUint16(pseudo[10:12], uint16(len(udp)))
	sum := checksumAdd(0, pseudo[:])
	sum = checksumAdd(sum, udp)
	if got := checksumFinish(sum); got != 0 {
		t.Errorf("UDP checksum verification = %#x, want 0", got)
	}

	// Inbound parse must recognize a DNS query and reject non-53 traffic.
	in := make([]byte, 20+8+len(query))
	in[0] = 0x45
	binary.BigEndian.PutUint16(in[2:4], uint16(len(in)))
	in[8] = 64
	in[9] = 17
	copy(in[12:16], orig.srcIP)
	copy(in[16:20], orig.dstIP)
	binary.BigEndian.PutUint16(in[20:22], orig.srcPort)
	binary.BigEndian.PutUint16(in[22:24], orig.dstPort)
	binary.BigEndian.PutUint16(in[24:26], uint16(8+len(query)))
	copy(in[28:], query)
	parsed, ok := parseUDPDNSPacket(in)
	if !ok {
		t.Fatal("parseUDPDNSPacket rejected a valid DNS query")
	}
	if parsed.srcPort != 50000 || parsed.dstPort != 53 || !bytes.Equal(parsed.payload, query) {
		t.Errorf("unexpected parsed packet: %+v", parsed)
	}
	binary.BigEndian.PutUint16(in[22:24], 443)
	if _, ok := parseUDPDNSPacket(in); ok {
		t.Error("parseUDPDNSPacket accepted non-53 UDP traffic")
	}
}

func TestConfigValidation(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	bad := cfg
	bad.Mode = "vpn"
	if err := bad.Validate(); err == nil {
		t.Error("expected invalid mode error")
	}
	bad = cfg
	bad.DoHURL = "ftp://example.com"
	if err := bad.Validate(); err == nil {
		t.Error("expected invalid DoH URL error")
	}
	bad = cfg
	bad.DNSAddress = "fd00::1"
	if err := bad.Validate(); err == nil {
		t.Error("expected invalid IPv6 tunnel DNS address error")
	}
	bad = cfg
	bad.MTU = 100
	if err := bad.Validate(); err == nil {
		t.Error("expected invalid MTU error")
	}
}
