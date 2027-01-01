package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitForNetSend(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func startTestNetSend(t *testing.T, cfg NetSendConfig) *NetSendService {
	t.Helper()
	if cfg.ListenPort == 0 {
		cfg.ListenPort = -1
	}
	cfg.DisableDiscovery = true
	if cfg.DecisionTimeout == 0 {
		cfg.DecisionTimeout = 5 * time.Second
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = "test-device"
	}
	if cfg.OS == "" {
		cfg.OS = "linux"
	}
	svc := NewNetSendService(cfg)
	if err := svc.Start(); err != nil {
		t.Fatalf("start service: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func dirFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func dirBytes(t *testing.T, dir string) int64 {
	t.Helper()
	var total int64
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		info, err := e.Info()
		if err == nil {
			total += info.Size()
		}
	}
	return total
}

func TestNetSendHandshakeDerivesIdenticalPIN(t *testing.T) {
	for i := 0; i < 20; i++ {
		client, server := net.Pipe()
		type result struct {
			pin  string
			peer netSendHello
			err  error
		}
		senderCh := make(chan result, 1)
		receiverCh := make(chan result, 1)
		go func() {
			fc, peer, pin, err := netSendHandshake(client, true, netSendHello{Device: "Sender", OS: "windows", InstanceID: "a"})
			_ = fc
			senderCh <- result{pin, peer, err}
			_ = client.Close()
		}()
		go func() {
			fc, peer, pin, err := netSendHandshake(server, false, netSendHello{Device: "Receiver", OS: "android", InstanceID: "b"})
			_ = fc
			receiverCh <- result{pin, peer, err}
			_ = server.Close()
		}()
		sr := <-senderCh
		rr := <-receiverCh
		if sr.err != nil || rr.err != nil {
			t.Fatalf("handshake error: sender=%v receiver=%v", sr.err, rr.err)
		}
		if len(sr.pin) != 6 || len(rr.pin) != 6 {
			t.Fatalf("PIN must be 6 digits: sender=%q receiver=%q", sr.pin, rr.pin)
		}
		if sr.pin != rr.pin {
			t.Fatalf("PIN mismatch: sender=%s receiver=%s", sr.pin, rr.pin)
		}
		for _, r := range sr.pin {
			if r < '0' || r > '9' {
				t.Fatalf("PIN not numeric: %q", sr.pin)
			}
		}
		if sr.peer.Device != "Receiver" || rr.peer.Device != "Sender" {
			t.Fatalf("peer names wrong: sender saw %q, receiver saw %q", sr.peer.Device, rr.peer.Device)
		}
	}
}

func TestNetSendDerivedKeysDependOnBothPublicKeys(t *testing.T) {
	shared := bytes.Repeat([]byte{0x42}, 32)
	pubA := bytes.Repeat([]byte{0x01}, 32)
	pubB := bytes.Repeat([]byte{0x02}, 32)
	pubC := bytes.Repeat([]byte{0x03}, 32)
	key1, pin1 := deriveNetSendKeys(shared, pubA, pubB)
	key2, pin2 := deriveNetSendKeys(shared, pubA, pubB)
	if key1 != key2 || pin1 != pin2 {
		t.Fatal("derivation must be deterministic")
	}
	key3, pin3 := deriveNetSendKeys(shared, pubA, pubC)
	if key1 == key3 || pin1 == pin3 && pin1 != "" {
		// A different peer key must change both the AES key and (almost always) the PIN.
		if key1 == key3 {
			t.Fatal("different public keys produced the same AES key")
		}
	}
}

func TestNetSendFileTransferAcceptLoopback(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "android", DownloadDir: downloadDir})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "windows", DownloadDir: t.TempDir()})

	payload := make([]byte, 200*1024+17)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	srcPath := filepath.Join(t.TempDir(), "고양이 사진.bin")
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	rPort := receiver.Status().Port
	if rPort <= 0 {
		t.Fatalf("receiver has no TCP port")
	}
	target := net.JoinHostPort("127.0.0.1", itoa(rPort))
	if err := sender.Send(target, srcPath); err != nil {
		t.Fatalf("Send returned error: %v", err)
	}

	var incoming *NetSendOfferView
	waitForNetSend(t, 5*time.Second, "receiver offer", func() bool {
		status := receiver.Status()
		incoming = status.Incoming
		return incoming != nil && incoming.State == NetSendStateWaitingAccept
	})
	if incoming.Kind != NetSendKindFile || incoming.FileName != "고양이 사진.bin" || incoming.Size != int64(len(payload)) {
		t.Fatalf("unexpected offer: %+v", incoming)
	}
	var outgoing *NetSendOutgoingView
	waitForNetSend(t, 5*time.Second, "sender waiting_accept with PIN", func() bool {
		status := sender.Status()
		outgoing = status.Outgoing
		return outgoing != nil && outgoing.State == NetSendStateWaitingAccept && outgoing.PIN != ""
	})
	if outgoing.PIN != incoming.PIN {
		t.Fatalf("PIN must match on both screens: sender=%s receiver=%s", outgoing.PIN, incoming.PIN)
	}
	if outgoing.PeerName != "Receiver" {
		t.Fatalf("sender should learn receiver name, got %q", outgoing.PeerName)
	}
	if len(dirFiles(t, downloadDir)) != 0 {
		t.Fatalf("receiver must not write anything before accepting: %v", dirFiles(t, downloadDir))
	}

	if err := receiver.Respond(true); err != nil {
		t.Fatalf("Respond: %v", err)
	}
	waitForNetSend(t, 10*time.Second, "transfer done", func() bool {
		sr, so := receiver.Status(), sender.Status()
		return sr.Incoming != nil && sr.Incoming.State == NetSendStateDone && so.Outgoing != nil && so.Outgoing.State == NetSendStateDone
	})
	sr := receiver.Status()
	saved := sr.Incoming.SavedPath
	if filepath.Base(saved) != "고양이 사진.bin" {
		t.Fatalf("saved path unexpected: %q", saved)
	}
	if filepath.Dir(saved) != downloadDir {
		t.Fatalf("saved outside download dir: %q", saved)
	}
	got, err := os.ReadFile(saved)
	if err != nil {
		t.Fatalf("read saved: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("saved file does not match the source bytes")
	}
	if hex.EncodeToString(sum[:]) == "" {
		t.Fatal("unreachable")
	}
	so := sender.Status().Outgoing
	if so.Percent != 100 || so.Bytes != int64(len(payload)) {
		t.Fatalf("sender progress not complete: %+v", so)
	}
	if sr.LastReceived == nil || sr.LastReceived.Path != saved {
		t.Fatalf("lastReceived not recorded: %+v", sr.LastReceived)
	}
}

