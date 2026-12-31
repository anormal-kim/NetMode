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
	return tcfg
}
