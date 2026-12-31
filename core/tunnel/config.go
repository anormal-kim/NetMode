// Package tunnel implements NetMode's full-device userspace TUN engine.
//
// It terminates IP packets from a TUN device with gVisor's Apache-2.0
// netstack, answers DNS (UDP/TCP port 53) through NetMode's cached DoH
// resolver, reconnects TCP flows through NetMode's mode-specific client
// transforms (DoH dial, SNI split, ECH check) and relays UDP flows with
// protected host sockets. It keeps only in-memory counters and never logs or
// writes packets to disk.
package tunnel

import (
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

// Defaults for the TUN engine.
const (
	// DefaultMTU is the virtual TUN interface MTU. The TUN is a purely local
	// point-to-point device: carrier packets always come from ordinary host
	// sockets (whose path MTU is untouched), so a larger MTU is safe and cuts
	// per-packet read/write/syscall overhead by ~10x (jumbo 16 KiB packets).
	DefaultMTU            = 16384
	DefaultDNSAddress     = "10.0.0.2"
	DefaultUDPIdleTimeout = 60 * time.Second
	// MaxDNSResponseSize keeps UDP DNS answers inside the common 1232-byte
	// EDNS0 payload limit so a single datagram fits the TUN MTU.
	MaxDNSResponseSize = 1232
)

// Config controls the userspace tunnel engine.
type Config struct {
	// Mode is the NetMode mode: doh, split or ech.
	Mode core.Mode
	// DoHURL is the DNS-over-HTTPS endpoint used for intercepted DNS.
	DoHURL string
	// SplitSize and SplitDelay control TLS ClientHello splitting in split mode.
	SplitSize  int
	SplitDelay time.Duration
	// RandomSplit varies the split layout and timing slightly on every
	// connection in split mode. DefaultConfig enables it.
	RandomSplit bool
	// AutoDNS enables real-time DNS switching: intercepted DNS queries race
	// the built-in public DoH resolvers directly and use the fastest one.
	// DefaultConfig enables it; false uses DoHURL only.
	AutoDNS bool
	// AdBlock enables the built-in ShadowWhisperer (Unlicense) ad, tracker,
	// malware and scam domain blocking. Nil means the default (on); set it to
	// a pointer to false to turn blocking off.
	AdBlock *bool
	// AdBlockCategories selects which built-in blocklist categories are on
	// (Ads, Tracking, Malware/Scam). Nil means all three are on.
	AdBlockCategories *core.AdBlockCategories
	// Allowlist lists user ad-block exception domains; allowing example.com
	// also allows sub.example.com. Empty means no exceptions.
	Allowlist []string
	// Blocklist is the user's custom denylist ("My Blocklist"): extra domains
	// to block on top of the built-in categories.
	Blocklist []string
	// Protect, when set, receives the file descriptor of every outbound
	// socket before it connects. Returning false aborts that socket, unless
	// BestEffortProtect is true.
	Protect func(fd int) bool
	// BestEffortProtect makes a refused Protect callback non-fatal: the
	// refusal is counted in Stats.ProtectRejects and recorded in
	// Stats.LastError, but the dial still proceeds. Android sets this because
	// the app is excluded from its own VPN with addDisallowedApplication, so
	// VpnService.protect is only a redundant safety net there.
	BestEffortProtect bool
	// MTU is the TUN interface MTU (default 1500).
	MTU int
	// DNSAddress is the tunnel-internal DNS server address advertised to the
	// operating system (default 10.0.0.2). Packets to port 53 on this address
	// are answered in userspace; DNS packets to any other destination are
	// intercepted as well.
	DNSAddress string
	// UDPIdleTimeout closes idle UDP flows (default 60 seconds).
	UDPIdleTimeout time.Duration
}

// DefaultConfig returns a Config populated with NetMode's defaults.
func DefaultConfig() Config {
	cats := core.DefaultAdBlockCategories()
	return Config{
		Mode:              core.ModeDoH,
		DoHURL:            core.DefaultDoHURL,
		SplitSize:         core.DefaultSplitSize,
		SplitDelay:        core.DefaultSplitDelay,
		RandomSplit:       true,
		AutoDNS:           true,
		AdBlock:           boolPtr(true),
		AdBlockCategories: &cats,
		MTU:               DefaultMTU,
		DNSAddress:        DefaultDNSAddress,
		UDPIdleTimeout:    DefaultUDPIdleTimeout,
	}
}

// boolPtr returns a pointer to v (used for tri-state config fields).
func boolPtr(v bool) *bool { return &v }

// AdBlockEnabled reports whether ad/tracker blocking is on (nil defaults to
// on).
func (c Config) AdBlockEnabled() bool {
	return c.AdBlock == nil || *c.AdBlock
}

// Normalize fills empty fields with defaults.
func (c *Config) Normalize() {
	def := DefaultConfig()
	if c.Mode == "" {
		c.Mode = def.Mode
	}
	if c.DoHURL == "" {
		c.DoHURL = def.DoHURL
	}
	if c.SplitSize == 0 {
		c.SplitSize = def.SplitSize
	}
	if c.SplitDelay == 0 {
		c.SplitDelay = def.SplitDelay
	}
	if c.MTU == 0 {
		c.MTU = def.MTU
	}
	if c.DNSAddress == "" {
		c.DNSAddress = def.DNSAddress
	}
	if c.UDPIdleTimeout == 0 {
		c.UDPIdleTimeout = def.UDPIdleTimeout
	}
	if c.AdBlock == nil {
		c.AdBlock = def.AdBlock
	}
	if c.AdBlockCategories == nil {
		c.AdBlockCategories = def.AdBlockCategories
	}
}

// Validate checks that every config field is usable.
func (c Config) Validate() error {
	if !c.Mode.Valid() {
		return fmt.Errorf("invalid mode %q (choose one of: doh, split, ech)", c.Mode)
	}
	u, err := url.Parse(c.DoHURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("invalid DoH URL %q", c.DoHURL)
	}
	if c.SplitSize < core.MinSplitSize || c.SplitSize > core.MaxSplitSize {
		return fmt.Errorf("invalid split size %d (must be between %d and %d)", c.SplitSize, core.MinSplitSize, core.MaxSplitSize)
	}
	if c.SplitDelay < 0 {
		return fmt.Errorf("invalid split delay %s (must not be negative)", c.SplitDelay)
	}
	if c.MTU < 576 || c.MTU > 65535 {
		return fmt.Errorf("invalid MTU %d (must be between 576 and 65535)", c.MTU)
	}
	if ip := net.ParseIP(c.DNSAddress); ip == nil || ip.To4() == nil {
		return fmt.Errorf("invalid tunnel DNS address %q", c.DNSAddress)
	}
	if c.UDPIdleTimeout < 0 {
		return fmt.Errorf("invalid UDP idle timeout %s (must not be negative)", c.UDPIdleTimeout)
	}
	return nil
}
