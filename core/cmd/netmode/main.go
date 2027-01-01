// Command netmode is the Windows (and cross-platform) console entrypoint for
// NetMode's mode-selectable local HTTP CONNECT proxy.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

const usageText = `NetMode v0.6.1 - mode-selectable network utility (local HTTP CONNECT proxy / full-device TUN tunnel / NetSend)

On Windows, NetMode.exe (the desktop app) launches this proxy engine automatically.
Run netmode from a console to use the proxy directly with the options below.

Usage:
  netmode [options]           Run the proxy in this console with the options below

Modes (--mode):
  doh     Resolve hostnames via DoH (RFC 8484 application/dns-message) and connect directly to the resolved IP
  split   Split the TLS ClientHello across multiple TCP segments (2-segment split by default)
  ech     Check HTTPS/SVCB records for ECH advertisement, then connect with standard TLS

Options:
  --mode string            Operating mode: doh | split | ech (default "doh")
  --listen string          Local proxy address (default "127.0.0.1:8080")
  --doh-url string         DoH endpoint URL (default "https://cloudflare-dns.com/dns-query")
  --auto-dns               Race the built-in DoH resolvers (Cloudflare, Google, Quad9) and use the fastest (default true)
  --random-split           Vary the TLS split pattern and timing on every connection in split mode (default true)
  --adblock                Block ad, tracker, malware and scam domains with the built-in ShadowWhisperer (Unlicense) list (default true)
  --adblock-ads            Block the Ads category (default true)
  --adblock-tracking       Block the Tracking category (default true)
  --adblock-malware        Block the Malware/Scam category (default true)
  --adblock-allow string   Comma-separated ad-block exception domains (for example example.com,game.net); subdomains are allowed too
  --adblock-block string   Comma-separated My Blocklist domains to always block (on top of the built-in lists)
  --refresh-blocklist      Download and apply the latest ShadowWhisperer lists, then exit (falls back to the bundled list offline)
  --recover                Clean up system proxy/route residue left by a crashed previous run, then exit
  --split-size int         Number of TCP segments for the ClientHello, 2-64 (default 2)
  --split-delay-ms int     Delay between split segments in milliseconds (default 1)
  --tunnel                 Route all device traffic through a full-device TUN tunnel (fallback: HTTP proxy)
  --check string           Inspect DNS (A/AAAA) and HTTPS/ECH support for a domain, then exit
  --adblock-probe string   Check the embedded blocklist for a domain locally (exit 0 = blocked, 1 = not listed)
  --breach-check string    Check an email address against the LeakCheck public breach API (hashed locally, never sent in plain text) then exit
  --netsend-daemon         Run the local NetSend transfer service + daily breach watch (used by the desktop apps)
  --device-name string     Device name shown to NetSend peers (default: computer name)
  --os string              OS label announced by NetSend (windows, linux, macos)
  --data-dir string        Folder for local NetMode state such as the breach watch file
  --download-dir string    Folder where accepted NetSend files are saved (default: Downloads/NetSend)
  --netsend-port int       Preferred TCP port for NetSend transfers (default 53319)
  --discovery-port int     UDP port for NetSend LAN discovery beacons (default 53318)
  --no-discovery           Disable NetSend UDP discovery (direct IP transfers still work)
  --headless               Accepted for v0.2 compatibility; the console proxy is always the mode
  --gui                    Accepted for v0.2 compatibility; the desktop UI is now NetMode.exe
  --no-update-check        Skip the GitHub latest-release check on launch
  --version                Print version
  --help                   Print this help

Examples:
  netmode --mode doh --listen 127.0.0.1:8080
  sudo netmode --mode doh --tunnel
  netmode --mode split --split-size 2
  netmode --mode ech
  netmode --check example.com
  netmode --breach-check example@example.com
  netmode --netsend-daemon --device-name MyPC --download-dir ~/Downloads/NetSend

Using the proxy (from another terminal):
  curl -x http://127.0.0.1:8080 https://example.com
`

