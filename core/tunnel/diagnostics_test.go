package tunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// When protect() refuses a socket, BestEffortProtect (used on Android, where
// the app is excluded from its own VPN) keeps the dial alive and records the
// rejection in the in-memory diagnostics.
func TestProtectRejectBestEffortKeepsDialing(t *testing.T) {
	echoAddr, _ := startTCPEchoServer(t)
	cfg := DefaultConfig()
	cfg.Protect = func(fd int) bool { return false }
	cfg.BestEffortProtect = true
	engine, peer, _ := startTestEngine(t, cfg, "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Control: core.ProtectControl(e.cfg.Protect)}
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "198.51.100.10:443")
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != "ping" {
		t.Errorf("echo = %q, want %q", string(buf), "ping")
	}

	if !waitForCondition(t, 2*time.Second, func() bool {
		st := engine.Stats()
		return st.ReadPackets > 0 && st.WritePackets > 0 && st.ProtectRejects > 0
	}) {
		t.Fatalf("diagnostic counters not updated: %+v", engine.Stats())
	}
	st := engine.Stats()
	if st.TCPDialErrors != 0 {
		t.Errorf("TCPDialErrors = %d, want 0 with best-effort protect", st.TCPDialErrors)
	}
	if !strings.Contains(st.LastError, "protect") {
		t.Errorf("LastError = %q, want a protect rejection note", st.LastError)
	}
	if st.TCPFlows < 1 || st.DNSQueries != 0 {
		t.Errorf("unexpected flow counters: %+v", st)
	}
}

// Without BestEffortProtect a refused protect() still aborts the dial, and
// the refusal and dial error are both visible in Stats.
func TestProtectRejectAbortsDialAndIsRecorded(t *testing.T) {
	echoAddr, _ := startTCPEchoServer(t)
	cfg := DefaultConfig()
	cfg.Protect = func(fd int) bool { return false }
	engine, peer, _ := startTestEngine(t, cfg, "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Control: core.ProtectControl(e.cfg.Protect)}
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	_ = dialPeerTCP(t, peer, "198.51.100.10:443")
	if !waitForCondition(t, 2*time.Second, func() bool {
		st := engine.Stats()
		// The background DoH prewarm also fails protect() and records its own
		// last_error, so wait for the TCP dial's own rejection message.
		return st.TCPDialErrors > 0 && strings.Contains(st.LastError, "protection was rejected")
	}) {
		t.Fatalf("TCPDialErrors was not recorded: %+v", engine.Stats())
	}
	st := engine.Stats()
	if st.ProtectRejects == 0 {
		t.Error("ProtectRejects = 0, want >= 1")
	}
	if !strings.Contains(st.LastError, "protection was rejected") {
		t.Errorf("LastError = %q, want the protect rejection error", st.LastError)
	}
	if st.ReadPackets == 0 {
		t.Error("ReadPackets = 0, want the SYN packet to be counted")
	}
}

// A refused upstream TCP dial is counted and preserved in last_error.
func TestTCPDialErrorIsRecorded(t *testing.T) {
	engine, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, "127.0.0.1:1")
		}
	})
	_ = dialPeerTCP(t, peer, "198.51.100.10:443")
	if !waitForCondition(t, 3*time.Second, func() bool {
		st := engine.Stats()
		return st.TCPDialErrors > 0 && st.LastError != ""
	}) {
		t.Fatalf("TCPDialErrors was not recorded: %+v", engine.Stats())
	}
	st := engine.Stats()
	if !strings.Contains(st.LastError, "tcp dial 198.51.100.10:443") {
		t.Errorf("LastError = %q, want the failed tcp dial address", st.LastError)
	}
	if st.ProtectRejects != 0 {
		t.Errorf("ProtectRejects = %d, want 0 without a protect callback", st.ProtectRejects)
	}
}

