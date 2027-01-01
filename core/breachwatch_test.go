package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type breachWatchFake struct {
	server   *httptest.Server
	requests atomic.Int32
	found    atomic.Int32
	lastPath atomic.Value
}

func newBreachWatchFake(t *testing.T, initialFound int) *breachWatchFake {
	t.Helper()
	f := &breachWatchFake{}
	f.found.Store(int32(initialFound))
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		f.lastPath.Store(r.URL.RawQuery)
		found := int(f.found.Load())
		w.Header().Set("Content-Type", "application/json")
		if found <= 0 {
			_, _ = w.Write([]byte(`{"success":false,"error":"Not found"}`))
			return
		}
		sources := make([]map[string]string, 0, found)
		for i := 0; i < found; i++ {
			sources = append(sources, map[string]string{"name": "Breach" + string(rune('A'+i)), "date": "2026-01-01"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"found":   found,
			"fields":  []string{"email", "password"},
			"sources": sources,
		})
	}))
	t.Cleanup(f.server.Close)
	return f
}

func newTestBreachWatch(t *testing.T, fake *breachWatchFake, clock *time.Time) (*BreachWatch, string) {
	t.Helper()
	dir := t.TempDir()
	w := NewBreachWatchWith(dir, fake.server.URL, fake.server.Client(), func() time.Time { return *clock })
	return w, dir
}

func TestBreachWatchDisabledMakesNoHTTPCall(t *testing.T) {
	fake := newBreachWatchFake(t, 3)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, _ := newTestBreachWatch(t, fake, &now)
	// Nothing registered at all.
	if res := w.CheckIfDue(context.Background()); res.Checked || res.Reason != "disabled" {
		t.Fatalf("unregistered watch should be a disabled no-op: %+v", res)
	}
	// Registered but monitoring left off (default OFF).
	status, err := w.Register("SeoBin@Example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	if status.Enabled || !status.Registered || status.Email != "seobin@example.com" {
		t.Fatalf("unexpected status after register(off): %+v", status)
	}
	for i := 0; i < 3; i++ {
		if res := w.CheckIfDue(context.Background()); res.Checked || res.Reason != "disabled" {
			t.Fatalf("disabled watch must not check: %+v", res)
		}
	}
	if fake.requests.Load() != 0 {
		t.Fatalf("disabled watch made %d HTTP calls, want 0", fake.requests.Load())
	}
	if status.NextCheckAt != 0 || status.Due {
		t.Fatalf("disabled watch should not report a due time: %+v", status)
	}
}

func TestBreachWatchRespects24HourInterval(t *testing.T) {
	fake := newBreachWatchFake(t, 0)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, _ := newTestBreachWatch(t, fake, &now)
	if _, err := w.Register("seobin@example.com", true); err != nil {
		t.Fatal(err)
	}
	if status := w.Status(); !status.Enabled || !status.Due || status.NextCheckAt != 0 {
		t.Fatalf("freshly registered watch should be due: %+v", status)
	}
	first := w.CheckIfDue(context.Background())
	if !first.Checked || !first.OK || first.Alert {
		t.Fatalf("first check should run silently as baseline: %+v", first)
	}
	if fake.requests.Load() != 1 {
		t.Fatalf("first check made %d calls, want 1", fake.requests.Load())
	}
	// 23h59m later: still not due, no HTTP call.
	now = now.Add(23*time.Hour + 59*time.Minute)
	if res := w.CheckIfDue(context.Background()); res.Checked || res.Reason != "not_due" {
		t.Fatalf("check before 24h must be skipped: %+v", res)
	}
	if fake.requests.Load() != 1 {
		t.Fatalf("HTTP called too early: %d calls", fake.requests.Load())
	}
	status := w.Status()
	if !status.Due == false && status.NextCheckAt != now.Add(time.Minute).UnixMilli() {
		t.Fatalf("nextCheckAt should be lastAttempt+24h: %+v", status)
	}
	// Exactly 24h after the attempt: due again.
	now = now.Add(time.Minute)
	if res := w.CheckIfDue(context.Background()); !res.Checked || fake.requests.Load() != 2 {
		t.Fatalf("check at 24h should run: %+v calls=%d", res, fake.requests.Load())
	}
	// A second immediate call is rate-limited even after a successful check.
	if res := w.CheckIfDue(context.Background()); res.Checked || fake.requests.Load() != 2 {
		t.Fatalf("immediate repeat must be skipped: %+v calls=%d", res, fake.requests.Load())
	}
}

