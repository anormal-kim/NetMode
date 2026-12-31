//go:build linux

package tunnel

import "os"

// sessionStateDir keeps the crash-recovery marker next to the Linux tunnel
// state file (/run for root, a per-user temp folder otherwise, or
// NETMODE_STATE_DIR when set).
func sessionStateDir() string { return linuxStateDir() }

// RecoverSystemState cleans up networking residue left behind by a crashed
// NetMode tunnel: stale policy rules, routes, the TUN interface and a
// rewritten /etc/resolv.conf are restored from the saved state file and the
// session marker is removed. It is a fast no-op when nothing is left over.
func RecoverSystemState() RecoveryResult {
	stateExists := false
	if _, err := os.Stat(linuxStatePath()); err == nil {
		stateExists = true
	}
	marker := HasSessionMarker()
	if !stateExists && !marker {
		return RecoveryResult{}
	}
	var firstErr error
	if stateExists {
		if err := RecoverLinuxTunnel(); err != nil {
			firstErr = err
		}
	}
	_ = ClearSessionMarker()
	res := RecoveryResult{Recovered: true, Kind: "tunnel"}
	if firstErr != nil {
		res.Error = firstErr.Error()
	}
	return res
}
