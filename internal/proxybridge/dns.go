package proxybridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

const (
	maxDNSInFlight = 48
	maxUDPDNSBytes = 1232
	maxDNSCache    = 2048
	dnsQueryTimeout = 8 * time.Second
)

type dnsCacheKey struct {
	epoch uint64
	qname string
	qtype uint16
}

type dnsCacheEntry struct {
	msg     *dns.Msg
	expires time.Time
}

type fakeIPEntry struct {
	epoch  uint64
	domain string
}

type dnsResolver struct {
	mu          sync.Mutex
	epoch       uint64
	cfg         RuntimeConfig
	dialer      *Dialer
	httpClient  *http.Client
	sem         chan struct{}
	cache       map[dnsCacheKey]dnsCacheEntry
	ipToDomain  map[netip.Addr]fakeIPEntry
	domainToIP  map[string]netip.Addr
	nextFakeOff uint32
	tlsConfig   *tls.Config // Optional override used in loopback tests.
}

func newDNSResolver(cfg RuntimeConfig, dialer *Dialer) *dnsResolver {
	r := &dnsResolver{
		epoch:      1,
		cfg:        NormalizeRuntimeConfig(cfg),
		dialer:     dialer,
		sem:        make(chan struct{}, maxDNSInFlight),
		cache:      make(map[dnsCacheKey]dnsCacheEntry),
		ipToDomain: make(map[netip.Addr]fakeIPEntry),
		domainToIP: make(map[string]netip.Addr),
	}
	r.rebuildHTTPClientLocked()
	return r
}

func (r *dnsResolver) rebuildHTTPClientLocked() {
	dialer := r.dialer
	tr := &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       r.tlsConfig,
	}
	r.httpClient = &http.Client{
		Transport: tr,
		Timeout:   dnsQueryTimeout,
	}
}

func (r *dnsResolver) Update(cfg RuntimeConfig, dialer *Dialer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.httpClient != nil {
		r.httpClient.CloseIdleConnections()
	}
	r.epoch++
	r.cfg = NormalizeRuntimeConfig(cfg)
	r.dialer = dialer
	r.cache = make(map[dnsCacheKey]dnsCacheEntry)
	r.ipToDomain = make(map[netip.Addr]fakeIPEntry)
	r.domainToIP = make(map[string]netip.Addr)
	r.nextFakeOff = 0
	r.rebuildHTTPClientLocked()
}

func (r *dnsResolver) LookupFakeIP(ip netip.Addr) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ent, ok := r.ipToDomain[ip.Unmap()]
	if !ok || ent.epoch != r.epoch {
		return "", false
	}
	return ent.domain, true
}

