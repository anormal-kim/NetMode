package gui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

// TokenHeader is the HTTP header the desktop page uses to send the per-session
// API token. The token is also accepted as the "token" query parameter.
const TokenHeader = "X-NetMode-Token"

const (
	maxRequestBody = 1 << 20
	pingInterval   = 2 * time.Second
)

// UpdateState is the last known result of the GitHub release check.
type UpdateState struct {
	Status  string `json:"status"` // idle | checking | available | uptodate | none | error
	Latest  string `json:"latest,omitempty"`
	URL     string `json:"url,omitempty"`
	Current string `json:"current"`
	Message string `json:"message,omitempty"`
}

// State is the complete snapshot returned by GET /api/state and by every
// mutating endpoint.
type State struct {
	Version          string      `json:"version"`
	Mode             string      `json:"mode"`
	Connected        bool        `json:"connected"`
	ListenAddr       string      `json:"listen_addr"`
	ProxyURL         string      `json:"proxy_url"`
	WelcomeCompleted bool        `json:"welcome_completed"`
	Settings         Settings    `json:"settings"`
	Update           UpdateState `json:"update"`
	LastError        string      `json:"last_error,omitempty"`
	ReleasesURL      string      `json:"releases_url"`
	RepoURL          string      `json:"repo_url"`
}

// Options configures a Server. Zero values select production defaults.
type Options struct {
	// ConfigDir holds config.json. Defaults to <os.UserConfigDir>/NetMode.
	ConfigDir string
	// Token overrides the random per-session API token (used by tests).
	Token string
	// UpdateCheck overrides the GitHub release check (used by tests).
	UpdateCheck func(ctx context.Context, currentVersion string) (core.UpdateInfo, error)
	// Logger receives warnings. Defaults to discarding output.
	Logger *log.Logger
}

// Server is the loopback-only HTTP + JSON API server behind the desktop UI.
type Server struct {
	configDir   string
	token       string
	updateCheck func(ctx context.Context, currentVersion string) (core.UpdateInfo, error)
	logger      *log.Logger

	mu         sync.Mutex
	settings   Settings
	connected  bool
	listenAddr string
	lastError  string
	update     UpdateState

	proxyCancel context.CancelFunc
	proxyDone   chan struct{}

	lastPing time.Time
	sawPing  bool
	pings    int
	byeCh    chan struct{}

	addr    string
	ln      net.Listener
	httpSrv *http.Server
}

// NewServer loads the user's persisted settings and prepares the API server.
func NewServer(opts Options) (*Server, error) {
	dir := opts.ConfigDir
	if dir == "" {
		d, err := DefaultConfigDir()
		if err != nil || d == "" {
			d = filepath.Join(os.TempDir(), "NetMode")
		}
		dir = d
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	settings, err := LoadSettings(dir)
	if err != nil {
		logger.Printf("[gui] %v (using defaults)", err)
	}
	token := opts.Token
	if token == "" {
		token, err = newToken()
		if err != nil {
			return nil, err
		}
	}
	check := opts.UpdateCheck
	if check == nil {
		check = core.CheckForUpdate
	}
	return &Server{
		configDir:   dir,
		token:       token,
		updateCheck: check,
		logger:      logger,
		settings:    settings,
		listenAddr:  fmt.Sprintf("127.0.0.1:%d", settings.ProxyPort),
		update:      UpdateState{Status: "idle", Current: core.Version},
		byeCh:       make(chan struct{}, 4),
	}, nil
}

func newToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Token returns the per-session API token.
func (s *Server) Token() string { return s.token }

// ConfigDir returns the directory that holds config.json and the startup log.
func (s *Server) ConfigDir() string { return s.configDir }

// Addr returns the loopback address the server is listening on, or "" before
// Listen is called.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// Listen binds the API server to 127.0.0.1 on a random free port and starts
// serving in the background.
func (s *Server) Listen() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return s.addr, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listen on loopback: %w", err)
	}
	s.ln = ln
	s.addr = ln.Addr().String()
	s.httpSrv = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = s.httpSrv.Serve(ln) }()
	return s.addr, nil
}

// Close shuts down the HTTP server and stops the proxy if it is running.
func (s *Server) Close() error {
	s.mu.Lock()
	srv := s.httpSrv
	s.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnectLocked()
	return nil
}

// HeartbeatExpired reports whether the page sent at least one heartbeat and
// then stopped for longer than timeout (for example because the window was
// closed).
func (s *Server) HeartbeatExpired(timeout time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sawPing {
		return false
	}
	return time.Since(s.lastPing) > timeout
}

// PingCount returns how many heartbeats the page has sent so far.
func (s *Server) PingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pings
}

