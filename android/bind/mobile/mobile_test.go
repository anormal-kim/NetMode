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

func TestAllowlistAndStatsHelpers(t *testing.T) {
	Stop()
	StopTunnel()

	// Nothing running: an empty stats snapshot is still valid JSON.
	rawStats := GetStatsJSON()
	if !strings.Contains(rawStats, `"running":false`) || !strings.Contains(rawStats, `"total_queries":0`) {
		t.Fatalf("GetStatsJSON without engine = %s", rawStats)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dns-json")
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"name":"example.com","type":1,"ttl":60,"data":"203.0.113.5"}]}`))
	}))
	defer srv.Close()

	if err := Start("doh", "127.0.0.1:0", srv.URL+"/dns-query", DefaultSplitSize(), DefaultSplitDelayMs(), false, true, true, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer Stop()

	// setAdBlockAllowlist normalizes and applies live without restarting.
	rawList := SetAdBlockAllowlist(" https://Ads.00px.com.br/x , game.net, bad entry, 10.0.0.1 ")
	if rawList != `["ads.00px.com.br","game.net"]` {
		t.Fatalf("SetAdBlockAllowlist = %s, want [\"ads.00px.com.br\",\"game.net\"]", rawList)
	}
	if got := GetAdBlockAllowlist(); got != `["ads.00px.com.br","game.net"]` {
		t.Fatalf("GetAdBlockAllowlist = %s", got)
	}
	if rawAd := ProbeAdBlock("ads.00px.com.br"); !strings.Contains(rawAd, `"blocked":false`) {
		t.Fatalf("allowlisted subdomain still blocked: %s", rawAd)
	}
	if rawAd := ProbeAdBlock("doubleclick.net"); !strings.Contains(rawAd, `"blocked":true`) {
		t.Fatalf("unlisted ad domain should stay blocked: %s", rawAd)
	}

	// The running proxy's live stats reflect the allowlist exception and the
	// DoH probe round trip.
	_ = ProbeDNS()
	_ = ProbeAdBlock("ads.00px.com.br")
	rawStats = GetStatsJSON()
	if !strings.Contains(rawStats, `"running":true`) {
		t.Fatalf("GetStatsJSON with engine = %s, want running:true", rawStats)
	}
	for _, key := range []string{`"total_queries"`, `"blocked_ads"`, `"allowed_by_exception"`, `"rtt_samples_ms"`, `"blocked_samples"`, `"memory_only":true`} {
		if !strings.Contains(rawStats, key) {
			t.Errorf("stats JSON missing %s: %s", key, rawStats)
		}
	}
	// Clearing works too.
	if got := SetAdBlockAllowlist(""); got != `[]` {
		t.Fatalf("cleared allowlist = %s, want []", got)
	}
	if got := GetAdBlockAllowlist(); got != `[]` {
		t.Fatalf("GetAdBlockAllowlist after clear = %s, want []", got)
	}
}

func TestV056AdBlockHelpersWithoutEngine(t *testing.T) {
	SetDataDir(t.TempDir())
	cats := SetAdBlockCategoriesJSON(`{"ads":true,"tracking":false,"malware":true}`)
	if !strings.Contains(cats, `"tracking":false`) || !strings.Contains(cats, `"ads":true`) {
		t.Fatalf("SetAdBlockCategoriesJSON = %s", cats)
	}
	if got := GetAdBlockCategoriesJSON(); !strings.Contains(got, `"tracking":false`) {
		t.Fatalf("GetAdBlockCategoriesJSON = %s", got)
	}
	SetCustomBlocklist("Example.com, bad domain")
	if got := GetCustomBlocklist(); got != `["example.com"]` {
		t.Fatalf("GetCustomBlocklist = %s, want [\"example.com\"]", got)
	}
	AddCustomBlock("two.example")
	if got := GetCustomBlocklist(); got != `["example.com","two.example"]` {
		t.Fatalf("after AddCustomBlock = %s", got)
	}
	RemoveCustomBlock("example.com")
	if got := GetCustomBlocklist(); got != `["two.example"]` {
		t.Fatalf("after RemoveCustomBlock = %s", got)
	}
	SetAdBlockAllowlist("")
	AddAdBlockAllow("sub.example.org")
	AddAdBlockAllow("two.example")
	if got := GetAdBlockAllowlist(); got != `["sub.example.org","two.example"]` {
		t.Fatalf("allowlist after AddAdBlockAllow = %s", got)
	}
	if got := GetBlockedLogJSON(); !strings.Contains(got, `"entries":[]`) || !strings.Contains(got, `"capacity":100`) {
		t.Fatalf("GetBlockedLogJSON = %s", got)
	}
	if got := GetBlocklistStatusJSON(); !strings.Contains(got, `"source":"bundled"`) || !strings.Contains(got, `"total":200118`) {
		t.Fatalf("GetBlocklistStatusJSON = %s", got)
	}
	// Restore defaults so other tests in this package see them.
	SetAdBlockCategoriesJSON("")
	SetCustomBlocklist("")
}

func TestV057CheckEmailBreachJSONInvalidEmail(t *testing.T) {
	raw := CheckEmailBreachJSON("  not-an-email ")
	if !strings.Contains(raw, `"ok":false`) || !strings.Contains(raw, `"error":"invalid_email"`) {
		t.Fatalf("CheckEmailBreachJSON invalid = %s", raw)
	}
	if !strings.Contains(raw, `"attribution":"Powered by LeakCheck"`) || !strings.Contains(raw, `"attribution_url":"https://leakcheck.io"`) {
		t.Fatalf("attribution missing: %s", raw)
	}
	if strings.Contains(strings.ToLower(raw), "not-an-email") {
		t.Fatalf("result leaked the email address: %s", raw)
	}
	if Version() != "v0.5.7" {
		t.Fatalf("Version() = %q, want v0.5.7", Version())
	}
}
