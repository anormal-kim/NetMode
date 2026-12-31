//go:build windows

package tunnel

import (
	"os"
	"path/filepath"
)

// sessionStateDir keeps the crash-recovery marker in %AppData%\NetMode next
// to the desktop app's settings (or NETMODE_STATE_DIR when set).
func sessionStateDir() string {
	if env := os.Getenv("NETMODE_STATE_DIR"); env != "" {
		return env
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "NetMode")
	}
	return filepath.Join(os.TempDir(), "NetMode")
}

// RecoverWindowsTunnel removes routes left behind on the NetMode Wintun
// adapter by a previous crashed run and clears the session marker. It never
// touches routes of any other adapter.
func RecoverWindowsTunnel(name string) RecoveryResult {
	if name == "" {
		name = wintunAdapterName
	}
	marker := HasSessionMarker()
	if !marker {
		return RecoveryResult{}
	}
	removeWindowsRoutes(name)
	// Turn the adapter DNS back to automatic in case the adapter still
	// exists; harmless when it was already removed with the Wintun handle.
	_, _ = runNetsh("interface", "ipv4", "set", "dnsservers", "name="+name, "source=dhcp")
	_ = ClearSessionMarker()
	return RecoveryResult{Recovered: true, Kind: "tunnel"}
}

// RecoverSystemState cleans up leftover tunnel routes left by a crashed run.
func RecoverSystemState() RecoveryResult {
	return RecoverWindowsTunnel(wintunAdapterName)
}
