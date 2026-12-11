package egressguard

import (
	"errors"
	"testing"
	"time"
)

func TestEvaluateExitTriStateCountryPinAndDrift(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	basePolicy := ExitPolicy{
		Mode:              GateModeEnforce,
		BlockedCountries:  []string{"CN", "HK", "RU"},
		AutoPinFirstIP:    true,
		MaxDistinctIPs48h: 3,
		MaxCountries48h:   1,
		FailOnUnknown:     true,
	}

	t.Run("blocked country fails and cannot be approved", func(t *testing.T) {
		snap := &ExitSnapshot{IP: "203.0.113.10", Country: "HK"}
		_, overall, _, _, needsApproval, reason := EvaluateExit(basePolicy, snap, nil, false, nil, "", 0, now)
		if overall != VerdictFail || needsApproval || reason != "blocked_country:HK" {
			t.Fatalf("got overall=%s approval=%v reason=%q", overall, needsApproval, reason)
		}
	})

	t.Run("proxy unreachable fails while remote endpoint error returns unknown", func(t *testing.T) {
		_, overallFail, _, _, _, _ := EvaluateExit(basePolicy, nil, errors.New("socks5 connect failed"), true, nil, "", 0, now)
		if overallFail != VerdictFail {
			t.Fatalf("dial failure overall = %s, want fail", overallFail)
		}
		_, overallUnknown, _, _, _, _ := EvaluateExit(basePolicy, nil, errors.New("probe returned HTTP 503"), false, nil, "", 0, now)
		if overallUnknown != VerdictUnknown {
			t.Fatalf("remote 503 overall = %s, want unknown (never coerced to pass)", overallUnknown)
		}
	})

	t.Run("auto-pin mismatch allows approval whereas explicit CIDR/IP pin does not", func(t *testing.T) {
		snap := &ExitSnapshot{IP: "198.51.100.25", Country: "US"}
		_, overall, _, _, needsApproval, _ := EvaluateExit(basePolicy, snap, nil, false, nil, "198.51.100.10", 0, now)
		if overall != VerdictFail || !needsApproval {
			t.Fatalf("auto-pin mismatch = (%s, approval=%v), want (fail, true)", overall, needsApproval)
		}

		cidrPolicy := basePolicy
		cidrPolicy.PinExitIP = "198.51.100.0/24"
		_, okVerdict, _, _, _, _ := EvaluateExit(cidrPolicy, snap, nil, false, nil, "", 0, now)
		if okVerdict != VerdictPass {
			t.Fatalf("CIDR pin verdict = %s, want pass", okVerdict)
		}

		strictPolicy := basePolicy
		strictPolicy.PinExitIP = "198.51.100.10"
		_, strictVerdict, _, _, strictApproval, _ := EvaluateExit(strictPolicy, snap, nil, false, nil, "", 0, now)
		if strictVerdict != VerdictFail || strictApproval {
			t.Fatalf("explicit IP pin = (%s, approval=%v), want (fail, false)", strictVerdict, strictApproval)
		}
	})

	t.Run("48h country hop triggers drift failure and approval resets baseline", func(t *testing.T) {
		hist := []HistoryEntry{{IP: "198.51.100.10", Country: "US", ObservedAt: now.Add(-2 * time.Hour).UnixMilli(), Verdict: VerdictPass}}
		jpSnap := &ExitSnapshot{IP: "203.0.113.55", Country: "JP"}
		_, overall, distinctIPs, countries, needsApproval, reason := EvaluateExit(basePolicy, jpSnap, nil, false, hist, "198.51.100.10", 0, now)
		if overall != VerdictFail || !needsApproval || distinctIPs != 2 || len(countries) != 2 {
			t.Fatalf("drift check = (%s, approval=%v, ips=%d, ccs=%v, reason=%q)", overall, needsApproval, distinctIPs, countries, reason)
		}

		var st VMState
		st.History = hist
		ApproveExit(&st, jpSnap, now)
		_, postOverall, postIPs, postCCs, _, _ := EvaluateExit(basePolicy, jpSnap, nil, false, st.History, st.PinnedIP, st.ApprovedAt, now.Add(time.Minute))
		if postOverall != VerdictPass || postIPs != 1 || len(postCCs) != 1 {
			t.Fatalf("after ApproveExit = (%s, ips=%d, ccs=%v)", postOverall, postIPs, postCCs)
		}
	})

	t.Run("rejected historical observations never poison subsequent compliant exits", func(t *testing.T) {
		hist := []HistoryEntry{{IP: "203.0.113.10", Country: "HK", ObservedAt: now.Add(-1 * time.Minute).UnixMilli(), Verdict: VerdictFail}}
		usSnap := &ExitSnapshot{IP: "198.51.100.10", Country: "US"}
		_, overall, distinctIPs, countries, needsApproval, reason := EvaluateExit(basePolicy, usSnap, nil, false, hist, "", 0, now)
		if overall != VerdictPass || needsApproval || distinctIPs != 1 || len(countries) != 1 || countries[0] != "US" {
			t.Fatalf("got overall=%s approval=%v ips=%d ccs=%v reason=%q", overall, needsApproval, distinctIPs, countries, reason)
		}
	})
}
