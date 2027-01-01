package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

// netSendDaemonOptions configures the always-on local NetSend + breach-watch
// service that the Windows and Linux desktop apps launch at start-up.
type netSendDaemonOptions struct {
	DeviceName       string
	OS               string
	DataDir          string
	DownloadDir      string
	ListenPort       int
	DiscoveryPort    int
	DisableDiscovery bool
}

const netSendDaemonTokenHeader = "X-NetMode-Token"

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "netmode")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "netmode")
	}
	return filepath.Join(os.TempDir(), "netmode")
}

func defaultNetSendDownloadDir() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, "Downloads", "NetSend")
	}
	return filepath.Join(os.TempDir(), "NetSend")
}

func defaultDeviceName() string {
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		return host
	}
	return "NetMode device"
}

// runNetSendDaemon runs the loopback HTTP control endpoint plus the NetSend
// listener/discovery and the daily breach-watch ticker until the process is
// asked to stop. Everything is local to this machine; only the NetSend
// transfer port (53319) and UDP discovery port (53318) face the network, and
// the breach watch sends only a SHA-256 hash to LeakCheck when enabled.
func runNetSendDaemon(stdout, stderr io.Writer, opts netSendDaemonOptions) int {
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	downloadDir := strings.TrimSpace(opts.DownloadDir)
	if downloadDir == "" {
		downloadDir = defaultNetSendDownloadDir()
	}
	osName := strings.TrimSpace(opts.OS)
	if osName == "" {
		osName = runtime.GOOS
	}
	deviceName := strings.TrimSpace(opts.DeviceName)
	if deviceName == "" {
		deviceName = defaultDeviceName()
	}
	if opts.ListenPort == 0 {
		opts.ListenPort = core.NetSendDefaultPort
	}
	if opts.DiscoveryPort == 0 {
		opts.DiscoveryPort = core.NetSendDiscoveryPort
	}

	service := core.NewNetSendService(core.NetSendConfig{
		DeviceName:       deviceName,
		OS:               osName,
		Version:          strings.TrimPrefix(core.Version, "v"),
		DownloadDir:      downloadDir,
		ListenPort:       opts.ListenPort,
		DiscoveryPort:    opts.DiscoveryPort,
		DisableDiscovery: opts.DisableDiscovery,
	})
	if err := service.Start(); err != nil {
		fmt.Fprintf(stderr, "[NetMode] NetSend error: %v\n", err)
		return 1
	}
	defer service.Close()

	breach := core.NewBreachWatch(dataDir)

	state := &netSendDaemonState{service: service, breach: breach, token: randomDaemonToken()}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] NetSend control error: %v\n", err)
		return 1
	}
	port := 0
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		port = addr.Port
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := http.NewServeMux()
	state.registerRoutes(mux)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	go func() { _ = srv.Serve(ln) }()

	// Daily breach watch: run once shortly after start-up (no-op unless
	// enabled and 24 hours have elapsed) and then check every five minutes.
	go func() {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		checkCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		_ = breach.CheckIfDue(checkCtx)
		cancel()
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
				_ = breach.CheckIfDue(checkCtx)
				cancel()
			}
		}
	}()

	payload, err := json.Marshal(struct {
		Port    int    `json:"port"`
		Token   string `json:"token"`
		Service string `json:"service"`
	}{Port: port, Token: state.token, Service: "netsend"})
	if err == nil {
		_, _ = io.WriteString(stdout, "[NetMode] CONTROL "+string(payload)+"\n")
	}
	<-ctx.Done()
	service.Close()
	return 0
}

type netSendDaemonState struct {
	service *core.NetSendService
	breach  *core.BreachWatch
	token   string
}

func randomDaemonToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}

func (s *netSendDaemonState) registerRoutes(mux *http.ServeMux) {
	writeJSON := func(w http.ResponseWriter, value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get(netSendDaemonTokenHeader) != s.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
		return true
	}
	okResult := func(err error) map[string]any {
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		return map[string]any{"ok": true}
	}
	readBody := func(r *http.Request, limit int64) ([]byte, bool) {
		body, err := io.ReadAll(io.LimitReader(r.Body, limit))
		return body, err == nil
	}

	mux.HandleFunc("/netsend/status", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		writeJSON(w, s.service.Status())
	})
	mux.HandleFunc("/netsend/send", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Target string `json:"target"`
			Path   string `json:"path"`
		}
		body, ok := readBody(r, 64*1024)
		if !ok || json.Unmarshal(body, &req) != nil {
			writeJSON(w, okResult(errString("invalid request")))
			return
		}
		writeJSON(w, okResult(s.service.Send(req.Target, req.Path)))
	})
	mux.HandleFunc("/netsend/send-text", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Target string `json:"target"`
			Text   string `json:"text"`
		}
		// Allow slightly more than 64 KiB so an oversized text gets a clear
		// validation error instead of a truncated one.
		body, ok := readBody(r, 256*1024)
		if !ok || json.Unmarshal(body, &req) != nil {
			writeJSON(w, okResult(errString("invalid request")))
			return
		}
		writeJSON(w, okResult(s.service.SendText(req.Target, req.Text)))
	})
	mux.HandleFunc("/netsend/respond", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Accept bool `json:"accept"`
		}
		body, ok := readBody(r, 4096)
		if !ok || json.Unmarshal(body, &req) != nil {
			writeJSON(w, okResult(errString("invalid request")))
			return
		}
		writeJSON(w, okResult(s.service.Respond(req.Accept)))
	})
	mux.HandleFunc("/netsend/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.service.Cancel()
		writeJSON(w, okResult(nil))
	})
	mux.HandleFunc("/netsend/refresh", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.service.Refresh()
		writeJSON(w, okResult(nil))
	})
	mux.HandleFunc("/netsend/clear", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.service.ClearFinished()
		writeJSON(w, okResult(nil))
	})

	mux.HandleFunc("/breach-watch/status", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		writeJSON(w, s.breach.Status())
	})
	mux.HandleFunc("/breach-watch/register", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Email   string `json:"email"`
			Enabled *bool  `json:"enabled"`
		}
		body, ok := readBody(r, 4096)
		if !ok || json.Unmarshal(body, &req) != nil {
			writeJSON(w, map[string]any{"ok": false, "error": "invalid request"})
			return
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		status, err := s.breach.Register(req.Email, enabled)
		if err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, status)
	})
	mux.HandleFunc("/breach-watch/enabled", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Enabled bool `json:"enabled"`
		}
		body, ok := readBody(r, 4096)
		if !ok || json.Unmarshal(body, &req) != nil {
			writeJSON(w, map[string]any{"ok": false, "error": "invalid request"})
			return
		}
		if err := s.breach.SetEnabled(req.Enabled); err != nil {
			writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, s.breach.Status())
	})
	mux.HandleFunc("/breach-watch/remove", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.breach.Remove()
		writeJSON(w, s.breach.Status())
	})
	mux.HandleFunc("/breach-watch/check", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		writeJSON(w, s.breach.CheckIfDue(ctx))
	})
	mux.HandleFunc("/breach-watch/ack", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.breach.AcknowledgeAlert()
		writeJSON(w, s.breach.Status())
	})
}

type errString string

func (e errString) Error() string { return string(e) }
