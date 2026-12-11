package proxybridge

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/packetbridge"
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
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	nicID          tcpip.NICID = 1
	maxFrameBytes              = 65535
	ctrlQueueDepth             = 256
	dataQueueDepth             = 1024
	maxForwardInFlight         = 2048
)

// Bridge hosts a per-VM pure-Go gVisor TCP/IP userspace gateway attached to QEMU
// over a Unix domain socket speaking 4-byte length-prefixed L2 Ethernet frames.
type Bridge struct {
	mu           sync.RWMutex
	cfg          BridgeConfig
	closed       bool
	epoch        uint64
	epochCtx     context.Context
	epochCancel  context.CancelFunc
	dialer       *Dialer
	resolver     *dnsResolver
	gwMAC        net.HardwareAddr
	guestMAC     net.HardwareAddr
	listener     net.Listener
	stk          *stack.Stack
	chEP         *channel.Endpoint
	notifyHandle *channel.NotificationHandle
	ctrlSendCh   chan []byte
	dataSendCh   chan []byte
	closeCh      chan struct{}
	wg           sync.WaitGroup
	gateBlocked  atomic.Bool
	gateReasonMu sync.RWMutex
	gateReason   string
	droppedIPv6  atomic.Uint64
	droppedUDP   atomic.Uint64
	droppedICMP  atomic.Uint64
	droppedGate  atomic.Uint64
}

// Open validates cfg, prepares the userspace L2/TCP/IP stack, binds SocketPath,
// and starts serving QEMU Ethernet frames.
func Open(cfg BridgeConfig) (*Bridge, error) {
	if strings.TrimSpace(cfg.SocketPath) == "" {
		return nil, networkmsg.Error("proxy_config_invalid", fmt.Errorf("missing proxy unix socket path"))
	}
	cfg.Runtime = NormalizeRuntimeConfig(cfg.Runtime)
	if err := ValidateRuntimeConfig(cfg.Runtime); err != nil {
		return nil, err
	}
	gwMAC, _ := net.ParseMAC(DefaultGatewayMAC)
	guestMAC, err := parseGuestMAC(cfg.GuestMAC)
	if err != nil {
		return nil, err
	}

	sockPath := filepath.Clean(filepath.FromSlash(strings.TrimSpace(cfg.SocketPath)))
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, networkmsg.Error("proxy_config_invalid", err)
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, networkmsg.Error("proxy_config_invalid", err)
	}

	rootCtx, rootCancel := context.WithCancel(context.Background())
	dialer := NewDialer(cfg.Runtime)
	resolver := newDNSResolver(cfg.Runtime, dialer)

	b := &Bridge{
		cfg:         cfg,
		epoch:       1,
		epochCtx:    rootCtx,
		epochCancel: rootCancel,
		dialer:      dialer,
		resolver:    resolver,
		gwMAC:       gwMAC,
		guestMAC:    guestMAC,
		listener:    ln,
		ctrlSendCh:  make(chan []byte, ctrlQueueDepth),
		dataSendCh:  make(chan []byte, dataQueueDepth),
		closeCh:     make(chan struct{}),
	}
	b.gateBlocked.Store(cfg.StartBlocked)
	if err := b.initStack(); err != nil {
		_ = b.Close()
		return nil, err
	}
	b.wg.Add(1)
	go b.acceptLoop()
	return b, nil
}

func parseGuestMAC(raw string) (net.HardwareAddr, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return net.HardwareAddr{0x06, 0x8a, 0x4c, 0x21, 0x68, 0x64}, nil
	}
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return nil, networkmsg.Error("args_mac_missing", err)
	}
	return hw, nil
}

