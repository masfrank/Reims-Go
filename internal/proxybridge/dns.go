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
	maxDNSInFlight  = 48
	maxUDPDNSBytes  = 1232
	maxDNSCache     = 2048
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
	epoch    uint64
	domain   string
	lastUsed uint64
}

type dnsResolver struct {
	mu          sync.Mutex
	epoch       uint64
	fakeEpoch   uint64
	cfg         RuntimeConfig
	dialer      *Dialer
	httpClient  *http.Client
	sem         chan struct{}
	cache       map[dnsCacheKey]dnsCacheEntry
	ipToDomain  map[netip.Addr]fakeIPEntry
	domainToIP  map[string]netip.Addr
	nextFakeOff uint32
	fakeUseSeq  uint64
	tlsConfig   *tls.Config // Optional override used in loopback tests.
}

func newDNSResolver(cfg RuntimeConfig, dialer *Dialer) *dnsResolver {
	norm := NormalizeRuntimeConfig(cfg)
	r := &dnsResolver{
		epoch:      1,
		fakeEpoch:  1,
		cfg:        norm,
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
		ForceAttemptHTTP2:     true,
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

// FlushCache increments cache epoch and closes idle DoH sockets without resetting active FakeIP bindings.
func (r *dnsResolver) FlushCache() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.httpClient != nil {
		r.httpClient.CloseIdleConnections()
	}
	r.epoch++
	r.cache = make(map[dnsCacheKey]dnsCacheEntry)
}

func (r *dnsResolver) Update(cfg RuntimeConfig, dialer *Dialer) {
	norm := NormalizeRuntimeConfig(cfg)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.httpClient != nil {
		r.httpClient.CloseIdleConnections()
	}
	r.epoch++
	r.fakeEpoch++
	r.cfg = norm
	r.dialer = dialer
	r.cache = make(map[dnsCacheKey]dnsCacheEntry)
	r.ipToDomain = make(map[netip.Addr]fakeIPEntry)
	r.domainToIP = make(map[string]netip.Addr)
	r.nextFakeOff = 0
	r.fakeUseSeq = 0
	r.rebuildHTTPClientLocked()
}

func (r *dnsResolver) LookupFakeIP(ip netip.Addr) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ent, ok := r.ipToDomain[ip.Unmap()]
	if !ok || ent.epoch != r.fakeEpoch {
		return "", false
	}
	r.fakeUseSeq++
	ent.lastUsed = r.fakeUseSeq
	r.ipToDomain[ip.Unmap()] = ent
	return ent.domain, true
}

