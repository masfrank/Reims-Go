package proxybridge

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dialTimeout            = 10 * time.Second
	maxHTTPConnectRespSize = 16 * 1024
)

// Dialer establishes outbound TCP streams through the configured SOCKS5 or HTTP
// CONNECT proxy (plus optional 2-hop relay chain), never falling back to direct egress.
type Dialer struct {
	cfg RuntimeConfig
	net *net.Dialer
}

// NewDialer builds a Dialer from a normalized copy of cfg.
func NewDialer(cfg RuntimeConfig) *Dialer {
	return &Dialer{
		cfg: NormalizeRuntimeConfig(cfg),
		net: &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second},
	}
}

// DialContext implements Transport.DialContext for internal DoH/DNS over proxy.
func (d *Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("proxy dialer refuses non-tcp network %q", network)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("invalid target port %q: %w", portStr, err)
	}
	return d.DialTarget(ctx, host, uint16(port))
}

// DialTarget opens a proxied TCP connection to host:port with full context cancellation.
func (d *Dialer) DialTarget(ctx context.Context, host string, port uint16) (net.Conn, error) {
	if port == 0 {
		return nil, fmt.Errorf("invalid target port 0")
	}
	if err := ValidateTargetHost(host); err != nil {
		return nil, err
	}
	if err := ValidateRuntimeConfig(d.cfg); err != nil {
		return nil, err
	}
	if d.cfg.RelayType != "" {
		return d.dialViaRelay(ctx, host, port)
	}
	addr := net.JoinHostPort(d.cfg.Host, strconv.Itoa(d.cfg.Port))
	conn, err := d.net.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	out, err := performHandshake(ctx, conn, d.cfg.ProxyType, d.cfg.Username, d.cfg.Password, host, port)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return out, nil
}

func (d *Dialer) dialViaRelay(ctx context.Context, targetHost string, targetPort uint16) (net.Conn, error) {
	relayAddr := net.JoinHostPort(d.cfg.RelayHost, strconv.Itoa(d.cfg.RelayPort))
	conn, err := d.net.DialContext(ctx, "tcp", relayAddr)
	if err != nil {
		return nil, err
	}
	tunneled, err := performHandshake(
		ctx, conn, d.cfg.RelayType, d.cfg.RelayUsername, d.cfg.RelayPassword,
		d.cfg.Host, uint16(d.cfg.Port),
	)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	out, err := performHandshake(
		ctx, tunneled, d.cfg.ProxyType, d.cfg.Username, d.cfg.Password,
		targetHost, targetPort,
	)
	if err != nil {
		_ = tunneled.Close()
		return nil, err
	}
	return out, nil
}

func performHandshake(ctx context.Context, conn net.Conn, proxyType, user, pass, host string, port uint16) (net.Conn, error) {
	var (
		mu       sync.Mutex
		finished bool
	)
	stopCancel := context.AfterFunc(ctx, func() {
		mu.Lock()
		done := finished
		mu.Unlock()
		if !done {
			_ = conn.SetDeadline(time.Now())
			_ = conn.Close()
		}
	})
	defer func() {
		mu.Lock()
		finished = true
		mu.Unlock()
		stopCancel()
		_ = conn.SetDeadline(time.Time{})
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(dialTimeout))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch proxyType {
	case proxyTypeSOCKS5:
		if err := socks5Handshake(conn, user, pass, host, port); err != nil {
			return nil, err
		}
		return conn, nil
	case proxyTypeHTTP:
		return httpConnectHandshake(conn, user, pass, host, port)
	default:
		return nil, fmt.Errorf("unsupported proxy type %q", proxyType)
	}
}

