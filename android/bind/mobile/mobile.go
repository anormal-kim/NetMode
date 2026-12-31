// Package mobile exposes the NetMode proxy engine to the Android app through
// gomobile bind. It wraps the same core proxy and the same three modes
// (doh, split, ech) that the Windows build runs.
//
// The Android app starts a VpnService whose HTTP proxy points at the local
// listener started here (127.0.0.1:<port>). Every outbound socket the engine
// opens is passed to the Protector so the app can call VpnService.protect(fd)
// and keep the engine's own traffic outside the VPN.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"github.com/anormal-kim/NetMode/core/tunnel"
)

// Protector receives the file descriptor of every outbound socket the engine
// creates before it connects. Returning false aborts that connection. On
// Android the app implements Protect by calling VpnService.protect(fd).
type Protector interface {
	Protect(fd int) bool
}

func init() {
	// Cut GC CPU and pauses on a long-lived relay without letting the heap
	// balloon on low-RAM phones: a moderate GC target only, no hard memory
	// limit (Go still respects the platform's own memory pressure).
	debug.SetGCPercent(150)
}

var (
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	running bool
	// activeProxy is the running local HTTP CONNECT proxy, kept so the app
	// can read the live DNS resolver status and trigger a re-race.
	activeProxy *core.Proxy

	tunnelMu      sync.Mutex
	tunnelEngine  *tunnel.Engine
	tunnelRunning bool

	// allowMu guards the normalized ad-block allowlist CSV remembered across
	// engine restarts (the Kotlin side persists it in SharedPreferences and
	// pushes it back with SetAdBlockAllowlist on launch).
	allowMu sync.Mutex
	allowCS string

	// adCfgMu guards the remembered category switches and My Blocklist CSV
	// (persisted by the Kotlin side and pushed back on launch).
	adCfgMu sync.Mutex
	adCats  *core.AdBlockCategories
	blockCS string
)

// tunnelConfigJSON is the JSON configuration passed from Kotlin to
// StartTunnel. Field names mirror core/tunnel.Config.
type tunnelConfigJSON struct {
	Mode             string `json:"mode"`
	DoHURL           string `json:"doh_url"`
	SplitSize        int    `json:"split_size"`
	SplitDelayMs     int    `json:"split_delay_ms"`
	MTU              int    `json:"mtu"`
	DNSAddress       string `json:"dns_address"`
	UDPIdleTimeoutMs int    `json:"udp_idle_timeout_ms"`
	// Pointer fields: when a caller (for example an older APK) omits them,
	// the tunnel defaults (AutoDNS, RandomSplit and AdBlock on) are kept.
	AutoDNS     *bool `json:"auto_dns,omitempty"`
	RandomSplit *bool `json:"random_split,omitempty"`
	AdBlock     *bool `json:"ad_block,omitempty"`
	// Allowlist carries the user's ad-block exception domains.
	Allowlist []string `json:"ad_block_allowlist,omitempty"`
	// Categories selects the built-in Ads/Tracking/Malware(Scam) lists.
	Categories *core.AdBlockCategories `json:"ad_block_categories,omitempty"`
	// Blocklist carries the user's custom denylist ("My Blocklist").
	Blocklist []string `json:"ad_block_blocklist,omitempty"`
}

// Version returns the NetMode core version string.
func Version() string {
	return core.Version
}

// DefaultDoHURL returns the DoH endpoint NetMode uses unless the user sets a
// different one in Settings.
func DefaultDoHURL() string {
	return core.DefaultDoHURL
}

// DefaultSplitSize returns the default number of ClientHello segments.
func DefaultSplitSize() int {
	return core.DefaultSplitSize
}

// DefaultSplitDelayMs returns the default delay between split segments, in
// milliseconds.
func DefaultSplitDelayMs() int {
	return int(core.DefaultSplitDelay / time.Millisecond)
}

// DefaultPort returns the default local proxy port.
func DefaultPort() int {
	return 8080
}

