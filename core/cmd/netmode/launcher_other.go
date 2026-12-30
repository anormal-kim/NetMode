//go:build !windows

package main

import (
	"fmt"
	"os/exec"
)

// hideConsoleWindow is a no-op outside Windows.
func hideConsoleWindow() {}

// launchAppWindow hands pageURL to the desktop's default URL opener on macOS
// and Linux. On Windows the Edge/Chrome --app window is used instead.
func launchAppWindow(pageURL string) error {
	return openDefaultBrowser(pageURL)
}

// openDefaultBrowser hands target to xdg-open (Linux) or open (macOS).
func openDefaultBrowser(target string) error {
	for _, name := range []string{"xdg-open", "open"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, target)
		if err := cmd.Start(); err == nil {
			_ = cmd.Process.Release()
			return nil
		}
	}
	return fmt.Errorf("no browser launcher found (open the printed address manually)")
}