func TestBreachWatchSilentWhenFoundUnchangedAndAlertsOnIncrease(t *testing.T) {
	fake := newBreachWatchFake(t, 2)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, _ := newTestBreachWatch(t, fake, &now)
	if _, err := w.Register("seobin@example.com", true); err != nil {
		t.Fatal(err)
	}
	// Baseline check: 2 breaches already known, no alert for existing ones.
	res := w.CheckIfDue(context.Background())
	if !res.Checked || res.Alert || res.Found != 2 {
		t.Fatalf("baseline check should record 2 silently: %+v", res)
	}
	if w.Status().Alert != nil {
		t.Fatal("baseline check must not create an alert")
	}
	// Day 2: same count -> silent.
	now = now.Add(24 * time.Hour)
	res = w.CheckIfDue(context.Background())
	if !res.Checked || res.Alert || res.Found != 2 || res.Previous != 2 {
		t.Fatalf("unchanged count must stay silent: %+v", res)
	}
	if w.Status().Alert != nil {
		t.Fatal("unchanged count must not create an alert")
	}
	if w.Status().LastChecked != now.UnixMilli() {
		t.Fatalf("lastChecked not updated: %+v", w.Status())
	}
	// Day 3: count grows to 4 -> alert.
	fake.found.Store(4)
	now = now.Add(24 * time.Hour)
	res = w.CheckIfDue(context.Background())
	if !res.Checked || !res.Alert || res.Found != 4 || res.Previous != 2 {
		t.Fatalf("increased count should alert: %+v", res)
	}
	status := w.Status()
	if status.Alert == nil || status.Alert.Found != 4 || status.Alert.Previous != 2 || status.Alert.NewCount != 2 {
		t.Fatalf("alert not stored in status: %+v", status.Alert)
	}
	if len(status.Alert.Sources) != 4 {
		t.Fatalf("alert should carry sources: %+v", status.Alert.Sources)
	}
	if status.LastFound != 4 || status.LastSources != 4 {
		t.Fatalf("status counts wrong: %+v", status)
	}
	// Acknowledging clears the banner but keeps monitoring state.
	w.AcknowledgeAlert()
	if w.Status().Alert != nil {
		t.Fatal("acknowledge should clear the alert")
	}
	if w.Status().LastFound != 4 || !w.Status().Enabled {
		t.Fatalf("acknowledge must keep registration: %+v", w.Status())
	}
	// Day 4: same raised count -> silent again.
	now = now.Add(24 * time.Hour)
	if res := w.CheckIfDue(context.Background()); !res.Checked || res.Alert {
		t.Fatalf("after alert, unchanged count should be silent: %+v", res)
	}
}

func TestBreachWatchSendsOnlyHashAndPersistsHashOnlyOnWire(t *testing.T) {
	fake := newBreachWatchFake(t, 1)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, dir := newTestBreachWatch(t, fake, &now)
	email := "SeoBin0814@Naver.com"
	if _, err := w.Register(email, true); err != nil {
		t.Fatal(err)
	}
	_ = w.CheckIfDue(context.Background())
	raw, _ := fake.lastPath.Load().(string)
	wantHash := HashBreachEmail(email)
	if raw != "check="+wantHash {
		t.Fatalf("API query = %q, want only sha256 hash", raw)
	}
	if strings.Contains(strings.ToLower(raw), "seobin") || strings.Contains(raw, "@") {
		t.Fatalf("plaintext email leaked to API query: %q", raw)
	}
	// State file keeps the hash and the local display text, never anything else.
	data, err := os.ReadFile(filepath.Join(dir, BreachWatchFile))
	if err != nil {
		t.Fatalf("state file missing: %v", err)
	}
	var saved map[string]any
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("state file invalid: %v", err)
	}
	if saved["hash"] != wantHash {
		t.Fatalf("state hash = %v, want %s", saved["hash"], wantHash)
	}
	if saved["email"] != "seobin0814@naver.com" {
		t.Fatalf("display email = %v", saved["email"])
	}
	// Reloading from disk keeps registration and last result.
	w2 := NewBreachWatchWith(dir, fake.server.URL, fake.server.Client(), func() time.Time { return *clockPtr(&now) })
	status := w2.Status()
	if !status.Registered || !status.Enabled || status.Email != "seobin0814@naver.com" || status.LastFound != 1 {
		t.Fatalf("reloaded status wrong: %+v", status)
	}
}

