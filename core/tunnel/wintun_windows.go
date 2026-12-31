//go:build windows

package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/anormal-kim/NetMode/core"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wintun"
)

const (
	wintunAdapterName = "NetMode"
	wintunTunnelType  = "NetMode"
	wintunRingSize    = 0x400000 // 4 MiB ring buffer

	// Winsock IP_UNICAST_IF accepts the interface index in network byte order
	// for IPv4; IPV6_UNICAST_IF takes it in host byte order.
	ipUnicastIF   = 31
	ipv6UnicastIF = 31
)

// WindowsOptions configures the Windows Wintun platform layer.
type WindowsOptions struct {
	// AdapterName is the Wintun adapter alias (default "NetMode").
	AdapterName string
}

// WintunAvailable reports whether the official wintun.dll sits next to the
// current executable. The NetMode installer bundles the exact unmodified
// signed Wintun 0.14.1 amd64 DLL there.
func WintunAvailable() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(exe), "wintun.dll"))
	return err == nil && !info.IsDir()
}

// IsElevated reports whether the process runs with administrator privileges.
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// WindowsTunnel owns a running Wintun engine and its adapter routes.
type WindowsTunnel struct {
	engine   *Engine
	adapter  *wintun.Adapter
	name     string
	once     sync.Once
	stopErr  error
	readDone chan struct{}
}

// Stats returns the tunnel's in-memory counters.
func (t *WindowsTunnel) Stats() Stats {
	return t.engine.Stats()
}

// DNSStatus returns the live DNS resolver status from memory.
func (t *WindowsTunnel) DNSStatus() core.DNSStatus { return t.engine.DNSStatus() }

// BlockedCount returns how many ad/tracker domains this session blocked.
func (t *WindowsTunnel) BlockedCount() int64 { return t.engine.BlockedCount() }

// RefreshAutoDNS forces one race across the built-in DoH pool.
func (t *WindowsTunnel) RefreshAutoDNS() { t.engine.RefreshAutoDNS() }

// ResetAndRace forgets the sticky DNS winner and idle DoH connections, then
// races again on the current network.
func (t *WindowsTunnel) ResetAndRace() { t.engine.ResetAndRace() }

// ProbeDNS resolves host once over the network through the tunnel's resolver.
func (t *WindowsTunnel) ProbeDNS(ctx context.Context, host string) (core.DNSStatus, error) {
	return t.engine.ProbeDNS(ctx, host)
}

// AdBlockEnabled reports whether the tunnel's ad/tracker blocker is on.
func (t *WindowsTunnel) AdBlockEnabled() bool { return t.engine.AdBlockEnabled() }

// AdBlockProbe reports whether host is blocked right now.
func (t *WindowsTunnel) AdBlockProbe(host string) bool { return t.engine.AdBlockProbe(host) }

// StatsSnapshot returns the live in-memory statistics for the mini graph.
func (t *WindowsTunnel) StatsSnapshot() core.StatsSnapshot { return t.engine.StatsSnapshot() }

// SetAllowlist replaces the live ad-block exceptions.
func (t *WindowsTunnel) SetAllowlist(domains []string) { t.engine.SetAllowlist(domains) }

// Allowlist returns the current ad-block exceptions.
func (t *WindowsTunnel) Allowlist() []string { return t.engine.Allowlist() }

// AddAllow adds one ad-block exception domain.
func (t *WindowsTunnel) AddAllow(domain string) bool { return t.engine.AddAllow(domain) }

// RemoveAllow removes one ad-block exception domain.
func (t *WindowsTunnel) RemoveAllow(domain string) bool { return t.engine.RemoveAllow(domain) }

// Categories returns the live built-in blocklist category switches.
func (t *WindowsTunnel) Categories() core.AdBlockCategories { return t.engine.Categories() }

// SetCategories applies the built-in blocklist category switches live.
func (t *WindowsTunnel) SetCategories(c core.AdBlockCategories) { t.engine.SetCategories(c) }

// SetCustomBlocklist replaces My Blocklist on the live tunnel.
func (t *WindowsTunnel) SetCustomBlocklist(domains []string) { t.engine.SetCustomBlocklist(domains) }

