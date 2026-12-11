package egressguard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/proxybridge"
	"github.com/miekg/dns"
)

const maxProbeResponseBytes = 64 * 1024

// ProbeExit queries GeoIP endpoints strictly through the configured proxy dialer.
// dialFailed separates proxy transport/handshake failures from remote endpoint errors.
func ProbeExit(
	ctx context.Context,
	dialer *proxybridge.Dialer,
	endpoints []string,
	tlsConf *tls.Config,
) (snap *ExitSnapshot, dialFailed bool, err error) {
	if dialer == nil {
		return nil, true, errors.New("proxy dialer is nil")
	}
	if len(endpoints) == 0 {
		endpoints = DefaultProbeEndpoints
	}

	var dialErrCount int
	var totalErrCount int
	var best *ExitSnapshot
	client := &http.Client{
		Transport: &http.Transport{
			DialContext:       dialer.DialContext,
			DisableKeepAlives: true,
			TLSClientConfig:   tlsConf,
		},
	}

	var lastErr error
	for idx, ep := range endpoints {
		if ctx.Err() != nil {
			break
		}
		perAttempt := 4 * time.Second
		if len(endpoints) == 1 || best == nil && idx == len(endpoints)-1 {
			perAttempt = 6 * time.Second
		}
		if deadline, ok := ctx.Deadline(); ok {
			if rem := time.Until(deadline); rem > 0 && rem < perAttempt {
				perAttempt = rem
			}
		}
		reqCtx, cancel := context.WithTimeout(ctx, perAttempt)
		req, rerr := http.NewRequestWithContext(reqCtx, http.MethodGet, ep, nil)
		if rerr != nil {
			cancel()
			totalErrCount++
			lastErr = rerr
			continue
		}
		req.Header.Set("Accept", "application/json, text/plain")
		req.Header.Set("User-Agent", "Reims-Go-EgressGuard/1.0")
		resp, doErr := client.Do(req)
		if doErr != nil {
			cancel()
			totalErrCount++
			lastErr = doErr
			if !errors.Is(doErr, context.Canceled) && isProxyTransportErr(doErr) {
				dialErrCount++
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxProbeResponseBytes))
		_ = resp.Body.Close()
		cancel()
		if readErr != nil {
			totalErrCount++
			lastErr = readErr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			totalErrCount++
			lastErr = fmt.Errorf("probe %s returned HTTP %d", ep, resp.StatusCode)
			continue
		}
		parsed, perr := parseExitResponse(ep, resp.Header.Get("Content-Type"), body, time.Now())
		if perr != nil {
			totalErrCount++
			lastErr = perr
			continue
		}
		if best == nil {
			best = parsed
		} else if parsed.IP == best.IP {
			mergeExitSnapshot(best, parsed)
		}
		if best.IP != "" && best.Country != "" && best.Timezone != "" {
			return best, false, nil
		}
	}
	if best != nil && best.IP != "" {
		return best, false, nil
	}
	return nil, totalErrCount > 0 && dialErrCount == totalErrCount, lastErr
}

func mergeExitSnapshot(dst, src *ExitSnapshot) {
	if dst == nil || src == nil {
		return
	}
	if dst.Country == "" {
		dst.Country = src.Country
	}
	if dst.Region == "" {
		dst.Region = src.Region
	}
	if dst.City == "" {
		dst.City = src.City
	}
	if dst.ASN == "" {
		dst.ASN = src.ASN
	}
	if dst.Org == "" {
		dst.Org = src.Org
	}
	if dst.Timezone == "" {
		dst.Timezone = src.Timezone
	}
}

func isProxyTransportErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	s := strings.ToLower(err.Error())
	return s == "eof" ||
		strings.HasSuffix(s, ": eof") ||
		strings.Contains(s, "unexpected eof") ||
		strings.Contains(s, "forcibly closed") ||
		strings.Contains(s, "connection reset") ||
		strings.Contains(s, "broken pipe") ||
		strings.Contains(s, "socks5") ||
		strings.Contains(s, "http connect") ||
		strings.Contains(s, "connection refused") ||
		strings.Contains(s, "no connection could be made") ||
		strings.Contains(s, "network is unreachable")
}

