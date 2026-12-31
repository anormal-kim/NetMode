package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// wireRequestRecord captures what a provider actually received.
type wireRequestRecord struct {
	method      string
	path        string
	rawQuery    string
	contentType string
	accept      string
	host        string
	qtype       uint16
	rd          bool
	body        []byte
}

func (s *providerServer) snapshot() []wireRequestRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]wireRequestRecord(nil), s.records...)
}

type providerServer struct {
	mu      sync.Mutex
	records []wireRequestRecord
	hits    atomic.Int64
	url     string
}

func newNamedProviderServer(t *testing.T, answerIP string, delay time.Duration) *providerServer {
	t.Helper()
	ps := &providerServer{}
	ps.records = nil
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ps.hits.Add(1)
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		ps.mu.Lock()
		ps.records = append(ps.records, wireRequestRecord{
			method:      r.Method,
			path:        r.URL.Path,
			rawQuery:    r.URL.RawQuery,
			contentType: r.Header.Get("Content-Type"),
			accept:      r.Header.Get("Accept"),
			host:        key.host,
			qtype:       key.qtype,
			rd:          len(query) >= 4 && query[2]&0x01 == 1,
			body:        append([]byte(nil), query...),
		})
		ps.mu.Unlock()
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return
			}
		}
		answer := []DNSRecord{}
		switch key.qtype {
		case TypeA:
			answer = append(answer, DNSRecord{Name: key.host, Type: TypeA, TTL: 60, Data: answerIP})
		case TypeAAAA:
			answer = append(answer, DNSRecord{Name: key.host, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"})
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, answer))
	}))
	t.Cleanup(srv.Close)
	ps.url = srv.URL + "/dns-query"
	return ps
}

// TestBuiltinDoHProvidersRaceWithIdenticalWireQueries proves that the
// Cloudflare, Google and Quad9 pool endpoints all receive the same standard
// RFC 8484 wire-format query (POST, application/dns-message, no URL query
// parameters) and that the fastest responder wins the race.
func TestBuiltinDoHProvidersRaceWithIdenticalWireQueries(t *testing.T) {
	wantURLs := map[string]string{
		"Cloudflare": "https://cloudflare-dns.com/dns-query",
		"Google":     "https://dns.google/dns-query",
		"Quad9":      "https://dns.quad9.net/dns-query",
	}
	if len(BuiltinDoHServers) != 3 {
		t.Fatalf("built-in pool size = %d, want 3", len(BuiltinDoHServers))
	}
	for _, srv := range BuiltinDoHServers {
		if wantURLs[srv.Name] != srv.URL {
			t.Errorf("built-in %s URL = %q, want %q", srv.Name, srv.URL, wantURLs[srv.Name])
		}
	}

	cloudflare := newNamedProviderServer(t, "203.0.113.31", 20*time.Millisecond)
	google := newNamedProviderServer(t, "203.0.113.32", 120*time.Millisecond)
	quad9 := newNamedProviderServer(t, "203.0.113.33", 240*time.Millisecond)

	resolver := NewDoHResolver("https://manual.invalid/dns-query")
	resolver.EnableAutoDNS([]DoHServer{
		{Name: "Cloudflare", URL: cloudflare.url},
		{Name: "Google", URL: google.url},
		{Name: "Quad9", URL: quad9.url},
	})

	started := time.Now()
	records, err := resolver.Query(context.Background(), "wire-race.example", TypeA)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if elapsed := time.Since(started); elapsed >= 120*time.Millisecond {
		t.Errorf("race waited %s, want the fastest (Cloudflare) answer without waiting for Google/Quad9", elapsed)
	}
	// The loser requests must have been dispatched (and then canceled) so the
	// three providers really competed with the same wire query.
	deadline := time.Now().Add(2 * time.Second)
	for (google.hits.Load() == 0 || quad9.hits.Load() == 0) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(records) != 1 || records[0].Data != "203.0.113.31" {
		t.Fatalf("Query records = %+v, want Cloudflare answer 203.0.113.31", records)
	}
	if st := resolver.ActiveDNS(); !st.Auto || st.Name != "Cloudflare" || st.URL != cloudflare.url {
		t.Fatalf("ActiveDNS() = %+v, want Cloudflare/%s", st, cloudflare.url)
	}

	var reference []byte
	for name, ps := range map[string]*providerServer{"Cloudflare": cloudflare, "Google": google, "Quad9": quad9} {
		recs := ps.snapshot()
		if len(recs) == 0 {
			t.Fatalf("%s never received the wire query", name)
		}
		rec := recs[0]
		if rec.method != http.MethodPost {
			t.Errorf("%s method = %q, want POST", name, rec.method)
		}
		if rec.contentType != "application/dns-message" || rec.accept != "application/dns-message" {
			t.Errorf("%s Content-Type/Accept = %q/%q, want application/dns-message", name, rec.contentType, rec.accept)
		}
		if rec.rawQuery != "" || !strings.HasSuffix(rec.path, "/dns-query") {
			t.Errorf("%s URL path = %q?%q, want the bare /dns-query endpoint", name, rec.path, rec.rawQuery)
		}
		if rec.host != "wire-race.example" || rec.qtype != TypeA || !rec.rd {
			t.Errorf("%s question = %s/type %d rd=%v, want wire-race.example/type 1 rd=true", name, rec.host, rec.qtype, rec.rd)
		}
		// All three providers must receive byte-identical wire queries.
		// Only the transaction ID may differ between connections, so compare
		// everything after the first two bytes.
		if reference == nil {
			reference = rec.body
		} else if len(rec.body) != len(reference) || string(rec.body[2:]) != string(reference[2:]) {
			t.Errorf("%s wire query differs from the other providers:\n got  %x\n want %x", name, rec.body, reference)
		}
	}

	// LookupIP (the proxy's resolution path) also uses wire format.
	ips, err := resolver.LookupIP(context.Background(), "wire-lookup.example")
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) == 0 || ips[0].String() != "203.0.113.31" {
		t.Fatalf("LookupIP = %v, want the fastest resolver answer", ips)
	}
	for name, ps := range map[string]*providerServer{"Cloudflare": cloudflare, "Google": google, "Quad9": quad9} {
		sawA := false
		for _, rec := range ps.snapshot() {
			if rec.host == "wire-lookup.example" && rec.qtype == TypeA && rec.method == http.MethodPost && rec.contentType == "application/dns-message" {
				sawA = true
			}
		}
		if !sawA && name == "Cloudflare" {
			t.Errorf("Cloudflare did not receive the LookupIP A wire query")
		}
	}
}