// Start launches the local HTTP CONNECT proxy on listen (for example
// "127.0.0.1:8080") with the given mode ("doh", "split" or "ech"). autoDNS
// enables real-time DNS switching (racing the built-in DoH resolvers),
// randomSplit enables the randomized TLS split pattern and adBlock enables
// the built-in ad/tracker blocking. It returns once the listener is bound, so
// a busy port or an invalid setting is reported immediately as an error.
// Stop shuts the proxy down again.
func Start(mode, listen, dohURL string, splitSize, splitDelayMs int, autoDNS, randomSplit, adBlock bool, protector Protector) error {
	mu.Lock()
	defer mu.Unlock()
	if running {
		return errors.New("NetMode engine is already running")
	}

	parsedMode, err := core.ParseMode(mode)
	if err != nil {
		return err
	}
	cfg := core.Config{
		Mode:        parsedMode,
		Listen:      listen,
		DoHURL:      dohURL,
		SplitSize:   splitSize,
		SplitDelay:  time.Duration(splitDelayMs) * time.Millisecond,
		AutoDNS:     autoDNS,
		RandomSplit: randomSplit,
		AdBlock:     adBlock,
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	if protector != nil {
		cfg.Protect = protector.Protect
	}
	if allow := currentAllowlist(); len(allow) > 0 {
		cfg.AdBlockAllowlist = allow
	}
	if cats := currentCategories(); cats != nil {
		c := *cats
		cfg.AdBlockCategories = &c
	}
	if block := currentCustomBlocklist(); len(block) > 0 {
		cfg.AdBlockBlocklist = block
	}

	p, err := core.NewProxy(cfg, nil)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Listen, err)
	}

	ctx, stop := context.WithCancel(context.Background())
	finished := make(chan struct{})
	cancel, done, running = stop, finished, true
	activeProxy = p
	go func() {
		defer close(finished)
		_ = p.Serve(ctx, ln)
	}()
	return nil
}

// Stop shuts the running proxy down and waits for its listener to close. It is
// safe to call when the engine is not running.
func Stop() {
	mu.Lock()
	if !running {
		mu.Unlock()
		return
	}
	stop, finished := cancel, done
	cancel, done, running = nil, nil, false
	activeProxy = nil
	mu.Unlock()

	stop()
	<-finished
}

// IsRunning reports whether the proxy is currently serving.
func IsRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	return running
}