func (b *Bridge) initStack() error {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol, arp.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol},
	})
	ccOpt := tcpip.CongestionControlOption("cubic")
	_ = s.SetTransportProtocolOption(tcp.ProtocolNumber, &ccOpt)
	chEP := channel.New(dataQueueDepth, uint32(DefaultMTU+header.EthernetMinimumSize), tcpip.LinkAddress(b.gwMAC))
	ethEP := ethernet.New(chEP)
	if err := s.CreateNIC(nicID, ethEP); err != nil {
		return fmt.Errorf("create gVisor NIC: %v", err)
	}
	if err := s.SetPromiscuousMode(nicID, true); err != nil {
		return fmt.Errorf("enable promiscuous mode: %v", err)
	}
	if err := s.SetSpoofing(nicID, true); err != nil {
		return fmt.Errorf("enable address spoofing: %v", err)
	}
	addrs := []netip.Addr{GatewayIP}
	if DNSIP != GatewayIP {
		addrs = append(addrs, DNSIP)
	}
	for _, addr := range addrs {
		pa := tcpip.ProtocolAddress{
			Protocol: ipv4.ProtocolNumber,
			AddressWithPrefix: tcpip.AddressWithPrefix{
				Address:   tcpip.AddrFrom4(addr.As4()),
				PrefixLen: 24,
			},
		}
		if err := s.AddProtocolAddress(nicID, pa, stack.AddressProperties{}); err != nil {
			return fmt.Errorf("add NIC address %s: %v", addr, err)
		}
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nicID}})
	_ = s.AddStaticNeighbor(nicID, ipv4.ProtocolNumber, tcpip.AddrFrom4(GuestIP.As4()), tcpip.LinkAddress(b.guestMAC))

	fwd := tcp.NewForwarder(s, 0, maxForwardInFlight, b.handleTCPForward)
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, fwd.HandlePacket)

	b.stk = s
	b.chEP = chEP
	b.notifyHandle = chEP.AddNotify(b)
	return nil
}

// WriteNotify implements channel.Notification when gVisor enqueues outbound L2 frames.
func (b *Bridge) WriteNotify() {
	for {
		pkt := b.chEP.Read()
		if pkt == nil {
			return
		}
		buf := pkt.ToBuffer()
		frame := buf.Flatten()
		copied := append([]byte(nil), frame...)
		buf.Release()
		pkt.DecRef()
		b.enqueueFrame(false, copied)
	}
}

func (b *Bridge) Config() BridgeConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cfg
}

// UpdateConfig hot-reloads upstream proxy/DNS settings, closing previous-epoch
// connections and resetting FakeIP mappings cleanly; identical configs are no-ops.
func (b *Bridge) UpdateConfig(next RuntimeConfig) error {
	norm := NormalizeRuntimeConfig(next)
	if err := ValidateRuntimeConfig(norm); err != nil {
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errors.New("proxy bridge is closed")
	}
	if RuntimeConfigEqual(b.cfg.Runtime, norm) {
		b.mu.Unlock()
		return nil
	}
	oldCancel := b.epochCancel
	newCtx, newCancel := context.WithCancel(context.Background())
	newDialer := NewDialer(norm)
	b.cfg.Runtime = norm
	b.epoch++
	b.epochCtx = newCtx
	b.epochCancel = newCancel
	b.dialer = newDialer
	b.mu.Unlock()

	b.resolver.Update(norm, newDialer)
	if oldCancel != nil {
		oldCancel()
	}
	return nil
}

// Close tears down listener, active connections, gVisor stack, and the Unix socket.
func (b *Bridge) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	cancel := b.epochCancel
	ln := b.listener
	notify := b.notifyHandle
	chEP := b.chEP
	stk := b.stk
	sockPath := b.cfg.SocketPath
	close(b.closeCh)
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	if chEP != nil && notify != nil {
		chEP.RemoveNotify(notify)
	}
	if stk != nil {
		stk.Close()
	}
	if sockPath != "" {
		_ = os.Remove(filepath.Clean(filepath.FromSlash(strings.TrimSpace(sockPath))))
	}
	b.wg.Wait()
	return nil
}

func (b *Bridge) acceptLoop() {
	defer b.wg.Done()
	var prevPeerMu sync.Mutex
	var prevPeer net.Conn
	var prevDone chan struct{}
	defer func() {
		prevPeerMu.Lock()
		if prevPeer != nil {
			_ = prevPeer.Close()
		}
		prevPeerMu.Unlock()
	}()
	for {
		conn, err := b.listener.Accept()
		if err != nil {
			return
		}
		if b.cfg.VMDir != "" || b.cfg.QEMUPath != "" {
			authCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := packetbridge.AuthorizeQEMUPeer(authCtx, conn, b.cfg.VMDir, b.cfg.QEMUPath)
			cancel()
			if err != nil {
				b.logf("rejected unauthorized unix peer: %v", err)
				_ = conn.Close()
				continue
			}
		}
		prevPeerMu.Lock()
		prev := prevPeer
		prevFinished := prevDone
		prevPeer = nil
		prevDone = nil
		prevPeerMu.Unlock()
		if prev != nil {
			_ = prev.Close()
		}
		if prevFinished != nil {
			select {
			case <-prevFinished:
			case <-b.closeCh:
				_ = conn.Close()
				return
			case <-time.After(1 * time.Second):
			}
		}
		done := make(chan struct{})
		prevPeerMu.Lock()
		prevPeer = conn
		prevDone = done
		prevPeerMu.Unlock()
		b.wg.Add(1)
		go func(c net.Conn, finished chan struct{}) {
			defer close(finished)
			defer b.wg.Done()
			b.servePeer(c)
		}(conn, done)
	}
}