func (r *dnsResolver) HandlePacket(ctx context.Context, raw []byte, maxBytes int) []byte {
	var req dns.Msg
	if err := req.Unpack(raw); err != nil {
		return nil
	}
	if len(req.Question) == 0 {
		return packDNSFailure(&req, dns.RcodeFormatError, maxBytes)
	}
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		return packDNSFailure(&req, dns.RcodeServerFailure, maxBytes)
	}

	q := req.Question[0]
	if q.Qclass != dns.ClassINET {
		return packDNSFailure(&req, dns.RcodeRefused, maxBytes)
	}
	// Suppress IPv6 resolution immediately so guest macOS never leaks or stalls on AAAA.
	if q.Qtype == dns.TypeAAAA {
		return packDNSEmptyNoError(&req, maxBytes)
	}

	r.mu.Lock()
	epoch := r.epoch
	cfg := r.cfg
	client := r.httpClient
	dialer := r.dialer
	r.mu.Unlock()

	if cfg.DNSMode == dnsModeFakeIP {
		return r.handleFakeIP(&req, q, epoch, maxBytes)
	}

	if q.Qtype == dns.TypeA {
		if domain, err := ValidateDomain(q.Name); err != nil {
			if isBlockedLocalQuery(q.Name) {
				return packDNSFailure(&req, dns.RcodeNameError, maxBytes)
			}
			_ = domain
		}
	} else if isBlockedLocalQuery(q.Name) {
		return packDNSFailure(&req, dns.RcodeNameError, maxBytes)
	}

	key := dnsCacheKey{epoch: epoch, qname: strings.ToLower(q.Name), qtype: q.Qtype}
	if cached := r.getCached(key); cached != nil {
		resp := cached.Copy()
		resp.Id = req.Id
		return packDNSReply(resp, &req, maxBytes)
	}

	qctx, cancel := context.WithTimeout(ctx, dnsQueryTimeout)
	defer cancel()
	wireReq, err := req.Pack()
	if err != nil {
		return packDNSFailure(&req, dns.RcodeFormatError, maxBytes)
	}

	var wireResp []byte
	switch cfg.DNSMode {
	case dnsModeProxyTCP:
		wireResp, err = exchangeTCPDNS(qctx, dialer, cfg.UpstreamDNS, wireReq)
	default:
		wireResp, err = exchangeDoH(qctx, client, cfg.DoHURL, wireReq)
	}
	if err != nil {
		return packDNSFailure(&req, dns.RcodeServerFailure, maxBytes)
	}

	var resp dns.Msg
	if err := resp.Unpack(wireResp); err != nil {
		return packDNSFailure(&req, dns.RcodeServerFailure, maxBytes)
	}
	resp.Id = req.Id
	if !cfg.AllowLAN && !hasOnlyAllowedAnswers(&resp) {
		return packDNSFailure(&req, dns.RcodeRefused, maxBytes)
	}
	r.putCached(key, &resp)
	return packDNSReply(&resp, &req, maxBytes)
}

func (r *dnsResolver) handleFakeIP(req *dns.Msg, q dns.Question, epoch uint64, maxBytes int) []byte {
	domain, err := ValidateDomain(q.Name)
	if err != nil {
		return packDNSFailure(req, dns.RcodeNameError, maxBytes)
	}
	if q.Qtype != dns.TypeA {
		return packDNSEmptyNoError(req, maxBytes)
	}
	ip, ok := r.assignFakeIP(epoch, domain)
	if !ok {
		return packDNSFailure(req, dns.RcodeServerFailure, maxBytes)
	}
	resp := new(dns.Msg)
	resp.SetReply(req)
	resp.RecursionAvailable = true
	resp.Answer = []dns.RR{
		&dns.A{
			Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   ip.AsSlice(),
		},
	}
	return packDNSReply(resp, req, maxBytes)
}

func (r *dnsResolver) assignFakeIP(epoch uint64, domain string) (netip.Addr, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epoch != epoch {
		return netip.Addr{}, false
	}
	if existing, ok := r.domainToIP[domain]; ok {
		return existing, true
	}
	const minOffset uint32 = 10
	const maxOffset uint32 = 131070 // 198.18.0.10 .. 198.19.255.254
	span := maxOffset - minOffset + 1
	for i := uint32(0); i < span; i++ {
		off := minOffset + (r.nextFakeOff+i)%span
		ip := netip.AddrFrom4([4]byte{198, byte(18 + (off >> 16)), byte(off >> 8), byte(off)})
		if _, taken := r.ipToDomain[ip]; taken {
			continue
		}
		r.nextFakeOff = (r.nextFakeOff + i + 1) % span
		r.ipToDomain[ip] = fakeIPEntry{epoch: epoch, domain: domain}
		r.domainToIP[domain] = ip
		return ip, true
	}
	// Reset fake mapping table only on full pool exhaustion within one epoch.
	r.ipToDomain = make(map[netip.Addr]fakeIPEntry)
	r.domainToIP = make(map[string]netip.Addr)
	ip := netip.AddrFrom4([4]byte{198, 18, 0, 10})
	r.nextFakeOff = 1
	r.ipToDomain[ip] = fakeIPEntry{epoch: epoch, domain: domain}
	r.domainToIP[domain] = ip
	return ip, true
}