func main() {
	// Tune the garbage collector for a long-lived network relay: a higher GC
	// target cuts GC CPU time and pauses while a soft memory limit keeps the
	// heap bounded on desktop machines. Both are safe: Go never refuses an
	// allocation when a soft limit is reached.
	debug.SetGCPercent(200)
	debug.SetMemoryLimit(768 << 20)

	// Prepare console output first so os.Stdout/os.Stderr are attached before
	// run captures them (the Windows build is GUI-subsystem to avoid a console
	// flash on double-click; CLI runs attach to the parent terminal here).
	setupConsole()
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	// With no arguments, print usage and exit: the desktop UI is the separate
	// windows-wpf app (NetMode.exe), and this binary is the proxy engine it
	// launches. netmode-core is built with -H=windowsgui, so silently starting
	// an invisible long-running proxy on double-click would leave an orphan.
	if len(args) == 0 {
		fmt.Fprint(stdout, usageText)
		return 0
	}

	fs := flag.NewFlagSet("netmode", flag.ContinueOnError)
	fs.SetOutput(stderr)
	// Usage is printed explicitly below so --help goes to stdout and parse
	// errors show the full help on stderr.
	fs.Usage = func() {}

	modeFlag := fs.String("mode", string(core.ModeDoH), "")
	listenFlag := fs.String("listen", core.DefaultListen, "")
	dohURLFlag := fs.String("doh-url", core.DefaultDoHURL, "")
	splitSizeFlag := fs.Int("split-size", core.DefaultSplitSize, "")
	splitDelayFlag := fs.Int("split-delay-ms", int(core.DefaultSplitDelay/time.Millisecond), "")
	autoDNSFlag := fs.Bool("auto-dns", true, "")
	randomSplitFlag := fs.Bool("random-split", true, "")
	adBlockFlag := fs.Bool("adblock", true, "")
	adBlockAdsFlag := fs.Bool("adblock-ads", true, "")
	adBlockTrackingFlag := fs.Bool("adblock-tracking", true, "")
	adBlockMalwareFlag := fs.Bool("adblock-malware", true, "")
	adBlockAllowFlag := fs.String("adblock-allow", "", "")
	adBlockBlockFlag := fs.String("adblock-block", "", "")
	refreshBlocklistFlag := fs.Bool("refresh-blocklist", false, "")
	recoverFlag := fs.Bool("recover", false, "")
	checkFlag := fs.String("check", "", "")
	adBlockProbeFlag := fs.String("adblock-probe", "", "")
	breachCheckFlag := fs.String("breach-check", "", "")
	netSendDaemonFlag := fs.Bool("netsend-daemon", false, "")
	deviceNameFlag := fs.String("device-name", "", "")
	osNameFlag := fs.String("os", "", "")
	dataDirFlag := fs.String("data-dir", "", "")
	downloadDirFlag := fs.String("download-dir", "", "")
	netSendPortFlag := fs.Int("netsend-port", core.NetSendDefaultPort, "")
	discoveryPortFlag := fs.Int("discovery-port", core.NetSendDiscoveryPort, "")
	noDiscoveryFlag := fs.Bool("no-discovery", false, "")
	noUpdateCheckFlag := fs.Bool("no-update-check", false, "")
	tunnelFlag := fs.Bool("tunnel", false, "")
	headlessFlag := fs.Bool("headless", false, "")
	guiFlag := fs.Bool("gui", false, "")
	versionFlag := fs.Bool("version", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "[NetMode] Unknown argument(s): %s\n\n", strings.Join(fs.Args(), " "))
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if *versionFlag {
		fmt.Fprintf(stdout, "NetMode %s\n", core.Version)
		return 0
	}
	if email := strings.TrimSpace(*breachCheckFlag); email != "" {
		return runBreachCheck(stdout, email)
	}
	if *netSendDaemonFlag {
		return runNetSendDaemon(stdout, stderr, netSendDaemonOptions{
			DeviceName:       *deviceNameFlag,
			OS:               *osNameFlag,
			DataDir:          *dataDirFlag,
			DownloadDir:      *downloadDirFlag,
			ListenPort:       *netSendPortFlag,
			DiscoveryPort:    *discoveryPortFlag,
			DisableDiscovery: *noDiscoveryFlag,
		})
	}
	// --headless and --gui are accepted for v0.2 compatibility: the console
	// proxy below is the only mode this engine has, and the desktop UI is the
	// separate NetMode.exe app (windows-wpf).
	_ = headlessFlag
	_ = guiFlag

	cfg := core.DefaultConfig()
	mode, err := core.ParseMode(*modeFlag)
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] Configuration error: %v\n", err)
		return 2
	}
	cfg.Mode = mode
	cfg.Listen = *listenFlag
	cfg.DoHURL = *dohURLFlag
	cfg.SplitSize = *splitSizeFlag
	cfg.SplitDelay = time.Duration(*splitDelayFlag) * time.Millisecond
	cfg.AutoDNS = *autoDNSFlag
	cfg.RandomSplit = *randomSplitFlag
	cfg.AdBlock = *adBlockFlag
	cats := core.AdBlockCategories{Ads: *adBlockAdsFlag, Tracking: *adBlockTrackingFlag, Malware: *adBlockMalwareFlag}
	cfg.AdBlockCategories = &cats
	cfg.AdBlockAllowlist = core.ParseAllowlistCSV(*adBlockAllowFlag)
	cfg.AdBlockBlocklist = core.ParseAllowlistCSV(*adBlockBlockFlag)
	cfg.Normalize()

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "[NetMode] Configuration error: %v\n", err)
		return 2
	}

	if domain := strings.TrimSpace(*checkFlag); domain != "" {
		return runCheck(stdout, cfg.DoHURL, domain)
	}

	if host := strings.TrimSpace(*adBlockProbeFlag); host != "" {
		return runAdBlockProbe(stdout, host)
	}

	if *refreshBlocklistFlag {
		return runRefreshBlocklist(stdout)
	}

	if *recoverFlag {
		return runRecover(stdout)
	}

	out := &syncWriter{w: stdout}

	if *tunnelFlag {
		if handled, code := tryRunTunnel(cfg, out); handled {
			return code
		}
		// The Linux GUI sets this when it wants to detect tunnel failure and
		// switch to HTTP proxy mode itself with a clear status message.
		if os.Getenv("NETMODE_TUNNEL_STRICT") == "1" {
			return 3
		}
	}

	p, err := core.NewProxy(cfg, log.New(out, "", 0))
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] Proxy configuration error: %v\n", err)
		return 2
	}

	printBanner(out, cfg)

	// Check GitHub for a newer release in the background so proxy startup is
	// never delayed (for example when offline).
	if !*noUpdateCheckFlag {
		go notifyUpdate(context.Background(), out, core.Version)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Local loopback control endpoint so the desktop apps can apply ad-block
	// exceptions to the running engine without dropping the connection.
	startControlServer(ctx, p, out)

	// Emit one JSON status line per second so the desktop apps can show the
	// live winning DNS resolver and the blocked counter. The status line is
	// local stdout only; nothing is logged or persisted.
	startStatusEmitter(ctx, out, statusSource{
		DNS:          func() core.DNSStatus { return p.DNSStatus() },
		Blocked:      func() int64 { return p.BlockedCount() },
		Stats:        p.StatsSnapshot,
		Allowlist:    p.Allowlist,
		Refresh:      func() { p.RefreshAutoDNS(ctx) },
		ResetAndRace: func() { p.ResetAndRace(ctx) },
		Extras: statusExtras{
			Mode:         cfg.Mode,
			RandomSplit:  cfg.RandomSplit,
			AdBlockOn:    p.AdBlockEnabled,
			AdBlockProbe: embeddedAdBlockProbe,
			Categories:   p.Categories,
			Blocklist:    p.CustomBlocklist,
		},
	})

	if err := p.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(stderr, "[NetMode] Proxy error: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "[NetMode] Shut down.")
	return 0
}

// statusSnapshot is the JSON payload of the "[NetMode] STATUS {...}" stdout
// line consumed by the Windows and Linux desktop apps.
type statusSnapshot struct {
	Auto              bool                   `json:"auto"`
	Name              string                 `json:"name"`
	URL               string                 `json:"url"`
	RTTMs             int64                  `json:"rtt_ms"`
	Blocked           int64                  `json:"blocked"`
	Mode              string                 `json:"mode"`
	RandomSplit       bool                   `json:"random_split"`
	AdBlock           bool                   `json:"ad_block"`
	AdBlockProbe      bool                   `json:"ad_block_probe"`
	AdBlockAllowlist  []string               `json:"ad_block_allowlist"`
	AdBlockCategories core.AdBlockCategories `json:"ad_block_categories"`
	AdBlockBlocklist  []string               `json:"ad_block_blocklist"`
	Stats             *core.StatsSnapshot    `json:"stats,omitempty"`
}

// statusExtras carries the self-check fields included in every status line.
type statusExtras struct {
	Mode         core.Mode
	RandomSplit  bool
	AdBlockOn    func() bool
	AdBlockProbe func() bool
	Categories   func() core.AdBlockCategories
	Blocklist    func() []string
}

// statusSource bundles the live callbacks the status emitter reads.
type statusSource struct {
	DNS          func() core.DNSStatus
	Blocked      func() int64
	Stats        func() core.StatsSnapshot
	Allowlist    func() []string
	Refresh      func()
	ResetAndRace func()
	Extras       statusExtras
}

// embeddedAdBlockProbe reports whether the embedded blocklist covers the
// probe ad domain. It is a local lookup with no network traffic.
func embeddedAdBlockProbe() bool {
	return core.BlocklistMatch(core.AdBlockProbeDomain)
}

// writeStatusLine prints one machine-readable status line. The GUI apps parse
// the JSON after the "[NetMode] STATUS " prefix; humans can ignore it.
func writeStatusLine(w io.Writer, dns core.DNSStatus, blocked int64, extras statusExtras) {
	writeStatusSnapshot(w, dns, blocked, extras, nil, nil)
}

// writeStatusSnapshot is writeStatusLine plus the live stats snapshot and the
// ad-block allowlist exposed to the desktop apps.
func writeStatusSnapshot(w io.Writer, dns core.DNSStatus, blocked int64, extras statusExtras, stats func() core.StatsSnapshot, allowlist func() []string) {
	adBlockOn := false
	if extras.AdBlockOn != nil {
		adBlockOn = extras.AdBlockOn()
	}
	probe := false
	if extras.AdBlockProbe != nil {
		probe = extras.AdBlockProbe()
	}
	allow := []string{}
	if allowlist != nil {
		if list := allowlist(); list != nil {
			allow = list
		}
	}
	cats := core.DefaultAdBlockCategories()
	if extras.Categories != nil {
		cats = extras.Categories()
	}
	blocklist := []string{}
	if extras.Blocklist != nil {
		if list := extras.Blocklist(); list != nil {
			blocklist = list
		}
	}
	var snap *core.StatsSnapshot
	if stats != nil {
		s := stats()
		snap = &s
	}
	payload, err := json.Marshal(statusSnapshot{
		Auto:              dns.Auto,
		Name:              dns.Name,
		URL:               dns.URL,
		RTTMs:             dns.RTTMs,
		Blocked:           blocked,
		Mode:              string(extras.Mode),
		RandomSplit:       extras.RandomSplit,
		AdBlock:           adBlockOn,
		AdBlockProbe:      probe,
		AdBlockAllowlist:  allow,
		AdBlockCategories: cats,
		AdBlockBlocklist:  blocklist,
		Stats:             snap,
	})
	if err != nil {
		return
	}
	fmt.Fprintf(w, "[NetMode] STATUS %s\n", payload)
}

// statusLine writes the status line for a statusSource, forwarding its live
// stats and allowlist callbacks.
func statusLine(w io.Writer, dns core.DNSStatus, blocked int64, src statusSource) {
	writeStatusSnapshot(w, dns, blocked, src.Extras, src.Stats, src.Allowlist)
}

// networkSignature summarizes the up, non-loopback interfaces and their
// addresses. A change means the underlying network switched (for example
// Wi-Fi to mobile data or a new adapter came up).
func networkSignature() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		list := make([]string, 0, len(addrs))
		for _, a := range addrs {
			list = append(list, a.String())
		}
		sort.Strings(list)
		b.WriteString(iface.Name)
		b.WriteByte('=')
		b.WriteString(strings.Join(list, ","))
		b.WriteByte(';')
	}
	return b.String()
}

