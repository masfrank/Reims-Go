package proxybridge

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"

	"github.com/miekg/dns"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

// KillSwitchProbeResult captures the outcome of active synthetic L2/DNS leak probes.
type KillSwitchProbeResult struct {
	IPv6Blocked    bool   `json:"ipv6_blocked"`
	STUNBlocked    bool   `json:"stun_blocked"`
	QUICBlocked    bool   `json:"quic_blocked"`
	AAAASuppressed bool   `json:"aaaa_suppressed"`
	Detail         string `json:"detail,omitempty"`
}

// SetGateBlocked toggles outbound TCP lease enforcement. Blocking immediately
// cancels the active connection epoch so existing streams sever cleanly and new
// TCP connections receive an immediate RST until restored.
func (b *Bridge) SetGateBlocked(blocked bool, reason string) {
	reason = strings.TrimSpace(reason)
	wasBlocked := b.gateBlocked.Swap(blocked)
	b.gateReasonMu.Lock()
	if blocked {
		b.gateReason = reason
	} else {
		b.gateReason = ""
	}
	b.gateReasonMu.Unlock()

	if !blocked {
		if wasBlocked {
			b.logf("egress gate lease restored")
		}
		return
	}

	var oldCancel context.CancelFunc
	b.mu.Lock()
	if !b.closed {
		oldCancel = b.epochCancel
		newCtx, newCancel := context.WithCancel(context.Background())
		b.epoch++
		b.epochCtx = newCtx
		b.epochCancel = newCancel
	}
	b.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	if !wasBlocked {
		b.logf("egress gate revoked active lease: %s", reason)
	}
}

// GateStatus reports whether the egress gate currently blocks TCP egress.
func (b *Bridge) GateStatus() (blocked bool, reason string) {
	blocked = b.gateBlocked.Load()
	b.gateReasonMu.RLock()
	reason = b.gateReason
	b.gateReasonMu.RUnlock()
	return blocked, reason
}

// ProbeKillSwitch exercises the running Bridge's L2 classifier and DNS resolver
// with synthetic IPv6, STUN (UDP/3478), QUIC (UDP/443), and AAAA frames.
func (b *Bridge) ProbeKillSwitch() KillSwitchProbeResult {
	b.mu.RLock()
	guestMAC := append(net.HardwareAddr(nil), b.guestMAC...)
	gwMAC := append(net.HardwareAddr(nil), b.gwMAC...)
	ctrlBefore := len(b.ctrlSendCh)
	dataBefore := len(b.dataSendCh)
	b.mu.RUnlock()

	if len(guestMAC) != 6 {
		guestMAC = net.HardwareAddr{0x52, 0x54, 0x00, 0x12, 0x34, 0x56}
	}
	if len(gwMAC) != 6 {
		gwMAC, _ = net.ParseMAC(DefaultGatewayMAC)
	}

	ipv6Before := b.droppedIPv6.Load()
	ipv6Frame := make([]byte, header.EthernetMinimumSize+40)
	header.Ethernet(ipv6Frame).Encode(&header.EthernetFields{
		SrcAddr: tcpip.LinkAddress(guestMAC),
		DstAddr: tcpip.LinkAddress(gwMAC),
		Type:    header.IPv6ProtocolNumber,
	})
	b.handleInboundFrame(ipv6Frame)
	ipv6OK := b.droppedIPv6.Load() == ipv6Before+1

	// STUN Binding Request (RFC 5389 magic cookie 0x2112A442) targeting UDP/3478.
	stunPayload := make([]byte, 20)
	binary.BigEndian.PutUint16(stunPayload[0:2], 0x0001)
	binary.BigEndian.PutUint32(stunPayload[4:8], 0x2112A442)
	udpBefore := b.droppedUDP.Load()
	stunFrame := buildUDPv4EthernetFrame(guestMAC, gwMAC, GuestIP.As4(), [4]byte{1, 1, 1, 1}, 54321, 3478, stunPayload)
	b.handleInboundFrame(stunFrame)
	stunOK := b.droppedUDP.Load() == udpBefore+1

	// QUIC Initial-like UDP/443 probe.
	udpBefore = b.droppedUDP.Load()
	quicFrame := buildUDPv4EthernetFrame(guestMAC, gwMAC, GuestIP.As4(), [4]byte{1, 1, 1, 1}, 54322, 443, []byte{0xc0, 0, 0, 0, 1})
	b.handleInboundFrame(quicFrame)
	quicOK := b.droppedUDP.Load() == udpBefore+1

	// Ensure synthetic blocked packets never produced outbound control or data frames.
	if len(b.ctrlSendCh) > ctrlBefore || len(b.dataSendCh) > dataBefore {
		ipv6OK = false
		stunOK = false
		quicOK = false
	}

	// Verify AAAA suppression returns NOERROR with 0 answers without contacting upstream.
	q := new(dns.Msg)
	q.SetQuestion("api.anthropic.com.", dns.TypeAAAA)
	wire, _ := q.Pack()
	aaaaOK := false
	if replyWire := b.resolver.HandlePacket(context.Background(), wire, maxUDPDNSBytes); len(replyWire) > 0 {
		var resp dns.Msg
		if resp.Unpack(replyWire) == nil && resp.Rcode == dns.RcodeSuccess && len(resp.Answer) == 0 {
			aaaaOK = true
		}
	}

	return KillSwitchProbeResult{
		IPv6Blocked:    ipv6OK,
		STUNBlocked:    stunOK,
		QUICBlocked:    quicOK,
		AAAASuppressed: aaaaOK,
		Detail:         fmt.Sprintf("ipv6=%v stun=%v quic=%v aaaa=%v", ipv6OK, stunOK, quicOK, aaaaOK),
	}
}

// VerifyKillSwitchClassifier performs the active L2/DNS leak self-test in-memory
// when no QEMU stream socket is currently running.
func VerifyKillSwitchClassifier(cfg RuntimeConfig) KillSwitchProbeResult {
	norm := NormalizeRuntimeConfig(cfg)
	gwMAC, _ := net.ParseMAC(DefaultGatewayMAC)
	b := &Bridge{
		cfg:        BridgeConfig{Runtime: norm},
		epochCtx:   context.Background(),
		dialer:     NewDialer(norm),
		resolver:   newDNSResolver(norm, NewDialer(norm)),
		gwMAC:      gwMAC,
		guestMAC:   net.HardwareAddr{0x52, 0x54, 0x00, 0x12, 0x34, 0x56},
		ctrlSendCh: make(chan []byte, ctrlQueueDepth),
		dataSendCh: make(chan []byte, dataQueueDepth),
		closeCh:    make(chan struct{}),
	}
	res := b.ProbeKillSwitch()
	close(b.closeCh)
	return res
}
