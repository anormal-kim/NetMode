//go:build unix

package tunnel

import (
	"os"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestStopReturnsPromptlyOnNonBlockingFD is a regression test for the v0.5.0
// Stop() hang: when the TUN descriptor was blocking, Go's runtime poller did
// not own it, so os.File.Close() waited forever for the read blocked in
// readLoop. Android (VpnService TUN fd) and Linux (/dev/net/tun opened with
// O_NONBLOCK) both put the descriptor into non-blocking mode so the poller
// owns it and Stop() interrupts the read and returns at once.
func TestStopReturnsPromptlyOnNonBlockingFD(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	defer func() { _ = syscall.Close(fds[1]) }()

	// A non-blocking descriptor is what the Android binding and the Linux
	// TUN opener now hand to os.NewFile.
	if err := unix.SetNonblock(fds[0], true); err != nil {
		t.Fatalf("SetNonblock: %v", err)
	}
	flags, err := unix.FcntlInt(uintptr(fds[0]), unix.F_GETFL, 0)
	if err != nil {
		t.Fatalf("fcntl: %v", err)
	}
	if flags&syscall.O_NONBLOCK == 0 {
		t.Fatalf("fd flags = %#x, want O_NONBLOCK set", flags)
	}

	file := os.NewFile(uintptr(fds[0]), "netmode-tun")
	cfg := DefaultConfig()
	// Nothing listens on port 1; readLoop still blocks reading the descriptor
	// so Stop() must interrupt it through the poller.
	cfg.DoHURL = "http://127.0.0.1:1/dns-query"
	engine, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := engine.Start(NewFDDevice(file)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Give readLoop time to block in the descriptor read.
	time.Sleep(100 * time.Millisecond)

	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- engine.Stop() }()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if elapsed := time.Since(started); elapsed >= time.Second {
			t.Fatalf("Stop took %v, want under 1s", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop did not return within 1s on a non-blocking fd (blocked read not interrupted)")
	}
}
