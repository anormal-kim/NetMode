package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DNS record type numbers used by NetMode.
const (
	TypeA     = 1
	TypeAAAA  = 28
	TypeSVCB  = 64
	TypeHTTPS = 65
)

// DNSRecord is one answer record from a DNS-over-HTTPS JSON query.
type DNSRecord struct {
	Name string `json:"name"`
	Type int    `json:"type"`
	TTL  int    `json:"ttl"`
	Data string `json:"data"`
}

// DNSError reports a non-zero DNS response code (for example NXDOMAIN = 3).
type DNSError struct {
	Name  string
	Type  int
	RCode int
}

func (e *DNSError) Error() string {
	return fmt.Sprintf("DNS query for %s (type %d) failed with rcode %d (%s)", e.Name, e.Type, e.RCode, rcodeName(e.RCode))
}

func rcodeName(rcode int) string {
	switch rcode {
	case 0:
		return "NOERROR"
	case 1:
		return "FORMERR"
	case 2:
		return "SERVFAIL"
	case 3:
		return "NXDOMAIN"
	case 4:
		return "NOTIMP"
	case 5:
		return "REFUSED"
	default:
		return "UNKNOWN"
	}
}

type dohJSONResponse struct {
	Status int         `json:"Status"`
	Answer []DNSRecord `json:"Answer"`
}

// DoHResolver queries DNS records over HTTPS using the RFC 8484 JSON API
// (application/dns-json, as served by Cloudflare, Google and Quad9).
type DoHResolver struct {
	Endpoint string
	Client   *http.Client

	cacheOnce     sync.Once
	cache         *dnsCache
	wireCacheOnce sync.Once
	wireCache     *dnsWireCache
}

// LookupGraceWindow is how long LookupIP waits for the other address family
// (A or AAAA) after one family has already produced usable addresses.
const LookupGraceWindow = 30 * time.Millisecond

// NewDoHResolver creates a resolver for the given JSON DoH endpoint. Its HTTP
// client keeps a pool of keep-alive connections (HTTP/2 when offered) so
// repeat DoH queries do not pay a new TCP/TLS handshake.
func NewDoHResolver(endpoint string) *DoHResolver {
	return &DoHResolver{
		Endpoint: endpoint,
		Client: &http.Client{
			Timeout:   8 * time.Second,
			Transport: newDoHTransport(nil),
		},
		cache: newDNSCache(DNSCacheMaxEntries),
	}
}

// newDoHTransport builds a tuned HTTP transport for DoH queries. When protect
// is non-nil every outbound socket is handed to it before connecting.
func newDoHTransport(protect func(fd int) bool) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   protectControl(protect),
	}
	dialContext := func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			if alt, ok := dohBootstrapAddress(addr); ok {
				conn, err = dialer.DialContext(ctx, network, alt)
			}
		}
		if err != nil {
			return nil, err
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
			_ = tc.SetKeepAlive(true)
			_ = tc.SetKeepAlivePeriod(30 * time.Second)
		}
		return conn, nil
	}
	return &http.Transport{
		DialContext:           dialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// dohBootstrapIPs maps the built-in DoH endpoints' host names to their
// anycast IP addresses. They are only used when the system resolver (or the
// first dial) fails, for example while a full-device tunnel owns the device's
// DNS. TLS still verifies the certificate against the original host name.
var dohBootstrapIPs = map[string][]string{
	"cloudflare-dns.com": {"1.1.1.1", "1.0.0.1"},
	"one.one.one.one":    {"1.1.1.1", "1.0.0.1"},
	"dns.google":         {"8.8.8.8", "8.8.4.4"},
	"dns.quad9.net":      {"9.9.9.9", "149.112.112.112"},
}

// dohBootstrapAddress returns host:port with the host replaced by a known
// anycast IP when addr's host is a bootstrap-able DoH host name.
func dohBootstrapAddress(addr string) (string, bool) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) != nil {
		return "", false
	}
	ips, ok := dohBootstrapIPs[strings.ToLower(host)]
	if !ok || len(ips) == 0 {
		return "", false
	}
	return net.JoinHostPort(ips[0], port), true
}

