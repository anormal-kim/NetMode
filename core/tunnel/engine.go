package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	tunnelNICID         = tcpip.NICID(1)
	maxTCPInFlight      = 4096
	tunnelHTTPSPort     = 443
	dnsOverTLSPort      = 853
	linkQueueSize       = 1024
	udpBufferSize       = 65535
	tunnelIPv4Address   = "10.0.0.254"
	tunnelIPv6Address   = "fd00::fffe"
	echCheckTimeout     = 3 * time.Second
	readPacketBufferLen = 65535
	// ipv6UnreachableTTL is how long IPv6 dials are fast-failed after the
	// underlying network reported ENETUNREACH (an IPv4-only Wi-Fi / mobile
	// network while apps keep trying IPv6 QUIC). It clears on its own or as
	// soon as an IPv6 dial succeeds again.
	ipv6UnreachableTTL = 45 * time.Second
)

// errIPv6Suppressed marks a dial skipped because IPv6 is temporarily known to
// be unreachable on this network.
var errIPv6Suppressed = errors.New("IPv6 is temporarily unavailable on this network")

// Stats reports in-memory tunnel counters and the most recent short error.
// Nothing is logged or persisted.
type Stats struct {
	DNSQueries     uint64 `json:"dns_queries"`
	TCPFlows       uint64 `json:"tcp_flows"`
	UDPFlows       uint64 `json:"udp_flows"`
	ReadPackets    uint64 `json:"read_packets"`
	WritePackets   uint64 `json:"write_packets"`
	TCPDialErrors  uint64 `json:"tcp_dial_errors"`
	ProtectRejects uint64 `json:"protect_rejects"`
	Blocked        uint64 `json:"blocked"`
	LastError      string `json:"last_error"`
}

// maxLastErrorLen bounds the in-memory last_error diagnostic string.
const maxLastErrorLen = 140

type dialContextFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Engine is NetMode's userspace TUN packet forwarder.
type Engine struct {
	cfg         Config
	dnsAddr     netip.Addr
	resolver    *core.DoHResolver
	blocker     *core.AdBlocker
	stats       *core.LiveStats
	dialContext dialContextFunc
	udpDial     dialContextFunc

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	started  bool
	stopping bool
	dev      Device
	link     *channel.Endpoint
	stack    *stack.Stack
	closers  map[io.Closer]struct{}
	wg       sync.WaitGroup

	writeMu sync.Mutex

	dnsQueries     atomic.Uint64
	tcpFlows       atomic.Uint64
	udpFlows       atomic.Uint64
	readPackets    atomic.Uint64
	writePackets   atomic.Uint64
	tcpDialErrors  atomic.Uint64
	protectRejects atomic.Uint64

	// ipv6UnreachableUntil holds a UnixNano deadline while IPv6 is marked
	// unreachable (0 = IPv6 is not suppressed).
	ipv6UnreachableUntil atomic.Int64

	errMu     sync.Mutex
	lastError string
}

// New validates cfg and builds an Engine. Call Start with a Device to run it.
func New(cfg Config) (*Engine, error) {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	dnsAddr, err := netip.ParseAddr(cfg.DNSAddress)
	if err != nil || !dnsAddr.Unmap().Is4() {
		return nil, fmt.Errorf("invalid tunnel DNS address %q", cfg.DNSAddress)
	}
	e := &Engine{cfg: cfg, dnsAddr: dnsAddr.Unmap()}
	bestEffortProtect := cfg.BestEffortProtect
	if protect := cfg.Protect; protect != nil {
		// Wrap the callback so every refusal is counted and recorded for the
		// in-memory diagnostics instead of failing silently.
		e.cfg.Protect = func(fd int) bool {
			if protect(fd) {
				return true
			}
			e.protectRejects.Add(1)
			e.noteError("protect(fd) refused an outbound socket")
			return bestEffortProtect
		}
	}
	control := core.ProtectControl(e.cfg.Protect)
	resolver := core.NewDoHResolver(cfg.DoHURL)
	if cfg.AutoDNS {
		resolver.EnableAutoDNS(nil)
	}
	resolver.SetSocketProtector(e.cfg.Protect)
	blocker := core.NewAdBlocker(cfg.AdBlockEnabled())
	if cfg.AdBlockCategories != nil {
		blocker.SetCategoryConfig(*cfg.AdBlockCategories)
	}
	if len(cfg.Allowlist) > 0 {
		blocker.SetAllowlist(cfg.Allowlist)
	}
	if len(cfg.Blocklist) > 0 {
		blocker.SetCustomBlocklist(cfg.Blocklist)
	}
	stats := core.NewLiveStats()
	blocker.SetStats(stats)
	resolver.SetAdBlocker(blocker)
	resolver.SetStats(stats)
	if blocker.Enabled() {
		core.WarmBlocklist()
	}
	e.blocker = blocker
	e.stats = stats
	tcpDialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   control,
	}
	udpDialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: control,
	}
	e.resolver = resolver
	e.dialContext = tcpDialer.DialContext
	e.udpDial = udpDialer.DialContext
	return e, nil
}