// A DNS-over-TLS probe sent to the tunnel's virtual DNS address must be
// rejected immediately with a TCP RST instead of being dialed upstream until
// i/o timeout (Android Private DNS evidence: "tcp dial 10.0.0.2:853: dial tcp
// 10.0.0.2:853: i/o timeout"). The rejection must not count as a dial error,
// and plain DNS on port 53 must keep working right after.
func TestVirtualDNSPort853RejectedImmediately(t *testing.T) {
	var tcpDials atomic.Int64
	var udpDials atomic.Int64
	engine, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			tcpDials.Add(1)
			return nil, fmt.Errorf("unexpected tcp dial %s", address)
		}
		e.udpDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			udpDials.Add(1)
			return nil, fmt.Errorf("unexpected udp dial %s", address)
		}
	})

	vip := tcpip.AddrFrom4([4]byte{10, 0, 0, 2})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	conn, err := gonet.DialContextTCP(ctx, peer.stack, tcpip.FullAddress{NIC: 1, Addr: vip, Port: 853}, ipv4.ProtocolNumber)
	if err == nil {
		_ = conn.Close()
		t.Fatal("dial 10.0.0.2:853 succeeded, want immediate connection refused")
	}
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Errorf("dial 10.0.0.2:853 took %v, want an immediate rejection under 1s", elapsed)
	}
	if msg := strings.ToLower(err.Error()); !strings.Contains(msg, "refused") && !strings.Contains(msg, "reset") {
		t.Errorf("dial 10.0.0.2:853 error = %v, want connection refused/reset", err)
	}
	if n := tcpDials.Load(); n != 0 {
		t.Errorf("tcp dialContext called %d times for 10.0.0.2:853, want 0", n)
	}
	if st := engine.Stats(); st.TCPDialErrors != 0 || st.LastError != "" {
		t.Errorf("rejecting 10.0.0.2:853 must not record an error: %+v", st)
	}

	// DNS-over-QUIC to the virtual DNS address must not dial out either.
	udpConn, err := gonet.DialUDP(peer.stack, nil, &tcpip.FullAddress{NIC: 1, Addr: vip, Port: 853}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("peer dial udp 10.0.0.2:853: %v", err)
	}
	defer func() { _ = udpConn.Close() }()
	_ = udpConn.SetDeadline(time.Now().Add(300 * time.Millisecond))
	_, _ = udpConn.Write([]byte{0x00, 0x01, 0x02, 0x03})
	time.Sleep(150 * time.Millisecond)
	if n := udpDials.Load(); n != 0 {
		t.Errorf("udp dialContext called %d times for 10.0.0.2:853, want 0", n)
	}
	if st := engine.Stats(); st.UDPFlows != 0 || st.LastError != "" {
		t.Errorf("udp 10.0.0.2:853 must be dropped quietly: %+v", st)
	}

	// Plain DNS to the same virtual DNS address still works afterwards.
	dnsConn := dialPeerUDP(t, peer, "10.0.0.2:53")
	query := buildDNSQuery(0x0d0d, "after-853.example", 1)
	if _, err := dnsConn.Write(query); err != nil {
		t.Fatalf("write DNS query: %v", err)
	}
	buf := make([]byte, 2048)
	n, err := dnsConn.Read(buf)
	if err != nil {
		t.Fatalf("read DNS response after port 853 rejection: %v", err)
	}
	if len(buf) < 12 || buf[2]&0x80 == 0 {
		t.Errorf("invalid DNS response after port 853 rejection (%d bytes)", n)
	}

	st := engine.Stats()
	if st.TCPDialErrors != 0 {
		t.Errorf("TCPDialErrors = %d, want 0", st.TCPDialErrors)
	}
	if st.LastError != "" {
		t.Errorf("LastError = %q, want empty", st.LastError)
	}
	if st.DNSQueries != 1 {
		t.Errorf("DNSQueries = %d, want 1", st.DNSQueries)
	}
}

// Port 853 to a real remote address (for example an explicit Private DNS
// hostname) must still be forwarded normally.
func TestPort853ToRealAddressStillDialed(t *testing.T) {
	echoAddr, _ := startTCPEchoServer(t)
	var dials atomic.Int64
	var mu sync.Mutex
	var targets []string
	engine, peer, _ := startTestEngine(t, DefaultConfig(), "", func(e *Engine) {
		e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			mu.Lock()
			targets = append(targets, address)
			mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, echoAddr)
		}
	})

	conn := dialPeerTCP(t, peer, "198.51.100.10:853")
	if _, err := conn.Write([]byte("dot")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != "dot" {
		t.Errorf("echo = %q, want %q", string(buf), "dot")
	}
	if dials.Load() == 0 {
		t.Error("dialContext was not called for 198.51.100.10:853")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(targets) == 0 || targets[0] != "198.51.100.10:853" {
		t.Errorf("dial targets = %v, want [198.51.100.10:853]", targets)
	}
	if st := engine.Stats(); st.TCPDialErrors != 0 || st.LastError != "" {
		t.Errorf("unexpected error stats for real port 853 target: %+v", st)
	}
}
