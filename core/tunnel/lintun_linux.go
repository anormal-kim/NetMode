//go:build linux

package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"golang.org/x/sys/unix"
)

// LinuxTunnel routing constants. Original routes stay untouched in the main
// table: marked NetMode sockets use the main table (priority 800) while all
// other traffic is steered into the TUN interface through table 4242
// (priority 900).
const (
	linuxTunnelInterface = "netmode0"
	linuxRouteTable      = 4242
	linuxMark            = 0x4e4d // "NM"
	linuxMarkPriority    = 800
	linuxLookupPriority  = 900
	linuxTunnelIPv6CIDR  = "fd00::1/64"
	linuxStateFile       = "netmode-tunnel-state.json"
	linuxLockFile        = "netmode-tunnel.lock"
)

// LinuxOptions configures the Linux TUN platform layer.
type LinuxOptions struct {
	// Interface is the TUN interface name (default "netmode0").
	Interface string
}

type linuxTunnelState struct {
	Version           int    `json:"version"`
	Interface         string `json:"interface"`
	Table             int    `json:"table"`
	Mark              uint32 `json:"mark"`
	MarkPriority      int    `json:"mark_priority"`
	LookupPriority    int    `json:"lookup_priority"`
	ResolvPath        string `json:"resolv_path"`
	ResolvExisted     bool   `json:"resolv_existed"`
	ResolvMode        uint32 `json:"resolv_mode"`
	ResolvData        []byte `json:"resolv_data"`
	OriginalDefaultV4 string `json:"original_default_v4"`
	OriginalDefaultV6 string `json:"original_default_v6"`
}

// LinuxTunnel owns a running Linux TUN engine plus the system networking
// configuration (routes, policy rules, resolver file) it changed.
type LinuxTunnel struct {
	engine  *Engine
	state   linuxTunnelState
	lock    *os.File
	once    sync.Once
	stopErr error
}

// Interface returns the TUN interface name in use.
func (t *LinuxTunnel) Interface() string {
	return t.state.Interface
}

// Stats returns the tunnel's in-memory counters.
func (t *LinuxTunnel) Stats() Stats {
	return t.engine.Stats()
}

// DNSStatus returns the live DNS resolver status from memory.
func (t *LinuxTunnel) DNSStatus() core.DNSStatus { return t.engine.DNSStatus() }

// BlockedCount returns how many ad/tracker domains this session blocked.
func (t *LinuxTunnel) BlockedCount() int64 { return t.engine.BlockedCount() }

// RefreshAutoDNS forces one race across the built-in DoH pool.
func (t *LinuxTunnel) RefreshAutoDNS() { t.engine.RefreshAutoDNS() }

// ResetAndRace forgets the sticky DNS winner and idle DoH connections, then
// races again on the current network.
func (t *LinuxTunnel) ResetAndRace() { t.engine.ResetAndRace() }

// ProbeDNS resolves host once over the network through the tunnel's resolver.
func (t *LinuxTunnel) ProbeDNS(ctx context.Context, host string) (core.DNSStatus, error) {
	return t.engine.ProbeDNS(ctx, host)
}

// AdBlockEnabled reports whether the tunnel's ad/tracker blocker is on.
func (t *LinuxTunnel) AdBlockEnabled() bool { return t.engine.AdBlockEnabled() }

// AdBlockProbe reports whether host is blocked right now.
func (t *LinuxTunnel) AdBlockProbe(host string) bool { return t.engine.AdBlockProbe(host) }

// StatsSnapshot returns the live in-memory statistics for the mini graph.
func (t *LinuxTunnel) StatsSnapshot() core.StatsSnapshot { return t.engine.StatsSnapshot() }

// SetAllowlist replaces the live ad-block exceptions.
func (t *LinuxTunnel) SetAllowlist(domains []string) { t.engine.SetAllowlist(domains) }

// Allowlist returns the current ad-block exceptions.
func (t *LinuxTunnel) Allowlist() []string { return t.engine.Allowlist() }

// AddAllow adds one ad-block exception domain.
func (t *LinuxTunnel) AddAllow(domain string) bool { return t.engine.AddAllow(domain) }

// RemoveAllow removes one ad-block exception domain.
func (t *LinuxTunnel) RemoveAllow(domain string) bool { return t.engine.RemoveAllow(domain) }

