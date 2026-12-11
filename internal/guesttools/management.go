package guesttools

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/packetbridge"
)

const maxEarlyManagementFrames = 32

type managementPeerAuth func(ctx context.Context, conn net.Conn, vmDir, qemuPath string) error

// managementRelay 只过滤独立管理网卡的 DHCP 响应，桥接主网卡不经过此通道。
// 与主桥接通道执行同等级的对端身份鉴权（AF_UNIX 对端 PID + QEMU 路径 + qemu.pid）。
type managementRelay struct {
	out, in         net.Listener
	outSock, inSock string
	outPort, inPort int
	vmDir, qemuPath string
	authFn          managementPeerAuth
	isolateProxy    bool
	ctx             context.Context
	cancel          context.CancelFunc
	wg              sync.WaitGroup
	mu              sync.Mutex
	writeMu         sync.Mutex
	outConn, inConn net.Conn
	earlyFrames     [][]byte
	closed          bool
}

func listenManagementEndpoint(sockPath string, port int) (net.Listener, string, int, error) {
	if err := packetbridge.RequireUnixEndpoint(sockPath, port); err != nil {
		return nil, "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return nil, "", 0, err
	}
	_ = os.Remove(sockPath)
	l, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, "", 0, err
	}
	return l, sockPath, 0, nil
}

func newManagementRelay(outSock, inSock string, outPort, inPort int, vmDir, qemuPath string, authFn managementPeerAuth, isolateProxy bool) (*managementRelay, error) {
	if err := requireUnixManagement(outSock, inSock, outPort, inPort); err != nil {
		return nil, err
	}
	if authFn == nil {
		authFn = packetbridge.AuthorizeQEMUPeer
	}
	if vmDir == "" || qemuPath == "" {
		return nil, networkmsg.Error("packet_peer", nil)
	}
	out, gotOutSock, gotOutPort, err := listenManagementEndpoint(outSock, outPort)
	if err != nil {
		return nil, err
	}
	in, gotInSock, gotInPort, err := listenManagementEndpoint(inSock, inPort)
	if err != nil {
		_ = out.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &managementRelay{
		out:          out,
		in:           in,
		outSock:      gotOutSock,
		inSock:       gotInSock,
		outPort:      gotOutPort,
		inPort:       gotInPort,
		vmDir:        vmDir,
		qemuPath:     qemuPath,
		authFn:       authFn,
		isolateProxy: isolateProxy,
		ctx:          ctx,
		cancel:       cancel,
	}
	r.wg.Add(2)
	go r.acceptInput()
	go r.acceptOutput()
	return r, nil
}

func (r *managementRelay) close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.cancel()
	_ = r.out.Close()
	_ = r.in.Close()
	if r.outConn != nil {
		_ = r.outConn.Close()
	}
	if r.inConn != nil {
		_ = r.inConn.Close()
	}
	r.earlyFrames = nil
	r.mu.Unlock()

	r.wg.Wait()
	// UnixListener.Close 已删除所属端点，不再按路径删除后来重建的通道。
}

