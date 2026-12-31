package tunnel

import (
	"encoding/binary"
	"net"
)

// udpDNSPacket describes a parsed DNS-over-UDP packet coming from the TUN.
type udpDNSPacket struct {
	ipVersion int
	srcIP     net.IP
	dstIP     net.IP
	srcPort   uint16
	dstPort   uint16
	payload   []byte
}

// parseUDPDNSPacket extracts a UDP datagram addressed to port 53 from an IPv4
// or IPv6 packet. It returns false for anything that is not a complete,
// unfragmented UDP/53 packet.
func parseUDPDNSPacket(pkt []byte) (udpDNSPacket, bool) {
	var out udpDNSPacket
	if len(pkt) < 20 {
		return out, false
	}
	switch pkt[0] >> 4 {
	case 4:
		ihl := int(pkt[0]&0x0F) * 4
		if ihl < 20 || ihl+8 > len(pkt) {
			return out, false
		}
		totalLen := int(binary.BigEndian.Uint16(pkt[2:4]))
		if totalLen < ihl+8 || totalLen > len(pkt) {
			totalLen = len(pkt)
		}
		if pkt[9] != 17 { // UDP
			return out, false
		}
		frag := binary.BigEndian.Uint16(pkt[6:8])
		if frag&0x1FFF != 0 { // non-first fragment has no UDP header
			return out, false
		}
		udp := pkt[ihl:totalLen]
		if len(udp) < 8 {
			return out, false
		}
		out.ipVersion = 4
		out.srcIP = net.IPv4(pkt[12], pkt[13], pkt[14], pkt[15]).To4()
		out.dstIP = net.IPv4(pkt[16], pkt[17], pkt[18], pkt[19]).To4()
		out.srcPort = binary.BigEndian.Uint16(udp[0:2])
		out.dstPort = binary.BigEndian.Uint16(udp[2:4])
		udpLen := int(binary.BigEndian.Uint16(udp[4:6]))
		if udpLen < 8 || udpLen > len(udp) {
			udpLen = len(udp)
		}
		out.payload = udp[8:udpLen]
		return out, out.dstPort == 53
	case 6:
		if len(pkt) < 40+8 {
			return out, false
		}
		payloadLen := int(binary.BigEndian.Uint16(pkt[4:6]))
		if payloadLen == 0 || payloadLen > len(pkt)-40 {
			payloadLen = len(pkt) - 40
		}
		if pkt[6] != 17 { // next header UDP (extension headers are not handled here)
			return out, false
		}
		udp := pkt[40 : 40+payloadLen]
		if len(udp) < 8 {
			return out, false
		}
		out.ipVersion = 6
		out.srcIP = append(net.IP(nil), pkt[8:24]...)
		out.dstIP = append(net.IP(nil), pkt[24:40]...)
		out.srcPort = binary.BigEndian.Uint16(udp[0:2])
		out.dstPort = binary.BigEndian.Uint16(udp[2:4])
		udpLen := int(binary.BigEndian.Uint16(udp[4:6]))
		if udpLen < 8 || udpLen > len(udp) {
			udpLen = len(udp)
		}
		out.payload = udp[8:udpLen]
		return out, out.dstPort == 53
	default:
		return out, false
	}
}

// buildUDPDNSPacket builds the IP/UDP response packet that carries dnsResp
// back to the client described by query.
func buildUDPDNSPacket(query udpDNSPacket, dnsResp []byte) []byte {
	if query.ipVersion == 6 {
		return buildIPv6UDPResponse(query, dnsResp)
	}
	return buildIPv4UDPResponse(query, dnsResp)
}

func buildIPv4UDPResponse(query udpDNSPacket, dnsResp []byte) []byte {
	src := query.dstIP
	dst := query.srcIP
	if len(src) != 4 {
		src = net.IPv4(10, 0, 0, 2).To4()
	}
	if len(dst) != 4 {
		dst = net.IPv4(10, 0, 0, 1).To4()
	}
	total := 20 + 8 + len(dnsResp)
	pkt := make([]byte, total)
	pkt[0] = 0x45
	pkt[1] = 0x00
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	binary.BigEndian.PutUint16(pkt[4:6], 0)
	binary.BigEndian.PutUint16(pkt[6:8], 0x4000) // don't fragment
	pkt[8] = 64
	pkt[9] = 17
	copy(pkt[12:16], src.To4())
	copy(pkt[16:20], dst.To4())
	binary.BigEndian.PutUint16(pkt[10:12], checksum16(pkt[:20]))

	udp := pkt[20:]
	binary.BigEndian.PutUint16(udp[0:2], 53)
	binary.BigEndian.PutUint16(udp[2:4], query.srcPort)
	binary.BigEndian.PutUint16(udp[4:6], uint16(8+len(dnsResp)))
	copy(udp[8:], dnsResp)

	var pseudo [12]byte
	copy(pseudo[0:4], src.To4())
	copy(pseudo[4:8], dst.To4())
	pseudo[8] = 0
	pseudo[9] = 17
	binary.BigEndian.PutUint16(pseudo[10:12], uint16(8+len(dnsResp)))
	sum := checksumAdd(0, pseudo[:])
	sum = checksumAdd(sum, udp)
	cs := checksumFinish(sum)
	if cs == 0 {
		cs = 0xFFFF
	}
	binary.BigEndian.PutUint16(udp[6:8], cs)
	return pkt
}