// Start builds the netstack and begins forwarding packets between dev and
// protected host sockets. The Engine takes ownership of dev and closes it on
// Stop.
func (e *Engine) Start(dev Device) error {
	if dev == nil {
		return errors.New("tunnel: nil device")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return errors.New("tunnel: engine is already running")
	}

	s, link, err := e.buildStack()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.ctx, e.cancel = ctx, cancel
	e.stack, e.link, e.dev = s, link, dev
	e.closers = make(map[io.Closer]struct{})
	e.started = true
	e.stopping = false

	e.wg.Add(2)
	go func() {
		defer e.wg.Done()
		e.readLoop(dev)
	}()
	go func() {
		defer e.wg.Done()
		e.writeLoop(ctx, link)
	}()
	// Warm the DoH pool right when the tunnel connects, in the background so
	// Start (and with it Android's Connect) is never delayed.
	go e.resolver.Prewarm(context.Background())
	return nil
}

// Stop tears the netstack down, closes the device and all active flows, and
// waits for engine goroutines to finish. It is safe to call more than once.
func (e *Engine) Stop() error {
	e.mu.Lock()
	if !e.started || e.stopping {
		e.mu.Unlock()
		return nil
	}
	e.stopping = true
	cancel := e.cancel
	dev := e.dev
	link := e.link
	st := e.stack
	closers := make([]io.Closer, 0, len(e.closers))
	for c := range e.closers {
		closers = append(closers, c)
	}
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if dev != nil {
		_ = dev.Close()
	}
	for _, c := range closers {
		_ = c.Close()
	}
	if link != nil {
		link.Close()
	}
	if st != nil {
		st.Close()
		st.Wait()
	}
	e.wg.Wait()

	e.mu.Lock()
	e.started = false
	e.stopping = false
	e.dev = nil
	e.link = nil
	e.stack = nil
	e.cancel = nil
	e.closers = nil
	e.mu.Unlock()
	return nil
}

// Stats returns a snapshot of the in-memory counters and the last error.
func (e *Engine) Stats() Stats {
	var blocked uint64
	if e.blocker != nil {
		blocked = uint64(e.blocker.BlockedCount())
	}
	return Stats{
		DNSQueries:     e.dnsQueries.Load(),
		TCPFlows:       e.tcpFlows.Load(),
		UDPFlows:       e.udpFlows.Load(),
		ReadPackets:    e.readPackets.Load(),
		WritePackets:   e.writePackets.Load(),
		TCPDialErrors:  e.tcpDialErrors.Load(),
		ProtectRejects: e.protectRejects.Load(),
		Blocked:        blocked,
		LastError:      e.lastErrorString(),
	}
}

// BlockedCount returns how many ad/tracker domains the tunnel has blocked in
// this session.
func (e *Engine) BlockedCount() int64 {
	if e == nil || e.blocker == nil {
		return 0
	}
	return e.blocker.BlockedCount()
}

// DNSStatus returns the DNS resolver status (active resolver name, URL and
// RTT) from memory.
func (e *Engine) DNSStatus() core.DNSStatus {
	if e == nil || e.resolver == nil {
		return core.DNSStatus{RTTMs: -1}
	}
	return e.resolver.ActiveDNS()
}

// RefreshAutoDNS forces one race across the built-in DoH pool and updates
// the active winner. It is a no-op when real-time DNS switching is off.
func (e *Engine) RefreshAutoDNS() {
	if e == nil || e.resolver == nil {
		return
	}
	e.resolver.RefreshAutoDNS(context.Background())
}

// ResetAndRace forgets the sticky DNS winner and every pooled DoH connection,
// then races (or re-warms) the resolver on the current network. Call it when
// the underlying network changes.
func (e *Engine) ResetAndRace() {
	if e == nil || e.resolver == nil {
		return
	}
	// A new network may have working IPv6: forget any temporary suppression.
	e.clearIPv6Suppression()
	e.resolver.ResetAndRace(context.Background())
}

