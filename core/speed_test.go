package core

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDNSCacheHitMissAndTTLExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := newDNSCache(8)
	cache.now = func() time.Time { return now }

	key := dnsCacheKey{host: "example.test", qtype: TypeA}
	if _, ok := cache.get(key.host, key.qtype); ok {
		t.Fatal("empty cache reported a hit")
	}
	recs := []DNSRecord{{Name: key.host, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
	cache.put(key.host, key.qtype, recs)

	got, ok := cache.get(key.host, key.qtype)
	if !ok || len(got) != 1 || got[0].Data != "203.0.113.10" {
		t.Fatalf("cache get = %+v, %v; want stored record", got, ok)
	}
	// Returned records are copies: mutating them must not corrupt the cache.
	got[0].Data = "mutated"
	again, _ := cache.get(key.host, key.qtype)
	if again[0].Data != "203.0.113.10" {
		t.Fatalf("cache returned shared slice: %+v", again)
	}

	// A different qtype is a separate entry.
	if _, ok := cache.get(key.host, TypeAAAA); ok {
		t.Fatal("AAAA lookup must not hit the A entry")
	}

	// After the TTL passes the entry is no longer fresh but stays as a stale
	// (stale-while-revalidate) entry inside the grace window.
	now = now.Add(61 * time.Second)
	if _, ok := cache.get(key.host, key.qtype); ok {
		t.Fatal("expired entry still reported as a hit")
	}
	if _, fresh, stale, ok := cache.getState(key.host, key.qtype); !ok || fresh || !stale {
		t.Fatalf("after expiry getState = (fresh %v, stale %v, ok %v), want a stale hit", fresh, stale, ok)
	}
	if cache.len() != 1 {
		t.Fatalf("cache length inside the stale grace window = %d, want 1", cache.len())
	}
	// Past the stale grace window (2x TTL, clamped) the entry is dropped.
	now = now.Add(2 * time.Minute)
	if _, fresh, stale, ok := cache.getState(key.host, key.qtype); ok || fresh || stale {
		t.Fatalf("entry past the stale grace window = (fresh %v, stale %v, ok %v), want miss", fresh, stale, ok)
	}
	if cache.len() != 0 {
		t.Fatalf("cache length after stale grace = %d, want 0", cache.len())
	}
}

func TestDNSCacheTTLClampAndEviction(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := newDNSCache(3)
	cache.now = func() time.Time { return now }

	// TTL clamping: min 15s, max 300s.
	if got := clampDNSCacheTTL(2 * time.Second); got != DNSCacheMinTTL {
		t.Errorf("short TTL clamp = %s, want %s", got, DNSCacheMinTTL)
	}
	if got := clampDNSCacheTTL(24 * time.Hour); got != DNSCacheMaxTTL {
		t.Errorf("long TTL clamp = %s, want %s", got, DNSCacheMaxTTL)
	}

	// Store three hosts with a 1s record TTL: clamped to 15s.
	for _, host := range []string{"a.test", "b.test", "c.test"} {
		cache.put(host, TypeA, []DNSRecord{{Name: host, Type: TypeA, TTL: 1, Data: "203.0.113.1"}})
	}
	now = now.Add(14 * time.Second)
	if _, ok := cache.get("a.test", TypeA); !ok {
		t.Fatal("entry expired before the 15s minimum TTL")
	}
	now = now.Add(2 * time.Second)
	if _, ok := cache.get("a.test", TypeA); ok {
		t.Fatal("entry should have expired after the 15s minimum TTL")
	}

	// Fill the cache and add one more: oldest entry is evicted.
	for _, host := range []string{"d.test", "e.test", "f.test"} {
		cache.put(host, TypeA, []DNSRecord{{Name: host, Type: TypeA, TTL: 300, Data: "203.0.113.2"}})
	}
	if cache.len() != 3 {
		t.Fatalf("cache length = %d, want 3", cache.len())
	}
	cache.put("g.test", TypeA, []DNSRecord{{Name: "g.test", Type: TypeA, TTL: 300, Data: "203.0.113.3"}})
	if cache.len() != 3 {
		t.Fatalf("cache length after eviction = %d, want 3", cache.len())
	}
	if cache.evictions == 0 {
		t.Error("expected at least one eviction")
	}
	if _, ok := cache.get("g.test", TypeA); !ok {
		t.Error("newest entry missing after eviction")
	}
}

func TestLookupIPUsesCacheOnRepeat(t *testing.T) {
	var mu sync.Mutex
	queries := 0
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		mu.Lock()
		queries++
		mu.Unlock()
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 120, Data: "203.0.113.10"}}
		case TypeAAAA:
			return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 120, Data: "2001:db8::1"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	ctx := context.Background()

	first, err := resolver.LookupIP(ctx, "cached.test")
	if err != nil || len(first) != 2 {
		t.Fatalf("first LookupIP = %v, %v", first, err)
	}
	mu.Lock()
	afterFirst := queries
	mu.Unlock()
	if afterFirst != 2 {
		t.Fatalf("queries after first lookup = %d, want 2 (A + AAAA)", afterFirst)
	}

	for i := 0; i < 5; i++ {
		ips, err := resolver.LookupIP(ctx, "cached.test")
		if err != nil || len(ips) != 2 || ips[0].String() != "203.0.113.10" || ips[1].String() != "2001:db8::1" {
			t.Fatalf("cached LookupIP = %v, %v", ips, err)
		}
	}
	mu.Lock()
	afterRepeat := queries
	mu.Unlock()
	if afterRepeat != afterFirst {
		t.Fatalf("repeat lookups issued %d extra DoH queries, want 0", afterRepeat-afterFirst)
	}
}

