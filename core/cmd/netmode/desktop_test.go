package main

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anormal-kim/NetMode/core/gui"
)

// stubDesktop replaces the browser launch, the console hiding, the error
// dialog, the heartbeat watchdog, the startup log location and the update
// check so the desktop loop can be exercised without any GUI or network.
func stubDesktop(t *testing.T) {
	t.Helper()
	origOpen, origHide, origGrace, origCheck := openAppWindow, hideDesktopConsole, byeGrace, startDesktopUpdateCheck
	origDefault, origPopup, origWatch, origLogInit := openDefaultBrowserFn, showErrorPopupFn, startHeartbeatWatch, desktopLogInit
	origLogPath := desktopLogPath
	origConfigDir := desktopConfigDir
	t.Cleanup(func() {
		openAppWindow, hideDesktopConsole, byeGrace, startDesktopUpdateCheck = origOpen, origHide, origGrace, origCheck
		openDefaultBrowserFn, showErrorPopupFn, startHeartbeatWatch, desktopLogInit = origDefault, origPopup, origWatch, origLogInit
		desktopLogPath = origLogPath
		desktopConfigDir = origConfigDir
	})
	hideDesktopConsole = func() {}
	byeGrace = 60 * time.Millisecond
	startDesktopUpdateCheck = func(*gui.Server) {}
	startHeartbeatWatch = func(*gui.Server, string) {}
	openDefaultBrowserFn = func(string) error { return errors.New("no default browser in tests") }
	showErrorPopupFn = func(string, string) {}
	logFile := filepath.Join(t.TempDir(), "startup.log")
	desktopLogPath = ""
	desktopLogInit = func(string) { desktopLogPath = logFile }
	desktopConfigDir = t.TempDir()
}