func normalizeCountryCode(raw string) string {
	cc := strings.ToUpper(strings.TrimSpace(raw))
	if len(cc) != 2 || cc == "XX" || cc == "T1" || cc == "ZZ" || cc == "--" {
		return ""
	}
	for i := 0; i < 2; i++ {
		if cc[i] < 'A' || cc[i] > 'Z' {
			return ""
		}
	}
	return cc
}

func extractASNTag(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 3 || (s[0] != 'A' && s[0] != 'a') || (s[1] != 'S' && s[1] != 's') {
		return ""
	}
	end := 2
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 2 {
		return ""
	}
	return "AS" + s[2:end]
}

func parseExitResponse(source, contentType string, body []byte, now time.Time) (*ExitSnapshot, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty response from %s", source)
	}
	snap := &ExitSnapshot{Source: source, ObservedAt: now.UnixMilli()}
	if strings.Contains(source, "cdn-cgi/trace") || (trimmed[0] != '{' && !strings.Contains(contentType, "json")) {
		sc := bufio.NewScanner(bytes.NewReader(trimmed))
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "ip":
				snap.IP = strings.TrimSpace(v)
			case "loc":
				snap.Country = normalizeCountryCode(v)
			}
		}
	} else {
		var payload struct {
			Success     *bool  `json:"success"`
			IP          string `json:"ip"`
			Country     string `json:"country"`
			CountryCode string `json:"country_code"`
			Region      string `json:"region"`
			City        string `json:"city"`
			Org         string `json:"org"`
			ASN         string `json:"asn"`
			Timezone    any    `json:"timezone"`
			Connection  struct {
				ASN int    `json:"asn"`
				Org string `json:"org"`
				ISP string `json:"isp"`
			} `json:"connection"`
		}
		if err := json.Unmarshal(trimmed, &payload); err != nil {
			return nil, fmt.Errorf("decode probe JSON from %s: %w", source, err)
		}
		if payload.Success != nil && !*payload.Success {
			return nil, fmt.Errorf("probe %s reported failure", source)
		}
		snap.IP = strings.TrimSpace(payload.IP)
		cc := strings.TrimSpace(payload.CountryCode)
		if cc == "" && len(strings.TrimSpace(payload.Country)) == 2 {
			cc = strings.TrimSpace(payload.Country)
		}
		snap.Country = normalizeCountryCode(cc)
		snap.Region = strings.TrimSpace(payload.Region)
		snap.City = strings.TrimSpace(payload.City)
		snap.ASN = strings.TrimSpace(payload.ASN)
		if snap.ASN == "" && payload.Connection.ASN > 0 {
			snap.ASN = "AS" + strconv.Itoa(payload.Connection.ASN)
		}
		snap.Org = firstNonEmpty(payload.Org, payload.Connection.Org, payload.Connection.ISP)
		if snap.ASN == "" {
			snap.ASN = extractASNTag(snap.Org)
		}
		switch tz := payload.Timezone.(type) {
		case string:
			snap.Timezone = strings.TrimSpace(tz)
		case map[string]any:
			if id, ok := tz["id"].(string); ok {
				snap.Timezone = strings.TrimSpace(id)
			}
		}
	}

	addr, err := netip.ParseAddr(snap.IP)
	if err != nil {
		return nil, fmt.Errorf("invalid IP %q from %s", snap.IP, source)
	}
	snap.IP = addr.Unmap().String()
	return snap, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ProbeDNS actively verifies encrypted/proxied DNS lookup without direct host leaks.
