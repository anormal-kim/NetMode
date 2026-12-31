//go:build linux

package tunnel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeIP(t *testing.T) (logPath string) {
	t.Helper()
	binDir := t.TempDir()
	logPath = filepath.Join(t.TempDir(), "ip.log")
	script := "#!/bin/sh\necho \"$@\" >> \"$IP_LOG\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "ip"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ip: %v", err)
	}
	t.Setenv("IP_LOG", logPath)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func TestSessionMarkerLifecycle(t *testing.T) {
	t.Setenv("NETMODE_STATE_DIR", t.TempDir())
	if HasSessionMarker() {
		t.Fatal("fresh state dir must not have a marker")
	}
	if err := WriteSessionMarker("tunnel"); err != nil {
		t.Fatalf("WriteSessionMarker: %v", err)
	}
	if !HasSessionMarker() {
		t.Fatal("marker should exist after WriteSessionMarker")
	}
	m, ok := ReadSessionMarker()
	if !ok || m.Kind != "tunnel" || m.PID != os.Getpid() || m.Version != 1 {
		t.Fatalf("ReadSessionMarker = %+v, %v", m, ok)
	}
	if err := ClearSessionMarker(); err != nil {
		t.Fatalf("ClearSessionMarker: %v", err)
	}
	if HasSessionMarker() {
		t.Fatal("marker should be gone after ClearSessionMarker")
	}
	// Clearing an already absent marker is not an error.
	if err := ClearSessionMarker(); err != nil {
		t.Fatalf("second ClearSessionMarker: %v", err)
	}
}

func TestRecoverSystemStateLinuxRestoresResidue(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("NETMODE_STATE_DIR", stateDir)
	ipLog := writeFakeIP(t)

	state := `{"version":1,"interface":"netmode0","table":4242,"mark":20045,"mark_priority":800,"lookup_priority":900,"resolv_path":"","original_default_v4":"","original_default_v6":""}`
	if err := os.WriteFile(filepath.Join(stateDir, linuxStateFile), []byte(state), 0o600); err != nil {
		t.Fatalf("write state: %v", err)
	}
	if err := WriteSessionMarker("tunnel"); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	res := RecoverSystemState()
	if !res.Recovered || res.Kind != "tunnel" || res.Error != "" {
		t.Fatalf("RecoverSystemState = %+v", res)
	}
	if HasSessionMarker() {
		t.Fatal("marker must be cleared after recovery")
	}
	if _, err := os.Stat(filepath.Join(stateDir, linuxStateFile)); !os.IsNotExist(err) {
		t.Fatalf("state file still exists after recovery: %v", err)
	}
	logBytes, err := os.ReadFile(ipLog)
	if err != nil {
		t.Fatalf("fake ip log missing: %v", err)
	}
	log := string(logBytes)
	for _, want := range []string{
		"link del netmode0",
		"rule del priority 800 fwmark 0x4e4d lookup main",
		"rule del priority 900 lookup 4242",
		"route flush table 4242",
		"-6 route flush table 4242",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("ip command %q was not run; log:\n%s", want, log)
		}
	}

	// Running recovery again is a clean no-op.
	ipLog2 := filepath.Join(t.TempDir(), "ip2.log")
	t.Setenv("IP_LOG", ipLog2)
	again := RecoverSystemState()
	if again.Recovered || again.Error != "" {
		t.Fatalf("second RecoverSystemState = %+v, want no-op", again)
	}
	if _, err := os.Stat(ipLog2); !os.IsNotExist(err) {
		t.Fatalf("no-op recovery must not run ip: %v", err)
	}
}

func TestRecoverSystemStateDiscardsCorruptStateFile(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("NETMODE_STATE_DIR", stateDir)
	writeFakeIP(t)
	if err := os.WriteFile(filepath.Join(stateDir, linuxStateFile), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt state: %v", err)
	}
	if err := WriteSessionMarker("tunnel"); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	res := RecoverSystemState()
	if !res.Recovered {
		t.Fatalf("RecoverSystemState = %+v, want Recovered=true", res)
	}
	if _, err := os.Stat(filepath.Join(stateDir, linuxStateFile)); !os.IsNotExist(err) {
		t.Fatal("corrupt state file must be removed")
	}
	if HasSessionMarker() {
		t.Fatal("marker must be cleared even when the state file was corrupt")
	}
}

func TestRecoverSystemStateMarkerOnly(t *testing.T) {
	t.Setenv("NETMODE_STATE_DIR", t.TempDir())
	writeFakeIP(t)
	if err := WriteSessionMarker("tunnel"); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	res := RecoverSystemState()
	if !res.Recovered || res.Error != "" {
		t.Fatalf("marker-only recovery = %+v", res)
	}
	if HasSessionMarker() {
		t.Fatal("marker must be cleared")
	}
}
