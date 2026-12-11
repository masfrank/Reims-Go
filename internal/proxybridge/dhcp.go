package proxybridge

import (
	"encoding/binary"
	"net"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/checksum"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

const (
	dhcpMagicCookie   uint32 = 0x63825363
	dhcpOpRequest     byte   = 1
	dhcpOpReply       byte   = 2
	dhcpMsgDiscover   byte   = 1
	dhcpMsgOffer      byte   = 2
	dhcpMsgRequest    byte   = 3
	dhcpMsgAck        byte   = 5
	dhcpMsgInform     byte   = 8
	dhcpLeaseDuration uint32 = 86400
)

func handleARPFrame(frame []byte, gwMAC net.HardwareAddr) (reply []byte, senderMAC net.HardwareAddr, fromGuest bool) {
	if len(frame) < header.EthernetMinimumSize+header.ARPSize {
		return nil, nil, false
	}
	eth := header.Ethernet(frame)
	arp := header.ARP(frame[header.EthernetMinimumSize:])
	if !arp.IsValid() {
		return nil, nil, false
	}
	senderIP := arp.ProtocolAddressSender()
	if len(senderIP) == 4 && senderIPEqual(senderIP, GuestIP.As4()) {
		senderMAC = net.HardwareAddr(append([]byte(nil), arp.HardwareAddressSender()...))
		fromGuest = true
	}
	if arp.Op() != header.ARPRequest {
		return nil, senderMAC, fromGuest
	}
	targetIP := arp.ProtocolAddressTarget()
	if !senderIPEqual(targetIP, GatewayIP.As4()) && !senderIPEqual(targetIP, DNSIP.As4()) {
		return nil, senderMAC, fromGuest
	}

	out := make([]byte, header.EthernetMinimumSize+header.ARPSize)
	header.Ethernet(out).Encode(&header.EthernetFields{
		SrcAddr: tcpip.LinkAddress(gwMAC),
		DstAddr: eth.SourceAddress(),
		Type:    header.ARPProtocolNumber,
	})
	resp := header.ARP(out[header.EthernetMinimumSize:])
	resp.SetIPv4OverEthernet()
	resp.SetOp(header.ARPReply)
	copy(resp.HardwareAddressSender(), gwMAC)
	copy(resp.ProtocolAddressSender(), targetIP)
	copy(resp.HardwareAddressTarget(), arp.HardwareAddressSender())
	copy(resp.ProtocolAddressTarget(), arp.ProtocolAddressSender())
	return out, senderMAC, fromGuest
}

func senderIPEqual(b []byte, target [4]byte) bool {
	return len(b) == 4 && b[0] == target[0] && b[1] == target[1] && b[2] == target[2] && b[3] == target[3]
}

func handleDHCPFrame(frame []byte, gwMAC net.HardwareAddr) []byte {
	ip := header.IPv4(frame[header.EthernetMinimumSize:])
	if !ip.IsValid(len(frame) - header.EthernetMinimumSize) {
		return nil
	}
	hlen := int(ip.HeaderLength())
	if len(frame) < header.EthernetMinimumSize+hlen+header.UDPMinimumSize {
		return nil
	}
	udp := header.UDP(frame[header.EthernetMinimumSize+hlen:])
	if udp.DestinationPort() != 67 {
		return nil
	}
	payload := udp.Payload()
	if len(payload) < 240 || payload[0] != dhcpOpRequest {
		return nil
	}
	if binary.BigEndian.Uint32(payload[236:240]) != dhcpMagicCookie {
		return nil
	}
	msgType := parseDHCPMessageType(payload[240:])
	var replyType byte
	switch msgType {
	case dhcpMsgDiscover:
		replyType = dhcpMsgOffer
	case dhcpMsgRequest, dhcpMsgInform:
		replyType = dhcpMsgAck
	default:
		return nil
	}

	clientMAC := payload[28:34]
	xid := payload[4:8]
	flags := binary.BigEndian.Uint16(payload[10:12])
	ciaddr := payload[12:16]

	opts := buildDHCPOptions(replyType)
	dhcpLen := 240 + len(opts)
	if dhcpLen < 300 {
		dhcpLen = 300
	}
	pkt := make([]byte, dhcpLen)
	pkt[0] = dhcpOpReply
	pkt[1] = 1
	pkt[2] = 6
	copy(pkt[4:8], xid)
	binary.BigEndian.PutUint16(pkt[10:12], flags)
	if msgType != dhcpMsgInform {
		copy(pkt[16:20], GuestIP.AsSlice())
		copy(pkt[20:24], GatewayIP.AsSlice())
	}
	copy(pkt[28:34], clientMAC)
	binary.BigEndian.PutUint32(pkt[236:240], dhcpMagicCookie)
	copy(pkt[240:], opts)

	var dstIP4 [4]byte
	var dstMAC net.HardwareAddr
	if flags&0x8000 != 0 {
		dstIP4 = [4]byte{255, 255, 255, 255}
		dstMAC = net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	} else if !(ciaddr[0] == 0 && ciaddr[1] == 0 && ciaddr[2] == 0 && ciaddr[3] == 0) {
		copy(dstIP4[:], ciaddr)
		dstMAC = net.HardwareAddr(clientMAC)
	} else {
		dstIP4 = GuestIP.As4()
		dstMAC = net.HardwareAddr(clientMAC)
	}
	return buildUDPv4EthernetFrame(gwMAC, dstMAC, GatewayIP.As4(), dstIP4, 67, 68, pkt)
}

func parseDHCPMessageType(opts []byte) byte {
	for i := 0; i < len(opts); {
		code := opts[i]
		if code == 255 {
			break
		}
		if code == 0 {
			i++
			continue
		}
		if i+1 >= len(opts) {
			break
		}
		l := int(opts[i+1])
		if i+2+l > len(opts) {
			break
		}
		if code == 53 && l == 1 {
			return opts[i+2]
		}
		i += 2 + l
	}
	return 0
}

func buildDHCPOptions(replyType byte) []byte {
	gw := GatewayIP.As4()
	mask := NetmaskIP.As4()
	dnsIP := DNSIP.As4()
	opts := make([]byte, 0, 48)
	opts = append(opts, 53, 1, replyType)
	opts = append(opts, 54, 4, gw[0], gw[1], gw[2], gw[3])
	opts = append(opts, 51, 4, byte((dhcpLeaseDuration>>24)&0xff), byte((dhcpLeaseDuration>>16)&0xff), byte((dhcpLeaseDuration>>8)&0xff), byte(dhcpLeaseDuration&0xff))
	opts = append(opts, 1, 4, mask[0], mask[1], mask[2], mask[3])
	opts = append(opts, 3, 4, gw[0], gw[1], gw[2], gw[3])
	opts = append(opts, 6, 4, dnsIP[0], dnsIP[1], dnsIP[2], dnsIP[3])
	opts = append(opts, 26, 2, byte((DefaultMTU>>8)&0xff), byte(DefaultMTU&0xff))
	opts = append(opts, 255)
	return opts
}

func buildUDPv4EthernetFrame(srcMAC, dstMAC net.HardwareAddr, srcIP, dstIP [4]byte, srcPort, dstPort uint16, payload []byte) []byte {
	udpLen := header.UDPMinimumSize + len(payload)
	ipLen := header.IPv4MinimumSize + udpLen
	frame := make([]byte, header.EthernetMinimumSize+ipLen)

	header.Ethernet(frame).Encode(&header.EthernetFields{
		SrcAddr: tcpip.LinkAddress(srcMAC),
		DstAddr: tcpip.LinkAddress(dstMAC),
		Type:    header.IPv4ProtocolNumber,
	})
	ip := header.IPv4(frame[header.EthernetMinimumSize:])
	srcAddr := tcpip.AddrFrom4(srcIP)
	dstAddr := tcpip.AddrFrom4(dstIP)
	ip.Encode(&header.IPv4Fields{
		TotalLength: uint16(ipLen),
		TTL:         64,
		Protocol:    uint8(header.UDPProtocolNumber),
		SrcAddr:     srcAddr,
		DstAddr:     dstAddr,
	})
	ip.SetChecksum(^ip.CalculateChecksum())

	udp := header.UDP(frame[header.EthernetMinimumSize+header.IPv4MinimumSize:])
	udp.Encode(&header.UDPFields{
		SrcPort: srcPort,
		DstPort: dstPort,
		Length:  uint16(udpLen),
	})
	copy(udp.Payload(), payload)
	xsum := header.PseudoHeaderChecksum(header.UDPProtocolNumber, srcAddr, dstAddr, uint16(udpLen))
	xsum = checksum.Checksum(payload, xsum)
	udp.SetChecksum(^udp.CalculateChecksum(xsum))
	return frame
}