// beaconAfterLaunch returns an openAppWindow stub that behaves like the page:
// it sends a goodbye beacon to the loopback URL it was given.
func beaconAfterLaunch(t *testing.T, onURL func(u *url.URL, token string)) func(string) error {
	t.Helper()
	return func(pageURL string) error {
		u, err := url.Parse(pageURL)
		if err != nil {
			return err
		}
		token := u.Query().Get("token")
		if onURL != nil {
			onURL(u, token)
		}
		go func() {
			req, err := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/bye", nil)
			if err != nil {
				return
			}
			req.Header.Set(gui.TokenHeader, token)
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

func TestRunWithNoArgumentsOpensDesktop(t *testing.T) {
	stubDesktop(t)
	openAppWindow = beaconAfterLaunch(t, nil)

	code, out, errOut := runCLI()
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, errOut)
	}
	for _, want := range []string{"desktop", "Local API : http://127.0.0.1:", "Shut down."} {
		if !strings.Contains(out, want) {
			t.Errorf("desktop output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Proxy listening on") {
		t.Error("desktop launch must not start the console proxy banner")
	}
	if strings.TrimSpace(errOut) != "" {
		t.Errorf("stderr = %q, want empty", errOut)
	}

	// The startup log must exist, record the launch and never contain the
	// session token or the tokenized page URL.
	logBytes, err := os.ReadFile(desktopLogPath)
	if err != nil {
		t.Fatalf("startup log not written: %v", err)
	}
	logText := string(logBytes)
	for _, want := range []string{"NetMode", "desktop starting", "local API listening on 127.0.0.1:"} {
		if !strings.Contains(logText, want) {
			t.Errorf("startup log missing %q:\n%s", want, logText)
		}
	}
	if strings.Contains(logText, "token=") {
		t.Errorf("startup log must never contain the token URL:\n%s", logText)
	}
}

func TestRunGUIFlagOpensDesktop(t *testing.T) {
	stubDesktop(t)
	openAppWindow = beaconAfterLaunch(t, nil)

	code, out, _ := runCLI("--gui", "--no-update-check")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(out, "desktop") {
		t.Errorf("--gui should start the desktop UI:\n%s", out)
	}
}

func TestDesktopLaunchFailureShowsPopupWithAddressAndKeepsRunning(t *testing.T) {
	stubDesktop(t)
	openAppWindow = func(string) error { return errors.New("no browser found") }
	var popupTitle, popupBody string
	showErrorPopupFn = func(title, body string) {
		popupTitle, popupBody = title, body
	}
	// Close the window manually after a moment via the normal lifecycle: since
	// the launch stub does not know the URL, read it from the popup body.
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if popupBody != "" {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		const marker = "http://"
		if i := strings.Index(popupBody, marker); i >= 0 {
			line := popupBody[i:]
			if j := strings.IndexAny(line, "\r\n"); j >= 0 {
				line = line[:j]
			}
			if u, err := url.Parse(line); err == nil {
				req, _ := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/bye", nil)
				req.Header.Set(gui.TokenHeader, u.Query().Get("token"))
				if resp, err := http.DefaultClient.Do(req); err == nil {
					resp.Body.Close()
				}
			}
		}
	}()

	code, out, errOut := runCLI("--gui", "--no-update-check")
	if code != 0 || !strings.Contains(out, "Shut down.") {
		t.Fatalf("desktop should keep running despite the launch failure: code=%d out=%s", code, out)
	}
	if popupTitle != "NetMode" {
		t.Errorf("popup title = %q, want NetMode", popupTitle)
	}
	if !strings.Contains(popupBody, "could not be opened") || !strings.Contains(popupBody, "http://127.0.0.1:") {
		t.Errorf("popup body should explain the failure and include the address:\n%s", popupBody)
	}
	if !strings.Contains(errOut, "Could not open the app window") {
		t.Errorf("stderr should mention the launch failure: %q", errOut)
	}
	logBytes, _ := os.ReadFile(desktopLogPath)
	if !strings.Contains(string(logBytes), "window launch failed") {
		t.Errorf("startup log should record the launch failure:\n%s", logBytes)
	}
}

func TestRunGUIKeepsDesktopAliveOnReload(t *testing.T) {
	stubDesktop(t)
	byes := 0
	openAppWindow = func(pageURL string) error {
		u, _ := url.Parse(pageURL)
		token := u.Query().Get("token")
		go func() {
			// First: pagehide beacon, then (like a reload) a fresh ping shortly
			// after - that keeps the app alive through the grace window.
			req, _ := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/bye", nil)
			req.Header.Set(gui.TokenHeader, token)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
			byes++
			time.Sleep(15 * time.Millisecond)
			ping, _ := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/ping", nil)
			ping.Header.Set(gui.TokenHeader, token)
			if resp, err := http.DefaultClient.Do(ping); err == nil {
				resp.Body.Close()
			}
			// Second beacon later with no further pings: real close.
			time.Sleep(140 * time.Millisecond)
			req2, _ := http.NewRequest(http.MethodPost, "http://"+u.Host+"/api/bye", nil)
			req2.Header.Set(gui.TokenHeader, token)
			if resp, err := http.DefaultClient.Do(req2); err == nil {
				resp.Body.Close()
			}
			byes++
		}()
		return nil
	}
	// byeGrace is 60ms: the ping right after the first bye keeps the app alive
	// through that grace window; the second bye (no ping afterwards) exits.
	code, out, _ := runCLI("--gui", "--no-update-check")
	if code != 0 || !strings.Contains(out, "Shut down.") {
		t.Fatalf("reload handling failed: code=%d out=%s", code, out)
	}
	if byes != 2 {
		t.Errorf("expected both beacons to be sent, got %d", byes)
	}
}

func TestHeadlessFlagRunsConsoleMode(t *testing.T) {
	// --headless with an invalid mode must hit the console configuration path,
	// not the desktop launcher.
	code, _, errOut := runCLI("--headless", "--mode", "bogus")
	if code != 2 || !strings.Contains(errOut, "Configuration error") {
		t.Fatalf("--headless --mode bogus: code=%d stderr=%q", code, errOut)
	}
}

func TestWatchFirstHeartbeatFallsBackAndSurfacesAddress(t *testing.T) {
	origFirst, origSecond, origPoll := firstHeartbeatTimeout, secondHeartbeatTimeout, heartbeatPollInterval
	origDefault, origPopup := openDefaultBrowserFn, showErrorPopupFn
	t.Cleanup(func() {
		firstHeartbeatTimeout, secondHeartbeatTimeout, heartbeatPollInterval = origFirst, origSecond, origPoll
		openDefaultBrowserFn, showErrorPopupFn = origDefault, origPopup
	})
	firstHeartbeatTimeout = 20 * time.Millisecond
	secondHeartbeatTimeout = 20 * time.Millisecond
	heartbeatPollInterval = 2 * time.Millisecond

	srv, err := gui.NewServer(gui.Options{ConfigDir: t.TempDir(), Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	var defaultBrowserURL, popupBody string
	openDefaultBrowserFn = func(u string) error { defaultBrowserURL = u; return nil }
	showErrorPopupFn = func(title, body string) { popupBody = body }

	watchFirstHeartbeat(srv, "http://127.0.0.1:1/?token=secret")
	if defaultBrowserURL != "http://127.0.0.1:1/?token=secret" {
		t.Errorf("default browser fallback not used, got %q", defaultBrowserURL)
	}
	if !strings.Contains(popupBody, "http://127.0.0.1:1/?token=secret") {
		t.Errorf("manual-open dialog should include the address, got %q", popupBody)
	}

	// With a page that pings promptly, the watchdog stays silent.
	defaultBrowserURL, popupBody = "", ""
	origWatch := startHeartbeatWatch
	t.Cleanup(func() { startHeartbeatWatch = origWatch })
	// Simulate a ping arriving before the first timeout.
	ping, _ := http.NewRequest(http.MethodPost, "http://"+srv.Addr()+"/api/ping", nil)
	ping.Header.Set(gui.TokenHeader, "t")
	if resp, err := http.DefaultClient.Do(ping); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	watchFirstHeartbeat(srv, "http://127.0.0.1:1/?token=secret")
	if defaultBrowserURL != "" || popupBody != "" {
		t.Errorf("watchdog should stay quiet once a heartbeat arrived (default=%q popup=%q)", defaultBrowserURL, popupBody)
	}
}