func TestEncodeDNSQueryAndParseWireRecords(t *testing.T) {
	query, err := encodeDNSQuery("Example.COM.", TypeA)
	if err != nil {
		t.Fatalf("encodeDNSQuery: %v", err)
	}
	if len(query) < 12+13+4 {
		t.Fatalf("query too short: %d bytes", len(query))
	}
	if query[2]&0x01 != 1 {
		t.Errorf("RD bit = 0, want 1")
	}
	key, _, ok := parseDNSQuestion(query)
	if !ok || key.host != "example.com" || key.qtype != TypeA || key.qclass != 1 {
		t.Fatalf("parseDNSQuestion = %+v ok=%v", key, ok)
	}
	if _, err := encodeDNSQuery("", TypeA); err == nil {
		t.Error("empty name should fail to encode")
	}
	if _, err := encodeDNSQuery("bad..name", TypeA); err == nil {
		t.Error("empty label should fail to encode")
	}

	answer := []DNSRecord{
		{Name: "example.com", Type: TypeCNAME, TTL: 300, Data: "cdn.example.net"},
		{Name: "cdn.example.net", Type: TypeA, TTL: 60, Data: "203.0.113.7"},
		{Name: "cdn.example.net", Type: TypeAAAA, TTL: 60, Data: "2001:db8::7"},
		{Name: "cdn.example.net", Type: TypeHTTPS, TTL: 60, Data: `1 . alpn=h2 ech="AEn+ZmFrZWNvbmZpZw=="`},
	}
	resp := dnsWireResponse(query, 0, answer)
	rcode, records, err := parseWireRecords(resp)
	if err != nil || rcode != 0 {
		t.Fatalf("parseWireRecords rcode=%d err=%v", rcode, err)
	}
	if len(records) != 4 {
		t.Fatalf("parsed %d records, want 4: %+v", len(records), records)
	}
	if records[0].Type != TypeCNAME || records[0].Data != "cdn.example.net" {
		t.Errorf("CNAME record = %+v", records[0])
	}
	if records[1].Data != "203.0.113.7" || records[2].Data != "2001:db8::7" {
		t.Errorf("address records = %+v %+v", records[1], records[2])
	}
	if records[3].Type != TypeHTTPS {
		t.Fatalf("HTTPS record missing: %+v", records[3])
	}
	cfg, ok := ParseECHFromHTTPSRecord(records[3].Data)
	if !ok || cfg != "AEn+ZmFrZWNvbmZpZw==" {
		t.Errorf("HTTPS presentation = %q (ech=%q ok=%v), want alpn=h2 ech parsed", records[3].Data, cfg, ok)
	}
	if !strings.Contains(records[3].Data, "alpn=h2") {
		t.Errorf("HTTPS presentation lost alpn: %q", records[3].Data)
	}

	// NXDOMAIN response carries rcode 3 and no answers.
	nx := dnsWireResponse(query, 3, nil)
	rcode, records, err = parseWireRecords(nx)
	if err != nil || rcode != 3 || len(records) != 0 {
		t.Errorf("NXDOMAIN parse rcode=%d records=%d err=%v", rcode, len(records), err)
	}
}

