package core

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Proxy is NetMode's local HTTP CONNECT proxy. Config.Mode selects how
// upstream connections are resolved, inspected and relayed.
type Proxy struct {
	cfg       Config
	resolver  *DoHResolver
	logger    *log.Logger
	splitOpts SplitOptions
	blocker   *AdBlocker
	stats     *LiveStats

	// plain carries forwarded plain-HTTP (non-CONNECT) proxy requests. Its
	// dialer resolves through the DoH resolver, honors the socket protector
	// and refuses loopback targets so a plain request can never loop back
	// into NetMode itself.
	plain *http.Transport

	// allowLoopback is a test-only escape hatch that lets plain-HTTP
	// forwarding reach a loopback httptest origin. Production is always false.
	allowLoopback bool

	mu       sync.Mutex
	echCache map[string]ECHInfo
}

// NewProxy validates cfg and builds a proxy. A nil logger discards logs.
func NewProxy(cfg Config, logger *log.Logger) (*Proxy, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	resolver := NewDoHResolver(cfg.DoHURL)
	if cfg.AutoDNS {
		resolver.EnableAutoDNS(nil)
	}
	resolver.SetSocketProtector(cfg.Protect)
	blocker := NewAdBlocker(cfg.AdBlock)
	if cfg.AdBlockCategories != nil {
		blocker.SetCategoryConfig(*cfg.AdBlockCategories)
	}
	if len(cfg.AdBlockAllowlist) > 0 {
		blocker.SetAllowlist(cfg.AdBlockAllowlist)
	}
	if len(cfg.AdBlockBlocklist) > 0 {
		blocker.SetCustomBlocklist(cfg.AdBlockBlocklist)
	}
	stats := NewLiveStats()
	blocker.SetStats(stats)
	resolver.SetAdBlocker(blocker)
	resolver.SetStats(stats)
	if cfg.AdBlock {
		WarmBlocklist()
	}
	p := &Proxy{
		cfg:       cfg,
		resolver:  resolver,
		logger:    logger,
		splitOpts: SplitOptions{Segments: cfg.SplitSize, Delay: cfg.SplitDelay, Randomize: cfg.RandomSplit},
		blocker:   blocker,
		stats:     stats,
		echCache:  make(map[string]ECHInfo),
	}
	p.plain = &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return p.dialPlainUpstream(ctx, host, port)
		},
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ExpectContinueTimeout: time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return p, nil
}

// Stats returns the live in-memory statistics snapshot for the mini graph.
// Nothing is written to disk and no visited domain is recorded.
func (p *Proxy) Stats() StatsSnapshot {
	if p == nil || p.stats == nil {
		return EmptyStatsSnapshot()
	}
	return p.stats.Snapshot()
}

// StatsSnapshot is an alias of Stats used by the CLI live control endpoint.
func (p *Proxy) StatsSnapshot() StatsSnapshot { return p.Stats() }

// SetAllowlist replaces the user's ad-block exceptions on the live proxy.
// Changes apply immediately to subsequent connections.
func (p *Proxy) SetAllowlist(domains []string) {
	if p != nil && p.blocker != nil {
		p.blocker.SetAllowlist(domains)
		if p.resolver != nil {
			p.resolver.ClearCaches()
		}
	}
}

// Allowlist returns the current ad-block exceptions (normalized, sorted).
func (p *Proxy) Allowlist() []string {
	if p == nil || p.blocker == nil {
		return []string{}
	}
	return p.blocker.Allowlist()
}

// AddAllow adds one ad-block exception domain and reports whether the
// allowlist changed.
func (p *Proxy) AddAllow(domain string) bool {
	if p == nil || p.blocker == nil {
		return false
	}
	return p.blocker.AddAllow(domain)
}

// RemoveAllow removes one ad-block exception domain and reports whether an
// entry was removed.
func (p *Proxy) RemoveAllow(domain string) bool {
	if p == nil || p.blocker == nil {
		return false
	}
	changed := p.blocker.RemoveAllow(domain)
	if changed && p.resolver != nil {
		p.resolver.ClearCaches()
	}
	return changed
}