func buildIPv6UDPResponse(query udpDNSPacket, dnsResp []byte) []byte {
	src := query.dstIP
	dst := query.srcIP
	if len(src) != 16 {
		src = make(net.IP, 16)
	}
	if len(dst) != 16 {
		dst = make(net.IP, 16)
	}
	payloadLen := 8 + len(dnsResp)
	pkt := make([]byte, 40+payloadLen)
	pkt[0] = 0x60
	binary.BigEndian.PutUint16(pkt[4:6], uint16(payloadLen))
	pkt[6] = 17
	pkt[7] = 64
	copy(pkt[8:24], src.To16())
	copy(pkt[24:40], dst.To16())

	udp := pkt[40:]
	binary.BigEndian.PutUint16(udp[0:2], 53)
	binary.BigEndian.PutUint16(udp[2:4], query.srcPort)
	binary.BigEndian.PutUint16(udp[4:6], uint16(payloadLen))
	copy(udp[8:], dnsResp)

	var pseudo [40]byte
	copy(pseudo[0:16], src.To16())
	copy(pseudo[16:32], dst.To16())
	binary.BigEndian.PutUint32(pseudo[32:36], uint32(payloadLen))
	pseudo[39] = 17
	sum := checksumAdd(0, pseudo[:])
	sum = checksumAdd(sum, udp)
	cs := checksumFinish(sum)
	if cs == 0 {
		cs = 0xFFFF
	}
	binary.BigEndian.PutUint16(udp[6:8], cs)
	return pkt
}

func checksum16(data []byte) uint16 {
	return checksumFinish(checksumAdd(0, data))
}

func checksumAdd(sum uint32, data []byte) uint32 {
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	return sum
}

func checksumFinish(sum uint32) uint16 {
	for sum>>16 != 0 {
		sum = (sum & 0xFFFF) + (sum >> 16)
	}
	return ^uint16(sum)
}

// dnsQuestionEnd returns the offset just past the first question in a DNS
// message.
func dnsQuestionEnd(msg []byte) (int, bool) {
	if len(msg) < 12 {
		return 0, false
	}
	qd := binary.BigEndian.Uint16(msg[4:6])
	if qd == 0 {
		return 12, true
	}
	pos := 12
	for {
		if pos >= len(msg) {
			return 0, false
		}
		length := int(msg[pos])
		if length == 0 {
			pos++
			break
		}
		if length&0xC0 == 0xC0 {
			pos += 2
			break
		}
		if length&0xC0 != 0 || pos+1+length > len(msg) {
			return 0, false
		}
		pos += 1 + length
	}
	if pos+4 > len(msg) {
		return 0, false
	}
	return pos + 4, true
}

// truncateDNSResponse returns a TC-marked DNS response carrying only the
// question section, telling the client to retry over TCP.
func truncateDNSResponse(resp []byte) []byte {
	if len(resp) < 12 {
		return resp
	}
	end, ok := dnsQuestionEnd(resp)
	if !ok || end > len(resp) {
		return resp
	}
	out := make([]byte, 12, end)
	copy(out, resp[:12])
	out[2] |= 0x02 // TC
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, resp[12:end]...)
	return out
}

// servfailResponse builds a SERVFAIL (rcode 2) reply for query.
func servfailResponse(query []byte) []byte {
	if len(query) < 12 {
		return nil
	}
	end, ok := dnsQuestionEnd(query)
	if !ok {
		return nil
	}
	out := make([]byte, 12, end)
	copy(out, query[:12])
	out[2] = 0x80 | (query[2] & 0x79) // QR + keep opcode/RD
	out[3] = (query[3] & 0xF0) | 2    // SERVFAIL
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, query[12:end]...)
	return out
}
