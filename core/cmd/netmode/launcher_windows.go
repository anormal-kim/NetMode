//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	launcherShell32   = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = launcherShell32.NewProc("ShellExecuteW")
)

const (
	swShowNormal = 1
)

// appLaunchGrace is how long a launched browser process may run before it is
// accepted as "the browser is starting". Edge and Chrome exit with code 0
// quickly when an existing instance takes over the URL; a non-zero exit inside
// this window means the candidate is broken and the next one is tried.
var appLaunchGrace = 2500 * time.Millisecond

// hideConsoleWindow is intentionally a no-op: the Windows release is built
// with -H=windowsgui (GUI subsystem), so double-clicking never creates a
// console window in the first place. Never call ShowWindow(GetConsoleWindow())
// here - on Windows 11 that can hide or close the user's Windows Terminal tab
// (and with it this process when launched from Explorer).
func hideConsoleWindow() {}

// launchAppWindow opens pageURL as a chromeless app window using the Edge or
// Chrome browser that already ships with Windows (no extra runtime needed).
// If neither works, it falls back to the system default browser through
// ShellExecuteW, rundll32 and cmd start, in that order.
//
// NetMode never ties its own lifetime to the browser process: when Edge or
// Chrome is already running, the launched process exits within a second after
// handing the URL to the existing instance, and the NetMode server keeps
// running until the window sends its goodbye beacon (see runDesktop).
func launchAppWindow(pageURL string) error {
	var failures []string
	seen := make(map[string]bool)
	for _, exe := range appBrowserPaths() {
		key := strings.ToLower(exe)
		if seen[key] {
			continue
		}
		seen[key] = true
		info, err := os.Stat(exe)
		if err != nil || info.IsDir() {
			continue
		}
		cmd := exec.Command(exe,
			"--app="+pageURL,
			"--window-size="+windowSize,
			"--no-first-run",
			"--no-default-browser-check",
		)
		if err := cmd.Start(); err != nil {
			failures = append(failures, exe+": "+err.Error())
			continue
		}
		if ok, detail := verifyAppLaunch(cmd); ok {
			logDesktopf("app window requested via %s (%s)", exe, detail)
			return nil
		} else {
			failures = append(failures, exe+": "+detail)
		}
	}
	if err := openDefaultBrowser(pageURL); err == nil {
		return nil
	} else {
		failures = append(failures, err.Error())
	}
	return errors.New(strings.Join(failures, "; "))
}

// verifyAppLaunch waits briefly to see whether the launched browser behaves
// like a working app-mode launch:
//
//   - still running after the grace period: a real browser process owns the window
//   - exited with code 0: the URL was handed to an already-running instance
//     (normal Edge/Chrome behaviour)
//   - exited with a non-zero code: broken candidate, the caller tries the next one
func verifyAppLaunch(cmd *exec.Cmd) (bool, string) {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(appLaunchGrace)
	defer timer.Stop()
	select {
	case err := <-done:
		if err == nil {
			return true, "handed off to an already-running browser"
		}
		return false, "exited early: " + err.Error()
	case <-timer.C:
		return true, "browser process running"
	}
}

// openDefaultBrowser opens target (an http:// URL) with whatever the system
// uses for http links. ShellExecuteW is the native path; rundll32's
// FileProtocolHandler and `cmd /c start` are kept as extra fallbacks.
func openDefaultBrowser(target string) error {
	var failures []string
	if err := shellExecuteOpen(target); err == nil {
		logDesktopf("opened default browser via ShellExecuteW")
		return nil
	} else {
		failures = append(failures, err.Error())
	}
	runDLL32 := exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	if err := runDLL32.Start(); err == nil {
		_ = runDLL32.Process.Release()
		logDesktopf("opened default browser via rundll32 FileProtocolHandler")
		return nil
	} else {
		failures = append(failures, "rundll32: "+err.Error())
	}
	cmdStart := exec.Command("cmd", "/c", "start", "", target)
	if err := cmdStart.Start(); err == nil {
		_ = cmdStart.Process.Release()
		logDesktopf("opened default browser via cmd start")
		return nil
	} else {
		failures = append(failures, "cmd start: "+err.Error())
	}
	return fmt.Errorf("default browser could not be started: %s", strings.Join(failures, "; "))
}

func shellExecuteOpen(target string) error {
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		0,
		uintptr(swShowNormal),
	)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(file)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW failed (code %d: %v)", r, callErr)
	}
	return nil
}

// appBrowserPaths lists Edge first (present on every Windows 10/11 install),
// then Chrome, looking in the standard install locations and on PATH.
func appBrowserPaths() []string {
	roots := []string{
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramW6432"),
		os.Getenv("LocalAppData"),
	}
	var paths []string
	for _, root := range roots {
		if root == "" {
			continue
		}
		paths = append(paths, filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"))
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		paths = append(paths, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
	}
	for _, name := range []string{"msedge.exe", "chrome.exe", "msedge", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			paths = append(paths, p)
		}
	}
	return paths
}