// TestQueryWireFormatEndToEnd drives Query and LookupIP through a wire-only
// server that rejects anything but application/dns-message, checks the
// proxy-mode result records and confirms CNAME inspection and ad blocking
// still work on the decoded wire answers.
func TestQueryWireFormatEndToEnd(t *testing.T) {
	var jsonRequests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.Header.Get("Accept") == "application/dns-json" || r.Method != http.MethodPost {
			jsonRequests.Add(1)
			http.Error(w, "JSON DoH is not supported here", http.StatusNotAcceptable)
			return
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		var answer []DNSRecord
		switch key.host {
		case "wire.example":
			if key.qtype == TypeA {
				answer = []DNSRecord{{Name: key.host, Type: TypeCNAME, TTL: 60, Data: "www.google-analytics.com"}, {Name: "www.google-analytics.com", Type: TypeA, TTL: 60, Data: "203.0.113.50"}}
			}
			if key.qtype == TypeAAAA {
				answer = []DNSRecord{{Name: key.host, Type: TypeAAAA, TTL: 60, Data: "2001:db8::50"}}
			}
		case "clean.example":
			if key.qtype == TypeA {
				answer = []DNSRecord{{Name: key.host, Type: TypeA, TTL: 60, Data: "203.0.113.60"}}
			}
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, answer))
	}))
	defer srv.Close()

	resolver := NewDoHResolver(srv.URL + "/dns-query")
	resolver.SetAdBlocker(NewAdBlocker(true))

	// Clean host: records come from the decoded wire answer and LookupIP sees
	// the address.
	records, err := resolver.Query(context.Background(), "clean.example", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != "203.0.113.60" {
		t.Fatalf("clean Query = %+v, %v", records, err)
	}
	ips, err := resolver.LookupIP(context.Background(), "clean.example")
	if err != nil || len(ips) == 0 || ips[0].String() != "203.0.113.60" {
		t.Fatalf("clean LookupIP = %v, %v", ips, err)
	}

	// CNAME cloaking target on the Tracking list is still blocked after the
	// wire decode (sinkhole 0.0.0.0).
	records, err = resolver.Query(context.Background(), "wire.example", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != AdBlockSinkIPv4 {
		t.Fatalf("CNAME-blocked wire Query = %+v, %v; want 0.0.0.0", records, err)
	}

	// Ad-blocked host never reaches DoH.
	records, err = resolver.Query(context.Background(), "ads.00px.com.br", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != AdBlockSinkIPv4 {
		t.Fatalf("ad-blocked wire Query = %+v, %v; want 0.0.0.0", records, err)
	}
	if jsonRequests.Load() != 0 {
		t.Errorf("%d requests used the legacy JSON DoH format; all queries must use application/dns-message", jsonRequests.Load())
	}
}
