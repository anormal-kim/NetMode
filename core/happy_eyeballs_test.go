package core

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// newSlowIPv6DoHServer simulates the DelistNet benchmark scenario: normal
// IPv4 DoH answers take aDelay (30 ms) while IPv6 (AAAA) answers are very
// slow and take aaaaDelay (300 ms).
func newSlowIPv6DoHServer(t testing.TB, aDelay, aaaaDelay time.Duration) (srv *httptest.Server, aQueries, aaaaQueries *atomic.Int64) {
	t.Helper()
	aQueries = &atomic.Int64{}
	aaaaQueries = &atomic.Int64{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		qtype := int(key.qtype)
		delay := aDelay
		if qtype == TypeAAAA {
			delay = aaaaDelay
			aaaaQueries.Add(1)
		} else {
			aQueries.Add(1)
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return
		}
		answer := []DNSRecord{}
		switch qtype {
		case TypeA:
			answer = []DNSRecord{{Name: key.host, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			answer = []DNSRecord{{Name: key.host, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, answer))
	}))
	t.Cleanup(srv.Close)
	return srv, aQueries, aaaaQueries
}

func containsIP(ips []net.IP, want string) bool {
	for _, ip := range ips {
		if ip.String() == want {
			return true
		}
	}
	return false
}

// TestHappyEyeballsFastRevisit reproduces the 30 ms normal DNS + 300 ms slow
// IPv6 scenario:
//
//   - the first visit must not stall on the 300 ms AAAA answer,
//   - a revisit must return immediately (not wait a 30 ms grace window for a
//     slow AAAA that has not been cached yet),
//   - the slow AAAA answer keeps running in the background, updates the cache
//     for the next visit, and is not re-queried on every revisit.
func TestHappyEyeballsFastRevisit(t *testing.T) {
	srv, aQueries, aaaaQueries := newSlowIPv6DoHServer(t, 30*time.Millisecond, 300*time.Millisecond)
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	ctx := context.Background()

	// First visit: returns the fast A answer shortly after it arrives instead
	// of waiting for the 300 ms AAAA response.
	started := time.Now()
	first, err := resolver.LookupIP(ctx, "slow6.example.test")
	coldElapsed := time.Since(started)
	if err != nil {
		t.Fatalf("first LookupIP: %v", err)
	}
	if !containsIP(first, "203.0.113.10") {
		t.Fatalf("first LookupIP = %v, want the fast IPv4 answer", first)
	}
	if coldElapsed >= 200*time.Millisecond {
		t.Fatalf("first visit took %s; it stalled on the slow IPv6 answer", coldElapsed)
	}
	if coldElapsed < 25*time.Millisecond {
		t.Fatalf("first visit took %s; faster than the 30 ms A answer, test server not simulated?", coldElapsed)
	}

	// Immediate revisit while AAAA is still in flight: must answer from the
	// fresh A cache with no grace-window wait.
	for i := 0; i < 5; i++ {
		started = time.Now()
		ips, err := resolver.LookupIP(ctx, "slow6.example.test")
		revisitElapsed := time.Since(started)
		if err != nil || !containsIP(ips, "203.0.113.10") {
			t.Fatalf("revisit %d LookupIP = %v, %v", i, ips, err)
		}
		if revisitElapsed > 10*time.Millisecond {
			t.Fatalf("revisit %d took %s, want an immediate cached answer (<10 ms; old grace wait was ~30 ms)", i, revisitElapsed)
		}
	}

	// The slow AAAA keeps resolving in the background and fills the cache.
	deadline := time.Now().Add(2 * time.Second)
	filled := false
	for time.Now().Before(deadline) {
		if _, fresh, _, ok := resolver.dnsCache().getState("slow6.example.test", TypeAAAA); ok && fresh {
			filled = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !filled {
		t.Fatal("slow AAAA answer never landed in the cache after the early return")
	}

	// Once cached, revisit returns both families immediately.
	started = time.Now()
	both, err := resolver.LookupIP(ctx, "slow6.example.test")
	revisitElapsed := time.Since(started)
	if err != nil || len(both) != 2 || !containsIP(both, "203.0.113.10") || !containsIP(both, "2001:db8::1") {
		t.Fatalf("cached LookupIP = %v, %v; want A + AAAA", both, err)
	}
	if revisitElapsed > 10*time.Millisecond {
		t.Fatalf("cached revisit took %s, want <10 ms", revisitElapsed)
	}
	if got := aaaaQueries.Load(); got != 1 {
		t.Errorf("AAAA was queried %d times, want 1 (shared background lookup)", got)
	}
	if got := aQueries.Load(); got != 1 {
		t.Errorf("A was queried %d times, want 1 (served from cache on revisit)", got)
	}
}

// BenchmarkRevisitSlowIPv6 measures a repeated lookup of the same host under
// the 30 ms A + 300 ms slow IPv6 scenario. Before the v0.5.3 Happy Eyeballs
// change every revisit waited the full 30 ms grace window (the slow AAAA was
// canceled and never cached); now it is a cache hit in microseconds.
func BenchmarkRevisitSlowIPv6(b *testing.B) {
	srv, _, _ := newSlowIPv6DoHServer(b, 30*time.Millisecond, 300*time.Millisecond)
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	ctx := context.Background()
	if _, err := resolver.LookupIP(ctx, "revisit.bench.test"); err != nil {
		b.Fatalf("prime LookupIP: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ips, err := resolver.LookupIP(ctx, "revisit.bench.test")
		if err != nil || len(ips) == 0 {
			b.Fatalf("revisit LookupIP = %v, %v", ips, err)
		}
	}
}

// BenchmarkFirstVisitSlowIPv6 measures the cold lookup under the same slow
// IPv6 scenario: ~30 ms A + the 8 ms grace window instead of the old 60 ms
// (30 ms A + a 30 ms grace wait, with the slow AAAA canceled at return).
func BenchmarkFirstVisitSlowIPv6(b *testing.B) {
	srv, _, _ := newSlowIPv6DoHServer(b, 30*time.Millisecond, 300*time.Millisecond)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resolver := NewDoHResolver(srv.URL + "/dns-query")
		ips, err := resolver.LookupIP(ctx, "cold"+strconv.Itoa(i)+".bench.test")
		if err != nil || len(ips) == 0 {
			b.Fatalf("cold LookupIP = %v, %v", ips, err)
		}
	}
}
