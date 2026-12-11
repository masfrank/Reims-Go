package proxybridge

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockSocks5Server struct {
	ln       net.Listener
	user     string
	pass     string
	delay    time.Duration
	onTarget func(target string, clientConn net.Conn)
}

func startMockSocks5(t *testing.T, user, pass string, delay time.Duration, onTarget func(string, net.Conn)) *mockSocks5Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &mockSocks5Server{ln: ln, user: user, pass: pass, delay: delay, onTarget: onTarget}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

func (s *mockSocks5Server) addrPort() (string, int) {
	host, portStr, _ := net.SplitHostPort(s.ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func (s *mockSocks5Server) serve(c net.Conn) {
	defer c.Close()
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	needAuth := s.user != "" || s.pass != ""
	if needAuth {
		_, _ = c.Write([]byte{0x05, 0x02})
		var ver [2]byte
		if _, err := io.ReadFull(c, ver[:]); err != nil {
			return
		}
		ubuf := make([]byte, ver[1])
		if _, err := io.ReadFull(c, ubuf); err != nil {
			return
		}
		var plen [1]byte
		if _, err := io.ReadFull(c, plen[:]); err != nil {
			return
		}
		pbuf := make([]byte, plen[0])
		if _, err := io.ReadFull(c, pbuf); err != nil {
			return
		}
		if string(ubuf) != s.user || string(pbuf) != s.pass {
			_, _ = c.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = c.Write([]byte{0x01, 0x00})
	} else {
		_, _ = c.Write([]byte{0x05, 0x00})
	}

	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil || req[0] != 0x05 || req[1] != 0x01 {
		return
	}
	var host string
	switch req[3] {
	case 0x01:
		var b [4]byte
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return
		}
		host = netip.AddrFrom4(b).String()
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		db := make([]byte, l[0])
		if _, err := io.ReadFull(c, db); err != nil {
			return
		}
		host = string(db)
	case 0x04:
		var b [16]byte
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return
		}
		host = netip.AddrFrom16(b).String()
	default:
		return
	}
	var pb [2]byte
	if _, err := io.ReadFull(c, pb[:]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(pb[:])
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	if s.onTarget != nil {
		s.onTarget(target, c)
	}
}

type mockHTTPConnectServer struct {
	ln       net.Listener
	user     string
	pass     string
	onTarget func(target string, c net.Conn)
}

func startMockHTTPConnect(t *testing.T, user, pass string, onTarget func(string, net.Conn)) *mockHTTPConnectServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &mockHTTPConnectServer{ln: ln, user: user, pass: pass, onTarget: onTarget}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

func (s *mockHTTPConnectServer) addrPort() (string, int) {
	host, portStr, _ := net.SplitHostPort(s.ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func (s *mockHTTPConnectServer) serve(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	reqLine, err := br.ReadString('\n')
	if err != nil {
		return
	}
	parts := strings.Fields(reqLine)
	if len(parts) < 2 || parts[0] != "CONNECT" {
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	var authHeader string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		if line == "\r\n" || line == "\n" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "proxy-authorization:") {
			authHeader = strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		}
	}
	if s.user != "" || s.pass != "" {
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(s.user+":"+s.pass))
		if authHeader != want {
			_, _ = io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
			return
		}
	}
	if s.onTarget != nil {
		s.onTarget(parts[1], &bufferedMockConn{Conn: c, r: br})
		return
	}
	_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
}

type bufferedMockConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedMockConn) Read(p []byte) (int, error) {
	if c.r.Buffered() > 0 {
		return c.r.Read(p)
	}
	return c.Conn.Read(p)
}

func forwardToTarget(target string, src net.Conn) {
	dst, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		return
	}
	defer dst.Close()
	closeWrite := func(c net.Conn) {
		if cw, ok := c.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = c.Close()
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		closeWrite(dst)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(src, dst)
		closeWrite(src)
	}()
	wg.Wait()
}

