package tunnel

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/anormal-kim/NetMode/core"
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
		return st.TCPDialErrors > 0 && st.LastError != ""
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
