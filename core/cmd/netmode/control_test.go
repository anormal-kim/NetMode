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
