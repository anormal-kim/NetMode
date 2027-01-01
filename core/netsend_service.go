package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// NetSendConfig configures a NetSendService.
type NetSendConfig struct {
	// DeviceName is the friendly name announced to other devices.
	DeviceName string
	// OS is "windows", "android", "linux" or "macos".
	OS string
	// Version is the app version advertised in status snapshots.
	Version string
	// InstanceID identifies this run of NetSend. Random when empty.
	InstanceID string
	// DownloadDir receives accepted files.
	DownloadDir string
	// ListenPort is the preferred TCP port (default NetSendDefaultPort,
	// 53319). When it is busy the service falls back to an ephemeral port,
	// which is announced in the discovery beacon.
	ListenPort int
	// DiscoveryPort is the UDP beacon port (default NetSendDiscoveryPort).
	DiscoveryPort int
	// DisableDiscovery turns off UDP discovery (direct IP still works).
	DisableDiscovery bool
	// DecisionTimeout is how long an offer waits for Accept/Reject before
	// the connection is closed and cleaned up (default 60s).
	DecisionTimeout time.Duration
	// Protect optionally routes NetSend sockets outside an Android VPN TUN.
	Protect func(fd int) bool
}

// NetSendOfferView is the receiver-side offer and progress snapshot.
type NetSendOfferView struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	FromName  string  `json:"fromName"`
	FromOS    string  `json:"fromOS"`
	FileName  string  `json:"fileName"`
	Size      int64   `json:"size"`
	Chars     int     `json:"chars"`
	Bytes     int64   `json:"bytes"`
	Percent   float64 `json:"percent"`
	SpeedBps  int64   `json:"speedBps"`
	PIN       string  `json:"pin"`
	State     string  `json:"state"`
	ExpiresAt int64   `json:"expiresAt"`
	Text      string  `json:"text,omitempty"`
	SafeURL   string  `json:"safeUrl,omitempty"`
	SavedPath string  `json:"savedPath,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// NetSendOutgoingView is the sender-side transfer snapshot.
type NetSendOutgoingView struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	PeerName string  `json:"peerName"`
	Target   string  `json:"target"`
	FileName string  `json:"fileName"`
	Size     int64   `json:"size"`
	Chars    int     `json:"chars"`
	Bytes    int64   `json:"bytes"`
	Percent  float64 `json:"percent"`
	SpeedBps int64   `json:"speedBps"`
	PIN      string  `json:"pin"`
	State    string  `json:"state"`
	Text     string  `json:"text,omitempty"`
	SafeURL  string  `json:"safeUrl,omitempty"`
	Error    string  `json:"error,omitempty"`
	Started  int64   `json:"startedAt"`
}

// NetSendReceivedView remembers the most recently saved incoming file.
type NetSendReceivedView struct {
	FileName string `json:"fileName"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	At       int64  `json:"at"`
}

// NetSendStatus is the complete snapshot consumed by the Windows, Android and
// Linux UIs (and the loopback control endpoint).
type NetSendStatus struct {
	OK            bool                 `json:"ok"`
	Running       bool                 `json:"running"`
	DeviceName    string               `json:"deviceName"`
	OS            string               `json:"os"`
	Version       string               `json:"version"`
	InstanceID    string               `json:"instanceId"`
	Port          int                  `json:"port"`
	DiscoveryPort int                  `json:"discoveryPort"`
	Discovery     bool                 `json:"discovery"`
	DefaultPort   int                  `json:"defaultPort"`
	TimeoutSec    int                  `json:"timeoutSec"`
	Addresses     []string             `json:"addresses"`
	DownloadDir   string               `json:"downloadDir"`
	Peers         []NetSendPeer        `json:"peers"`
	Incoming      *NetSendOfferView    `json:"incoming"`
	Outgoing      *NetSendOutgoingView `json:"outgoing"`
	LastReceived  *NetSendReceivedView `json:"lastReceived,omitempty"`
	Error         string               `json:"error,omitempty"`
}

type netSendIncoming struct {
	view    NetSendOfferView
	respond chan bool
	active  bool
}

type netSendOutgoing struct {
	view   NetSendOutgoingView
	cancel context.CancelFunc
	closer func()
	active bool

	kind     string
	filePath string
	text     string
	chars    int
}