// CustomBlocklist returns the current My Blocklist domains.
func (t *WindowsTunnel) CustomBlocklist() []string { return t.engine.CustomBlocklist() }

// AddBlock adds one domain to My Blocklist.
func (t *WindowsTunnel) AddBlock(domain string) bool { return t.engine.AddBlock(domain) }

// RemoveBlock removes one domain from My Blocklist.
func (t *WindowsTunnel) RemoveBlock(domain string) bool { return t.engine.RemoveBlock(domain) }

// BlockedLog returns the recent blocked queries (newest first).
func (t *WindowsTunnel) BlockedLog() []core.BlockedEntry { return t.engine.BlockedLog() }

// ClearBlockedLog empties the in-memory blocked-query log.
func (t *WindowsTunnel) ClearBlockedLog() { t.engine.ClearBlockedLog() }

// Interface returns the Wintun adapter alias in use.
func (t *WindowsTunnel) Interface() string {
	return t.name
}

// StartWindowsTunnel creates or opens the Wintun adapter, starts the
// userspace engine and routes IPv4/IPv6 traffic through it. The caller must
// hold administrator privileges; the official wintun.dll is bundled next to
// the executable by the NetMode installer.
func StartWindowsTunnel(cfg Config, opts WindowsOptions) (*WindowsTunnel, error) {
	if !WintunAvailable() {
		return nil, ErrWintunUnavailable
	}
	if !IsElevated() {
		return nil, ErrNotPrivileged
	}
	name := opts.AdapterName
	if name == "" {
		name = wintunAdapterName
	}

	// Remove routes left behind by a previous crashed run and clear its
	// session marker before discovering the physical default interface.
	RecoverWindowsTunnel(name)
	removeWindowsRoutes(name)
	_ = ClearSessionMarker()

	physIndex, err := bestInterfaceIndex()
	if err != nil {
		return nil, fmt.Errorf("find physical default interface: %w", err)
	}

	adapter, err := wintun.CreateAdapter(name, wintunTunnelType, nil)
	if err != nil {
		adapter, err = wintun.OpenAdapter(name)
		if err != nil {
			return nil, fmt.Errorf("create Wintun adapter: %w", err)
		}
	}
	session, err := adapter.StartSession(wintunRingSize)
	if err != nil {
		_ = adapter.Close()
		return nil, fmt.Errorf("start Wintun session: %w", err)
	}
	dev := &wintunDevice{session: session}

	cfg.Normalize()
	cfg.Protect = func(fd int) bool {
		handle := windows.Handle(fd)
		v4 := windows.SetsockoptInt(handle, windows.IPPROTO_IP, ipUnicastIF, int(bits.ReverseBytes32(physIndex)))
		v6 := windows.SetsockoptInt(handle, windows.IPPROTO_IPV6, ipv6UnicastIF, int(physIndex))
		return v4 == nil || v6 == nil
	}

	engine, err := New(cfg)
	if err != nil {
		dev.Close()
		_ = adapter.Close()
		return nil, err
	}
	if err := engine.Start(dev); err != nil {
		dev.Close()
		_ = adapter.Close()
		return nil, err
	}
	// Persist the crash-recovery marker BEFORE changing system routes so a
	// crash at any point can be cleaned up by the next startup.
	if err := WriteSessionMarker("tunnel"); err != nil {
		_ = engine.Stop()
		removeWindowsRoutes(name)
		_ = adapter.Close()
		return nil, fmt.Errorf("save recovery marker: %w", err)
	}
	if err := applyWindowsConfig(name, cfg.MTU, cfg.DNSAddress); err != nil {
		_ = engine.Stop()
		removeWindowsRoutes(name)
		_ = ClearSessionMarker()
		_ = adapter.Close()
		return nil, err
	}
	return &WindowsTunnel{engine: engine, adapter: adapter, name: name}, nil
}

// Stop shuts the engine down, removes the adapter routes and closes the
// Wintun adapter handle. It is idempotent.
func (t *WindowsTunnel) Stop() error {
	t.once.Do(func() {
		if t.engine != nil {
			_ = t.engine.Stop()
		}
		removeWindowsRoutes(t.name)
		_ = ClearSessionMarker()
		if t.adapter != nil {
			if err := t.adapter.Close(); err != nil && t.stopErr == nil {
				t.stopErr = err
			}
			t.adapter = nil
		}
	})
	return t.stopErr
}