func (b *Bridge) servePeer(conn net.Conn) {
	connClosed := make(chan struct{})
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		b.writePeerLoop(conn, connClosed)
	}()

	go func() {
		select {
		case <-b.closeCh:
			_ = conn.Close()
		case <-connClosed:
		}
	}()

	var hdr [4]byte
	for {
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			break
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n == 0 || n > maxFrameBytes {
			break
		}
		frame := make([]byte, n)
		if _, err := io.ReadFull(conn, frame); err != nil {
			break
		}
		b.handleInboundFrame(frame)
	}
	close(connClosed)
	_ = conn.Close()
	writerWG.Wait()
}

func (b *Bridge) writePeerLoop(conn net.Conn, connClosed <-chan struct{}) {
	pktBuf := make([]byte, 4+maxFrameBytes)
	send := func(frame []byte) bool {
		if len(frame) == 0 || len(frame) > maxFrameBytes {
			return true
		}
		binary.BigEndian.PutUint32(pktBuf[:4], uint32(len(frame)))
		copy(pktBuf[4:], frame)
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, err := conn.Write(pktBuf[:4+len(frame)])
		return err == nil
	}
	for {
		// Priority drain: control-plane frames (ARP/DHCP/DNS) precede bulk TCP data.
		select {
		case f := <-b.ctrlSendCh:
			if !send(f) {
				return
			}
			continue
		case <-b.closeCh:
			return
		case <-connClosed:
			return
		default:
		}
		select {
		case f := <-b.ctrlSendCh:
			if !send(f) {
				return
			}
		case f := <-b.dataSendCh:
			if !send(f) {
				return
			}
		case <-b.closeCh:
			return
		case <-connClosed:
			return
		}
	}
}

func (b *Bridge) enqueueFrame(ctrl bool, frame []byte) {
	if ctrl {
		select {
		case b.ctrlSendCh <- frame:
		case <-b.closeCh:
		default:
		}
		return
	}
	select {
	case b.dataSendCh <- frame:
	case <-b.closeCh:
	default:
	}
}

func (b *Bridge) handleInboundFrame(frame []byte) {
	if len(frame) < header.EthernetMinimumSize {
		return
	}
	eth := header.Ethernet(frame)
	switch eth.Type() {
	case header.ARPProtocolNumber:
		reply, senderMAC, fromGuest := handleARPFrame(frame, b.gwMAC)
		if fromGuest && len(senderMAC) == 6 {
			b.refreshGuestMAC(senderMAC)
		}
		if reply != nil {
			b.enqueueFrame(true, reply)
		}
		return
	case header.IPv4ProtocolNumber:
		b.handleIPv4Frame(eth, frame)
	default:
		// Hard Kill Switch: drop IPv6 (0x86dd) and non-IPv4 frames immediately.
		if eth.Type() == header.IPv6ProtocolNumber {
			b.droppedIPv6.Add(1)
		}
		return
	}
}

func (b *Bridge) refreshGuestMAC(mac net.HardwareAddr) {
	b.mu.Lock()
	same := len(b.guestMAC) == len(mac) && string(b.guestMAC) == string(mac)
	if !same {
		b.guestMAC = append(net.HardwareAddr(nil), mac...)
	}
	b.mu.Unlock()
	if !same && b.stk != nil {
		_ = b.stk.AddStaticNeighbor(nicID, ipv4.ProtocolNumber, tcpip.AddrFrom4(GuestIP.As4()), tcpip.LinkAddress(mac))
	}
}