// startStatusEmitter prints a status line every second and, while real-time
// DNS switching is on, re-races the built-in resolvers in the background so
// the active resolver follows the fastest one live (same cadence as Android).
// When the machine's network interfaces change, it drops the stale winner and
// pooled DoH sockets and re-races immediately on the new network.
func startStatusEmitter(ctx context.Context, w io.Writer, src statusSource) {
	go func() {
		statusLine(w, src.DNS(), src.Blocked(), src)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		var refreshing atomic.Bool
		tick := 0
		lastNetwork := networkSignature()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			tick++
			if sig := networkSignature(); sig != lastNetwork {
				lastNetwork = sig
				if refreshing.CompareAndSwap(false, true) {
					go func() {
						defer refreshing.Store(false)
						if src.ResetAndRace != nil {
							src.ResetAndRace()
						} else if src.Refresh != nil {
							src.Refresh()
						}
					}()
				}
				continue
			}
			status := src.DNS()
			if status.Auto && src.Refresh != nil && tick%2 == 0 && refreshing.CompareAndSwap(false, true) {
				go func() {
					defer refreshing.Store(false)
					src.Refresh()
				}()
			}
			statusLine(w, src.DNS(), src.Blocked(), src)
		}
	}()
}

// runRefreshBlocklist downloads the latest ShadowWhisperer lists, applies
// them for this and every following launch and prints the result as JSON.
// Offline or on any validation failure the bundled list stays active and the
// exit code is 1.
func runRefreshBlocklist(stdout io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result := core.RefreshBlocklists(ctx, nil)
	payload, err := json.Marshal(result)
	if err == nil {
		fmt.Fprintf(stdout, "[NetMode] BLOCKLIST %s\n", payload)
	}
	if result.OK {
		return 0
	}
	return 1
}

