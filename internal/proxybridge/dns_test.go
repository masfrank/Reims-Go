package proxybridge

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func packQuery(t *testing.T, name string, qtype uint16) []byte {
	t.Helper()
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	wire, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func unpackResp(t *testing.T, wire []byte) *dns.Msg {
	t.Helper()
	var m dns.Msg
	if err := m.Unpack(wire); err != nil {
		t.Fatalf("unpack dns reply: %v", err)
	}
	return &m
}

func TestDNSResolverModesAndHardening(t *testing.T) {
	t.Run("fake_ip strict validation, AAAA/HTTPS suppression, and epoch reset", func(t *testing.T) {
		r := newDNSResolver(RuntimeConfig{ProxyType: "socks5", Host: "127.0.0.1", Port: 1080, DNSMode: "fake_ip"}, NewDialer(RuntimeConfig{Host: "127.0.0.1", Port: 1080}))

		resp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "api.anthropic.com", dns.TypeA), maxUDPDNSBytes))
		if resp.Rcode != dns.RcodeSuccess || len(resp.Answer) != 1 {
			t.Fatalf("fake_ip A = rcode %d answers %d", resp.Rcode, len(resp.Answer))
		}
		fakeIP, _ := netip.AddrFromSlice(resp.Answer[0].(*dns.A).A.To4())
		if !IsFakeIP(fakeIP) {
			t.Fatalf("expected fake IP in 198.18.0.0/15, got %s", fakeIP)
		}
		if dom, ok := r.LookupFakeIP(fakeIP); !ok || dom != "api.anthropic.com" {
			t.Fatalf("LookupFakeIP(%s) = (%q, %v)", fakeIP, dom, ok)
		}

		// Same domain returns identical FakeIP within epoch.
		resp2 := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "api.anthropic.com", dns.TypeA), maxUDPDNSBytes))
		if ip2, _ := netip.AddrFromSlice(resp2.Answer[0].(*dns.A).A.To4()); ip2 != fakeIP {
			t.Fatalf("fake_ip changed within epoch: %s -> %s", fakeIP, ip2)
		}

		// IP literals, local, internal, single-label must return NXDOMAIN without allocating FakeIP.
		for _, bad := range []string{"127.0.0.1", "192.168.1.5", "localhost", "host.local", "svc.internal", "gw.home.arpa", "intranet"} {
			badResp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, bad, dns.TypeA), maxUDPDNSBytes))
			if badResp.Rcode != dns.RcodeNameError || len(badResp.Answer) != 0 {
				t.Errorf("fake_ip(%q) = rcode %d answers %d, want NXDOMAIN", bad, badResp.Rcode, len(badResp.Answer))
			}
		}

		// AAAA and HTTPS queries return NOERROR empty (no IPv6 leak).
		for _, qt := range []uint16{dns.TypeAAAA, dns.TypeHTTPS} {
			qResp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "api.anthropic.com", qt), maxUDPDNSBytes))
			if qResp.Rcode != dns.RcodeSuccess || len(qResp.Answer) != 0 {
				t.Errorf("fake_ip type %d = rcode %d answers %d, want NOERROR empty", qt, qResp.Rcode, len(qResp.Answer))
			}
		}

		// Epoch change invalidates previous FakeIP mapping immediately.
		r.Update(RuntimeConfig{ProxyType: "socks5", Host: "127.0.0.1", Port: 1081, DNSMode: "fake_ip"}, NewDialer(RuntimeConfig{Host: "127.0.0.1", Port: 1081}))
		if _, ok := r.LookupFakeIP(fakeIP); ok {
			t.Fatalf("expected old fake IP %s invalidated across epoch", fakeIP)
		}
	})

	t.Run("doh dials strictly via proxy dialer and blocks LAN A records", func(t *testing.T) {
		dohSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			body, _ := io.ReadAll(req.Body)
			var q dns.Msg
			_ = q.Unpack(body)
			resp := new(dns.Msg)
			resp.SetReply(&q)
			switch strings.TrimSuffix(q.Question[0].Name, ".") {
			case "lan.example":
				resp.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("192.168.1.9")}}
			default:
				resp.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("93.184.216.34")}}
			}
			wire, _ := resp.Pack()
			w.Header().Set("Content-Type", "application/dns-message")
			_, _ = w.Write(wire)
		}))
		t.Cleanup(dohSrv.Close)

		var dialCount int
		var mu sync.Mutex
		socks := startMockSocks5(t, "", "", 0, func(target string, c net.Conn) {
			mu.Lock()
			dialCount++
			mu.Unlock()
			forwardToTarget(target, c)
		})
		sh, sp := socks.addrPort()
		cfg := RuntimeConfig{ProxyType: "socks5", Host: sh, Port: sp, DNSMode: "doh", DoHURL: dohSrv.URL}
		r := newDNSResolver(cfg, NewDialer(cfg))
		r.mu.Lock()
		r.tlsConfig = &tls.Config{InsecureSkipVerify: true}
		r.rebuildHTTPClientLocked()
		r.mu.Unlock()

		okResp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "example.com", dns.TypeA), maxUDPDNSBytes))
		if okResp.Rcode != dns.RcodeSuccess || len(okResp.Answer) != 1 || okResp.Answer[0].(*dns.A).A.String() != "93.184.216.34" {
			t.Fatalf("DoH A response unexpected: %+v", okResp)
		}
		mu.Lock()
		gotDials := dialCount
		mu.Unlock()
		if gotDials == 0 {
			t.Fatal("DoH bypassed SOCKS5 dialer")
		}

		// Localhost / .local never leave to upstream DoH.
		localResp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "printer.local", dns.TypeA), maxUDPDNSBytes))
		if localResp.Rcode != dns.RcodeNameError {
			t.Fatalf("expected NXDOMAIN for .local, got %d", localResp.Rcode)
		}

		// Private IP returned by upstream DoH is refused when AllowLAN is false.
		lanResp := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "lan.example", dns.TypeA), maxUDPDNSBytes))
		if lanResp.Rcode != dns.RcodeRefused {
			t.Fatalf("expected REFUSED for private IP answer when AllowLAN=false, got %d", lanResp.Rcode)
		}
	})

	t.Run("proxy_tcp truncates oversized UDP answers and enforces semaphore", func(t *testing.T) {
		dnsLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dnsLn.Close() })

		blockCh := make(chan struct{})
		t.Cleanup(func() { close(blockCh) })
		var slowMode sync.Mutex
		isSlow := false

		go func() {
			for {
				c, err := dnsLn.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					var lb [2]byte
					if _, err := io.ReadFull(conn, lb[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(lb[:]))
					qb := make([]byte, n)
					if _, err := io.ReadFull(conn, qb); err != nil {
						return
					}
					slowMode.Lock()
					s := isSlow
					slowMode.Unlock()
					if s {
						<-blockCh
						return
					}
					var q dns.Msg
					_ = q.Unpack(qb)
					resp := new(dns.Msg)
					resp.SetReply(&q)
					for i := 0; i < 40; i++ {
						resp.Answer = append(resp.Answer, &dns.TXT{
							Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 60},
							Txt: []string{fmt.Sprintf("chunk-%02d-%s", i, strings.Repeat("x", 48))},
						})
					}
					wire, _ := resp.Pack()
					out := make([]byte, 2+len(wire))
					binary.BigEndian.PutUint16(out[:2], uint16(len(wire)))
					copy(out[2:], wire)
					_, _ = conn.Write(out)
				}(c)
			}
		}()

		socks := startMockSocks5(t, "", "", 0, forwardToTarget)
		sh, sp := socks.addrPort()
		cfg := RuntimeConfig{ProxyType: "socks5", Host: sh, Port: sp, DNSMode: "proxy_tcp", UpstreamDNS: dnsLn.Addr().String()}
		r := newDNSResolver(cfg, NewDialer(cfg))

		rawReply := r.HandlePacket(context.Background(), packQuery(t, "big.example.com", dns.TypeTXT), maxUDPDNSBytes)
		if len(rawReply) > maxUDPDNSBytes {
			t.Fatalf("UDP reply %d bytes exceeded MTU cap %d", len(rawReply), maxUDPDNSBytes)
		}

		// Test maxDNSInFlight semaphore saturation returns SERVFAIL immediately.
		slowMode.Lock()
		isSlow = true
		slowMode.Unlock()
		var wg sync.WaitGroup
		results := make(chan int, 60)
		for i := 0; i < 60; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				defer cancel()
				wire := r.HandlePacket(ctx, packQuery(t, fmt.Sprintf("flood%d.example.com", idx), dns.TypeA), maxUDPDNSBytes)
				results <- unpackResp(t, wire).Rcode
			}(i)
		}
		wg.Wait()
		close(results)
		var servfail int
		for code := range results {
			if code == dns.RcodeServerFailure {
				servfail++
			}
		}
		if servfail == 0 {
			t.Fatal("expected concurrency limit SERVFAIL under >48 concurrent queries")
		}
	})
}