func TestNetSendFileTransferRejectWritesZeroBytes(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: downloadDir})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir()})
	srcPath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(srcPath, []byte("top secret payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), srcPath); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "offer pending", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept
	})
	if dirBytes(t, downloadDir) != 0 {
		t.Fatalf("bytes written before accept: %d", dirBytes(t, downloadDir))
	}
	if err := receiver.Respond(false); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "rejected on both sides", func() bool {
		sr, so := receiver.Status(), sender.Status()
		return sr.Incoming != nil && sr.Incoming.State == NetSendStateRejected && so.Outgoing != nil && so.Outgoing.State == NetSendStateRejected
	})
	if files := dirFiles(t, downloadDir); len(files) != 0 {
		t.Fatalf("reject must write zero files, found %v", files)
	}
	if dirBytes(t, downloadDir) != 0 {
		t.Fatalf("reject must write zero bytes")
	}
}

func TestNetSendTimeoutClosesWithZeroBytes(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: downloadDir, DecisionTimeout: 200 * time.Millisecond})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir(), DecisionTimeout: 200 * time.Millisecond})
	srcPath := filepath.Join(t.TempDir(), "slow.bin")
	if err := os.WriteFile(srcPath, bytes.Repeat([]byte{7}, 64*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), srcPath); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "timeout on receiver", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateTimeout
	})
	waitForNetSend(t, 5*time.Second, "timeout on sender", func() bool {
		out := sender.Status().Outgoing
		return out != nil && out.State == NetSendStateTimeout
	})
	if files := dirFiles(t, downloadDir); len(files) != 0 {
		t.Fatalf("timeout must write zero files, found %v", files)
	}
	// After a timeout the service must still be usable for a fresh transfer.
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), srcPath); err != nil {
		t.Fatalf("service unusable after timeout: %v", err)
	}
	waitForNetSend(t, 5*time.Second, "second offer pending", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept
	})
	_ = receiver.Respond(false)
}

