package egressguard

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

const driftWindow = 48 * time.Hour

// NormalizePolicy applies canonical defaults without erasing explicit empty lists.
func NormalizePolicy(p ExitPolicy) ExitPolicy {
	p.Mode = strings.ToLower(strings.TrimSpace(p.Mode))
	switch p.Mode {
	case GateModeEnforce, GateModeAudit, GateModeOff:
	default:
		p.Mode = GateModeEnforce
	}
	if p.BlockedCountries == nil {
		p.BlockedCountries = append([]string(nil), DefaultBlockedCountries...)
	} else {
		p.BlockedCountries = cleanCountries(p.BlockedCountries)
	}
	if len(p.AllowedCountries) > 0 {
		p.AllowedCountries = cleanCountries(p.AllowedCountries)
	}
	p.PinExitIP = strings.TrimSpace(p.PinExitIP)
	if p.MaxDistinctIPs48h < 0 {
		p.MaxDistinctIPs48h = 3
	}
	if p.MaxCountries48h < 0 {
		p.MaxCountries48h = 1
	}
	if p.CheckIntervalSec < 0 {
		p.CheckIntervalSec = 300
	} else if p.CheckIntervalSec > 3600 {
		p.CheckIntervalSec = 3600
	}
	if p.ProbeTimeoutSec <= 0 {
		p.ProbeTimeoutSec = 8
	} else if p.ProbeTimeoutSec > 30 {
		p.ProbeTimeoutSec = 30
	}
	if len(p.Endpoints) == 0 {
		p.Endpoints = append([]string(nil), DefaultProbeEndpoints...)
	}
	return p
}

func cleanCountries(list []string) []string {
	return ParseCountryList(strings.Join(list, ","))
}

// EvaluateExit runs country, pin, and 48h drift rules against snap and history.
// Approval is only offered when drift/auto-pin mismatch occurs while country rules pass.
func EvaluateExit(
	policy ExitPolicy,
	snap *ExitSnapshot,
	probeErr error,
	probeDialFailed bool,
	history []HistoryEntry,
	pinnedIP string,
	baselineAt int64,
	now time.Time,
) (checks []ProbeCheck, overall Verdict, distinctIPs int, countries []string, needsApproval bool, reason string) {
	policy = NormalizePolicy(policy)
	overall = VerdictPass

	egressCheck := evaluateProbeVerdict(snap, probeErr, probeDialFailed)
	checks = append(checks, egressCheck)

	countryCheck := evaluateCountryRule(policy, snap)
	checks = append(checks, countryCheck)

	pinCheck, autoPinMismatch := evaluatePinRule(policy, snap, pinnedIP)
	checks = append(checks, pinCheck)

	driftCheck, distinctIPs, countries, driftCode := evaluateDrift48h(policy, snap, history, baselineAt, now)
	checks = append(checks, driftCheck)

	var failReasons []string
	var unknownReasons []string
	for _, c := range checks {
		switch c.Verdict {
		case VerdictFail:
			overall = VerdictFail
			if c.Code != "" {
				failReasons = append(failReasons, c.Code)
			} else {
				failReasons = append(failReasons, c.ID)
			}
		case VerdictUnknown:
			if overall != VerdictFail {
				overall = VerdictUnknown
			}
			if c.Code != "" {
				unknownReasons = append(unknownReasons, c.Code)
			} else {
				unknownReasons = append(unknownReasons, c.ID)
			}
		}
	}

	if len(failReasons) > 0 {
		reason = strings.Join(failReasons, ",")
	} else if len(unknownReasons) > 0 {
		reason = strings.Join(unknownReasons, ",")
	}

	if overall == VerdictFail &&
		egressCheck.Verdict == VerdictPass &&
		countryCheck.Verdict == VerdictPass &&
		(pinCheck.Verdict == VerdictPass || autoPinMismatch) &&
		(driftCheck.Verdict == VerdictPass || driftCode == "country_hop_48h" || driftCode == "ip_churn_48h") &&
		(autoPinMismatch || driftCode != "") {
		needsApproval = true
	}
	return checks, overall, distinctIPs, countries, needsApproval, reason
}

func evaluateProbeVerdict(snap *ExitSnapshot, probeErr error, probeDialFailed bool) ProbeCheck {
	if probeErr != nil || snap == nil || strings.TrimSpace(snap.IP) == "" {
		v := VerdictUnknown
		code := "egress_probe_unknown"
		if probeDialFailed {
			v = VerdictFail
			code = "proxy_unreachable"
		}
		detail := ""
		if probeErr != nil {
			detail = probeErr.Error()
		}
		return ProbeCheck{ID: "proxy_egress", Verdict: v, Code: code, Detail: detail}
	}
	detail := snap.IP
	if snap.Country != "" {
		detail = fmt.Sprintf("%s (%s)", snap.IP, snap.Country)
	}
	return ProbeCheck{ID: "proxy_egress", Verdict: VerdictPass, Detail: detail}
}