// NetSendService owns the NetSend TCP listener, UDP discovery and the single
// active incoming/outgoing transfer shown in the UI.
type NetSendService struct {
	cfg NetSendConfig

	mu           sync.Mutex
	ln           net.Listener
	port         int
	disc         *netSendDiscovery
	discoveryErr string
	running      bool
	closed       chan struct{}
	peers        map[string]NetSendPeer
	incoming     *netSendIncoming
	outgoing     *netSendOutgoing
	lastReceived *NetSendReceivedView
	wg           sync.WaitGroup
	closeOnce    sync.Once
}

// NewNetSendService fills defaults and creates a stopped service.
func NewNetSendService(cfg NetSendConfig) *NetSendService {
	name := displayNetSendName(cfg.DeviceName)
	if strings.TrimSpace(cfg.DeviceName) == "" {
		if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
			name = displayNetSendName(host)
		}
	}
	cfg.DeviceName = name
	cfg.OS = normalizeNetSendOS(cfg.OS)
	if cfg.Version == "" {
		cfg.Version = strings.TrimPrefix(Version, "v")
	}
	if cfg.InstanceID == "" {
		cfg.InstanceID = randomNetSendID()
	}
	if cfg.ListenPort == 0 {
		cfg.ListenPort = NetSendDefaultPort
	}
	// A negative ListenPort asks for an ephemeral port (used by tests).
	if cfg.DiscoveryPort == 0 {
		cfg.DiscoveryPort = NetSendDiscoveryPort
	}
	if cfg.DecisionTimeout <= 0 {
		cfg.DecisionTimeout = NetSendDefaultTimeout
	}
	return &NetSendService{
		cfg:    cfg,
		peers:  make(map[string]NetSendPeer),
		closed: make(chan struct{}),
	}
}

func (s *NetSendService) decisionTimeout() time.Duration {
	if s.cfg.DecisionTimeout > 0 {
		return s.cfg.DecisionTimeout
	}
	return NetSendDefaultTimeout
}

func (s *NetSendService) hello() netSendHello {
	return netSendHello{Device: s.cfg.DeviceName, OS: s.cfg.OS, InstanceID: s.cfg.InstanceID}
}

func (s *NetSendService) beacon() NetSendBeacon {
	return NetSendBeacon{
		Magic:      NetSendDiscoveryMagic,
		App:        NetSendAppID,
		Protocol:   NetSendProtocolVersion,
		Device:     s.cfg.DeviceName,
		OS:         s.cfg.OS,
		InstanceID: s.cfg.InstanceID,
		Port:       s.port,
	}
}

// Start binds the TCP listener (53319 preferred, ephemeral fallback) and
// starts UDP discovery. It is safe to call once; repeated calls are no-ops.
func (s *NetSendService) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return nil
	}
	control := func(network, address string, c syscall.RawConn) error {
		if s.cfg.Protect == nil {
			return nil
		}
		var allowed bool
		if err := c.Control(func(fd uintptr) { allowed = s.cfg.Protect(int(fd)) }); err != nil {
			return err
		}
		if !allowed {
			return errProtectRejected
		}
		return nil
	}
	lc := net.ListenConfig{Control: control}
	listenPort := s.cfg.ListenPort
	if listenPort < 0 {
		listenPort = 0
	}
	ln, err := lc.Listen(context.Background(), "tcp4", fmt.Sprintf("0.0.0.0:%d", listenPort))
	if err != nil && listenPort != 0 {
		ln, err = lc.Listen(context.Background(), "tcp4", "0.0.0.0:0")
	}
	if err != nil {
		return fmt.Errorf("netsend: could not listen for transfers: %w", err)
	}
	s.ln = ln
	if addr, ok := ln.Addr().(*net.TCPAddr); ok {
		s.port = addr.Port
	}
	s.running = true
	s.closed = make(chan struct{})
	if !s.cfg.DisableDiscovery {
		disc, derr := startNetSendDiscovery(s.cfg.DiscoveryPort, s.beacon(), s.cfg.Protect, s.onDiscoveredPeer)
		if derr != nil {
			s.discoveryErr = derr.Error()
		} else {
			s.disc = disc
		}
	}
	s.wg.Add(1)
	go s.acceptLoop(ln)
	return nil
}

// Close stops listening, discovery and any active transfer.
func (s *NetSendService) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		if !s.running {
			s.mu.Unlock()
			return
		}
		s.running = false
		close(s.closed)
		ln := s.ln
		disc := s.disc
		s.disc = nil
		out := s.outgoing
		inc := s.incoming
		if out != nil {
			out.active = false
			if out.cancel != nil {
				out.cancel()
			}
			if out.closer != nil {
				out.closer()
			}
		}
		if inc != nil && inc.active {
			inc.active = false
			select {
			case inc.respond <- false:
			default:
			}
		}
		s.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		if disc != nil {
			disc.Close()
		}
		s.wg.Wait()
	})
	return nil
}

