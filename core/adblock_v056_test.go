package core

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// --- helpers -----------------------------------------------------------------

// buildWireResponseWithCNAME builds a DNS wire response for queryID/queryName
// containing a CNAME chain (each target encoded with a compression pointer to
// the previous owner name) followed by an A record with ip.
func buildWireResponseWithCNAME(queryID uint16, queryName string, targets []string, ip net.IP) []byte {
	msg := make([]byte, 12, 256)
	binary.BigEndian.PutUint16(msg[0:2], queryID)
	binary.BigEndian.PutUint16(msg[2:4], 0x8180) // QR, RD, RA
	binary.BigEndian.PutUint16(msg[4:6], 1)      // QDCOUNT
	binary.BigEndian.PutUint16(msg[6:8], uint16(len(targets)+1))
	// Question
	qnameOff := len(msg)
	msg = append(msg, encodeDNSName(queryName)...)
	var qt [4]byte
	binary.BigEndian.PutUint16(qt[0:2], TypeA)
	binary.BigEndian.PutUint16(qt[2:4], 1)
	msg = append(msg, qt[:]...)

	owner := qnameOff
	for _, target := range targets {
		// owner name: compression pointer to previous name
		msg = append(msg, 0xC0, byte(owner))
		var fixed [10]byte
		binary.BigEndian.PutUint16(fixed[0:2], TypeCNAME)
		binary.BigEndian.PutUint16(fixed[2:4], 1)
		binary.BigEndian.PutUint32(fixed[4:8], 300)
		targetOff := len(msg) + 10
		tBytes := encodeDNSName(target)
		binary.BigEndian.PutUint16(fixed[8:10], uint16(len(tBytes)))
		msg = append(msg, fixed[:]...)
		msg = append(msg, tBytes...)
		owner = targetOff
	}
	// Final A record whose owner points at the last CNAME target.
	msg = append(msg, 0xC0, byte(owner))
	var fixed [10]byte
	binary.BigEndian.PutUint16(fixed[0:2], TypeA)
	binary.BigEndian.PutUint16(fixed[2:4], 1)
	binary.BigEndian.PutUint32(fixed[4:8], 300)
	binary.BigEndian.PutUint16(fixed[8:10], 4)
	msg = append(msg, fixed[:]...)
	msg = append(msg, ip.To4()...)
	return msg
}

func encodeDNSName(name string) []byte {
	var out []byte
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		out = append(out, byte(len(label)))
		out = append(out, label...)
	}
	return append(out, 0)
}

func newFakeWireDoHServer(t *testing.T, handler func(query []byte) []byte) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		resp := handler(body)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(resp)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// --- category split ----------------------------------------------------------

func TestBlocklistCategoriesAndCounts(t *testing.T) {
	status := BlocklistStatus()
	if status.Source != "bundled" {
		t.Fatalf("BlocklistStatus source = %q, want bundled", status.Source)
	}
	if status.Total < 100000 || status.Ads < 5000 || status.Tracking < 20000 || status.Malware < 5000 {
		t.Fatalf("unexpected category counts: %+v", status)
	}
	if got := BlocklistCategory("00px.com.br"); got&BlockCategoryAds == 0 {
		t.Fatalf("00px.com.br category mask = %d, want Ads bit set", got)
	}
	if got := BlocklistCategory("google-analytics.com"); got&BlockCategoryTracking == 0 {
		t.Fatalf("google-analytics.com category mask = %d, want Tracking bit set", got)
	}
	if got := BlocklistCategory("00104186da.com"); got&BlockCategoryMalware == 0 {
		t.Fatalf("00104186da.com category mask = %d, want Malware/Scam bit set", got)
	}
	if got := BlocklistCategory("example.com"); got != 0 {
		t.Fatalf("example.com category mask = %d, want 0", got)
	}
}