type wintunDevice struct {
	session   wintun.Session
	closed    atomic.Bool
	closeOnce sync.Once
}

func (d *wintunDevice) ReadPacket(buf []byte) (int, error) {
	for {
		if d.closed.Load() {
			return 0, io.EOF
		}
		packet, err := d.session.ReceivePacket()
		if err == nil {
			n := copy(buf, packet)
			d.session.ReleaseReceivePacket(packet)
			return n, nil
		}
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			event := d.session.ReadWaitEvent()
			_, _ = windows.WaitForSingleObject(event, 200)
			continue
		}
		if d.closed.Load() {
			return 0, io.EOF
		}
		return 0, err
	}
}

func (d *wintunDevice) WritePacket(pkt []byte) (int, error) {
	if d.closed.Load() {
		return 0, io.EOF
	}
	var lastErr error
	for i := 0; i < 50; i++ {
		packet, err := d.session.AllocateSendPacket(len(pkt))
		if err == nil {
			copy(packet, pkt)
			d.session.SendPacket(packet)
			return len(pkt), nil
		}
		lastErr = err
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			time.Sleep(time.Millisecond)
			continue
		}
		return 0, err
	}
	if lastErr == nil {
		lastErr = errors.New("Wintun send ring is full")
	}
	return 0, lastErr
}

func (d *wintunDevice) Close() error {
	d.closeOnce.Do(func() {
		d.closed.Store(true)
		d.session.End()
	})
	return nil
}

var procGetBestInterface = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestInterface")

func bestInterfaceIndex() (uint32, error) {
	var index uint32
	// 8.8.8.8 in network byte order; symmetric bytes so endianness is stable.
	const probe uintptr = 0x08080808
	r1, _, err := procGetBestInterface.Call(probe, uintptr(unsafe.Pointer(&index)))
	if r1 != 0 {
		if err != nil && err != windows.ERROR_SUCCESS {
			return 0, err
		}
		return 0, fmt.Errorf("GetBestInterface returned %d", r1)
	}
	if index == 0 {
		return 0, errors.New("no physical default interface found")
	}
	return index, nil
}

func runNetsh(args ...string) (string, error) {
	cmd := exec.Command("netsh", args...)
	// Hide the console window if NetMode was started without one.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			return "", fmt.Errorf("netsh %s: %w", strings.Join(args, " "), err)
		}
		return text, fmt.Errorf("netsh %s: %w: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

func applyWindowsConfig(name string, mtu int, dnsAddr string) error {
	steps := [][]string{
		{"interface", "set", "interface", "name=" + name, "admin=enable"},
		{"interface", "ipv4", "set", "address", "name=" + name, "source=static", "addr=10.0.0.1", "mask=255.255.255.0", "gateway=none"},
		{"interface", "ipv6", "set", "address", "name=" + name, "address=fd00::1/64"},
		{"interface", "ipv4", "set", "subinterface", name, fmt.Sprintf("mtu=%d", mtu), "store=active"},
		{"interface", "ipv6", "set", "subinterface", name, fmt.Sprintf("mtu=%d", mtu), "store=active"},
		{"interface", "ipv4", "set", "interface", "interface=" + name, "metric=1"},
		{"interface", "ipv6", "set", "interface", "interface=" + name, "metric=1"},
		{"interface", "ipv4", "set", "dnsservers", "name=" + name, "source=static", "address=" + dnsAddr, "register=primary", "validate=no"},
		{"interface", "ipv4", "add", "route", "0.0.0.0/0", name, "metric=1", "store=active"},
		{"interface", "ipv6", "add", "route", "::/0", name, "metric=1", "store=active"},
	}
	for _, args := range steps {
		if _, err := runNetsh(args...); err != nil {
			return err
		}
	}
	return nil
}

func removeWindowsRoutes(name string) {
	_, _ = runNetsh("interface", "ipv4", "delete", "route", "0.0.0.0/0", name, "store=active")
	_, _ = runNetsh("interface", "ipv6", "delete", "route", "::/0", name, "store=active")
}
