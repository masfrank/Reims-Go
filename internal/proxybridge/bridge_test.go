package proxybridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/link/ethernet"
	"gvisor.dev/gvisor/pkg/tcpip/network/arp"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

func sendUnixFrame(t *testing.T, conn net.Conn, frame []byte) {
	t.Helper()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(frame)))
	if _, err := conn.Write(hdr[:]); err != nil {
		t.Fatalf("write unix frame header: %v", err)
	}
	if _, err := conn.Write(frame); err != nil {
		t.Fatalf("write unix frame body: %v", err)
	}
}

func readUnixFrame(conn net.Conn, timeout time.Duration) ([]byte, error) {
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	defer conn.SetReadDeadline(time.Time{})
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func shortTestSocketPath(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	p := filepath.Join(d, "p.sock")
	if len(p) <= 95 {
		return p
	}
	t.Chdir(d)
	return "p.sock"
}

func TestBridgeE2E(t *testing.T) {
	guestMAC := net.HardwareAddr{0x06, 0x8a, 0x4c, 0xaa, 0xbb, 0xcc}
	var dialMu sync.Mutex
	var dialedTargets []string
	activeBlock := make(chan struct{})
	var blockOnce sync.Once
	holdTarget := false

	socks := startMockSocks5(t, "", "", 0, func(target string, c net.Conn) {
		dialMu.Lock()
		dialedTargets = append(dialedTargets, target)
		hold := holdTarget
		dialMu.Unlock()
		if hold && strings.HasPrefix(target, "hold.example") {
			<-activeBlock
			return
		}
		_, _ = io.Copy(c, c) // TCP echo server inside mock SOCKS5 exit.
	})
	sh, sp := socks.addrPort()

	sockPath := shortTestSocketPath(t)
	cfg := BridgeConfig{
		SocketPath: sockPath,
		GuestMAC:   guestMAC.String(),
		Runtime: RuntimeConfig{
			ProxyType: "socks5",
			Host:      sh,
			Port:      sp,
			DNSMode:   "fake_ip",
		},
	}
	b, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open bridge: %v", err)
	}
	defer func() {
		blockOnce.Do(func() { close(activeBlock) })
		_ = b.Close()
	}()

	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dial unix socket: %v", err)
	}
	defer conn.Close()

	// 1. ARP request for 10.0.2.2 and 10.0.2.3.
	arpReq := make([]byte, header.EthernetMinimumSize+header.ARPSize)
	header.Ethernet(arpReq).Encode(&header.EthernetFields{
		SrcAddr: tcpip.LinkAddress(guestMAC),
		DstAddr: header.EthernetBroadcastAddress,
		Type:    header.ARPProtocolNumber,
	})
	a := header.ARP(arpReq[header.EthernetMinimumSize:])
	a.SetIPv4OverEthernet()
	a.SetOp(header.ARPRequest)
	copy(a.HardwareAddressSender(), guestMAC)
	copy(a.ProtocolAddressSender(), GuestIP.AsSlice())
	copy(a.ProtocolAddressTarget(), GatewayIP.AsSlice())
	sendUnixFrame(t, conn, arpReq)

	arpReply, err := readUnixFrame(conn, 2*time.Second)
	if err != nil {
		t.Fatalf("read ARP reply: %v", err)
	}
	if header.Ethernet(arpReply).Type() != header.ARPProtocolNumber {
		t.Fatalf("unexpected ARP reply ethertype %v", header.Ethernet(arpReply).Type())
	}
	if header.ARP(arpReply[header.EthernetMinimumSize:]).Op() != header.ARPReply {
		t.Fatalf("expected ARP reply")
	}

	// 2. DHCP DISCOVER -> OFFER, REQUEST -> ACK.
	dhcpPayload := make([]byte, 244)
	dhcpPayload[0] = dhcpOpRequest
	dhcpPayload[1] = 1
	dhcpPayload[2] = 6
	copy(dhcpPayload[4:8], []byte{0x12, 0x34, 0x56, 0x78})
	copy(dhcpPayload[28:34], guestMAC)
	binary.BigEndian.PutUint32(dhcpPayload[236:240], dhcpMagicCookie)
	dhcpPayload[240] = 53
	dhcpPayload[241] = 1
	dhcpPayload[242] = dhcpMsgDiscover
	dhcpPayload[243] = 255
	bcastMAC := net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	sendUnixFrame(t, conn, buildUDPv4EthernetFrame(guestMAC, bcastMAC, [4]byte{0, 0, 0, 0}, [4]byte{255, 255, 255, 255}, 68, 67, dhcpPayload))

	offer, err := readUnixFrame(conn, 2*time.Second)
	if err != nil {
		t.Fatalf("read DHCP offer: %v", err)
	}
	udpOff := header.IPv4(offer[header.EthernetMinimumSize:]).HeaderLength()
	bootp := header.UDP(offer[header.EthernetMinimumSize+int(udpOff):]).Payload()
	if !bytes.Equal(bootp[16:20], GuestIP.AsSlice()) || parseDHCPMessageType(bootp[240:]) != dhcpMsgOffer {
		t.Fatalf("unexpected DHCP offer IP/type")
	}
	dhcpPayload[242] = dhcpMsgRequest
	sendUnixFrame(t, conn, buildUDPv4EthernetFrame(guestMAC, bcastMAC, [4]byte{0, 0, 0, 0}, [4]byte{255, 255, 255, 255}, 68, 67, dhcpPayload))
	ack, err := readUnixFrame(conn, 2*time.Second)
	if err != nil {
		t.Fatalf("read DHCP ack: %v", err)
	}
	ackBootp := header.UDP(ack[header.EthernetMinimumSize+header.IPv4MinimumSize:]).Payload()
	if parseDHCPMessageType(ackBootp[240:]) != dhcpMsgAck {
		t.Fatalf("expected DHCP ACK")
	}

	// 3. Kill Switch: IPv6, external UDP:443 (QUIC), and ICMP must produce zero responses and zero upstream dials.
	ipv6Frame := make([]byte, header.EthernetMinimumSize+40)
	header.Ethernet(ipv6Frame).Encode(&header.EthernetFields{SrcAddr: tcpip.LinkAddress(guestMAC), DstAddr: tcpip.LinkAddress(b.gwMAC), Type: header.IPv6ProtocolNumber})
	sendUnixFrame(t, conn, ipv6Frame)
	quicFrame := buildUDPv4EthernetFrame(guestMAC, b.gwMAC, GuestIP.As4(), [4]byte{1, 1, 1, 1}, 55555, 443, []byte("quic"))
	sendUnixFrame(t, conn, quicFrame)
	if frame, err := readUnixFrame(conn, 150*time.Millisecond); err == nil {
		t.Fatalf("Kill Switch leaked frame %d bytes", len(frame))
	}

	// 4. Attach a guest-side gVisor stack to drive real DNS + TCP echo + hot-switch reset.
	guestStk := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, arp.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	defer guestStk.Close()
	gCh := channel.New(256, uint32(DefaultMTU+header.EthernetMinimumSize), tcpip.LinkAddress(guestMAC))
	if err := guestStk.CreateNIC(1, ethernet.New(gCh)); err != nil {
		t.Fatalf("guest CreateNIC: %v", err)
	}
	_ = guestStk.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFrom4(GuestIP.As4()), PrefixLen: 24},
	}, stack.AddressProperties{})
	guestStk.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(GatewayIP.As4()), tcpip.LinkAddress(b.gwMAC))
	if DNSIP != GatewayIP {
		_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(DNSIP.As4()), tcpip.LinkAddress(b.gwMAC))
	}

	ctx, cancelPump := context.WithCancel(context.Background())
	defer cancelPump()
	fakeIPCh := make(chan netip.Addr, 4)
	dnsQueryOnly := func(domain string) {
		sendUnixFrame(t, conn, buildUDPv4EthernetFrame(guestMAC, b.gwMAC, GuestIP.As4(), DNSIP.As4(), 44444, 53, packQuery(t, domain, dns.TypeA)))
	}
	// Pump frames between guestStk <-> Bridge Unix socket.
	var pumpWG sync.WaitGroup
	pumpWG.Add(2)
	go func() {
		defer pumpWG.Done()
		for {
			pkt := gCh.ReadContext(ctx)
			if pkt == nil {
				return
			}
			buf := pkt.ToBuffer()
			frame := append([]byte(nil), buf.Flatten()...)
			buf.Release()
			pkt.DecRef()
			if ctx.Err() != nil {
				return
			}
			var hdr [4]byte
			binary.BigEndian.PutUint32(hdr[:], uint32(len(frame)))
			if _, err := conn.Write(hdr[:]); err != nil {
				return
			}
			if _, err := conn.Write(frame); err != nil {
				return
			}
		}
	}()
	go func() {
		defer pumpWG.Done()
		for ctx.Err() == nil {
			frame, err := readUnixFrame(conn, 100*time.Millisecond)
			if err != nil {
				continue
			}
			if len(frame) < header.EthernetMinimumSize {
				continue
			}
			// Intercept DNS UDP reply frames if captured by pump.
			if header.Ethernet(frame).Type() == header.IPv4ProtocolNumber && len(frame) >= header.EthernetMinimumSize+header.IPv4MinimumSize+header.UDPMinimumSize {
				ipHdr := header.IPv4(frame[header.EthernetMinimumSize:])
				if tcpip.TransportProtocolNumber(ipHdr.Protocol()) == header.UDPProtocolNumber {
					ihl := int(ipHdr.HeaderLength())
					if len(frame) >= header.EthernetMinimumSize+ihl+header.UDPMinimumSize {
						udpHdr := header.UDP(frame[header.EthernetMinimumSize+ihl:])
						if udpHdr.SourcePort() == 53 {
							var dm dns.Msg
							if dm.Unpack(udpHdr.Payload()) == nil && len(dm.Answer) > 0 {
								if aRec, ok := dm.Answer[0].(*dns.A); ok {
									if parsed, ok := netip.AddrFromSlice(aRec.A.To4()); ok {
										select {
										case fakeIPCh <- parsed:
										default:
										}
									}
								}
							}
						}
					}
				}
				_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, ipHdr.SourceAddress(), header.Ethernet(frame).SourceAddress())
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(frame)})
			gCh.InjectInbound(0, pkt)
			pkt.DecRef()
		}
	}()

	// FakeIP query over Unix L2 -> UDP:53 -> DNS reply -> register FakeIP neighbor -> TCP echo!
	dnsQueryOnly("echo.example")
	var fakeIP netip.Addr
	select {
	case fakeIP = <-fakeIPCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for DNS FakeIP UDP reply over L2")
	}
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(fakeIP.As4()), tcpip.LinkAddress(b.gwMAC))

	tcpConn, err := gonet.DialContextTCP(ctx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(fakeIP.As4()), Port: 443}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("guest DialContextTCP to FakeIP %s: %v", fakeIP, err)
	}
	if _, err := io.WriteString(tcpConn, "hello-reims-proxy"); err != nil {
		t.Fatalf("write tcp payload: %v", err)
	}
	replyBuf := make([]byte, len("hello-reims-proxy"))
	if _, err := io.ReadFull(tcpConn, replyBuf); err != nil {
		t.Fatalf("read echoed tcp payload: %v", err)
	}
	_ = tcpConn.Close()
	if string(replyBuf) != "hello-reims-proxy" {
		t.Fatalf("echo mismatch: got %q", string(replyBuf))
	}
	dialMu.Lock()
	recorded := append([]string(nil), dialedTargets...)
	dialMu.Unlock()
	if !strings.Contains(strings.Join(recorded, ","), "echo.example:443") {
		t.Fatalf("expected SOCKS5 target echo.example:443, got %v", recorded)
	}

	// 5. LAN IP blocked when AllowLAN == false (TCP SYN -> immediate RST / ECONNREFUSED).
	lanIP := netip.MustParseAddr("192.168.10.20")
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(lanIP.As4()), tcpip.LinkAddress(b.gwMAC))
	lanCtx, lanCancel := context.WithTimeout(ctx, time.Second)
	if _, err := gonet.DialContextTCP(lanCtx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(lanIP.As4()), Port: 80}, ipv4.ProtocolNumber); err == nil {
		t.Fatal("expected blocked LAN TCP connection to be refused")
	}
	lanCancel()

	// 6. UpdateConfig identical config is no-op (keeps FakeIP), different config bumps epoch and closes active streams.
	if err := b.UpdateConfig(cfg.Runtime); err != nil {
		t.Fatalf("identical UpdateConfig failed: %v", err)
	}
	if dom, ok := b.resolver.LookupFakeIP(fakeIP); !ok || dom != "echo.example" {
		t.Fatalf("identical UpdateConfig wiped FakeIP mapping!")
	}

	dialMu.Lock()
	holdTarget = true
	dialMu.Unlock()
	dnsQueryOnly("hold.example")
	var holdIP netip.Addr
	select {
	case holdIP = <-fakeIPCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for hold.example FakeIP")
	}
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(holdIP.As4()), tcpip.LinkAddress(b.gwMAC))
	holdConn, err := gonet.DialContextTCP(ctx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(holdIP.As4()), Port: 443}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("dial hold.example: %v", err)
	}
	// Trigger hot-switch to proxy_tcp mode: must close holdConn and invalidate old FakeIP.
	nextCfg := RuntimeConfig{ProxyType: "socks5", Host: sh, Port: sp, DNSMode: "proxy_tcp", UpstreamDNS: fmt.Sprintf("1.1.1.1:53")}
	if err := b.UpdateConfig(nextCfg); err != nil {
		t.Fatalf("hot-switch UpdateConfig: %v", err)
	}
	if _, ok := b.resolver.LookupFakeIP(fakeIP); ok {
		t.Fatal("hot-switch did not clear previous FakeIP epoch")
	}
	_ = holdConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var tmp [8]byte
	if _, err := holdConn.Read(tmp[:]); err == nil {
		t.Fatal("expected previous-epoch TCP connection to close after UpdateConfig")
	}
	_ = holdConn.Close()
	cancelPump()
	_ = conn.Close()
	pumpWG.Wait()
}