// StartTunnel starts NetMode's full-device userspace tunnel on an Android
// VpnService TUN file descriptor (0.0.0.0/0 with DNS 10.0.0.2). The engine takes
// ownership of fd and closes it when StopTunnel is called. Every outbound
// socket is passed to protector (VpnService.protect) before it connects.
func StartTunnel(fd int, cfgJson string, protector Protector) error {
	if fd < 0 {
		return errors.New("invalid TUN file descriptor")
	}
	// Put the descriptor into non-blocking mode so Go's runtime poller owns
	// it. os.File.Close() can then interrupt the read blocked in readLoop;
	// with a blocking descriptor Engine.Stop() (and with it the JNI call
	// holding tunnelMu, and the open TUN that keeps the VPN interface alive)
	// would hang forever.
	_ = syscall.SetNonblock(fd, true)

	// The engine takes ownership of fd immediately so every error path below
	// closes the descriptor before returning to Kotlin.
	file := os.NewFile(uintptr(fd), "netmode-tun")
	if file == nil {
		return errors.New("invalid TUN file descriptor")
	}
	var raw tunnelConfigJSON
	if cfgJson != "" {
		if err := json.Unmarshal([]byte(cfgJson), &raw); err != nil {
			_ = file.Close()
			return fmt.Errorf("invalid tunnel config: %w", err)
		}
	}
	cfg := tunnel.DefaultConfig()
	if raw.Mode != "" {
		mode, err := core.ParseMode(raw.Mode)
		if err != nil {
			_ = file.Close()
			return err
		}
		cfg.Mode = mode
	}
	if raw.DoHURL != "" {
		cfg.DoHURL = raw.DoHURL
	}
	if raw.SplitSize != 0 {
		cfg.SplitSize = raw.SplitSize
	}
	if raw.SplitDelayMs != 0 {
		cfg.SplitDelay = time.Duration(raw.SplitDelayMs) * time.Millisecond
	}
	if raw.MTU != 0 {
		cfg.MTU = raw.MTU
	}
	if raw.DNSAddress != "" {
		cfg.DNSAddress = raw.DNSAddress
	}
	if raw.UDPIdleTimeoutMs > 0 {
		cfg.UDPIdleTimeout = time.Duration(raw.UDPIdleTimeoutMs) * time.Millisecond
	}
	if raw.AutoDNS != nil {
		cfg.AutoDNS = *raw.AutoDNS
	}
	if raw.RandomSplit != nil {
		cfg.RandomSplit = *raw.RandomSplit
	}
	if raw.AdBlock != nil {
		adBlock := *raw.AdBlock
		cfg.AdBlock = &adBlock
	}
	if len(raw.Allowlist) > 0 {
		cfg.Allowlist = raw.Allowlist
	} else if allow := currentAllowlist(); len(allow) > 0 {
		cfg.Allowlist = allow
	}
	if raw.Categories != nil {
		c := *raw.Categories
		cfg.AdBlockCategories = &c
	} else if cats := currentCategories(); cats != nil {
		c := *cats
		cfg.AdBlockCategories = &c
	}
	if len(raw.Blocklist) > 0 {
		cfg.Blocklist = raw.Blocklist
	} else if block := currentCustomBlocklist(); len(block) > 0 {
		cfg.Blocklist = block
	}
	cfg.Normalize()
	if protector != nil {
		cfg.Protect = protector.Protect
	}
	// The app is excluded from its own VPN with addDisallowedApplication, so
	// VpnService.protect is only a redundant safety net here: a false return
	// is counted in tunnelStats().protect_rejects and last_error, but it
	// must never abort every outbound dial.
	cfg.BestEffortProtect = true
	if err := cfg.Validate(); err != nil {
		_ = file.Close()
		return err
	}

	tunnelMu.Lock()
	defer tunnelMu.Unlock()
	if tunnelRunning {
		_ = file.Close()
		return errors.New("NetMode tunnel is already running")
	}

	engine, err := tunnel.New(cfg)
	if err != nil {
		_ = file.Close()
		return err
	}
	dev := tunnel.NewFDDevice(file)
	if err := engine.Start(dev); err != nil {
		_ = dev.Close()
		return err
	}
	tunnelEngine = engine
	tunnelRunning = true
	return nil
}

// StopTunnel stops the full-device tunnel and closes its TUN descriptor. It is
// safe to call when no tunnel is running.
func StopTunnel() {
	tunnelMu.Lock()
	if !tunnelRunning {
		tunnelMu.Unlock()
		return
	}
	engine := tunnelEngine
	tunnelEngine = nil
	tunnelRunning = false
	tunnelMu.Unlock()

	if engine != nil {
		_ = engine.Stop()
	}
}

// IsTunnelRunning reports whether the full-device tunnel is currently active.
func IsTunnelRunning() bool {
	tunnelMu.Lock()
	defer tunnelMu.Unlock()
	return tunnelRunning
}

// TunnelStats returns the in-memory tunnel counters as a JSON object with
// dns_queries, tcp_flows, udp_flows, read_packets, write_packets,
// tcp_dial_errors, protect_rejects and last_error. Nothing is logged or
// persisted.
func TunnelStats() string {
	tunnelMu.Lock()
	engine := tunnelEngine
	running := tunnelRunning
	tunnelMu.Unlock()
	var stats tunnel.Stats
	if running && engine != nil {
		stats = engine.Stats()
	}
	out, err := json.Marshal(stats)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// BlockedCount returns how many ad/tracker domains the active tunnel or
// proxy session has blocked so far, or 0 when nothing is running.
func BlockedCount() int64 {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		return engine.BlockedCount()
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		return p.BlockedCount()
	}
	return 0
}

// ---------------------------------------------------------------------------
// Live DNS resolver status (in memory only)
// ---------------------------------------------------------------------------

func currentResolverStatus() (core.DNSStatus, bool) {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		return engine.DNSStatus(), true
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		return p.DNSStatus(), true
	}
	return core.DNSStatus{RTTMs: -1}, false
}

// DefaultAdBlockEnabled reports the default state of the built-in ad and
// tracker blocking (on).
func DefaultAdBlockEnabled() bool {
	return true
}