func (b *Bridge) handleIPv4Frame(eth header.Ethernet, frame []byte) {
	if len(frame) < header.EthernetMinimumSize+header.IPv4MinimumSize {
		return
	}
	ip := header.IPv4(frame[header.EthernetMinimumSize:])
	if !ip.IsValid(len(frame) - header.EthernetMinimumSize) {
		return
	}
	if net.HardwareAddr(eth.SourceAddress()) != nil && len(eth.SourceAddress()) == 6 {
		if srcIP := netip.AddrFrom4(ip.SourceAddress().As4()); srcIP == GuestIP {
			b.refreshGuestMAC(net.HardwareAddr(eth.SourceAddress()))
		}
	}
	switch tcpip.TransportProtocolNumber(ip.Protocol()) {
	case header.UDPProtocolNumber:
		b.handleUDPFrame(eth, ip, frame)
	case header.TCPProtocolNumber:
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{
			Payload: buffer.MakeWithData(frame),
		})
		b.chEP.InjectInbound(0, pkt)
		pkt.DecRef()
	default:
		// Hard Kill Switch: drop external ICMP and unknown IPv4 transport protocols.
		if ip.Protocol() == uint8(header.ICMPv4ProtocolNumber) {
			b.droppedICMP.Add(1)
		}
		return
	}
}

func (b *Bridge) handleUDPFrame(eth header.Ethernet, ip header.IPv4, frame []byte) {
	if ip.FragmentOffset() != 0 || (ip.Flags()&header.IPv4FlagMoreFragments) != 0 {
		b.droppedUDP.Add(1)
		return
	}
	hlen := int(ip.HeaderLength())
	if len(frame) < header.EthernetMinimumSize+hlen+header.UDPMinimumSize {
		return
	}
	udpHdr := header.UDP(frame[header.EthernetMinimumSize+hlen:])
	dstPort := udpHdr.DestinationPort()
	dstIP := netip.AddrFrom4(ip.DestinationAddress().As4())
	if dstPort == 67 && (dstIP == GatewayIP || dstIP == BroadcastIP || dstIP == netip.MustParseAddr("255.255.255.255")) {
		if reply := handleDHCPFrame(frame, b.gwMAC); reply != nil {
			b.enqueueFrame(true, reply)
		}
		return
	}
	if dstPort == 53 && (dstIP == DNSIP || dstIP == GatewayIP) {
		srcIP := ip.SourceAddress().As4()
		srcMAC := append([]byte(nil), eth.SourceAddress()...)
		srcPort := udpHdr.SourcePort()
		query := append([]byte(nil), udpHdr.Payload()...)
		if b.gateBlocked.Load() {
			b.droppedGate.Add(1)
			b.replyBlockedUDPDNS(srcMAC, dstIP, srcIP, srcPort, query)
			return
		}
		b.mu.RLock()
		closed := b.closed
		epochCtx := b.epochCtx
		if closed || epochCtx == nil || epochCtx.Err() != nil {
			b.mu.RUnlock()
			return
		}
		b.wg.Add(1)
		b.mu.RUnlock()
		go func() {
			defer b.wg.Done()
			replyWire := b.resolver.HandlePacket(epochCtx, query, maxUDPDNSBytes)
			if len(replyWire) == 0 {
				return
			}
			replyFrame := buildUDPv4EthernetFrame(b.gwMAC, srcMAC, dstIP.As4(), srcIP, 53, srcPort, replyWire)
			b.enqueueFrame(true, replyFrame)
		}()
		return
	}
	// Hard Kill Switch: drop QUIC, WebRTC, STUN, mDNS, and all direct UDP traffic.
	b.droppedUDP.Add(1)
}

func (b *Bridge) replyBlockedUDPDNS(srcMAC []byte, dstIP netip.Addr, srcIP [4]byte, srcPort uint16, query []byte) {
	var req dns.Msg
	if req.Unpack(query) != nil {
		return
	}
	if replyWire := packDNSFailure(&req, dns.RcodeRefused, maxUDPDNSBytes); len(replyWire) > 0 {
		b.enqueueFrame(true, buildUDPv4EthernetFrame(b.gwMAC, srcMAC, dstIP.As4(), srcIP, 53, srcPort, replyWire))
	}
}

