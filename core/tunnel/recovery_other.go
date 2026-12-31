//go:build !linux && !windows

package tunnel

import (
	"os"
	"path/filepath"
)

func sessionStateDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "NetMode")
	}
	return filepath.Join(os.TempDir(), "NetMode")
}

// RecoverSystemState is a no-op on platforms without NetMode's tunnel.
func RecoverSystemState() RecoveryResult { return RecoveryResult{} }
