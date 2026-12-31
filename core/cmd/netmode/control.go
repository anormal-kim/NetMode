package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

// The local control endpoint lets the desktop apps apply ad-block exceptions
// (and read the live stats) on the running engine without dropping the
// connection. It listens on 127.0.0.1 with an ephemeral port and requires the
// random per-run token printed on the CONTROL line that only the parent app
// (which reads this process's stdout) can see.
//
//	[NetMode] CONTROL {"port":41234,"token":"..."}
type controlTarget interface {
	SetAllowlist(domains []string)
	Allowlist() []string
	AddAllow(domain string) bool
	RemoveAllow(domain string) bool
	StatsSnapshot() core.StatsSnapshot
}

const controlTokenHeader = "X-NetMode-Token"

// controlRequest is the JSON body accepted by POST /allowlist.
type controlRequest struct {
	Set    []string `json:"set,omitempty"`
	Add    string   `json:"add,omitempty"`
	Remove string   `json:"remove,omitempty"`
}

type controlAllowlistResponse struct {
	OK        bool     `json:"ok"`
	Allowlist []string `json:"allowlist"`
	Changed   bool     `json:"changed,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// startControlServer binds an authenticated loopback HTTP endpoint for target
// and prints its address and token on out. It returns once the listener is
// bound (or failed) and shuts down when ctx is canceled.
func startControlServer(ctx context.Context, target controlTarget, out io.Writer) {
	token := randomControlToken()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return
	}
	port := 0
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		port = addr.Port
	}
	mux := http.NewServeMux()
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get(controlTokenHeader) != token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return false
		}
		return true
	}
	mux.HandleFunc("/allowlist", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(controlAllowlistResponse{OK: true, Allowlist: target.Allowlist()})
			return
		}
		var req controlRequest
		body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if err != nil {
			_ = json.NewEncoder(w).Encode(controlAllowlistResponse{OK: false, Allowlist: target.Allowlist(), Error: "unreadable body"})
			return
		}
		if err := json.Unmarshal(body, &req); err != nil {
			_ = json.NewEncoder(w).Encode(controlAllowlistResponse{OK: false, Allowlist: target.Allowlist(), Error: "invalid JSON"})
			return
		}
		changed := false
		if req.Set != nil {
			before := strings.Join(target.Allowlist(), ",")
			target.SetAllowlist(req.Set)
			changed = strings.Join(target.Allowlist(), ",") != before
		}
		if strings.TrimSpace(req.Add) != "" {
			changed = target.AddAllow(req.Add) || changed
		}
		if strings.TrimSpace(req.Remove) != "" {
			changed = target.RemoveAllow(req.Remove) || changed
		}
		_ = json.NewEncoder(w).Encode(controlAllowlistResponse{OK: true, Allowlist: target.Allowlist(), Changed: changed})
	})
	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(target.StatsSnapshot())
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	payload, err := json.Marshal(struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}{Port: port, Token: token})
	if err == nil {
		// Single line so the parent app can parse it like the STATUS lines.
		writeControlLine(out, payload)
	}
	go func() {
		_ = srv.Serve(ln)
	}()
}

// writeControlLine prints the machine-readable control endpoint line.
func writeControlLine(w io.Writer, payload []byte) {
	_, _ = io.WriteString(w, "[NetMode] CONTROL "+string(payload)+"\n")
}

func randomControlToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failing is practically impossible; fall back to a
		// time-derived value so the header is still unguessable enough for a
		// short-lived loopback port.
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(buf)
}
