package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DNS record type numbers used by NetMode.
const (
	TypeA     = 1
	TypeAAAA  = 28
	TypeSVCB  = 64
	TypeHTTPS = 65
)

// Real-time DNS switching tuning.
const (
	// autoDNSProbeName is the lightweight name used to race the built-in DoH
	// resolvers (Prewarm, RefreshAutoDNS and background stale refreshes).
	autoDNSProbeName = "example.com"
	// autoDNSFreshFor is how long the current fastest resolver is trusted
	// before the next uncached lookup re-races the whole pool again.
	autoDNSFreshFor = 2 * time.Minute
	// autoDNSRaceTimeout bounds a single refresh race.
	autoDNSRaceTimeout = 4 * time.Second
	// autoDNSRequestTimeout is the per-request timeout for one DoH server.
	autoDNSRequestTimeout = 8 * time.Second
)

// DoHServer is one candidate resolver for real-time DNS switching.
type DoHServer struct {
	Name string
	URL  string
}

// BuiltinDoHServers is the default resolver pool raced when AutoDNS is on.
// Every resolver is contacted directly from the user's device (no relay).
var BuiltinDoHServers = []DoHServer{
	{Name: "Cloudflare", URL: "https://cloudflare-dns.com/dns-query"},
	{Name: "Google", URL: "https://dns.google/dns-query"},
	{Name: "Quad9", URL: "https://dns.quad9.net/dns-query"},
}

