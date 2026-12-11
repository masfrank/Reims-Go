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

// SetGateBlocked toggles outbound TCP/DNS lease enforcement. Blocking immediately
// cancels the active connection epoch so existing streams sever cleanly and new
// connections receive an immediate RST/REFUSED until restored.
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

	b.rotateEpochLocked()
	if !wasBlocked {
		b.logf("egress gate revoked active lease: %s", reason)
	}
}

// ForceResetEpoch cancels active proxied connections and flushes upstream DNS caches
// even when host:port stays constant (for instance, same-port external core node swaps).
func (b *Bridge) ForceResetEpoch(reason string) {
	b.mu.RLock()
	closed := b.closed
	b.mu.RUnlock()
	if closed {
		return
	}
	b.rotateEpochLocked()
	if b.resolver != nil {
		b.resolver.FlushCache()
	}
	if reason = strings.TrimSpace(reason); reason != "" {
		b.logf("proxy epoch reset: %s", reason)
	}
}

func (b *Bridge) rotateEpochLocked() {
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
}

// GateStatus reports whether the egress gate currently blocks TCP egress.
func (b *Bridge) GateStatus() (blocked bool, reason string) {
	blocked = b.gateBlocked.Load()
	b.gateReasonMu.RLock()
	reason = b.gateReason
	b.gateReasonMu.RUnlock()
	return blocked, reason
}

// ProbeKillSwitch exercises the L2 packet classifier and DNS AAAA/HTTPS suppression
// against an isolated classifier initialized with this Bridge's live configuration,
// avoiding contention or false positives against concurrent real VM frames.
func (b *Bridge) ProbeKillSwitch() KillSwitchProbeResult {
	b.mu.RLock()
	guestMAC := append(net.HardwareAddr(nil), b.guestMAC...)
	gwMAC := append(net.HardwareAddr(nil), b.gwMAC...)
	runtimeCfg := b.cfg.Runtime
	b.mu.RUnlock()

	return runIsolatedKillSwitchProbe(runtimeCfg, guestMAC, gwMAC)
}

// VerifyKillSwitchClassifier performs the active L2/DNS leak self-test in-memory
// when no QEMU stream socket is currently running.
func VerifyKillSwitchClassifier(cfg RuntimeConfig) KillSwitchProbeResult {
	gwMAC, _ := net.ParseMAC(DefaultGatewayMAC)
	return runIsolatedKillSwitchProbe(cfg, net.HardwareAddr{0x06, 0x8a, 0x4c, 0x21, 0x68, 0x64}, gwMAC)
}

func runIsolatedKillSwitchProbe(cfg RuntimeConfig, guestMAC, gwMAC net.HardwareAddr) KillSwitchProbeResult {
	norm := NormalizeRuntimeConfig(cfg)
	if len(guestMAC) != 6 {
		guestMAC = net.HardwareAddr{0x06, 0x8a, 0x4c, 0x21, 0x68, 0x64}
	}
	if len(gwMAC) != 6 {
		gwMAC, _ = net.ParseMAC(DefaultGatewayMAC)
	}

	probe := &Bridge{
		cfg:        BridgeConfig{Runtime: norm},
		epochCtx:   context.Background(),
		dialer:     NewDialer(norm),
		resolver:   newDNSResolver(norm, NewDialer(norm)),
		gwMAC:      gwMAC,
		guestMAC:   guestMAC,
		ctrlSendCh: make(chan []byte, ctrlQueueDepth),
		dataSendCh: make(chan []byte, dataQueueDepth),
		closeCh:    make(chan struct{}),
	}
	defer close(probe.closeCh)

	ipv6Frame := make([]byte, header.EthernetMinimumSize+40)
	header.Ethernet(ipv6Frame).Encode(&header.EthernetFields{
		SrcAddr: tcpip.LinkAddress(guestMAC),
		DstAddr: tcpip.LinkAddress(gwMAC),
		Type:    header.IPv6ProtocolNumber,
	})
	probe.handleInboundFrame(ipv6Frame)
	ipv6OK := probe.droppedIPv6.Load() == 1

	stunPayload := make([]byte, 20)
	binary.BigEndian.PutUint16(stunPayload[0:2], 0x0001)
	binary.BigEndian.PutUint32(stunPayload[4:8], 0x2112A442)
	stunFrame := buildUDPv4EthernetFrame(guestMAC, gwMAC, GuestIP.As4(), [4]byte{1, 1, 1, 1}, 54321, 3478, stunPayload)
	probe.handleInboundFrame(stunFrame)
	stunOK := probe.droppedUDP.Load() == 1

	quicFrame := buildUDPv4EthernetFrame(guestMAC, gwMAC, GuestIP.As4(), [4]byte{1, 1, 1, 1}, 54322, 443, []byte{0xc0, 0, 0, 0, 1})
	probe.handleInboundFrame(quicFrame)
	quicOK := probe.droppedUDP.Load() == 2

	if len(probe.ctrlSendCh) > 0 || len(probe.dataSendCh) > 0 {
		ipv6OK = false
		stunOK = false
		quicOK = false
	}

	aaaaOK := checkSuppressedQType(probe.resolver, dns.TypeAAAA) &&
		checkSuppressedQType(probe.resolver, dns.TypeHTTPS)

	return KillSwitchProbeResult{
		IPv6Blocked:    ipv6OK,
		STUNBlocked:    stunOK,
		QUICBlocked:    quicOK,
		AAAASuppressed: aaaaOK,
		Detail:         fmt.Sprintf("ipv6=%v stun=%v quic=%v aaaa=%v", ipv6OK, stunOK, quicOK, aaaaOK),
	}
}

func checkSuppressedQType(res *dnsResolver, qtype uint16) bool {
	q := new(dns.Msg)
	q.SetQuestion("api.anthropic.com.", qtype)
	wire, _ := q.Pack()
	replyWire := res.HandlePacket(context.Background(), wire, maxUDPDNSBytes)
	if len(replyWire) == 0 {
		return false
	}
	var resp dns.Msg
	return resp.Unpack(replyWire) == nil && resp.Rcode == dns.RcodeSuccess && len(resp.Answer) == 0
}