func (s *NetSendService) acceptLoop(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.closed:
				return
			default:
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleIncoming(conn)
		}()
	}
}

func (s *NetSendService) onDiscoveredPeer(peer NetSendPeer) {
	if peer.InstanceID == "" || peer.InstanceID == s.cfg.InstanceID {
		return
	}
	s.mu.Lock()
	s.peers[peer.InstanceID] = peer
	s.mu.Unlock()
}

// ---- Status ---------------------------------------------------------------

// LocalIPv4Addresses lists this device's non-loopback IPv4 addresses, private
// LAN/WireGuard addresses first, so the user can read one out to the sender.
func LocalIPv4Addresses() []string {
	addrs := []string{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return addrs
	}
	type scored struct {
		ip     string
		weight int
	}
	list := []scored{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		ifAddrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range ifAddrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsMulticast() {
				continue
			}
			weight := 2
			switch {
			case ip4[0] == 192 && ip4[1] == 168:
				weight = 0
			case ip4[0] == 10:
				weight = 1
			case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
				weight = 1
			}
			list = append(list, scored{ip: ip4.String(), weight: weight})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].weight < list[j].weight })
	seen := map[string]bool{}
	for _, item := range list {
		if seen[item.ip] {
			continue
		}
		seen[item.ip] = true
		addrs = append(addrs, item.ip)
	}
	return addrs
}

// Status returns a consistent snapshot of the service for the UI.
func (s *NetSendService) Status() NetSendStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := NetSendStatus{
		OK:            true,
		Running:       s.running,
		DeviceName:    s.cfg.DeviceName,
		OS:            s.cfg.OS,
		Version:       s.cfg.Version,
		InstanceID:    s.cfg.InstanceID,
		Port:          s.port,
		DiscoveryPort: s.cfg.DiscoveryPort,
		Discovery:     s.disc != nil,
		DefaultPort:   NetSendDefaultPort,
		TimeoutSec:    int(s.decisionTimeout() / time.Second),
		Addresses:     LocalIPv4Addresses(),
		DownloadDir:   s.cfg.DownloadDir,
		Error:         s.discoveryErr,
	}
	if status.Addresses == nil {
		status.Addresses = []string{}
	}
	now := time.Now().UnixMilli()
	peers := make([]NetSendPeer, 0, len(s.peers))
	for id, peer := range s.peers {
		if now-peer.LastSeen > 8000 {
			delete(s.peers, id)
			continue
		}
		peers = append(peers, peer)
	}
	sort.SliceStable(peers, func(i, j int) bool {
		if peers[i].Name == peers[j].Name {
			return peers[i].IP < peers[j].IP
		}
		return strings.ToLower(peers[i].Name) < strings.ToLower(peers[j].Name)
	})
	status.Peers = peers
	if s.incoming != nil {
		view := s.incoming.view
		status.Incoming = &view
	}
	if s.outgoing != nil {
		view := s.outgoing.view
		status.Outgoing = &view
	}
	if s.lastReceived != nil {
		view := *s.lastReceived
		status.LastReceived = &view
	}
	return status
}

// StatusJSON returns Status serialized as JSON (used by gomobile bindings).
func (s *NetSendService) StatusJSON() string {
	data, err := json.Marshal(s.Status())
	if err != nil {
		return `{"ok":false,"error":"status unavailable"}`
	}
	return string(data)
}

// Refresh broadcasts a discovery beacon right away ("Scan" button).
func (s *NetSendService) Refresh() {
	s.mu.Lock()
	disc := s.disc
	s.mu.Unlock()
	if disc != nil {
		disc.Broadcast()
	}
}

// ClearFinished drops finished incoming/outgoing cards.
func (s *NetSendService) ClearFinished() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.incoming != nil && !s.incoming.active {
		s.incoming = nil
	}
	if s.outgoing != nil && !s.outgoing.active {
		s.outgoing = nil
	}
}

func (s *NetSendService) setIncoming(inc *netSendIncoming, mutate func(v *NetSendOfferView)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.incoming != inc {
		return
	}
	mutate(&inc.view)
}

func (s *NetSendService) setOutgoing(out *netSendOutgoing, mutate func(v *NetSendOutgoingView)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.outgoing != out {
		return
	}
	mutate(&out.view)
}

// ---- Receiver -------------------------------------------------------------

