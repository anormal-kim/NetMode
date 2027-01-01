// v0.6.0: NetSend local file/text transfer and the daily email breach watch
// exposed to the Android app through gomobile bind.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

var (
	netSendMu     sync.Mutex
	netSendSvc    *core.NetSendService
	breachWatchMu sync.Mutex
	breachWatch   *core.BreachWatch

	// netSendStartMu serializes Start/Stop.
	netSendStartMu sync.Mutex
)

func okOrError(err error) string {
	if err != nil {
		out, _ := json.Marshal(struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}{OK: false, Error: err.Error()})
		return string(out)
	}
	return `{"ok":true}`
}

// NetSendStart starts the NetSend listener and LAN discovery. It is idempotent
// while running and returns the NetSend status JSON. Call it when the user
// opens the NetSend tab (or taps Scan), never on app launch. listenPort 0 uses
// the default 53319 (falling back to an ephemeral port when busy) and
// discoveryPort 0 uses 53318.
func NetSendStart(deviceName, osName, downloadDir string, listenPort, discoveryPort int, version string) string {
	netSendStartMu.Lock()
	defer netSendStartMu.Unlock()
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc != nil {
		status := svc.Status()
		if status.Running {
			return svc.StatusJSON()
		}
	}
	// The app's private files folder is used when no external download folder
	// was supplied.
	if downloadDir == "" {
		downloadDir = core.StateDir()
	}
	next := core.NewNetSendService(core.NetSendConfig{
		DeviceName:    deviceName,
		OS:            osName,
		Version:       version,
		DownloadDir:   downloadDir,
		ListenPort:    listenPort,
		DiscoveryPort: discoveryPort,
	})
	if err := next.Start(); err != nil {
		out, _ := json.Marshal(struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}{OK: false, Error: err.Error()})
		return string(out)
	}
	netSendMu.Lock()
	netSendSvc = next
	netSendMu.Unlock()
	return next.StatusJSON()
}

// NetSendStop stops NetSend and frees its TCP/UDP sockets.
func NetSendStop() string {
	netSendStartMu.Lock()
	defer netSendStartMu.Unlock()
	netSendMu.Lock()
	svc := netSendSvc
	netSendSvc = nil
	netSendMu.Unlock()
	if svc != nil {
		_ = svc.Close()
	}
	return `{"ok":true}`
}

// NetSendStatusJSON returns the full NetSend snapshot: peers, own addresses,
// incoming offer (with PIN) and outgoing transfer progress.
func NetSendStatusJSON() string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc == nil {
		return `{"ok":true,"running":false,"peers":[]}`
	}
	return svc.StatusJSON()
}

// NetSendSend starts sending one file to target ("192.168.0.10" or "ip:port").
func NetSendSend(target, path string) string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc == nil {
		return okOrError(errors.New("NetSend is not running"))
	}
	return okOrError(svc.Send(target, path))
}

// NetSendSendText starts sending a short text or link (UTF-8, up to 64 KiB).
func NetSendSendText(target, text string) string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc == nil {
		return okOrError(errors.New("NetSend is not running"))
	}
	return okOrError(svc.SendText(target, text))
}

// NetSendRespond accepts (true) or rejects (false) the pending incoming offer.
// The core has not received any file bytes or text before this answer.
func NetSendRespond(accept bool) string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc == nil {
		return okOrError(errors.New("NetSend is not running"))
	}
	return okOrError(svc.Respond(accept))
}

// NetSendCancel cancels the active outgoing transfer or declines a pending
// incoming offer.
func NetSendCancel() string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc != nil {
		svc.Cancel()
	}
	return `{"ok":true}`
}

// NetSendRefresh broadcasts a discovery beacon immediately.
func NetSendRefresh() string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc != nil {
		svc.Refresh()
	}
	return `{"ok":true}`
}

// NetSendClearFinished removes completed/rejected/failed cards from status.
func NetSendClearFinished() string {
	netSendMu.Lock()
	svc := netSendSvc
	netSendMu.Unlock()
	if svc != nil {
		svc.ClearFinished()
	}
	return `{"ok":true}`
}

// ---- Daily email breach watch (#13) ---------------------------------------

func currentBreachWatch() *core.BreachWatch {
	breachWatchMu.Lock()
	defer breachWatchMu.Unlock()
	if breachWatch == nil {
		breachWatch = core.NewBreachWatch(core.StateDir())
	}
	return breachWatch
}

// BreachWatchStatusJSON returns the daily breach watch state: registration,
// enabled flag, registered email display text, last check time/count, next
// check time and any unacknowledged alert. Only the SHA-256 hash is ever sent
// to LeakCheck.
func BreachWatchStatusJSON() string {
	return currentBreachWatch().StatusJSON()
}

// BreachWatchRegister saves the email for daily monitoring ([등록]). When
// enabled is true, checks run at most once every 24 hours.
func BreachWatchRegister(email string, enabled bool) string {
	status, err := currentBreachWatch().Register(email, enabled)
	if err != nil {
		return okOrError(err)
	}
	out, err := json.Marshal(status)
	if err != nil {
		return okOrError(err)
	}
	return string(out)
}

// BreachWatchSetEnabled turns the daily check on or off.
func BreachWatchSetEnabled(enabled bool) string {
	watch := currentBreachWatch()
	if err := watch.SetEnabled(enabled); err != nil {
		return okOrError(err)
	}
	return watch.StatusJSON()
}

// BreachWatchRemove clears the registration ([해제]): hash, display text,
// monitoring switch and any pending alert.
func BreachWatchRemove() string {
	watch := currentBreachWatch()
	watch.Remove()
	return watch.StatusJSON()
}

// BreachWatchCheckIfDueJSON runs the LeakCheck lookup only when enabled and at
// least 24 hours have passed since the last attempt. It performs network I/O,
// so call it from a background thread. The result JSON is a BreachWatchCheck:
// {"ok":true,"checked":true,"alert":false,"found":2,"previous":2}.
func BreachWatchCheckIfDueJSON() string {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	result := currentBreachWatch().CheckIfDue(ctx)
	out, err := json.Marshal(result)
	if err != nil {
		return `{"ok":false,"checked":false,"error":"encode"}`
	}
	return string(out)
}

// BreachWatchAck dismisses the current alert banner.
func BreachWatchAck() string {
	watch := currentBreachWatch()
	watch.AcknowledgeAlert()
	return watch.StatusJSON()
}
