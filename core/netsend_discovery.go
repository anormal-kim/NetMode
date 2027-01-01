package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"
)

// netSendDiscovery broadcasts this device's NetSend beacon over UDP and
// collects beacons from other devices on the same network.
//
// It sends to the subnet broadcast address, the limited broadcast address
// (255.255.255.255) and the multicast group 224.0.0.251 on
// NetSendDiscoveryPort. Receiving uses a wildcard UDP socket with
// SO_REUSEADDR/SO_BROADCAST so several programs (and tests) can share it.
type netSendDiscovery struct {
	port   int
	self   NetSendBeacon
	packet []byte
	conn   *net.UDPConn
	onPeer func(NetSendPeer)

	stop      chan struct{}
	done      chan struct{}
	sendDone  chan struct{}
	closeOnce sync.Once
}

func startNetSendDiscovery(port int, self NetSendBeacon, protect func(int) bool, onPeer func(NetSendPeer)) (*netSendDiscovery, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("netsend: invalid discovery port")
	}
	packet, err := EncodeNetSendBeacon(self)
	if err != nil {
		return nil, err
	}
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				if protect != nil && !protect(int(fd)) {
					sockErr = errProtectRejected
					return
				}
				if e := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); e != nil {
					sockErr = e
					return
				}
				_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_BROADCAST, 1)
			}); err != nil {
				return err
			}
			return sockErr
		},
	}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return nil, err
	}
	udp, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, errors.New("netsend: discovery socket is not UDP")
	}
	d := &netSendDiscovery{
		port:     port,
		self:     self,
		packet:   packet,
		conn:     udp,
		onPeer:   onPeer,
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		sendDone: make(chan struct{}),
	}
	go d.readLoop()
	go d.broadcastLoop()
	return d, nil
}

// broadcastLoop announces this device immediately and then every 2 seconds.
func (d *netSendDiscovery) broadcastLoop() {
	defer close(d.sendDone)
	d.Broadcast()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-ticker.C:
			d.Broadcast()
		}
	}
}

// Broadcast sends the beacon to every local broadcast target. Failures on
// individual interfaces (for example a VPN interface without broadcast) are
// ignored; at least one reachable network usually succeeds.
func (d *netSendDiscovery) Broadcast() {
	targets := netSendBroadcastTargets(d.port)
	for _, addr := range targets {
		_, _ = d.conn.WriteToUDP(d.packet, addr)
	}
}

func netSendBroadcastTargets(port int) []*net.UDPAddr {
	targets := []*net.UDPAddr{
		{IP: net.IPv4(255, 255, 255, 255), Port: port},
		{IP: net.ParseIP(NetSendDiscoveryGroup), Port: port},
	}
	seen := map[string]bool{"255.255.255.255": true, NetSendDiscoveryGroup: true}
	ifaces, err := net.Interfaces()
	if err != nil {
		return targets
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() {
				continue
			}
			mask := ipNet.Mask
			if len(mask) == 16 {
				mask = mask[12:]
			}
			if len(mask) != 4 {
				continue
			}
			bcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				bcast[i] = ip4[i] | ^mask[i]
			}
			key := bcast.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			targets = append(targets, &net.UDPAddr{IP: bcast, Port: port})
		}
	}
	return targets
}

func (d *netSendDiscovery) readLoop() {
	defer close(d.done)
	buf := make([]byte, 1500)
	for {
		_ = d.conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, src, err := d.conn.ReadFromUDP(buf)
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				select {
				case <-d.stop:
					return
				default:
					continue
				}
			}
			select {
			case <-d.stop:
				return
			default:
				continue
			}
		}
		if src == nil {
			continue
		}
		d.HandlePacket(buf[:n], src.IP.String())
	}
}

// HandlePacket parses one received datagram and reports a valid peer. Beacons
// from this device itself are ignored.
func (d *netSendDiscovery) HandlePacket(data []byte, srcIP string) {
	beacon, err := DecodeNetSendBeacon(data)
	if err != nil {
		return
	}
	if beacon.InstanceID == d.self.InstanceID {
		return
	}
	if srcIP == "" {
		return
	}
	if ip := net.ParseIP(srcIP); ip != nil && ip.IsLoopback() && net.ParseIP(beacon.Device) == nil {
		// Loopback packets are valid for local tests and self-reflection.
	}
	peer := NetSendPeer{
		Name:       beacon.Device,
		OS:         beacon.OS,
		IP:         srcIP,
		Port:       beacon.Port,
		InstanceID: beacon.InstanceID,
		Source:     "lan",
		Key:        net.JoinHostPort(srcIP, fmt.Sprintf("%d", beacon.Port)),
		LastSeen:   time.Now().UnixMilli(),
	}
	if d.onPeer != nil {
		d.onPeer(peer)
	}
}

// BroadcastTo sends the beacon to one explicit address (used by tests and by
// the "scan again" action on loopback).
func (d *netSendDiscovery) BroadcastTo(addr string) error {
	udpAddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return err
	}
	_, err = d.conn.WriteToUDP(d.packet, udpAddr)
	return err
}

func (d *netSendDiscovery) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		close(d.stop)
		_ = d.conn.Close()
		<-d.done
		<-d.sendDone
	})
}
