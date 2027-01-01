package core

// Daily automatic email breach watch (v0.6.0, "#13").
//
// Builds on the existing LeakCheck Public API lookup (breach.go). The user
// registers an email address once; the watch stores the SHA-256 hash of the
// lower-cased address together with the address text purely so the settings
// screen can show which mailbox is registered. Only the hash ever goes to
// LeakCheck. A check runs at most once every 24 hours, and an alert is raised
// (and surfaced to the OS/in-app banner) only when the number of breaches the
// API reports grows compared with the previous check.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// BreachWatchInterval is the minimum time between two automatic checks.
	BreachWatchInterval = 24 * time.Hour
	// BreachWatchFile is the state file name under the data directory.
	BreachWatchFile = "breachwatch.json"
)

// BreachWatchAlert describes a newly detected breach increase. It stays set
// until the user acknowledges it (or a newer alert replaces it).
type BreachWatchAlert struct {
	Found    int            `json:"found"`
	Previous int            `json:"previous"`
	NewCount int            `json:"newCount"`
	Sources  []BreachSource `json:"sources"`
	At       int64          `json:"at"`
}

// BreachWatchStatus is the snapshot shown by all three apps.
type BreachWatchStatus struct {
	OK             bool              `json:"ok"`
	Registered     bool              `json:"registered"`
	Enabled        bool              `json:"enabled"`
	Email          string            `json:"email"`
	LastChecked    int64             `json:"lastChecked"`
	LastAttempt    int64             `json:"lastAttempt"`
	LastFound      int               `json:"lastFound"`
	LastSources    int               `json:"lastSources"`
	NextCheckAt    int64             `json:"nextCheckAt"`
	Due            bool              `json:"due"`
	IntervalHours  int               `json:"intervalHours"`
	Alert          *BreachWatchAlert `json:"alert,omitempty"`
	Attribution    string            `json:"attribution"`
	AttributionURL string            `json:"attributionUrl"`
}

// BreachWatchCheck is the outcome of one CheckIfDue call.
type BreachWatchCheck struct {
	OK       bool   `json:"ok"`
	Checked  bool   `json:"checked"`
	Reason   string `json:"reason,omitempty"`
	Alert    bool   `json:"alert"`
	Found    int    `json:"found"`
	Previous int    `json:"previous"`
	Error    string `json:"error,omitempty"`
}

type breachWatchState struct {
	Enabled     bool              `json:"enabled"`
	Hash        string            `json:"hash,omitempty"`
	Email       string            `json:"email,omitempty"`
	HasBaseline bool              `json:"hasBaseline"`
	LastAttempt int64             `json:"lastAttempt"`
	LastChecked int64             `json:"lastChecked"`
	LastFound   int               `json:"lastFound"`
	LastSources int               `json:"lastSources"`
	Alert       *BreachWatchAlert `json:"alert,omitempty"`
}

// BreachWatch persists and runs the daily breach check for one email address.
type BreachWatch struct {
	mu       sync.Mutex
	path     string
	endpoint string
	client   *http.Client
	now      func() time.Time
	state    breachWatchState
}

// NewBreachWatch loads the saved watch state from dataDir (creating the folder
// lazily on the first save). Defaults use the live LeakCheck endpoint.
func NewBreachWatch(dataDir string) *BreachWatch {
	return NewBreachWatchWith(dataDir, BreachAPIEndpoint, breachHTTPClient, time.Now)
}

// NewBreachWatchWith is NewBreachWatch with an explicit endpoint, HTTP client
// and clock so tests can use an httptest.Server without network access.
func NewBreachWatchWith(dataDir, endpoint string, client *http.Client, now func() time.Time) *BreachWatch {
	w := &BreachWatch{endpoint: endpoint, client: client, now: now}
	if w.endpoint == "" {
		w.endpoint = BreachAPIEndpoint
	}
	if w.client == nil {
		w.client = breachHTTPClient
	}
	if w.now == nil {
		w.now = time.Now
	}
	if dataDir != "" {
		w.path = filepath.Join(dataDir, BreachWatchFile)
		w.load()
	}
	return w
}

func (w *BreachWatch) load() {
	data, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	var state breachWatchState
	if json.Unmarshal(data, &state) != nil {
		return
	}
	// Guard against a corrupted or hand-edited state file.
	if state.Hash != "" && !validBreachHash(state.Hash) {
		state.Hash = ""
		state.Email = ""
		state.Enabled = false
		state.HasBaseline = false
		state.LastFound = 0
	}
	if state.Hash == "" {
		state.Enabled = false
	}
	w.state = state
}

func (w *BreachWatch) save() {
	if w.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(w.state, "", "  ")
	if err != nil {
		return
	}
	tmp := w.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, w.path); err != nil {
		_ = os.Remove(tmp)
	}
}

func validBreachHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for _, r := range hash {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func (w *BreachWatch) nowMillis() int64 {
	return w.now().UnixMilli()
}

// Status returns the current watch snapshot.
func (w *BreachWatch) Status() BreachWatchStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.nowMillis()
	status := BreachWatchStatus{
		OK:             true,
		Registered:     w.state.Hash != "",
		Enabled:        w.state.Enabled && w.state.Hash != "",
		Email:          w.state.Email,
		LastChecked:    w.state.LastChecked,
		LastAttempt:    w.state.LastAttempt,
		LastFound:      w.state.LastFound,
		LastSources:    w.state.LastSources,
		IntervalHours:  int(BreachWatchInterval / time.Hour),
		Attribution:    BreachAttribution,
		AttributionURL: BreachAttributionURL,
	}
	if status.Registered && status.Enabled {
		if w.state.LastAttempt > 0 {
			status.NextCheckAt = w.state.LastAttempt + BreachWatchInterval.Milliseconds()
			status.Due = now >= status.NextCheckAt
		} else {
			status.Due = true
		}
	}
	if w.state.Alert != nil {
		alert := *w.state.Alert
		alert.Sources = append([]BreachSource{}, w.state.Alert.Sources...)
		status.Alert = &alert
	}
	return status
}

// StatusJSON returns Status serialized as JSON.
func (w *BreachWatch) StatusJSON() string {
	data, err := json.Marshal(w.Status())
	if err != nil {
		return `{"ok":false}`
	}
	return string(data)
}

// Register saves an email address for daily monitoring ([등록]). Only the
// lower-case SHA-256 hash is ever sent to the API; the display text is kept
// locally so the settings screen can show the registered address.
func (w *BreachWatch) Register(email string, enabled bool) (BreachWatchStatus, error) {
	normalized := NormalizeBreachEmail(email)
	if !ValidBreachEmail(normalized) {
		return BreachWatchStatus{}, errors.New("enter a valid email address")
	}
	hash := HashBreachEmail(normalized)
	w.mu.Lock()
	changed := w.state.Hash != hash
	w.state.Hash = hash
	w.state.Email = normalized
	w.state.Enabled = enabled
	if changed {
		w.state.HasBaseline = false
		w.state.LastAttempt = 0
		w.state.LastChecked = 0
		w.state.LastFound = 0
		w.state.LastSources = 0
		w.state.Alert = nil
	}
	w.save()
	w.mu.Unlock()
	return w.Status(), nil
}

// SetEnabled turns daily checking on or off for the registered address.
func (w *BreachWatch) SetEnabled(enabled bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state.Hash == "" {
		return errors.New("register an email address first")
	}
	w.state.Enabled = enabled
	w.save()
	return nil
}

// Remove clears the registration ([해제]): hash, display text, monitoring
// switch and any pending alert.
func (w *BreachWatch) Remove() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state = breachWatchState{}
	w.save()
}

// AcknowledgeAlert dismisses the in-app/tray banner for the current alert.
func (w *BreachWatch) AcknowledgeAlert() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state.Alert != nil {
		w.state.Alert = nil
		w.save()
	}
}

// CheckIfDue runs the LeakCheck lookup only when monitoring is enabled and at
// least 24 hours have passed since the last attempt. It is a silent no-op
// otherwise, and raises an alert only when the found count increases.
func (w *BreachWatch) CheckIfDue(ctx context.Context) BreachWatchCheck {
	w.mu.Lock()
	if !w.state.Enabled || w.state.Hash == "" {
		w.mu.Unlock()
		return BreachWatchCheck{OK: true, Checked: false, Reason: "disabled"}
	}
	now := w.nowMillis()
	if w.state.LastAttempt > 0 && now-w.state.LastAttempt < BreachWatchInterval.Milliseconds() {
		w.mu.Unlock()
		return BreachWatchCheck{OK: true, Checked: false, Reason: "not_due", Found: w.state.LastFound}
	}
	// Reserve this 24-hour slot before the network call so concurrent callers
	// cannot send a second request (respects the 1 req/sec API limit).
	w.state.LastAttempt = now
	hash := w.state.Hash
	w.save()
	w.mu.Unlock()

	res := CheckBreachHashWith(ctx, w.client, w.endpoint, hash)

	w.mu.Lock()
	defer w.mu.Unlock()
	if !res.OK {
		return BreachWatchCheck{OK: false, Checked: true, Reason: "error", Error: res.Error, Found: w.state.LastFound}
	}
	previous := w.state.LastFound
	first := !w.state.HasBaseline
	alert := !first && res.Found > previous
	w.state.HasBaseline = true
	w.state.LastFound = res.Found
	w.state.LastChecked = w.nowMillis()
	w.state.LastSources = len(res.Sources)
	if alert {
		w.state.Alert = &BreachWatchAlert{
			Found:    res.Found,
			Previous: previous,
			NewCount: res.Found - previous,
			Sources:  append([]BreachSource{}, res.Sources...),
			At:       w.state.LastChecked,
		}
	}
	w.save()
	return BreachWatchCheck{OK: true, Checked: true, Alert: alert, Found: res.Found, Previous: previous}
}