func (s *NetSendService) handleIncoming(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(netSendHandshakeTimeout))
	hello := s.hello()
	hello.InstanceID = s.cfg.InstanceID
	fc, peer, pin, err := netSendHandshake(conn, false, hello)
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	kind, body, err := fc.ReadFrame(netSendMaxControlFrame)
	if err != nil || kind != netSendKindControl {
		return
	}
	var offer netSendOffer
	if err := json.Unmarshal(body, &offer); err != nil || offer.Type != "offer" {
		return
	}
	offerKind := offer.Kind
	if offerKind == "" {
		offerKind = NetSendKindFile
	}
	name := ""
	if offerKind == NetSendKindText {
		if offer.Size < 1 || offer.Size > NetSendMaxTextBytes || offer.Chars < 0 {
			return
		}
	} else if offerKind == NetSendKindFile {
		name, err = SanitizeNetSendFileName(offer.Name)
		if err != nil || offer.Size < 0 || offer.Size > (1<<62) {
			return
		}
	} else {
		return
	}

	timeout := s.decisionTimeout()
	inc := &netSendIncoming{
		respond: make(chan bool, 1),
		active:  true,
		view: NetSendOfferView{
			ID:        randomNetSendID(),
			Kind:      offerKind,
			FromName:  peer.Device,
			FromOS:    peer.OS,
			FileName:  name,
			Size:      offer.Size,
			Chars:     offer.Chars,
			PIN:       pin,
			State:     NetSendStateWaitingAccept,
			ExpiresAt: time.Now().Add(timeout).UnixMilli(),
		},
	}

	s.mu.Lock()
	busy := s.incoming != nil && s.incoming.active
	if !busy {
		s.incoming = inc
	}
	s.mu.Unlock()
	if busy {
		_ = sendNetSendDecision(fc, netSendDecision{Type: "decision", Accept: false, PIN: pin, Reason: "busy"})
		return
	}
	defer func() {
		s.mu.Lock()
		inc.active = false
		s.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var accept bool
	select {
	case accept = <-inc.respond:
	case <-timer.C:
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateTimeout
			v.Error = "Timed out — no answer was sent"
		})
		return
	case <-s.closed:
		s.setIncoming(inc, func(v *NetSendOfferView) { v.State = NetSendStateCancelled })
		return
	}

	if !accept {
		_ = sendNetSendDecision(fc, netSendDecision{Type: "decision", Accept: false, PIN: pin, Reason: "rejected"})
		s.setIncoming(inc, func(v *NetSendOfferView) { v.State = NetSendStateRejected })
		return
	}
	if err := sendNetSendDecision(fc, netSendDecision{Type: "decision", Accept: true, PIN: pin}); err != nil {
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateError
			v.Error = "Could not answer the sender"
		})
		return
	}
	s.setIncoming(inc, func(v *NetSendOfferView) { v.State = NetSendStateReceiving })

	if offerKind == NetSendKindText {
		s.receiveText(fc, inc, offer.Size, offer.Chars, pin)
		return
	}
	s.receiveFile(fc, inc, name, offer.Size, pin)
}

// receiveText reads the single encrypted text frame that is sent only after
// the receiver accepts. Text stays in memory (status snapshot); nothing is
// written to disk.
func (s *NetSendService) receiveText(fc *netSendFrameConn, inc *netSendIncoming, size int64, chars int, pin string) {
	fail := func(message string) {
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateError
			v.Error = message
			v.SpeedBps = 0
		})
		payload, _ := json.Marshal(netSendResult{Type: "result", OK: false, Error: message})
		_ = fc.WriteFrame(netSendKindControl, payload)
	}
	kind, body, err := fc.ReadFrame(netSendMaxControlFrame)
	if err != nil {
		if errors.Is(err, ErrNetSendTampered) {
			fail("Transfer was modified in transit")
		} else {
			fail("Connection closed before the text arrived")
		}
		return
	}
	if kind != netSendKindControl {
		fail("Unexpected data from sender")
		return
	}
	var msg netSendText
	if err := json.Unmarshal(body, &msg); err != nil || msg.Type != "text" {
		fail("Unexpected data from sender")
		return
	}
	if int64(len(msg.Text)) != size || size > NetSendMaxTextBytes || !utf8.ValidString(msg.Text) {
		fail("Text size or encoding did not match")
		return
	}
	s.setIncoming(inc, func(v *NetSendOfferView) {
		v.State = NetSendStateDone
		v.Bytes = size
		v.Percent = 100
		v.SpeedBps = 0
		v.Text = msg.Text
		v.SafeURL = IsNetSendSafeURL(msg.Text)
		v.Error = ""
	})
	sum := sha256.Sum256([]byte(msg.Text))
	payload, _ := json.Marshal(netSendResult{Type: "result", OK: true, SHA256: hex.EncodeToString(sum[:])})
	_ = fc.WriteFrame(netSendKindControl, payload)
}