// ByeRequests is signaled when the page reports that its window is closing
// (a pagehide beacon). A reload produces a bye followed by fresh pings, which
// lets the desktop loop tell a reload apart from a real close.
func (s *Server) ByeRequests() <-chan struct{} { return s.byeCh }

// CheckUpdateInBackground runs the GitHub release check and stores its result
// so the in-app modal can show it.
func (s *Server) CheckUpdateInBackground(ctx context.Context) {
	s.mu.Lock()
	s.update = UpdateState{Status: "checking", Current: core.Version}
	s.mu.Unlock()

	info, err := s.updateCheck(ctx, core.Version)

	s.mu.Lock()
	s.update = updateStateFromResult(info, err)
	s.mu.Unlock()
}

func updateStateFromResult(info core.UpdateInfo, err error) UpdateState {
	u := UpdateState{Current: core.Version}
	switch {
	case err == nil && info.UpdateAvailable:
		u.Status = "available"
		u.Latest = info.LatestVersion
		u.URL = core.DefaultReleasesURL
		if core.IsAllowedReleaseURL(info.ReleaseURL) {
			u.URL = info.ReleaseURL
		}
		u.Message = fmt.Sprintf("Version %s is available.", info.LatestVersion)
	case err == nil:
		u.Status = "uptodate"
		u.Latest = info.LatestVersion
		if u.Latest == "" {
			u.Latest = core.Version
		}
		u.Message = "You are running the latest version."
	case errors.Is(err, core.ErrNoRelease):
		u.Status = "none"
		u.Message = "No published release yet."
	default:
		u.Status = "error"
		u.Message = "Could not check for updates. Check your connection and try again."
	}
	return u
}

// routes builds the HTTP handler tree. The API and the page itself are gated
// by the per-session token; static assets are public brand files.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /assets/{file...}", s.handleAsset)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/assets/favicon-64.png", http.StatusTemporaryRedirect)
	})

	mux.HandleFunc("GET /api/state", s.protect(s.handleState))
	mux.HandleFunc("POST /api/welcome/done", s.protect(s.handleWelcomeDone))
	mux.HandleFunc("POST /api/welcome/reset", s.protect(s.handleWelcomeReset))
	mux.HandleFunc("POST /api/connect", s.protect(s.handleConnect))
	mux.HandleFunc("POST /api/disconnect", s.protect(s.handleDisconnect))
	mux.HandleFunc("POST /api/mode", s.protect(s.handleMode))
	mux.HandleFunc("POST /api/settings", s.protect(s.handleSettings))
	mux.HandleFunc("POST /api/check-update", s.protect(s.handleCheckUpdate))
	mux.HandleFunc("POST /api/ping", s.protect(s.handlePing))
	mux.HandleFunc("POST /api/bye", s.protect(s.handleBye))

	return mux
}

// ---------------------------------------------------------------------------
// Access control
// ---------------------------------------------------------------------------

func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		addr := s.addr
		s.mu.Unlock()

		if !hostAllowed(r.Host, addr) {
			writeJSONError(w, http.StatusForbidden, "requests must target the loopback address")
			return
		}
		if !s.tokenValid(r) {
			writeJSONError(w, http.StatusForbidden, "missing or invalid session token")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && !originAllowed(origin, addr) {
				writeJSONError(w, http.StatusForbidden, "cross-origin requests are not allowed")
				return
			}
		}
		next(w, r)
	}
}