// DNSStatus is the in-memory DNS resolver status shown by the apps.
type DNSStatus struct {
	Auto  bool   `json:"auto"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	RTTMs int64  `json:"rtt_ms"`
}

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
// (application/dns-json, as served by Cloudflare, Google and Quad9) or the
// wire format (application/dns-message). With real-time DNS switching enabled
// it races the built-in DoH pool and uses the fastest responder.
type DoHResolver struct {
	Endpoint string
	Client   *http.Client

	cacheOnce     sync.Once
	cache         *dnsCache
	wireCacheOnce sync.Once
	wireCache     *dnsWireCache

	autoMu      sync.RWMutex
	autoEnabled bool
	autoServers []DoHServer
	protect     func(fd int) bool
	autoClients map[string]*http.Client

	stateMu     sync.RWMutex
	activeName  string
	activeURL   string
	activeRTT   time.Duration
	activeKnown bool
	ewma        time.Duration
	lastRace    time.Time
	manualRTT   time.Duration
	manualKnown bool

	refreshMu      sync.Mutex
	refreshJSONSet map[dnsCacheKey]bool
	refreshWireSet map[dnsWireCacheKey]bool

	// adblock is the optional built-in ad/tracker blocker for this resolver.
	adblock atomic.Pointer[AdBlocker]

	// stats, when set, receives live in-memory counters for the mini graph
	// (query count and DoH round-trip samples).
	stats atomic.Pointer[LiveStats]

	// inflight deduplicates concurrent cold network lookups for the same
	// (host, qtype) so parallel connections or background fill share one DoH
	// query instead of racing duplicates.
	inflightMu sync.Mutex
	inflight   map[dnsCacheKey]*inflightLookup
}

type inflightLookup struct {
	done    chan struct{}
	records []DNSRecord
	err     error
}

// LookupGraceWindow is how long LookupIP waits for the other address family
// (A or AAAA) after one family has already produced usable addresses. It is
// deliberately short: a fast A answer must not sit behind a slow IPv6
// resolver. The slow family keeps resolving in the background and fills the
// cache for the next visit.
const LookupGraceWindow = 8 * time.Millisecond

// NewDoHResolver creates a resolver for the given JSON DoH endpoint. Its HTTP
// client keeps a pool of keep-alive connections (HTTP/2 when offered) so
// repeat DoH queries do not pay a new TCP/TLS handshake.
func NewDoHResolver(endpoint string) *DoHResolver {
	return &DoHResolver{
		Endpoint: endpoint,
		Client: &http.Client{
			Timeout:   autoDNSRequestTimeout,
			Transport: newDoHTransport(nil),
		},
		cache: newDNSCache(DNSCacheMaxEntries),
	}
}

// NewAutoDoHResolver creates a resolver with real-time DNS switching enabled:
// every uncached lookup races the built-in public DoH pool and uses the
// fastest responder. fallbackURL is used only when the pool is empty.
func NewAutoDoHResolver(fallbackURL string) *DoHResolver {
	if strings.TrimSpace(fallbackURL) == "" {
		fallbackURL = DefaultDoHURL
	}
	r := NewDoHResolver(fallbackURL)
	r.EnableAutoDNS(nil)
	return r
}

// EnableAutoDNS switches the resolver into real-time DNS switching mode: it
// races the given resolvers (BuiltinDoHServers when servers is empty) with
// cancel-on-win and records the fastest winner's name, URL and RTT in memory.
func (r *DoHResolver) EnableAutoDNS(servers []DoHServer) {
	if len(servers) == 0 {
		servers = BuiltinDoHServers
	}
	pool := make([]DoHServer, 0, len(servers))
	for _, s := range servers {
		if strings.TrimSpace(s.URL) == "" {
			continue
		}
		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = dohServerNameForURL(s.URL)
		}
		pool = append(pool, DoHServer{Name: name, URL: s.URL})
	}
	r.autoMu.Lock()
	r.autoEnabled = len(pool) > 0
	r.autoServers = pool
	r.autoClients = nil
	r.autoMu.Unlock()
}

// DisableAutoDNS returns the resolver to the single configured endpoint.
func (r *DoHResolver) DisableAutoDNS() {
	r.autoMu.Lock()
	r.autoEnabled = false
	r.autoMu.Unlock()
}

// AutoDNSEnabled reports whether real-time DNS switching is active.
func (r *DoHResolver) AutoDNSEnabled() bool {
	if r == nil {
		return false
	}
	r.autoMu.RLock()
	defer r.autoMu.RUnlock()
	return r.autoEnabled
}

func (r *DoHResolver) autoPool() []DoHServer {
	r.autoMu.RLock()
	defer r.autoMu.RUnlock()
	out := make([]DoHServer, len(r.autoServers))
	copy(out, r.autoServers)
	return out
}

// clientForAuto returns a dedicated HTTP client (with its own keep-alive pool)
// for one built-in resolver, honoring the socket protector when set.
func (r *DoHResolver) clientForAuto(serverURL string) *http.Client {
	r.autoMu.Lock()
	defer r.autoMu.Unlock()
	if r.autoClients == nil {
		r.autoClients = make(map[string]*http.Client)
	}
	if c, ok := r.autoClients[serverURL]; ok {
		return c
	}
	c := &http.Client{
		Timeout:   autoDNSRequestTimeout,
		Transport: newDoHTransport(r.protect),
	}
	r.autoClients[serverURL] = c
	return c
}

func (r *DoHResolver) httpClient() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return http.DefaultClient
}

// dohServerNameForURL returns the friendly built-in resolver name for a URL,
// or the URL host for custom endpoints.
func dohServerNameForURL(raw string) string {
	trimmed := strings.TrimRight(raw, "/")
	for _, s := range BuiltinDoHServers {
		if strings.EqualFold(strings.TrimRight(s.URL, "/"), trimmed) {
			return s.Name
		}
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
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
		Timeout:   autoDNSRequestTimeout,
		Transport: newDoHTransport(protect),
	}
	r.autoMu.Lock()
	r.protect = protect
	r.autoClients = nil
	r.autoMu.Unlock()
}

// SetAdBlocker attaches (or replaces) the ad/tracker blocker used by this
// resolver. A nil blocker disables ad blocking on the resolver.
func (r *DoHResolver) SetAdBlocker(b *AdBlocker) {
	if r == nil {
		return
	}
	r.adblock.Store(b)
}

// SetAdBlockEnabled turns ad blocking on or off, creating the blocker on
// first use when needed.
func (r *DoHResolver) SetAdBlockEnabled(enabled bool) {
	if r == nil {
		return
	}
	if b := r.adblock.Load(); b != nil {
		b.SetEnabled(enabled)
		return
	}
	r.adblock.Store(NewAdBlocker(enabled))
}

// AdBlocker returns the resolver's ad blocker, or nil when none is attached.
func (r *DoHResolver) AdBlocker() *AdBlocker {
	if r == nil {
		return nil
	}
	return r.adblock.Load()
}

// SetStats attaches an in-memory statistics collector that receives query
// counts and DoH round-trip samples. A nil collector detaches it.
func (r *DoHResolver) SetStats(s *LiveStats) {
	if r == nil {
		return
	}
	r.stats.Store(s)
}

// Stats returns the attached statistics collector, or nil when none is set.
func (r *DoHResolver) Stats() *LiveStats {
	if r == nil {
		return nil
	}
	return r.stats.Load()
}

// noteQuery counts one DNS query handled by the resolver.
func (r *DoHResolver) noteQuery() {
	if st := r.stats.Load(); st != nil {
		st.RecordQuery()
	}
}

// noteRTT appends one measured DoH round-trip sample.
func (r *DoHResolver) noteRTT(d time.Duration) {
	if st := r.stats.Load(); st != nil {
		st.RecordRTT(d)
	}
}

// BlockedCount returns how many ad/tracker lookups this resolver blocked.
func (r *DoHResolver) BlockedCount() int64 {
	if b := r.AdBlocker(); b != nil {
		return b.BlockedCount()
	}
	return 0
}

// isBlockedName reports whether host is blocked and counts the hit.
func (r *DoHResolver) isBlockedName(host string) bool {
	if b := r.AdBlocker(); b != nil {
		return b.ShouldBlock(host)
	}
	return false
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

// ---------------------------------------------------------------------------
// Active resolver state (in memory only)
// ---------------------------------------------------------------------------

// noteActive records the winning resolver and RTT after a race.
func (r *DoHResolver) noteActive(server DoHServer, rtt time.Duration) {
	if rtt < 0 {
		rtt = 0
	}
	r.noteRTT(rtt)
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.activeKnown && r.activeURL == server.URL {
		// Exponential moving average: 70% history, 30% new sample.
		r.ewma = (r.ewma*7 + rtt*3) / 10
	} else {
		r.ewma = rtt
	}
	r.activeName = server.Name
	r.activeURL = server.URL
	r.activeRTT = rtt
	r.activeKnown = true
	r.lastRace = time.Now()
}

// noteActiveRTT updates the active resolver's RTT after a single lookup.
func (r *DoHResolver) noteActiveRTT(rtt time.Duration) {
	if rtt <= 0 {
		return
	}
	r.noteRTT(rtt)
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	r.activeRTT = rtt
	if r.activeKnown {
		r.ewma = (r.ewma*7 + rtt*3) / 10
	} else {
		r.ewma = rtt
	}
}

// noteManualRTT records the last RTT of the pinned single DoH URL.
func (r *DoHResolver) noteManualRTT(rtt time.Duration) {
	if rtt <= 0 {
		return
	}
	r.noteRTT(rtt)
	r.stateMu.Lock()
	r.manualRTT = rtt
	r.manualKnown = true
	r.stateMu.Unlock()
}

// currentAuto returns the active resolver when it is still considered fresh.
func (r *DoHResolver) currentAuto() (DoHServer, bool) {
	r.stateMu.RLock()
	defer r.stateMu.RUnlock()
	if r.activeURL == "" || !r.activeKnown {
		return DoHServer{}, false
	}
	if time.Since(r.lastRace) > autoDNSFreshFor {
		return DoHServer{}, false
	}
	return DoHServer{Name: r.activeName, URL: r.activeURL}, true
}

// maybeMarkSlow forces the next lookup to re-race when the active resolver
// suddenly became much slower than its own moving average.
func (r *DoHResolver) maybeMarkSlow(rtt time.Duration) {
	if rtt <= 0 {
		return
	}
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.activeKnown && r.ewma > 0 && rtt > 2*r.ewma+50*time.Millisecond {
		r.lastRace = time.Time{}
	}
}

// ActiveDNS returns the current resolver status from memory. Auto reports
// whether real-time DNS switching is on, Name/URL identify the active (or
// pinned) resolver and RTTMs is its last measured latency (-1 when unknown).
func (r *DoHResolver) ActiveDNS() DNSStatus {
	if r == nil {
		return DNSStatus{RTTMs: -1}
	}
	auto := r.AutoDNSEnabled()
	st := DNSStatus{Auto: auto, RTTMs: -1}
	if !auto {
		st.URL = r.Endpoint
		st.Name = dohServerNameForURL(r.Endpoint)
		r.stateMu.RLock()
		if r.manualKnown {
			st.RTTMs = r.manualRTT.Milliseconds()
		}
		r.stateMu.RUnlock()
		return st
	}
	r.stateMu.RLock()
	if r.activeKnown {
		st.Name = r.activeName
		st.URL = r.activeURL
		st.RTTMs = r.activeRTT.Milliseconds()
	}
	r.stateMu.RUnlock()
	if st.Name == "" {
		st.Name = "Auto"
	}
	return st
}

// ActiveDNSLabel returns the short name of the active resolver
// ("Cloudflare", "Google", "Quad9" or the host of a pinned DoH URL).
func (r *DoHResolver) ActiveDNSLabel() string { return r.ActiveDNS().Name }

// ActiveDNSURL returns the full URL of the active resolver (empty until the
// first race finishes while AutoDNS is on).
func (r *DoHResolver) ActiveDNSURL() string { return r.ActiveDNS().URL }

// ActiveDNSRTTMs returns the last measured round-trip time in milliseconds,
// or -1 when unknown.
func (r *DoHResolver) ActiveDNSRTTMs() int64 { return r.ActiveDNS().RTTMs }

// RefreshAutoDNS forces one race across the built-in DoH pool and updates
// the active winner, URL and RTT. It is a no-op when AutoDNS is off.
func (r *DoHResolver) RefreshAutoDNS(ctx context.Context) {
	if r == nil || !r.AutoDNSEnabled() {
		return
	}
	r.refreshAutoDNS(ctx)
}

// refreshAutoDNS runs one bounded race and records the winner.
func (r *DoHResolver) refreshAutoDNS(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	traceCtx, cancel := context.WithTimeout(ctx, autoDNSRaceTimeout)
	defer cancel()
	_, _ = r.raceJSON(traceCtx, autoDNSProbeName, TypeA)
}

// ResetAndRace forgets the sticky auto-DNS winner, its latency and every
// pooled keep-alive connection, then races the built-in resolvers again from
// scratch. Call it when the underlying network changes (for example Wi-Fi to
// mobile data) so no stale winner, stale RTT or dead socket from the previous
// network survives. With AutoDNS off it drops idle connections and re-warms
// the pinned endpoint instead. It is safe to call at any time.
func (r *DoHResolver) ResetAndRace(ctx context.Context) {
	if r == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.resetNetworkState()
	if r.AutoDNSEnabled() {
		r.refreshAutoDNS(ctx)
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, autoDNSRaceTimeout)
	defer cancel()
	_, rtt, err := r.queryJSONOnce(probeCtx, r.httpClient(), r.Endpoint, autoDNSProbeName, TypeA)
	if err == nil {
		r.noteManualRTT(rtt)
	}
}

// resetNetworkState clears the remembered winner and closes idle keep-alive
// connections (which may belong to the previous network) without touching
// the DNS answer cache.
func (r *DoHResolver) resetNetworkState() {
	r.stateMu.Lock()
	r.activeName = ""
	r.activeURL = ""
	r.activeRTT = 0
	r.activeKnown = false
	r.ewma = 0
	r.lastRace = time.Time{}
	r.manualRTT = 0
	r.manualKnown = false
	r.stateMu.Unlock()

	r.autoMu.Lock()
	clients := make([]*http.Client, 0, len(r.autoClients))
	for _, c := range r.autoClients {
		clients = append(clients, c)
	}
	r.autoMu.Unlock()
	for _, c := range clients {
		if c != nil {
			c.CloseIdleConnections()
		}
	}
	if c := r.Client; c != nil {
		c.CloseIdleConnections()
	}
}

// Probe resolves name once over the network (bypassing the TTL cache) and
// returns the active resolver status. It is a live DoH health check used by
// the protection self-check.
func (r *DoHResolver) Probe(ctx context.Context, name string, qtype int) (DNSStatus, error) {
	if r == nil {
		return DNSStatus{RTTMs: -1}, errors.New("no DoH resolver")
	}
	if strings.TrimSpace(name) == "" {
		name = autoDNSProbeName
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := r.queryNetworkJSON(ctx, name, qtype)
	return r.ActiveDNS(), err
}

// Prewarm warms the DoH connections right when NetMode connects: with AutoDNS
// on it races the built-in pool once to seed the fastest winner and its RTT;
// with AutoDNS off it sends one small query to the pinned URL so the TLS/HTTP2
// connection is already established. Callers run it asynchronously so connect
// is never delayed.
func (r *DoHResolver) Prewarm(ctx context.Context) {
	if r == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	warmCtx, cancel := context.WithTimeout(ctx, autoDNSRaceTimeout)
	defer cancel()
	if r.AutoDNSEnabled() {
		_, _ = r.raceJSON(warmCtx, autoDNSProbeName, TypeA)
		return
	}
	_, rtt, err := r.queryJSONOnce(warmCtx, r.httpClient(), r.Endpoint, autoDNSProbeName, TypeA)
	if err == nil {
		r.noteManualRTT(rtt)
	}
}

// ---------------------------------------------------------------------------
// JSON DoH queries
// ---------------------------------------------------------------------------

// queryJSONOnce performs one JSON DoH query and measures its round trip.
func (r *DoHResolver) queryJSONOnce(ctx context.Context, client *http.Client, endpoint, name string, qtype int) ([]DNSRecord, time.Duration, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid DoH URL: %w", err)
	}
	q := u.Query()
	q.Set("name", name)
	q.Set("type", strconv.Itoa(qtype))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/dns-json")

	if client == nil {
		client = http.DefaultClient
	}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Since(started), fmt.Errorf("DoH query for %s (type %d): %w", name, qtype, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rtt := time.Since(started)
	if err != nil {
		return nil, rtt, fmt.Errorf("read DoH response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, rtt, fmt.Errorf("DoH server returned HTTP %d", resp.StatusCode)
	}

	var out dohJSONResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, rtt, fmt.Errorf("decode DoH JSON response: %w", err)
	}
	if out.Status != 0 {
		return nil, rtt, &DNSError{Name: name, Type: qtype, RCode: out.Status}
	}
	return out.Answer, rtt, nil
}

type dohRaceResult struct {
	server  DoHServer
	records []DNSRecord
	rtt     time.Duration
	err     error
}

// raceJSON fires every resolver in the pool in parallel, returns the first
// valid (NOERROR) answer and cancels the losers. A negative DNS answer is
// returned only when no resolver produced a NOERROR answer.
func (r *DoHResolver) raceJSON(ctx context.Context, name string, qtype int) ([]DNSRecord, error) {
	servers := r.autoPool()
	if len(servers) == 0 {
		records, rtt, err := r.queryJSONOnce(ctx, r.httpClient(), r.Endpoint, name, qtype)
		if err == nil {
			r.noteManualRTT(rtt)
		}
		return records, err
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan dohRaceResult, len(servers))
	for _, srv := range servers {
		srv := srv
		go func() {
			records, rtt, err := r.queryJSONOnce(raceCtx, r.clientForAuto(srv.URL), srv.URL, name, qtype)
			if err != nil && raceCtx.Err() == nil && !isDNSError(err) {
				// One retry rides out a transient dial reset (for example a stale
				// keep-alive socket left over from the previous network).
				r.clientForAuto(srv.URL).CloseIdleConnections()
				records, rtt, err = r.queryJSONOnce(raceCtx, r.clientForAuto(srv.URL), srv.URL, name, qtype)
			}
			results <- dohRaceResult{server: srv, records: records, rtt: rtt, err: err}
		}()
	}

	var firstDNSErr *DNSError
	var dnsErrServer DoHServer
	var dnsErrRTT time.Duration
	var lastErr error
	for pending := len(servers); pending > 0; pending-- {
		select {
		case res := <-results:
			if res.err == nil {
				r.noteActive(res.server, res.rtt)
				return res.records, nil
			}
			var dnsErr *DNSError
			if errors.As(res.err, &dnsErr) {
				if firstDNSErr == nil {
					firstDNSErr = dnsErr
					dnsErrServer = res.server
					dnsErrRTT = res.rtt
				}
				continue
			}
			lastErr = res.err
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			return nil, lastErr
		}
	}
	if firstDNSErr != nil {
		r.noteActive(dnsErrServer, dnsErrRTT)
		return nil, firstDNSErr
	}
	if lastErr == nil {
		lastErr = errors.New("no DoH resolver answered")
	}
	return nil, fmt.Errorf("all DoH resolvers failed: %w", lastErr)
}

// queryNetworkJSON performs a JSON DoH query without reading or writing the
// cache, using real-time DNS switching when enabled.
func (r *DoHResolver) queryNetworkJSON(ctx context.Context, name string, qtype int) ([]DNSRecord, error) {
	if !r.AutoDNSEnabled() {
		records, rtt, err := r.queryJSONOnce(ctx, r.httpClient(), r.Endpoint, name, qtype)
		if err == nil {
			r.noteManualRTT(rtt)
		}
		return records, err
	}
	if active, ok := r.currentAuto(); ok {
		records, rtt, err := r.queryJSONOnce(ctx, r.clientForAuto(active.URL), active.URL, name, qtype)
		if err == nil {
			r.noteActiveRTT(rtt)
			r.maybeMarkSlow(rtt)
			return records, nil
		}
		var dnsErr *DNSError
		if errors.As(err, &dnsErr) {
			r.noteActiveRTT(rtt)
			return nil, err
		}
		// The active resolver failed: drop its pooled connections (they may be
		// stale after a network change) and re-race right now.
		r.clientForAuto(active.URL).CloseIdleConnections()
	}
	return r.raceJSON(ctx, name, qtype)
}

// isDNSError reports whether err is a DNS-level negative answer rather than a
// transport failure.
func isDNSError(err error) bool {
	var dnsErr *DNSError
	return errors.As(err, &dnsErr)
}

// refreshJSON triggers a single deduplicated background refresh for a stale
// cached answer (stale-while-revalidate).
func (r *DoHResolver) refreshJSON(name string, qtype int) {
	key := dnsCacheKey{host: name, qtype: qtype}
	r.refreshMu.Lock()
	if r.refreshJSONSet == nil {
		r.refreshJSONSet = make(map[dnsCacheKey]bool)
	}
	if r.refreshJSONSet[key] {
		r.refreshMu.Unlock()
		return
	}
	r.refreshJSONSet[key] = true
	r.refreshMu.Unlock()

	go func() {
		defer func() {
			r.refreshMu.Lock()
			delete(r.refreshJSONSet, key)
			r.refreshMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), autoDNSRequestTimeout)
		defer cancel()
		records, err := r.queryNetworkJSON(ctx, name, qtype)
		if err == nil && len(records) > 0 && !r.inspectCNAMEBlocking(name, CNAMEsFromRecords(records)).blocked {
			r.dnsCache().put(name, qtype, records)
		}
	}()
}

// Query asks the DoH endpoint for records of qtype belonging to name.
// Fresh answers come straight from the in-memory TTL cache. An expired answer
// still inside the stale-while-revalidate grace window is returned
// immediately while one deduplicated background refresh updates it. A cold
// miss goes to the network (racing the built-in pool when AutoDNS is on).
func (r *DoHResolver) Query(ctx context.Context, name string, qtype int) ([]DNSRecord, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("empty DNS name")
	}
	r.noteQuery()
	if r.isBlockedName(name) {
		return blockedJSONRecords(name, qtype), nil
	}
	cache := r.dnsCache()
	cached, fresh, stale, found := cache.getState(name, qtype)
	if found && fresh {
		if r.inspectCNAMEBlocking(name, CNAMEsFromRecords(cached)).blocked {
			return blockedJSONRecords(name, qtype), nil
		}
		return cached, nil
	}
	if found && stale {
		if r.inspectCNAMEBlocking(name, CNAMEsFromRecords(cached)).blocked {
			return blockedJSONRecords(name, qtype), nil
		}
		r.refreshJSON(name, qtype)
		return cached, nil
	}

	records, err := r.queryNetworkJSON(ctx, name, qtype)
	if err != nil {
		return nil, err
	}
	if r.inspectCNAMEBlocking(name, CNAMEsFromRecords(records)).blocked {
		return blockedJSONRecords(name, qtype), nil
	}
	if len(records) > 0 {
		cache.put(name, qtype, records)
	}
	return records, nil
}

type lookupResult struct {
	qtype   int
	records []DNSRecord
	err     error
}

// queryColdShared performs one network lookup for (name, qtype) and stores a
// successful answer in the cache, sharing a single in-flight query among
// concurrent callers (and background fills). The leader runs with its own
// context so that a slow family keeps resolving after LookupIP has already
// returned the fast family's answer.
func (r *DoHResolver) queryColdShared(ctx context.Context, name string, qtype int) ([]DNSRecord, error) {
	key := dnsCacheKey{host: name, qtype: qtype}
	r.inflightMu.Lock()
	if r.inflight == nil {
		r.inflight = make(map[dnsCacheKey]*inflightLookup)
	}
	if call, ok := r.inflight[key]; ok {
		r.inflightMu.Unlock()
		select {
		case <-call.done:
			return call.records, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightLookup{done: make(chan struct{})}
	r.inflight[key] = call
	r.inflightMu.Unlock()

	records, err := r.queryNetworkJSON(ctx, name, qtype)
	if err == nil && r.inspectCNAMEBlocking(name, CNAMEsFromRecords(records)).blocked {
		records = blockedJSONRecords(name, qtype)
	} else if err == nil && len(records) > 0 {
		r.dnsCache().put(name, qtype, records)
	}
	call.records, call.err = records, err
	r.inflightMu.Lock()
	delete(r.inflight, key)
	r.inflightMu.Unlock()
	close(call.done)
	return records, err
}

// backgroundFill starts (or joins) the cached lookup of one address family
// without blocking the caller, so a slow family still populates the cache.
func (r *DoHResolver) backgroundFill(name string, qtype int) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), autoDNSRequestTimeout)
		defer cancel()
		_, _ = r.queryColdShared(ctx, name, qtype)
	}()
}

func parseIPRecords(records []DNSRecord) []net.IP {
	var ips []net.IP
	for _, rec := range records {
		if ip := net.ParseIP(strings.TrimSpace(rec.Data)); ip != nil {
			ips = append(ips, ip)
		}
	}
	return ips
}

// LookupIP resolves host to A and AAAA addresses. Literal IP addresses are
// returned unchanged without a network query.
//
// Revisit path: when at least one family is already in the fresh cache (or
// its stale-while-revalidate window) its addresses are returned immediately
// without waiting for the other family; any missing family is filled in the
// background. This keeps repeat connections around a millisecond even when
// the IPv6 resolver is very slow.
//
// Cold path: A and AAAA run in parallel. As soon as one family yields usable
// addresses, the other gets only LookupGraceWindow (8 ms) to arrive; a slow
// family is left running in the background so it updates the cache for the
// next visit instead of stalling this one.
func (r *DoHResolver) LookupIP(ctx context.Context, host string) ([]net.IP, error) {
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	r.noteQuery()
	if r.isBlockedName(host) {
		return []net.IP{net.IPv4zero, net.IPv6zero}, nil
	}

	qtypes := []int{TypeA, TypeAAAA}
	cache := r.dnsCache()
	freshIPs := make(map[int][]net.IP, len(qtypes))
	staleIPs := make(map[int][]net.IP, len(qtypes))
	var missing []int
	for _, qt := range qtypes {
		records, fresh, stale, found := cache.getState(host, qt)
		if found && fresh {
			if r.inspectCNAMEBlocking(host, CNAMEsFromRecords(records)).blocked {
				return []net.IP{net.IPv4zero, net.IPv6zero}, nil
			}
			if ips := parseIPRecords(records); len(ips) > 0 {
				freshIPs[qt] = ips
				continue
			}
		}
		if found && stale {
			if r.inspectCNAMEBlocking(host, CNAMEsFromRecords(records)).blocked {
				return []net.IP{net.IPv4zero, net.IPv6zero}, nil
			}
			if ips := parseIPRecords(records); len(ips) > 0 {
				staleIPs[qt] = ips
				r.refreshJSON(host, qt)
				continue
			}
		}
		missing = append(missing, qt)
	}
	collect := func(primary, secondary map[int][]net.IP) []net.IP {
		var ips []net.IP
		for _, qt := range qtypes {
			ips = append(ips, primary[qt]...)
		}
		for _, qt := range qtypes {
			ips = append(ips, secondary[qt]...)
		}
		return ips
	}
	if len(freshIPs) > 0 {
		// Instant revisit: serve the cached family now and fill any missing
		// family in the background without delaying this lookup.
		for _, qt := range missing {
			r.backgroundFill(host, qt)
		}
		return collect(freshIPs, nil), nil
	}
	if len(staleIPs) > 0 {
		for _, qt := range missing {
			r.backgroundFill(host, qt)
		}
		return collect(staleIPs, nil), nil
	}

	// Cold lookup: A and AAAA in parallel. Each query runs with a context
	// detached from the caller's cancellation so the slow family can keep
	// running and populate the cache after LookupIP returns early.
	ch := make(chan lookupResult, len(qtypes))
	for _, qt := range qtypes {
		qt := qt
		go func() {
			qctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), autoDNSRequestTimeout)
			defer cancel()
			records, err := r.queryColdShared(qctx, host, qt)
			ch <- lookupResult{qtype: qt, records: records, err: err}
		}()
	}

	perType := make(map[int][]net.IP, len(qtypes))
	var firstErr error
	gotAddresses := false
	pending := len(qtypes)
	var grace <-chan time.Time
	var graceTimer *time.Timer
	defer func() {
		if graceTimer != nil {
			graceTimer.Stop()
		}
	}()

	for pending > 0 {
		select {
		case res := <-ch:
			pending--
			if res.err != nil {
				if firstErr == nil {
					firstErr = res.err
				}
				continue
			}
			ips := parseIPRecords(res.records)
			if len(ips) > 0 {
				perType[res.qtype] = ips
				if !gotAddresses {
					gotAddresses = true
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
