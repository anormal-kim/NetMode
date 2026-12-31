package core

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// buildTypedWireQuery builds a minimal DNS wire query with the given ID, name
// and qtype (class IN).
func buildTypedWireQuery(id uint16, name string, qtype uint16) []byte {
	q := make([]byte, 12, 12+len(name)+8)
	binary.BigEndian.PutUint16(q[0:2], id)
	binary.BigEndian.PutUint16(q[2:4], 0x0100) // RD
	binary.BigEndian.PutUint16(q[4:6], 1)      // QDCOUNT
	for _, label := range strings.Split(name, ".") {
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0x00)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[0:2], qtype)
	binary.BigEndian.PutUint16(tail[2:4], 1) // IN
	return append(q, tail[:]...)
}

func TestEmbeddedBlocklistLoadsAndMatches(t *testing.T) {
	size := BlocklistSize()
	if size < 100000 {
		t.Fatalf("blocklist size = %d, want the embedded ShadowWhisperer snapshot (>100k domains)", size)
	}
	b := NewAdBlocker(true)
	if !b.Match("00px.com.br") {
		t.Fatal("expected 00px.com.br (Ads list) to match")
	}
	if !b.Match("SUB.00px.com.br.") {
		t.Fatal("expected subdomain with trailing dot to match via parent walk")
	}
	if b.Match("not00px.com.br") {
		t.Fatal("suffix lookalike must not match")
	}
	if b.Match("example.com") {
		t.Fatal("example.com must not be blocked")
	}
	if b.Match("127.0.0.1") || b.Match("::1") {
		t.Fatal("literal IP addresses must never be blocked")
	}
	if b.BlockedCount() != 0 {
		t.Fatalf("Match must not count hits, count = %d", b.BlockedCount())
	}
	if !b.ShouldBlock("00px.com.br") {
		t.Fatal("ShouldBlock should match")
	}
	if b.BlockedCount() != 1 {
		t.Fatalf("BlockedCount after one hit = %d, want 1", b.BlockedCount())
	}
	b.SetEnabled(false)
	if b.ShouldBlock("00px.com.br") {
		t.Fatal("disabled blocker must not block")
	}
	if b.BlockedCount() != 1 {
		t.Fatalf("disabled lookup changed count to %d", b.BlockedCount())
	}
	b.SetEnabled(true)
	if !b.ShouldBlock("00px.com.br") || b.BlockedCount() != 2 {
		t.Fatalf("re-enabled blocker: count = %d, want 2", b.BlockedCount())
	}
	b.ResetCount()
	if b.BlockedCount() != 0 {
		t.Fatalf("ResetCount left %d", b.BlockedCount())
	}
}