// SetSocketProtector replaces the resolver's HTTP client with one whose
// outbound sockets are passed to protect before they connect. A nil protect
// function leaves the resolver unchanged.
func (r *DoHResolver) SetSocketProtector(protect func(fd int) bool) {
	control := protectControl(protect)
	if control == nil {
		return
	}
	r.Client = &http.Client{
		Timeout:   8 * time.Second,
		Transport: newDoHTransport(protect),
	}
}

func (r *DoHResolver) dnsCache() *dnsCache {
	r.cacheOnce.Do(func() {
		if r.cache == nil {
			r.cache = newDNSCache(DNSCacheMaxEntries)
		}
	})
	return r.cache
}

func (r *DoHResolver) dnsWireCache() *dnsWireCache {
	r.wireCacheOnce.Do(func() {
		if r.wireCache == nil {
			r.wireCache = newDNSWireCache(DNSCacheMaxEntries)
		}
	})
	return r.wireCache
}

// Query asks the DoH endpoint for records of qtype belonging to name.
// Successful answers are cached in memory for their (clamped) TTL.
func (r *DoHResolver) Query(ctx context.Context, name string, qtype int) ([]DNSRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("empty DNS name")
	}
	cache := r.dnsCache()
	if cached, ok := cache.get(name, qtype); ok {
		return cached, nil
	}

	u, err := url.Parse(r.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid DoH URL: %w", err)
	}
	q := u.Query()
	q.Set("name", name)
	q.Set("type", strconv.Itoa(qtype))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")

	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("DoH query for %s (type %d): %w", name, qtype, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read DoH response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH server returned HTTP %d", resp.StatusCode)
	}

	var out dohJSONResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode DoH JSON response: %w", err)
	}
	if out.Status != 0 {
		return nil, &DNSError{Name: name, Type: qtype, RCode: out.Status}
	}
	if len(out.Answer) > 0 {
		cache.put(name, qtype, out.Answer)
	}
	return out.Answer, nil
}

type lookupResult struct {
	qtype   int
	records []DNSRecord
	err     error
}

// LookupIP resolves host to A and AAAA addresses. Literal IP addresses are
// returned unchanged without a network query. The two queries run in parallel
// and a cached answer returns without touching the network.
func (r *DoHResolver) LookupIP(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}

	lookupCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	qtypes := []int{TypeA, TypeAAAA}
	ch := make(chan lookupResult, len(qtypes))
	for _, qt := range qtypes {
		go func(qtype int) {
			records, err := r.Query(lookupCtx, host, qtype)
			ch <- lookupResult{qtype: qtype, records: records, err: err}
		}(qt)
	}

	perType := make(map[int][]net.IP, len(qtypes))
	var firstErr error
	gotAddresses := false
	var grace <-chan time.Time
	var graceTimer *time.Timer
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()

	for pending := len(qtypes); pending > 0; {
		select {
		case res := <-ch:
			pending--
			if res.err != nil {
				if firstErr == nil {
					firstErr = res.err
				}
				continue
			}
			for _, rec := range res.records {
				if ip := net.ParseIP(strings.TrimSpace(rec.Data)); ip != nil {
					perType[res.qtype] = append(perType[res.qtype], ip)
				}
			}
			if len(perType[res.qtype]) > 0 {
				gotAddresses = true
				if grace == nil && pending > 0 {
					graceTimer = time.NewTimer(LookupGraceWindow)
					grace = graceTimer.C
				}
			}
		case <-grace:
			pending = 0
		case <-ctx.Done():
			if gotAddresses {
				pending = 0
				break
			}
			return nil, ctx.Err()
		}
		if gotAddresses && pending == 0 {
			break
		}
	}

	var ips []net.IP
	for _, qt := range qtypes {
		ips = append(ips, perType[qt]...)
	}
	if len(ips) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("no A/AAAA records found for %s", host)
	}
	return ips, nil
}