// ipv6Suppressed reports whether IPv6 is currently marked unreachable.
func (e *Engine) ipv6Suppressed() bool {
	return e != nil && time.Now().UnixNano() < e.ipv6UnreachableUntil.Load()
}

// markIPv6Unreachable marks IPv6 unreachable for ipv6UnreachableTTL.
func (e *Engine) markIPv6Unreachable() {
	if e == nil {
		return
	}
	until := time.Now().Add(ipv6UnreachableTTL).UnixNano()
	for {
		cur := e.ipv6UnreachableUntil.Load()
		if cur >= until || e.ipv6UnreachableUntil.CompareAndSwap(cur, until) {
			return
		}
	}
}

// clearIPv6Suppression lifts the temporary IPv6-unreachable state.
func (e *Engine) clearIPv6Suppression() {
	if e != nil {
		e.ipv6UnreachableUntil.Store(0)
	}
}

// isIPv6Host reports whether hostport (or a bare address) is an IPv6 literal.
func isIPv6Host(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.To4() == nil
}

// isNetworkUnreachable reports whether a dial error means the destination
// address family has no route on the current network (ENETUNREACH / host or
// network unreachable), which is what IPv6-only routes produce on IPv4-only
// Wi-Fi and mobile networks.
func isNetworkUnreachable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "unreachable network")
}

// dialProtected dials an upstream destination for the tunnel and applies the
// temporary IPv6-unreachable suppression: an IPv6 dial that fails with
// ENETUNREACH marks IPv6 unavailable for ipv6UnreachableTTL, and following
// IPv6 dials fail fast without touching the network or spamming last_error.
// A successful IPv6 dial clears the suppression, and IPv4 dials are never
// affected, so real IPv6 networks behave exactly as before.
func (e *Engine) dialProtected(ctx context.Context, network, dst string, dial dialContextFunc) (net.Conn, error) {
	ipv6 := isIPv6Host(dst)
	if ipv6 && e.ipv6Suppressed() {
		return nil, errIPv6Suppressed
	}
	conn, err := dial(ctx, network, dst)
	if err != nil {
		if ipv6 && isNetworkUnreachable(err) {
			first := !e.ipv6Suppressed()
			e.markIPv6Unreachable()
			if first {
				e.noteError("%s dial %s: %v", network, dst, err)
			}
			return nil, err
		}
		e.noteError("%s dial %s: %v", network, dst, err)
		return nil, err
	}
	if ipv6 {
		e.clearIPv6Suppression()
	}
	return conn, nil
}

// suppressedAAAAResponse returns an empty NOERROR wire response for an AAAA
// query while IPv6 is marked unreachable, or nil when normal resolution should
// continue. A (IPv4) and other query types are never touched, and real IPv6
// networks never set the suppression flag.
func (e *Engine) suppressedAAAAResponse(query []byte) []byte {
	if !e.ipv6Suppressed() {
		return nil
	}
	_, qtype, ok := core.DNSQuestionName(query)
	if !ok || qtype != core.TypeAAAA {
		return nil
	}
	return core.EmptyNoErrorResponse(query)
}