func ProbeDNS(ctx context.Context, dialer *proxybridge.Dialer, cfg proxybridge.RuntimeConfig, tlsConf *tls.Config) ProbeCheck {
	norm := proxybridge.NormalizeRuntimeConfig(cfg)
	if norm.DNSMode == "fake_ip" {
		return ProbeCheck{ID: "probe_dns", Verdict: VerdictPass, Detail: "fake_ip_isolated"}
	}
	if dialer == nil {
		return ProbeCheck{ID: "probe_dns", Verdict: VerdictFail, Code: "proxy_dialer_nil"}
	}

	q := new(dns.Msg)
	q.SetQuestion("api.anthropic.com.", dns.TypeA)
	wireReq, err := q.Pack()
	if err != nil {
		return ProbeCheck{ID: "probe_dns", Verdict: VerdictUnknown, Code: "dns_pack_failed", Detail: err.Error()}
	}

	var wireResp []byte
	qctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if norm.DNSMode == "proxy_tcp" {
		wireResp, err = exchangeTCPDNS(qctx, dialer, norm.UpstreamDNS, wireReq)
	} else {
		wireResp, err = exchangeDoHDNS(qctx, dialer, norm.DoHURL, wireReq, tlsConf)
	}
	if err != nil {
		v := VerdictUnknown
		if isProxyTransportErr(err) {
			v = VerdictFail
		}
		return ProbeCheck{ID: "probe_dns", Verdict: v, Code: "dns_probe_failed", Detail: err.Error()}
	}
	var resp dns.Msg
	if err := resp.Unpack(wireResp); err != nil {
		return ProbeCheck{ID: "probe_dns", Verdict: VerdictUnknown, Code: "dns_invalid_reply", Detail: err.Error()}
	}
	if resp.Rcode != dns.RcodeSuccess {
		return ProbeCheck{
			ID:      "probe_dns",
			Verdict: VerdictFail,
			Code:    "dns_bad_rcode",
			Detail:  dns.RcodeToString[resp.Rcode],
		}
	}
	if len(resp.Answer) == 0 {
		return ProbeCheck{
			ID:      "probe_dns",
			Verdict: VerdictUnknown,
			Code:    "dns_empty_answer",
			Detail:  "DNS reply contained no answer records",
		}
	}
	if !norm.AllowLAN {
		for _, rr := range resp.Answer {
			if a, ok := rr.(*dns.A); ok {
				if ip, ok := netip.AddrFromSlice(a.A.To4()); ok && proxybridge.IsBlockedLANIP(ip) {
					return ProbeCheck{ID: "probe_dns", Verdict: VerdictFail, Code: "dns_poisoned_lan_ip", Detail: ip.String()}
				}
			}
		}
	}
	return ProbeCheck{ID: "probe_dns", Verdict: VerdictPass, Detail: norm.DNSMode}
}

func exchangeDoHDNS(ctx context.Context, dialer *proxybridge.Dialer, dohURL string, wireReq []byte, tlsConf *tls.Config) ([]byte, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext:       dialer.DialContext,
			DisableKeepAlives: true,
			TLSClientConfig:   tlsConf,
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dohURL, bytes.NewReader(wireReq))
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
		return nil, fmt.Errorf("DoH HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxProbeResponseBytes))
}