// Categories returns the live built-in blocklist category switches.
func (t *LinuxTunnel) Categories() core.AdBlockCategories { return t.engine.Categories() }

// SetCategories applies the built-in blocklist category switches live.
func (t *LinuxTunnel) SetCategories(c core.AdBlockCategories) { t.engine.SetCategories(c) }

// SetCustomBlocklist replaces My Blocklist on the live tunnel.
func (t *LinuxTunnel) SetCustomBlocklist(domains []string) { t.engine.SetCustomBlocklist(domains) }

// CustomBlocklist returns the current My Blocklist domains.
func (t *LinuxTunnel) CustomBlocklist() []string { return t.engine.CustomBlocklist() }

// AddBlock adds one domain to My Blocklist.
func (t *LinuxTunnel) AddBlock(domain string) bool { return t.engine.AddBlock(domain) }

// RemoveBlock removes one domain from My Blocklist.
func (t *LinuxTunnel) RemoveBlock(domain string) bool { return t.engine.RemoveBlock(domain) }

// BlockedLog returns the recent blocked queries (newest first).
func (t *LinuxTunnel) BlockedLog() []core.BlockedEntry { return t.engine.BlockedLog() }

// ClearBlockedLog empties the in-memory blocked-query log.
func (t *LinuxTunnel) ClearBlockedLog() { t.engine.ClearBlockedLog() }

// HasNetAdmin reports whether this process holds CAP_NET_ADMIN.
func HasNetAdmin() bool {
	data, err := os.ReadFile("/proc/self/status")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "CapEff:") {
				fields := strings.Fields(line)
				if len(fields) != 2 {
					return false
				}
				var caps uint64
				if _, err := fmt.Sscanf(fields[1], "%x", &caps); err != nil {
					return false
				}
				const capNetAdmin = 12
				return caps&(1<<capNetAdmin) != 0
			}
		}
	}
	return os.Geteuid() == 0
}

func linuxStateDir() string {
	if dir := os.Getenv("NETMODE_STATE_DIR"); dir != "" {
		return dir
	}
	if os.Geteuid() == 0 {
		return "/run"
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("netmode-%d", os.Getuid()))
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func linuxStatePath() string {
	return filepath.Join(linuxStateDir(), linuxStateFile)
}

func linuxLockPath() string {
	return filepath.Join(linuxStateDir(), linuxLockFile)
}

// StartLinuxTunnel opens /dev/net/tun, starts the userspace engine, saves a
// crash-recovery snapshot and routes the device's traffic through the tunnel.
// The original default routes and /etc/resolv.conf are restored by Stop or by
// the next StartLinuxTunnel after a crash.
func StartLinuxTunnel(cfg Config, opts LinuxOptions) (*LinuxTunnel, error) {
	if !HasNetAdmin() {
		return nil, ErrNotPrivileged
	}
	if _, err := exec.LookPath("ip"); err != nil {
		return nil, fmt.Errorf("full-device tunnel needs the ip command from iproute2: %w", err)
	}
	iface := opts.Interface
	if iface == "" {
		iface = linuxTunnelInterface
	}

	lock, err := acquireLinuxLock()
	if err != nil {
		return nil, err
	}
	releaseLock := true
	defer func() {
		if releaseLock {
			_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
			_ = lock.Close()
		}
	}()

	// Recover from a previous crash before touching anything.
	if err := RecoverLinuxTunnel(); err != nil {
		return nil, fmt.Errorf("recover previous tunnel state: %w", err)
	}

	file, err := openLinuxTUN(iface)
	if err != nil {
		return nil, err
	}

	cfg.Normalize()
	state := linuxTunnelState{
		Version:        1,
		Interface:      iface,
		Table:          linuxRouteTable,
		Mark:           linuxMark,
		MarkPriority:   linuxMarkPriority,
		LookupPriority: linuxLookupPriority,
	}
	state.OriginalDefaultV4, _ = runIP("route", "show", "default")
	state.OriginalDefaultV6, _ = runIP("-6", "route", "show", "default")

	resolv, err := captureResolvConf()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("back up resolv.conf: %w", err)
	}
	state.ResolvPath = resolv.path
	state.ResolvExisted = resolv.existed
	state.ResolvMode = uint32(resolv.mode)
	state.ResolvData = resolv.data

	// Persist the recovery snapshot and marker before changing the system.
	if err := writeLinuxState(state); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("save tunnel state: %w", err)
	}
	if err := WriteSessionMarker("tunnel"); err != nil {
		_ = removeLinuxState()
		_ = file.Close()
		return nil, fmt.Errorf("save recovery marker: %w", err)
	}

	cfg.Protect = linuxProtect
	engine, err := New(cfg)
	if err != nil {
		_ = removeLinuxState()
		_ = ClearSessionMarker()
		_ = file.Close()
		return nil, err
	}
	dev := NewFDDevice(file)
	if err := engine.Start(dev); err != nil {
		_ = removeLinuxState()
		_ = ClearSessionMarker()
		_ = dev.Close()
		return nil, err
	}

	if err := applyLinuxTunnelConfig(state, cfg.MTU, cfg.DNSAddress); err != nil {
		_ = engine.Stop()
		_ = restoreLinuxState(state)
		_ = removeLinuxState()
		_ = ClearSessionMarker()
		return nil, err
	}

	releaseLock = false
	return &LinuxTunnel{engine: engine, state: state, lock: lock}, nil
}