func TestDialerSOCKS5HTTPAndRelay(t *testing.T) {
	t.Run("socks5 no auth domain passthrough", func(t *testing.T) {
		srv := startMockSocks5(t, "", "", 0, func(target string, c net.Conn) {
			_, _ = io.WriteString(c, "target="+target)
		})
		host, port := srv.addrPort()
		d := NewDialer(RuntimeConfig{ProxyType: "socks5", Host: host, Port: port})
		conn, err := d.DialTarget(context.Background(), "api.anthropic.com", 443)
		if err != nil {
			t.Fatalf("DialTarget: %v", err)
		}
		defer conn.Close()
		got, err := io.ReadAll(conn)
		if err != nil || string(got) != "target=api.anthropic.com:443" {
			t.Fatalf("got %q (%v), want target=api.anthropic.com:443", string(got), err)
		}
	})

	t.Run("socks5 auth success and failure", func(t *testing.T) {
		srv := startMockSocks5(t, "alice", "s3cret", 0, func(target string, c net.Conn) {
			_, _ = io.WriteString(c, "ok:"+target)
		})
		host, port := srv.addrPort()
		good := NewDialer(RuntimeConfig{ProxyType: "socks5", Host: host, Port: port, Username: "alice", Password: "s3cret"})
		conn, err := good.DialTarget(context.Background(), "claude.ai", 443)
		if err != nil {
			t.Fatalf("DialTarget auth success: %v", err)
		}
		got, _ := io.ReadAll(conn)
		_ = conn.Close()
		if string(got) != "ok:claude.ai:443" {
			t.Fatalf("got %q", string(got))
		}

		bad := NewDialer(RuntimeConfig{ProxyType: "socks5", Host: host, Port: port, Username: "alice", Password: "wrong"})
		if _, err := bad.DialTarget(context.Background(), "claude.ai", 443); err == nil {
			t.Fatal("expected auth failure")
		}
	})

	t.Run("http connect auth with pipelined data", func(t *testing.T) {
		srv := startMockHTTPConnect(t, "u1", "p1", func(target string, c net.Conn) {
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\nProxy-Agent: test\r\n\r\nPIPELINED:"+target)
		})
		host, port := srv.addrPort()
		d := NewDialer(RuntimeConfig{ProxyType: "http", Host: host, Port: port, Username: "u1", Password: "p1"})
		conn, err := d.DialTarget(context.Background(), "93.184.216.34", 443)
		if err != nil {
			t.Fatalf("DialTarget http: %v", err)
		}
		got, _ := io.ReadAll(conn)
		_ = conn.Close()
		if string(got) != "PIPELINED:93.184.216.34:443" {
			t.Fatalf("pipelined body lost/mismatched: %q", string(got))
		}
	})

	t.Run("2-hop relay chain socks5 -> http", func(t *testing.T) {
		exitHTTP := startMockHTTPConnect(t, "eu", "ep", func(target string, c net.Conn) {
			_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\nEXIT:"+target)
		})
		eh, ep := exitHTTP.addrPort()

		relaySocks := startMockSocks5(t, "ru", "rp", 0, func(target string, c net.Conn) {
			forwardToTarget(target, c)
		})
		rh, rp := relaySocks.addrPort()

		d := NewDialer(RuntimeConfig{
			ProxyType:     "http",
			Host:          eh,
			Port:          ep,
			Username:      "eu",
			Password:      "ep",
			RelayType:     "socks5",
			RelayHost:     rh,
			RelayPort:     rp,
			RelayUsername: "ru",
			RelayPassword: "rp",
		})
		conn, err := d.DialTarget(context.Background(), "example.com", 8443)
		if err != nil {
			t.Fatalf("DialTarget 2-hop relay: %v", err)
		}
		got, _ := io.ReadAll(conn)
		_ = conn.Close()
		if string(got) != "EXIT:example.com:8443" {
			t.Fatalf("2-hop got %q", string(got))
		}
	})

	t.Run("context cancel aborts slow handshake", func(t *testing.T) {
		srv := startMockSocks5(t, "", "", 2*time.Second, nil)
		host, port := srv.addrPort()
		d := NewDialer(RuntimeConfig{ProxyType: "socks5", Host: host, Port: port})
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := d.DialTarget(ctx, "example.com", 443)
		if err == nil || (!errors.Is(err, context.DeadlineExceeded) && time.Since(start) > time.Second) {
			t.Fatalf("expected prompt cancellation, got %v after %v", err, time.Since(start))
		}
	})
}

func TestPolicyValidationAndLANBlocking(t *testing.T) {
	badHosts := []string{
		"", "bad host", "evil.com\r\nInjected: 1", "foo\x00bar", "foo\x7fbar", "host/path", "user@host",
	}
	for _, h := range badHosts {
		if err := ValidateTargetHost(h); err == nil {
			t.Errorf("ValidateTargetHost(%q) = nil, want error", h)
		}
	}
	if err := ValidateTargetHost("api.anthropic.com"); err != nil {
		t.Fatalf("ValidateTargetHost(api.anthropic.com): %v", err)
	}

	badDomains := []string{
		"127.0.0.1", "192.168.1.1", "::1", "localhost", "a.localhost",
		"macbook.local", "db.internal", "router.home.arpa", "singlelabel",
		"bad domain.com", "1.2.3.4", "-bad.com", "bad-.com",
	}
	for _, dom := range badDomains {
		if _, err := ValidateDomain(dom); err == nil {
			t.Errorf("ValidateDomain(%q) = ok, want reject", dom)
		}
	}
	if got, err := ValidateDomain("API.Anthropic.COM."); err != nil || got != "api.anthropic.com" {
		t.Fatalf("ValidateDomain(API.Anthropic.COM.) = (%q, %v)", got, err)
	}

	blocked := []string{"0.0.0.0", "127.0.0.1", "10.0.2.15", "100.64.0.1", "169.254.1.1", "172.16.0.1", "192.168.1.1", "198.18.0.10", "224.0.0.1", "::1", "fe80::1", "fc00::1"}
	for _, s := range blocked {
		if !IsBlockedLANIP(netip.MustParseAddr(s)) {
			t.Errorf("IsBlockedLANIP(%s) = false, want true", s)
		}
	}
	if IsBlockedLANIP(netip.MustParseAddr("1.1.1.1")) || IsBlockedLANIP(netip.MustParseAddr("93.184.216.34")) {
		t.Fatal("public IPv4 flagged as LAN")
	}
}
