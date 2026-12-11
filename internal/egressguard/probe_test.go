package egressguard

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Nwflower/reims-go/internal/proxybridge"
	"github.com/miekg/dns"
)

func startLocalMockSOCKS5(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(src net.Conn) {
				defer src.Close()
				var h [2]byte
				if _, err := io.ReadFull(src, h[:]); err != nil || h[0] != 0x05 {
					return
				}
				m := make([]byte, h[1])
				if _, err := io.ReadFull(src, m); err != nil {
					return
				}
				_, _ = src.Write([]byte{0x05, 0x00})
				var req [4]byte
				if _, err := io.ReadFull(src, req[:]); err != nil {
					return
				}
				var host string
				switch req[3] {
				case 0x01:
					var b [4]byte
					_, _ = io.ReadFull(src, b[:])
					host = netip.AddrFrom4(b).String()
				case 0x03:
					var l [1]byte
					_, _ = io.ReadFull(src, l[:])
					db := make([]byte, l[0])
					_, _ = io.ReadFull(src, db)
					host = string(db)
				default:
					return
				}
				var pb [2]byte
				_, _ = io.ReadFull(src, pb[:])
				port := binary.BigEndian.Uint16(pb[:])
				dst, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
				if err != nil {
					return
				}
				defer dst.Close()
				_, _ = src.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
				var pipe sync.WaitGroup
				pipe.Add(2)
				go func() { defer pipe.Done(); _, _ = io.Copy(dst, src); _ = dst.Close() }()
				go func() { defer pipe.Done(); _, _ = io.Copy(src, dst); _ = src.Close() }()
				pipe.Wait()
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return h, p
}

func TestRunAuditFullFlowWithMockGeoIPAndDoH(t *testing.T) {
	sh, sp := startLocalMockSOCKS5(t)

	mode := "us"
	var mu sync.Mutex
	geoSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dns-query" {
			body, _ := io.ReadAll(r.Body)
			var q dns.Msg
			_ = q.Unpack(body)
			resp := new(dns.Msg)
			resp.SetReply(&q)
			resp.Answer = []dns.RR{&dns.A{
				Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
				A:   net.ParseIP("160.79.104.10"),
			}}
			wire, _ := resp.Pack()
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(wire)
			return
		}
		mu.Lock()
		cur := mode
		mu.Unlock()
		switch cur {
		case "hk":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ip":"203.0.113.88","country_code":"HK","timezone":{"id":"Asia/Hong_Kong"}}`)
		case "503":
			http.Error(w, "busy", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ip":"198.51.100.77","country_code":"US","region":"California","city":"San Jose","timezone":{"id":"America/Los_Angeles"},"connection":{"asn":13335,"org":"Cloudflare"}}`)
		}
	}))
	t.Cleanup(geoSrv.Close)

	runtimeCfg := proxybridge.RuntimeConfig{
		ProxyType: "socks5",
		Host:      sh,
		Port:      sp,
		DNSMode:   "doh",
		DoHURL:    geoSrv.URL + "/dns-query",
	}
	policy := ExitPolicy{
		Mode:              GateModeEnforce,
		BlockedCountries:  DefaultBlockedCountries,
		AutoPinFirstIP:    true,
		MaxDistinctIPs48h: 3,
		MaxCountries48h:   1,
		FailOnUnknown:     true,
		Endpoints:         []string{geoSrv.URL + "/geo"},
	}

	tlsCfg := geoSrv.Client().Transport.(*http.Transport).TLSClientConfig
	rep := RunAudit(context.Background(), AuditRequest{
		VMName:      "mac1",
		Runtime:     runtimeCfg,
		Policy:      policy,
		State:       VMState{Version: 1},
		TestTLSConf: tlsCfg,
	})
	if rep.Overall != VerdictPass || !rep.LeaseOpen || rep.Snapshot == nil || rep.Snapshot.Country != "US" || rep.Snapshot.ASN != "AS13335" {
		t.Fatalf("US RunAudit = %+v", rep)
	}

	// Switch GeoIP output to blocked HK -> gate must deny lease immediately.
	mu.Lock()
	mode = "hk"
	mu.Unlock()
	repHK := RunAudit(context.Background(), AuditRequest{
		VMName:      "mac1",
		Runtime:     runtimeCfg,
		Policy:      policy,
		TestTLSConf: tlsCfg,
	})
	if repHK.Overall != VerdictFail || repHK.LeaseOpen || !strings.Contains(repHK.LeaseRevokedReason, "blocked_country:HK") {
		t.Fatalf("HK RunAudit = %+v", repHK)
	}

	// Switch to HTTP 503 -> unknown verdict; closed under FailOnUnknown=true, open under FailOnUnknown=false.
	mu.Lock()
	mode = "503"
	mu.Unlock()
	repUnkClosed := RunAudit(context.Background(), AuditRequest{
		VMName:      "mac1",
		Runtime:     runtimeCfg,
		Policy:      policy,
		TestTLSConf: tlsCfg,
	})
	if repUnkClosed.Overall != VerdictUnknown || repUnkClosed.LeaseOpen {
		t.Fatalf("503 FailOnUnknown=true = %+v", repUnkClosed)
	}
	policyAllowUnk := policy
	policyAllowUnk.FailOnUnknown = false
	repUnkOpen := RunAudit(context.Background(), AuditRequest{
		VMName:      "mac1",
		Runtime:     runtimeCfg,
		Policy:      policyAllowUnk,
		TestTLSConf: tlsCfg,
	})
	if repUnkOpen.Overall != VerdictUnknown || !repUnkOpen.LeaseOpen {
		t.Fatalf("503 FailOnUnknown=false = %+v", repUnkOpen)
	}
}