// ActiveDNSJSON returns the live DNS resolver status as JSON:
// {"auto":true,"name":"Cloudflare","url":"https://cloudflare-dns.com/dns-query","rtt_ms":8}
// With real-time DNS switching on, name/url/rtt_ms follow the fastest resolver
// of the most recent race. Returns "{}" when no engine is running. Nothing is
// logged or persisted.
func ActiveDNSJSON() string {
	status, ok := currentResolverStatus()
	if !ok {
		return "{}"
	}
	out, err := json.Marshal(status)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// ActiveDNSLabel returns the active resolver's short name ("Cloudflare",
// "Google", "Quad9" or the host of a pinned DoH URL).
func ActiveDNSLabel() string {
	status, _ := currentResolverStatus()
	return status.Name
}

// ActiveDNSURL returns the full URL of the active resolver (empty until the
// first race finishes while real-time DNS switching is on).
func ActiveDNSURL() string {
	status, _ := currentResolverStatus()
	return status.URL
}

// ActiveDNSRTTMs returns the last measured round-trip time in milliseconds,
// or -1 when unknown.
func ActiveDNSRTTMs() int64 {
	status, _ := currentResolverStatus()
	return status.RTTMs
}

// RefreshAutoDNS forces one race across the built-in DoH resolvers and updates
// the active winner, URL and RTT. Call it from a background thread; it is a
// no-op when real-time DNS switching is off or no engine is running.
func RefreshAutoDNS() {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.RefreshAutoDNS()
		return
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.RefreshAutoDNS(context.Background())
	}
}

// ResetAndRaceDNS drops the remembered fastest resolver, its RTT and every
// pooled DoH connection, then races the built-in resolvers again from scratch.
// Android calls it when the underlying network changes (Wi-Fi <-> mobile data)
// so no stale winner, stale latency or dead socket from the previous network
// survives. Call it from a background thread.
func ResetAndRaceDNS() {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.ResetAndRace()
		return
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.ResetAndRace(context.Background())
	}
}

