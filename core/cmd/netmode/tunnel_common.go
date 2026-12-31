package main

import (
	"github.com/anormal-kim/NetMode/core"
	"github.com/anormal-kim/NetMode/core/tunnel"
)

// tunnelConfigFrom carries the proxy settings into the full-device tunnel
// configuration.
func tunnelConfigFrom(cfg core.Config) tunnel.Config {
	tcfg := tunnel.DefaultConfig()
	tcfg.Mode = cfg.Mode
	tcfg.DoHURL = cfg.DoHURL
	tcfg.SplitSize = cfg.SplitSize
	tcfg.SplitDelay = cfg.SplitDelay
	tcfg.AutoDNS = cfg.AutoDNS
	tcfg.RandomSplit = cfg.RandomSplit
	adBlock := cfg.AdBlock
	tcfg.AdBlock = &adBlock
	if cfg.AdBlockCategories != nil {
		cats := *cfg.AdBlockCategories
		tcfg.AdBlockCategories = &cats
	}
	if len(cfg.AdBlockAllowlist) > 0 {
		tcfg.Allowlist = append([]string(nil), cfg.AdBlockAllowlist...)
	}
	if len(cfg.AdBlockBlocklist) > 0 {
		tcfg.Blocklist = append([]string(nil), cfg.AdBlockBlocklist...)
	}
	return tcfg
}

// recoverSystemState cleans up leftover system proxy/route residue from a
// crashed previous run.
func recoverSystemState() tunnel.RecoveryResult { return tunnel.RecoverSystemState() }

// dohDisplay describes the DNS resolver setup for the startup banners.
func dohDisplay(cfg core.Config) string {
	if cfg.AutoDNS {
		return "Auto (fastest of Cloudflare, Google, Quad9)"
	}
	return cfg.DoHURL
}