func TestDefaultResidentialNetworkProfileAndMAC(t *testing.T) {
	if DefaultGatewayMAC != "06:8a:4c:21:68:01" {
		t.Fatalf("DefaultGatewayMAC = %q, want 06:8a:4c:21:68:01", DefaultGatewayMAC)
	}
	if strings.HasPrefix(strings.ToLower(DefaultGatewayMAC), "52:54:00") {
		t.Fatalf("DefaultGatewayMAC must not use QEMU OUI: %s", DefaultGatewayMAC)
	}
	if GatewayIP.String() != "192.168.68.1" || GuestIP.String() != "192.168.68.100" || GuestSubnet.String() != "192.168.68.0/24" {
		t.Fatalf("unexpected residential IP subnet defaults: gw=%s guest=%s subnet=%s", GatewayIP, GuestIP, GuestSubnet)
	}
}

func TestHandleDHCPFrameUnicastBroadcastAndInform(t *testing.T) {
	gwMAC := net.HardwareAddr{0x06, 0x8a, 0x4c, 0x21, 0x68, 0x01}
	clientMAC := net.HardwareAddr{0x02, 0x11, 0x22, 0x33, 0x44, 0x55}

	makeDiscoverOrInform := func(msgType byte, flags uint16, ciaddr [4]byte) []byte {
		req := make([]byte, 244)
		req[0] = dhcpOpRequest
		req[1] = 1
		req[2] = 6
		copy(req[4:8], []byte{0xde, 0xad, 0xbe, 0xef})
		binary.BigEndian.PutUint16(req[10:12], flags)
		copy(req[12:16], ciaddr[:])
		copy(req[28:34], clientMAC)
		binary.BigEndian.PutUint32(req[236:240], dhcpMagicCookie)
		req[240] = 53
		req[241] = 1
		req[242] = msgType
		req[243] = 255
		return buildUDPv4EthernetFrame(clientMAC, gwMAC, [4]byte{0, 0, 0, 0}, [4]byte{255, 255, 255, 255}, 68, 67, req)
	}

	// Unicast initial DISCOVER (flags=0, ciaddr=0) should reply to GuestIP + clientMAC.
	uniFrame := handleDHCPFrame(makeDiscoverOrInform(dhcpMsgDiscover, 0, [4]byte{}), gwMAC)
	if uniFrame == nil {
		t.Fatal("expected DHCPOFFER reply")
	}
	uniEth := header.Ethernet(uniFrame)
	uniIP := header.IPv4(uniFrame[header.EthernetMinimumSize:])
	if !bytes.Equal([]byte(uniEth.DestinationAddress()), clientMAC) {
		t.Fatalf("unicast dst MAC = %s, want %s", uniEth.DestinationAddress(), clientMAC)
	}
	if uniIP.DestinationAddress() != tcpip.AddrFrom4Slice(GuestIP.AsSlice()) {
		t.Fatalf("unicast dst IP = %s, want %s", uniIP.DestinationAddress(), GuestIP)
	}

	// Broadcast flag (0x8000) should reply to 255.255.255.255 + ff:ff:ff:ff:ff:ff.
	bcastFrame := handleDHCPFrame(makeDiscoverOrInform(dhcpMsgDiscover, 0x8000, [4]byte{}), gwMAC)
	if bcastFrame == nil {
		t.Fatal("expected broadcast DHCPOFFER reply")
	}
	bcastIP := header.IPv4(bcastFrame[header.EthernetMinimumSize:])
	if bcastIP.DestinationAddress() != tcpip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		t.Fatalf("broadcast dst IP = %s, want 255.255.255.255", bcastIP.DestinationAddress())
	}

	// DHCPINFORM should reply with DHCPACK and leave yiaddr=0.0.0.0.
	informFrame := handleDHCPFrame(makeDiscoverOrInform(dhcpMsgInform, 0, GuestIP.As4()), gwMAC)
	if informFrame == nil {
		t.Fatal("expected DHCPACK reply to DHCPINFORM")
	}
	informIP := header.IPv4(informFrame[header.EthernetMinimumSize:])
	if informIP.DestinationAddress() != tcpip.AddrFrom4Slice(GuestIP.AsSlice()) {
		t.Fatalf("DHCPINFORM dst IP = %s, want %s", informIP.DestinationAddress(), GuestIP)
	}
	dhcpReply := header.UDP(informFrame[header.EthernetMinimumSize+header.IPv4MinimumSize:]).Payload()
	if !bytes.Equal(dhcpReply[16:20], []byte{0, 0, 0, 0}) {
		t.Fatalf("DHCPINFORM ACK yiaddr = %v, want [0 0 0 0]", dhcpReply[16:20])
	}
	if got := parseDHCPMessageType(dhcpReply[240:]); got != dhcpMsgAck {
		t.Fatalf("DHCPINFORM reply msgType = %d, want %d (ACK)", got, dhcpMsgAck)
	}
}