// ProbeDNS resolves host once over the network through the tunnel's DoH
// resolver and returns the active resolver status. It is a live health check
// used by the protection self-check.
func (e *Engine) ProbeDNS(ctx context.Context, host string) (core.DNSStatus, error) {
	if e == nil || e.resolver == nil {
		return core.DNSStatus{RTTMs: -1}, errors.New("no DoH resolver")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return e.resolver.Probe(ctx, host, core.TypeA)
}

// AdBlockEnabled reports whether the tunnel's ad/tracker blocker is on.
func (e *Engine) AdBlockEnabled() bool {
	return e != nil && e.blocker != nil && e.blocker.Enabled()
}

// AdBlockProbe reports whether host is blocked right now (blocker enabled and
// covered by the embedded list) without changing the blocked counter.
func (e *Engine) AdBlockProbe(host string) bool {
	return e != nil && e.blocker != nil && e.blocker.Match(host)
}

// StatsSnapshot returns the live in-memory statistics snapshot for the mini
// graph (query counts, blocked ads, allowlist bypasses, RTT samples and
// blocked-ads bars). Nothing is written to disk or keeps domain names.
func (e *Engine) StatsSnapshot() core.StatsSnapshot {
	if e == nil || e.stats == nil {
		return core.EmptyStatsSnapshot()
	}
	return e.stats.Snapshot()
}

// SetAllowlist replaces the user's ad-block exceptions on the live tunnel.
// Changes apply immediately to subsequent DNS queries.
func (e *Engine) SetAllowlist(domains []string) {
	if e != nil && e.blocker != nil {
		e.blocker.SetAllowlist(domains)
		if e.resolver != nil {
			e.resolver.ClearCaches()
		}
	}
}

// Allowlist returns the current ad-block exceptions (normalized, sorted).
func (e *Engine) Allowlist() []string {
	if e == nil || e.blocker == nil {
		return []string{}
	}
	return e.blocker.Allowlist()
}

// AddAllow adds one ad-block exception domain and reports whether the
// allowlist changed.
func (e *Engine) AddAllow(domain string) bool {
	if e == nil || e.blocker == nil {
		return false
	}
	return e.blocker.AddAllow(domain)
}

// RemoveAllow removes one ad-block exception domain and reports whether an
// entry was removed.
func (e *Engine) RemoveAllow(domain string) bool {
	if e == nil || e.blocker == nil {
		return false
	}
	changed := e.blocker.RemoveAllow(domain)
	if changed && e.resolver != nil {
		e.resolver.ClearCaches()
	}
	return changed
}

// Categories returns the live built-in blocklist category switches.
func (e *Engine) Categories() core.AdBlockCategories {
	if e == nil || e.blocker == nil {
		return core.AdBlockCategories{}
	}
	return e.blocker.Categories()
}

// SetCategories applies the built-in blocklist category switches live and
// clears cached DNS answers so the change takes effect immediately.
func (e *Engine) SetCategories(c core.AdBlockCategories) {
	if e == nil || e.blocker == nil {
		return
	}
	e.blocker.SetCategoryConfig(c)
	if e.resolver != nil {
		e.resolver.ClearCaches()
	}
}

// SetCustomBlocklist replaces My Blocklist on the live tunnel immediately.
func (e *Engine) SetCustomBlocklist(domains []string) {
	if e == nil || e.blocker == nil {
		return
	}
	e.blocker.SetCustomBlocklist(domains)
	if e.resolver != nil {
		e.resolver.ClearCaches()
	}
}

// CustomBlocklist returns the current My Blocklist domains (normalized).
func (e *Engine) CustomBlocklist() []string {
	if e == nil || e.blocker == nil {
		return []string{}
	}
	return e.blocker.CustomBlocklist()
}

// AddBlock adds one domain to My Blocklist; returns true when it changed.
func (e *Engine) AddBlock(domain string) bool {
	if e == nil || e.blocker == nil {
		return false
	}
	changed := e.blocker.AddBlock(domain)
	if changed && e.resolver != nil {
		e.resolver.ClearCaches()
	}
	return changed
}

// RemoveBlock removes one domain from My Blocklist; returns true when it
// changed.
func (e *Engine) RemoveBlock(domain string) bool {
	if e == nil || e.blocker == nil {
		return false
	}
	changed := e.blocker.RemoveBlock(domain)
	if changed && e.resolver != nil {
		e.resolver.ClearCaches()
	}
	return changed
}

// BlockedLog returns up to the last 100 blocked queries (newest first) from
// memory only.
func (e *Engine) BlockedLog() []core.BlockedEntry {
	if e == nil || e.blocker == nil {
		return []core.BlockedEntry{}
	}
	return e.blocker.BlockedLog()
}

// ClearBlockedLog empties the in-memory blocked-query log.
func (e *Engine) ClearBlockedLog() {
	if e != nil && e.blocker != nil {
		e.blocker.ClearBlockedLog()
	}
}

// noteError keeps the most recent short error for in-memory diagnostics.
func (e *Engine) noteError(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if len(msg) > maxLastErrorLen {
		msg = msg[:maxLastErrorLen]
	}
	e.errMu.Lock()
	e.lastError = msg
	e.errMu.Unlock()
}

func (e *Engine) lastErrorString() string {
	e.errMu.Lock()
	defer e.errMu.Unlock()
	return e.lastError
}

// stoppingNow reports whether Stop has begun, so teardown errors caused by
// closing the device are not recorded as failures.
func (e *Engine) stoppingNow() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopping
}