// Categories returns the live built-in blocklist category switches.
func (p *Proxy) Categories() AdBlockCategories {
	if p == nil || p.blocker == nil {
		return AdBlockCategories{}
	}
	return p.blocker.Categories()
}

// SetCategories applies the built-in blocklist category switches live and
// clears cached DNS answers so the change takes effect immediately.
func (p *Proxy) SetCategories(c AdBlockCategories) {
	if p == nil || p.blocker == nil {
		return
	}
	p.blocker.SetCategoryConfig(c)
	if p.resolver != nil {
		p.resolver.ClearCaches()
	}
}

// SetCustomBlocklist replaces My Blocklist on the live proxy immediately.
func (p *Proxy) SetCustomBlocklist(domains []string) {
	if p == nil || p.blocker == nil {
		return
	}
	p.blocker.SetCustomBlocklist(domains)
	if p.resolver != nil {
		p.resolver.ClearCaches()
	}
}

// CustomBlocklist returns the current My Blocklist domains (normalized).
func (p *Proxy) CustomBlocklist() []string {
	if p == nil || p.blocker == nil {
		return []string{}
	}
	return p.blocker.CustomBlocklist()
}

// AddBlock adds one domain to My Blocklist; returns true when it changed.
func (p *Proxy) AddBlock(domain string) bool {
	if p == nil || p.blocker == nil {
		return false
	}
	changed := p.blocker.AddBlock(domain)
	if changed && p.resolver != nil {
		p.resolver.ClearCaches()
	}
	return changed
}

// RemoveBlock removes one domain from My Blocklist; returns true when it
// changed.
func (p *Proxy) RemoveBlock(domain string) bool {
	if p == nil || p.blocker == nil {
		return false
	}
	changed := p.blocker.RemoveBlock(domain)
	if changed && p.resolver != nil {
		p.resolver.ClearCaches()
	}
	return changed
}

// BlockedLog returns up to the last 100 blocked queries (newest first) from
// memory only.
func (p *Proxy) BlockedLog() []BlockedEntry {
	if p == nil || p.blocker == nil {
		return []BlockedEntry{}
	}
	return p.blocker.BlockedLog()
}

// ClearBlockedLog empties the in-memory blocked-query log.
func (p *Proxy) ClearBlockedLog() {
	if p != nil && p.blocker != nil {
		p.blocker.ClearBlockedLog()
	}
}

// BlockedCount returns how many ad/tracker hosts this proxy instance has
// blocked since it was created.
func (p *Proxy) BlockedCount() int64 {
	if p == nil || p.blocker == nil {
		return 0
	}
	return p.blocker.BlockedCount()
}

// Config returns a copy of the proxy configuration.
func (p *Proxy) Config() Config {
	return p.cfg
}

// DNSStatus returns the DNS resolver status (active resolver name, URL and
// RTT) from memory.
func (p *Proxy) DNSStatus() DNSStatus {
	if p == nil || p.resolver == nil {
		return DNSStatus{RTTMs: -1}
	}
	return p.resolver.ActiveDNS()
}

// RefreshAutoDNS forces one race across the built-in DoH pool and updates
// the active winner. It is a no-op when real-time DNS switching is off.
func (p *Proxy) RefreshAutoDNS(ctx context.Context) {
	if p == nil || p.resolver == nil {
		return
	}
	p.resolver.RefreshAutoDNS(ctx)
}

// ResetAndRace forgets the sticky DNS winner and every pooled DoH connection,
// then races (or re-warms) the resolver on the current network. Call it when
// the underlying network changes.
func (p *Proxy) ResetAndRace(ctx context.Context) {
	if p == nil || p.resolver == nil {
		return
	}
	p.resolver.ResetAndRace(ctx)
}

