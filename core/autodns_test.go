package core

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// autoTestServer is a fake RFC 8484 wire-format DoH server with configurable
// delay, failure injection and request counters, used to exercise real-time
// DNS switching. It rejects any request that is not a wire POST so the race
// is proven to use the standard format for every provider.
type autoTestServer struct {
	server   *httptest.Server
	delay    atomic.Int64 // nanoseconds
	fail     atomic.Bool
	queries  atomic.Int64
	canceled atomic.Int64
}

func newAutoTestServer(t *testing.T, answerIP string, delay time.Duration) *autoTestServer {
	t.Helper()
	ts := &autoTestServer{}
	ts.delay.Store(int64(delay))
	ts.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.queries.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("AutoDNS DoH method = %q, want POST", r.Method)
			http.Error(w, "bad method", http.StatusMethodNotAllowed)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/dns-message" {
			t.Errorf("AutoDNS DoH Content-Type = %q, want application/dns-message", ct)
			http.Error(w, "bad content type", http.StatusUnsupportedMediaType)
			return
		}
		if r.URL.RawQuery != "" {
			t.Errorf("AutoDNS wire POST must not carry query parameters: %q", r.URL.RawQuery)
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		if d := time.Duration(ts.delay.Load()); d > 0 {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				ts.canceled.Add(1)
				return
			}
		}
		if ts.fail.Load() {
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
			return
		}
		answer := make([]DNSRecord, 0, 1)
		if key.qtype == TypeA {
			answer = append(answer, DNSRecord{Name: key.host, Type: TypeA, TTL: 60, Data: answerIP})
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, answer))
	}))
	t.Cleanup(ts.server.Close)
	return ts
}

func (ts *autoTestServer) dohURL() string { return ts.server.URL + "/dns-query" }

func TestAutoDNSRacesFastestAndFailsOver(t *testing.T) {
	fast := newAutoTestServer(t, "203.0.113.1", 0)
	slow := newAutoTestServer(t, "203.0.113.2", 300*time.Millisecond)
	backup := newAutoTestServer(t, "203.0.113.3", 40*time.Millisecond)
	broken := newAutoTestServer(t, "203.0.113.4", 0)
	broken.fail.Store(true)

	resolver := NewDoHResolver("https://manual.invalid/dns-query")
	resolver.EnableAutoDNS([]DoHServer{
		{Name: "Slow", URL: slow.dohURL()},
		{Name: "Fast", URL: fast.dohURL()},
		{Name: "Backup", URL: backup.dohURL()},
		{Name: "Broken", URL: broken.dohURL()},
	})

	started := time.Now()
	ips, err := resolver.LookupIP(context.Background(), "first.example.test")
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) == 0 || ips[0].String() != "203.0.113.1" {
		t.Fatalf("LookupIP = %v, want the Fast resolver answer 203.0.113.1", ips)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Errorf("first race took %s, want it to return as soon as the fast responder answers", elapsed)
	}
	status := resolver.ActiveDNS()
	if !status.Auto || status.Name != "Fast" || status.URL != fast.dohURL() || status.RTTMs < 0 {
		t.Fatalf("ActiveDNS() = %+v, want Auto/Fast/%s with RTT", status, fast.dohURL())
	}
	if got := resolver.ActiveDNSLabel(); got != "Fast" {
		t.Errorf("ActiveDNSLabel() = %q, want Fast", got)
	}
	if got := resolver.ActiveDNSURL(); got != fast.dohURL() {
		t.Errorf("ActiveDNSURL() = %q, want %q", got, fast.dohURL())
	}

	// Losing requests are canceled once the winner answers.
	deadline := time.Now().Add(time.Second)
	for slow.canceled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if slow.canceled.Load() == 0 {
		t.Error("slow resolver request was not canceled after Fast won the race")
	}

	// A fresh cached answer is served without touching any resolver.
	before := fast.queries.Load()
	records, err := resolver.Query(context.Background(), "first.example.test", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != "203.0.113.1" {
		t.Fatalf("cached Query = %+v, %v", records, err)
	}
	if fast.queries.Load() != before {
		t.Errorf("fresh cached lookup hit the network (%d new queries)", fast.queries.Load()-before)
	}

	// When the active resolver starts failing, the next uncached lookup
	// re-races immediately and switches to the next fastest responder.
	fast.fail.Store(true)
	ips, err = resolver.LookupIP(context.Background(), "second.example.test")
	if err != nil {
		t.Fatalf("LookupIP after active failure: %v", err)
	}
	if len(ips) == 0 || ips[0].String() != "203.0.113.3" {
		t.Fatalf("LookupIP after active failure = %v, want Backup answer 203.0.113.3", ips)
	}
	status = resolver.ActiveDNS()
	if status.Name != "Backup" || status.URL != backup.dohURL() {
		t.Fatalf("ActiveDNS() after failover = %+v, want Backup/%s", status, backup.dohURL())
	}
}

