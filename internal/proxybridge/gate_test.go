package proxybridge

import (
	"context"
	"encoding/binary"
	"io"
	"net"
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

func TestBridgeGateLeaseControlAndKillSwitchProbe(t *testing.T) {
	guestMAC := net.HardwareAddr{0x52, 0x54, 0x00, 0xaa, 0xbb, 0xdd}
	blockCh := make(chan struct{})
	var closeOnce sync.Once

	socks := startMockSocks5(t, "", "", 0, func(target string, c net.Conn) {
		if target == "stream.example:443" {
			_, _ = io.WriteString(c, "STREAM-READY")
			<-blockCh
			return
		}
		_, _ = io.Copy(c, c)
	})
	sh, sp := socks.addrPort()

	sockPath := shortTestSocketPath(t)
	b, err := Open(BridgeConfig{
		SocketPath: sockPath,
		GuestMAC:   guestMAC.String(),
		Runtime: RuntimeConfig{
			ProxyType: "socks5",
			Host:      sh,
			Port:      sp,
			DNSMode:   "fake_ip",
		},
	})
	if err != nil {
		t.Fatalf("Open bridge: %v", err)
	}
	defer func() {
		closeOnce.Do(func() { close(blockCh) })
		_ = b.Close()
	}()

	// Self-test probe passes both on idle classifier and on running Bridge.
	idleProbe := VerifyKillSwitchClassifier(b.Config().Runtime)
	if !idleProbe.IPv6Blocked || !idleProbe.STUNBlocked || !idleProbe.QUICBlocked || !idleProbe.AAAASuppressed {
		t.Fatalf("VerifyKillSwitchClassifier = %+v", idleProbe)
	}
	liveProbe := b.ProbeKillSwitch()
	if !liveProbe.IPv6Blocked || !liveProbe.STUNBlocked || !liveProbe.QUICBlocked || !liveProbe.AAAASuppressed {
		t.Fatalf("ProbeKillSwitch = %+v", liveProbe)
	}

	// Attach guest stack and test active lease revocation + fail-closed RST + restore.
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	guestStk := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, arp.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	defer guestStk.Close()
	gCh := channel.New(256, uint32(DefaultMTU+header.EthernetMinimumSize), tcpip.LinkAddress(guestMAC))
	if err := guestStk.CreateNIC(1, ethernet.New(gCh)); err != nil {
		t.Fatal(err)
	}
	_ = guestStk.AddProtocolAddress(1, tcpip.ProtocolAddress{
		Protocol:          ipv4.ProtocolNumber,
		AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFrom4(GuestIP.As4()), PrefixLen: 24},
	}, stack.AddressProperties{})
	guestStk.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(GatewayIP.As4()), tcpip.LinkAddress(b.gwMAC))

	ctx, cancelPump := context.WithCancel(context.Background())
	defer cancelPump()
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
			if err != nil || len(frame) < header.EthernetMinimumSize {
				continue
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(frame)})
			gCh.InjectInbound(0, pkt)
			pkt.DecRef()
		}
	}()

	// Populate FakeIP via resolver for stream.example & open an active TCP stream.
	_ = b.resolver.HandlePacket(ctx, packQuery(t, "stream.example", dns.TypeA), maxUDPDNSBytes)
	streamIP, ok := b.resolver.assignFakeIP(b.resolver.epoch, "stream.example")
	if !ok {
		t.Fatal("assignFakeIP stream.example failed")
	}
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(streamIP.As4()), tcpip.LinkAddress(b.gwMAC))
	activeConn, err := gonet.DialContextTCP(ctx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(streamIP.As4()), Port: 443}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("DialContextTCP stream.example: %v", err)
	}
	banner := make([]byte, len("STREAM-READY"))
	if _, err := io.ReadFull(activeConn, banner); err != nil {
		t.Fatalf("read initial stream banner: %v", err)
	}

	// Revoke gate lease -> existing activeConn severs cleanly and new TCP dial receives RST.
	b.SetGateBlocked(true, "country_hop_48h")
	if blocked, reason := b.GateStatus(); !blocked || reason != "country_hop_48h" {
		t.Fatalf("GateStatus = (%v, %q)", blocked, reason)
	}
	_ = activeConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var tmp [8]byte
	if _, err := activeConn.Read(tmp[:]); err == nil {
		t.Fatal("expected active TCP stream to sever on SetGateBlocked(true)")
	}
	_ = activeConn.Close()

	blockedCtx, cancelBlocked := context.WithTimeout(ctx, time.Second)
	_, err = gonet.DialContextTCP(blockedCtx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(streamIP.As4()), Port: 443}, ipv4.ProtocolNumber)
	cancelBlocked()
	if err == nil {
		t.Fatal("expected new TCP dial to be RST while gate blocked")
	}

	// Restore gate -> new FakeIP connection succeeds again.
	b.SetGateBlocked(false, "")
	if blocked, _ := b.GateStatus(); blocked {
		t.Fatal("expected gate unblocked")
	}
	echoIP, ok := b.resolver.assignFakeIP(b.resolver.epoch, "restored.example")
	if !ok {
		t.Fatal("assignFakeIP restored.example failed")
	}
	_ = guestStk.AddStaticNeighbor(1, ipv4.ProtocolNumber, tcpip.AddrFrom4(echoIP.As4()), tcpip.LinkAddress(b.gwMAC))
	restoredConn, err := gonet.DialContextTCP(ctx, guestStk, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4(echoIP.As4()), Port: 443}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("expected restored TCP dial to succeed, got %v", err)
	}
	_, _ = io.WriteString(restoredConn, "ok")
	got := make([]byte, 2)
	if _, err := io.ReadFull(restoredConn, got); err != nil || string(got) != "ok" {
		t.Fatalf("restored echo = %q (%v)", string(got), err)
	}
	_ = restoredConn.Close()

	b.mu.RLock()
	prevBridgeEpoch := b.epoch
	b.mu.RUnlock()
	b.resolver.mu.Lock()
	prevDNSEpoch := b.resolver.epoch
	b.resolver.mu.Unlock()
	b.ForceResetEpoch("node_swap")
	b.mu.RLock()
	afterBridgeEpoch := b.epoch
	b.mu.RUnlock()
	b.resolver.mu.Lock()
	afterDNSEpoch := b.resolver.epoch
	b.resolver.mu.Unlock()
	if afterBridgeEpoch != prevBridgeEpoch+1 || afterDNSEpoch != prevDNSEpoch+1 {
		t.Fatalf("ForceResetEpoch did not increment both epochs: bridge %d->%d dns %d->%d", prevBridgeEpoch, afterBridgeEpoch, prevDNSEpoch, afterDNSEpoch)
	}

	cancelPump()
	_ = conn.Close()
	pumpWG.Wait()
}
