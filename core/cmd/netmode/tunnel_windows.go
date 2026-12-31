//go:build windows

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

// tryRunTunnel starts the full-device Windows Wintun tunnel. It falls back to
// the system HTTP proxy mode when wintun.dll is absent, the process is not
// elevated or adapter setup fails.
func tryRunTunnel(cfg core.Config, out *syncWriter) (bool, int) {
	tcfg := tunnelConfigFrom(cfg)
	wt, err := tunnel.StartWindowsTunnel(tcfg, tunnel.WindowsOptions{})
	if err != nil {
		switch {
		case errors.Is(err, tunnel.ErrWintunUnavailable):
			fmt.Fprintln(out, "[NetMode] Full-device tunnel needs wintun.dll next to NetMode.exe; falling back to System HTTP Proxy mode.")
		case errors.Is(err, tunnel.ErrNotPrivileged):
			fmt.Fprintln(out, "[NetMode] Full-device tunnel needs Administrator privileges; falling back to System HTTP Proxy mode.")
		default:
			fmt.Fprintf(out, "[NetMode] Full-device tunnel could not start (%v); falling back to System HTTP Proxy mode.\n", err)
		}
		return false, 0
	}

	fmt.Fprintln(out, "----------------------------------------------------------------")
	fmt.Fprintf(out, " NetMode %s - full-device Wintun tunnel (%s)\n", core.Version, wt.Interface())
	fmt.Fprintln(out, "----------------------------------------------------------------")
	fmt.Fprintf(out, "  Mode        : %s\n", cfg.Mode.Label())
	fmt.Fprintf(out, "  DoH server  : %s\n", dohDisplay(cfg))
	fmt.Fprintf(out, "  Tunnel DNS  : %s (answered through DoH)\n", tcfg.DNSAddress)
	fmt.Fprintln(out, "  Press Ctrl+C to stop (adapter routes are removed).")
	fmt.Fprintln(out, "----------------------------------------------------------------")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startControlServer(ctx, wt, out)
	startStatusEmitter(ctx, out, statusSource{
		DNS:          func() core.DNSStatus { return wt.DNSStatus() },
		Blocked:      func() int64 { return wt.BlockedCount() },
		Stats:        wt.StatsSnapshot,
		Allowlist:    wt.Allowlist,
		Refresh:      func() { wt.RefreshAutoDNS() },
		ResetAndRace: func() { wt.ResetAndRace() },
		Extras: statusExtras{
			Mode:         cfg.Mode,
			RandomSplit:  cfg.RandomSplit,
			AdBlockOn:    wt.AdBlockEnabled,
			AdBlockProbe: embeddedAdBlockProbe,
			Categories:   wt.Categories,
			Blocklist:    wt.CustomBlocklist,
		},
	})
	<-ctx.Done()

	if err := wt.Stop(); err != nil {
		fmt.Fprintf(out, "[NetMode] Tunnel stopped with cleanup warnings: %v\n", err)
		return true, 1
	}
	st := wt.Stats()
	fmt.Fprintf(out, "[NetMode] Tunnel stopped. DNS queries: %d, TCP flows: %d, UDP flows: %d\n",
		st.DNSQueries, st.TCPFlows, st.UDPFlows)
	return true, 0
}
