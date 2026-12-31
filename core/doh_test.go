package core

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type dohHandlerFunc func(name string, qtype int) (status int, answer []DNSRecord)

// newFakeDoHServer serves RFC 8484 wire-format (application/dns-message)
// responses over HTTP POST. It fails the test when a query is not a proper
// wire POST (wrong method, Content-Type, Accept or URL query parameters).
func newFakeDoHServer(t *testing.T, handler dohHandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dns-query" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			t.Errorf("DoH method = %q, want POST for RFC 8484 wire queries", r.Method)
			http.Error(w, "bad method", http.StatusMethodNotAllowed)
			return
		}
		if got := r.Header.Get("Content-Type"); got != "application/dns-message" {
			t.Errorf("DoH Content-Type = %q, want application/dns-message", got)
		}
		if got := r.Header.Get("Accept"); got != "application/dns-message" {
			t.Errorf("DoH Accept = %q, want application/dns-message", got)
		}
		if r.URL.RawQuery != "" {
			t.Errorf("wire DoH POST must not carry query parameters: %q", r.URL.RawQuery)
		}
		query, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil || len(query) < 12 {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		status, answer := handler(key.host, int(key.qtype))
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, status, answer))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// dnsWireResponse builds a DNS wire response for query echoing its question
// and carrying answer records (A, AAAA, CNAME, SVCB/HTTPS) with the given
// RCODE. Records whose data cannot be encoded are skipped.
func dnsWireResponse(query []byte, rcode int, answer []DNSRecord) []byte {
	_, qEnd, ok := parseDNSQuestion(query)
	if !ok || qEnd > len(query) {
		qEnd = 12
	}
	resp := make([]byte, 12, 128)
	copy(resp[0:2], query[0:2])
	rd := query[2] & 0x01
	resp[2] = 0x80 | rd // QR=1, copy RD
	resp[3] = 0x80 | byte(rcode&0x0F)
	binary.BigEndian.PutUint16(resp[4:6], 1) // QDCOUNT
	resp = append(resp, query[12:qEnd]...)

	var rrs [][]byte
	for _, rec := range answer {
		rdata, ok := encodeRecordRData(rec)
		if !ok {
			continue
		}
		var fixed [10]byte
		binary.BigEndian.PutUint16(fixed[0:2], uint16(rec.Type))
		binary.BigEndian.PutUint16(fixed[2:4], 1) // IN
		ttl := uint32(rec.TTL)
		binary.BigEndian.PutUint32(fixed[4:8], ttl)
		binary.BigEndian.PutUint16(fixed[8:10], uint16(len(rdata)))
		rr := append([]byte(nil), encodeDNSName(rec.Name)...)
		rr = append(rr, fixed[:]...)
		rr = append(rr, rdata...)
		rrs = append(rrs, rr)
	}
	binary.BigEndian.PutUint16(resp[6:8], uint16(len(rrs)))
	for _, rr := range rrs {
		resp = append(resp, rr...)
	}
	return resp
}

func encodeRecordRData(rec DNSRecord) ([]byte, bool) {
	switch rec.Type {
	case TypeA:
		ip := net.ParseIP(strings.TrimSpace(rec.Data))
		if ip == nil || ip.To4() == nil {
			return nil, false
		}
		return append([]byte(nil), ip.To4()...), true
	case TypeAAAA:
		ip := net.ParseIP(strings.TrimSpace(rec.Data))
		if ip == nil || ip.To4() != nil || ip.To16() == nil {
			return nil, false
		}
		return append([]byte(nil), ip.To16()...), true
	case TypeCNAME:
		return encodeDNSName(rec.Data), true
	case TypeSVCB, TypeHTTPS:
		return encodeSVCBPresentation(rec.Data)
	}
	return nil, false
}

// splitPresentationTokens splits SVCB presentation text on spaces, keeping
// quoted values together.
func splitPresentationTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// encodeSVCBPresentation converts SVCB/HTTPS presentation text such as
// `1 . alpn=h2 ech="AEn+..."` into RDATA bytes for the test server.
func encodeSVCBPresentation(text string) ([]byte, bool) {
	tokens := splitPresentationTokens(strings.TrimSpace(text))
	if len(tokens) < 2 {
		return nil, false
	}
	priority, err := strconv.Atoi(tokens[0])
	if err != nil || priority < 0 || priority > 0xFFFF {
		return nil, false
	}
	out := make([]byte, 2)
	binary.BigEndian.PutUint16(out, uint16(priority))
	if tokens[1] == "." {
		out = append(out, 0)
	} else {
		out = append(out, encodeDNSName(tokens[1])...)
	}
	for _, tok := range tokens[2:] {
		keyStr, val, hasVal := strings.Cut(tok, "=")
		var key uint16
		switch keyStr {
		case "mandatory":
			key = 0
		case "alpn":
			key = 1
		case "no-default-alpn":
			key = 2
		case "port":
			key = 3
		case "ipv4hint":
			key = 4
		case "ech":
			key = 5
		case "ipv6hint":
			key = 6
		default:
			continue
		}
		val = strings.TrimPrefix(strings.TrimSuffix(val, `"`), `"`)
		var rdata []byte
		switch key {
		case 1:
			for _, proto := range strings.Split(val, ",") {
				if proto == "" {
					continue
				}
				rdata = append(rdata, byte(len(proto)))
				rdata = append(rdata, proto...)
			}
		case 2:
		case 3:
			port, perr := strconv.Atoi(val)
			if perr != nil {
				return nil, false
			}
			rdata = []byte{byte(port >> 8), byte(port)}
		case 4:
			for _, part := range strings.Split(val, ",") {
				ip := net.ParseIP(strings.TrimSpace(part))
				if ip == nil || ip.To4() == nil {
					return nil, false
				}
				rdata = append(rdata, ip.To4()...)
			}
		case 5:
			raw, derr := base64.StdEncoding.DecodeString(val)
			if derr != nil {
				return nil, false
			}
			rdata = raw
		case 6:
			for _, part := range strings.Split(val, ",") {
				ip := net.ParseIP(strings.TrimSpace(part))
				if ip == nil || ip.To16() == nil {
					return nil, false
				}
				rdata = append(rdata, ip.To16()...)
			}
		default:
			if hasVal {
				rdata = []byte(val)
			}
		}
		var hdr [4]byte
		binary.BigEndian.PutUint16(hdr[0:2], key)
		binary.BigEndian.PutUint16(hdr[2:4], uint16(len(rdata)))
		out = append(out, hdr[:]...)
		out = append(out, rdata...)
	}
	return out, true
}