func socks5Handshake(conn net.Conn, user, pass, host string, port uint16) error {
	methods := []byte{0x05, 0x01, 0x00}
	if user != "" || pass != "" {
		methods = []byte{0x05, 0x01, 0x02}
	}
	if _, err := conn.Write(methods); err != nil {
		return err
	}
	var choice [2]byte
	if _, err := io.ReadFull(conn, choice[:]); err != nil {
		return err
	}
	if choice[0] != 0x05 {
		return fmt.Errorf("unexpected socks version %d", choice[0])
	}
	switch choice[1] {
	case 0x00:
	case 0x02:
		if len(user) > 255 || len(pass) > 255 {
			return fmt.Errorf("socks5 credentials exceed 255 bytes")
		}
		auth := make([]byte, 0, 3+len(user)+len(pass))
		auth = append(auth, 0x01, byte(len(user)))
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			return err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return err
		}
		if authResp[0] != 0x01 {
			return fmt.Errorf("unexpected socks5 subnegotiation version %d", authResp[0])
		}
		if authResp[1] != 0x00 {
			return fmt.Errorf("socks5 username/password rejected (status %d)", authResp[1])
		}
	default:
		return fmt.Errorf("socks5 auth method rejected (method %d)", choice[1])
	}

	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00)
	if ip, err := netip.ParseAddr(host); err == nil {
		u := ip.Unmap()
		if u.Is4() {
			req = append(req, 0x01)
			ip4 := u.As4()
			req = append(req, ip4[:]...)
		} else {
			req = append(req, 0x04)
			ip16 := u.As16()
			req = append(req, ip16[:]...)
		}
	} else {
		if len(host) > 255 {
			return fmt.Errorf("socks5 target domain exceeds 255 bytes")
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	var pbuf [2]byte
	binary.BigEndian.PutUint16(pbuf[:], port)
	req = append(req, pbuf[:]...)
	if _, err := conn.Write(req); err != nil {
		return err
	}

	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return err
	}
	if hdr[0] != 0x05 || hdr[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed (ver=%d rep=%d)", hdr[0], hdr[1])
	}
	var discardLen int
	switch hdr[3] {
	case 0x01:
		discardLen = 4 + 2
	case 0x04:
		discardLen = 16 + 2
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		discardLen = int(l[0]) + 2
	default:
		return fmt.Errorf("invalid socks5 bound address type %d", hdr[3])
	}
	var discard [260]byte
	if _, err := io.ReadFull(conn, discard[:discardLen]); err != nil {
		return err
	}
	return nil
}

func httpConnectHandshake(conn net.Conn, user, pass, host string, port uint16) (net.Conn, error) {
	if err := ValidateTargetHost(host); err != nil {
		return nil, err
	}
	authority := net.JoinHostPort(host, strconv.Itoa(int(port)))
	var sb strings.Builder
	sb.WriteString("CONNECT ")
	sb.WriteString(authority)
	sb.WriteString(" HTTP/1.1\r\nHost: ")
	sb.WriteString(authority)
	sb.WriteString("\r\nProxy-Connection: Keep-Alive\r\n")
	if user != "" || pass != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		sb.WriteString("Proxy-Authorization: Basic ")
		sb.WriteString(cred)
		sb.WriteString("\r\n")
	}
	sb.WriteString("\r\n")
	if _, err := io.WriteString(conn, sb.String()); err != nil {
		return nil, err
	}

	lr := &io.LimitedReader{R: conn, N: maxHTTPConnectRespSize}
	br := bufio.NewReader(lr)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("http connect read status: %w", err)
	}
	statusFields := strings.SplitN(strings.TrimSpace(statusLine), " ", 3)
	if len(statusFields) < 2 || !strings.HasPrefix(statusFields[0], "HTTP/") {
		return nil, fmt.Errorf("invalid http connect response %q", strings.TrimSpace(statusLine))
	}
	code, err := strconv.Atoi(statusFields[1])
	if err != nil || code < 200 || code > 299 {
		return nil, fmt.Errorf("http connect failed: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("http connect headers truncated: %w", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if br.Buffered() > 0 {
		// Preserve server bytes already buffered alongside HTTP 200 headers.
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	if c.r.Buffered() > 0 {
		return c.r.Read(p)
	}
	return c.Conn.Read(p)
}

func (c *bufferedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return c.Conn.Close()
}