// runRecover clears system proxy/route residue left behind by a crashed
// previous run (Linux tunnel state/routes/resolv.conf, Windows Wintun routes).
func runRecover(stdout io.Writer) int {
	result := recoverSystemState()
	payload, err := json.Marshal(result)
	if err == nil {
		fmt.Fprintf(stdout, "[NetMode] RECOVER %s\n", payload)
	}
	if result.Error != "" {
		return 1
	}
	return 0
}

// runBreachCheck checks an email address against the LeakCheck Public API.
// Only the SHA-256 hash of the trimmed, lower-cased address leaves the
// device; the plaintext address and its hash are never printed, logged or
// saved. It prints one JSON line and exits 0 when the lookup succeeded
// (clean or found) and 1 on any error.
func runBreachCheck(stdout io.Writer, email string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result := core.CheckEmailBreach(ctx, email)
	payload, err := json.Marshal(result)
	if err == nil {
		fmt.Fprintf(stdout, "[NetMode] BREACH %s\n", payload)
	}
	if result.OK {
		return 0
	}
	return 1
}

// runAdBlockProbe checks the embedded blocklist for host without any network
// access. It exits 0 when the domain is blocked and 1 when it is not listed.
func runAdBlockProbe(stdout io.Writer, host string) int {
	blocked := core.ProbeBlocklist(host)
	payload, err := json.Marshal(struct {
		Host    string `json:"host"`
		Blocked bool   `json:"blocked"`
		Domains int    `json:"domains"`
	}{Host: host, Blocked: blocked, Domains: core.BlocklistSize()})
	if err == nil {
		fmt.Fprintf(stdout, "[NetMode] ADBLOCK %s\n", payload)
	}
	if blocked {
		return 0
	}
	return 1
}

