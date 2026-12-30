package gui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/anormal-kim/NetMode/core"
)

const testToken = "test-session-token-0123456789"

func stubUpToDate(ctx context.Context, current string) (core.UpdateInfo, error) {
	return core.UpdateInfo{CurrentVersion: current, LatestVersion: current, UpdateAvailable: false}, nil
}

func newTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	if opts.ConfigDir == "" {
		opts.ConfigDir = t.TempDir()
	}
	if opts.Token == "" {
		opts.Token = testToken
	}
	if opts.UpdateCheck == nil {
		opts.UpdateCheck = stubUpToDate
	}
	srv, err := NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if _, err := srv.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

type apiResult struct {
	status int
	state  State
	raw    map[string]any
	body   string
}

func callAPI(t *testing.T, srv *Server, method, path string, body any, token string) apiResult {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, "http://"+srv.Addr()+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	res := apiResult{status: resp.StatusCode, body: string(data)}
	_ = json.Unmarshal(data, &res.raw)
	if resp.StatusCode == http.StatusOK {
		_ = json.Unmarshal(data, &res.state)
	}
	return res
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// ---------------------------------------------------------------------------
// Settings persistence
// ---------------------------------------------------------------------------

func TestLoadSettingsDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	got, err := LoadSettings(dir)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	want := DefaultSettings()
	if got != want {
		t.Errorf("LoadSettings = %+v, want %+v", got, want)
	}
	if got.Mode != "doh" || got.DoHURL != core.DefaultDoHURL || got.SplitSize != 2 || got.ProxyPort != 8080 || got.WelcomeCompleted {
		t.Errorf("unexpected defaults: %+v", got)
	}
}

func TestSaveAndLoadSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Settings{
		Mode:             "split",
		DoHURL:           "https://dns.google/dns-query",
		SplitSize:        9,
		ProxyPort:        18080,
		WelcomeCompleted: true,
	}
	if err := SaveSettings(dir, want); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	// Settings must live inside the given config directory, as config.json.
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Fatalf("config.json not written in config dir: %v", err)
	}
	got, err := LoadSettings(dir)
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	want.Schema = configSchema
	if got != want {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

func TestLoadSettingsRepairsCorruptValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSettings(dir)
	if err == nil {
		t.Error("expected an error for corrupt JSON")
	}
	if got != DefaultSettings() {
		t.Errorf("corrupt file should fall back to defaults, got %+v", got)
	}

	outOfRange := `{"mode":"bogus","doh_url":"ftp://bad","split_size":999,"proxy_port":99999,"welcome_completed":true}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(outOfRange), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = LoadSettings(dir)
	if err == nil {
		t.Error("expected an error for out-of-range settings")
	}
	if got.Mode != "doh" || got.SplitSize != 2 || got.ProxyPort != 8080 || got.DoHURL != core.DefaultDoHURL {
		t.Errorf("out-of-range fields were not reset: %+v", got)
	}
	if !got.WelcomeCompleted {
		t.Error("welcome_completed should be preserved when other fields are reset")
	}
}

// ---------------------------------------------------------------------------
// Access control
// ---------------------------------------------------------------------------

func TestPageAndAPIRequireSessionToken(t *testing.T) {
	srv := newTestServer(t, Options{})

	pageNoToken, err := http.Get("http://" + srv.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	pageNoToken.Body.Close()
	if pageNoToken.StatusCode != http.StatusForbidden {
		t.Errorf("GET / without token = %d, want 403", pageNoToken.StatusCode)
	}

	page, err := http.Get("http://" + srv.Addr() + "/?token=" + srv.Token())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(page.Body)
	page.Body.Close()
	if page.StatusCode != http.StatusOK {
		t.Fatalf("GET / with token = %d, want 200", page.StatusCode)
	}
	if !strings.Contains(string(body), "Welcome to Net. MODE") {
		t.Error("index.html does not contain the welcome title")
	}
	if csp := page.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("missing Content-Security-Policy, got %q", csp)
	}

	if res := callAPI(t, srv, http.MethodGet, "/api/state", nil, ""); res.status != http.StatusForbidden {
		t.Errorf("GET /api/state without token = %d, want 403", res.status)
	}
	if res := callAPI(t, srv, http.MethodGet, "/api/state", nil, "wrong-token"); res.status != http.StatusForbidden {
		t.Errorf("GET /api/state with wrong token = %d, want 403", res.status)
	}
	if res := callAPI(t, srv, http.MethodGet, "/api/state", nil, srv.Token()); res.status != http.StatusOK {
		t.Errorf("GET /api/state with token = %d, want 200", res.status)
	}
	// Query parameter token is accepted as well (used by the app URL).
	if res := callAPI(t, srv, http.MethodGet, "/api/state?token="+srv.Token(), nil, ""); res.status != http.StatusOK {
		t.Errorf("GET /api/state?token= = %d, want 200", res.status)
	}
}

func TestTokenIsRandomPerSession(t *testing.T) {
	a, err := NewServer(Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewServer(Options{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Token()) < 32 {
		t.Errorf("token too short: %d chars", len(a.Token()))
	}
	if a.Token() == b.Token() {
		t.Error("two sessions produced the same token")
	}
}

func TestCrossOriginAndHostChecks(t *testing.T) {
	srv := newTestServer(t, Options{})

	req, _ := http.NewRequest(http.MethodPost, "http://"+srv.Addr()+"/api/welcome/done", nil)
	req.Header.Set(TokenHeader, srv.Token())
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin POST = %d, want 403", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, "http://"+srv.Addr()+"/api/welcome/done", nil)
	req.Header.Set(TokenHeader, srv.Token())
	req.Header.Set("Origin", "http://"+srv.Addr())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("same-origin POST = %d, want 200", resp.StatusCode)
	}

	// DNS rebinding style request: a foreign Host header is rejected.
	req, _ = http.NewRequest(http.MethodGet, "http://"+srv.Addr()+"/api/state", nil)
	req.Host = "attacker.example"
	req.Header.Set(TokenHeader, srv.Token())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign Host = %d, want 403", resp.StatusCode)
	}
}

func TestAssetsServedAndTraversalBlocked(t *testing.T) {
	srv := newTestServer(t, Options{})
	cases := []struct {
		path string
		want int
		ct   string
	}{
		{"/assets/styles.css", http.StatusOK, "text/css"},
		{"/assets/app.js", http.StatusOK, "text/javascript"},
		{"/assets/logo-mark.png", http.StatusOK, "image/png"},
		{"/assets/welcome-illustration.png", http.StatusOK, "image/png"},
		{"/assets/favicon-64.png", http.StatusOK, "image/png"},
		{"/assets/fonts/inter-latin.woff2", http.StatusOK, "font/woff2"},
		{"/assets/../index.html", http.StatusNotFound, ""},
		{"/assets/missing.png", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		resp, err := http.Get("http://" + srv.Addr() + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("GET %s = %d, want %d", tc.path, resp.StatusCode, tc.want)
		}
		if tc.ct != "" && !strings.HasPrefix(resp.Header.Get("Content-Type"), tc.ct) {
			t.Errorf("GET %s Content-Type = %q, want prefix %q", tc.path, resp.Header.Get("Content-Type"), tc.ct)
		}
	}
}

// ---------------------------------------------------------------------------
// Welcome flow
// ---------------------------------------------------------------------------

func TestWelcomeFlowPersistsToConfigDir(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, Options{ConfigDir: dir})

	if st := callAPI(t, srv, http.MethodGet, "/api/state", nil, srv.Token()).state; st.WelcomeCompleted {
		t.Fatal("welcome_completed should start false on a fresh install")
	}
	if _, err := os.Stat(ConfigPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config.json should not exist before first save, stat err = %v", err)
	}

	done := callAPI(t, srv, http.MethodPost, "/api/welcome/done", nil, srv.Token())
	if done.status != http.StatusOK || !done.state.WelcomeCompleted {
		t.Fatalf("welcome/done = %d %+v", done.status, done.state)
	}
	loaded, err := LoadSettings(dir)
	if err != nil || !loaded.WelcomeCompleted {
		t.Fatalf("welcome flag not persisted: %+v err=%v", loaded, err)
	}

	// A brand-new server on the same config dir remembers the choice.
	srv2 := newTestServer(t, Options{ConfigDir: dir})
	if st := callAPI(t, srv2, http.MethodGet, "/api/state", nil, srv2.Token()).state; !st.WelcomeCompleted {
		t.Error("new server did not remember welcome_completed")
	}

	reset := callAPI(t, srv2, http.MethodPost, "/api/welcome/reset", nil, srv2.Token())
	if reset.status != http.StatusOK || reset.state.WelcomeCompleted {
		t.Fatalf("welcome/reset = %d %+v", reset.status, reset.state)
	}
	loaded, _ = LoadSettings(dir)
	if loaded.WelcomeCompleted {
		t.Error("welcome reset was not persisted")
	}
}

// ---------------------------------------------------------------------------
// Mode and settings
// ---------------------------------------------------------------------------

func TestModeEndpointValidatesAndPersists(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, Options{ConfigDir: dir})

	if res := callAPI(t, srv, http.MethodPost, "/api/mode", map[string]string{"mode": "vpn"}, srv.Token()); res.status != http.StatusBadRequest {
		t.Errorf("invalid mode = %d, want 400", res.status)
	}
	if res := callAPI(t, srv, http.MethodPost, "/api/mode", map[string]string{"mode": "bogus"}, srv.Token()); res.status != http.StatusBadRequest {
		t.Errorf("bogus mode = %d, want 400", res.status)
	}
	res := callAPI(t, srv, http.MethodPost, "/api/mode", map[string]string{"mode": "ech"}, srv.Token())
	if res.status != http.StatusOK {
		t.Fatalf("mode ech = %d %s", res.status, res.body)
	}
	if res.state.Mode != "ech" {
		t.Errorf("state.Mode = %q, want ech", res.state.Mode)
	}
	loaded, err := LoadSettings(dir)
	if err != nil || loaded.Mode != "ech" {
		t.Errorf("mode not persisted: %+v err=%v", loaded, err)
	}
}

func TestSettingsValidation(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, Options{ConfigDir: dir})

	badCases := []struct {
		name string
		body map[string]any
	}{
		{"port zero", map[string]any{"proxy_port": 0}},
		{"port too high", map[string]any{"proxy_port": 70000}},
		{"split too low", map[string]any{"split_size": 1}},
		{"split too high", map[string]any{"split_size": 65}},
		{"bad scheme", map[string]any{"doh_url": "ftp://dns.example/dns-query"}},
		{"missing host", map[string]any{"doh_url": "https://"}},
		{"unknown field", map[string]any{"proxy_port": 8080, "evil": true}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			res := callAPI(t, srv, http.MethodPost, "/api/settings", tc.body, srv.Token())
			if res.status != http.StatusBadRequest {
				t.Errorf("status = %d, want 400 (body %s)", res.status, res.body)
			}
		})
	}

	port := freePort(t)
	good := map[string]any{"doh_url": "https://dns.google/dns-query", "split_size": 12, "proxy_port": port}
	res := callAPI(t, srv, http.MethodPost, "/api/settings", good, srv.Token())
	if res.status != http.StatusOK {
		t.Fatalf("valid settings = %d %s", res.status, res.body)
	}
	if res.state.Settings.DoHURL != "https://dns.google/dns-query" || res.state.Settings.SplitSize != 12 || res.state.Settings.ProxyPort != port {
		t.Errorf("state settings = %+v", res.state.Settings)
	}
	if res.state.ListenAddr != fmt.Sprintf("127.0.0.1:%d", port) {
		t.Errorf("listen_addr = %q", res.state.ListenAddr)
	}
	loaded, err := LoadSettings(dir)
	if err != nil || loaded.SplitSize != 12 || loaded.ProxyPort != port || loaded.DoHURL != "https://dns.google/dns-query" {
		t.Errorf("settings not persisted: %+v err=%v", loaded, err)
	}
}

// ---------------------------------------------------------------------------
// Real proxy lifecycle
// ---------------------------------------------------------------------------

func TestConnectRunsRealProxyAndDisconnectStopsIt(t *testing.T) {
	port := freePort(t)
	srv := newTestServer(t, Options{ConfigDir: t.TempDir()})
	if res := callAPI(t, srv, http.MethodPost, "/api/settings", map[string]any{"proxy_port": port}, srv.Token()); res.status != http.StatusOK {
		t.Fatalf("settings: %d %s", res.status, res.body)
	}

	state := callAPI(t, srv, http.MethodGet, "/api/state", nil, srv.Token()).state
	if state.Connected {
		t.Fatal("should start disconnected")
	}
	if state.ProxyURL != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Errorf("proxy_url = %q", state.ProxyURL)
	}

	conn := callAPI(t, srv, http.MethodPost, "/api/connect", nil, srv.Token())
	if conn.status != http.StatusOK || !conn.state.Connected {
		t.Fatalf("connect = %d %+v", conn.status, conn.state)
	}
	if conn.state.ListenAddr != fmt.Sprintf("127.0.0.1:%d", port) {
		t.Errorf("listen_addr = %q, want 127.0.0.1:%d", conn.state.ListenAddr, port)
	}
	if conn.state.ProxyURL != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Errorf("proxy_url = %q", conn.state.ProxyURL)
	}

	// The proxy is really listening: a plain HTTP request is rejected by
	// core.Proxy with its explanatory 405.
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	_, _ = fmt.Fprintf(c, "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n")
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatalf("read proxy response: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	c.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("proxy status = %d, want 405", resp.StatusCode)
	}
	if !strings.Contains(string(body), "NetMode is an HTTP CONNECT proxy") {
		t.Errorf("proxy body = %q", string(body))
	}

	// Connecting again while connected is idempotent.
	if again := callAPI(t, srv, http.MethodPost, "/api/connect", nil, srv.Token()); again.status != http.StatusOK || !again.state.Connected {
		t.Errorf("second connect = %d %+v", again.status, again.state)
	}

	disc := callAPI(t, srv, http.MethodPost, "/api/disconnect", nil, srv.Token())
	if disc.status != http.StatusOK || disc.state.Connected {
		t.Fatalf("disconnect = %d %+v", disc.status, disc.state)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 150*time.Millisecond)
		if err != nil {
			break // listener is gone
		}
		c.Close()
		if time.Now().After(deadline) {
			t.Fatal("proxy port still accepting connections after disconnect")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestConnectReportsPortConflict(t *testing.T) {
	// Occupy a port, then ask the GUI to listen on it.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port

	srv := newTestServer(t, Options{ConfigDir: t.TempDir()})
	if res := callAPI(t, srv, http.MethodPost, "/api/settings", map[string]any{"proxy_port": port}, srv.Token()); res.status != http.StatusOK {
		t.Fatalf("settings: %d %s", res.status, res.body)
	}
	res := callAPI(t, srv, http.MethodPost, "/api/connect", nil, srv.Token())
	if res.status != http.StatusConflict {
		t.Fatalf("connect on busy port = %d, want 409 (%s)", res.status, res.body)
	}
	if msg, _ := res.raw["error"].(string); !strings.Contains(msg, "proxy port") {
		t.Errorf("error message = %q, want a hint about the proxy port", msg)
	}
	st := callAPI(t, srv, http.MethodGet, "/api/state", nil, srv.Token()).state
	if st.Connected || st.LastError == "" {
		t.Errorf("state after failed connect = connected:%v last_error:%q", st.Connected, st.LastError)
	}
}

func TestModeAndSettingsRestartRunningProxy(t *testing.T) {
	port := freePort(t)
	srv := newTestServer(t, Options{ConfigDir: t.TempDir()})
	if res := callAPI(t, srv, http.MethodPost, "/api/settings", map[string]any{"proxy_port": port}, srv.Token()); res.status != http.StatusOK {
		t.Fatalf("settings: %d", res.status)
	}
	if res := callAPI(t, srv, http.MethodPost, "/api/connect", nil, srv.Token()); res.status != http.StatusOK {
		t.Fatalf("connect: %d", res.status)
	}

	res := callAPI(t, srv, http.MethodPost, "/api/mode", map[string]string{"mode": "split"}, srv.Token())
	if res.status != http.StatusOK || !res.state.Connected || res.state.Mode != "split" {
		t.Fatalf("mode change while connected: %d %+v", res.status, res.state)
	}
	if res.state.LastError != "" {
		t.Errorf("last_error = %q", res.state.LastError)
	}

	newPort := freePort(t)
	res = callAPI(t, srv, http.MethodPost, "/api/settings", map[string]any{"proxy_port": newPort}, srv.Token())
	if res.status != http.StatusOK || !res.state.Connected {
		t.Fatalf("settings change while connected: %d %+v", res.status, res.state)
	}
	if res.state.ListenAddr != fmt.Sprintf("127.0.0.1:%d", newPort) {
		t.Errorf("listen_addr after port change = %q, want 127.0.0.1:%d", res.state.ListenAddr, newPort)
	}
	c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", newPort), time.Second)
	if err != nil {
		t.Fatalf("new port not listening: %v", err)
	}
	c.Close()
	callAPI(t, srv, http.MethodPost, "/api/disconnect", nil, srv.Token())
}

// ---------------------------------------------------------------------------
// Updates
// ---------------------------------------------------------------------------

func TestCheckUpdateStates(t *testing.T) {
	cases := []struct {
		name       string
		info       core.UpdateInfo
		err        error
		wantStatus string
		wantURL    string
		wantLatest string
	}{
		{
			name:       "available",
			info:       core.UpdateInfo{LatestVersion: "v0.3.0", ReleaseURL: "https://github.com/anormal-kim/NetMode/releases/tag/v0.3.0", UpdateAvailable: true},
			wantStatus: "available",
			wantURL:    "https://github.com/anormal-kim/NetMode/releases/tag/v0.3.0",
			wantLatest: "v0.3.0",
		},
		{
			name:       "available with foreign url is sanitized",
			info:       core.UpdateInfo{LatestVersion: "v0.3.0", ReleaseURL: "https://evil.example/download.exe", UpdateAvailable: true},
			wantStatus: "available",
			wantURL:    core.DefaultReleasesURL,
			wantLatest: "v0.3.0",
		},
		{
			name:       "up to date",
			info:       core.UpdateInfo{LatestVersion: "v0.2.0", UpdateAvailable: false},
			wantStatus: "uptodate",
			wantLatest: "v0.2.0",
		},
		{
			name:       "no release yet",
			err:        core.ErrNoRelease,
			wantStatus: "none",
		},
		{
			name:       "network error",
			err:        errors.New("timeout"),
			wantStatus: "error",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, Options{
				UpdateCheck: func(ctx context.Context, current string) (core.UpdateInfo, error) {
					return tc.info, tc.err
				},
			})
			res := callAPI(t, srv, http.MethodPost, "/api/check-update", nil, srv.Token())
			if res.status != http.StatusOK {
				t.Fatalf("check-update = %d", res.status)
			}
			u := res.state.Update
			if u.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", u.Status, tc.wantStatus)
			}
			if u.URL != tc.wantURL {
				t.Errorf("url = %q, want %q", u.URL, tc.wantURL)
			}
			if u.Latest != tc.wantLatest {
				t.Errorf("latest = %q, want %q", u.Latest, tc.wantLatest)
			}
			if u.Current != core.Version {
				t.Errorf("current = %q, want %q", u.Current, core.Version)
			}
			if tc.wantStatus == "available" && u.Message == "" {
				t.Error("available update should carry a message for the modal")
			}
		})
	}
}

func TestCheckUpdateInBackgroundUpdatesState(t *testing.T) {
	srv := newTestServer(t, Options{
		UpdateCheck: func(ctx context.Context, current string) (core.UpdateInfo, error) {
			return core.UpdateInfo{LatestVersion: "v0.9.0", ReleaseURL: "https://github.com/anormal-kim/NetMode/releases/tag/v0.9.0", UpdateAvailable: true}, nil
		},
	})
	srv.CheckUpdateInBackground(context.Background())
	st := callAPI(t, srv, http.MethodGet, "/api/state", nil, srv.Token()).state
	if st.Update.Status != "available" || st.Update.Latest != "v0.9.0" {
		t.Errorf("update state = %+v", st.Update)
	}
}

// ---------------------------------------------------------------------------
// Heartbeats / window lifecycle
// ---------------------------------------------------------------------------

func TestPingAndByeSignals(t *testing.T) {
	srv := newTestServer(t, Options{})
	if srv.HeartbeatExpired(time.Second) {
		t.Error("no heartbeat yet: HeartbeatExpired must be false")
	}
	for i := 0; i < 3; i++ {
		res := callAPI(t, srv, http.MethodPost, "/api/ping", nil, srv.Token())
		if res.status != http.StatusNoContent {
			t.Fatalf("ping = %d, want 204", res.status)
		}
	}
	if srv.PingCount() != 3 {
		t.Errorf("PingCount = %d, want 3", srv.PingCount())
	}
	if srv.HeartbeatExpired(time.Minute) {
		t.Error("fresh heartbeat should not be expired")
	}
	time.Sleep(15 * time.Millisecond)
	if !srv.HeartbeatExpired(10 * time.Millisecond) {
		t.Error("stale heartbeat should be expired")
	}
	if res := callAPI(t, srv, http.MethodPost, "/api/bye", nil, srv.Token()); res.status != http.StatusNoContent {
		t.Fatalf("bye = %d, want 204", res.status)
	}
	select {
	case <-srv.ByeRequests():
	case <-time.After(time.Second):
		t.Fatal("bye was not signaled")
	}
	if res := callAPI(t, srv, http.MethodPost, "/api/bye", nil, ""); res.status != http.StatusForbidden {
		t.Errorf("bye without token = %d, want 403", res.status)
	}
}

// ---------------------------------------------------------------------------
// Embedded frontend guarantees
// ---------------------------------------------------------------------------

func TestEmbeddedWebAssetsArePresentAndEnglishOnly(t *testing.T) {
	required := []string{
		"web/index.html",
		"web/assets/styles.css",
		"web/assets/app.js",
		"web/assets/logo-mark.png",
		"web/assets/welcome-illustration.png",
		"web/assets/favicon-64.png",
		"web/assets/fonts/inter-latin.woff2",
		"web/assets/fonts/Inter-OFL-LICENSE.txt",
	}
	for _, name := range required {
		if _, err := fs.Stat(webFS, name); err != nil {
			t.Errorf("embedded asset missing: %s (%v)", name, err)
		}
	}

	// The UI text must be 100% English: no Hangul characters in any text asset.
	textExt := map[string]bool{".html": true, ".css": true, ".js": true, ".txt": true, ".svg": true}
	err := fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !textExt[filepath.Ext(p)] {
			return err
		}
		data, err := fs.ReadFile(webFS, p)
		if err != nil {
			return err
		}
		for i, r := range string(data) {
			if unicode.Is(unicode.Hangul, r) {
				t.Errorf("%s contains Hangul at byte %d: %q", p, i, r)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk embedded web assets: %v", err)
	}

	// index.html must reference the assets the server actually embeds.
	index, err := fs.ReadFile(webFS, "web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/assets/styles.css", "/assets/app.js", "/assets/logo-mark.png", "/assets/welcome-illustration.png", "/assets/favicon-64.png"} {
		if !strings.Contains(string(index), want) {
			t.Errorf("index.html does not reference %s", want)
		}
	}
}