func (r *dnsResolver) getCached(key dnsCacheKey) *dns.Msg {
	r.mu.Lock()
	defer r.mu.Unlock()
	ent, ok := r.cache[key]
	if !ok {
		return nil
	}
	if time.Now().After(ent.expires) {
		delete(r.cache, key)
		return nil
	}
	return ent.msg
}

func (r *dnsResolver) putCached(key dnsCacheKey, msg *dns.Msg) {
	if msg.Rcode != dns.RcodeSuccess && msg.Rcode != dns.RcodeNameError {
		return
	}
	ttl := 60 * time.Second
	for _, rr := range msg.Answer {
		if t := time.Duration(rr.Header().Ttl) * time.Second; t > 0 && t < ttl {
			ttl = t
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if key.epoch != r.epoch {
		return
	}
	if len(r.cache) >= maxDNSCache {
		clear(r.cache)
	}
	r.cache[key] = dnsCacheEntry{msg: msg.Copy(), expires: time.Now().Add(ttl)}
}

func exchangeDoH(ctx context.Context, client *http.Client, urlStr string, wireReq []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, bytes.NewReader(wireReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh HTTP status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64*1024))
}

func exchangeTCPDNS(ctx context.Context, dialer *Dialer, serverAddr string, wireReq []byte) ([]byte, error) {
	if len(wireReq) > 65535 {
		return nil, fmt.Errorf("dns query exceeds tcp framing limit")
	}
	conn, err := dialer.DialContext(ctx, "tcp", serverAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	frame := make([]byte, 2+len(wireReq))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(wireReq)))
	copy(frame[2:], wireReq)
	if _, err := conn.Write(frame); err != nil {
		return nil, err
	}
	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(lenBuf[:]))
	if n == 0 {
		return nil, fmt.Errorf("empty tcp dns reply")
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(conn, out); err != nil {
		return nil, err
	}
	return out, nil
}

func hasOnlyAllowedAnswers(msg *dns.Msg) bool {
	for _, rr := range msg.Answer {
		if a, ok := rr.(*dns.A); ok {
			if ip, ok := netip.AddrFromSlice(a.A.To4()); ok && IsBlockedLANIP(ip) {
				return false
			}
		}
	}
	return true
}

func isBlockedLocalQuery(name string) bool {
	s := strings.ToLower(strings.TrimSuffix(name, "."))
	return s == "localhost" ||
		strings.HasSuffix(s, ".localhost") ||
		strings.HasSuffix(s, ".local") ||
		strings.HasSuffix(s, ".internal") ||
		strings.HasSuffix(s, ".home.arpa")
}

func packDNSEmptyNoError(req *dns.Msg, maxBytes int) []byte {
	resp := new(dns.Msg)
	resp.SetReply(req)
	resp.RecursionAvailable = true
	return packDNSReply(resp, req, maxBytes)
}

func packDNSFailure(req *dns.Msg, rcode int, maxBytes int) []byte {
	resp := new(dns.Msg)
	resp.SetRcode(req, rcode)
	resp.RecursionAvailable = true
	return packDNSReply(resp, req, maxBytes)
}

func packDNSReply(resp, req *dns.Msg, maxBytes int) []byte {
	if maxBytes > 0 && len(resp.Question) > 0 {
		resp.Truncate(maxBytes)
	}
	wire, err := resp.Pack()
	if err != nil {
		return nil
	}
	if maxBytes > 0 && len(wire) > maxBytes {
		slim := new(dns.Msg)
		slim.SetRcode(req, resp.Rcode)
		slim.RecursionAvailable = resp.RecursionAvailable
		slim.Truncated = true
		wire, err = slim.Pack()
		if err != nil {
			return nil
		}
	}
	return wire
}