func (b *Bridge) handleTCPForward(r *tcp.ForwarderRequest) {
	id := r.ID()
	dstIP := netip.AddrFrom4(id.LocalAddress.As4())
	dstPort := id.LocalPort

	if dstPort == 53 && (dstIP == DNSIP || dstIP == GatewayIP) {
		b.serveLocalTCPDNS(r)
		return
	}

	if b.gateBlocked.Load() {
		b.droppedGate.Add(1)
		r.Complete(true)
		return
	}

	b.mu.RLock()
	closed := b.closed
	cfg := b.cfg.Runtime
	epochCtx := b.epochCtx
	dialer := b.dialer
	if closed || epochCtx == nil || epochCtx.Err() != nil {
		b.mu.RUnlock()
		r.Complete(true)
		return
	}
	var targetHost string
	if IsFakeIP(dstIP) {
		domain, ok := b.resolver.LookupFakeIP(dstIP)
		if !ok || (!cfg.AllowLAN && isRebindPrivateDomain(domain)) {
			b.mu.RUnlock()
			r.Complete(true)
			return
		}
		targetHost = domain
	} else {
		if dstIP == GatewayIP || dstIP == DNSIP || IsAlwaysBlockedIP(dstIP) || (!cfg.AllowLAN && IsBlockedLANIP(dstIP)) {
			b.mu.RUnlock()
			r.Complete(true)
			return
		}
		targetHost = dstIP.String()
	}
	b.wg.Add(1)
	b.mu.RUnlock()

	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		b.wg.Done()
		r.Complete(true)
		return
	}
	r.Complete(false)
	guestConn := gonet.NewTCPConn(&wq, ep)

	go func() {
		defer b.wg.Done()
		dialCtx, cancelDial := context.WithTimeout(epochCtx, 15*time.Second)
		upConn, err := dialer.DialTarget(dialCtx, targetHost, dstPort)
		cancelDial()
		if err != nil {
			b.logf("dial %s:%d failed: %v", targetHost, dstPort, err)
			_ = guestConn.Close()
			return
		}
		stopEpoch := context.AfterFunc(epochCtx, func() {
			_ = guestConn.Close()
			_ = upConn.Close()
		})
		defer stopEpoch()

		var relayWG sync.WaitGroup
		relayWG.Add(2)
		go func() {
			defer relayWG.Done()
			_, _ = io.Copy(upConn, guestConn)
			if cw, ok := upConn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			} else {
				_ = upConn.Close()
			}
		}()
		go func() {
			defer relayWG.Done()
			_, _ = io.Copy(guestConn, upConn)
			_ = guestConn.CloseWrite()
		}()
		relayWG.Wait()
		_ = upConn.Close()
		_ = guestConn.Close()
	}()
}

func (b *Bridge) serveLocalTCPDNS(r *tcp.ForwarderRequest) {
	if b.gateBlocked.Load() {
		b.droppedGate.Add(1)
		r.Complete(true)
		return
	}
	b.mu.RLock()
	closed := b.closed
	epochCtx := b.epochCtx
	if closed || epochCtx == nil || epochCtx.Err() != nil {
		b.mu.RUnlock()
		r.Complete(true)
		return
	}
	b.wg.Add(1)
	b.mu.RUnlock()
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		b.wg.Done()
		r.Complete(true)
		return
	}
	r.Complete(false)
	conn := gonet.NewTCPConn(&wq, ep)
	go func() {
		defer b.wg.Done()
		defer conn.Close()
		stopEpoch := context.AfterFunc(epochCtx, func() { _ = conn.Close() })
		defer stopEpoch()
		for {
			_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
			var lenBuf [2]byte
			if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(lenBuf[:]))
			if n == 0 || n > 65535 {
				return
			}
			query := make([]byte, n)
			if _, err := io.ReadFull(conn, query); err != nil {
				return
			}
			if b.gateBlocked.Load() {
				b.droppedGate.Add(1)
				return
			}
			reply := b.resolver.HandlePacket(epochCtx, query, 65535)
			if len(reply) == 0 {
				return
			}
			frame := make([]byte, 2+len(reply))
			binary.BigEndian.PutUint16(frame[:2], uint16(len(reply)))
			copy(frame[2:], reply)
			if _, err := conn.Write(frame); err != nil {
				return
			}
		}
	}()
}

func (b *Bridge) logf(format string, args ...any) {
	b.mu.RLock()
	cb := b.cfg.OnLog
	b.mu.RUnlock()
	if cb != nil {
		cb(fmt.Sprintf(format, args...))
	}
}
