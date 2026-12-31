package core

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestNormalizeAllowDomain(t *testing.T) {
	cases := map[string]string{
		"Example.COM.":                          "example.com",
		"https://Ads.Example.com:8443/path":     "ads.example.com",
		"*.game.net":                            "game.net",
		".game.net":                             "game.net",
		"example.com:443":                       "example.com",
		"  sub.example.com  ":                   "sub.example.com",
		"":                                      "",
		"localhost":                             "",
		"127.0.0.1":                             "",
		"::1":                                   "",
		"bad domain.com":                        "",
		"example..com":                          "",
		"exa_mple.com":                          "exa_mple.com",
		"http://":                               "",
		"trailing-dash-.com":                    "trailing-dash-.com",
		strings_repeat_label() + ".example.com": "",
	}
	for raw, want := range cases {
		if got := NormalizeAllowDomain(raw); got != want {
			t.Errorf("NormalizeAllowDomain(%q) = %q, want %q", raw, got, want)
		}
	}
}

func strings_repeat_label() string {
	b := make([]byte, 64)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

func TestParseAllowlistCSV(t *testing.T) {
	got := ParseAllowlistCSV(" Example.com , sub.example.com,game.net; *.GAME.net , bad entry!, 10.0.0.1")
	want := []string{"example.com", "game.net"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseAllowlistCSV = %v, want %v", got, want)
	}
	if empty := ParseAllowlistCSV("  "); empty == nil || len(empty) != 0 {
		t.Fatalf("ParseAllowlistCSV(blank) = %#v, want empty slice", empty)
	}
}

func TestAllowlistSubdomainMatchingAndBlockOverride(t *testing.T) {
	b := NewAdBlocker(true)
	stats := NewLiveStats()
	b.SetStats(stats)

	if !b.ShouldBlock("00px.com.br") {
		t.Fatal("expected 00px.com.br to be blocked before allowlisting")
	}
	if b.BlockedCount() != 1 || stats.Snapshot().BlockedAds != 1 {
		t.Fatalf("blocked counter = %d / stats %d, want 1", b.BlockedCount(), stats.Snapshot().BlockedAds)
	}

	// Allowing the apex must also allow every subdomain under it.
	b.SetAllowlist([]string{"https://00px.COM.br/anything"})
	if got := b.Allowlist(); !reflect.DeepEqual(got, []string{"00px.com.br"}) {
		t.Fatalf("Allowlist = %v, want [00px.com.br]", got)
	}
	if !b.Allowlisted("00px.com.br") || !b.Allowlisted("ads.sub.00px.com.br") {
		t.Fatal("allowlisted must match apex and subdomains")
	}
	if b.Allowlisted("not00px.com.br") || b.Allowlisted("example.com") {
		t.Fatal("allowlist must not match suffix lookalikes or unrelated hosts")
	}
	if b.Match("00px.com.br") || b.Match("ads.sub.00px.com.br") {
		t.Fatal("Match must return false for allowlisted hosts")
	}
	if b.Probe("00px.com.br") {
		t.Fatal("Probe must return false for allowlisted hosts")
	}
	if b.ShouldBlock("00px.com.br") || b.ShouldBlock("ads.sub.00px.com.br") {
		t.Fatal("allowlisted domains must never be blocked")
	}
	snap := stats.Snapshot()
	if snap.AllowedByException != 2 {
		t.Fatalf("allowed_by_exception = %d, want 2", snap.AllowedByException)
	}
	if b.BlockedCount() != 1 || snap.BlockedAds != 1 {
		t.Fatalf("allowlisted lookups changed the blocked count: %d / %d", b.BlockedCount(), snap.BlockedAds)
	}
	if b.AllowedByExceptionCount() != 2 {
		t.Fatalf("AllowedByExceptionCount = %d, want 2", b.AllowedByExceptionCount())
	}
	// Non-blocklisted hosts on the allowlist are not counted as exceptions.
	b.ShouldBlock("example.com")
	if stats.Snapshot().AllowedByException != 2 {
		t.Fatalf("non-listed host bumped allowed_by_exception: %d", stats.Snapshot().AllowedByException)
	}

	// Turning the blocker off still blocks nothing and counts nothing.
	b.SetEnabled(false)
	if b.ShouldBlock("doubleclick.net") {
		t.Fatal("disabled blocker must not block")
	}
	b.SetEnabled(true)
	if !b.ShouldBlock("doubleclick.net") {
		t.Fatal("re-enabled blocker should block doubleclick.net")
	}
	if b.BlockedCount() != 2 {
		t.Fatalf("BlockedCount = %d, want 2", b.BlockedCount())
	}

	// Removing the exception restores blocking.
	if !b.RemoveAllow("00px.com.br") {
		t.Fatal("RemoveAllow should report a removal")
	}
	if b.RemoveAllow("00px.com.br") {
		t.Fatal("second RemoveAllow should report no change")
	}
	if !b.ShouldBlock("00px.com.br") {
		t.Fatal("removing the exception must re-enable blocking")
	}
	if b.BlockedCount() != 3 {
		t.Fatalf("BlockedCount = %d, want 3", b.BlockedCount())
	}
}

func TestAddAllowCollapsesAndDeduplicates(t *testing.T) {
	b := NewAdBlocker(true)
	if !b.AddAllow("sub.example.com") {
		t.Fatal("AddAllow(sub.example.com) should add")
	}
	if b.AddAllow("sub.example.com") {
		t.Fatal("AddAllow duplicate should report no change")
	}
	if !b.AddAllow("other.example.com") {
		t.Fatal("other.example.com is a sibling, not covered by sub.example.com, so it should add")
	}
	if got := b.Allowlist(); !reflect.DeepEqual(got, []string{"other.example.com", "sub.example.com"}) {
		t.Fatalf("Allowlist = %v", got)
	}
	// Adding the parent drops the now-covered children.
	if !b.AddAllow("example.com") {
		t.Fatal("AddAllow(example.com) should be added")
	}
	if got := b.Allowlist(); !reflect.DeepEqual(got, []string{"example.com"}) {
		t.Fatalf("Allowlist after parent add = %v, want [example.com]", got)
	}
	if b.AddAllow("a.example.com") {
		t.Fatal("child of an existing entry must report no change")
	}
	if b.AddAllow("not a domain") {
		t.Fatal("invalid domain must be rejected")
	}
	// SetAllowlist with a nil/empty list clears everything.
	b.SetAllowlist(nil)
	if got := b.Allowlist(); got == nil || len(got) != 0 {
		t.Fatalf("Allowlist after clear = %#v, want empty slice", got)
	}
}

func TestProxyAllowlistAppliesFromConfigAndLive(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AdBlockAllowlist = []string{"00px.com.br"}
	p, err := NewProxy(cfg, nil)
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	if p.AdBlockProbe("ads.00px.com.br") {
		t.Fatal("configured allowlist must unblock subdomains")
	}
	if !p.AdBlockProbe("doubleclick.net") {
		t.Fatal("unrelated ad domains must stay blocked")
	}
	if !p.AddAllow("game.net") {
		t.Fatal("AddAllow should change the live proxy allowlist")
	}
	if got := p.Allowlist(); !reflect.DeepEqual(got, []string{"00px.com.br", "game.net"}) {
		t.Fatalf("proxy Allowlist = %v", got)
	}
	if !p.RemoveAllow("game.net") {
		t.Fatal("RemoveAllow should change the live proxy allowlist")
	}
	if snap := p.Stats(); len(snap.BlockedSamples) != StatsBlockedBuckets || !snap.MemoryOnly {
		t.Fatalf("proxy Stats snapshot = %+v", snap)
	}
}

func TestResolverStatsRecordsQueriesBlockedAndRTT(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if qtype == TypeA {
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.5"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	stats := NewLiveStats()
	blocker := NewAdBlocker(true)
	blocker.SetStats(stats)
	resolver.SetAdBlocker(blocker)
	resolver.SetStats(stats)
	ctx := context.Background()

	if _, err := resolver.Query(ctx, "example.com", TypeA); err != nil {
		t.Fatalf("Query: %v", err)
	}
	// Blocked query: counted as a query and as a blocked ad.
	if recs, err := resolver.Query(ctx, "00px.com.br", TypeA); err != nil || len(recs) != 1 || recs[0].Data != AdBlockSinkIPv4 {
		t.Fatalf("blocked Query = %+v, %v", recs, err)
	}
	// Allowlisted query: counted as a query, let through to the DoH server.
	blocker.SetAllowlist([]string{"00px.com.br"})
	if recs, err := resolver.Query(ctx, "ads.00px.com.br", TypeA); err != nil || len(recs) != 1 || recs[0].Data != "203.0.113.5" {
		t.Fatalf("allowlisted Query = %+v, %v", recs, err)
	}

	snap := stats.Snapshot()
	if snap.TotalQueries != 3 {
		t.Errorf("total_queries = %d, want 3", snap.TotalQueries)
	}
	if snap.BlockedAds != 1 {
		t.Errorf("blocked_ads = %d, want 1", snap.BlockedAds)
	}
	if snap.AllowedByException != 1 {
		t.Errorf("allowed_by_exception = %d, want 1", snap.AllowedByException)
	}
	if len(snap.RTTSamplesMs) == 0 {
		t.Fatal("expected at least one RTT sample from the DoH server")
	}
	if snap.RTTSamplesMs[0] < 0 {
		t.Errorf("rtt sample = %d, want >= 0 ms", snap.RTTSamplesMs[0])
	}
	out, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	for _, key := range []string{"total_queries", "blocked_ads", "allowed_by_exception", "rtt_samples_ms", "blocked_samples", "bucket_ms", "memory_only"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("stats JSON missing %q: %s", key, out)
		}
	}
	if decoded["memory_only"] != true {
		t.Errorf("memory_only = %v, want true", decoded["memory_only"])
	}
}

func TestLiveStatsRingBuffers(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s := NewLiveStats()
	s.now = func() time.Time { return now }

	for i := 0; i < StatsRTTSamples+10; i++ {
		s.RecordRTT(time.Duration(i+1) * time.Millisecond)
	}
	snap := s.Snapshot()
	if len(snap.RTTSamplesMs) != StatsRTTSamples {
		t.Fatalf("rtt sample count = %d, want %d", len(snap.RTTSamplesMs), StatsRTTSamples)
	}
	// Oldest kept sample is 11 ms, newest is 34 ms.
	if snap.RTTSamplesMs[0] != 11 || snap.RTTSamplesMs[len(snap.RTTSamplesMs)-1] != 34 {
		t.Fatalf("rtt samples = %v, want oldest 11 newest 34", snap.RTTSamplesMs)
	}

	// 3 blocked in the current bucket, then 2 idle intervals, then 1.
	s.RecordBlocked()
	s.RecordBlocked()
	s.RecordBlocked()
	now = now.Add(2 * StatsBucketInterval)
	s.RecordBlocked()
	snap = s.Snapshot()
	got := snap.BlockedSamples
	if len(got) != StatsBlockedBuckets {
		t.Fatalf("blocked samples len = %d, want %d", len(got), StatsBlockedBuckets)
	}
	if got[StatsBlockedBuckets-1] != 1 || got[StatsBlockedBuckets-2] != 0 || got[StatsBlockedBuckets-3] != 3 {
		t.Fatalf("blocked samples tail = %v, want ...3,0,1", got[StatsBlockedBuckets-4:])
	}
	if snap.BlockedAds != 4 || snap.TotalQueries != 0 || snap.AllowedByException != 0 {
		t.Fatalf("counters = %+v", snap)
	}

	// Moving ahead more than the ring length clears every old bar.
	now = now.Add(time.Duration(StatsBlockedBuckets+5) * StatsBucketInterval)
	snap = s.Snapshot()
	for i, v := range snap.BlockedSamples {
		if v != 0 {
			t.Fatalf("stale bucket %d = %d after long idle, want 0", i, v)
		}
	}
	if snap.BlockedAds != 4 {
		t.Fatalf("blocked_ads total must keep the session sum, got %d", snap.BlockedAds)
	}

	// A nil collector is safe and returns a well-formed empty snapshot.
	var nilStats *LiveStats
	nilStats.RecordQuery()
	nilStats.RecordBlocked()
	nilStats.RecordAllowed()
	nilStats.RecordRTT(time.Second)
	empty := nilStats.Snapshot()
	if empty.RTTSamplesMs == nil || empty.BlockedSamples == nil || len(empty.BlockedSamples) != StatsBlockedBuckets {
		t.Fatalf("nil snapshot = %+v", empty)
	}
	if !empty.MemoryOnly {
		t.Fatal("empty snapshot must be marked memory_only")
	}
}