func sendNetSendDecision(fc *netSendFrameConn, decision netSendDecision) error {
	payload, err := json.Marshal(decision)
	if err != nil {
		return err
	}
	return fc.WriteFrame(netSendKindControl, payload)
}

// receiveFile streams an accepted transfer to a temporary ".part" file in the
// download folder and only reveals it under its final name after size and
// SHA-256 both match.
func (s *NetSendService) receiveFile(fc *netSendFrameConn, inc *netSendIncoming, name string, size int64, pin string) {
	dir := s.cfg.DownloadDir
	if dir == "" {
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateError
			v.Error = "No download folder is set"
		})
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateError
			v.Error = "Could not open the download folder"
		})
		return
	}
	var tmp *os.File
	var tmpPath string
	var received int64
	hasher := sha256.New()
	started := time.Now()
	cleanup := func() {
		if tmp != nil {
			_ = tmp.Close()
			tmp = nil
		}
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
			tmpPath = ""
		}
	}
	defer cleanup()

	fail := func(message string) {
		cleanup()
		s.setIncoming(inc, func(v *NetSendOfferView) {
			v.State = NetSendStateError
			v.Error = message
			v.SpeedBps = 0
		})
		payload, _ := json.Marshal(netSendResult{Type: "result", OK: false, Error: message})
		_ = fc.WriteFrame(netSendKindControl, payload)
	}

	for {
		kind, body, err := fc.ReadFrame(netSendMaxDataFrame)
		if err != nil {
			if errors.Is(err, ErrNetSendTampered) {
				fail("Transfer was modified in transit")
			} else {
				fail("Connection closed before the file finished")
			}
			return
		}
		if kind == netSendKindData {
			if tmp == nil {
				f, createErr := os.CreateTemp(dir, ".netsend-*.part")
				if createErr != nil {
					fail("Could not create the file in the download folder")
					return
				}
				tmp = f
				tmpPath = f.Name()
			}
			if received+int64(len(body)) > size {
				fail("Sender sent more data than announced")
				return
			}
			if _, err := tmp.Write(body); err != nil {
				fail("Could not write the file to disk")
				return
			}
			_, _ = hasher.Write(body)
			received += int64(len(body))
			elapsed := time.Since(started).Seconds()
			speed := int64(0)
			if elapsed > 0.05 {
				speed = int64(float64(received) / elapsed)
			}
			percent := 100.0
			if size > 0 {
				percent = float64(received) * 100 / float64(size)
			}
			s.setIncoming(inc, func(v *NetSendOfferView) {
				v.Bytes = received
				v.Percent = percent
				v.SpeedBps = speed
			})
			continue
		}
		if kind != netSendKindControl {
			fail("Unexpected data from sender")
			return
		}
		var msg netSendControl
		if err := json.Unmarshal(body, &msg); err != nil {
			fail("Unexpected data from sender")
			return
		}
		switch msg.Type {
		case "cancel":
			cleanup()
			s.setIncoming(inc, func(v *NetSendOfferView) {
				v.State = NetSendStateCancelled
				v.SpeedBps = 0
			})
			return
		case "done":
			var done netSendDone
			if err := json.Unmarshal(body, &done); err != nil || done.Type != "done" {
				fail("Unexpected data from sender")
				return
			}
			if received != size || done.Size != size {
				fail("File size did not match")
				return
			}
			sum := hex.EncodeToString(hasher.Sum(nil))
			if !strings.EqualFold(sum, done.SHA256) {
				fail("Checksum did not match — the file was discarded")
				return
			}
			if tmp != nil {
				if err := tmp.Sync(); err != nil {
					fail("Could not save the file")
					return
				}
				_ = tmp.Close()
				tmp = nil
			}
			finalPath, err := commitNetSendFile(tmpPath, dir, name)
			if err != nil {
				fail("Could not save the file")
				return
			}
			tmpPath = ""
			s.setIncoming(inc, func(v *NetSendOfferView) {
				v.State = NetSendStateDone
				v.Bytes = received
				v.Percent = 100
				v.SpeedBps = 0
				v.SavedPath = finalPath
				v.Error = ""
			})
			s.mu.Lock()
			s.lastReceived = &NetSendReceivedView{FileName: filepath.Base(finalPath), Path: finalPath, Size: received, At: time.Now().UnixMilli()}
			s.mu.Unlock()
			payload, _ := json.Marshal(netSendResult{Type: "result", OK: true, SHA256: sum})
			_ = fc.WriteFrame(netSendKindControl, payload)
			return
		default:
			fail("Unexpected control message from sender")
			return
		}
	}
}

