package core

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
)

// ErrVPNNotImplemented is returned by VPNTunnel.Start because v0.1 only
// provides configuration validation and status reporting, not a tunnel.
var ErrVPNNotImplemented = errors.New("wireguard tunnel transport is not implemented in v0.1 (configuration and status stub only)")

// VPNState describes the state of the WireGuard tunnel stub.
type VPNState string

const (
	VPNStateUnconfigured VPNState = "unconfigured"
	VPNStateConfigured   VPNState = "configured"
)

// VPNStatus is a snapshot of the WireGuard configuration stub.
type VPNStatus struct {
	State      VPNState
	Configured bool
	Endpoint   string
	PublicKey  string
	Message    string
}

// Normalize fills empty VPN settings with sensible defaults.
func (v *VPNConfig) Normalize() {
	if len(v.AllowedIPs) == 0 {
		v.AllowedIPs = []string{"0.0.0.0/0", "::/0"}
	}
	if v.DNS == "" {
		v.DNS = "1.1.1.1"
	}
	if v.MTU == 0 {
		v.MTU = 1420
	}
}

// Configured reports whether the minimum WireGuard fields are set.
func (v VPNConfig) Configured() bool {
	return strings.TrimSpace(v.Endpoint) != "" && strings.TrimSpace(v.PublicKey) != ""
}

// Validate checks the fields that are present. An entirely empty config is
// valid and simply means "not configured yet".
func (v VPNConfig) Validate() error {
	if ep := strings.TrimSpace(v.Endpoint); ep != "" {
		host, port, err := net.SplitHostPort(ep)
		if err != nil || host == "" {
			return fmt.Errorf("invalid WireGuard endpoint %q (expected host:port)", v.Endpoint)
		}
		if !validPort(port) {
			return fmt.Errorf("invalid WireGuard endpoint port %q", port)
		}
	}
	if key := strings.TrimSpace(v.PublicKey); key != "" {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != 32 {
			return fmt.Errorf("invalid WireGuard public key (expected base64-encoded 32 bytes)")
		}
	}
	if v.MTU < 0 || v.MTU > 9000 {
		return fmt.Errorf("invalid WireGuard MTU %d", v.MTU)
	}
	for _, cidr := range v.AllowedIPs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("invalid WireGuard allowed IP %q: %w", cidr, err)
		}
	}
	return nil
}

// VPNTunnel is the v0.1 WireGuard configuration and status stub.
type VPNTunnel struct {
	cfg VPNConfig
}

// NewVPNTunnel creates a status stub for the given configuration.
func NewVPNTunnel(cfg VPNConfig) *VPNTunnel {
	cfg.Normalize()
	return &VPNTunnel{cfg: cfg}
}

// Config returns a copy of the tunnel configuration.
func (t *VPNTunnel) Config() VPNConfig {
	return t.cfg
}

// Status reports whether the endpoint configuration is complete. It never
// attempts a network connection.
func (t *VPNTunnel) Status() VPNStatus {
	if t.cfg.Configured() {
		return VPNStatus{
			State:      VPNStateConfigured,
			Configured: true,
			Endpoint:   t.cfg.Endpoint,
			PublicKey:  t.cfg.PublicKey,
			Message:    "WireGuard configuration looks valid. The actual tunnel connection is planned for v0.2 (v0.1 is a configuration/status stub).",
		}
	}
	return VPNStatus{
		State:      VPNStateUnconfigured,
		Configured: false,
		Endpoint:   t.cfg.Endpoint,
		PublicKey:  t.cfg.PublicKey,
		Message:    "WireGuard endpoint is not configured (v0.1 is a configuration/status stub). Use --vpn-endpoint and --vpn-public-key to validate a configuration.",
	}
}

// Start validates configuration but does not open a tunnel in v0.1. It always
// returns the current status together with ErrVPNNotImplemented.
func (t *VPNTunnel) Start(ctx context.Context) (VPNStatus, error) {
	_ = ctx
	if err := t.cfg.Validate(); err != nil {
		return t.Status(), err
	}
	return t.Status(), ErrVPNNotImplemented
}
