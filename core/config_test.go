package core

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseMode(t *testing.T) {
	cases := map[string]Mode{
		"doh":   ModeDoH,
		"SPLIT": ModeSplit,
		" ech ": ModeECH,
		"Vpn":   ModeVPN,
	}
	for in, want := range cases {
		got, err := ParseMode(in)
		if err != nil {
			t.Fatalf("ParseMode(%q) returned error: %v", in, err)
		}
		if got != want {
			t.Errorf("ParseMode(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "http", "wireguard", "doh split", "dns"} {
		if _, err := ParseMode(bad); err == nil {
			t.Errorf("ParseMode(%q) expected an error", bad)
		}
	}
}

func TestModeValidAndLabel(t *testing.T) {
	for _, mode := range AllModes() {
		if !mode.Valid() {
			t.Errorf("mode %q should be valid", mode)
		}
		if strings.TrimSpace(mode.Label()) == "" {
			t.Errorf("mode %q has an empty label", mode)
		}
	}
	if Mode("unknown").Valid() {
		t.Error("unknown mode should not be valid")
	}
	if Mode("unknown").Label() != "unknown" {
		t.Errorf("unknown mode label = %q", Mode("unknown").Label())
	}
}

func TestDefaultConfigIsValid(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() = %v", err)
	}
	if cfg.Mode != ModeDoH {
		t.Errorf("default mode = %q, want %q", cfg.Mode, ModeDoH)
	}
	if cfg.Listen != DefaultListen {
		t.Errorf("default listen = %q, want %q", cfg.Listen, DefaultListen)
	}
	if cfg.DoHURL != DefaultDoHURL {
		t.Errorf("default DoH URL = %q, want %q", cfg.DoHURL, DefaultDoHURL)
	}
	if cfg.SplitSize != DefaultSplitSize {
		t.Errorf("default split size = %d, want %d", cfg.SplitSize, DefaultSplitSize)
	}
	if cfg.SplitDelay != DefaultSplitDelay {
		t.Errorf("default split delay = %s, want %s", cfg.SplitDelay, DefaultSplitDelay)
	}
}

func TestNormalizeFillsDefaults(t *testing.T) {
	cfg := Config{}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("normalized zero Config should be valid, got %v", err)
	}
	if cfg.Mode != ModeDoH || cfg.Listen != DefaultListen || cfg.DoHURL != DefaultDoHURL || cfg.SplitSize != DefaultSplitSize {
		t.Errorf("Normalize did not fill defaults: %+v", cfg)
	}
	if cfg.VPN.MTU != 1420 || cfg.VPN.DNS != "1.1.1.1" || len(cfg.VPN.AllowedIPs) != 2 {
		t.Errorf("VPN defaults not filled: %+v", cfg.VPN)
	}
}

func TestConfigValidateErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"invalid mode", func(c *Config) { c.Mode = "bogus" }},
		{"listen without port", func(c *Config) { c.Listen = "127.0.0.1" }},
		{"listen port out of range", func(c *Config) { c.Listen = "127.0.0.1:70000" }},
		{"listen non numeric port", func(c *Config) { c.Listen = "127.0.0.1:http" }},
		{"doh wrong scheme", func(c *Config) { c.DoHURL = "ftp://dns.example/dns-query" }},
		{"doh missing host", func(c *Config) { c.DoHURL = "https:///dns-query" }},
		{"doh unparsable", func(c *Config) { c.DoHURL = "://bad" }},
		{"split size below minimum", func(c *Config) { c.SplitSize = 1 }},
		{"split size above maximum", func(c *Config) { c.SplitSize = MaxSplitSize + 1 }},
		{"negative split delay", func(c *Config) { c.SplitDelay = -time.Millisecond }},
		{"vpn endpoint without port", func(c *Config) { c.VPN.Endpoint = "vpn.example.com" }},
		{"vpn endpoint bad port", func(c *Config) { c.VPN.Endpoint = "vpn.example.com:70000" }},
		{"vpn key not base64", func(c *Config) { c.VPN.PublicKey = "!!!not-base64!!!" }},
		{"vpn key wrong length", func(c *Config) {
			c.VPN.PublicKey = base64.StdEncoding.EncodeToString([]byte("too-short"))
		}},
		{"vpn allowed IP invalid", func(c *Config) { c.VPN.AllowedIPs = []string{"not-a-cidr"} }},
		{"vpn mtu too large", func(c *Config) { c.VPN.MTU = 20000 }},
		{"vpn mtu negative", func(c *Config) { c.VPN.MTU = -1 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %s, config=%+v", tc.name, cfg)
			}
		})
	}
}

func TestVPNConfigConfiguredAndStatus(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))

	empty := NewVPNTunnel(VPNConfig{})
	if st := empty.Status(); st.Configured || st.State != VPNStateUnconfigured {
		t.Fatalf("empty VPN status = %+v, want unconfigured", st)
	}
	if _, err := empty.Start(context.Background()); !errors.Is(err, ErrVPNNotImplemented) {
		t.Fatalf("empty Start error = %v, want ErrVPNNotImplemented", err)
	}

	cfg := VPNConfig{Endpoint: "vpn.example.com:51820", PublicKey: key}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid VPN config rejected: %v", err)
	}
	tunnel := NewVPNTunnel(cfg)
	st := tunnel.Status()
	if !st.Configured || st.State != VPNStateConfigured {
		t.Fatalf("configured VPN status = %+v", st)
	}
	if st.Endpoint != "vpn.example.com:51820" {
		t.Errorf("status endpoint = %q", st.Endpoint)
	}
	gotCfg := tunnel.Config()
	if gotCfg.MTU != 1420 || gotCfg.DNS != "1.1.1.1" || len(gotCfg.AllowedIPs) != 2 {
		t.Errorf("NewVPNTunnel did not normalize defaults: %+v", gotCfg)
	}
	if _, err := tunnel.Start(context.Background()); !errors.Is(err, ErrVPNNotImplemented) {
		t.Fatalf("Start error = %v, want ErrVPNNotImplemented", err)
	}
}