func exchangeTCPDNS(ctx context.Context, dialer *proxybridge.Dialer, addr string, wireReq []byte) ([]byte, error) {
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	frame := make([]byte, 2+len(wireReq))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(wireReq)))
	copy(frame[2:], wireReq)
	if _, err := conn.Write(frame); err != nil {
		return nil, err
	}
	var lb [2]byte
	if _, err := io.ReadFull(conn, lb[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(lb[:]))
	if n == 0 {
		return nil, errors.New("empty TCP DNS response")
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(conn, out); err != nil {
		return nil, err
	}
	return out, nil
}

// RunAudit executes proxy exit probing, policy + 48h evaluation, DNS check, and
// active L2/DNS Kill Switch self-probes, returning a tri-state StatusReport.
func RunAudit(ctx context.Context, req AuditRequest) StatusReport {
	now := time.Now()
	policy := NormalizePolicy(req.Policy)
	effectivePin := strings.TrimSpace(policy.PinExitIP)
	if effectivePin == "" && policy.AutoPinFirstIP {
		effectivePin = strings.TrimSpace(req.State.PinnedIP)
	}
	report := StatusReport{
		VMName:       req.VMName,
		GateMode:     policy.Mode,
		PinnedIP:     effectivePin,
		HistoryCount: len(req.State.History),
		CheckedAt:    now.UnixMilli(),
	}

	timeout := time.Duration(policy.ProbeTimeoutSec) * time.Second
	if timeout < 12*time.Second {
		timeout = 12 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var ks proxybridge.KillSwitchProbeResult
	if req.Bridge != nil {
		ks = req.Bridge.ProbeKillSwitch()
	} else {
		ks = proxybridge.VerifyKillSwitchClassifier(req.Runtime)
	}
	ipv6Check := ProbeCheck{ID: "killswitch_ipv6", Verdict: VerdictPass}
	if !ks.IPv6Blocked || !ks.AAAASuppressed {
		ipv6Check.Verdict = VerdictFail
		ipv6Check.Code = "ipv6_leak_risk"
		ipv6Check.Detail = ks.Detail
	}
	stunCheck := ProbeCheck{ID: "killswitch_stun", Verdict: VerdictPass}
	if !ks.STUNBlocked || !ks.QUICBlocked {
		stunCheck.Verdict = VerdictFail
		stunCheck.Code = "udp_leak_risk"
		stunCheck.Detail = ks.Detail
	}

	if policy.Mode == GateModeOff {
		report.Overall = VerdictPass
		report.LeaseOpen = true
		report.Snapshot = req.State.LastExit
		report.Checks = []ProbeCheck{ipv6Check, stunCheck}
		return report
	}

	dialer := proxybridge.NewDialer(req.Runtime)
	snap, dialFailed, err := ProbeExit(probeCtx, dialer, policy.Endpoints, req.TestTLSConf)
	if snap != nil {
		report.Snapshot = snap
	} else {
		report.Snapshot = req.State.LastExit
	}

	checks, overall, distinctIPs, countries, needsApproval, reason := EvaluateExit(
		policy, snap, err, dialFailed, req.State.History, effectivePin, req.State.ApprovedAt, now,
	)
	dnsCtx, dnsCancel := context.WithTimeout(ctx, 8*time.Second)
	defer dnsCancel()
	dnsCheck := ProbeDNS(dnsCtx, dialer, req.Runtime, req.TestTLSConf)
	checks = append(checks, dnsCheck, ipv6Check, stunCheck)

	if dnsCheck.Verdict == VerdictFail || ipv6Check.Verdict == VerdictFail || stunCheck.Verdict == VerdictFail {
		overall = VerdictFail
		needsApproval = false
		if reason == "" {
			reason = firstNonEmpty(dnsCheck.Code, ipv6Check.Code, stunCheck.Code)
		}
	} else if dnsCheck.Verdict == VerdictUnknown && overall == VerdictPass {
		overall = VerdictUnknown
		needsApproval = false
		reason = firstNonEmpty(reason, dnsCheck.Code)
	}

	report.Overall = overall
	report.Checks = checks
	report.DistinctIPs48h = distinctIPs
	report.Countries48h = countries
	report.NeedsApproval = needsApproval

	switch policy.Mode {
	case GateModeAudit:
		report.LeaseOpen = true
		if overall != VerdictPass {
			report.LeaseRevokedReason = reason
		}
	default:
		if overall == VerdictPass || (overall == VerdictUnknown && !policy.FailOnUnknown) {
			report.LeaseOpen = true
		} else {
			report.LeaseOpen = false
			report.LeaseRevokedReason = reason
		}
	}
	return report
}