func TestNetSendPINMismatchStopsBeforeTransfer(t *testing.T) {
	// Fake receiver that completes the handshake, reads the offer and answers
	// accept with a wrong PIN. The sender must abort without sending data.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	fakeDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			fakeDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		fc, _, pin, err := netSendHandshake(conn, false, netSendHello{Device: "Fake", OS: "linux", InstanceID: "fake"})
		if err != nil {
			fakeDone <- err
			return
		}
		kind, _, err := fc.ReadFrame(netSendMaxControlFrame)
		if err != nil || kind != netSendKindControl {
			fakeDone <- errors.New("no offer received")
			return
		}
		wrong := "000000"
		if pin == wrong {
			wrong = "000001"
		}
		payload, _ := json.Marshal(netSendDecision{Type: "decision", Accept: true, PIN: wrong})
		if err := fc.WriteFrame(netSendKindControl, payload); err != nil {
			fakeDone <- err
			return
		}
		// No data frame may follow: the next read should hit EOF/closed.
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		kind, body, err := fc.ReadFrame(netSendMaxDataFrame)
		if err == nil {
			fakeDone <- errors.New("sender transmitted data after PIN mismatch: " + string(body))
			return
		}
		_ = kind
		fakeDone <- nil
	}()

	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "windows", DownloadDir: t.TempDir()})
	srcPath := filepath.Join(t.TempDir(), "data.bin")
	if err := os.WriteFile(srcPath, bytes.Repeat([]byte{9}, 128*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(addr.Port)), srcPath); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "pin mismatch state", func() bool {
		out := sender.Status().Outgoing
		return out != nil && out.State == NetSendStatePINMismatch
	})
	select {
	case err := <-fakeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("fake receiver did not finish")
	}
}

func TestNetSendAESTamperDetection(t *testing.T) {
	var key [32]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	var other [32]byte
	copy(other[:], key[:])
	other[0] ^= 0xff

	makePair := func(recvKey [32]byte) (*netSendFrameConn, *netSendFrameConn) {
		a, b := net.Pipe()
		sender, err := newNetSendFrameConn(a, key, true)
		if err != nil {
			t.Fatal(err)
		}
		receiver, err := newNetSendFrameConn(b, recvKey, false)
		if err != nil {
			t.Fatal(err)
		}
		return sender, receiver
	}

	// Sanity: valid frame decrypts.
	sender, receiver := makePair(key)
	go func() { _ = sender.WriteFrame(netSendKindControl, []byte("hello")) }()
	kind, body, err := receiver.ReadFrame(1024)
	if err != nil || kind != netSendKindControl || string(body) != "hello" {
		t.Fatalf("valid frame failed: kind=%d body=%q err=%v", kind, body, err)
	}

	// Wrong key must fail authentication.
	sender, receiver = makePair(other)
	go func() { _ = sender.WriteFrame(netSendKindControl, []byte("hello")) }()
	if _, _, err := receiver.ReadFrame(1024); !errors.Is(err, ErrNetSendTampered) {
		t.Fatalf("wrong key should fail with ErrNetSendTampered, got %v", err)
	}

	// Flipping a ciphertext byte must fail authentication.
	a, b := net.Pipe()
	enc, _ := newNetSendFrameConn(a, key, true)
	dec, _ := newNetSendFrameConn(b, key, false)
	go func() {
		plain := []byte{netSendKindControl, 'h', 'i'}
		nonce := netSendNonce(netSendDirectionSenderToReceiver, 0)
		sealed := enc.gcm.Seal(nil, nonce, plain, netSendAAD)
		frame := append(append([]byte{}, nonce...), sealed...)
		frame[len(frame)-1] ^= 0x01
		buf := make([]byte, 4+len(frame))
		buf[0] = byte(len(frame) >> 24)
		buf[1] = byte(len(frame) >> 16)
		buf[2] = byte(len(frame) >> 8)
		buf[3] = byte(len(frame))
		copy(buf[4:], frame)
		_, _ = a.Write(buf)
	}()
	if _, _, err := dec.ReadFrame(1024); !errors.Is(err, ErrNetSendTampered) {
		t.Fatalf("tampered frame should fail with ErrNetSendTampered, got %v", err)
	}
}