func (e *Engine) buildStack() (*stack.Stack, *channel.Endpoint, error) {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, ipv6.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(linkQueueSize, uint32(e.cfg.MTU), "")
	if err := s.CreateNIC(tunnelNICID, link); err != nil {
		return nil, nil, fmt.Errorf("tunnel: create NIC: %s", err)
	}
	if err := s.SetPromiscuousMode(tunnelNICID, true); err != nil {
		return nil, nil, fmt.Errorf("tunnel: promiscuous mode: %s", err)
	}
	if err := s.SetSpoofing(tunnelNICID, true); err != nil {
		return nil, nil, fmt.Errorf("tunnel: spoofing mode: %s", err)
	}

	addr4 := net.ParseIP(tunnelIPv4Address).To4()
	if err := s.AddProtocolAddress(tunnelNICID, tcpip.ProtocolAddress{
		Protocol: ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom4Slice(addr4),
			PrefixLen: 24,
		},
	}, stack.AddressProperties{}); err != nil {
		return nil, nil, fmt.Errorf("tunnel: add IPv4 address: %s", err)
	}
	addr6 := net.ParseIP(tunnelIPv6Address).To16()
	if err := s.AddProtocolAddress(tunnelNICID, tcpip.ProtocolAddress{
		Protocol: ipv6.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{
			Address:   tcpip.AddrFrom16Slice(addr6),
			PrefixLen: 64,
		},
	}, stack.AddressProperties{}); err != nil {
		return nil, nil, fmt.Errorf("tunnel: add IPv6 address: %s", err)
	}

	s.SetRouteTable([]tcpip.Route{
		{Destination: header.IPv4EmptySubnet, NIC: tunnelNICID},
		{Destination: header.IPv6EmptySubnet, NIC: tunnelNICID},
	})

	tcpForwarder := tcp.NewForwarder(s, 0, maxTCPInFlight, e.handleTCP)
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpForwarder.HandlePacket)
	udpForwarder := udp.NewForwarder(s, e.handleUDP)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udpForwarder.HandlePacket)

	return s, link, nil
}

func (e *Engine) spawn(fn func()) bool {
	e.mu.Lock()
	if e.closers == nil || e.stopping {
		e.mu.Unlock()
		return false
	}
	e.wg.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.wg.Done()
		fn()
	}()
	return true
}

func (e *Engine) trackCloser(c io.Closer) func() {
	e.mu.Lock()
	if e.closers != nil {
		e.closers[c] = struct{}{}
	}
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		if e.closers != nil {
			delete(e.closers, c)
		}
		e.mu.Unlock()
	}
}

func (e *Engine) writeDevice(pkt []byte) {
	e.mu.Lock()
	dev := e.dev
	e.mu.Unlock()
	if dev == nil {
		return
	}
	e.writeMu.Lock()
	_, err := dev.WritePacket(pkt)
	e.writeMu.Unlock()
	if err != nil {
		if !e.stoppingNow() {
			e.noteError("write TUN: %v", err)
		}
		return
	}
	e.writePackets.Add(1)
}

// readLoop reads packets from the TUN device, intercepts UDP/53 DNS in
// userspace and injects everything else into the netstack.
func (e *Engine) readLoop(dev Device) {
	buf := make([]byte, readPacketBufferLen)
	for {
		n, err := dev.ReadPacket(buf)
		if err != nil {
			if !e.stoppingNow() {
				e.noteError("read TUN: %v", err)
			}
			return
		}
		if n <= 0 {
			continue
		}
		e.readPackets.Add(1)
		pkt := buf[:n]
		if q, ok := parseUDPDNSPacket(pkt); ok {
			query := append([]byte(nil), q.payload...)
			e.dnsQueries.Add(1)
			e.spawn(func() { e.answerDNSQuery(q, query) })
			continue
		}
		var proto tcpip.NetworkProtocolNumber
		switch pkt[0] >> 4 {
		case 4:
			proto = header.IPv4ProtocolNumber
		case 6:
			proto = header.IPv6ProtocolNumber
		default:
			continue
		}
		// gVisor retains the packet buffer asynchronously, so hand it its own
		// copy instead of the reused read buffer.
		data := append([]byte(nil), pkt...)
		pb := stack.NewPacketBuffer(stack.PacketBufferOptions{
			Payload: buffer.MakeWithData(data),
		})
		e.link.InjectInbound(proto, pb)
	}
}

// writeLoop drains packets emitted by the netstack and writes them to the TUN
// device.
func (e *Engine) writeLoop(ctx context.Context, link *channel.Endpoint) {
	for {
		pkt := link.ReadContext(ctx)
		if pkt == nil {
			return
		}
		view := pkt.ToView()
		e.writeDevice(view.AsSlice())
		view.Release()
		pkt.DecRef()
	}
}

