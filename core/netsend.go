package core

// NetSend is NetMode's local file transfer feature. Devices on the same network
// find each other with a UDP beacon (port 53318) or by typing a direct IP
// (for example a WireGuard VPN address such as 10.8.0.3), then transfer a file
// over TCP (default port 53319).
//
// Security protocol (pure Go standard library):
//   - Ephemeral X25519 ECDH key exchange in a small JSON hello frame.
//   - Both sides derive the same 6-digit SAS PIN and an AES-256-GCM session
//     key from the shared secret and both public keys.
//   - The sender offers the file name and size; the receiver displays the PIN
//     and file details and must explicitly accept. No file bytes leave the
//     sender and no file is created on the receiver before that accept.
//   - Every frame after the hello is encrypted and authenticated with
//     AES-256-GCM, with separate directional nonces (sender -> receiver and
//     receiver -> sender) so a nonce is never reused.
//   - A reject, a PIN mismatch, a tampered frame or a 60-second timeout closes
//     the socket and cleans up without writing any file content.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// NetSend protocol and discovery constants.
const (
	NetSendProtocolVersion = 1
	NetSendAppID           = "NetSend"
	NetSendDiscoveryMagic  = "NETSEND/1"
	NetSendDiscoveryPort   = 53318
	NetSendDefaultPort     = 53319
	NetSendDiscoveryGroup  = "224.0.0.251"
	NetSendDefaultTimeout  = 60 * time.Second
	NetSendChunkSize       = 32 * 1024
	// NetSendMaxTextBytes caps a quick-sent text or link (64 KiB, UTF-8).
	NetSendMaxTextBytes = 64 * 1024
	// NetSendBluetoothServiceUUID is the 128-bit BLE service UUID Android
	// advertises and scans for (the "netsend" ASCII marker in the first half).
	NetSendBluetoothServiceUUID = "6e747365-6e64-4e53-8000-000000000001"

	// NetSendKindFile and NetSendKindText are the two offer kinds.
	NetSendKindFile = "file"
	NetSendKindText = "text"
)

// NetSend transfer states reported in status snapshots.
const (
	NetSendStateIdle          = "idle"
	NetSendStatePreparing     = "preparing"
	NetSendStateConnecting    = "connecting"
	NetSendStateWaitingAccept = "waiting_accept"
	NetSendStateReceiving     = "receiving"
	NetSendStateTransferring  = "transferring"
	NetSendStateDone          = "done"
	NetSendStateRejected      = "rejected"
	NetSendStateDeclined      = "declined"
	NetSendStateCancelled     = "cancelled"
	NetSendStateTimeout       = "timeout"
	NetSendStatePINMismatch   = "pin_mismatch"
	NetSendStateError         = "error"
)

var (
	// ErrNetSendTampered is returned when an encrypted frame fails GCM
	// authentication (wrong key or modified bytes).
	ErrNetSendTampered = errors.New("netsend: encrypted frame failed authentication")
	// ErrNetSendMalformed is returned for structurally invalid input.
	ErrNetSendMalformed = errors.New("netsend: malformed data")
	// ErrNetSendInvalidName is returned when a file name fails sanitization.
	ErrNetSendInvalidName = errors.New("netsend: invalid file name")
)

const (
	netSendDirectionSenderToReceiver = 1
	netSendDirectionReceiverToSender = 2
	netSendKindControl               = 1
	netSendKindData                  = 2
	netSendMaxPlainFrame             = 8 * 1024
	netSendMaxControlFrame           = 64 * 1024
	netSendMaxDataFrame              = 256 * 1024
	netSendGCMNonceSize              = 12
	netSendGCMTagSize                = 16
	netSendHandshakeTimeout          = 10 * time.Second
	netSendWriteTimeout              = 30 * time.Second
	netSendResultTimeout             = 20 * time.Second
)

var netSendAAD = []byte("NetSend-v1")

// NetSendBeacon is the UDP discovery announcement each device broadcasts.
type NetSendBeacon struct {
	Magic      string `json:"magic"`
	App        string `json:"app"`
	Protocol   int    `json:"protocol"`
	Device     string `json:"device"`
	OS         string `json:"os"`
	InstanceID string `json:"instanceId"`
	Port       int    `json:"port"`
}

// NetSendPeer is a discovered device shown in the peer list.
type NetSendPeer struct {
	Name       string `json:"name"`
	OS         string `json:"os"`
	IP         string `json:"ip"`
	Port       int    `json:"port"`
	InstanceID string `json:"instanceId"`
	Source     string `json:"source"`
	Key        string `json:"key"`
	LastSeen   int64  `json:"lastSeen"`
}

