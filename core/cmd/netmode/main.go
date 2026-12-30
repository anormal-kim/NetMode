// Command netmode is the Windows (and cross-platform) console entrypoint for
// NetMode's mode-selectable local HTTP CONNECT proxy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

const usageText = `NetMode v0.1.0 - mode-selectable network utility (local HTTP CONNECT proxy)

Usage:
  netmode [options]

Modes (--mode):
  doh     Resolve hostnames via DoH (JSON API) and connect directly to the resolved IP
  split   Split the TLS ClientHello across multiple TCP segments (2-segment split by default)
  ech     Check HTTPS/SVCB records for ECH advertisement (v0.1 connects with normal TLS)
  vpn     Validate and display a WireGuard configuration (v0.1 stub; tunnel planned for v0.2)

Options:
  --mode string            Operating mode: doh | split | ech | vpn (default "doh")
  --listen string          Local proxy address (default "127.0.0.1:8080")
  --doh-url string         DoH endpoint URL (default "https://cloudflare-dns.com/dns-query")
  --split-size int         Number of TCP segments for the ClientHello, 2-64 (default 2)
  --split-delay-ms int     Delay between split segments in milliseconds (default 10)
  --check string           Inspect DNS (A/AAAA) and HTTPS/ECH support for a domain, then exit
  --vpn-endpoint string    WireGuard endpoint host:port (v0.1 config stub)
  --vpn-public-key string  WireGuard server public key, base64 (v0.1 config stub)
  --version                Print version
  --help                   Print this help

Examples:
  netmode --mode doh --listen 127.0.0.1:8080
  netmode --mode split --split-size 2
  netmode --mode ech
  netmode --check example.com
  netmode --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64>

Using the proxy (from another terminal):
  curl -x http://127.0.0.1:8080 https://example.com
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	setupConsole()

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
	checkFlag := fs.String("check", "", "")
	vpnEndpointFlag := fs.String("vpn-endpoint", "", "")
	vpnPublicKeyFlag := fs.String("vpn-public-key", "", "")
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
	cfg.VPN.Endpoint = strings.TrimSpace(*vpnEndpointFlag)
	cfg.VPN.PublicKey = strings.TrimSpace(*vpnPublicKeyFlag)
	cfg.Normalize()

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "[NetMode] Configuration error: %v\n", err)
		return 2
	}

	if domain := strings.TrimSpace(*checkFlag); domain != "" {
		return runCheck(stdout, cfg.DoHURL, domain)
	}

	if cfg.Mode == core.ModeVPN {
		return runVPNStatus(stdout, cfg)
	}

	p, err := core.NewProxy(cfg, log.New(stdout, "", 0))
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] Proxy configuration error: %v\n", err)
		return 2
	}

	printBanner(stdout, cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := p.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(stderr, "[NetMode] Proxy error: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "")
	fmt.Fprintln(stdout, "[NetMode] Shut down.")
	return 0
}

func printBanner(w io.Writer, cfg core.Config) {
	line := strings.Repeat("-", 62)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, " NetMode %s - mode-selectable network utility\n", core.Version)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, "  Mode         : %s\n", cfg.Mode.Label())
	fmt.Fprintf(w, "  Local proxy  : http://%s\n", cfg.Listen)
	fmt.Fprintf(w, "  DoH server   : %s\n", cfg.DoHURL)
	if cfg.Mode == core.ModeSplit {
		fmt.Fprintf(w, "  Split config : %d segments (%dms delay between segments)\n", cfg.SplitSize, cfg.SplitDelay/time.Millisecond)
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
		fmt.Fprintln(w, "  v0.1 only reports the advertisement and connects with normal TLS.")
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
			fmt.Fprintln(stdout, "  ECH        : not advertised - connects with normal TLS")
		}
	}

	if failed {
		return 1
	}
	return 0
}

func runVPNStatus(stdout io.Writer, cfg core.Config) int {
	tunnel := core.NewVPNTunnel(cfg.VPN)
	status := tunnel.Status()
	line := strings.Repeat("-", 62)

	fmt.Fprintln(stdout, strings.Repeat("=", 62))
	fmt.Fprintf(stdout, " NetMode %s - WireGuard VPN (v0.1 config/status stub)\n", core.Version)
	fmt.Fprintln(stdout, strings.Repeat("=", 62))
	stateText := "not configured"
	if status.Configured {
		stateText = "configured"
	}
	fmt.Fprintf(stdout, "  Status       : %s\n", stateText)
	fmt.Fprintf(stdout, "  Endpoint     : %s\n", orNone(status.Endpoint))
	fmt.Fprintf(stdout, "  Public key   : %s\n", orNone(status.PublicKey))
	fmt.Fprintf(stdout, "  AllowedIPs   : %s\n", listOrNone(cfg.VPN.AllowedIPs))
	fmt.Fprintf(stdout, "  DNS          : %s\n", orNone(cfg.VPN.DNS))
	fmt.Fprintf(stdout, "  MTU          : %d\n", cfg.VPN.MTU)
	fmt.Fprintln(stdout, line)
	fmt.Fprintf(stdout, "  Note         : %s\n", status.Message)
	fmt.Fprintln(stdout, "  Info         : WireGuard tunnel transport (handshake and encryption) is planned for v0.2.")
	return 0
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "not set"
	}
	return s
}