func TestLookupIPQueriesAAndAAAAInParallel(t *testing.T) {
	var mu sync.Mutex
	arrivals := map[int]time.Time{}
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		mu.Lock()
		arrivals[qtype] = time.Now()
		mu.Unlock()
		time.Sleep(60 * time.Millisecond)
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")

	started := time.Now()
	ips, err := resolver.LookupIP(context.Background(), "parallel.test")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) != 2 {
		t.Fatalf("LookupIP returned %d addresses, want 2: %v", len(ips), ips)
	}

	mu.Lock()
	aAt, haveA := arrivals[TypeA]
	aaaaAt, haveAAAA := arrivals[TypeAAAA]
	mu.Unlock()
	if !haveA || !haveAAAA {
		t.Fatalf("missing queries: A=%v AAAA=%v", haveA, haveAAAA)
	}
	gap := aAt.Sub(aaaaAt)
	if gap < 0 {
		gap = -gap
	}
	if gap > 25*time.Millisecond {
		t.Errorf("A and AAAA queries arrived %s apart; want concurrent queries", gap)
	}
	// Sequential 60ms + 60ms would take at least 120ms.
	if elapsed >= 115*time.Millisecond {
		t.Errorf("LookupIP took %s; parallel queries should finish near 60ms", elapsed)
	}
	if ips[0].String() != "203.0.113.10" || ips[1].String() != "2001:db8::1" {
		t.Errorf("order = %v, want A then AAAA", ips)
	}
}

func TestLookupIPGraceWindowReturnsWhenOneFamilyAnswers(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			// Slow AAAA response that arrives after the grace window.
			time.Sleep(400 * time.Millisecond)
			return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	started := time.Now()
	ips, err := resolver.LookupIP(context.Background(), "grace.test")
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) != 1 || ips[0].String() != "203.0.113.10" {
		t.Fatalf("ips = %v, want only the fast A record", ips)
	}
	if elapsed > 300*time.Millisecond {
		t.Errorf("LookupIP waited %s for the slow family; grace window did not apply", elapsed)
	}
}

func TestInterleaveAddressesAlternatesFamilies(t *testing.T) {
	ips := []net.IP{
		net.ParseIP("203.0.113.1"),
		net.ParseIP("203.0.113.2"),
		net.ParseIP("203.0.113.3"),
		net.ParseIP("2001:db8::1"),
		net.ParseIP("2001:db8::2"),
	}
	got := interleaveAddresses(ips)
	want := []string{"203.0.113.1", "2001:db8::1", "203.0.113.2", "2001:db8::2", "203.0.113.3"}
	if len(got) != len(want) {
		t.Fatalf("interleaved %d addresses, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("interleave[%d] = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestDialHappyEyeballsSkipsDeadAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	// The first address is an unroutable TEST-NET-1 address; the second is the
	// live loopback listener. Happy Eyeballs must return the live connection.
	ips := []net.IP{net.ParseIP("192.0.2.1"), net.ParseIP("127.0.0.1")}
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	started := time.Now()
	conn, err := dialHappyEyeballs(context.Background(), dialer, port, ips, 40*time.Millisecond)
	if err != nil {
		t.Fatalf("dialHappyEyeballs: %v", err)
	}
	defer conn.Close()
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Errorf("happy eyeballs took %s, expected fast fallback", elapsed)
	}
	if addr, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || !addr.IP.Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("connected to %v, want 127.0.0.1", conn.RemoteAddr())
	}
}