func TestAutoDNSDisabledUsesSingleConfiguredURL(t *testing.T) {
	single := newAutoTestServer(t, "203.0.113.9", 0)
	endpoint := single.dohURL()
	resolver := NewDoHResolver(endpoint)
	if resolver.AutoDNSEnabled() {
		t.Fatal("NewDoHResolver must keep real-time DNS switching off by default")
	}

	ips, err := resolver.LookupIP(context.Background(), "single.example.test")
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) == 0 || ips[0].String() != "203.0.113.9" {
		t.Fatalf("LookupIP = %v, want 203.0.113.9", ips)
	}
	if single.queries.Load() == 0 {
		t.Error("single configured DoH URL was never queried")
	}
	status := resolver.ActiveDNS()
	if status.Auto {
		t.Error("ActiveDNS().Auto = true, want false for manual mode")
	}
	if status.URL != endpoint {
		t.Errorf("ActiveDNS().URL = %q, want configured %q", status.URL, endpoint)
	}
	parsed, _ := url.Parse(endpoint)
	if status.Name != parsed.Host {
		t.Errorf("ActiveDNS().Name = %q, want host %q", status.Name, parsed.Host)
	}
	if status.RTTMs < 0 {
		t.Errorf("ActiveDNS().RTTMs = %d, want a measured RTT", status.RTTMs)
	}
}

func TestNewAutoDoHResolverUsesBuiltinPool(t *testing.T) {
	resolver := NewAutoDoHResolver("")
	if !resolver.AutoDNSEnabled() {
		t.Fatal("NewAutoDoHResolver must enable real-time DNS switching")
	}
	pool := resolver.autoPool()
	if len(pool) != 3 {
		t.Fatalf("builtin pool size = %d, want 3", len(pool))
	}
	names := []string{pool[0].Name, pool[1].Name, pool[2].Name}
	wantNames := []string{"Cloudflare", "Google", "Quad9"}
	for i := range wantNames {
		if names[i] != wantNames[i] {
			t.Fatalf("builtin pool names = %v, want %v", names, wantNames)
		}
	}
	wantURLs := []string{
		"https://cloudflare-dns.com/dns-query",
		"https://dns.google/dns-query",
		"https://dns.quad9.net/dns-query",
	}
	for i, want := range wantURLs {
		if pool[i].URL != want {
			t.Fatalf("builtin pool[%d] URL = %q, want %q", i, pool[i].URL, want)
		}
	}
}

// buildWireQuery builds a minimal A query for name with transaction ID 0x1234.
func buildWireQuery(name string) []byte {
	q := []byte{0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	for _, label := range strings.Split(name, ".") {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0x00, 0x00, 0x01, 0x00, 0x01)
	return q
}

// wireAnswerFor builds a NOERROR DNS response echoing query's question and
// adding one A record with the given IP and TTL.
func wireAnswerFor(query []byte, ip [4]byte, ttl uint32) []byte {
	resp := append([]byte(nil), query...)
	resp[2] = 0x81
	resp[3] = 0x80
	binary.BigEndian.PutUint16(resp[6:8], 1)
	off := 12
	for off < len(resp) && resp[off] != 0 {
		off += 1 + int(resp[off])
	}
	off += 1 + 4
	ans := []byte{0xC0, 0x0C, 0x00, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0x00, 0x04}
	binary.BigEndian.PutUint32(ans[6:10], ttl)
	ans = append(ans, ip[:]...)
	return append(resp[:off], ans...)
}

func newWireAutoTestServer(t *testing.T, ip [4]byte, delay time.Duration, fail *atomic.Bool) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var queries atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries.Add(1)
		if d := time.Duration(delay); d > 0 {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return
			}
		}
		if fail != nil && fail.Load() {
			http.Error(w, "upstream down", http.StatusServiceUnavailable)
			return
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(wireAnswerFor(query, ip, 60))
	}))
	t.Cleanup(srv.Close)
	return srv, &queries
}