func TestCategoryTogglesCustomBlocklistAndLog(t *testing.T) {
	b := NewAdBlocker(true)
	stats := NewLiveStats()
	b.SetStats(stats)
	fixed := time.UnixMilli(1700000000000)
	b.now = func() time.Time { return fixed }

	if !b.ShouldBlock("00px.com.br") {
		t.Fatal("Ads domain should be blocked by default")
	}
	if !b.ShouldBlock("google-analytics.com") {
		t.Fatal("Tracking domain should be blocked by default")
	}
	log := b.BlockedLog()
	if len(log) != 2 || log[0].Domain != "google-analytics.com" || log[0].Category != "tracking" || log[0].Source != BlockSourceList {
		t.Fatalf("blocked log = %+v", log)
	}
	if log[0].TimeMs != 1700000000000 || log[1].Category != "ads" {
		t.Fatalf("blocked log entry fields = %+v", log)
	}

	// Turning Ads off lets the Ads domain through but keeps Tracking active.
	b.SetCategories(false, true, true)
	if b.ShouldBlock("00px.com.br") || b.Match("00px.com.br") {
		t.Fatal("Ads category off must not block 00px.com.br")
	}
	if !b.ShouldBlock("google-analytics.com") {
		t.Fatal("Tracking category should still block")
	}
	// Turning everything off blocks only via My Blocklist.
	b.SetCategories(false, false, false)
	if b.ShouldBlock("google-analytics.com") {
		t.Fatal("all categories off must not block category domains")
	}
	if cats := b.Categories(); cats.Ads || cats.Tracking || cats.Malware {
		t.Fatalf("Categories = %+v, want all false", cats)
	}
	b.SetCategories(true, true, true)

	if b.CustomBlocked("example.com") {
		t.Fatal("example.com must not be in My Blocklist yet")
	}
	b.SetCustomBlocklist([]string{"https://Example.com/path", "bad domain", "127.0.0.1"})
	if got := b.CustomBlocklist(); len(got) != 1 || got[0] != "example.com" {
		t.Fatalf("CustomBlocklist = %v, want [example.com]", got)
	}
	if !b.Match("example.com") || !b.ShouldBlock("sub.example.com") {
		t.Fatal("My Blocklist must block apex and subdomains")
	}
	last := b.BlockedLog()[0]
	if last.Domain != "sub.example.com" || last.Category != "custom" || last.Source != BlockSourceMyBlocklist {
		t.Fatalf("custom block log = %+v", last)
	}
	if b.Match("notexample.com") {
		t.Fatal("suffix lookalike must not match My Blocklist")
	}
	if !b.AddBlock("blocked.test") || !b.CustomBlocked("x.blocked.test") {
		t.Fatal("AddBlock must add a domain")
	}
	if !b.RemoveBlock("blocked.test") || b.CustomBlocked("x.blocked.test") {
		t.Fatal("RemoveBlock must remove a domain")
	}

	// Allowed sites always win over My Blocklist and record an exception.
	before := stats.Snapshot()
	b.SetAllowlist([]string{"example.com"})
	if b.ShouldBlock("example.com") || b.ShouldBlock("ads.example.com") {
		t.Fatal("allowlist must override My Blocklist")
	}
	after := stats.Snapshot()
	if after.AllowedByException < before.AllowedByException+1 || b.AllowedByExceptionCount() == 0 {
		t.Fatalf("allowlist exception was not counted: before=%+v after=%+v", before, after)
	}
}

func TestBlockedLogRingBufferKeepsLast100NewestFirst(t *testing.T) {
	b := NewAdBlocker(true)
	domains := make([]string, 0, 105)
	for i := 0; i < 105; i++ {
		domains = append(domains, fmt.Sprintf("d%03d.example.test", i))
	}
	b.SetCustomBlocklist(domains)
	for i := 0; i < 105; i++ {
		if !b.ShouldBlock(domains[i]) {
			t.Fatalf("domain %s should be blocked", domains[i])
		}
	}
	log := b.BlockedLog()
	if len(log) != BlockedLogCapacity {
		t.Fatalf("BlockedLog len = %d, want %d", len(log), BlockedLogCapacity)
	}
	if log[0].Domain != "d104.example.test" || log[len(log)-1].Domain != "d005.example.test" {
		t.Fatalf("log ordering wrong: first=%s last=%s", log[0].Domain, log[len(log)-1].Domain)
	}
	b.ClearBlockedLog()
	if got := b.BlockedLog(); len(got) != 0 {
		t.Fatalf("BlockedLog after clear = %d entries", len(got))
	}
}

// --- CNAME cloaking ----------------------------------------------------------