// Respond answers the pending incoming offer. It returns an error when there
// is nothing waiting for an answer.
func (s *NetSendService) Respond(accept bool) error {
	s.mu.Lock()
	inc := s.incoming
	if inc == nil || !inc.active {
		s.mu.Unlock()
		return errors.New("no incoming transfer is waiting for an answer")
	}
	inc.active = false
	s.mu.Unlock()
	select {
	case inc.respond <- accept:
		return nil
	default:
		return errors.New("the offer was already answered")
	}
}

// ---- Sender ---------------------------------------------------------------

// Send starts sending one file to target ("10.8.0.3" or "10.8.0.3:53319").
// It returns once the background transfer has started; progress is reported
// through Status().Outgoing.
func (s *NetSendService) Send(target, filePath string) error {
	host, port, err := ParseNetSendTarget(target)
	if err != nil {
		return err
	}
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return errors.New("choose a file to send")
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return errors.New("file not found")
	}
	if info.IsDir() {
		return errors.New("folders are not supported yet — choose a single file")
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	name, err := SanitizeNetSendFileName(filepath.Base(filePath))
	if err != nil {
		return errors.New("that file name cannot be sent")
	}

	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return errors.New("NetSend is not running")
	}
	if s.outgoing != nil && s.outgoing.active {
		s.mu.Unlock()
		return errors.New("a transfer is already in progress")
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := &netSendOutgoing{
		active:   true,
		cancel:   cancel,
		kind:     NetSendKindFile,
		filePath: filePath,
		view: NetSendOutgoingView{
			ID:       randomNetSendID(),
			Kind:     NetSendKindFile,
			PeerName: host,
			Target:   net.JoinHostPort(host, strconv.Itoa(port)),
			FileName: name,
			Size:     info.Size(),
			State:    NetSendStatePreparing,
			Started:  time.Now().UnixMilli(),
		},
	}
	s.outgoing = out
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.runSend(ctx, out, host, port, name, info.Size())
	}()
	return nil
}

// SendText starts sending a short text or link (UTF-8, up to 64 KiB) to
// target using the same X25519 + 6-digit SAS PIN + AES-256-GCM flow as files.
// Nothing is transmitted beyond the length/char-count offer before the
// receiver accepts.
func (s *NetSendService) SendText(target, text string) error {
	host, port, err := ParseNetSendTarget(target)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("type a message or link to send")
	}
	if len(text) > NetSendMaxTextBytes {
		return errors.New("text is too long (64 KB maximum)")
	}
	if !utf8.ValidString(text) {
		return errors.New("text contains invalid characters")
	}
	chars := utf8.RuneCountInString(text)

	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return errors.New("NetSend is not running")
	}
	if s.outgoing != nil && s.outgoing.active {
		s.mu.Unlock()
		return errors.New("a transfer is already in progress")
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := &netSendOutgoing{
		active: true,
		cancel: cancel,
		kind:   NetSendKindText,
		text:   text,
		chars:  chars,
		view: NetSendOutgoingView{
			ID:       randomNetSendID(),
			Kind:     NetSendKindText,
			PeerName: host,
			Target:   net.JoinHostPort(host, strconv.Itoa(port)),
			Size:     int64(len(text)),
			Chars:    chars,
			State:    NetSendStatePreparing,
			Started:  time.Now().UnixMilli(),
		},
	}
	s.outgoing = out
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.runSend(ctx, out, host, port, "", int64(len(text)))
	}()
	return nil
}