func TestNetSendPathSanitization(t *testing.T) {
	valid := map[string]string{
		"report.pdf":      "report.pdf",
		"사진 (1).jpg":      "사진 (1).jpg",
		".gitignore":      ".gitignore",
		"archive.tar.gz":  "archive.tar.gz",
		"plain":           "plain",
		"white space.txt": "white space.txt",
	}
	for input, want := range valid {
		got, err := SanitizeNetSendFileName(input)
		if err != nil || got != want {
			t.Errorf("Sanitize(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"",
		"   ",
		".",
		"..",
		"../evil.txt",
		"../../evil.txt",
		"dir/evil.txt",
		`C:\evil.exe`,
		`..\..\evil.exe`,
		"evil\x00.txt",
		"line\nbreak.txt",
		strings.Repeat("a", 256),
	}
	for _, input := range invalid {
		if got, err := SanitizeNetSendFileName(input); err == nil {
			t.Errorf("Sanitize(%q) should fail, got %q", input, got)
		} else if !errors.Is(err, ErrNetSendInvalidName) {
			t.Errorf("Sanitize(%q) returned %v, want ErrNetSendInvalidName", input, err)
		}
	}
}

func TestNetSendUniquePathDuplicateNaming(t *testing.T) {
	dir := t.TempDir()
	first, err := UniqueNetSendPath(dir, "file.txt")
	if err != nil || first != filepath.Join(dir, "file.txt") {
		t.Fatalf("first path = %q, %v", first, err)
	}
	if err := os.WriteFile(first, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := UniqueNetSendPath(dir, "file.txt")
	if err != nil || second != filepath.Join(dir, "file (1).txt") {
		t.Fatalf("second path = %q, %v", second, err)
	}
	if err := os.WriteFile(second, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := UniqueNetSendPath(dir, "file.txt")
	if err != nil || third != filepath.Join(dir, "file (2).txt") {
		t.Fatalf("third path = %q, %v", third, err)
	}
	noExt, err := UniqueNetSendPath(dir, "notes")
	if err != nil || noExt != filepath.Join(dir, "notes") {
		t.Fatalf("no-ext path = %q, %v", noExt, err)
	}
	if err := os.WriteFile(noExt, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	noExt2, err := UniqueNetSendPath(dir, "notes")
	if err != nil || noExt2 != filepath.Join(dir, "notes (1)") {
		t.Fatalf("no-ext duplicate = %q, %v", noExt2, err)
	}
	if _, err := UniqueNetSendPath(dir, "../escape.txt"); !errors.Is(err, ErrNetSendInvalidName) {
		t.Fatalf("escape name should be rejected, got %v", err)
	}
}

func TestNetSendDuplicateNameOnReceiveKeepsBothFiles(t *testing.T) {
	downloadDir := t.TempDir()
	existing := filepath.Join(downloadDir, "photo.txt")
	if err := os.WriteFile(existing, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "windows", DownloadDir: downloadDir})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir()})
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "photo.txt")
	if err := os.WriteFile(src, []byte("replacement bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), src); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "offer", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept
	})
	if err := receiver.Respond(true); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "done", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateDone
	})
	saved := receiver.Status().Incoming.SavedPath
	if filepath.Base(saved) != "photo (1).txt" {
		t.Fatalf("duplicate should be saved as 'photo (1).txt', got %q", saved)
	}
	oldBytes, _ := os.ReadFile(existing)
	newBytes, _ := os.ReadFile(saved)
	if string(oldBytes) != "original" || string(newBytes) != "replacement bytes" {
		t.Fatalf("files mixed up: old=%q new=%q", oldBytes, newBytes)
	}
}

func TestNetSendRejectsTraversalOfferWithoutWriting(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: downloadDir})
	parent := filepath.Dir(downloadDir)
	escapePath := filepath.Join(parent, "evil.txt")
	_ = os.Remove(escapePath)

	fakeSend := func(name string) error {
		conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), 3*time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		fc, _, _, err := netSendHandshake(conn, true, netSendHello{Device: "Evil", OS: "linux", InstanceID: "evil"})
		if err != nil {
			return err
		}
		offer, _ := json.Marshal(netSendOffer{Type: "offer", Kind: "file", Name: name, Size: 4})
		if err := fc.WriteFrame(netSendKindControl, offer); err != nil {
			return err
		}
		kind, body, err := fc.ReadFrame(netSendMaxControlFrame)
		if err == nil {
			return errors.New("receiver unexpectedly answered the traversal offer: " + string(body))
		}
		_ = kind
		return nil
	}

	for _, bad := range []string{"../../evil.txt", `C:\evil.exe`, ""} {
		if err := fakeSend(bad); err != nil {
			t.Fatalf("fake send %q: %v", bad, err)
		}
	}
	if _, err := os.Stat(escapePath); err == nil {
		t.Fatal("traversal file escaped the download folder")
	}
	if files := dirFiles(t, downloadDir); len(files) != 0 {
		t.Fatalf("nothing may be written for rejected names: %v", files)
	}
	if in := receiver.Status().Incoming; in != nil {
		t.Fatalf("invalid offer must not become pending: %+v", in)
	}
}

