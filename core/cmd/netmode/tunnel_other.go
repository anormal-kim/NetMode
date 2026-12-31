//go:build !linux && !windows

package main

import (
	"fmt"

	"github.com/anormal-kim/NetMode/core"
)

func tryRunTunnel(cfg core.Config, out *syncWriter) (bool, int) {
	fmt.Fprintln(out, "[NetMode] Full-device tunnel is only available on Linux and Windows; continuing with HTTP proxy mode.")
	return false, 0
}