func (s *NetSendService) runSend(ctx context.Context, out *netSendOutgoing, host string, port int, name string, size int64) {
	fail := func(state, message string) {
		s.setOutgoing(out, func(v *NetSendOutgoingView) {
			v.State = state
			v.Error = message
			v.SpeedBps = 0
		})
	}
	finish := func(state string) {
		s.mu.Lock()
		out.active = false
		s.mu.Unlock()
		s.setOutgoing(out, func(v *NetSendOutgoingView) {
			if state != "" {
				v.State = state
			}
			v.SpeedBps = 0
		})
	}
	cancelled := func() bool { return ctx.Err() != nil }

	var file *os.File
	if out.kind != NetSendKindText {
		f, err := os.Open(out.filePath)
		if err != nil {
			fail(NetSendStateError, "Could not open the file")
			finish(NetSendStateError)
			return
		}
		file = f
		defer file.Close()
	}

	s.setOutgoing(out, func(v *NetSendOutgoingView) { v.State = NetSendStateConnecting })
	dialer := net.Dialer{Timeout: 8 * time.Second}
	if s.cfg.Protect != nil {
		dialer.Control = ProtectControl(s.cfg.Protect)
	}
	conn, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if cancelled() {
			fail(NetSendStateCancelled, "")
		} else {
			fail(NetSendStateError, "Could not reach "+net.JoinHostPort(host, strconv.Itoa(port)))
		}
		finish("")
		return
	}
	s.mu.Lock()
	out.closer = func() { _ = conn.Close() }
	s.mu.Unlock()
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(netSendHandshakeTimeout))
	hello := s.hello()
	fc, peer, pin, err := netSendHandshake(conn, true, hello)
	if err != nil {
		if cancelled() {
			fail(NetSendStateCancelled, "")
			finish("")
		} else {
			fail(NetSendStateError, "The other device is not running NetSend or refused the connection")
			finish("")
		}
		return
	}
	_ = conn.SetDeadline(time.Time{})
	s.setOutgoing(out, func(v *NetSendOutgoingView) {
		v.PeerName = peer.Device
		v.PIN = pin
		v.State = NetSendStateWaitingAccept
	})

	offerPayload, _ := json.Marshal(netSendOffer{Type: "offer", Kind: out.kind, Name: name, Size: size, Chars: out.chars})
	if err := fc.WriteFrame(netSendKindControl, offerPayload); err != nil {
		if cancelled() {
			fail(NetSendStateCancelled, "")
			finish("")
		} else {
			fail(NetSendStateError, "Connection lost while asking the other device")
			finish("")
		}
		return
	}

	timeout := s.decisionTimeout()
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	kind, body, err := fc.ReadFrame(netSendMaxControlFrame)
	if err != nil {
		s.mu.Lock()
		out.active = false
		s.mu.Unlock()
		if cancelled() {
			s.setOutgoing(out, func(v *NetSendOutgoingView) {
				v.State = NetSendStateCancelled
				v.SpeedBps = 0
			})
			return
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			fail(NetSendStateTimeout, fmt.Sprintf("No answer within %d seconds", int(timeout/time.Second)))
		} else if errors.Is(err, ErrNetSendTampered) {
			fail(NetSendStateError, "Security check failed — connection closed")
		} else {
			fail(NetSendStateError, "The other device closed the connection")
		}
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if kind != netSendKindControl {
		fail(NetSendStateError, "Unexpected answer from the other device")
		finish(NetSendStateError)
		return
	}
	var decision netSendDecision
	if err := json.Unmarshal(body, &decision); err != nil || decision.Type != "decision" {
		fail(NetSendStateError, "Unexpected answer from the other device")
		finish(NetSendStateError)
		return
	}
	if !decision.Accept {
		if decision.Reason == "busy" {
			fail(NetSendStateRejected, "The other device is busy with another transfer")
		} else {
			fail(NetSendStateRejected, "Declined on the other device")
		}
		finish(NetSendStateRejected)
		return
	}
	if decision.PIN != pin {
		fail(NetSendStatePINMismatch, "Security code did not match — transfer stopped")
		finish(NetSendStatePINMismatch)
		return
	}

	if out.kind == NetSendKindText {
		s.setOutgoing(out, func(v *NetSendOutgoingView) { v.State = NetSendStateTransferring })
		payload, _ := json.Marshal(netSendText{Type: "text", Text: out.text})
		if err := fc.WriteFrame(netSendKindControl, payload); err != nil {
			if cancelled() {
				fail(NetSendStateCancelled, "")
				finish("")
			} else {
				fail(NetSendStateError, "Connection lost during transfer")
				finish(NetSendStateError)
			}
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(netSendResultTimeout))
		kind, body, err := fc.ReadFrame(netSendMaxControlFrame)
		if err != nil {
			if cancelled() {
				fail(NetSendStateCancelled, "")
				finish("")
			} else {
				fail(NetSendStateError, "No confirmation from the other device")
				finish(NetSendStateError)
			}
			return
		}
		var result netSendResult
		if kind != netSendKindControl || json.Unmarshal(body, &result) != nil || result.Type != "result" || !result.OK {
			message := "The other device could not receive the text"
			if result.Error != "" {
				message = result.Error
			}
			fail(NetSendStateError, message)
			finish(NetSendStateError)
			return
		}
		s.mu.Lock()
		out.active = false
		s.mu.Unlock()
		s.setOutgoing(out, func(v *NetSendOutgoingView) {
			v.State = NetSendStateDone
			v.Bytes = size
			v.Percent = 100
			v.SpeedBps = 0
			v.Text = out.text
			v.SafeURL = IsNetSendSafeURL(out.text)
			v.Error = ""
		})
		return
	}

	s.setOutgoing(out, func(v *NetSendOutgoingView) { v.State = NetSendStateTransferring })
	hasher := sha256.New()
	buf := make([]byte, NetSendChunkSize)
	var sent int64
	started := time.Now()
	for {
		if cancelled() {
			cancelPayload, _ := json.Marshal(netSendControl{Type: "cancel", Reason: "cancelled"})
			_ = fc.WriteFrame(netSendKindControl, cancelPayload)
			fail(NetSendStateCancelled, "")
			finish("")
			return
		}
		n, readErr := file.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if err := fc.WriteFrame(netSendKindData, chunk); err != nil {
				if cancelled() {
					fail(NetSendStateCancelled, "")
					finish("")
				} else {
					fail(NetSendStateError, "Connection lost during transfer")
					finish("")
				}
				return
			}
			_, _ = hasher.Write(chunk)
			sent += int64(n)
			elapsed := time.Since(started).Seconds()
			speed := int64(0)
			if elapsed > 0.05 {
				speed = int64(float64(sent) / elapsed)
			}
			percent := 100.0
			if size > 0 {
				percent = float64(sent) * 100 / float64(size)
			} else if sent > 0 {
				percent = 100
			}
			s.setOutgoing(out, func(v *NetSendOutgoingView) {
				v.Bytes = sent
				v.Percent = percent
				v.SpeedBps = speed
			})
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			fail(NetSendStateError, "Could not read the file")
			finish(NetSendStateError)
			return
		}
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	donePayload, _ := json.Marshal(netSendDone{Type: "done", Size: sent, SHA256: sum})
	if err := fc.WriteFrame(netSendKindControl, donePayload); err != nil {
		if cancelled() {
			fail(NetSendStateCancelled, "")
			finish("")
		} else {
			fail(NetSendStateError, "Connection lost before the other device confirmed")
			finish("")
		}
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(netSendResultTimeout))
	kind, body, err = fc.ReadFrame(netSendMaxControlFrame)
	if err != nil {
		if errors.Is(err, ErrNetSendTampered) {
			fail(NetSendStateError, "Security check failed — transfer not confirmed")
		} else if cancelled() {
			fail(NetSendStateCancelled, "")
			finish("")
			return
		} else {
			fail(NetSendStateError, "No confirmation from the other device")
		}
		finish(NetSendStateError)
		return
	}
	var result netSendResult
	if kind != netSendKindControl || json.Unmarshal(body, &result) != nil || result.Type != "result" {
		fail(NetSendStateError, "Unexpected confirmation from the other device")
		finish(NetSendStateError)
		return
	}
	if !result.OK {
		message := result.Error
		if message == "" {
			message = "The other device could not save the file"
		}
		fail(NetSendStateError, message)
		finish(NetSendStateError)
		return
	}
	s.mu.Lock()
	out.active = false
	s.mu.Unlock()
	s.setOutgoing(out, func(v *NetSendOutgoingView) {
		v.State = NetSendStateDone
		v.Bytes = sent
		v.Percent = 100
		v.SpeedBps = 0
		v.Error = ""
	})
}

// Cancel stops whichever transfer is active: an outgoing transfer is
// cancelled, and a pending or running incoming transfer is declined/aborted.
func (s *NetSendService) Cancel() {
	s.mu.Lock()
	out := s.outgoing
	inc := s.incoming
	var cancelOut context.CancelFunc
	var closer func()
	if out != nil && out.active {
		out.active = false
		cancelOut = out.cancel
		closer = out.closer
		if out.view.State == NetSendStatePreparing || out.view.State == NetSendStateConnecting || out.view.State == NetSendStateWaitingAccept || out.view.State == NetSendStateTransferring {
			out.view.State = NetSendStateCancelled
			out.view.SpeedBps = 0
		}
	}
	var respond chan bool
	if inc != nil && inc.active {
		inc.active = false
		respond = inc.respond
	}
	s.mu.Unlock()
	if cancelOut != nil {
		cancelOut()
	}
	if closer != nil {
		closer()
	}
	if respond != nil {
		select {
		case respond <- false:
		default:
		}
	}
}
