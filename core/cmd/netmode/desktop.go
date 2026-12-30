package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
	"github.com/anormal-kim/NetMode/core/gui"
)

const (
	// windowSize is the initial desktop window size (16:9).
	windowSize = "1120,630"

	// pingTimeout is the fallback watchdog: if the page sent heartbeats and
	// then went silent for this long (for example the browser process
	// crashed), NetMode shuts down. Normal window closes are detected much
	// faster through the pagehide beacon.
	pingTimeout  = 120 * time.Second
	watchdogTick = 5 * time.Second

	// maxStartupLogSize caps %AppData%\NetMode\startup.log (truncated on next write).
	maxStartupLogSize = 64 * 1024
)

// byeGrace is how long NetMode waits after the page says goodbye to see
// whether fresh heartbeats arrive (a reload) or not (the window was closed).
// It is a variable so tests can shorten it.
var byeGrace = 2500 * time.Millisecond

// Launch hooks. They are variables so tests can stub the browser, dialogs and
// timers without touching the real desktop or network.
var (
	openAppWindow           = launchAppWindow
	openDefaultBrowserFn    = openDefaultBrowser
	hideDesktopConsole      = hideConsoleWindow
	showErrorPopupFn        = showErrorPopup
	startHeartbeatWatch     = watchFirstHeartbeat
	desktopLogInit          = initDesktopLog
	startDesktopUpdateCheck = func(srv *gui.Server) { go srv.CheckUpdateInBackground(context.Background()) }
	firstHeartbeatTimeout   = 18 * time.Second
	secondHeartbeatTimeout  = 18 * time.Second
	heartbeatPollInterval   = 200 * time.Millisecond

	// desktopConfigDir overrides the settings directory (used by tests).
	desktopConfigDir = ""
)

// desktopLogPath is the startup log file for this run (empty disables logging).
// It never contains the session token or the page URL.
var desktopLogPath string

// initDesktopLog points the startup log at <configDir>/startup.log.
func initDesktopLog(dir string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	desktopLogPath = filepath.Join(dir, "startup.log")
}

// logDesktopf appends one timestamped line to the startup log. Logging is
// strictly best-effort: failures are ignored and it is safe to call with an
// empty path.
func logDesktopf(format string, args ...any) {
	path := desktopLogPath
	if path == "" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxStartupLogSize {
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(time.Now().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...) + "\n")
	_ = f.Close()
}

// runDesktop starts the embedded loopback GUI server, opens the app window and
// stays alive while the window (and the proxy, if connected) runs.
//
// Startup errors are never silent: they go to stderr, to the startup log and -
// on Windows - to a native MessageBoxW dialog.
func runDesktop(stdout, stderr io.Writer, noUpdateCheck bool) (code int) {
	hideDesktopConsole()

	// Best-effort log in the settings folder, established before anything can fail.
	if dir, err := gui.DefaultConfigDir(); err == nil && dir != "" {
		desktopLogInit(dir)
	}
	logDesktopf("NetMode %s desktop starting", core.Version)

	defer func() {
		if r := recover(); r != nil {
			logDesktopf("panic during desktop startup: %v", r)
			msg := fmt.Sprintf("NetMode hit an unexpected error while starting the desktop UI: %v", r)
			fmt.Fprintln(stderr, "[NetMode] "+msg)
			showErrorPopupFn("NetMode - Startup error",
				msg+"\n\nStartup details were saved to startup.log in the NetMode settings folder.")
			code = 1
		}
	}()

	srv, err := gui.NewServer(gui.Options{ConfigDir: desktopConfigDir})
	if err != nil {
		return desktopStartupFailure(stderr, "could not prepare NetMode settings", err)
	}
	desktopLogInit(srv.ConfigDir())
	logDesktopf("config dir: %s", srv.ConfigDir())

	addr, err := srv.Listen()
	if err != nil {
		return desktopStartupFailure(stderr, "could not start the local NetMode server", err)
	}
	defer srv.Close()
	logDesktopf("local API listening on %s", addr)

	pageURL := fmt.Sprintf("http://%s/?token=%s", addr, srv.Token())
	fmt.Fprintf(stdout, "NetMode %s desktop\n", core.Version)
	fmt.Fprintf(stdout, "  Local API : http://%s (loopback only, session token protected)\n", addr)
	fmt.Fprintln(stdout, "  Close the app window to stop NetMode.")

	if !noUpdateCheck {
		// The result lands in /api/state; the page shows the styled in-app modal.
		startDesktopUpdateCheck(srv)
	}

	if err := openAppWindow(pageURL); err != nil {
		logDesktopf("window launch failed: %v", err)
		fmt.Fprintf(stderr, "[NetMode] Could not open the app window: %v\n", err)
		// Stay alive: the user gets a dialog with the address to open manually.
		showErrorPopupFn("NetMode",
			"NetMode started, but its window could not be opened automatically.\n\n"+
				"Open this address in your browser to continue:\n"+pageURL+"\n\n"+
				"Details: "+err.Error())
	} else {
		// Safety net: if the launched browser never loads the page, fall back to
		// the default browser and finally show the address.
		startHeartbeatWatch(srv, pageURL)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ticker := time.NewTicker(watchdogTick)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-srv.ByeRequests():
			// The page is unloading. A reload sends fresh heartbeats within the
			// grace period; a closed window does not.
			before := srv.PingCount()
			timer := time.NewTimer(byeGrace)
			select {
			case <-ctx.Done():
				timer.Stop()
				break loop
			case <-timer.C:
			}
			if srv.PingCount() > before {
				continue
			}
			break loop
		case <-ticker.C:
			if srv.HeartbeatExpired(pingTimeout) {
				break loop
			}
		}
	}

	logDesktopf("shutting down")
	fmt.Fprintln(stdout, "[NetMode] Shut down.")
	return 0
}

// desktopStartupFailure reports a fatal startup error through every available
// channel: startup log, stderr and (on Windows) a native error dialog.
func desktopStartupFailure(stderr io.Writer, what string, err error) int {
	msg := what + ": " + err.Error()
	logDesktopf("startup error: %s", msg)
	fmt.Fprintln(stderr, "[NetMode] "+msg)
	detail := ""
	if desktopLogPath != "" {
		detail = "\n\nStartup details were saved to:\n" + desktopLogPath
	}
	showErrorPopupFn("NetMode - Startup error", "NetMode could not start.\n\n"+msg+detail)
	return 1
}

// watchFirstHeartbeat waits for the first heartbeat from the page after the
// window launch. If none arrives (for example the browser silently refused the
// --app handoff), it opens the page in the system default browser, and if that
// still does not connect, shows a dialog with the address to open manually.
func watchFirstHeartbeat(srv *gui.Server, pageURL string) {
	waitForPing := func(d time.Duration) bool {
		deadline := time.Now().Add(d)
		for {
			if srv.PingCount() > 0 {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(heartbeatPollInterval)
		}
	}
	if waitForPing(firstHeartbeatTimeout) {
		return
	}
	logDesktopf("no window heartbeat after launch; trying the default browser")
	if err := openDefaultBrowserFn(pageURL); err != nil {
		logDesktopf("default browser launch failed: %v", err)
	}
	if waitForPing(secondHeartbeatTimeout) {
		return
	}
	logDesktopf("window still not connected; showing the manual-open dialog")
	showErrorPopupFn("NetMode",
		"The NetMode window did not open automatically.\n\nOpen this address in your browser to continue:\n"+pageURL)
}