// syncWriter serializes writes to stdout so proxy logs and the asynchronous
// update notice never interleave mid-line.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func printBanner(w io.Writer, cfg core.Config) {
	line := strings.Repeat("-", 62)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, " NetMode %s - mode-selectable network utility\n", core.Version)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, "  Mode         : %s\n", cfg.Mode.Label())
	fmt.Fprintf(w, "  Local proxy  : http://%s\n", cfg.Listen)
	fmt.Fprintf(w, "  DoH server   : %s\n", dohDisplay(cfg))
	adblock := "off"
	if cfg.AdBlock {
		adblock = "on (ShadowWhisperer, Unlicense)"
	}
	fmt.Fprintf(w, "  Ad blocking  : %s\n", adblock)
	if cfg.Mode == core.ModeSplit {
		mode := "fixed"
		if cfg.RandomSplit {
			mode = "randomized"
		}
		fmt.Fprintf(w, "  Split config : %d segments (%dms delay between segments, %s pattern)\n", cfg.SplitSize, cfg.SplitDelay/time.Millisecond, mode)
	}
	fmt.Fprintln(w, line)
	switch cfg.Mode {
	case core.ModeDoH:
		fmt.Fprintln(w, "  All hostnames are resolved via DoH and dialed directly by the resolved IP.")
		fmt.Fprintln(w, "  (The system DNS resolver is not used.)")
	case core.ModeSplit:
		fmt.Fprintln(w, "  Splits the TLS ClientHello into the configured number of TCP segments.")
		fmt.Fprintln(w, "  The default 2-segment split cuts inside the SNI hostname.")
	case core.ModeECH:
		fmt.Fprintln(w, "  Checks HTTPS/SVCB records for ECH advertisement before connecting.")
		fmt.Fprintln(w, "  v0.1 reports the advertisement and connects with standard TLS.")
	}
	fmt.Fprintln(w, line)
	fmt.Fprintf(w, "[NetMode] Proxy listening on http://%s - set it as your HTTPS proxy.\n", cfg.Listen)
	fmt.Fprintf(w, "[NetMode] Try: curl -x http://%s https://example.com\n", cfg.Listen)
	fmt.Fprintln(w, "[NetMode] Press Ctrl+C to stop.")
}