// ParseNetSendTarget accepts "10.8.0.3", "10.8.0.3:53319" or an IPv6 host.
// When no port is given, NetSendDefaultPort is used so a user can type just
// the WireGuard/LAN address shown on the other device.
func ParseNetSendTarget(raw string) (string, int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", 0, errors.New("enter the other device's IP address")
	}
	if strings.ContainsAny(value, " \t\r\n") {
		return "", 0, errors.New("IP address cannot contain spaces")
	}
	if strings.Contains(value, "://") {
		return "", 0, errors.New("enter an IP address, not a URL")
	}
	host := value
	port := NetSendDefaultPort
	if h, p, err := net.SplitHostPort(value); err == nil {
		if h == "" {
			return "", 0, errors.New("IP address is missing")
		}
		n, convErr := strconv.Atoi(p)
		if convErr != nil || n < 1 || n > 65535 {
			return "", 0, errors.New("port must be between 1 and 65535")
		}
		host = h
		port = n
	} else {
		// Bare IPv6 literals contain colons; reject anything else that still
		// looks like host:port with a bad port.
		if strings.Count(value, ":") == 1 {
			parts := strings.SplitN(value, ":", 2)
			n, convErr := strconv.Atoi(parts[1])
			if convErr != nil || n < 1 || n > 65535 {
				return "", 0, errors.New("port must be between 1 and 65535")
			}
			host = parts[0]
			port = n
		}
		host = strings.Trim(host, "[]")
	}
	if host == "" {
		return "", 0, errors.New("IP address is missing")
	}
	if ip := net.ParseIP(host); ip == nil {
		valid := len(host) <= 253
		for _, label := range strings.Split(host, ".") {
			if label == "" || len(label) > 63 {
				valid = false
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
					valid = false
				}
			}
		}
		if !valid {
			return "", 0, errors.New("that doesn't look like an IP address")
		}
	}
	return host, port, nil
}

// SanitizeNetSendFileName validates a file name received from the network.
// Path separators, traversal segments, NUL/control characters, empty names
// and names longer than 255 bytes are rejected outright; the returned base
// name is guaranteed to contain no directory component.
func SanitizeNetSendFileName(name string) (string, error) {
	if name == "" {
		return "", ErrNetSendInvalidName
	}
	if len(name) > 255 {
		return "", ErrNetSendInvalidName
	}
	for _, r := range name {
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", ErrNetSendInvalidName
		}
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", ErrNetSendInvalidName
	}
	// Defense in depth: even though separators were rejected, apply Base and
	// make sure it did not change anything.
	base := filepath.Base(name)
	if base != name || base == "." || base == ".." || base == string(filepath.Separator) {
		return "", ErrNetSendInvalidName
	}
	if strings.TrimSpace(base) == "" {
		return "", ErrNetSendInvalidName
	}
	return base, nil
}