func TestNetSendBeaconEncodeDecodeRoundTrip(t *testing.T) {
	beacon := NetSendBeacon{
		Magic:      NetSendDiscoveryMagic,
		App:        NetSendAppID,
		Protocol:   NetSendProtocolVersion,
		Device:     "Galaxy S24",
		OS:         "android",
		InstanceID: "a1b2c3d4e5f60718",
		Port:       53319,
	}
	data, err := EncodeNetSendBeacon(beacon)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := DecodeNetSendBeacon(data)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got != beacon {
		t.Fatalf("round trip mismatch: %+v != %+v", got, beacon)
	}

	malformed := [][]byte{
		nil,
		[]byte("not json"),
		[]byte(`{"magic":"WRONG","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":53319}`),
		[]byte(`{"magic":"NETSEND/1","app":"OtherApp","protocol":1,"device":"x","os":"linux","instanceId":"i","port":53319}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":2,"device":"x","os":"linux","instanceId":"i","port":53319}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":0}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":70000}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"","port":53319}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"","os":"linux","instanceId":"i","port":53319}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":53319,"extra":true}`),
		[]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":53319}{"x":1}`),
		append(data, ' '),
		bytes.Repeat([]byte{'A'}, 2000),
	}
	for i, packet := range malformed {
		if _, err := DecodeNetSendBeacon(packet); err == nil {
			t.Errorf("malformed packet #%d was accepted: %q", i, packet)
		}
	}
	if _, err := EncodeNetSendBeacon(NetSendBeacon{Magic: NetSendDiscoveryMagic, App: NetSendAppID, Protocol: 1, Device: "x", OS: "linux", InstanceID: "i", Port: 0}); err == nil {
		t.Error("Encode must validate port")
	}
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := pc.LocalAddr().(*net.UDPAddr).Port
	_ = pc.Close()
	return port
}

