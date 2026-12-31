//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/anormal-kim/NetMode/core"
	"github.com/anormal-kim/NetMode/core/tunnel"
)

// tryRunTunnel starts the full-device Linux TUN tunnel. When the process lacks
// the privileges or the setup fails, it prints a friendly message and returns
// handled=false so main can continue in HTTP proxy mode.
func tryRunTunnel(cfg core.Config, out *syncWriter) (bool, int) {
	tcfg := tunnelConfigFrom(cfg)
	lt, err := tunnel.StartLinuxTunnel(tcfg, tunnel.LinuxOptions{})
	if err != nil {
		if errors.Is(err, tunnel.ErrNotPrivileged) {
			fmt.Fprintln(out, "[NetMode] Full-device tunnel needs root or CAP_NET_ADMIN; falling back to HTTP proxy mode.")
		} else {
			fmt.Fprintf(out, "[NetMode] Full-device tunnel could not start (%v); falling back to HTTP proxy mode.\n", err)
		}
		return false, 0
	}

	fmt.Fprintln(out, "----------------------------------------------------------------")
	fmt.Fprintf(out, " NetMode %s - full-device TUN tunnel (%s)\n", core.Version, lt.Interface())
	fmt.Fprintln(out, "----------------------------------------------------------------")
	fmt.Fprintf(out, "  Mode        : %s\n", cfg.Mode.Label())
	fmt.Fprintf(out, "  DoH server  : %s\n", dohDisplay(cfg))
	fmt.Fprintf(out, "  Tunnel DNS  : %s (answered through DoH)\n", tcfg.DNSAddress)
	fmt.Fprintln(out, "  IPv4 / IPv6 : 10.0.0.1/24, fd00::1/64")
	fmt.Fprintln(out, "  Press Ctrl+C to stop (routes and resolv.conf are restored).")
	fmt.Fprintln(out, "----------------------------------------------------------------")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startControlServer(ctx, lt, out)
	startStatusEmitter(ctx, out, statusSource{
		DNS:          func() core.DNSStatus { return lt.DNSStatus() },
		Blocked:      func() int64 { return lt.BlockedCount() },
		Stats:        lt.StatsSnapshot,
		Allowlist:    lt.Allowlist,
		Refresh:      func() { lt.RefreshAutoDNS() },
		ResetAndRace: func() { lt.ResetAndRace() },
		Extras: statusExtras{
			Mode:         cfg.Mode,
			RandomSplit:  cfg.RandomSplit,
			AdBlockOn:    lt.AdBlockEnabled,
			AdBlockProbe: embeddedAdBlockProbe,
			Categories:   lt.Categories,
			Blocklist:    lt.CustomBlocklist,
		},
	})
	<-ctx.Done()

	if err := lt.Stop(); err != nil {
		fmt.Fprintf(out, "[NetMode] Tunnel stopped with restore warnings: %v\n", err)
		return true, 1
	}
	st := lt.Stats()
	fmt.Fprintf(out, "[NetMode] Tunnel stopped. DNS queries: %d, TCP flows: %d, UDP flows: %d\n",
		st.DNSQueries, st.TCPFlows, st.UDPFlows)
	return true, 0
}