func runCheck(stdout io.Writer, dohURL, domain string) int {
	resolver := core.NewDoHResolver(dohURL)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	fmt.Fprintf(stdout, "[NetMode] DNS/ECH diagnostics: %s\n", domain)
	fmt.Fprintf(stdout, "  DoH server : %s\n", dohURL)

	failed := false
	ips, err := resolver.LookupIP(ctx, domain)
	if err != nil {
		fmt.Fprintf(stdout, "  A/AAAA     : lookup failed - %v\n", err)
		failed = true
	} else {
		var v4, v6 []string
		for _, ip := range ips {
			if ip.To4() != nil {
				v4 = append(v4, ip.String())
			} else {
				v6 = append(v6, ip.String())
			}
		}
		fmt.Fprintf(stdout, "  A          : %s\n", listOrNone(v4))
		fmt.Fprintf(stdout, "  AAAA       : %s\n", listOrNone(v6))
	}

	info, err := core.CheckECH(ctx, resolver, domain)
	if err != nil {
		fmt.Fprintf(stdout, "  HTTPS      : lookup failed - %v\n", err)
		fmt.Fprintln(stdout, "  ECH        : unknown (lookup failed)")
	} else {
		if len(info.HTTPSRecords) == 0 {
			fmt.Fprintln(stdout, "  HTTPS      : no record")
		} else {
			for _, rec := range info.HTTPSRecords {
				fmt.Fprintf(stdout, "  HTTPS      : %s\n", rec.Data)
			}
		}
		if info.AdvertisesECH {
			fmt.Fprintf(stdout, "  ECH        : advertised - ech=%s\n", info.ECHConfigList)
			fmt.Fprintln(stdout, "               (v0.1 only checks the advertisement; it does not perform an encrypted ECH handshake)")
		} else {
			fmt.Fprintln(stdout, "  ECH        : not advertised - connects with standard TLS")
		}
	}

	if failed {
		return 1
	}
	return 0
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}