func TestDialHappyEyeballsAllFail(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // free the port so connections are refused

	_, port, _ := net.SplitHostPort(addr)
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("127.0.0.1")}
	dialer := &net.Dialer{Timeout: time.Second}
	if _, err := dialHappyEyeballs(context.Background(), dialer, port, ips, 10*time.Millisecond); err == nil {
		t.Fatal("expected all dial attempts to fail")
	}
}

func TestDialHappyEyeballsNoAddresses(t *testing.T) {
	dialer := &net.Dialer{Timeout: time.Second}
	if _, err := dialHappyEyeballs(context.Background(), dialer, "443", nil, 10*time.Millisecond); err == nil {
		t.Fatal("expected an error with no addresses")
	}
}

func TestCopyBufferedLargePayload(t *testing.T) {
	// Larger than the 256 KiB pooled buffer so the loop runs multiple times.
	payload := make([]byte, 3*relayBufferSize+123)
	for i := range payload {
		payload[i] = byte(i * 31)
	}
	var out strings.Builder
	n, err := copyBuffered(&out, strings.NewReader(string(payload)))
	if err != nil {
		t.Fatalf("copyBuffered: %v", err)
	}
	if n != int64(len(payload)) || out.String() != string(payload) {
		t.Fatalf("copied %d bytes, payload mismatch", n)
	}
}

func TestProxyBulkRelayIntegrity(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				_, _ = io.Copy(conn, conn)
				_ = conn.Close()
			}(c)
		}
	}()

	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.DoHURL = "http://127.0.0.1:1/dns-query"
	cfg.AutoDNS = false
	proxy, err := NewProxy(cfg, nil)
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = proxy.Serve(ctx, ln) }()
	defer ln.Close()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	target := echoLn.Addr().String()
	if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	status := make([]byte, 0, 64)
	buf := make([]byte, 1)
	for !strings.HasSuffix(string(status), "\r\n\r\n") {
		if _, err := conn.Read(buf); err != nil {
			t.Fatalf("read CONNECT response: %v", err)
		}
		status = append(status, buf[0])
	}
	if !strings.Contains(string(status), "200") {
		t.Fatalf("CONNECT response = %q", status)
	}

	const size = 1 << 20
	payload := make([]byte, size)
	for i := range payload {
		payload[i] = byte(i*7 + 3)
	}
	go func() {
		_, _ = conn.Write(payload)
	}()
	got := make([]byte, size)
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	for i := range got {
		if got[i] != payload[i] {
			t.Fatalf("relay corrupted byte %d: got %d want %d", i, got[i], payload[i])
		}
	}
}

func TestDoHTransportIsTunedForPooling(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if qtype == TypeA {
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		}
		return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	tr, ok := resolver.Client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("resolver transport = %T, want *http.Transport", resolver.Client.Transport)
	}
	if !tr.ForceAttemptHTTP2 || tr.MaxIdleConns < 32 || tr.MaxIdleConnsPerHost < 16 || tr.IdleConnTimeout < 90*time.Second {
		t.Errorf("HTTP transport is not tuned: h2=%v maxIdle=%d perHost=%d idle=%s", tr.ForceAttemptHTTP2, tr.MaxIdleConns, tr.MaxIdleConnsPerHost, tr.IdleConnTimeout)
	}
	if tr.DialContext == nil {
		t.Error("HTTP transport has no custom dialer for TCP_NODELAY / socket protection")
	}
	for i := 0; i < 3; i++ {
		if _, err := resolver.LookupIP(context.Background(), "pool.test"); err != nil {
			t.Fatalf("LookupIP: %v", err)
		}
	}
	// The protect wrapper must keep the same tuned transport.
	resolver.SetSocketProtector(func(fd int) bool { return true })
	tr2, ok := resolver.Client.Transport.(*http.Transport)
	if !ok || !tr2.ForceAttemptHTTP2 || tr2.MaxIdleConns < 32 || tr2.MaxIdleConnsPerHost < 16 {
		t.Errorf("protected transport is not tuned: %+v", resolver.Client.Transport)
	}
}

func TestParallelLookupsAreRaceFree(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if qtype == TypeA {
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		}
		return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ips, err := resolver.LookupIP(context.Background(), "race.test")
			if err != nil {
				errs <- err
				return
			}
			if len(ips) != 2 {
				errs <- errors.New("short lookup")
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent LookupIP: %v", err)
	}
}