func TestProbeDNSFailureTraceFallbackAndAutoPinOff(t *testing.T) {
	sh, sp := startLocalMockSOCKS5(t)

	dnsMode := "servfail"
	var mu sync.Mutex
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dns-query":
			body, _ := io.ReadAll(r.Body)
			var q dns.Msg
			_ = q.Unpack(body)
			resp := new(dns.Msg)
			resp.SetReply(&q)
			mu.Lock()
			cur := dnsMode
			mu.Unlock()
			switch cur {
			case "servfail":
				resp.Rcode = dns.RcodeServerFailure
			case "empty":
				resp.Rcode = dns.RcodeSuccess
			default:
				resp.Rcode = dns.RcodeSuccess
				resp.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.ParseIP("198.51.100.10"),
				}}
			}
			wire, _ := resp.Pack()
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(wire)
		case "/trace":
			_, _ = io.WriteString(w, "ip=198.51.100.22\nloc=XX\n")
		case "/geo":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ip":"198.51.100.22","country_code":"US","region":"Virginia","city":"Ashburn","org":"AS13335 Cloudflare Inc"}`)
		}
	}))
	t.Cleanup(srv.Close)

	tlsCfg := srv.Client().Transport.(*http.Transport).TLSClientConfig
	runtimeCfg := proxybridge.RuntimeConfig{
		ProxyType: "socks5",
		Host:      sh,
		Port:      sp,
		DNSMode:   "doh",
		DoHURL:    srv.URL + "/dns-query",
	}
	dialer := proxybridge.NewDialer(runtimeCfg)
	if chk := ProbeDNS(context.Background(), dialer, runtimeCfg, tlsCfg); chk.Verdict != VerdictFail {
		t.Fatalf("SERVFAIL ProbeDNS = %+v, want fail", chk)
	}
	mu.Lock()
	dnsMode = "empty"
	mu.Unlock()
	if chk := ProbeDNS(context.Background(), dialer, runtimeCfg, tlsCfg); chk.Verdict != VerdictUnknown || chk.Code != "dns_empty_answer" {
		t.Fatalf("empty NOERROR ProbeDNS = %+v, want unknown dns_empty_answer", chk)
	}

	mu.Lock()
	dnsMode = "ok"
	mu.Unlock()
	policy := ExitPolicy{
		Mode:              GateModeEnforce,
		BlockedCountries:  DefaultBlockedCountries,
		AutoPinFirstIP:    false,
		MaxDistinctIPs48h: 3,
		MaxCountries48h:   1,
		FailOnUnknown:     true,
		Endpoints:         []string{srv.URL + "/trace", srv.URL + "/geo"},
	}
	rep := RunAudit(context.Background(), AuditRequest{
		VMName:      "mac-nopin",
		Runtime:     runtimeCfg,
		Policy:      policy,
		TestTLSConf: tlsCfg,
	})
	if rep.Overall != VerdictPass || rep.PinnedIP != "" || rep.Snapshot == nil {
		t.Fatalf("unexpected audit result with AutoPinFirstIP=false: %+v", rep)
	}
	if rep.Snapshot.Country != "US" || rep.Snapshot.ASN != "AS13335" {
		t.Fatalf("expected XX trace fallback merge + AS extraction, got %+v", rep.Snapshot)
	}
}

func TestIsProxyTransportErrEOFAndReset(t *testing.T) {
	for _, err := range []error{
		io.EOF,
		io.ErrUnexpectedEOF,
		errors.New("EOF"),
		errors.New("dial socks5: EOF"),
		errors.New("wsarecv: An existing connection was forcibly closed by the remote host"),
		errors.New("write tcp: connection reset by peer"),
	} {
		if !isProxyTransportErr(err) {
			t.Fatalf("expected isProxyTransportErr(%v) = true", err)
		}
	}
	if isProxyTransportErr(nil) || isProxyTransportErr(errors.New("unexpected json syntax")) {
		t.Fatal("expected non-transport error to return false")
	}
}