// ProbeDNS resolves host once over the network through this proxy's DoH
// resolver and returns the active resolver status. It is a live health check
// used by the protection self-check.
func (p *Proxy) ProbeDNS(ctx context.Context, host string) (DNSStatus, error) {
	if p == nil || p.resolver == nil {
		return DNSStatus{RTTMs: -1}, errors.New("no DoH resolver")
	}
	return p.resolver.Probe(ctx, host, TypeA)
}

// AdBlockEnabled reports whether this proxy's ad/tracker blocker is switched on.
func (p *Proxy) AdBlockEnabled() bool {
	return p != nil && p.blocker != nil && p.blocker.Enabled()
}

// AdBlockProbe reports whether host is blocked right now (blocker enabled and
// covered by the embedded list) without changing the blocked counter.
func (p *Proxy) AdBlockProbe(host string) bool {
	return p != nil && p.blocker != nil && p.blocker.Match(host)
}

// ListenAndServe listens on cfg.Listen and serves until ctx is canceled or
// the server fails.
func (p *Proxy) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", p.cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", p.cfg.Listen, err)
	}
	return p.Serve(ctx, ln)
}

// Serve serves the proxy on an existing listener until ctx is canceled.
func (p *Proxy) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 15 * time.Second,
	}
	// Warm the DoH connections right away without delaying the accept loop.
	go p.resolver.Prewarm(ctx)
	errCh := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		<-errCh
		return nil
	case err := <-errCh:
		return err
	}
}

// ServeHTTP handles both proxy request forms:
//   - HTTPS and other TLS traffic arrives as an HTTP CONNECT tunnel.
//   - Plain http:// requests arrive in absolute form (GET http://host/path)
//     and are forwarded as ordinary HTTP through the same DoH resolver,
//     ad-block filter and socket protector.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		p.servePlainHTTP(w, r)
		return
	}

	host, port := connectTarget(r)
	if host == "" || !validPort(port) {
		http.Error(w, "invalid CONNECT target: "+r.Host, http.StatusBadRequest)
		return
	}

	if p.blocker.ShouldBlock(host) {
		p.logger.Printf("[%s] BLOCKED %s:%s (ad/tracker)", p.cfg.Mode, host, port)
		http.Error(w, "Blocked by NetMode ad & tracker blocking", http.StatusForbidden)
		return
	}

	if p.cfg.Mode == ModeECH {
		p.reportECH(r.Context(), host)
	}

	dialCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	upstream, err := p.dialUpstream(dialCtx, host, port)
	if err != nil {
		p.logger.Printf("[%s] %s:%s connection failed: %v", p.cfg.Mode, host, port, err)
		http.Error(w, "NetMode upstream connection failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = upstream.Close()
		http.Error(w, "CONNECT hijacking is not supported by this server", http.StatusInternalServerError)
		return
	}
	clientConn, rw, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}
	if _, err := rw.WriteString("HTTP/1.1 200 Connection Established\r\nProxy-Agent: NetMode/" + Version + "\r\n\r\n"); err != nil {
		_ = upstream.Close()
		_ = clientConn.Close()
		return
	}
	if err := rw.Flush(); err != nil {
		_ = upstream.Close()
		_ = clientConn.Close()
		return
	}

	if tc, ok := clientConn.(*net.TCPConn); ok {
		tuneSocketBuffers(tc)
	}
	client := &bufferedConn{Conn: clientConn, r: rw.Reader}
	p.logger.Printf("[%s] CONNECT %s:%s", p.cfg.Mode, host, port)
	p.relay(client, clientConn, upstream)
}

// errLoopbackTarget is returned when a plain HTTP proxy request would reach
// a loopback or unspecified address. Forwarding those would let the proxy
// call itself in an endless loop (or expose local-only services), so they
// are refused.
var errLoopbackTarget = errors.New("NetMode refuses to proxy to loopback addresses")