func (e *Engine) answerDNSQuery(q udpDNSPacket, query []byte) {
	if resp, blocked := e.blockedDNSResponse(query); blocked {
		if e.stats != nil {
			e.stats.RecordQuery()
		}
		e.writeDevice(buildUDPDNSPacket(q, resp))
		return
	}
	if resp := e.suppressedAAAAResponse(query); resp != nil {
		if e.stats != nil {
			e.stats.RecordQuery()
		}
		e.writeDevice(buildUDPDNSPacket(q, resp))
		return
	}
	resp, err := e.resolver.QueryWire(e.ctx, query)
	if err != nil || len(resp) == 0 {
		if err != nil {
			e.noteError("dns: %v", err)
		}
		resp = servfailResponse(query)
		if len(resp) == 0 {
			return
		}
	}
	maxSize := MaxDNSResponseSize
	if limit := e.cfg.MTU - 48; limit < maxSize {
		maxSize = limit
	}
	if maxSize < 512 {
		maxSize = 512
	}
	if len(resp) > maxSize {
		resp = truncateDNSResponse(resp)
	}
	e.writeDevice(buildUDPDNSPacket(q, resp))
}

// blockedDNSResponse returns the synthetic sinkhole DNS response when the
// queried name is on the ad/tracker blocklist. It also bumps the blocked
// counter once per query. Names on the user's allowlist skip this fast path
// without being counted twice: the resolver applies (and counts) the bypass.
func (e *Engine) blockedDNSResponse(query []byte) ([]byte, bool) {
	if e.blocker == nil {
		return nil, false
	}
	host, _, ok := core.DNSQuestionName(query)
	if !ok || e.blocker.Allowlisted(host) || !e.blocker.ShouldBlock(host) {
		return nil, false
	}
	resp := core.BlockedDNSResponse(query)
	if len(resp) == 0 {
		return nil, false
	}
	return resp, true
}

// isUnspecifiedAddr reports whether addr is the all-zeros sinkhole address
// (0.0.0.0 or ::) returned for blocked names. Connections to it are refused
// immediately instead of being dialed (0.0.0.0 would otherwise reach the
// local host).
func isUnspecifiedAddr(addr tcpip.Address) bool {
	b := addr.AsSlice()
	if len(b) == 0 {
		return false
	}
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// isVirtualDNSPort853 reports whether a flow targets port 853 on the tunnel's
// virtual DNS address (cfg.DNSAddress).
//
// Android's opportunistic Private DNS probe sends DNS-over-TLS (TCP/853) and
// DNS-over-QUIC (UDP/853) probes to the DNS server address advertised by the
// VPN. Nothing listens on the virtual DNS address, so dialing it out would
// stall until the upstream dial times out. Rejecting these probes at once lets
// Android fall back to plain DNS on port 53, which NetMode answers from its
// cached DoH resolver. Port 853 traffic to any other address (for example
// 1.1.1.1:853 or dns.google:853 for strict Private DNS hostnames) is left
// untouched. IPv4-mapped IPv6 addresses are compared after unmapping.
func (e *Engine) isVirtualDNSPort853(id stack.TransportEndpointID) bool {
	if id.LocalPort != dnsOverTLSPort {
		return false
	}
	addr, ok := netip.AddrFromSlice(id.LocalAddress.AsSlice())
	if !ok {
		return false
	}
	return addr.Unmap() == e.dnsAddr
}

// handleTCP is called by gVisor's TCP forwarder (in its own goroutine) for
// every incoming SYN.
func (e *Engine) handleTCP(r *tcp.ForwarderRequest) {
	id := r.ID()
	if e.isVirtualDNSPort853(id) {
		// Complete(true) without CreateEndpoint sends a TCP RST, so the
		// client gets an immediate connection refused instead of waiting
		// for a dial timeout. This is an expected probe, not a dial error.
		r.Complete(true)
		return
	}
	if isUnspecifiedAddr(id.LocalAddress) {
		// Blocked sinkhole destination (0.0.0.0 / ::): refuse at once.
		r.Complete(true)
		return
	}
	e.tcpFlows.Add(1)

	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		e.noteError("tcp endpoint: %v", terr)
		r.Complete(true)
		return
	}
	r.Complete(false)
	client := gonet.NewTCPConn(&wq, ep)

	if id.LocalPort == 53 {
		if !e.spawn(func() { e.serveTCPDNS(client) }) {
			_ = client.Close()
		}
		return
	}
	applyMode := id.LocalPort == tunnelHTTPSPort
	if !e.spawn(func() { e.serveTCP(client, id, applyMode) }) {
		_ = client.Close()
	}
}

