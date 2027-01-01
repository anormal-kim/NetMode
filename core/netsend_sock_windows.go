//go:build windows

package core

import "syscall"

// netSendSetSockopts enables address reuse and broadcast on the discovery UDP
// socket. Windows takes a syscall.Handle instead of an int descriptor.
func netSendSetSockopts(fd uintptr) error {
	handle := syscall.Handle(fd)
	if err := syscall.SetsockoptInt(handle, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		return err
	}
	_ = syscall.SetsockoptInt(handle, syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
	return nil
}