// Stop shuts the engine down and restores routes, policy rules and
// /etc/resolv.conf. It is idempotent.
func (t *LinuxTunnel) Stop() error {
	t.once.Do(func() {
		if t.engine != nil {
			_ = t.engine.Stop()
		}
		restoreErr := restoreLinuxState(t.state)
		if restoreErr != nil {
			t.stopErr = restoreErr
		}
		_ = removeLinuxState()
		_ = ClearSessionMarker()
		if t.lock != nil {
			_ = unix.Flock(int(t.lock.Fd()), unix.LOCK_UN)
			_ = t.lock.Close()
			t.lock = nil
		}
	})
	return t.stopErr
}

func acquireLinuxLock() (*os.File, error) {
	path := linuxLockPath()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open tunnel lock: %w", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("another NetMode full-device tunnel is already running")
	}
	return f, nil
}

func openLinuxTUN(name string) (*os.File, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}
	ifreq, err := unix.NewIfreq(name)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	ifreq.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, ifreq); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("configure TUN interface %s: %w", name, err)
	}
	return os.NewFile(uintptr(fd), "/dev/net/tun:"+name), nil
}

func linuxProtect(fd int) bool {
	return unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_MARK, linuxMark) == nil
}

func runIP(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ip", args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text == "" {
			return "", fmt.Errorf("ip %s: %w", strings.Join(args, " "), err)
		}
		return text, fmt.Errorf("ip %s: %w: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

func applyLinuxTunnelConfig(state linuxTunnelState, mtu int, dnsAddr string) error {
	steps := [][]string{
		{"link", "set", "dev", state.Interface, "mtu", fmt.Sprintf("%d", mtu), "up"},
		{"addr", "replace", "10.0.0.1/24", "dev", state.Interface},
		{"-6", "addr", "replace", linuxTunnelIPv6CIDR, "dev", state.Interface, "nodad"},
		{"route", "replace", "default", "dev", state.Interface, "table", fmt.Sprintf("%d", state.Table)},
		{"-6", "route", "replace", "default", "dev", state.Interface, "table", fmt.Sprintf("%d", state.Table)},
	}
	for _, args := range steps {
		if _, err := runIP(args...); err != nil {
			return err
		}
	}
	// Rules are added after routes; clean duplicates defensively first.
	_, _ = runIP("rule", "del", "priority", fmt.Sprintf("%d", state.MarkPriority))
	_, _ = runIP("rule", "del", "priority", fmt.Sprintf("%d", state.LookupPriority))
	_, _ = runIP("-6", "rule", "del", "priority", fmt.Sprintf("%d", state.MarkPriority))
	_, _ = runIP("-6", "rule", "del", "priority", fmt.Sprintf("%d", state.LookupPriority))

	ruleSteps := [][]string{
		{"rule", "add", "priority", fmt.Sprintf("%d", state.MarkPriority), "fwmark", fmt.Sprintf("0x%x", state.Mark), "lookup", "main"},
		{"rule", "add", "priority", fmt.Sprintf("%d", state.LookupPriority), "lookup", fmt.Sprintf("%d", state.Table)},
		{"-6", "rule", "add", "priority", fmt.Sprintf("%d", state.MarkPriority), "fwmark", fmt.Sprintf("0x%x", state.Mark), "lookup", "main"},
		{"-6", "rule", "add", "priority", fmt.Sprintf("%d", state.LookupPriority), "lookup", fmt.Sprintf("%d", state.Table)},
	}
	for _, args := range ruleSteps {
		if _, err := runIP(args...); err != nil {
			return err
		}
	}

	resolvContent := fmt.Sprintf("nameserver %s\noptions timeout:2 attempts:2\n", dnsAddr)
	if err := writeFileAtomic(state.ResolvPath, []byte(resolvContent), os.FileMode(state.ResolvMode)); err != nil {
		return fmt.Errorf("update %s: %w", state.ResolvPath, err)
	}
	return nil
}

// RecoverLinuxTunnel restores networking left behind by a crashed tunnel
// process. It is safe to call when no stale state exists.
func RecoverLinuxTunnel() error {
	statePath := linuxStatePath()
	data, err := os.ReadFile(statePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var state linuxTunnelState
	if err := json.Unmarshal(data, &state); err != nil {
		_ = removeLinuxState()
		return fmt.Errorf("invalid tunnel state file: %w", err)
	}
	restoreErr := restoreLinuxState(state)
	_ = removeLinuxState()
	_ = ClearSessionMarker()
	return restoreErr
}

func restoreLinuxState(state linuxTunnelState) error {
	table := state.Table
	if table == 0 {
		table = linuxRouteTable
	}
	if state.Interface != "" {
		_, _ = runIP("link", "del", state.Interface)
	}
	var firstErr error
	cmds := [][]string{
		{"rule", "del", "priority", fmt.Sprintf("%d", state.MarkPriority), "fwmark", fmt.Sprintf("0x%x", state.Mark), "lookup", "main"},
		{"rule", "del", "priority", fmt.Sprintf("%d", state.LookupPriority), "lookup", fmt.Sprintf("%d", table)},
		{"-6", "rule", "del", "priority", fmt.Sprintf("%d", state.MarkPriority), "fwmark", fmt.Sprintf("0x%x", state.Mark), "lookup", "main"},
		{"-6", "rule", "del", "priority", fmt.Sprintf("%d", state.LookupPriority), "lookup", fmt.Sprintf("%d", table)},
		{"route", "flush", "table", fmt.Sprintf("%d", table)},
		{"-6", "route", "flush", "table", fmt.Sprintf("%d", table)},
	}
	for _, args := range cmds {
		if _, err := runIP(args...); err != nil && firstErr == nil {
			// Deleting an already-absent rule is not an error worth stopping for.
			if !strings.Contains(err.Error(), "No such file") && !strings.Contains(err.Error(), "not found") {
				firstErr = err
			}
		}
	}
	if state.ResolvPath != "" && isSafeResolvPath(state.ResolvPath) {
		if state.ResolvExisted {
			if err := writeFileAtomic(state.ResolvPath, state.ResolvData, os.FileMode(state.ResolvMode)); err != nil && firstErr == nil {
				firstErr = err
			}
		} else {
			_ = os.Remove(state.ResolvPath)
		}
	}
	return firstErr
}

func writeLinuxState(state linuxTunnelState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeFileAtomic(linuxStatePath(), data, 0o600)
}

func removeLinuxState() error {
	err := os.Remove(linuxStatePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type resolvBackup struct {
	path    string
	existed bool
	mode    os.FileMode
	data    []byte
}

func captureResolvConf() (resolvBackup, error) {
	var out resolvBackup
	path := "/etc/resolv.conf"
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		path = resolved
	}
	out.path = path
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		out.existed = false
		out.mode = 0o644
		return out, nil
	}
	if err != nil {
		return out, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	out.existed = true
	out.mode = info.Mode().Perm()
	out.data = data
	return out, nil
}

// isSafeResolvPath limits crash recovery to the resolver configuration file
// and its standard symlink targets.
func isSafeResolvPath(path string) bool {
	clean := filepath.Clean(path)
	if clean == "/etc/resolv.conf" {
		return true
	}
	for _, prefix := range []string{"/run/systemd/", "/run/resolvconf/", "/var/run/"} {
		if strings.HasPrefix(clean, prefix) && strings.Contains(filepath.Base(clean), "resolv.conf") {
			return true
		}
	}
	return false
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".netmode-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
