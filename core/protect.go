package core

import (
	"errors"
	"syscall"
)

// errProtectRejected is returned when a Config.Protect callback refuses a
// socket file descriptor.
var errProtectRejected = errors.New("netmode: socket protection was rejected")

// ProtectControl adapts a protect callback to the Control function used by
// net.Dialer and net.ListenConfig. The callback runs before connect()/bind()
// on the socket. A nil callback returns nil so the default dialer is unchanged.
func ProtectControl(protect func(fd int) bool) func(network, address string, c syscall.RawConn) error {
	if protect == nil {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		var allowed bool
		if err := c.Control(func(fd uintptr) {
			allowed = protect(int(fd))
		}); err != nil {
			return err
		}
		if !allowed {
			return errProtectRejected
		}
		return nil
	}
}

// protectControl is the package-internal name kept for existing callers.
func protectControl(protect func(fd int) bool) func(network, address string, c syscall.RawConn) error {
	return ProtectControl(protect)
}