// netSendCandidateName returns "name" for attempt 0 and "base (n).ext" after.
func netSendCandidateName(name string, attempt int) string {
	if attempt <= 0 {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if base == "" {
		base = name
		ext = ""
	}
	return fmt.Sprintf("%s (%d)%s", base, attempt, ext)
}

// UniqueNetSendPath returns the first non-existing path in dir for name,
// adding " (1)", " (2)" ... before the extension on collisions. It never
// returns a path outside dir.
func UniqueNetSendPath(dir, name string) (string, error) {
	safe, err := SanitizeNetSendFileName(name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("netsend: destination folder is empty")
	}
	for attempt := 0; attempt < 10000; attempt++ {
		candidate := filepath.Join(dir, netSendCandidateName(safe, attempt))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", errors.New("netsend: could not choose a unique file name")
}

// commitNetSendFile moves tmpPath (or an empty file when tmpPath is "") to a
// fresh, collision-free name inside dir.
func commitNetSendFile(tmpPath, dir, name string) (string, error) {
	safe, err := SanitizeNetSendFileName(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for attempt := 0; attempt < 10000; attempt++ {
		candidate := filepath.Join(dir, netSendCandidateName(safe, attempt))
		f, err := os.OpenFile(candidate, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return "", err
		}
		_ = f.Close()
		if tmpPath == "" {
			return candidate, nil
		}
		if err := os.Rename(tmpPath, candidate); err != nil {
			_ = os.Remove(candidate)
			return "", err
		}
		return candidate, nil
	}
	return "", errors.New("netsend: could not choose a unique file name")
}

// ---- Discovery beacon codec ------------------------------------------------

// Validate checks that every required beacon field is present and sane.
func (b NetSendBeacon) Validate() error {
	if b.Magic != NetSendDiscoveryMagic {
		return fmt.Errorf("%w: bad discovery magic", ErrNetSendMalformed)
	}
	if b.App != NetSendAppID {
		return fmt.Errorf("%w: bad app id", ErrNetSendMalformed)
	}
	if b.Protocol != NetSendProtocolVersion {
		return fmt.Errorf("%w: unsupported protocol version", ErrNetSendMalformed)
	}
	if b.Port < 1 || b.Port > 65535 {
		return fmt.Errorf("%w: port out of range", ErrNetSendMalformed)
	}
	if b.InstanceID == "" || len(b.InstanceID) > 64 {
		return fmt.Errorf("%w: bad instance id", ErrNetSendMalformed)
	}
	for _, r := range b.InstanceID {
		if r <= 0x20 || r > 0x7e {
			return fmt.Errorf("%w: bad instance id", ErrNetSendMalformed)
		}
	}
	if strings.TrimSpace(b.Device) == "" || len(b.Device) > 64 {
		return fmt.Errorf("%w: bad device name", ErrNetSendMalformed)
	}
	if len(b.OS) == 0 || len(b.OS) > 24 {
		return fmt.Errorf("%w: bad os", ErrNetSendMalformed)
	}
	for _, r := range b.Device + b.OS {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: control character", ErrNetSendMalformed)
		}
	}
	return nil
}

// EncodeNetSendBeacon validates and serializes a discovery beacon.
func EncodeNetSendBeacon(b NetSendBeacon) ([]byte, error) {
	if err := b.Validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if len(data) > 1024 {
		return nil, fmt.Errorf("%w: beacon too large", ErrNetSendMalformed)
	}
	return data, nil
}

// DecodeNetSendBeacon parses and validates a received beacon. Malformed
// packets (wrong magic, truncated JSON, bad port, unknown version, trailing
// bytes) are rejected.
func DecodeNetSendBeacon(data []byte) (NetSendBeacon, error) {
	var b NetSendBeacon
	if len(data) == 0 || len(data) > 1024 {
		return b, fmt.Errorf("%w: beacon size", ErrNetSendMalformed)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return b, fmt.Errorf("%w: invalid beacon JSON", ErrNetSendMalformed)
	}
	if dec.More() || dec.InputOffset() != int64(len(data)) {
		return b, fmt.Errorf("%w: trailing beacon data", ErrNetSendMalformed)
	}
	if _, err := dec.Token(); err != io.EOF {
		return b, fmt.Errorf("%w: trailing beacon data", ErrNetSendMalformed)
	}
	if err := b.Validate(); err != nil {
		return b, err
	}
	return b, nil
}

// ---- Handshake + encrypted framed connection ------------------------------

type netSendHello struct {
	Type       string `json:"type"`
	App        string `json:"app"`
	Protocol   int    `json:"protocol"`
	Device     string `json:"device"`
	OS         string `json:"os"`
	InstanceID string `json:"instanceId"`
	PublicKey  string `json:"publicKey"`
}

type netSendOffer struct {
	Type   string `json:"type"`
	Kind   string `json:"kind,omitempty"`
	Name   string `json:"name,omitempty"`
	Size   int64  `json:"size"`
	Chars  int    `json:"chars,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// netSendText is the encrypted payload carried only after the receiver has
// accepted a text offer.
type netSendText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type netSendDecision struct {
	Type   string `json:"type"`
	Accept bool   `json:"accept"`
	PIN    string `json:"pin"`
	Reason string `json:"reason,omitempty"`
}

type netSendDone struct {
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type netSendResult struct {
	Type   string `json:"type"`
	OK     bool   `json:"ok"`
	SHA256 string `json:"sha256,omitempty"`
	Error  string `json:"error,omitempty"`
}

type netSendControl struct {
	Type   string `json:"type"`
	Reason string `json:"reason,omitempty"`
}

// deriveNetSendKeys derives the AES-256-GCM key and the 6-digit SAS PIN from
// the X25519 shared secret and both public keys in sender/receiver order. Both
// devices compute identical values only when they agree on both keys; a
// man-in-the-middle produces two different PINs.
func deriveNetSendKeys(shared, senderPub, receiverPub []byte) (key [32]byte, pin string) {
	h := sha256.New()
	h.Write([]byte("NetSend-v1-key"))
	h.Write(shared)
	h.Write(senderPub)
	h.Write(receiverPub)
	copy(key[:], h.Sum(nil))

	s := sha256.New()
	s.Write([]byte("NetSend-v1-sas"))
	s.Write(shared)
	s.Write(senderPub)
	s.Write(receiverPub)
	sum := s.Sum(nil)
	value := binary.BigEndian.Uint32(sum[:4]) % 1000000
	return key, fmt.Sprintf("%06d", value)
}

// FormatNetSendPIN groups a 6-digit PIN as "XXX XXX" for display.
func FormatNetSendPIN(pin string) string {
	if len(pin) != 6 {
		return pin
	}
	return pin[:3] + " " + pin[3:]
}

func writePlainFrame(w io.Writer, payload []byte) error {
	if len(payload) > netSendMaxPlainFrame {
		return fmt.Errorf("%w: handshake too large", ErrNetSendMalformed)
	}
	buf := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(payload)))
	copy(buf[4:], payload)
	_, err := w.Write(buf)
	return err
}

func readPlainFrame(r io.Reader, max int) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 || int(length) > max {
		return nil, fmt.Errorf("%w: frame length", ErrNetSendMalformed)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

type netSendFrameConn struct {
	conn        net.Conn
	gcm         cipher.AEAD
	sendDir     byte
	recvDir     byte
	sendCounter uint64
	recvCounter uint64
}

func newNetSendFrameConn(conn net.Conn, key [32]byte, sender bool) (*netSendFrameConn, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	f := &netSendFrameConn{conn: conn, gcm: gcm}
	if sender {
		f.sendDir = netSendDirectionSenderToReceiver
		f.recvDir = netSendDirectionReceiverToSender
	} else {
		f.sendDir = netSendDirectionReceiverToSender
		f.recvDir = netSendDirectionSenderToReceiver
	}
	return f, nil
}

func netSendNonce(dir byte, counter uint64) []byte {
	nonce := make([]byte, netSendGCMNonceSize)
	nonce[0] = dir
	binary.BigEndian.PutUint64(nonce[4:], counter)
	return nonce
}

// WriteFrame seals one kind+body plaintext into an encrypted frame:
// [4-byte length][12-byte nonce][ciphertext + 16-byte tag].
func (f *netSendFrameConn) WriteFrame(kind byte, body []byte) error {
	plain := make([]byte, 1+len(body))
	plain[0] = kind
	copy(plain[1:], body)
	nonce := netSendNonce(f.sendDir, f.sendCounter)
	sealed := f.gcm.Seal(nil, nonce, plain, netSendAAD)
	frameLen := netSendGCMNonceSize + len(sealed)
	buf := make([]byte, 4+frameLen)
	binary.BigEndian.PutUint32(buf[:4], uint32(frameLen))
	copy(buf[4:], nonce)
	copy(buf[4+netSendGCMNonceSize:], sealed)
	f.sendCounter++
	if err := f.conn.SetWriteDeadline(time.Now().Add(netSendWriteTimeout)); err != nil {
		return err
	}
	_, err := f.conn.Write(buf)
	return err
}

// ReadFrame reads one encrypted frame, verifies its directional nonce and
// authenticates it with AES-256-GCM. Any tampering returns ErrNetSendTampered.
func (f *netSendFrameConn) ReadFrame(maxPlain int) (byte, []byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(f.conn, header[:]); err != nil {
		return 0, nil, err
	}
	frameLen := int(binary.BigEndian.Uint32(header[:]))
	minLen := netSendGCMNonceSize + netSendGCMTagSize + 1
	maxLen := netSendGCMNonceSize + netSendGCMTagSize + 1 + maxPlain
	if frameLen < minLen || frameLen > maxLen {
		return 0, nil, fmt.Errorf("%w: encrypted frame length", ErrNetSendMalformed)
	}
	frame := make([]byte, frameLen)
	if _, err := io.ReadFull(f.conn, frame); err != nil {
		return 0, nil, err
	}
	nonce := frame[:netSendGCMNonceSize]
	expected := netSendNonce(f.recvDir, f.recvCounter)
	for i := range expected {
		if nonce[i] != expected[i] {
			return 0, nil, fmt.Errorf("%w: unexpected nonce", ErrNetSendTampered)
		}
	}
	plain, err := f.gcm.Open(nil, nonce, frame[netSendGCMNonceSize:], netSendAAD)
	if err != nil || len(plain) < 1 {
		return 0, nil, ErrNetSendTampered
	}
	f.recvCounter++
	return plain[0], plain[1:], nil
}

// netSendHandshake performs the symmetric hello exchange: each side writes its
// hello frame and then reads the peer's. It returns the encrypted frame
// connection, the peer hello and the shared 6-digit PIN.
func netSendHandshake(conn net.Conn, sender bool, hello netSendHello) (*netSendFrameConn, netSendHello, string, error) {
	var zero netSendHello
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, zero, "", err
	}
	if hello.Device == "" {
		hello.Device = "NetSend device"
	}
	hello.Type = "netsend-hello"
	hello.App = NetSendAppID
	hello.Protocol = NetSendProtocolVersion
	hello.PublicKey = base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
	payload, err := json.Marshal(hello)
	if err != nil {
		return nil, zero, "", err
	}
	// Write the hello concurrently with reading the peer's hello: on TCP the
	// small frame fits in the socket buffer anyway, and on an unbuffered test
	// pipe (net.Pipe) this keeps both sides from blocking on their writes.
	writeErr := make(chan error, 1)
	go func() { writeErr <- writePlainFrame(conn, payload) }()
	raw, err := readPlainFrame(conn, netSendMaxPlainFrame)
	if err != nil {
		return nil, zero, "", err
	}
	if werr := <-writeErr; werr != nil {
		return nil, zero, "", werr
	}
	var peer netSendHello
	if err := json.Unmarshal(raw, &peer); err != nil {
		return nil, zero, "", fmt.Errorf("%w: hello JSON", ErrNetSendMalformed)
	}
	if peer.Type != "netsend-hello" || peer.App != NetSendAppID {
		return nil, zero, "", fmt.Errorf("%w: unexpected peer", ErrNetSendMalformed)
	}
	if peer.Protocol != NetSendProtocolVersion {
		return nil, zero, "", fmt.Errorf("netsend: peer speaks protocol %d, this device speaks %d", peer.Protocol, NetSendProtocolVersion)
	}
	peerBytes, err := base64.StdEncoding.DecodeString(peer.PublicKey)
	if err != nil || len(peerBytes) != 32 {
		return nil, zero, "", fmt.Errorf("%w: peer public key", ErrNetSendMalformed)
	}
	peerKey, err := ecdh.X25519().NewPublicKey(peerBytes)
	if err != nil {
		return nil, zero, "", fmt.Errorf("%w: peer public key", ErrNetSendMalformed)
	}
	shared, err := priv.ECDH(peerKey)
	if err != nil {
		return nil, zero, "", err
	}
	senderPub := priv.PublicKey().Bytes()
	receiverPub := peerBytes
	if !sender {
		senderPub = peerBytes
		receiverPub = priv.PublicKey().Bytes()
	}
	key, pin := deriveNetSendKeys(shared, senderPub, receiverPub)
	fc, err := newNetSendFrameConn(conn, key, sender)
	if err != nil {
		return nil, zero, "", err
	}
	peer.Device = displayNetSendName(peer.Device)
	peer.OS = normalizeNetSendOS(peer.OS)
	return fc, peer, pin, nil
}

func displayNetSendName(name string) string {
	name = strings.TrimSpace(name)
	cleaned := make([]rune, 0, len(name))
	for _, r := range name {
		if r >= 0x20 && r != 0x7f {
			cleaned = append(cleaned, r)
		}
	}
	if len(cleaned) == 0 {
		return "NetSend device"
	}
	if len(cleaned) > 48 {
		cleaned = cleaned[:48]
	}
	return string(cleaned)
}

func normalizeNetSendOS(osName string) string {
	value := strings.ToLower(strings.TrimSpace(osName))
	switch value {
	case "windows", "android", "linux", "macos", "ios":
		return value
	}
	if value == "" {
		return "unknown"
	}
	if len(value) > 16 {
		value = value[:16]
	}
	return value
}

// IsNetSendSafeURL returns the cleaned URL when text is a single-line,
// well-formed http:// or https:// address the UI may offer to open. The UI
// never opens a link automatically; it only shows an Open button when this
// returns a value and the user taps it.
func IsNetSendSafeURL(text string) string {
	value := strings.TrimSpace(text)
	if value == "" || len(value) > 2048 {
		return ""
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f {
			return ""
		}
	}
	lower := strings.ToLower(value)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return ""
	}
	rest := value[strings.Index(value, "://")+3:]
	host := rest
	if slash := strings.IndexAny(rest, "/?#"); slash >= 0 {
		host = rest[:slash]
	}
	if host == "" {
		return ""
	}
	if strings.ContainsAny(host, "@\\\"<>`") {
		return ""
	}
	return value
}

func randomNetSendID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