func (e *Engine) serveTCP(client *gonet.TCPConn, id stack.TransportEndpointID, applyMode bool) {
	untrackClient := e.trackCloser(client)
	defer func() {
		_ = client.Close()
		untrackClient()
	}()

	dst := net.JoinHostPort(id.LocalAddress.String(), strconv.Itoa(int(id.LocalPort)))
	if isIPv6Host(dst) && e.ipv6Suppressed() {
		// IPv6 is temporarily known unreachable: close at once instead of
		// dialing and repeating the same error.
		return
	}
	upstream, err := e.dialProtected(e.ctx, "tcp", dst, e.dialContext)
	if err != nil {
		if !errors.Is(err, errIPv6Suppressed) {
			e.tcpDialErrors.Add(1)
		}
		return
	}
	untrackUpstream := e.trackCloser(upstream)
	defer func() {
		_ = upstream.Close()
		untrackUpstream()
	}()
	core.TuneTCPConn(upstream)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if applyMode && e.cfg.Mode != core.ModeDoH {
			_ = e.forwardClientMode(client, upstream)
		} else {
			_, _ = copyBuffered(upstream, client)
		}
		closeWrite(upstream)
	}()
	go func() {
		defer wg.Done()
		_, _ = copyBuffered(client, upstream)
		closeWrite(client)
	}()
	wg.Wait()
}

// serveTCPDNS answers DNS-over-TCP queries (2-byte length prefixed) using the
// same cached DoH resolver as UDP DNS.
func (e *Engine) serveTCPDNS(client *gonet.TCPConn) {
	untrack := e.trackCloser(client)
	defer func() {
		_ = client.Close()
		untrack()
	}()
	lengthBuf := make([]byte, 2)
	for {
		if _, err := io.ReadFull(client, lengthBuf); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(lengthBuf))
		if n == 0 {
			return
		}
		query := make([]byte, n)
		if _, err := io.ReadFull(client, query); err != nil {
			return
		}
		e.dnsQueries.Add(1)
		if resp, blocked := e.blockedDNSResponse(query); blocked {
			if e.stats != nil {
				e.stats.RecordQuery()
			}
			if len(resp) > 65535 {
				return
			}
			out := make([]byte, 2+len(resp))
			binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
			copy(out[2:], resp)
			if _, err := client.Write(out); err != nil {
				return
			}
			continue
		}
		if resp := e.suppressedAAAAResponse(query); resp != nil {
			if e.stats != nil {
				e.stats.RecordQuery()
			}
			if len(resp) > 65535 {
				return
			}
			out := make([]byte, 2+len(resp))
			binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
			copy(out[2:], resp)
			if _, werr := client.Write(out); werr != nil {
				return
			}
			continue
		}
		resp, err := e.resolver.QueryWire(e.ctx, query)
		if err != nil || len(resp) == 0 {
			if err != nil {
				e.noteError("dns: %v", err)
			}
			resp = servfailResponse(query)
		}
		if len(resp) == 0 || len(resp) > 65535 {
			return
		}
		out := make([]byte, 2+len(resp))
		binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
		copy(out[2:], resp)
		if _, err := client.Write(out); err != nil {
			return
		}
	}
}