func TestBlockedDNSResponseWire(t *testing.T) {
	// A query: 0.0.0.0 with TTL 60 and the query's ID preserved.
	q := buildTypedWireQuery(0xBEEF, "ads.00px.com.br", TypeA)
	resp := BlockedDNSResponse(q)
	if resp == nil {
		t.Fatal("BlockedDNSResponse returned nil")
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0xBEEF {
		t.Errorf("transaction ID = %#x, want 0xBEEF", binary.BigEndian.Uint16(resp[0:2]))
	}
	if resp[2]&0x80 == 0 {
		t.Error("QR bit not set")
	}
	if rcode := resp[3] & 0x0F; rcode != 0 {
		t.Errorf("rcode = %d, want NOERROR", rcode)
	}
	if an := binary.BigEndian.Uint16(resp[6:8]); an != 1 {
		t.Fatalf("ANCOUNT = %d, want 1", an)
	}
	// Header(12) + question + answer name ptr(2) + type/class(4) + ttl(4) + rdlen(2) + rdata(4)
	// Locate the answer by parsing the question end.
	_, off, ok := parseDNSQuestion(resp)
	if !ok {
		t.Fatal("could not parse question in response")
	}
	if resp[off] != 0xC0 || resp[off+1] != 0x0C {
		t.Fatalf("answer name is not a pointer to offset 12")
	}
	off += 2
	if got := binary.BigEndian.Uint16(resp[off : off+2]); got != TypeA {
		t.Errorf("answer type = %d, want A", got)
	}
	if ttl := binary.BigEndian.Uint32(resp[off+4 : off+8]); ttl != AdBlockTTL {
		t.Errorf("TTL = %d, want %d", ttl, AdBlockTTL)
	}
	if rdlen := binary.BigEndian.Uint16(resp[off+8 : off+10]); rdlen != 4 {
		t.Fatalf("RDLENGTH = %d, want 4", rdlen)
	}
	rdata := resp[off+10 : off+14]
	for i, v := range rdata {
		if v != 0 {
			t.Fatalf("A rdata byte %d = %d, want 0.0.0.0", i, v)
		}
	}

	// AAAA query: 16 zero bytes (::).
	q6 := buildTypedWireQuery(0x1111, "ads.00px.com.br", TypeAAAA)
	resp6 := BlockedDNSResponse(q6)
	if len(resp6) == 0 {
		t.Fatal("empty AAAA response")
	}
	_, off6, _ := parseDNSQuestion(resp6)
	off6 += 2
	if got := binary.BigEndian.Uint16(resp6[off6 : off6+2]); got != TypeAAAA {
		t.Errorf("answer type = %d, want AAAA", got)
	}
	if rdlen := binary.BigEndian.Uint16(resp6[off6+8 : off6+10]); rdlen != 16 {
		t.Fatalf("AAAA RDLENGTH = %d, want 16", rdlen)
	}
	for i, v := range resp6[off6+10 : off6+26] {
		if v != 0 {
			t.Fatalf("AAAA rdata byte %d = %d, want ::", i, v)
		}
	}

	// HTTPS (type 65) query: empty NOERROR so clients stop retrying.
	q65 := buildTypedWireQuery(0x2222, "ads.00px.com.br", TypeHTTPS)
	resp65 := BlockedDNSResponse(q65)
	if binary.BigEndian.Uint16(resp65[6:8]) != 0 {
		t.Errorf("HTTPS ANCOUNT = %d, want 0", binary.BigEndian.Uint16(resp65[6:8]))
	}
	if resp65[3]&0x0F != 0 {
		t.Errorf("HTTPS rcode = %d, want NOERROR", resp65[3]&0x0F)
	}

	// DNSQuestionName extracts the name and qtype from the raw query.
	name, qtype, ok := DNSQuestionName(q)
	if !ok || name != "ads.00px.com.br" || qtype != TypeA {
		t.Errorf("DNSQuestionName = %q, %d, %v", name, qtype, ok)
	}
}

func TestResolverBlocksDomainWithoutNetwork(t *testing.T) {
	var queries atomic.Int64
	srv := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		queries.Add(1)
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			return 0, []DNSRecord{{Name: name, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		return 0, nil
	})
	resolver := NewDoHResolver(srv.URL + "/dns-query")
	blocker := NewAdBlocker(true)
	resolver.SetAdBlocker(blocker)
	ctx := context.Background()

	records, err := resolver.Query(ctx, "00px.com.br", TypeA)
	if err != nil {
		t.Fatalf("blocked Query: %v", err)
	}
	if len(records) != 1 || records[0].Data != AdBlockSinkIPv4 || records[0].TTL != AdBlockTTL {
		t.Fatalf("blocked A records = %+v, want 0.0.0.0 TTL 60", records)
	}
	records6, err := resolver.Query(ctx, "sub.00px.com.br", TypeAAAA)
	if err != nil || len(records6) != 1 || records6[0].Data != AdBlockSinkIPv6 {
		t.Fatalf("blocked AAAA records = %+v, %v; want ::", records6, err)
	}
	ips, err := resolver.LookupIP(ctx, "00px.com.br")
	if err != nil || len(ips) != 2 || !ips[0].Equal(net.IPv4zero) || !ips[1].Equal(net.IPv6zero) {
		t.Fatalf("blocked LookupIP = %v, %v; want 0.0.0.0 and ::", ips, err)
	}
	wire, err := resolver.QueryWire(ctx, buildTypedWireQuery(0x7777, "ads.00px.com.br", TypeA))
	if err != nil || len(wire) < 12 || binary.BigEndian.Uint16(wire[6:8]) != 1 {
		t.Fatalf("blocked QueryWire = %x, %v", wire, err)
	}
	if got := queries.Load(); got != 0 {
		t.Fatalf("blocked domains reached the network (%d DoH queries)", got)
	}
	if got := blocker.BlockedCount(); got != 4 {
		t.Fatalf("blocked count = %d, want 4 (A, AAAA, LookupIP, wire)", got)
	}

	// Disabling blocking lets the same name through to the resolver.
	blocker.SetEnabled(false)
	records, err = resolver.Query(ctx, "00px.com.br", TypeA)
	if err != nil || len(records) != 1 || records[0].Data != "203.0.113.10" {
		t.Fatalf("unblocked Query = %+v, %v; want real answer", records, err)
	}
	if queries.Load() == 0 {
		t.Fatal("unblocked query did not reach the DoH server")
	}
}

func TestProxyBlocksConnectAndCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		if key, _, ok := parseDNSQuestion(query); ok && strings.Contains(key.host, "00px") {
			t.Error("blocked CONNECT target should never be resolved or dialed")
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AutoDNS = false
	cfg.DoHURL = srv.URL + "/dns-query"
	cfg.AdBlock = true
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
		t.Fatalf("dial proxy: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("CONNECT ads.00px.com.br:443 HTTP/1.1\r\nHost: ads.00px.com.br:443\r\n\r\n")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	sc := bufio.NewScanner(conn)
	sc.Scan()
	status := sc.Text()
	if !strings.Contains(status, "403") {
		t.Fatalf("blocked CONNECT status line = %q, want 403 Forbidden", status)
	}
	if got := proxy.BlockedCount(); got != 1 {
		t.Fatalf("proxy BlockedCount = %d, want 1", got)
	}
}

func TestProbeBlocklistLocalOnly(t *testing.T) {
	if !ProbeBlocklist(AdBlockProbeDomain) {
		t.Fatalf("ProbeBlocklist(%q) = false, want true", AdBlockProbeDomain)
	}
	if ProbeBlocklist("example.com") {
		t.Fatal("ProbeBlocklist(example.com) = true, want false")
	}
	on := NewAdBlocker(true)
	off := NewAdBlocker(false)
	if !on.Probe(AdBlockProbeDomain) {
		t.Fatal("enabled blocker should probe the ad domain as blocked")
	}
	if off.Probe(AdBlockProbeDomain) {
		t.Fatal("disabled blocker must not report blocked")
	}
	if on.BlockedCount() != 0 || off.BlockedCount() != 0 {
		t.Fatalf("probe touched the blocked counter: on=%d off=%d", on.BlockedCount(), off.BlockedCount())
	}
	if BlocklistSize() < 100000 {
		t.Fatalf("BlocklistSize() = %d, want the embedded list loaded", BlocklistSize())
	}
}