// isLoopbackHostName reports whether host is a loopback name or literal
// loopback/unspecified IP address.
func isLoopbackHostName(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

// hopByHopHeaders are the RFC 7230 hop-by-hop headers that must never be
// forwarded by a proxy.
var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

// removeHopByHopHeaders strips the standard hop-by-hop headers and any
// header named in the Connection header from h.
func removeHopByHopHeaders(h http.Header) {
	for _, conn := range h.Values("Connection") {
		for _, name := range strings.Split(conn, ",") {
			if name = strings.TrimSpace(name); name != "" {
				h.Del(name)
			}
		}
	}
	for _, name := range hopByHopHeaders {
		h.Del(name)
	}
}

// servePlainHTTP forwards one absolute-form plain HTTP proxy request. The
// upstream request is built fresh so hop-by-hop and proxy-only headers are
// dropped, and the upstream connection is dialed through the DoH resolver.
func (p *Proxy) servePlainHTTP(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() || r.URL.Host == "" {
		http.Error(w, "NetMode is a local HTTP/HTTPS proxy. Configure it as the proxy for your client (127.0.0.1:<port>) instead of opening it directly.", http.StatusBadRequest)
		return
	}
	if !strings.EqualFold(r.URL.Scheme, "http") {
		http.Error(w, "NetMode only forwards http:// requests directly; use CONNECT for other schemes", http.StatusBadRequest)
		return
	}
	host := r.URL.Hostname()
	port := r.URL.Port()
	if port == "" {
		port = "80"
	}
	if host == "" || !validPort(port) {
		http.Error(w, "invalid HTTP proxy target: "+r.URL.Host, http.StatusBadRequest)
		return
	}
	if p.blocker.ShouldBlock(host) {
		p.logger.Printf("[%s] BLOCKED %s:%s (ad/tracker)", p.cfg.Mode, host, port)
		http.Error(w, "Blocked by NetMode ad & tracker blocking", http.StatusForbidden)
		return
	}
	if !p.allowLoopback && isLoopbackHostName(host) {
		http.Error(w, errLoopbackTarget.Error(), http.StatusForbidden)
		return
	}
	if r.Header.Get("Upgrade") != "" {
		http.Error(w, "NetMode does not forward plain HTTP Upgrade connections", http.StatusNotImplemented)
		return
	}

	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	outReq.Close = false
	if outReq.Host == "" {
		outReq.Host = r.URL.Host
	}
	outReq.Header = r.Header.Clone()
	removeHopByHopHeaders(outReq.Header)

	resp, err := p.plain.RoundTrip(outReq)
	if err != nil {
		if errors.Is(err, errLoopbackTarget) {
			http.Error(w, errLoopbackTarget.Error(), http.StatusForbidden)
			return
		}
		p.logger.Printf("[%s] %s %s:%s failed: %v", p.cfg.Mode, r.Method, host, port, err)
		http.Error(w, "NetMode upstream request failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	removeHopByHopHeaders(resp.Header)
	for k, values := range resp.Header {
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	p.logger.Printf("[%s] HTTP %s %s:%s -> %d", p.cfg.Mode, r.Method, host, port, resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = copyBuffered(w, resp.Body)
	}
}

// dialPlainUpstream resolves host through the DoH resolver, refuses loopback
// and unspecified answers, then dials the resolved addresses with Happy
// Eyeballs. It is the plain-HTTP counterpart of dialUpstream.
func (p *Proxy) dialPlainUpstream(ctx context.Context, host, port string) (net.Conn, error) {
	if !p.allowLoopback && isLoopbackHostName(host) {
		return nil, errLoopbackTarget
	}
	ips, err := p.resolver.LookupIP(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("DoH resolve %s: %w", host, err)
	}
	if !p.allowLoopback {
		for _, ip := range ips {
			if ip.IsLoopback() || ip.IsUnspecified() {
				return nil, errLoopbackTarget
			}
		}
	}
	dialer := &net.Dialer{
		Timeout:   6 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   protectControl(p.cfg.Protect),
	}
	conn, err := dialHappyEyeballs(ctx, dialer, port, interleaveAddresses(ips), HappyEyeballsDelay)
	if err != nil {
		return nil, fmt.Errorf("all resolved addresses for %s failed: %w", host, err)
	}
	return conn, nil
}

// relaySocketBufferSize is the best-effort send/receive socket buffer size
// applied to proxied TCP sockets to keep large downloads and uploads flowing
// without window stalls on fast lines. The OS silently clamps it when its
// maximum is lower.
const relaySocketBufferSize = 4 << 20

// tuneSocketBuffers enables TCP_NODELAY and requests large socket buffers on
// a TCP connection. Errors (especially kernel caps on read/write buffer size)
// are intentionally ignored: buffering is an optimization, never a failure.
func tuneSocketBuffers(tc *net.TCPConn) {
	if tc == nil {
		return
	}
	_ = tc.SetNoDelay(true)
	_ = tc.SetKeepAlive(true)
	_ = tc.SetKeepAlivePeriod(30 * time.Second)
	_ = tc.SetReadBuffer(relaySocketBufferSize)
	_ = tc.SetWriteBuffer(relaySocketBufferSize)
}

// TuneTCPConn applies NetMode's tuned socket options (TCP_NODELAY, keep-alive
// and best-effort 4 MB send/receive buffers) to a TCP connection. Non-TCP
// connections are left untouched.
func TuneTCPConn(conn net.Conn) {
	if tc, ok := conn.(*net.TCPConn); ok {
		tuneSocketBuffers(tc)
	}
}

// HappyEyeballsDelay is the stagger between consecutive dial attempts while
// racing resolved addresses (RFC 8305 style). The first address is dialed
// immediately; each following address starts after this delay or as soon as
// the previous attempt fails.
const HappyEyeballsDelay = 250 * time.Millisecond

// interleaveAddresses arranges resolved addresses so consecutive dial
// attempts alternate address families, keeping the resolver's order within
// each family. The first address stays first.
func interleaveAddresses(ips []net.IP) []net.IP {
	var v4, v6 []net.IP
	var order []bool // true = v6 group, false = v4 group, in first-seen order
	seen := map[bool]bool{}
	for _, ip := range ips {
		isV6 := ip.To4() == nil
		if isV6 {
			v6 = append(v6, ip)
		} else {
			v4 = append(v4, ip)
		}
		if !seen[isV6] {
			seen[isV6] = true
			order = append(order, isV6)
		}
	}
	out := make([]net.IP, 0, len(ips))
	for len(out) < len(ips) {
		for _, isV6 := range order {
			if isV6 && len(v6) > 0 {
				out = append(out, v6[0])
				v6 = v6[1:]
			} else if !isV6 && len(v4) > 0 {
				out = append(out, v4[0])
				v4 = v4[1:]
			}
		}
	}
	return out
}

type dialResult struct {
	conn net.Conn
	err  error
}

// dialHappyEyeballs races TCP connections to ips with a staggered start and
// returns the first connected socket. Losing dials are canceled and any
// socket that still completes is closed.
func dialHappyEyeballs(ctx context.Context, dialer *net.Dialer, port string, ips []net.IP, stagger time.Duration) (net.Conn, error) {
	if len(ips) == 0 {
		return nil, errors.New("no addresses to dial")
	}
	dialCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan dialResult, len(ips))
	launch := func(ip net.IP) {
		go func() {
			conn, err := dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(ip.String(), port))
			if err == nil {
				if tc, ok := conn.(*net.TCPConn); ok {
					tuneSocketBuffers(tc)
				}
			}
			results <- dialResult{conn: conn, err: err}
		}()
	}

	launch(ips[0])
	started, pending := 1, 1
	var lastErr error

	var timer *time.Timer
	var timerC <-chan time.Time
	resetTimer := func() {
		if started >= len(ips) {
			timerC = nil
			return
		}
		if timer == nil {
			timer = time.NewTimer(stagger)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(stagger)
		}
		timerC = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	resetTimer()

	for pending > 0 {
		select {
		case r := <-results:
			pending--
			if r.err == nil {
				cancel()
				remaining := pending
				go func() {
					for i := 0; i < remaining; i++ {
						if late := <-results; late.conn != nil {
							_ = late.conn.Close()
						}
					}
				}()
				return r.conn, nil
			}
			lastErr = r.err
			if started < len(ips) {
				launch(ips[started])
				started++
				pending++
				resetTimer()
			}
		case <-timerC:
			timerC = nil
			if started < len(ips) {
				launch(ips[started])
				started++
				pending++
				resetTimer()
			}
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			pending = 0
		}
	}
	if lastErr == nil {
		lastErr = errors.New("all dial attempts failed")
	}
	return nil, lastErr
}

func (p *Proxy) dialUpstream(ctx context.Context, host, port string) (net.Conn, error) {
	ips, err := p.resolver.LookupIP(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("DoH resolve %s: %w", host, err)
	}
	dialer := &net.Dialer{
		Timeout:   6 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   protectControl(p.cfg.Protect),
	}
	conn, err := dialHappyEyeballs(ctx, dialer, port, interleaveAddresses(ips), HappyEyeballsDelay)
	if err != nil {
		return nil, fmt.Errorf("all resolved addresses for %s failed: %w", host, err)
	}
	return conn, nil
}

// relayBufferSize is the per-direction copy buffer drawn from relayBufferPool.
const relayBufferSize = 256 * 1024

var relayBufferPool = sync.Pool{
	New: func() any {
		b := make([]byte, relayBufferSize)
		return &b
	},
}

// copyBuffered copies src to dst using a pooled relay-sized buffer.
func copyBuffered(dst io.Writer, src io.Reader) (int64, error) {
	bufp := relayBufferPool.Get().(*[]byte)
	defer relayBufferPool.Put(bufp)
	return io.CopyBuffer(dst, src, *bufp)
}

func (p *Proxy) relay(client net.Conn, rawClient net.Conn, upstream net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if p.cfg.Mode == ModeSplit {
			_ = relaySplitTunnel(client, upstream, p.splitOpts)
		} else {
			_, _ = copyBuffered(upstream, client)
		}
		closeWrite(upstream)
	}()
	go func() {
		defer wg.Done()
		_, _ = copyBuffered(client, upstream)
		closeWrite(rawClient)
	}()
	wg.Wait()
	_ = upstream.Close()
	_ = rawClient.Close()
}

func (p *Proxy) reportECH(ctx context.Context, host string) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return
	}
	p.mu.Lock()
	info, ok := p.echCache[host]
	p.mu.Unlock()
	if ok {
		p.logger.Printf("[ech] %s", info.Summary())
		return
	}

	checkCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	info, err := CheckECH(checkCtx, p.resolver, host)
	if err != nil {
		p.logger.Printf("[ech] %s: ECH lookup failed (%v) -> connecting with standard TLS", host, err)
		return
	}
	p.mu.Lock()
	p.echCache[host] = info
	p.mu.Unlock()
	if info.AdvertisesECH {
		p.logger.Printf("[ech] %s: ECH advertised in HTTPS record (ech=%s...) -> v0.1 only reports the advertisement and connects with standard TLS", host, shortValue(info.ECHConfigList, 24))
	} else {
		p.logger.Printf("[ech] %s: no ECH advertised in HTTPS/SVCB records -> connecting with standard TLS", host)
	}
}

func connectTarget(r *http.Request) (host, port string) {
	target := r.Host
	if target == "" {
		target = r.URL.Host
	}
	if h, p, err := net.SplitHostPort(target); err == nil {
		return strings.Trim(h, "[]"), p
	}
	// No port in the CONNECT target: assume the standard TLS port.
	return strings.Trim(target, "[]"), "443"
}

func closeWrite(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}