// dnsProbeResult is the JSON payload returned by ProbeDNS.
type dnsProbeResult struct {
	OK    bool   `json:"ok"`
	Host  string `json:"host"`
	Auto  bool   `json:"auto"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	RTTMs int64  `json:"rtt_ms"`
	Error string `json:"error,omitempty"`
}

// ProbeDNS performs one live DoH lookup (bypassing the TTL cache) through the
// running engine and returns a JSON object with the result and the active
// resolver: {"ok":true,"host":"example.com","auto":true,"name":"Cloudflare",
// "url":"https://...","rtt_ms":9}. With no engine running or a failed lookup
// ok is false. It is used by the in-app protection self-check; nothing is
// logged or persisted.
func ProbeDNS() string {
	const probeHost = "example.com"
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()

	result := dnsProbeResult{Host: probeHost, RTTMs: -1}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var status core.DNSStatus
	var err error
	switch {
	case tunnelRunning && engine != nil:
		status, err = engine.ProbeDNS(ctx, probeHost)
	case p != nil:
		status, err = p.ProbeDNS(ctx, probeHost)
	default:
		err = errors.New("not connected")
	}
	if err != nil {
		result.Error = err.Error()
	} else {
		result.OK = true
	}
	result.Auto = status.Auto
	result.Name = status.Name
	result.URL = status.URL
	result.RTTMs = status.RTTMs
	out, mErr := json.Marshal(result)
	if mErr != nil {
		return "{}"
	}
	return string(out)
}

// ---------------------------------------------------------------------------
// Ad-block allowlist (live) and live stats (in memory only)
// ---------------------------------------------------------------------------

func currentAllowlist() []string {
	allowMu.Lock()
	csv := allowCS
	allowMu.Unlock()
	return core.ParseAllowlistCSV(csv)
}

// SetAdBlockAllowlist replaces the user's ad-block exceptions with the given
// comma-separated domains and applies them to the running tunnel or proxy
// immediately (no reconnect needed). Invalid entries are ignored and domains
// are normalized (lowercase, no scheme/path). It returns the normalized
// allowlist as a JSON array string, for example ["example.com","game.net"].
func SetAdBlockAllowlist(csv string) string {
	domains := core.ParseAllowlistCSV(csv)
	return applyAllowlist(domains)
}

// applyAllowlist remembers the normalized domains and pushes them into the
// live engine or proxy.
func applyAllowlist(domains []string) string {
	normalized := core.NormalizeDomainList(domains)
	allowMu.Lock()
	allowCS = strings.Join(normalized, ",")
	allowMu.Unlock()

	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.SetAllowlist(normalized)
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.SetAllowlist(normalized)
	}
	out, err := json.Marshal(normalized)
	if err != nil || out == nil {
		return "[]"
	}
	return string(out)
}

// AddAdBlockAllow adds one exception domain (one-tap allow from the recent
// blocked log) and applies it live. It returns the full allowlist as a JSON
// array string.
func AddAdBlockAllow(domain string) string {
	allowMu.Lock()
	current := core.ParseAllowlistCSV(allowCS)
	allowMu.Unlock()
	current = core.NormalizeDomainList(append(current, domain))
	return applyAllowlist(current)
}

// RemoveAdBlockAllow removes one exception domain and applies it live. It
// returns the full allowlist as a JSON array string.
func RemoveAdBlockAllow(domain string) string {
	allowMu.Lock()
	current := core.ParseAllowlistCSV(allowCS)
	allowMu.Unlock()
	next := make([]string, 0, len(current))
	for _, d := range current {
		if d != domain {
			next = append(next, d)
		}
	}
	return applyAllowlist(next)
}

// GetAdBlockAllowlist returns the active ad-block exceptions as a JSON array
// string. While an engine is running its live list is returned; otherwise the
// last list applied with SetAdBlockAllowlist is returned.
func GetAdBlockAllowlist() string {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		return marshalAllowlist(engine.Allowlist())
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		return marshalAllowlist(p.Allowlist())
	}
	return marshalAllowlist(currentAllowlist())
}

func marshalAllowlist(domains []string) string {
	if domains == nil {
		domains = []string{}
	}
	out, err := json.Marshal(domains)
	if err != nil {
		return "[]"
	}
	return string(out)
}

// statsPayload is the JSON returned by GetStatsJSON.
type statsPayload struct {
	Running bool `json:"running"`
	core.StatsSnapshot
}

// GetStatsJSON returns the live in-memory statistics for the mini stats graph
// as JSON: total_queries, blocked_ads, allowed_by_exception, rtt_samples_ms
// (up to 24 recent DoH round-trip samples), blocked_samples (24 recent
// per-interval blocked counts), bucket_ms and memory_only. Nothing is stored
// on disk or shared anywhere. Returns running=false with zeroed counters when
// no engine is active.
func GetStatsJSON() string {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()

	payload := statsPayload{Running: false, StatsSnapshot: core.EmptyStatsSnapshot()}
	switch {
	case tunnelRunning && engine != nil:
		payload.Running = true
		payload.StatsSnapshot = engine.StatsSnapshot()
	case p != nil:
		payload.Running = true
		payload.StatsSnapshot = p.StatsSnapshot()
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// adblockProbeResult is the JSON payload returned by ProbeAdBlock.
type adblockProbeResult struct {
	Host    string `json:"host"`
	Running bool   `json:"running"`
	Enabled bool   `json:"enabled"`
	Match   bool   `json:"match"`
	Blocked bool   `json:"blocked"`
	Domains int    `json:"domains"`
}

// ProbeAdBlock runs a purely local ad-block self-check for host (defaulting to
// the built-in probe ad domain): it reports whether the embedded blocklist
// covers the domain, whether the active blocker is switched on, and whether it
// would block the domain right now. No network traffic is generated and the
// blocked counter is not touched. Returns a JSON object; nothing is logged or
// persisted.
func ProbeAdBlock(host string) string {
	if host == "" {
		host = core.AdBlockProbeDomain
	}
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()

	result := adblockProbeResult{Host: host, Domains: core.BlocklistSize()}
	switch {
	case tunnelRunning && engine != nil:
		result.Running = true
		result.Enabled = engine.AdBlockEnabled()
		result.Match = core.BlocklistMatch(host)
		result.Blocked = engine.AdBlockProbe(host)
	case p != nil:
		result.Running = true
		result.Enabled = p.AdBlockEnabled()
		result.Match = core.BlocklistMatch(host)
		result.Blocked = p.AdBlockProbe(host)
	default:
		result.Match = core.BlocklistMatch(host)
	}
	out, err := json.Marshal(result)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// ---------------------------------------------------------------------------
// v0.5.6: category switches, My Blocklist, recent blocked log, list refresh
// ---------------------------------------------------------------------------

// SetDataDir tells the Go core where the app's private files directory is so
// it can keep its small blocklist-update cache there. Call it once at app
// startup (Android passes filesDir.absolutePath).
func SetDataDir(dir string) {
	core.SetStateDir(dir)
}

func currentCategories() *core.AdBlockCategories {
	adCfgMu.Lock()
	defer adCfgMu.Unlock()
	if adCats == nil {
		return nil
	}
	c := *adCats
	return &c
}

func currentCustomBlocklist() []string {
	adCfgMu.Lock()
	csv := blockCS
	adCfgMu.Unlock()
	return core.ParseAllowlistCSV(csv)
}

// SetAdBlockCategoriesJSON sets the built-in blocklist categories (Ads,
// Tracking, Malware/Scam) from a JSON object such as
// {"ads":true,"tracking":true,"malware":true}, remembers it for the next
// connect and applies it to the running tunnel or proxy immediately (cached
// DNS answers are flushed). Missing fields default to true. Returns the
// normalized JSON object.
func SetAdBlockCategoriesJSON(raw string) string {
	cats := core.DefaultAdBlockCategories()
	if strings.TrimSpace(raw) != "" {
		var in struct {
			Ads      *bool `json:"ads"`
			Tracking *bool `json:"tracking"`
			Malware  *bool `json:"malware"`
		}
		if err := json.Unmarshal([]byte(raw), &in); err == nil {
			if in.Ads != nil {
				cats.Ads = *in.Ads
			}
			if in.Tracking != nil {
				cats.Tracking = *in.Tracking
			}
			if in.Malware != nil {
				cats.Malware = *in.Malware
			}
		}
	}
	adCfgMu.Lock()
	stored := cats
	adCats = &stored
	adCfgMu.Unlock()

	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.SetCategories(cats)
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.SetCategories(cats)
	}
	out, err := json.Marshal(cats)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// GetAdBlockCategoriesJSON returns the active category switches as JSON.
func GetAdBlockCategoriesJSON() string {
	cats := core.DefaultAdBlockCategories()
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	switch {
	case tunnelRunning && engine != nil:
		cats = engine.Categories()
	case p != nil:
		cats = p.Categories()
	default:
		if c := currentCategories(); c != nil {
			cats = *c
		}
	}
	out, err := json.Marshal(cats)
	if err != nil {
		return "{}"
	}
	return string(out)
}

func applyCustomBlocklist(domains []string) string {
	normalized := core.NormalizeDomainList(domains)
	adCfgMu.Lock()
	blockCS = strings.Join(normalized, ",")
	adCfgMu.Unlock()

	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.SetCustomBlocklist(normalized)
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.SetCustomBlocklist(normalized)
	}
	out, err := json.Marshal(normalized)
	if err != nil || out == nil {
		return "[]"
	}
	return string(out)
}

// SetCustomBlocklist replaces My Blocklist (custom user denylist) with the
// given comma-separated domains and applies it live without reconnecting. It
// returns the normalized list as a JSON array string.
func SetCustomBlocklist(csv string) string {
	return applyCustomBlocklist(core.ParseAllowlistCSV(csv))
}

// AddCustomBlock adds one domain to My Blocklist and applies it live.
func AddCustomBlock(domain string) string {
	return applyCustomBlocklist(append(currentCustomBlocklist(), domain))
}

// RemoveCustomBlock removes one domain from My Blocklist and applies it live.
func RemoveCustomBlock(domain string) string {
	next := []string{}
	for _, d := range currentCustomBlocklist() {
		if d != domain {
			next = append(next, d)
		}
	}
	return applyCustomBlocklist(next)
}

// GetCustomBlocklist returns My Blocklist as a JSON array string.
func GetCustomBlocklist() string {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	switch {
	case tunnelRunning && engine != nil:
		return marshalAllowlist(engine.CustomBlocklist())
	case p != nil:
		return marshalAllowlist(p.CustomBlocklist())
	default:
		return marshalAllowlist(currentCustomBlocklist())
	}
}

// blockedLogPayload is the JSON returned by GetBlockedLogJSON.
type blockedLogPayload struct {
	Running  bool                `json:"running"`
	Entries  []core.BlockedEntry `json:"entries"`
	Capacity int                 `json:"capacity"`
}

// GetBlockedLogJSON returns the in-memory recent blocked-query ring buffer
// (up to the last 100 entries, newest first) as JSON:
// {"running":true,"entries":[{"time_ms":...,"domain":"ads.example.com",
// "category":"ads","source":"list","cname_target":"..."}],"capacity":100}.
// Nothing is stored on disk.
func GetBlockedLogJSON() string {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	payload := blockedLogPayload{Entries: []core.BlockedEntry{}, Capacity: core.BlockedLogCapacity}
	switch {
	case tunnelRunning && engine != nil:
		payload.Running = true
		if entries := engine.BlockedLog(); entries != nil {
			payload.Entries = entries
		}
	case p != nil:
		payload.Running = true
		if entries := p.BlockedLog(); entries != nil {
			payload.Entries = entries
		}
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// ClearBlockedLog empties the in-memory recent blocked log.
func ClearBlockedLog() {
	tunnelMu.Lock()
	engine := tunnelEngine
	tunnelRunning := tunnelRunning
	tunnelMu.Unlock()
	if tunnelRunning && engine != nil {
		engine.ClearBlockedLog()
	}
	mu.Lock()
	p := activeProxy
	mu.Unlock()
	if p != nil {
		p.ClearBlockedLog()
	}
}

// RefreshBlocklist downloads the latest ShadowWhisperer lists, validates
// them and saves the merged snapshot on this device for all following
// launches. It performs network access, so call it from a background thread.
// Offline or on any failure the bundled list stays active. Returns the
// RefreshResult as JSON.
func RefreshBlocklist() string {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result := core.RefreshBlocklists(ctx, nil)
	out, err := json.Marshal(result)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// MaybeRefreshBlocklist refreshes the lists only when the last successful
// update is older than 24 hours (quiet background check on connect). Call it
// from a background thread; failures are silent and the bundled/cached list
// stays active.
func MaybeRefreshBlocklist() string {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result := core.MaybeRefreshBlocklists(ctx, nil, core.DefaultBlocklistRefreshInterval)
	out, err := json.Marshal(result)
	if err != nil {
		return "{}"
	}
	return string(out)
}

// GetBlocklistStatusJSON returns the active blocklist snapshot summary as
// JSON: {"source":"bundled","ads":...","tracking":...,"malware":...,
// "total":...,"updated_at":"..."}.
func GetBlocklistStatusJSON() string {
	out, err := json.Marshal(core.BlocklistStatus())
	if err != nil {
		return "{}"
	}
	return string(out)
}

// ---------------------------------------------------------------------------
// v0.5.7: email breach check (LeakCheck Public API)
// ---------------------------------------------------------------------------

// CheckEmailBreachJSON checks whether an email address appears in known data
// breaches using the LeakCheck Public API (https://leakcheck.io). The address
// is trimmed, lower-cased and SHA-256 hashed inside the Go core; only the
// 64-character hex hash is sent to the API, and neither the address nor its
// hash is ever saved or logged. It performs network access, so call it from a
// background thread. Returns BreachResult JSON — for example
// {"ok":true,"clean":false,"found":3,"fields":["username"],"sources":[{"name":"Example","date":"2019-01"}],"attribution":"Powered by LeakCheck","attribution_url":"https://leakcheck.io"};
// on failure ok is false and error is one of invalid_email, rate_limited,
// network, timeout, server, http_error, invalid_response or api_error.
func CheckEmailBreachJSON(email string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result := core.CheckEmailBreach(ctx, email)
	out, err := json.Marshal(result)
	if err != nil {
		return `{"ok":false,"clean":false,"found":0,"fields":[],"sources":[],"error":"invalid_response","attribution":"Powered by LeakCheck","attribution_url":"https://leakcheck.io"}`
	}
	return string(out)
}
