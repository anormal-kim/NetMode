package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

type fakeControlTarget struct {
	mu    sync.Mutex
	allow []string
	block []string
	cats  core.AdBlockCategories
	log   []core.BlockedEntry
	stats core.StatsSnapshot
}

func (f *fakeControlTarget) SetAllowlist(domains []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allow = nil
	seen := map[string]bool{}
	for _, d := range domains {
		n := core.NormalizeAllowDomain(d)
		if n != "" && !seen[n] {
			seen[n] = true
			f.allow = append(f.allow, n)
		}
	}
}
func (f *fakeControlTarget) Allowlist() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string{}, f.allow...)
	return out
}
func (f *fakeControlTarget) AddAllow(d string) bool {
	n := core.NormalizeAllowDomain(d)
	if n == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.allow {
		if e == n {
			return false
		}
	}
	f.allow = append(f.allow, n)
	return true
}
func (f *fakeControlTarget) RemoveAllow(d string) bool {
	n := core.NormalizeAllowDomain(d)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, e := range f.allow {
		if e == n {
			f.allow = append(f.allow[:i], f.allow[i+1:]...)
			return true
		}
	}
	return false
}
func (f *fakeControlTarget) StatsSnapshot() core.StatsSnapshot { return f.stats }
func (f *fakeControlTarget) Categories() core.AdBlockCategories {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cats
}
func (f *fakeControlTarget) SetCategories(c core.AdBlockCategories) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cats = c
}
func (f *fakeControlTarget) CustomBlocklist() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.block...)
}
func (f *fakeControlTarget) SetCustomBlocklist(domains []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.block = core.NormalizeDomainList(domains)
}
func (f *fakeControlTarget) AddBlock(d string) bool {
	n := core.NormalizeAllowDomain(d)
	if n == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.block {
		if e == n {
			return false
		}
	}
	f.block = core.NormalizeDomainList(append(f.block, n))
	return true
}
func (f *fakeControlTarget) RemoveBlock(d string) bool {
	n := core.NormalizeAllowDomain(d)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, e := range f.block {
		if e == n {
			f.block = append(f.block[:i], f.block[i+1:]...)
			return true
		}
	}
	return false
}
func (f *fakeControlTarget) BlockedLog() []core.BlockedEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.BlockedEntry{}, f.log...)
}
func (f *fakeControlTarget) ClearBlockedLog() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = nil
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestControlServerAppliesAllowlistAndReportsStats(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := &fakeControlTarget{stats: core.StatsSnapshot{TotalQueries: 7, BlockedAds: 2, AllowedByException: 1, MemoryOnly: true}}
	var out lockedBuffer
	startControlServer(ctx, target, &out)

	// Wait for the CONTROL line.
	var port int
	var token string
	deadline := time.Now().Add(2 * time.Second)
	for {
		text := out.String()
		if idx := strings.Index(text, "[NetMode] CONTROL "); idx >= 0 {
			line := text[idx+len("[NetMode] CONTROL "):]
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				var payload struct {
					Port  int    `json:"port"`
					Token string `json:"token"`
				}
				if err := json.Unmarshal([]byte(line[:nl]), &payload); err != nil {
					t.Fatalf("CONTROL line JSON: %v (%q)", err, line[:nl])
				}
				if payload.Port <= 0 || len(payload.Token) < 16 {
					t.Fatalf("CONTROL payload = %+v", payload)
				}
				port = payload.Port
				token = payload.Token
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no CONTROL line was printed; out=%q", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 2 * time.Second}

	// Missing token is rejected.
	resp, err := client.Post(base+"/allowlist", "application/json", strings.NewReader(`{"add":"example.com"}`))
	if err != nil {
		t.Fatalf("unauthorized POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized status = %d, want 403", resp.StatusCode)
	}

	post := func(body string) controlAllowlistResponse {
		req, _ := http.NewRequest(http.MethodPost, base+"/allowlist", strings.NewReader(body))
		req.Header.Set(controlTokenHeader, token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST /allowlist: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST status = %d", resp.StatusCode)
		}
		var out controlAllowlistResponse
		raw, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("POST response JSON: %v (%s)", err, raw)
		}
		return out
	}

	if got := post(`{"add":"https://Ads.Example.com/x"}`); !got.OK || !got.Changed || len(got.Allowlist) != 1 || got.Allowlist[0] != "ads.example.com" {
		t.Fatalf("add response = %+v", got)
	}
	if got := post(`{"add":"game.net"}`); !got.OK || !got.Changed || len(got.Allowlist) != 2 {
		t.Fatalf("second add response = %+v", got)
	}
	if got := post(`{"remove":"game.net"}`); !got.OK || !got.Changed || len(got.Allowlist) != 1 {
		t.Fatalf("remove response = %+v", got)
	}
	if got := post(`{"set":["one.example","two.example"]}`); !got.OK || len(got.Allowlist) != 2 {
		t.Fatalf("set response = %+v", got)
	}
	if got := post(`not json`); got.OK {
		t.Fatalf("invalid JSON must report ok=false: %+v", got)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/stats", nil)
	req.Header.Set(controlTokenHeader, token)
	sresp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET /stats: %v", err)
	}
	defer sresp.Body.Close()
	var snap core.StatsSnapshot
	if err := json.NewDecoder(sresp.Body).Decode(&snap); err != nil {
		t.Fatalf("stats JSON: %v", err)
	}
	if snap.TotalQueries != 7 || snap.BlockedAds != 2 || snap.AllowedByException != 1 {
		t.Fatalf("stats = %+v", snap)
	}
}

func TestControlServerV056BlocklistCategoriesAndLog(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := &fakeControlTarget{
		cats: core.DefaultAdBlockCategories(),
		log: []core.BlockedEntry{
			{TimeMs: 1000, Domain: "ads.example", Category: "ads", Source: core.BlockSourceList},
			{TimeMs: 2000, Domain: "cdn.example", Category: "tracking", Source: core.BlockSourceCNAME, CNAMETarget: "www.google-analytics.com"},
		},
	}
	var out lockedBuffer
	startControlServer(ctx, target, &out)
	var port int
	var token string
	deadline := time.Now().Add(2 * time.Second)
	for port == 0 {
		text := out.String()
		if idx := strings.Index(text, "[NetMode] CONTROL "); idx >= 0 {
			line := text[idx+len("[NetMode] CONTROL "):]
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				var payload struct {
					Port  int    `json:"port"`
					Token string `json:"token"`
				}
				if err := json.Unmarshal([]byte(line[:nl]), &payload); err != nil {
					t.Fatalf("CONTROL JSON: %v", err)
				}
				port, token = payload.Port, payload.Token
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no CONTROL line; out=%q", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 2 * time.Second}
	req := func(method, path, body string) (*http.Response, []byte) {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		r, _ := http.NewRequest(method, base+path, rdr)
		r.Header.Set(controlTokenHeader, token)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	// My Blocklist add / remove / set.
	_, raw := req(http.MethodPost, "/blocklist", `{"add":"https://Blocked.Example/x"}`)
	var bl controlBlocklistResponse
	if err := json.Unmarshal(raw, &bl); err != nil || !bl.OK || !bl.Changed || len(bl.Blocklist) != 1 || bl.Blocklist[0] != "blocked.example" {
		t.Fatalf("blocklist add = %s (%v)", raw, err)
	}
	_, raw = req(http.MethodPost, "/blocklist", `{"remove":"blocked.example"}`)
	if err := json.Unmarshal(raw, &bl); err != nil || !bl.OK || !bl.Changed || len(bl.Blocklist) != 0 {
		t.Fatalf("blocklist remove = %s", raw)
	}
	_, raw = req(http.MethodPost, "/blocklist", `{"set":["one.example","two.example"]}`)
	if err := json.Unmarshal(raw, &bl); err != nil || !bl.OK || len(bl.Blocklist) != 2 {
		t.Fatalf("blocklist set = %s", raw)
	}

	// Categories GET / POST (partial update keeps the omitted fields).
	_, raw = req(http.MethodPost, "/categories", `{"tracking":false}`)
	var cats controlCategoriesResponse
	if err := json.Unmarshal(raw, &cats); err != nil || !cats.OK {
		t.Fatalf("categories POST = %s", raw)
	}
	if !cats.Categories.Ads || cats.Categories.Tracking || !cats.Categories.Malware {
		t.Fatalf("categories after partial update = %+v", cats.Categories)
	}
	_, raw = req(http.MethodGet, "/categories", "")
	if err := json.Unmarshal(raw, &cats); err != nil || cats.Categories.Tracking {
		t.Fatalf("categories GET = %s", raw)
	}

	// Recent blocked log GET, then clear.
	_, raw = req(http.MethodGet, "/blocked-log", "")
	var lg controlBlockedLogResponse
	if err := json.Unmarshal(raw, &lg); err != nil || !lg.OK || len(lg.Entries) != 2 || lg.Entries[1].CNAMETarget != "www.google-analytics.com" || lg.Capacity != core.BlockedLogCapacity {
		t.Fatalf("blocked-log GET = %s (%v)", raw, err)
	}
	_, raw = req(http.MethodPost, "/blocked-log", `{"clear":true}`)
	if err := json.Unmarshal(raw, &lg); err != nil || len(lg.Entries) != 0 {
		t.Fatalf("blocked-log clear = %s", raw)
	}

	// Blocklist status is served for the desktop apps.
	_, raw = req(http.MethodGet, "/blocklist-status", "")
	var summary core.BlocklistSummary
	if err := json.Unmarshal(raw, &summary); err != nil || summary.Total < 100000 {
		t.Fatalf("blocklist-status = %s (%v)", raw, err)
	}
}

func TestControlServerV057BreachCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	target := &fakeControlTarget{cats: core.DefaultAdBlockCategories()}
	var out lockedBuffer
	startControlServer(ctx, target, &out)

	// Stub the network lookup so the test never leaves the machine.
	orig := breachCheckFn
	defer func() { breachCheckFn = orig }()
	var gotEmail string
	breachCheckFn = func(_ context.Context, email string) core.BreachResult {
		gotEmail = email
		return core.BreachResult{
			OK:             true,
			Found:          2,
			Fields:         []string{"username", "password"},
			Sources:        []core.BreachSource{{Name: "ExampleSite", Date: "2020-01"}},
			Attribution:    core.BreachAttribution,
			AttributionURL: core.BreachAttributionURL,
		}
	}

	var port int
	var token string
	deadline := time.Now().Add(2 * time.Second)
	for port == 0 {
		text := out.String()
		if idx := strings.Index(text, "[NetMode] CONTROL "); idx >= 0 {
			line := text[idx+len("[NetMode] CONTROL "):]
			if nl := strings.IndexByte(line, '\n'); nl >= 0 {
				var payload struct {
					Port  int    `json:"port"`
					Token string `json:"token"`
				}
				if err := json.Unmarshal([]byte(line[:nl]), &payload); err != nil {
					t.Fatalf("CONTROL JSON: %v", err)
				}
				port, token = payload.Port, payload.Token
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no CONTROL line; out=%q", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 2 * time.Second}

	// Unauthorized requests are rejected.
	resp, err := client.Post(base+"/breach-check", "application/json", strings.NewReader(`{"email":"a@b.co"}`))
	if err != nil {
		t.Fatalf("unauthorized POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized status = %d, want 403", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, base+"/breach-check", strings.NewReader(`{"email":"user@example.com"}`))
	req.Header.Set(controlTokenHeader, token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("POST /breach-check: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.StatusCode, raw)
	}
	var result core.BreachResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("breach JSON: %v (%s)", err, raw)
	}
	if !result.OK || result.Found != 2 || len(result.Fields) != 2 || len(result.Sources) != 1 || result.Attribution != core.BreachAttribution {
		t.Fatalf("result = %+v", result)
	}
	if gotEmail != "user@example.com" {
		t.Fatalf("stub got email %q", gotEmail)
	}
	if strings.Contains(resp.Request.URL.String(), "user@example.com") || strings.Contains(resp.Request.URL.String(), "example.com") {
		t.Fatalf("email leaked into URL: %s", resp.Request.URL.String())
	}

	// GET is not allowed, and malformed JSON returns an invalid_request result.
	req, _ = http.NewRequest(http.MethodGet, base+"/breach-check", nil)
	req.Header.Set(controlTokenHeader, token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /breach-check: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodPost, base+"/breach-check", strings.NewReader(`not-json`))
	req.Header.Set(controlTokenHeader, token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("bad JSON POST: %v", err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var bad core.BreachResult
	if err := json.Unmarshal(raw, &bad); err != nil || bad.OK || bad.Error != core.BreachErrInvalidRequest {
		t.Fatalf("bad JSON result = %s (%v)", raw, err)
	}
}