func TestDNSPhase6HardeningAndAllowLANPolicy(t *testing.T) {
	if dom, err := ValidateDomain("_dmarc.example.com"); err != nil || dom != "_dmarc.example.com" {
		t.Fatalf("expected underscore DNS label allowed, got (%q, %v)", dom, err)
	}
	for _, blocked := range []string{"_dns.resolver.arpa", "nas.lan", "box.localdomain", "intranet.corp", "printer.home", "10.in-addr.arpa"} {
		if _, err := ValidateDomain(blocked); err == nil {
			t.Errorf("ValidateDomain(%q) unexpectedly passed", blocked)
		}
	}
	if !IsBlockedLANIP(netip.MustParseAddr("192.168.1.50")) || IsAlwaysBlockedIP(netip.MustParseAddr("192.168.1.50")) {
		t.Fatal("RFC1918 192.168.1.50 must be LAN-blocked only, not always-blocked")
	}
	for _, critical := range []string{"127.0.0.1", "169.254.169.254", "0.0.0.0", "198.18.0.5"} {
		if !IsAlwaysBlockedIP(netip.MustParseAddr(critical)) {
			t.Errorf("IsAlwaysBlockedIP(%s) = false, want true", critical)
		}
	}

	r := newDNSResolver(RuntimeConfig{ProxyType: "socks5", Host: "127.0.0.1", Port: 1080, DNSMode: "fake_ip"}, NewDialer(RuntimeConfig{Host: "127.0.0.1", Port: 1080}))
	if svcb := unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "api.anthropic.com", dns.TypeSVCB), maxUDPDNSBytes)); svcb.Rcode != dns.RcodeSuccess || len(svcb.Answer) != 0 {
		t.Fatalf("expected SVCB suppressed (NOERROR empty), got rcode=%d answers=%d", svcb.Rcode, len(svcb.Answer))
	}
	_ = unpackResp(t, r.HandlePacket(context.Background(), packQuery(t, "cache-reset.example", dns.TypeA), maxUDPDNSBytes))
	r.mu.Lock()
	r.cache[dnsCacheKey{epoch: r.epoch, qname: "cache-reset.example", qtype: dns.TypeA}] = dnsCacheEntry{expires: time.Now().Add(time.Minute)}
	prevEpoch := r.epoch
	r.mu.Unlock()
	r.FlushCache()
	r.mu.Lock()
	afterEpoch := r.epoch
	cacheLen := len(r.cache)
	r.mu.Unlock()
	if afterEpoch != prevEpoch+1 || cacheLen != 0 {
		t.Fatalf("FlushCache failed: epoch %d->%d cacheLen=%d", prevEpoch, afterEpoch, cacheLen)
	}
}