func clockPtr(t *time.Time) *time.Time { return t }

func TestBreachWatchRemoveClearsEverything(t *testing.T) {
	fake := newBreachWatchFake(t, 5)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, dir := newTestBreachWatch(t, fake, &now)
	if _, err := w.Register("seobin@example.com", true); err != nil {
		t.Fatal(err)
	}
	_ = w.CheckIfDue(context.Background())
	fake.found.Store(6)
	now = now.Add(24 * time.Hour)
	if res := w.CheckIfDue(context.Background()); !res.Alert {
		t.Fatalf("expected alert before removal: %+v", res)
	}
	w.Remove()
	status := w.Status()
	if status.Registered || status.Enabled || status.Email != "" || status.LastFound != 0 || status.LastChecked != 0 || status.LastAttempt != 0 || status.Alert != nil {
		t.Fatalf("remove did not clear status: %+v", status)
	}
	if res := w.CheckIfDue(context.Background()); res.Checked {
		t.Fatalf("removed watch must not check: %+v", res)
	}
	if fake.requests.Load() != 2 {
		t.Fatalf("removed watch made an API call: %d", fake.requests.Load())
	}
	data, err := os.ReadFile(filepath.Join(dir, BreachWatchFile))
	if err != nil {
		t.Fatalf("state file missing after remove: %v", err)
	}
	if strings.Contains(string(data), "seobin") || strings.Contains(string(data), "\"hash\":\"") {
		t.Fatalf("state file still contains registration data: %s", data)
	}
	// SetEnabled without registration is rejected.
	if err := w.SetEnabled(true); err == nil {
		t.Fatal("enabling without a registered email must fail")
	}
}

func TestBreachWatchRegisterValidationAndEmailChange(t *testing.T) {
	fake := newBreachWatchFake(t, 1)
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w, _ := newTestBreachWatch(t, fake, &now)
	if _, err := w.Register("not-an-email", true); err == nil {
		t.Fatal("invalid email must be rejected")
	}
	if _, err := w.Register("a@example.com", true); err != nil {
		t.Fatal(err)
	}
	first := w.CheckIfDue(context.Background())
	if !first.Checked || first.Found != 1 {
		t.Fatalf("first check: %+v", first)
	}
	// Registering a different address resets the baseline and schedule.
	if _, err := w.Register("b@example.com", true); err != nil {
		t.Fatal(err)
	}
	status := w.Status()
	if status.Email != "b@example.com" || status.LastChecked != 0 || status.LastFound != 0 || !status.Due {
		t.Fatalf("new address should reset watch state: %+v", status)
	}
	// Registering the same address again keeps the schedule.
	_ = w.CheckIfDue(context.Background())
	now = now.Add(time.Hour)
	if _, err := w.Register("B@Example.com", true); err != nil {
		t.Fatal(err)
	}
	if w.Status().LastFound != 1 || w.Status().Due {
		t.Fatalf("re-registering the same address must not reset state: %+v", w.Status())
	}
}

func TestBreachWatchNetworkErrorDoesNotAlertOrAdvanceFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	w := NewBreachWatchWith(t.TempDir(), srv.URL, srv.Client(), func() time.Time { return now })
	if _, err := w.Register("seobin@example.com", true); err != nil {
		t.Fatal(err)
	}
	res := w.CheckIfDue(context.Background())
	if res.OK || res.Reason != "error" || res.Error != BreachErrServer || res.Alert {
		t.Fatalf("server error should be reported without success or alert: %+v", res)
	}
	status := w.Status()
	if status.LastFound != 0 || status.Alert != nil || status.LastChecked != 0 {
		t.Fatalf("failed check must not change found/alert/lastChecked: %+v", status)
	}
	if status.LastAttempt == 0 || status.Due {
		t.Fatalf("failed attempt must still reserve the 24h slot: %+v", status)
	}
}