func TestCNAMEBlockingQueryPath(t *testing.T) {
	var queries atomic.Int64
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		queries.Add(1)
		if name == "cdn-shop.example" || name == "my-target.example" {
			target := "www.google-analytics.com."
			if name == "my-target.example" {
				target = "tracker.my-block.example."
			}
			switch qtype {
			case TypeA:
				return 0, []DNSRecord{
					{Name: name, Type: TypeCNAME, TTL: 300, Data: target},
					{Name: target, Type: TypeA, TTL: 300, Data: "203.0.113.9"},
				}
			case TypeAAAA:
				return 0, []DNSRecord{
					{Name: name, Type: TypeCNAME, TTL: 300, Data: target},
					{Name: target, Type: TypeAAAA, TTL: 300, Data: "2001:db8::9"},
				}
			}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	blocker := NewAdBlocker(true)
	resolver.SetAdBlocker(blocker)
	ctx := context.Background()

	// A harmless-looking host whose CNAME target is in the Tracking list is
	// blocked (sinkhole 0.0.0.0) and logged with the CNAME target.
	records, err := resolver.Query(ctx, "cdn-shop.example", TypeA)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(records) != 1 || records[0].Data != AdBlockSinkIPv4 || records[0].TTL != AdBlockTTL {
		t.Fatalf("CNAME blocked A records = %+v, want 0.0.0.0 TTL 60", records)
	}
	if blocker.BlockedCount() != 1 {
		t.Fatalf("BlockedCount = %d, want 1", blocker.BlockedCount())
	}
	entry := blocker.BlockedLog()[0]
	if entry.Domain != "cdn-shop.example" || entry.Category != "tracking" || entry.Source != BlockSourceCNAME || entry.CNAMETarget != "www.google-analytics.com" {
		t.Fatalf("CNAME block log = %+v", entry)
	}
	// AAAA follows the same path (IPv6 sinkhole).
	records6, err := resolver.Query(ctx, "cdn-shop.example", TypeAAAA)
	if err != nil || len(records6) != 1 || records6[0].Data != AdBlockSinkIPv6 {
		t.Fatalf("CNAME blocked AAAA = %+v, %v", records6, err)
	}
	// LookupIP returns the sinkhole addresses for the CNAME-blocked host.
	ips, err := resolver.LookupIP(ctx, "cdn-shop.example")
	if err != nil || len(ips) != 2 || !ips[0].Equal(net.IPv4zero) || !ips[1].Equal(net.IPv6zero) {
		t.Fatalf("CNAME blocked LookupIP = %v, %v", ips, err)
	}

	// My Blocklist entries are also enforced through CNAME inspection.
	blocker.SetCustomBlocklist([]string{"my-block.example"})
	records, err = resolver.Query(ctx, "my-target.example", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != AdBlockSinkIPv4 {
		t.Fatalf("custom CNAME block = %+v, %v", records, err)
	}
	last := blocker.BlockedLog()[0]
	if last.Category != "custom" || last.Source != BlockSourceCNAME || last.CNAMETarget != "tracker.my-block.example" {
		t.Fatalf("custom CNAME log = %+v", last)
	}

	// Allowlisting the CNAME target lets the answer through untouched.
	blocker.SetAllowlist([]string{"google-analytics.com"})
	records, err = resolver.Query(ctx, "cdn-shop.example", TypeA)
	if err != nil || len(records) != 2 || records[1].Data != "203.0.113.9" {
		t.Fatalf("allowlisted CNAME target should return the real answer, got %+v, %v", records, err)
	}

	// Turning the Tracking category off also stops the CNAME block.
	resolver.ClearCaches()
	blocker.SetAllowlist(nil)
	blocker.SetCategories(true, false, true)
	records, err = resolver.Query(ctx, "cdn-shop.example", TypeA)
	if err != nil || len(records) != 2 || records[1].Data != "203.0.113.9" {
		t.Fatalf("tracking off should not CNAME-block, got %+v, %v", records, err)
	}
	if queries.Load() == 0 {
		t.Fatal("expected upstream DoH lookups for CNAME inspection")
	}
}

func TestCNAMEBlockingWirePath(t *testing.T) {
	srv, hits := newFakeWireDoHServer(t, func(query []byte) []byte {
		_, qEnd, ok := parseDNSQuestion(query)
		if !ok {
			return nil
		}
		_ = qEnd
		return buildWireResponseWithCNAME(binary.BigEndian.Uint16(query[0:2]), "wire-shop.example", []string{"doubleclick.net"}, net.IPv4(198, 51, 100, 7))
	})
	resolver := NewDoHResolver(srv.URL)
	blocker := NewAdBlocker(true)
	resolver.SetAdBlocker(blocker)
	ctx := context.Background()

	q := buildTypedWireQuery(0x4242, "wire-shop.example", TypeA)
	resp, err := resolver.QueryWire(ctx, q)
	if err != nil {
		t.Fatalf("QueryWire: %v", err)
	}
	_, off, ok := parseDNSQuestion(resp)
	if !ok || off+14 > len(resp) {
		t.Fatalf("blocked wire response malformed: %x", resp)
	}
	if rcode := resp[3] & 0x0F; rcode != 0 {
		t.Fatalf("rcode = %d, want NOERROR", rcode)
	}
	an := binary.BigEndian.Uint16(resp[6:8])
	if an != 1 {
		t.Fatalf("ANCOUNT = %d, want 1", an)
	}
	if got := binary.BigEndian.Uint16(resp[off+2 : off+4]); got != TypeA {
		t.Fatalf("answer type = %d, want A", got)
	}
	if got := net.IP(resp[off+12 : off+16]); !got.Equal(net.IPv4zero) {
		t.Fatalf("blocked wire A answer = %v, want 0.0.0.0", got)
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x4242 {
		t.Fatal("transaction ID not preserved")
	}
	entry := blocker.BlockedLog()[0]
	if entry.Domain != "wire-shop.example" || entry.Source != BlockSourceCNAME || entry.CNAMETarget != "doubleclick.net" || entry.Category != "ads" {
		t.Fatalf("wire CNAME log = %+v", entry)
	}
	// A second identical query must be inspected again (blocked answers are
	// never cached).
	if _, err := resolver.QueryWire(ctx, q); err != nil {
		t.Fatalf("second QueryWire: %v", err)
	}
	if hits.Load() < 2 {
		t.Fatalf("upstream wire hits = %d, want >= 2 (blocked CNAME answer must not be cached)", hits.Load())
	}

	// ExtractCNAMEsFromWire also decodes the raw answer directly.
	raw := buildWireResponseWithCNAME(1, "wire-shop.example", []string{"a.example", "doubleclick.net"}, net.IPv4(1, 2, 3, 4))
	targets := ExtractCNAMEsFromWire(raw)
	if len(targets) != 2 || targets[0] != "a.example" || targets[1] != "doubleclick.net" {
		t.Fatalf("ExtractCNAMEsFromWire = %v", targets)
	}
}

// --- list refresh ------------------------------------------------------------

func TestRefreshBlocklistsSavesAppliesAndFallsBack(t *testing.T) {
	state := t.TempDir()
	SetStateDir(state)
	defer SetStateDir("")
	defer resetActiveBlocklistForTest()

	gen := func(prefix, suffix string, n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "%s%d.%s\n", prefix, i, suffix)
		}
		return b.String()
	}
	ads := gen("ad", "refresh.example", 6000)
	tracking := gen("tr", "refresh.example", 100000)
	malware := gen("mw", "refresh.example", 5000)
	scam := gen("sc", "refresh.example", 1000)

	var failMode atomic.Bool
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if failMode.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/Ads"):
			_, _ = io.WriteString(w, "# Ads\n"+ads)
		case strings.HasSuffix(r.URL.Path, "/Tracking"):
			_, _ = io.WriteString(w, tracking)
		case strings.HasSuffix(r.URL.Path, "/Malware"):
			_, _ = io.WriteString(w, malware)
		case strings.HasSuffix(r.URL.Path, "/Scam"):
			_, _ = io.WriteString(w, scam)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origSources := blocklistSources
	defer func() { blocklistSources = origSources }()
	sources := make([]blocklistSource, len(origSources))
	for i, s := range origSources {
		s.url = srv.URL + "/RAW/" + s.name
		sources[i] = s
	}
	blocklistSources = sources

	ctx := context.Background()
	res := RefreshBlocklists(ctx, srv.Client())
	if !res.OK || !res.Updated || res.Source != "updated" {
		t.Fatalf("RefreshBlocklists = %+v", res)
	}
	if res.Ads != 6003 || res.Tracking != 100000 || res.Malware != 6000 || res.Total != 112003 {
		// Malware category merges Malware (5000) + Scam (1000) = 6000; total
		// is the union (all generated domains are disjoint) plus the three
		// built-in Korean Ads supplement domains (v0.5.8).
		t.Fatalf("unexpected refreshed counts: %+v", res)
	}
	status := BlocklistStatus()
	if status.Source != "updated" || status.UpdatedAt == "" {
		t.Fatalf("BlocklistStatus after refresh = %+v", status)
	}
	if BlocklistCategory("ad1.refresh.example")&BlockCategoryAds == 0 {
		t.Fatal("refreshed Ads domain did not match")
	}
	if BlocklistCategory("tr5.refresh.example")&BlockCategoryTracking == 0 {
		t.Fatal("refreshed Tracking domain did not match")
	}
	if BlocklistCategory("sc5.refresh.example")&BlockCategoryMalware == 0 {
		t.Fatal("refreshed Scam domain did not map to Malware/Scam category")
	}
	if BlocklistMatch("00px.com.br") {
		t.Fatal("after a successful refresh only the refreshed lists should be active")
	}
	// Cache files exist and reload as a plausible updated snapshot.
	if _, err := os.Stat(blocklistCacheFile()); err != nil {
		t.Fatalf("cache file missing: %v", err)
	}
	cached, ok := readCachedBlocklist()
	if !ok || cached.total != res.Total || cached.source != "updated" {
		t.Fatalf("readCachedBlocklist = %+v, %v", cached, ok)
	}

	// A throttled check within the interval makes no network requests.
	beforeReq := requests.Load()
	quiet := MaybeRefreshBlocklists(ctx, srv.Client(), time.Hour)
	if !quiet.OK || quiet.Updated || requests.Load() != beforeReq {
		t.Fatalf("MaybeRefreshBlocklists within interval = %+v, requests %d -> %d", quiet, beforeReq, requests.Load())
	}

	// A failed refresh leaves the current list active and the cache intact.
	failMode.Store(true)
	failed := RefreshBlocklists(ctx, srv.Client())
	if failed.OK || failed.Error == "" {
		t.Fatalf("failed refresh = %+v, want OK=false with error", failed)
	}
	if !BlocklistMatch("ad1.refresh.example") || BlocklistStatus().Source != "updated" {
		t.Fatal("failed refresh must keep the previous active list")
	}

	// Truncated/short list answers are rejected too.
	failMode.Store(false)
	// Same server, but swap one source to an endpoint returning too few lines.
	blocklistSources[0].url = srv.URL + "/short"
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "one.example\ntwo.example\n")
	}))
	defer short.Close()
	blocklistSources[0].url = short.URL
	shortRes := RefreshBlocklists(ctx, srv.Client())
	if shortRes.OK || !strings.Contains(shortRes.Error, "usable domains") {
		t.Fatalf("short list refresh = %+v, want rejection", shortRes)
	}
}

func TestMaybeRefreshBlocklistsRunsWhenStale(t *testing.T) {
	state := t.TempDir()
	SetStateDir(state)
	defer SetStateDir("")
	defer resetActiveBlocklistForTest()

	// Write stale metadata and ensure a refresh is attempted (and fails
	// cleanly when offline, keeping the bundled list).
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	meta := blocklistMeta{UpdatedAt: old}
	_ = os.WriteFile(blocklistMetaFile(), []byte(fmt.Sprintf(`{"updated_at":%q}`, meta.UpdatedAt)), 0o644)

	origSources := blocklistSources
	defer func() { blocklistSources = origSources }()
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer offline.Close()
	for i := range blocklistSources {
		blocklistSources[i].url = offline.URL
	}
	res := MaybeRefreshBlocklists(context.Background(), offline.Client(), time.Hour)
	if res.OK || res.Error == "" {
		t.Fatalf("stale offline check = %+v, want failed refresh attempt", res)
	}
	if BlocklistStatus().Source != "bundled" || !BlocklistMatch("00px.com.br") {
		t.Fatal("offline failure must keep the bundled list active")
	}
}
