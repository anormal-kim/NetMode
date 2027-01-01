//go:build !windows

package core

import "syscall"

// netSendSetSockopts enables address reuse and broadcast on the discovery UDP
// socket so several local listeners and broadcast/multicast beacons coexist.
func netSendSetSockopts(fd uintptr) error {
	if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
	return nil
}