func (r *managementRelay) acceptInput() {
	defer r.wg.Done()
	pending := make(chan struct{}, 16)
	for {
		conn, err := r.in.Accept()
		if err != nil {
			return
		}
		select {
		case pending <- struct{}{}:
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				defer func() { <-pending }()
				r.serveInput(conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func (r *managementRelay) serveInput(conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(r.ctx, func() { _ = conn.Close() })
	defer stop()
	authCtx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
	defer cancel()
	if err := r.authFn(authCtx, conn, r.vmDir, r.qemuPath); err != nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	prevIn := r.inConn
	r.inConn = conn
	queued := r.earlyFrames
	r.earlyFrames = nil
	r.mu.Unlock()
	if prevIn != nil {
		_ = prevIn.Close()
	}

	for _, pkt := range queued {
		if !r.writePacket(conn, pkt) {
			break
		}
	}
	_, _ = io.Copy(io.Discard, conn)
	r.mu.Lock()
	if r.inConn == conn {
		r.inConn = nil
	}
	r.mu.Unlock()
}

func (r *managementRelay) acceptOutput() {
	defer r.wg.Done()
	pending := make(chan struct{}, 16)
	for {
		conn, err := r.out.Accept()
		if err != nil {
			return
		}
		select {
		case pending <- struct{}{}:
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				defer func() { <-pending }()
				r.serveOutput(conn)
			}()
		default:
			_ = conn.Close()
		}
	}
}

func (r *managementRelay) serveOutput(conn net.Conn) {
	defer conn.Close()
	stop := context.AfterFunc(r.ctx, func() { _ = conn.Close() })
	defer stop()
	authCtx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
	defer cancel()
	if err := r.authFn(authCtx, conn, r.vmDir, r.qemuPath); err != nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	prevOut := r.outConn
	r.outConn = conn
	r.mu.Unlock()
	if prevOut != nil {
		_ = prevOut.Close()
	}
	r.forward(conn)
	r.mu.Lock()
	if r.outConn == conn {
		r.outConn = nil
	}
	r.mu.Unlock()
}

func (r *managementRelay) writePacket(target net.Conn, packet []byte) bool {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	_ = target.SetWriteDeadline(time.Now().Add(3 * time.Second))
	for len(packet) > 0 {
		n, err := target.Write(packet)
		if err != nil {
			_ = target.Close()
			return false
		}
		packet = packet[n:]
	}
	return true
}

func (r *managementRelay) forward(conn net.Conn) {
	for {
		var size [4]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(size[:])
		if n < 14 || n > 65536 {
			return
		}
		frame := make([]byte, n)
		if _, err := io.ReadFull(conn, frame); err != nil {
			return
		}
		stripManagementRoutes(frame)
		if r.isolateProxy && !isAllowedIsolatedManagementFrame(frame) {
			continue
		}
		packet := make([]byte, 4+len(frame))
		copy(packet[:4], size[:])
		copy(packet[4:], frame)
		r.mu.Lock()
		target := r.inConn
		if target == nil && !r.closed {
			// 缓解 out 先于 in 连上的启动竞态，缓冲少量早期帧（含首批 DHCP 应答）待 in 就绪立即投递。
			if len(r.earlyFrames) < maxEarlyManagementFrames {
				r.earlyFrames = append(r.earlyFrames, packet)
			}
		}
		r.mu.Unlock()
		if target == nil {
			continue
		}
		r.writePacket(target, packet)
	}
}

// 管理链路不发布默认路由、DNS、搜索域或代理，避免干扰桥接主网卡。
func stripManagementRoutes(frame []byte) {
	if len(frame) < 14 || binary.BigEndian.Uint16(frame[12:14]) != 0x800 {
		return
	}
	ip := frame[14:]
	if len(ip) < 20 || ip[0]>>4 != 4 || ip[9] != 17 || binary.BigEndian.Uint16(ip[6:8])&0x3fff != 0 {
		return
	}
	header := int(ip[0]&15) * 4
	if header < 20 || len(ip) < header+8 {
		return
	}
	udp := ip[header:]
	length := int(binary.BigEndian.Uint16(udp[4:6]))
	if length < 248 || length > len(udp) || binary.BigEndian.Uint16(udp[:2]) != 67 || binary.BigEndian.Uint16(udp[2:4]) != 68 {
		return
	}
	payload := udp[8:length]
	if payload[0] != 2 || binary.BigEndian.Uint32(payload[236:240]) != 0x63825363 {
		return
	}
	changed := false
	defer func() {
		if changed {
			udp[6], udp[7] = 0, 0
		}
	}()
	for p := 240; p < len(payload); {
		start := p
		option := payload[p]
		p++
		if option == 255 {
			break
		}
		if option == 0 {
			continue
		}
		if p >= len(payload) {
			return
		}
		n := int(payload[p])
		p++
		if p+n > len(payload) {
			return
		}
		switch option {
		case 3, 6, 15, 119, 121, 249, 252:
			clear(payload[start : p+n])
			changed = true
		}
		p += n
	}
	// IPv4 UDP 允许零校验和，报文长度及 IP 头不变。
}

func isAllowedIsolatedManagementFrame(frame []byte) bool {
	if len(frame) < 14 {
		return false
	}
	etherType := binary.BigEndian.Uint16(frame[12:14])
	if etherType == 0x0806 {
		return true
	}
	if etherType != 0x0800 {
		return false
	}
	ip := frame[14:]
	if len(ip) < 20 || ip[0]>>4 != 4 {
		return false
	}
	// Management NIC in proxy mode may only exchange ARP and host-agent/DHCP packets with 10.0.2.2;
	// drop 10.0.2.3 (SLIRP host DNS) and any routed external internet traffic.
	if ip[12] != 10 || ip[13] != 0 || ip[14] != 2 || ip[15] != 2 {
		return false
	}
	if ip[9] == 17 && binary.BigEndian.Uint16(ip[6:8])&0x3fff == 0 {
		hdrLen := int(ip[0]&15) * 4
		if hdrLen >= 20 && len(ip) >= hdrLen+4 && binary.BigEndian.Uint16(ip[hdrLen:hdrLen+2]) == 53 {
			return false
		}
	}
	return true
}

func (r *managementRelay) matches(cfg VMConfig) bool {
	if r.vmDir != cfg.VMDir || r.qemuPath != cfg.QEMUPath || r.isolateProxy != cfg.IsolateProxy {
		return false
	}
	return r.outSock == cfg.ManagementOutSock && r.inSock == cfg.ManagementInSock
}

func requireUnixManagement(outSock, inSock string, outPort, inPort int) error {
	if err := packetbridge.RequireUnixEndpoint(outSock, outPort); err != nil {
		return err
	}
	if err := packetbridge.RequireUnixEndpoint(inSock, inPort); err != nil {
		return err
	}
	if outSock == inSock {
		return networkmsg.Error("management_ports", nil)
	}
	return nil
}

// EnsureManagementNetwork 仅建立或复用带对端鉴权的 AF_UNIX 管理网卡中继。
func (s *Server) EnsureManagementNetwork(cfg VMConfig) (VMConfig, error) {
	if err := requireUnixManagement(cfg.ManagementOutSock, cfg.ManagementInSock, cfg.ManagementOutPort, cfg.ManagementInPort); err != nil {
		return cfg, err
	}
	key := vmRegistryKey(cfg.DriverID, cfg.VMName)
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing := s.management[key]; existing != nil {
		if existing.matches(cfg) {
			cfg.ManagementOutSock = existing.outSock
			cfg.ManagementInSock = existing.inSock
			cfg.ManagementOutPort = existing.outPort
			cfg.ManagementInPort = existing.inPort
			return cfg, nil
		}
		delete(s.management, key)
		existing.close()
	}
	relay, err := newManagementRelay(
		cfg.ManagementOutSock,
		cfg.ManagementInSock,
		cfg.ManagementOutPort,
		cfg.ManagementInPort,
		cfg.VMDir,
		cfg.QEMUPath,
		nil,
		cfg.IsolateProxy,
	)
	if err != nil {
		return cfg, networkmsg.Error("management_channel", err)
	}
	if s.management == nil {
		s.management = map[string]*managementRelay{}
	}
	s.management[key] = relay
	cfg.ManagementOutSock = relay.outSock
	cfg.ManagementInSock = relay.inSock
	cfg.ManagementOutPort = relay.outPort
	cfg.ManagementInPort = relay.inPort
	return cfg, nil
}

func (s *Server) StopManagementNetwork(vmName string) {
	key := normalizeVMRegistryKey(vmName)
	s.mu.Lock()
	defer s.mu.Unlock()
	relay := s.management[key]
	delete(s.management, key)
	if relay != nil {
		relay.close()
	}
}