func TestNetSendDiscoveryUDPBeaconLoopback(t *testing.T) {
	port := freeUDPPort(t)
	peers := make(chan NetSendPeer, 8)
	self := NetSendBeacon{
		Magic:      NetSendDiscoveryMagic,
		App:        NetSendAppID,
		Protocol:   NetSendProtocolVersion,
		Device:     "Self",
		OS:         "linux",
		InstanceID: "self-instance",
		Port:       53319,
	}
	disc, err := startNetSendDiscovery(port, self, nil, func(p NetSendPeer) { peers <- p })
	if err != nil {
		t.Fatalf("start discovery: %v", err)
	}
	defer disc.Close()

	other, err := EncodeNetSendBeacon(NetSendBeacon{
		Magic:      NetSendDiscoveryMagic,
		App:        NetSendAppID,
		Protocol:   NetSendProtocolVersion,
		Device:     "Phone",
		OS:         "android",
		InstanceID: "other-instance",
		Port:       54000,
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatalf("dial udp: %v", err)
	}
	defer conn.Close()
	// Malformed packets first: they must be ignored.
	_, _ = conn.Write([]byte("garbage"))
	_, _ = conn.Write([]byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"x","os":"linux","instanceId":"i","port":99999}`))
	// Self beacon must be ignored too.
	selfPacket, _ := EncodeNetSendBeacon(self)
	_, _ = conn.Write(selfPacket)
	// The socket is already bound when startNetSendDiscovery returns, so the
	// kernel queues these datagrams until readLoop reads them.
	_, _ = conn.Write(other)

	select {
	case peer := <-peers:
		if peer.Name != "Phone" || peer.OS != "android" || peer.IP != "127.0.0.1" || peer.Port != 54000 {
			t.Fatalf("unexpected peer: %+v", peer)
		}
		if peer.InstanceID != "other-instance" || peer.Source != "lan" {
			t.Fatalf("peer metadata wrong: %+v", peer)
		}
		if peer.Key != "127.0.0.1:54000" {
			t.Fatalf("peer key should be ip:port, got %q", peer.Key)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not receive the loopback discovery beacon")
	}
	// Wait a moment to ensure the garbage and self packets never surface as
	// spurious peers (only the valid "Phone" beacon may appear).
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case peer := <-peers:
			if peer.Name != "Phone" || peer.InstanceID != "other-instance" {
				t.Fatalf("malformed or self beacon was accepted as peer: %+v", peer)
			}
		case <-deadline:
			return
		}
	}
}

func TestNetSendServiceDiscoveryRegistersPeer(t *testing.T) {
	// Full service-level discovery: a second service announces itself on the
	// loopback UDP port and must show up in the Status().Peers list.
	port := freeUDPPort(t)
	svc := NewNetSendService(NetSendConfig{DeviceName: "Desk", OS: "windows", ListenPort: -1, DiscoveryPort: port, DownloadDir: t.TempDir()})
	if err := svc.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer svc.Close()
	packet, err := EncodeNetSendBeacon(NetSendBeacon{Magic: NetSendDiscoveryMagic, App: NetSendAppID, Protocol: NetSendProtocolVersion, Device: "Friend", OS: "android", InstanceID: "friend-1", Port: 53319})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = conn.Write(packet)
		status := svc.Status()
		if len(status.Peers) == 1 && status.Peers[0].Name == "Friend" && status.Peers[0].IP == "127.0.0.1" && status.Peers[0].Port == 53319 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("discovered peer not in status: %+v", svc.Status().Peers)
}

func TestNetSendTextAcceptMatchesUTF8(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "android", DownloadDir: downloadDir})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "windows", DownloadDir: t.TempDir()})
	message := "안녕 서빈아! https://netmode.dpdns.org\nline 2 — emoji 🚀✨"

	if err := sender.SendText(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), message); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	var incoming *NetSendOfferView
	waitForNetSend(t, 5*time.Second, "text offer", func() bool {
		in := receiver.Status().Incoming
		incoming = in
		return in != nil && in.State == NetSendStateWaitingAccept
	})
	if incoming.Kind != NetSendKindText {
		t.Fatalf("offer kind = %q, want text", incoming.Kind)
	}
	if incoming.Text != "" {
		t.Fatalf("text must not be delivered before accept: %q", incoming.Text)
	}
	if incoming.Size != int64(len(message)) || incoming.Chars == 0 {
		t.Fatalf("offer size/chars wrong: %+v", incoming)
	}
	if incoming.FileName != "" {
		t.Fatalf("text offer should not carry a file name: %q", incoming.FileName)
	}
	var outgoing *NetSendOutgoingView
	waitForNetSend(t, 5*time.Second, "sender PIN", func() bool {
		out := sender.Status().Outgoing
		outgoing = out
		return out != nil && out.State == NetSendStateWaitingAccept && out.PIN != ""
	})
	if outgoing.Kind != NetSendKindText || outgoing.PIN != incoming.PIN {
		t.Fatalf("sender view wrong: %+v vs pin %s", outgoing, incoming.PIN)
	}
	if got := receiver.Status().Incoming.Text; got != "" {
		t.Fatalf("receiver text leaked before accept: %q", got)
	}
	if len(dirFiles(t, downloadDir)) != 0 {
		t.Fatal("text offer must not create files")
	}

	if err := receiver.Respond(true); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "text done on both sides", func() bool {
		rin, sout := receiver.Status().Incoming, sender.Status().Outgoing
		return rin != nil && rin.State == NetSendStateDone && sout != nil && sout.State == NetSendStateDone
	})
	rin := receiver.Status().Incoming
	if rin.Text != message {
		t.Fatalf("received text mismatch:\n got %q\nwant %q", rin.Text, message)
	}
	sout := sender.Status().Outgoing
	if sout.Text != message {
		t.Fatalf("sender text mismatch: %q", sout.Text)
	}
	if rin.SafeURL != "" {
		t.Fatalf("multi-line text must not be treated as a safe URL: %q", rin.SafeURL)
	}
	if len(dirFiles(t, downloadDir)) != 0 {
		t.Fatal("received text must stay in memory, not on disk")
	}

	// A pure https link becomes an explicit, tappable Open target.
	link := "https://netmode.dpdns.org/changelog"
	if err := sender.SendText(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), link); err != nil {
		t.Fatalf("SendText link: %v", err)
	}
	waitForNetSend(t, 5*time.Second, "link offer", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept && in.Kind == NetSendKindText
	})
	if err := receiver.Respond(true); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "link done", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateDone && in.Text == link
	})
	if got := receiver.Status().Incoming.SafeURL; got != link {
		t.Fatalf("safe URL = %q, want %q", got, link)
	}
}

func TestNetSendTextRejectSendsNothing(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: downloadDir})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir()})
	secret := "do not deliver this secret https://example.com"
	if err := sender.SendText(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), secret); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "text offer", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept && in.Kind == NetSendKindText
	})
	if err := receiver.Respond(false); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "text rejected on both sides", func() bool {
		rin, sout := receiver.Status().Incoming, sender.Status().Outgoing
		return rin != nil && rin.State == NetSendStateRejected && sout != nil && sout.State == NetSendStateRejected
	})
	rin := receiver.Status().Incoming
	if rin.Text != "" || rin.SafeURL != "" || rin.Bytes != 0 {
		t.Fatalf("rejected text leaked: %+v", rin)
	}
	if sout := sender.Status().Outgoing; sout.Text != "" {
		t.Fatalf("sender should not record text on rejection: %+v", sout)
	}
	if len(dirFiles(t, downloadDir)) != 0 || dirBytes(t, downloadDir) != 0 {
		t.Fatal("rejected text must not write anything to disk")
	}
}

func TestNetSendTextValidation(t *testing.T) {
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir()})
	if err := sender.SendText("127.0.0.1", "   "); err == nil {
		t.Fatal("blank text should be rejected")
	}
	if err := sender.SendText("127.0.0.1", strings.Repeat("a", NetSendMaxTextBytes+1)); err == nil {
		t.Fatal("oversized text should be rejected")
	}
	if err := sender.SendText("not an ip!!", "hi"); err == nil {
		t.Fatal("invalid target should be rejected")
	}
	if err := sender.SendText("127.0.0.1", string([]byte{0xff, 0xfe})); err == nil {
		t.Fatal("invalid UTF-8 should be rejected")
	}
}

func TestIsNetSendSafeURL(t *testing.T) {
	safe := []string{
		"https://netmode.dpdns.org",
		"http://192.168.0.5:8080/path?q=1#top",
		"  https://example.com/a  ",
	}
	for _, input := range safe {
		if got := IsNetSendSafeURL(input); got != strings.TrimSpace(input) {
			t.Errorf("IsNetSendSafeURL(%q) = %q, want accepted", input, got)
		}
	}
	unsafe := []string{
		"",
		"javascript:alert(1)",
		"ftp://example.com/file",
		"file:///etc/passwd",
		"http://",
		"https://",
		"https://example.com two words",
		"https://example.com\nsecond",
		"https://user@example.com/x",
		"hello world",
	}
	for _, input := range unsafe {
		if got := IsNetSendSafeURL(input); got != "" {
			t.Errorf("IsNetSendSafeURL(%q) = %q, want rejected", input, got)
		}
	}
}

func TestParseNetSendTarget(t *testing.T) {
	cases := []struct {
		raw    string
		host   string
		port   int
		hasErr bool
	}{
		{"10.8.0.3", "10.8.0.3", NetSendDefaultPort, false},
		{" 10.8.0.3:54000 ", "10.8.0.3", 54000, false},
		{"192.168.0.12", "192.168.0.12", NetSendDefaultPort, false},
		{"", "", 0, true},
		{"10.8.0.3:0", "", 0, true},
		{"10.8.0.3:99999", "", 0, true},
		{"10.8.0.3:abc", "", 0, true},
		{"http://10.8.0.3", "", 0, true},
		{"10.8.0.3 extra", "", 0, true},
		{"not!an!ip", "", 0, true},
	}
	for _, c := range cases {
		host, port, err := ParseNetSendTarget(c.raw)
		if c.hasErr {
			if err == nil {
				t.Errorf("ParseNetSendTarget(%q) should fail, got %s:%d", c.raw, host, port)
			}
			continue
		}
		if err != nil || host != c.host || port != c.port {
			t.Errorf("ParseNetSendTarget(%q) = %q, %d, %v; want %q, %d", c.raw, host, port, err, c.host, c.port)
		}
	}
}

func TestFormatNetSendPIN(t *testing.T) {
	if got := FormatNetSendPIN("048213"); got != "048 213" {
		t.Fatalf("FormatNetSendPIN = %q", got)
	}
	if got := FormatNetSendPIN("abc"); got != "abc" {
		t.Fatalf("FormatNetSendPIN short = %q", got)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	negative := n < 0
	if negative {
		n = -n
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}

func TestNetSendTruncatedStreamLeavesNoPartialFile(t *testing.T) {
	downloadDir := t.TempDir()
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: downloadDir, DecisionTimeout: 2 * time.Second})

	// Drive the receiver directly with a raw connection: complete the
	// handshake, offer 1 MiB, get accepted, send one chunk and drop.
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fc, _, _, err := netSendHandshake(conn, true, netSendHello{Device: "Flaky", OS: "linux", InstanceID: "flaky2"})
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	offer, _ := json.Marshal(netSendOffer{Type: "offer", Kind: "file", Name: "half.bin", Size: 1024 * 1024})
	if err := fc.WriteFrame(netSendKindControl, offer); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 3*time.Second, "offer pending", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateWaitingAccept
	})
	if err := receiver.Respond(true); err != nil {
		t.Fatal(err)
	}
	if err := fc.WriteFrame(netSendKindData, bytes.Repeat([]byte{0xAB}, NetSendChunkSize)); err != nil {
		t.Fatal(err)
	}
	// Confirm a temp part file exists only after accept.
	waitForNetSend(t, 3*time.Second, "partial received", func() bool {
		return dirBytes(t, downloadDir) >= int64(NetSendChunkSize)
	})
	// Drop the connection mid-stream (no done frame).
	_ = conn.Close()
	waitForNetSend(t, 3*time.Second, "receiver reports error", func() bool {
		in := receiver.Status().Incoming
		return in != nil && in.State == NetSendStateError
	})
	// The temporary .part file must be removed and no half.bin may exist.
	entries := dirFiles(t, downloadDir)
	if len(entries) != 0 {
		t.Fatalf("truncated transfer left files behind: %v", entries)
	}
	if dirBytes(t, downloadDir) != 0 {
		t.Fatalf("truncated transfer left %d bytes on disk", dirBytes(t, downloadDir))
	}
}

func TestNetSendOversizedAndTruncatedUDPBeaconsIgnored(t *testing.T) {
	port := freeUDPPort(t)
	peers := make(chan NetSendPeer, 4)
	self := NetSendBeacon{Magic: NetSendDiscoveryMagic, App: NetSendAppID, Protocol: NetSendProtocolVersion, Device: "Self", OS: "linux", InstanceID: "self-2", Port: 53319}
	disc, err := startNetSendDiscovery(port, self, nil, func(p NetSendPeer) { peers <- p })
	if err != nil {
		t.Fatal(err)
	}
	defer disc.Close()
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// A giant beacon (far beyond the 1024-byte limit) and a truncated JSON
	// beacon, followed by a valid beacon that must still be delivered.
	big := []byte(`{"magic":"NETSEND/1","app":"NetSend","protocol":1,"device":"` + strings.Repeat("A", 40*1024) + `","os":"linux","instanceId":"big","port":53319}`)
	_, _ = conn.Write(big)
	_, _ = conn.Write([]byte(`{"magic":"NETSEND/1","app":"NetSend"`))
	valid, _ := EncodeNetSendBeacon(NetSendBeacon{Magic: NetSendDiscoveryMagic, App: NetSendAppID, Protocol: NetSendProtocolVersion, Device: "Good", OS: "android", InstanceID: "good-1", Port: 53320})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = conn.Write(valid)
		select {
		case peer := <-peers:
			if peer.Name != "Good" || peer.Port != 53320 {
				t.Fatalf("unexpected peer: %+v", peer)
			}
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatal("service stopped processing beacons after malformed datagrams")
}

func TestNetSendCancelWhileWaitingForAnswer(t *testing.T) {
	receiver := startTestNetSend(t, NetSendConfig{DeviceName: "Receiver", OS: "linux", DownloadDir: t.TempDir(), DecisionTimeout: 30 * time.Second})
	sender := startTestNetSend(t, NetSendConfig{DeviceName: "Sender", OS: "linux", DownloadDir: t.TempDir(), DecisionTimeout: 30 * time.Second})
	src := filepath.Join(t.TempDir(), "cancel.bin")
	if err := os.WriteFile(src, bytes.Repeat([]byte{1}, 200*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(net.JoinHostPort("127.0.0.1", itoa(receiver.Status().Port)), src); err != nil {
		t.Fatal(err)
	}
	waitForNetSend(t, 5*time.Second, "waiting accept", func() bool {
		out := sender.Status().Outgoing
		return out != nil && out.State == NetSendStateWaitingAccept
	})
	sender.Cancel()
	waitForNetSend(t, 3*time.Second, "sender cancelled", func() bool {
		out := sender.Status().Outgoing
		return out != nil && out.State == NetSendStateCancelled
	})
	// The receiver is left with its offer card; declining cleans it up with
	// zero bytes written.
	_ = receiver.Respond(false)
	if files := dirFiles(t, receiver.Status().DownloadDir); len(files) != 0 {
		t.Fatalf("cancel wrote files: %v", files)
	}
}