func hostAllowed(host, addr string) bool {
	if addr == "" {
		return true
	}
	if host == addr {
		return true
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return host == "localhost:"+port
}

func originAllowed(origin, addr string) bool {
	if origin == "http://"+addr {
		return true
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return origin == "http://localhost:"+port
}

func (s *Server) tokenValid(r *http.Request) bool {
	got := r.Header.Get(TokenHeader)
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

// ---------------------------------------------------------------------------
// Static page and assets
// ---------------------------------------------------------------------------

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !s.tokenValid(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "Invalid NetMode session token. Open the app window again from NetMode.\n")
		return
	}
	page, err := fs.ReadFile(webFS, "web/index.html")
	if err != nil {
		http.Error(w, "index.html is missing from this build", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	_, _ = w.Write(page)
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	clean := path.Clean("/" + name)
	if clean == "/" || strings.Contains(clean, "..") {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(webFS, "web/assets"+clean)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ext := strings.ToLower(path.Ext(clean))
	ctype := assetContentType(ext)
	if ctype == "" {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data)
}

func assetContentType(ext string) string {
	switch ext {
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".png":
		return "image/png"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".txt":
		return "text/plain; charset=utf-8"
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return ""
}

// ---------------------------------------------------------------------------
// API handlers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid request body: %v", err)
	}
	if dec.More() {
		return errors.New("invalid request body: unexpected trailing data")
	}
	return nil
}

func (s *Server) snapshotLocked() State {
	addr := fmt.Sprintf("127.0.0.1:%d", s.settings.ProxyPort)
	if s.connected && s.listenAddr != "" {
		addr = s.listenAddr
	}
	update := s.update
	update.Current = core.Version
	return State{
		Version:          core.Version,
		Mode:             s.settings.Mode,
		Connected:        s.connected,
		ListenAddr:       addr,
		ProxyURL:         "http://" + addr,
		WelcomeCompleted: s.settings.WelcomeCompleted,
		Settings:         s.settings,
		Update:           update,
		LastError:        s.lastError,
		ReleasesURL:      core.DefaultReleasesURL,
		RepoURL:          core.DefaultRepoURL,
	}
}

func (s *Server) saveLocked() error {
	if err := SaveSettings(s.configDir, s.settings); err != nil {
		s.lastError = "Could not save settings: " + err.Error()
		return err
	}
	return nil
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	st := s.snapshotLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleWelcomeDone(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.WelcomeCompleted = true
	if err := s.saveLocked(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.lastError)
		return
	}
	s.lastError = ""
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleWelcomeReset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.WelcomeCompleted = false
	if err := s.saveLocked(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.lastError)
		return
	}
	s.lastError = ""
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.connectLocked(); err != nil {
		s.lastError = err.Error()
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	s.lastError = ""
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disconnectLocked()
	s.lastError = ""
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	mode, err := core.ParseMode(req.Mode)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings.Mode = string(mode)
	if err := s.saveLocked(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, s.lastError)
		return
	}
	s.lastError = ""
	if s.connected {
		s.disconnectLocked()
		if err := s.connectLocked(); err != nil {
			s.lastError = "Mode changed, but the proxy could not restart: " + err.Error()
		}
	}
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DoHURL    *string `json:"doh_url"`
		SplitSize *int    `json:"split_size"`
		ProxyPort *int    `json:"proxy_port"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.settings
	next := s.settings
	if req.DoHURL != nil {
		next.DoHURL = strings.TrimSpace(*req.DoHURL)
	}
	if req.SplitSize != nil {
		next.SplitSize = *req.SplitSize
	}
	if req.ProxyPort != nil {
		next.ProxyPort = *req.ProxyPort
	}
	if err := next.validate(); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.settings = next
	if err := s.saveLocked(); err != nil {
		s.settings = prev
		writeJSONError(w, http.StatusInternalServerError, s.lastError)
		return
	}
	s.lastError = ""
	if s.connected && (prev.ProxyPort != next.ProxyPort || prev.Mode != next.Mode) {
		s.disconnectLocked()
		if err := s.connectLocked(); err != nil {
			s.lastError = "Settings saved, but the proxy could not restart: " + err.Error()
		}
	}
	writeJSON(w, http.StatusOK, s.snapshotLocked())
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.update = UpdateState{Status: "checking", Current: core.Version}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	info, err := s.updateCheck(ctx, core.Version)

	s.mu.Lock()
	s.update = updateStateFromResult(info, err)
	st := s.snapshotLocked()
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.lastPing = time.Now()
	s.sawPing = true
	s.pings++
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// handleBye receives the pagehide beacon the window sends when it is closing.
func (s *Server) handleBye(w http.ResponseWriter, r *http.Request) {
	select {
	case s.byeCh <- struct{}{}:
	default:
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Proxy lifecycle
// ---------------------------------------------------------------------------

func (s *Server) connectLocked() error {
	if s.connected {
		return nil
	}
	cfg := s.settings.coreConfig()
	if err := cfg.Validate(); err != nil {
		return err
	}
	proxy, err := core.NewProxy(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("could not start the local proxy on %s (%v). Change the proxy port in the menu and try again", cfg.Listen, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = proxy.Serve(ctx, ln)
	}()
	s.connected = true
	s.listenAddr = ln.Addr().String()
	s.proxyCancel = cancel
	s.proxyDone = done
	return nil
}

func (s *Server) disconnectLocked() {
	if !s.connected {
		return
	}
	if s.proxyCancel != nil {
		s.proxyCancel()
	}
	if s.proxyDone != nil {
		select {
		case <-s.proxyDone:
		case <-time.After(5 * time.Second):
		}
	}
	s.connected = false
	s.proxyCancel = nil
	s.proxyDone = nil
	s.listenAddr = fmt.Sprintf("127.0.0.1:%d", s.settings.ProxyPort)
}