// wireDoHServerHandler adapts a (name, qtype) handler to a raw wire request
// handler, for ad-hoc httptest servers in tests that need custom delays.
func wireDoHHandler(t *testing.T, handler dohHandlerFunc) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("DoH method = %q, want POST", r.Method)
			http.Error(w, "bad method", http.StatusMethodNotAllowed)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/dns-message" {
			t.Errorf("DoH Content-Type = %q, want application/dns-message", ct)
		}
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		status, answer := handler(key.host, int(key.qtype))
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, status, answer))
	}
}

func TestDoHResolverQueryAndLookupIP(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if name != "example.test" {
			return 3, nil
		}
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")

	records, err := resolver.Query(context.Background(), "example.test", TypeA)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(records) != 1 || records[0].Data != "203.0.113.10" {
		t.Fatalf("Query records = %+v", records)
	}

	// A is already in the fresh cache, so LookupIP answers immediately with
	// it while the missing AAAA family is filled in the background. Once the
	// background fill lands, the next lookup returns both families (A first).
	ips, err := resolver.LookupIP(context.Background(), "example.test")
	if err != nil {
		t.Fatalf("LookupIP: %v", err)
	}
	if len(ips) != 1 || ips[0].String() != "203.0.113.10" {
		t.Fatalf("fast revisit LookupIP = %v, want the cached A only", ips)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		ips, err = resolver.LookupIP(context.Background(), "example.test")
		if err != nil {
			t.Fatalf("LookupIP: %v", err)
		}
		if len(ips) == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(ips) != 2 {
		t.Fatalf("LookupIP returned %d addresses, want 2: %v", len(ips), ips)
	}
	if ips[0].String() != "203.0.113.10" || ips[1].String() != "2001:db8::1" {
		t.Errorf("LookupIP addresses = %v", ips)
	}
}

func TestDoHResolverLiteralIPSkipsQuery(t *testing.T) {
	queries := 0
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		queries++
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")

	for _, literal := range []string{"127.0.0.1", "::1", "[::1]"} {
		ips, err := resolver.LookupIP(context.Background(), literal)
		if err != nil {
			t.Fatalf("LookupIP(%q): %v", literal, err)
		}
		if len(ips) != 1 {
			t.Fatalf("LookupIP(%q) = %v, want one IP", literal, ips)
		}
	}
	if queries != 0 {
		t.Errorf("literal IPs triggered %d DoH queries, want 0", queries)
	}
}

func TestDoHResolverErrors(t *testing.T) {
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		switch name {
		case "nxdomain.test":
			return 3, nil
		case "empty.test":
			return 0, nil
		default:
			return 0, []DNSRecord{{Name: name, Type: qtype, TTL: 60, Data: "not-an-ip"}}
		}
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")

	_, err := resolver.Query(context.Background(), "nxdomain.test", TypeA)
	var dnsErr *DNSError
	if !errors.As(err, &dnsErr) || dnsErr.RCode != 3 {
		t.Fatalf("expected DNSError rcode 3, got %v", err)
	}
	if _, err := resolver.Query(context.Background(), "", TypeA); err == nil {
		t.Error("empty DNS name should fail")
	}
	if _, err := resolver.LookupIP(context.Background(), "empty.test"); err == nil {
		t.Error("LookupIP with no addresses should fail")
	}
	if _, err := resolver.LookupIP(context.Background(), "junk.test"); err == nil {
		t.Error("LookupIP with unparsable answers should fail")
	}

	bad := NewDoHResolver(srv.URL + "/wrong-path")
	if _, err := bad.Query(context.Background(), "example.test", TypeA); err == nil {
		t.Error("non-200 DoH response should fail")
	}
	invalid := NewDoHResolver("://bad-url")
	if _, err := invalid.Query(context.Background(), "example.test", TypeA); err == nil {
		t.Error("invalid DoH URL should fail")
	}
}

func TestDoHBootstrapAddress(t *testing.T) {
	cases := []struct {
		addr string
		want string
		ok   bool
	}{
		{"cloudflare-dns.com:443", "1.1.1.1:443", true},
		{"CLOUDFLARE-DNS.COM:443", "1.1.1.1:443", true},
		{"dns.google:443", "8.8.8.8:443", true},
		{"dns.quad9.net:443", "9.9.9.9:443", true},
		{"one.one.one.one:443", "1.1.1.1:443", true},
		{"1.1.1.1:443", "", false},
		{"example.com:443", "", false},
		{"dns.google", "", false},
	}
	for _, tc := range cases {
		got, ok := dohBootstrapAddress(tc.addr)
		if ok != tc.ok || got != tc.want {
			t.Errorf("dohBootstrapAddress(%q) = (%q, %v), want (%q, %v)", tc.addr, got, ok, tc.want, tc.ok)
		}
	}
}