func evaluateCountryRule(policy ExitPolicy, snap *ExitSnapshot) ProbeCheck {
	if snap == nil || strings.TrimSpace(snap.IP) == "" {
		return ProbeCheck{ID: "policy_country", Verdict: VerdictUnknown, Code: "country_unknown"}
	}
	cc := strings.ToUpper(strings.TrimSpace(snap.Country))
	if cc == "" {
		return ProbeCheck{ID: "policy_country", Verdict: VerdictUnknown, Code: "country_unknown"}
	}
	for _, blocked := range policy.BlockedCountries {
		if cc == blocked {
			return ProbeCheck{ID: "policy_country", Verdict: VerdictFail, Code: "blocked_country:" + cc, Detail: cc}
		}
	}
	if len(policy.AllowedCountries) > 0 {
		allowed := false
		for _, okCC := range policy.AllowedCountries {
			if cc == okCC {
				allowed = true
				break
			}
		}
		if !allowed {
			return ProbeCheck{ID: "policy_country", Verdict: VerdictFail, Code: "country_not_allowed:" + cc, Detail: cc}
		}
	}
	return ProbeCheck{ID: "policy_country", Verdict: VerdictPass, Detail: cc}
}

func evaluatePinRule(policy ExitPolicy, snap *ExitSnapshot, autoPinned string) (ProbeCheck, bool) {
	explicitPin := strings.TrimSpace(policy.PinExitIP)
	target := explicitPin
	isExplicit := explicitPin != ""
	if !isExplicit && policy.AutoPinFirstIP {
		target = strings.TrimSpace(autoPinned)
	}
	if target == "" {
		return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictPass, Detail: "unpinned"}, false
	}
	if snap == nil || strings.TrimSpace(snap.IP) == "" {
		return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictUnknown, Code: "exit_ip_unknown"}, false
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(snap.IP))
	if err != nil {
		return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictUnknown, Code: "exit_ip_invalid"}, false
	}
	ip = ip.Unmap()

	if pfx, err := netip.ParsePrefix(target); err == nil {
		if pfx.Contains(ip) {
			return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictPass, Detail: target}, false
		}
		return ProbeCheck{
			ID:      "policy_ip_pin",
			Verdict: VerdictFail,
			Code:    "ip_pin_mismatch",
			Detail:  fmt.Sprintf("%s != %s", ip.String(), target),
		}, !isExplicit
	}

	pinnedAddr, err := netip.ParseAddr(target)
	if err != nil {
		return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictFail, Code: "invalid_pin_rule", Detail: target}, false
	}
	if ip == pinnedAddr.Unmap() {
		return ProbeCheck{ID: "policy_ip_pin", Verdict: VerdictPass, Detail: ip.String()}, false
	}
	return ProbeCheck{
		ID:      "policy_ip_pin",
		Verdict: VerdictFail,
		Code:    "ip_pin_mismatch",
		Detail:  fmt.Sprintf("%s != %s", ip.String(), pinnedAddr.Unmap().String()),
	}, !isExplicit
}

func evaluateDrift48h(
	policy ExitPolicy,
	snap *ExitSnapshot,
	history []HistoryEntry,
	baselineAt int64,
	now time.Time,
) (ProbeCheck, int, []string, string) {
	cutoff := now.Add(-driftWindow).UnixMilli()
	if baselineAt > cutoff {
		cutoff = baselineAt
	}
	ipSet := make(map[string]bool)
	ccSet := make(map[string]bool)
	for _, h := range history {
		if h.ObservedAt < cutoff || (h.Verdict != "" && h.Verdict != VerdictPass) {
			continue
		}
		if ip := strings.TrimSpace(h.IP); ip != "" {
			ipSet[ip] = true
		}
		if cc := strings.ToUpper(strings.TrimSpace(h.Country)); cc != "" {
			ccSet[cc] = true
		}
	}
	if snap != nil {
		if ip := strings.TrimSpace(snap.IP); ip != "" {
			ipSet[ip] = true
		}
		if cc := strings.ToUpper(strings.TrimSpace(snap.Country)); cc != "" {
			ccSet[cc] = true
		}
	}
	countries := make([]string, 0, len(ccSet))
	for cc := range ccSet {
		countries = append(countries, cc)
	}
	sort.Strings(countries)
	distinctIPs := len(ipSet)

	if policy.MaxCountries48h > 0 && len(countries) > policy.MaxCountries48h {
		return ProbeCheck{
			ID:      "drift_48h",
			Verdict: VerdictFail,
			Code:    "country_hop_48h",
			Detail:  fmt.Sprintf("%d countries (%s) > %d", len(countries), strings.Join(countries, "/"), policy.MaxCountries48h),
		}, distinctIPs, countries, "country_hop_48h"
	}
	if policy.MaxDistinctIPs48h > 0 && distinctIPs > policy.MaxDistinctIPs48h {
		return ProbeCheck{
			ID:      "drift_48h",
			Verdict: VerdictFail,
			Code:    "ip_churn_48h",
			Detail:  fmt.Sprintf("%d IPs > %d", distinctIPs, policy.MaxDistinctIPs48h),
		}, distinctIPs, countries, "ip_churn_48h"
	}
	return ProbeCheck{
		ID:      "drift_48h",
		Verdict: VerdictPass,
		Detail:  fmt.Sprintf("%d IPs · %d countries", distinctIPs, len(countries)),
	}, distinctIPs, countries, ""
}