func (r *dnsResolver) HandlePacket(ctx context.Context, raw []byte, maxBytes int) []byte {
	var req dns.Msg
	if err := req.Unpack(raw); err != nil || req.Response {
		return nil
	}
	if len(req.Question) != 1 {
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
	// Suppress IPv6, SVCB/HTTPS (including HTTP/3 ALPN hints), and ANY queries immediately.
	if q.Qtype == dns.TypeAAAA || q.Qtype == dns.TypeHTTPS || q.Qtype == dns.TypeSVCB || q.Qtype == dns.TypeANY {
		return packDNSEmptyNoError(&req, maxBytes)
	}

	r.mu.Lock()
	epoch := r.epoch
	fakeEpoch := r.fakeEpoch
	cfg := r.cfg
	client := r.httpClient
	dialer := r.dialer
	r.mu.Unlock()

	if cfg.DNSMode == dnsModeFakeIP {
		return r.handleFakeIP(&req, q, fakeEpoch, cfg.AllowLAN, maxBytes)
	}

	if isBlockedLocalQuery(q.Name) {
		return packDNSFailure(&req, dns.RcodeNameError, maxBytes)
	}
	if !cfg.AllowLAN && isRebindPrivateDomain(q.Name) {
		return packDNSFailure(&req, dns.RcodeRefused, maxBytes)
	}

	key := dnsCacheKey{epoch: epoch, qname: strings.ToLower(q.Name), qtype: q.Qtype}
	if cached := r.getCached(key); cached != nil {
		cached.Id = req.Id
		if len(cached.Question) > 0 {
			cached.Question[0].Name = q.Name
		}
		return packDNSReply(cached, &req, maxBytes)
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
	if !hasOnlyAllowedAnswers(&resp, cfg.AllowLAN) {
		return packDNSFailure(&req, dns.RcodeRefused, maxBytes)
	}
	r.putCached(key, &resp)
	return packDNSReply(&resp, &req, maxBytes)
}

func (r *dnsResolver) handleFakeIP(req *dns.Msg, q dns.Question, fakeEpoch uint64, allowLAN bool, maxBytes int) []byte {
	domain, err := ValidateDomain(q.Name)
	if err != nil {
		return packDNSFailure(req, dns.RcodeNameError, maxBytes)
	}
	if !allowLAN && isRebindPrivateDomain(domain) {
		return packDNSFailure(req, dns.RcodeRefused, maxBytes)
	}
	if q.Qtype != dns.TypeA {
		return packDNSEmptyNoError(req, maxBytes)
	}
	ip, ok := r.assignFakeIP(fakeEpoch, domain)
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

func (r *dnsResolver) assignFakeIP(fakeEpoch uint64, domain string) (netip.Addr, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fakeEpoch != fakeEpoch {
		return netip.Addr{}, false
	}
	r.fakeUseSeq++
	if existing, ok := r.domainToIP[domain]; ok {
		if ent, ok := r.ipToDomain[existing]; ok {
			ent.lastUsed = r.fakeUseSeq
			r.ipToDomain[existing] = ent
		}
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
		r.ipToDomain[ip] = fakeIPEntry{epoch: fakeEpoch, domain: domain, lastUsed: r.fakeUseSeq}
		r.domainToIP[domain] = ip
		return ip, true
	}

	// Evict the oldest 1024 entries instead of resetting live connections in flight.
	evictCount := 0
	threshold := uint64(0)
	if r.fakeUseSeq > uint64(len(r.ipToDomain)) {
		threshold = r.fakeUseSeq - uint64(len(r.ipToDomain)/2)
	}
	var reclaimedIP netip.Addr
	for k, ent := range r.ipToDomain {
		if ent.lastUsed <= threshold || evictCount < 1024 {
			delete(r.domainToIP, ent.domain)
			delete(r.ipToDomain, k)
			if !reclaimedIP.IsValid() {
				reclaimedIP = k
			}
			evictCount++
			if evictCount >= 1024 {
				break
			}
		}
	}
	if !reclaimedIP.IsValid() {
		reclaimedIP = netip.AddrFrom4([4]byte{198, 18, 0, 10})
	}
	r.ipToDomain[reclaimedIP] = fakeIPEntry{epoch: fakeEpoch, domain: domain, lastUsed: r.fakeUseSeq}
	r.domainToIP[domain] = reclaimedIP
	return reclaimedIP, true
}

func (r *dnsResolver) getCached(key dnsCacheKey) *dns.Msg {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	ent, ok := r.cache[key]
	if !ok {
		return nil
	}
	rem := ent.expires.Sub(now)
	if rem <= 0 {
		delete(r.cache, key)
		return nil
	}
	resp := ent.msg.Copy()
	sec := uint32(rem / time.Second)
	if sec == 0 {
		sec = 1
	}
	for _, rr := range resp.Answer {
		hdr := rr.Header()
		if hdr.Ttl > sec {
			hdr.Ttl = sec
		}
	}
	return resp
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
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if key.epoch != r.epoch {
		return
	}
	if len(r.cache) >= maxDNSCache {
		for k, v := range r.cache {
			if now.After(v.expires) {
				delete(r.cache, k)
			}
		}
		if len(r.cache) >= maxDNSCache {
			evicted := 0
			for k := range r.cache {
				delete(r.cache, k)
				evicted++
				if evicted >= 256 {
					break
				}
			}
		}
	}
	r.cache[key] = dnsCacheEntry{msg: msg.Copy(), expires: now.Add(ttl)}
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

func hasOnlyAllowedAnswers(msg *dns.Msg, allowLAN bool) bool {
	checkList := func(rrs []dns.RR) bool {
		for _, rr := range rrs {
			switch r := rr.(type) {
			case *dns.AAAA:
				return false
			case *dns.A:
				ip, ok := netip.AddrFromSlice(r.A.To4())
				if !ok || IsAlwaysBlockedIP(ip) || (!allowLAN && IsBlockedLANIP(ip)) {
					return false
				}
			}
		}
		return true
	}
	return checkList(msg.Answer) && checkList(msg.Extra)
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