// forwardClientMode applies NetMode's split or ECH logic to the first TLS
// record from the client, mirroring the HTTP CONNECT proxy.
func (e *Engine) forwardClientMode(client net.Conn, upstream net.Conn) error {
	first, isTLS, err := readFirstTLSRecord(client)
	if len(first) > 0 {
		if isTLS {
			switch e.cfg.Mode {
			case core.ModeSplit:
				if werr := core.WriteSplitHello(upstream, first, core.SplitOptions{
					Segments:  e.cfg.SplitSize,
					Delay:     e.cfg.SplitDelay,
					Randomize: e.cfg.RandomSplit,
				}); werr != nil {
					return werr
				}
			case core.ModeECH:
				if host, herr := core.ParseClientHelloSNI(first); herr == nil && host != "" {
					checkCtx, cancel := context.WithTimeout(e.ctx, echCheckTimeout)
					_, _ = core.CheckECH(checkCtx, e.resolver, host)
					cancel()
				}
				if _, werr := upstream.Write(first); werr != nil {
					return werr
				}
			default:
				if _, werr := upstream.Write(first); werr != nil {
					return werr
				}
			}
		} else if _, werr := upstream.Write(first); werr != nil {
			return werr
		}
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	_, err = copyBuffered(upstream, client)
	return err
}

func readFirstTLSRecord(r io.Reader) ([]byte, bool, error) {
	header := make([]byte, 5)
	n, err := io.ReadFull(r, header)
	if err != nil {
		return header[:n], false, err
	}
	if header[0] != 0x16 || header[1] != 0x03 {
		return header, false, nil
	}
	recLen := int(binary.BigEndian.Uint16(header[3:5]))
	if recLen == 0 || recLen > 16384+2048 {
		return header, false, nil
	}
	out := make([]byte, 5+recLen)
	copy(out, header)
	if _, err := io.ReadFull(r, out[5:]); err != nil {
		return out, true, err
	}
	return out, true, nil
}

// handleUDP is passed to gVisor's UDP forwarder for every new UDP session.
func (e *Engine) handleUDP(r *udp.ForwarderRequest) bool {
	id := r.ID()
	if id.LocalPort == 53 {
		// DNS packets are intercepted before reaching the netstack.
		return false
	}
	if e.isVirtualDNSPort853(id) {
		// Drop DNS-over-QUIC probes to the virtual DNS address instead of
		// dialing out and stalling until timeout.
		return false
	}
	if isUnspecifiedAddr(id.LocalAddress) {
		// Blocked sinkhole destination (0.0.0.0 / ::): drop silently.
		return false
	}
	e.udpFlows.Add(1)
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		return false
	}
	client := gonet.NewUDPConn(&wq, ep)
	if !e.spawn(func() { e.serveUDP(client, id) }) {
		_ = client.Close()
	}
	return true
}

func (e *Engine) serveUDP(client *gonet.UDPConn, id stack.TransportEndpointID) {
	untrackClient := e.trackCloser(client)
	dst := net.JoinHostPort(id.LocalAddress.String(), strconv.Itoa(int(id.LocalPort)))
	if isIPv6Host(dst) && e.ipv6Suppressed() {
		// IPv6 is temporarily known unreachable: drop silently instead of
		// dialing and repeating the same error (apps fall back to IPv4 QUIC).
		_ = client.Close()
		untrackClient()
		return
	}
	hostConn, err := e.dialProtected(e.ctx, "udp", dst, e.udpDial)
	if err != nil {
		_ = client.Close()
		untrackClient()
		return
	}
	untrackHost := e.trackCloser(hostConn)
	idle := e.cfg.UDPIdleTimeout
	if idle <= 0 {
		idle = DefaultUDPIdleTimeout
	}

	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			_ = client.Close()
			_ = hostConn.Close()
		})
	}
	defer func() {
		closeBoth()
		untrackClient()
		untrackHost()
	}()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer closeBoth()
		bufp := udpRelayPool.Get().(*[]byte)
		defer udpRelayPool.Put(bufp)
		buf := *bufp
		for {
			_ = client.SetReadDeadline(time.Now().Add(idle))
			n, rerr := client.Read(buf)
			if rerr != nil {
				return
			}
			if n > 0 {
				if _, werr := hostConn.Write(buf[:n]); werr != nil {
					return
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		defer closeBoth()
		bufp := udpRelayPool.Get().(*[]byte)
		defer udpRelayPool.Put(bufp)
		buf := *bufp
		for {
			_ = hostConn.SetReadDeadline(time.Now().Add(idle))
			n, rerr := hostConn.Read(buf)
			if rerr != nil {
				return
			}
			if n > 0 {
				if _, werr := client.Write(buf[:n]); werr != nil {
					return
				}
			}
		}
	}()
	wg.Wait()
}

// udpRelayPool recycles the 64 KiB per-direction buffers used by UDP flows so
// busy game/QUIC traffic does not allocate on every session.
var udpRelayPool = sync.Pool{
	New: func() any {
		b := make([]byte, udpBufferSize)
		return &b
	},
}

const relayBufSize = 256 * 1024

var relayPool = sync.Pool{
	New: func() any {
		b := make([]byte, relayBufSize)
		return &b
	},
}

func copyBuffered(dst io.Writer, src io.Reader) (int64, error) {
	bufp := relayPool.Get().(*[]byte)
	defer relayPool.Put(bufp)
	return io.CopyBuffer(dst, src, *bufp)
}

func closeWrite(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}
