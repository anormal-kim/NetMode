package tunnel

import "errors"

// Platform and capability errors returned by the full-device tunnel helpers.
var (
	// ErrNotPrivileged reports that the operating system denied the
	// privileges needed for a full-device TUN setup.
	ErrNotPrivileged = errors.New("full-device tunnel requires administrator or root privileges")
	// ErrUnsupported reports that this platform has no full-device tunnel
	// backend.
	ErrUnsupported = errors.New("full-device tunnel is not supported on this platform")
	// ErrWintunUnavailable reports that wintun.dll was not found next to the
	// executable (Windows only).
	ErrWintunUnavailable = errors.New("wintun.dll was not found next to NetMode")
)
