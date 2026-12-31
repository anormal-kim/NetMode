package tunnel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Crash-recovery session marker.
//
// While NetMode's full-device tunnel owns system routes or DNS settings, a
// tiny marker file (session-marker.json) is kept in the platform state
// folder. It is written BEFORE the system is changed and deleted on a clean
// Stop. If the process crashes or is killed, the marker stays behind and the
// next startup (RecoverSystemState) cleans up any leftover route/resolver
// residue and removes it, so a crashed run can never leave the device without
// internet access.

const sessionMarkerFile = "session-marker.json"

// SessionMarker is the JSON payload of the crash-recovery marker file.
type SessionMarker struct {
	Version   int    `json:"version"`
	Kind      string `json:"kind"`
	PID       int    `json:"pid"`
	StartedAt string `json:"started_at"`
}

// RecoveryResult is the JSON-serializable outcome of RecoverSystemState.
type RecoveryResult struct {
	Recovered bool   `json:"recovered"`
	Kind      string `json:"kind,omitempty"`
	Error     string `json:"error,omitempty"`
}

func sessionMarkerPath() string {
	return filepath.Join(sessionStateDir(), sessionMarkerFile)
}

// WriteSessionMarker persists the crash-recovery marker for a tunnel session
// of the given kind (for example "tunnel"). It is written atomically.
func WriteSessionMarker(kind string) error {
	dir := sessionStateDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	marker := SessionMarker{
		Version:   1,
		Kind:      kind,
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".netmode-marker-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, sessionMarkerPath()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// ClearSessionMarker deletes the marker after a clean shutdown or a
// successful crash recovery. Missing marker is not an error.
func ClearSessionMarker() error {
	err := os.Remove(sessionMarkerPath())
	if err != nil && os.IsNotExist(err) {
		return nil
	}
	return err
}

// HasSessionMarker reports whether a marker from a previous session is still
// present (which means the previous run likely ended abnormally).
func HasSessionMarker() bool {
	_, err := os.Stat(sessionMarkerPath())
	return err == nil
}

// ReadSessionMarker returns the marker contents when present and readable.
func ReadSessionMarker() (SessionMarker, bool) {
	var m SessionMarker
	data, err := os.ReadFile(sessionMarkerPath())
	if err != nil {
		return m, false
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, false
	}
	return m, true
}
