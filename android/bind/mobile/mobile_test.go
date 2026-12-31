package mobile

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type countingProtector struct {
	calls int32
}

func (p *countingProtector) Protect(fd int) bool {
	if fd <= 0 {
		return false
	}
	atomic.AddInt32(&p.calls, 1)
	return true
}

func TestDefaultsMatchCore(t *testing.T) {
	if Version() == "" {
		t.Fatal("Version() must not be empty")
	}
	if DefaultDoHURL() == "" {
		t.Fatal("DefaultDoHURL() must not be empty")
	}
	if DefaultSplitSize() < 1 {
		t.Fatalf("DefaultSplitSize() = %d", DefaultSplitSize())
	}
	if DefaultSplitDelayMs() < 0 {
		t.Fatalf("DefaultSplitDelayMs() = %d", DefaultSplitDelayMs())
	}
	if DefaultPort() < 1024 || DefaultPort() > 65535 {
		t.Fatalf("DefaultPort() = %d", DefaultPort())
	}
}

func TestStartRejectsInvalidSettings(t *testing.T) {
	if err := Start("bogus", "127.0.0.1:0", DefaultDoHURL(), DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, nil); err == nil {
		t.Fatal("expected an error for an unknown mode")
	}
	if err := Start("doh", "127.0.0.1:0", "ftp://example.com", DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, nil); err == nil {
		t.Fatal("expected an error for an invalid DoH URL")
	}
	if err := Start("doh", "not-an-address", DefaultDoHURL(), DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, nil); err == nil {
		t.Fatal("expected an error for an invalid listen address")
	}
	if err := Start("split", "127.0.0.1:0", DefaultDoHURL(), 1, DefaultSplitDelayMs(), false, true, true, nil); err == nil || !strings.Contains(err.Error(), "split size") {
		t.Fatalf("expected a split size error, got %v", err)
	}
}

func TestStartStopLifecycle(t *testing.T) {
	// Clean up in case a previous failure left the engine running.
	Stop()
	if IsRunning() {
		t.Fatal("engine should not be running before Start")
	}

	protector := &countingProtector{}
	if err := Start("doh", "127.0.0.1:0", DefaultDoHURL(), DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, protector); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !IsRunning() {
		t.Fatal("engine should be running after Start")
	}
	if err := Start("doh", "127.0.0.1:0", DefaultDoHURL(), DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, protector); err == nil {
		t.Fatal("expected an error when starting while already running")
	}

	Stop()
	if IsRunning() {
		t.Fatal("engine should not be running after Stop")
	}
	// Stop is idempotent.
	Stop()

	// The engine can be started again after stopping.
	if err := Start("split", "127.0.0.1:0", DefaultDoHURL(), 2, 0, false, true, true, protector); err != nil {
		t.Fatalf("restart: %v", err)
	}
	Stop()
}

func TestProbeHelpersWithoutEngine(t *testing.T) {
	Stop()
	StopTunnel()

	rawDNS := ProbeDNS()
	if !strings.Contains(rawDNS, `"ok":false`) {
		t.Fatalf("ProbeDNS without engine = %s, want ok=false", rawDNS)
	}
	rawAd := ProbeAdBlock("")
	if !strings.Contains(rawAd, `"match":true`) || !strings.Contains(rawAd, `"running":false`) {
		t.Fatalf("ProbeAdBlock without engine = %s, want local match with running=false", rawAd)
	}
	// Must be a safe no-op when nothing is running.
	ResetAndRaceDNS()
}

func TestProbeHelpersWithRunningProxy(t *testing.T) {
	Stop()
	StopTunnel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dns-json")
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"name":"example.com","type":1,"ttl":60,"data":"203.0.113.5"}]}`))
	}))
	defer srv.Close()

	if err := Start("doh", "127.0.0.1:0", srv.URL+"/dns-query", DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer Stop()

	rawDNS := ProbeDNS()
	if !strings.Contains(rawDNS, `"ok":true`) || !strings.Contains(rawDNS, `"rtt_ms":`) {
		t.Fatalf("ProbeDNS with running proxy = %s, want ok:true with rtt", rawDNS)
	}
	rawAd := ProbeAdBlock("")
	if !strings.Contains(rawAd, `"running":true`) || !strings.Contains(rawAd, `"blocked":true`) {
		t.Fatalf("ProbeAdBlock with running proxy = %s, want running and blocked true", rawAd)
	}
	ResetAndRaceDNS()
}