func TestQueryWireAutoDNSRacesAndCaches(t *testing.T) {
	slowSrv, _ := newWireAutoTestServer(t, [4]byte{203, 0, 113, 20}, 300*time.Millisecond, nil)
	fastSrv, fastQueries := newWireAutoTestServer(t, [4]byte{203, 0, 113, 21}, 0, nil)

	resolver := NewDoHResolver("https://manual.invalid/dns-query")
	resolver.EnableAutoDNS([]DoHServer{
		{Name: "Slow", URL: slowSrv.URL + "/dns-query"},
		{Name: "Fast", URL: fastSrv.URL + "/dns-query"},
	})

	query := buildWireQuery("wire.example.test")
	started := time.Now()
	resp, err := resolver.QueryWire(context.Background(), query)
	if err != nil {
		t.Fatalf("QueryWire: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 250*time.Millisecond {
		t.Errorf("wire race took %s, want the fast responder without waiting for the slow one", elapsed)
	}
	if len(resp) < 12 || resp[0] != 0x12 || resp[1] != 0x34 {
		t.Fatalf("response header = %x, want transaction ID echoed", resp[:min(12, len(resp))])
	}
	if status := resolver.ActiveDNS(); !status.Auto || status.Name != "Fast" || status.URL != fastSrv.URL+"/dns-query" {
		t.Fatalf("ActiveDNS() = %+v, want Fast/%s", status, fastSrv.URL+"/dns-query")
	}

	// Fresh cache hit: no new upstream query.
	before := fastQueries.Load()
	again, err := resolver.QueryWire(context.Background(), query)
	if err != nil || len(again) < 12 {
		t.Fatalf("cached QueryWire = (%d bytes, %v)", len(again), err)
	}
	if fastQueries.Load() != before {
		t.Errorf("wire cache hit still queried upstream (%d new queries)", fastQueries.Load()-before)
	}
}

func TestPrewarmSeedsFastestResolverWithoutBlocking(t *testing.T) {
	fast := newAutoTestServer(t, "203.0.113.1", 0)
	slow := newAutoTestServer(t, "203.0.113.2", 500*time.Millisecond)

	resolver := NewDoHResolver("https://manual.invalid/dns-query")
	resolver.EnableAutoDNS([]DoHServer{
		{Name: "Slow", URL: slow.dohURL()},
		{Name: "Fast", URL: fast.dohURL()},
	})

	done := make(chan struct{})
	go func() {
		resolver.Prewarm(context.Background())
		close(done)
	}()

	deadline := time.Now().Add(200 * time.Millisecond)
	var status DNSStatus
	for {
		status = resolver.ActiveDNS()
		if status.Name == "Fast" && status.URL == fast.dohURL() && status.RTTMs >= 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Prewarm did not seed the fastest resolver in time: %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-done:
	case <-time.After(400 * time.Millisecond):
		t.Fatal("Prewarm waited for the slow resolver instead of returning on the first valid answer")
	}
}

func TestPrewarmManualEndpointRecordsRTT(t *testing.T) {
	single := newAutoTestServer(t, "203.0.113.9", 0)
	resolver := NewDoHResolver(single.dohURL())
	resolver.Prewarm(context.Background())

	status := resolver.ActiveDNS()
	if single.queries.Load() == 0 {
		t.Error("Prewarm did not warm the configured DoH endpoint")
	}
	if status.Auto || status.URL != single.dohURL() || status.RTTMs < 0 {
		t.Fatalf("ActiveDNS() after manual Prewarm = %+v, want pinned URL with RTT", status)
	}
}

func TestStaleWhileRevalidateReturnsImmediately(t *testing.T) {
	var clockMu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	var queries atomic.Int64
	var release atomic.Bool
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := queries.Add(1)
		if n > 1 && !release.Load() {
			// The refresh request is slow: it blocks until the test lets it go.
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		ip := "203.0.113.10"
		if n > 1 {
			ip = "203.0.113.20"
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, []DNSRecord{{Name: key.host, Type: TypeA, TTL: 1, Data: ip}}))
	}))
	defer srv.Close()

	resolver := NewDoHResolver(srv.URL + "/dns-query")
	cache := resolver.dnsCache()
	cache.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	ctx := context.Background()
	first, err := resolver.Query(ctx, "swr.example.test", TypeA)
	if err != nil || len(first) != 1 || first[0].Data != "203.0.113.10" {
		t.Fatalf("initial Query = %+v, %v", first, err)
	}
	if queries.Load() != 1 {
		t.Fatalf("initial queries = %d, want 1", queries.Load())
	}

	// Move past the clamped 15s TTL but stay inside the stale grace window.
	advance(20 * time.Second)

	// A stale hit returns the old answer immediately, without waiting for the
	// slow upstream refresh it triggers in the background.
	started := time.Now()
	stale, err := resolver.Query(ctx, "swr.example.test", TypeA)
	elapsed := time.Since(started)
	if err != nil || len(stale) != 1 || stale[0].Data != "203.0.113.10" {
		t.Fatalf("stale Query = %+v, %v; want cached 203.0.113.10", stale, err)
	}
	if elapsed > 100*time.Millisecond {
		t.Errorf("stale hit took %s, want an immediate return", elapsed)
	}

	// The refresh request is now in flight and blocked on the upstream.
	deadline := time.Now().Add(time.Second)
	for queries.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if queries.Load() != 2 {
		t.Fatalf("background refresh queries = %d, want 2", queries.Load())
	}

	// Duplicate stale hits while the refresh is in flight do not start a
	// second upstream request (no thundering herd).
	for i := 0; i < 3; i++ {
		more, err := resolver.Query(ctx, "swr.example.test", TypeA)
		if err != nil || len(more) != 1 || more[0].Data != "203.0.113.10" {
			t.Fatalf("duplicate stale Query = %+v, %v", more, err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if queries.Load() != 2 {
		t.Fatalf("duplicate stale hits started extra refreshes: queries = %d, want 2", queries.Load())
	}

	// Let the slow refresh finish: the cache is updated in the background.
	release.Store(true)
	close(gate)
	deadline = time.Now().Add(time.Second)
	for {
		got, err := resolver.Query(ctx, "swr.example.test", TypeA)
		if err == nil && len(got) == 1 && got[0].Data == "203.0.113.20" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background refresh did not update the cache: %+v, %v", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if queries.Load() != 2 {
		t.Errorf("unexpected upstream queries after refresh = %d, want 2", queries.Load())
	}

	// Past the stale grace window an entry is treated as a cold miss.
	advance(10 * time.Minute)
	if _, fresh, stale, ok := cache.getState("swr.example.test", TypeA); ok || fresh || stale {
		t.Fatalf("entry past stale grace = (fresh %v, stale %v, ok %v), want miss", fresh, stale, ok)
	}
}

func TestResetAndRacePicksNewFastestOnNetworkChange(t *testing.T) {
	oldFast := newAutoTestServer(t, "203.0.113.11", 0)
	other := newAutoTestServer(t, "203.0.113.12", 120*time.Millisecond)
	resolver := NewDoHResolver("https://manual.invalid/dns-query")
	resolver.EnableAutoDNS([]DoHServer{
		{Name: "OldFast", URL: oldFast.dohURL()},
		{Name: "Other", URL: other.dohURL()},
	})

	resolver.RefreshAutoDNS(context.Background())
	if st := resolver.ActiveDNS(); st.Name != "OldFast" || st.RTTMs < 0 {
		t.Fatalf("first race winner = %+v, want OldFast with RTT", st)
	}

	// Simulate a network switch: the old winner is now the slow one.
	oldFast.delay.Store(int64(250 * time.Millisecond))
	other.delay.Store(0)
	resolver.ResetAndRace(context.Background())
	if st := resolver.ActiveDNS(); st.Name != "Other" || st.URL != other.dohURL() || st.RTTMs < 0 {
		t.Fatalf("after ResetAndRace winner = %+v, want Other with fresh RTT", st)
	}

	// Probe performs a live lookup through the resolver and reports status.
	st, err := resolver.Probe(context.Background(), "probe.example.test", TypeA)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if st.Name != "Other" || st.RTTMs < 0 {
		t.Fatalf("Probe status = %+v, want Other with RTT", st)
	}
}

func TestResetAndRaceManualEndpoint(t *testing.T) {
	srv := newAutoTestServer(t, "203.0.113.20", 0)
	resolver := NewDoHResolver(srv.dohURL())
	resolver.ResetAndRace(context.Background())
	st := resolver.ActiveDNS()
	if st.Auto {
		t.Fatalf("manual resolver reported Auto = true: %+v", st)
	}
	if st.RTTMs < 0 {
		t.Fatalf("manual RTT after ResetAndRace = %d, want >= 0", st.RTTMs)
	}
}
