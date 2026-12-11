package guestenv

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/host"
)

var (
	envMarkerPattern = regexp.MustCompile(`^env:[A-Z0-9_]{1,40}$`)
	toolNamePattern  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,24}$`)
)

var secretSubstrings = []string{
	"sk-ant-",
	"bearer ",
	"cookie",
	"sessionkey",
	"=",
}

var severeEnvLeakMarkers = map[string]bool{
	"env:ANTHROPIC_BASE_URL": true,
	"env:HTTP_PROXY":         true,
	"env:HTTPS_PROXY":        true,
	"env:ALL_PROXY":          true,
	"env:TZ_CN":              true,
	"env:LANG_ZH_CN":         true,
}

var chineseIMEMarkers = []string{
	"scim",
	"pinyin",
	"wubi",
	"shuangpin",
	"sogou",
	"rime",
	"baidu",
	"qqinput",
	"squirrel",
}

// SanitizeTelemetry scrubs untrusted guest strings and computes bounded clock skew.
func SanitizeTelemetry(in GuestTelemetry, now time.Time) GuestTelemetry {
	out := GuestTelemetry{
		ReportedAt:    in.ReportedAt,
		AgentVersion:  in.AgentVersion,
		AuditSeq:      in.AuditSeq,
		GuestUnixSec:  in.GuestUnixSec,
		AutoTimezone:  in.AutoTimezone,
		ComputerName:  cleanSafeToken(in.ComputerName, 64),
		LocalHostName: cleanSafeToken(in.LocalHostName, 64),
		HostName:      cleanSafeToken(in.HostName, 64),
	}
	if out.ReportedAt <= 0 {
		out.ReportedAt = now.UnixMilli()
	}
	if host.ValidateIANATimezone(in.Timezone) {
		out.Timezone = strings.TrimSpace(in.Timezone)
	}
	if ValidateLocale(in.Locale) {
		out.Locale = strings.TrimSpace(in.Locale)
	}
	if ValidateLocale(in.LocaleApplied) {
		out.LocaleApplied = strings.TrimSpace(in.LocaleApplied)
	}
	if le := cleanSafeToken(in.LocaleError, 48); le != "" {
		out.LocaleError = le
	}
	out.Languages = filterItems(in.Languages, 6, ValidateLanguageTag)
	out.Keyboards = filterItems(in.Keyboards, 8, func(s string) bool { return cleanSafeToken(s, 80) != "" })
	out.ChineseFonts = filterItems(in.ChineseFonts, 12, func(s string) bool { return cleanSafeToken(s, 80) != "" })
	out.EnvLeaks = filterItems(in.EnvLeaks, 16, func(s string) bool {
		return envMarkerPattern.MatchString(s) && !containsSecretToken(s)
	})
	for _, tv := range in.ToolVersions {
		if len(out.ToolVersions) >= 6 {
			break
		}
		name := strings.TrimSpace(tv.Name)
		if !toolNamePattern.MatchString(name) {
			continue
		}
		paths := filterItems(tv.Paths, 4, func(s string) bool { return cleanSafeToken(s, 120) != "" })
		versions := filterItems(tv.Versions, 4, func(s string) bool { return cleanSafeToken(s, 48) != "" })
		if len(paths) == 0 && len(versions) == 0 {
			continue
		}
		out.ToolVersions = append(out.ToolVersions, ToolVersionInfo{
			Name:     name,
			Paths:    paths,
			Versions: versions,
		})
	}
	if out.GuestUnixSec > 0 {
		out.ClockSkewSec = out.GuestUnixSec - now.Unix()
	}
	return out
}

func containsSecretToken(s string) bool {
	lower := strings.ToLower(s)
	for _, sub := range secretSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func cleanSafeToken(raw string, maxLen int) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxLen || containsSecretToken(s) {
		return ""
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\'' || r == ';' || r == '$' || r == '`' {
			return ""
		}
	}
	return s
}

func filterItems(items []string, limit int, okFn func(string) bool) []string {
	var out []string
	seen := make(map[string]bool)
	for _, item := range items {
		if len(out) >= limit {
			break
		}
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] || !okFn(trimmed) {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

// EvaluateAudit evaluates timezone isolation, locale alignment, clock skew, fonts/IME, tools, and env leaks.
func EvaluateAudit(in AuditInput) EnvAuditReport {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	localeMode := NormalizeLocaleMode(in.LocaleMode)
	var targetPtr *RegionProfile
	if in.ExitCountry != "" || in.ExitTimezone != "" {
		p := ResolveProfile(in.ExitCountry, in.ExitTimezone, localeMode)
		targetPtr = &p
	}

	tzMode := "custom"
	switch strings.TrimSpace(in.TimezoneSetting) {
	case "", "host":
		if in.ProxyIsolated {
			tzMode = "egress"
		} else {
			tzMode = "host"
		}
	case "egress":
		tzMode = "egress"
	case "off":
		tzMode = "off"
	}

	checks := []AuditCheck{
		evalHostTZIsolation(in),
	}
	tzCheck, tzDrift := evalTimezoneCheck(in, targetPtr)
	locCheck, locDrift := evalLocaleCheck(in, targetPtr, localeMode)
	checks = append(checks,
		tzCheck,
		locCheck,
		evalClockSkewCheck(in, now),
		evalFontsInputCheck(in, targetPtr),
		evalToolConflictsCheck(in),
		evalEnvVarsCheck(in),
		evalHostnameCheck(in, targetPtr),
	)

	overall := VerdictPass
	for _, c := range checks {
		switch c.Verdict {
		case VerdictFail:
			overall = VerdictFail
		case VerdictWarn:
			if overall != VerdictFail {
				overall = VerdictWarn
			}
		case VerdictUnknown:
			if overall == VerdictPass {
				overall = VerdictUnknown
			}
		}
	}

	return EnvAuditReport{
		VMName:               in.VMName,
		NetworkMode:          in.NetworkMode,
		ProxyIsolated:        in.ProxyIsolated,
		HostTimezoneBlocked:  in.ProxyIsolated,
		TimezoneMode:         tzMode,
		TargetProfile:        targetPtr,
		Telemetry:            in.Telemetry,
		GuestConnected:       in.GuestConnected,
		GuestAgentVersion:    in.GuestAgentVersion,
		RequiredAgentVersion: in.RequiredAgentVersion,
		Overall:              overall,
		DriftDetected:        tzDrift || locDrift,
		Checks:               checks,
		CheckedAt:            now.UnixMilli(),
	}
}

func evalHostTZIsolation(in AuditInput) AuditCheck {
	if !in.ProxyIsolated {
		return AuditCheck{ID: "env_host_tz_isolation", Verdict: VerdictPass, Detail: "direct_mode"}
	}
	setting := strings.TrimSpace(in.TimezoneSetting)
	if setting == "" || setting == "host" {
		return AuditCheck{
			ID:      "env_host_tz_isolation",
			Verdict: VerdictFail,
			Code:    "host_timezone_unblocked",
			Detail:  "host_timezone_setting_active",
		}
	}
	return AuditCheck{ID: "env_host_tz_isolation", Verdict: VerdictPass, Detail: setting}
}

func evalTimezoneCheck(in AuditInput, target *RegionProfile) (AuditCheck, bool) {
	guestTZ := strings.TrimSpace(in.GuestAppliedTZ)
	if in.Telemetry != nil && in.Telemetry.Timezone != "" {
		guestTZ = in.Telemetry.Timezone
	}
	if in.TimezoneError != "" {
		return AuditCheck{ID: "env_timezone", Verdict: VerdictFail, Code: "timezone_apply_failed", Detail: in.TimezoneError}, true
	}
	if in.ProxyIsolated && in.Telemetry != nil && in.Telemetry.AutoTimezone {
		return AuditCheck{ID: "env_timezone", Verdict: VerdictFail, Code: "auto_timezone_drifted", Detail: guestTZ}, true
	}
	if in.ProxyIsolated && IsChinaOrRestrictedHostTZ(guestTZ) && (target == nil || target.Country != "CN") {
		return AuditCheck{ID: "env_timezone", Verdict: VerdictFail, Code: "cn_timezone_leak", Detail: guestTZ}, true
	}
	if target == nil || target.Timezone == "" {
		return AuditCheck{ID: "env_timezone", Verdict: VerdictUnknown, Code: "target_timezone_unknown", Detail: guestTZ}, false
	}
	if !in.GuestConnected || guestTZ == "" {
		return AuditCheck{ID: "env_timezone", Verdict: VerdictUnknown, Code: "guest_timezone_unknown", Detail: target.Timezone}, false
	}
	if guestTZ != target.Timezone {
		code := "timezone_drift"
		if in.AutoAlignTimezone && in.GuestConnected && !in.TimezoneHelperReady {
			code = "timezone_helper_missing"
		}
		return AuditCheck{
			ID:      "env_timezone",
			Verdict: VerdictFail,
			Code:    code,
			Detail:  fmt.Sprintf("%s != %s", guestTZ, target.Timezone),
		}, true
	}
	return AuditCheck{ID: "env_timezone", Verdict: VerdictPass, Detail: guestTZ}, false
}

func isRestrictedLocaleLeak(loc, targetCC string) bool {
	lower := strings.ToLower(strings.TrimSpace(loc))
	if lower == "" {
		return false
	}
	if strings.Contains(lower, "@rg=cn") && targetCC != "CN" {
		return true
	}
	if strings.Contains(lower, "@rg=hk") && targetCC != "HK" {
		return true
	}
	if strings.Contains(lower, "@rg=mo") && targetCC != "MO" {
		return true
	}
	if (strings.HasPrefix(lower, "zh_cn") || strings.HasSuffix(lower, "_cn")) && targetCC != "CN" {
		return true
	}
	if (strings.HasPrefix(lower, "zh_hk") || strings.HasSuffix(lower, "_hk")) && targetCC != "HK" {
		return true
	}
	if (strings.HasPrefix(lower, "zh_mo") || strings.HasSuffix(lower, "_mo")) && targetCC != "MO" {
		return true
	}
	if (strings.HasPrefix(lower, "zh_tw") || strings.HasSuffix(lower, "_tw")) && targetCC != "TW" {
		return true
	}
	return false
}

func isRestrictedLanguageLeak(tag, targetCC string) bool {
	lower := strings.ToLower(strings.TrimSpace(tag))
	if lower == "" {
		return false
	}
	if (strings.HasPrefix(lower, "zh-hans") || strings.HasPrefix(lower, "zh-cn") || strings.HasSuffix(lower, "-cn")) && targetCC != "CN" {
		return true
	}
	if (strings.HasPrefix(lower, "zh-hk") || strings.HasSuffix(lower, "-hk")) && targetCC != "HK" {
		return true
	}
	if (strings.HasPrefix(lower, "zh-mo") || strings.HasSuffix(lower, "-mo")) && targetCC != "MO" {
		return true
	}
	if (strings.HasPrefix(lower, "zh-hant") || strings.HasPrefix(lower, "zh-tw") || strings.HasSuffix(lower, "-tw")) && targetCC != "TW" {
		return true
	}
	return false
}

func languageListMatches(actual, target []string) bool {
	if len(target) == 0 {
		return true
	}
	if len(actual) < len(target) {
		return false
	}
	for i := range target {
		if !strings.EqualFold(strings.TrimSpace(actual[i]), strings.TrimSpace(target[i])) {
			return false
		}
	}
	return len(actual) == len(target)
}

func evalLocaleCheck(in AuditInput, target *RegionProfile, localeMode string) (AuditCheck, bool) {
	if in.Telemetry == nil {
		return AuditCheck{ID: "env_locale_language", Verdict: VerdictUnknown, Code: "guest_telemetry_unavailable"}, false
	}
	targetCC := ""
	if target != nil {
		targetCC = target.Country
	}
	leak := isRestrictedLocaleLeak(in.Telemetry.Locale, targetCC)
	if !leak {
		for _, lang := range in.Telemetry.Languages {
			if isRestrictedLanguageLeak(lang, targetCC) {
				leak = true
				break
			}
		}
	}
	if leak {
		return AuditCheck{ID: "env_locale_language", Verdict: VerdictFail, Code: "cn_locale_leak", Detail: in.Telemetry.Locale}, true
	}
	if in.Telemetry.LocaleError != "" {
		return AuditCheck{ID: "env_locale_language", Verdict: VerdictWarn, Code: "locale_apply_error", Detail: in.Telemetry.LocaleError}, true
	}
	if localeMode == LocaleModeOff || target == nil || target.Locale == "" {
		return AuditCheck{ID: "env_locale_language", Verdict: VerdictPass, Detail: in.Telemetry.Locale}, false
	}
	if in.Telemetry.Locale != target.Locale || !languageListMatches(in.Telemetry.Languages, target.Languages) {
		return AuditCheck{
			ID:      "env_locale_language",
			Verdict: VerdictWarn,
			Code:    "locale_mismatch",
			Detail:  fmt.Sprintf("%s != %s", in.Telemetry.Locale, target.Locale),
		}, true
	}
	return AuditCheck{ID: "env_locale_language", Verdict: VerdictPass, Detail: in.Telemetry.Locale}, false
}

func evalClockSkewCheck(in AuditInput, now time.Time) AuditCheck {
	if in.Telemetry == nil || in.Telemetry.GuestUnixSec <= 0 {
		return AuditCheck{ID: "env_clock_skew", Verdict: VerdictUnknown, Code: "guest_clock_unknown"}
	}
	skew := in.Telemetry.ClockSkewSec
	if skew == 0 && in.Telemetry.ReportedAt == 0 {
		skew = in.Telemetry.GuestUnixSec - now.Unix()
	}
	absSkew := skew
	if absSkew < 0 {
		absSkew = -absSkew
	}
	detail := fmt.Sprintf("%+ds", skew)
	if absSkew > 120 {
		return AuditCheck{ID: "env_clock_skew", Verdict: VerdictFail, Code: "clock_skew_high", Detail: detail}
	}
	if absSkew > 30 {
		return AuditCheck{ID: "env_clock_skew", Verdict: VerdictWarn, Code: "clock_skew_moderate", Detail: detail}
	}
	return AuditCheck{ID: "env_clock_skew", Verdict: VerdictPass, Detail: detail}
}

func evalFontsInputCheck(in AuditInput, target *RegionProfile) AuditCheck {
	if in.Telemetry == nil {
		return AuditCheck{ID: "env_fonts_input", Verdict: VerdictUnknown, Code: "guest_telemetry_unavailable"}
	}
	if target != nil && target.Country == "CN" {
		return AuditCheck{ID: "env_fonts_input", Verdict: VerdictPass, Detail: "cn_target"}
	}
	var hints []string
	if len(in.Telemetry.ChineseFonts) > 0 {
		hints = append(hints, fmt.Sprintf("fonts:%d", len(in.Telemetry.ChineseFonts)))
	}
	var cnIMEs []string
	for _, kb := range in.Telemetry.Keyboards {
		lower := strings.ToLower(kb)
		for _, m := range chineseIMEMarkers {
			if strings.Contains(lower, m) {
				cnIMEs = append(cnIMEs, kb)
				break
			}
		}
	}
	if len(cnIMEs) > 0 {
		hints = append(hints, "ime:"+strings.Join(cnIMEs, ","))
	}
	if len(hints) > 0 {
		return AuditCheck{ID: "env_fonts_input", Verdict: VerdictWarn, Code: "cn_fonts_or_ime_present", Detail: strings.Join(hints, " ")}
	}
	return AuditCheck{ID: "env_fonts_input", Verdict: VerdictPass}
}

func evalToolConflictsCheck(in AuditInput) AuditCheck {
	if in.Telemetry == nil {
		return AuditCheck{ID: "env_tool_conflicts", Verdict: VerdictUnknown, Code: "guest_telemetry_unavailable"}
	}
	var conflicts []string
	for _, tv := range in.Telemetry.ToolVersions {
		if len(tv.Paths) > 1 || len(tv.Versions) > 1 {
			conflicts = append(conflicts, fmt.Sprintf("%s(%d)", tv.Name, maxInt(len(tv.Paths), len(tv.Versions))))
		}
	}
	if len(conflicts) > 0 {
		return AuditCheck{ID: "env_tool_conflicts", Verdict: VerdictWarn, Code: "tool_path_or_version_conflict", Detail: strings.Join(conflicts, ",")}
	}
	return AuditCheck{ID: "env_tool_conflicts", Verdict: VerdictPass}
}

func evalEnvVarsCheck(in AuditInput) AuditCheck {
	if in.Telemetry == nil {
		return AuditCheck{ID: "env_var_pollution", Verdict: VerdictUnknown, Code: "guest_telemetry_unavailable"}
	}
	if len(in.Telemetry.EnvLeaks) == 0 {
		return AuditCheck{ID: "env_var_pollution", Verdict: VerdictPass}
	}
	for _, marker := range in.Telemetry.EnvLeaks {
		if severeEnvLeakMarkers[marker] {
			return AuditCheck{
				ID:      "env_var_pollution",
				Verdict: VerdictFail,
				Code:    "env_pollution_detected",
				Detail:  strings.Join(in.Telemetry.EnvLeaks, ","),
			}
		}
	}
	return AuditCheck{
		ID:      "env_var_pollution",
		Verdict: VerdictWarn,
		Code:    "env_override_present",
		Detail:  strings.Join(in.Telemetry.EnvLeaks, ","),
	}
}

var suspiciousHostnameMarkers = []string{
	"qemu", "reims", "desktop-", "win-", "windows", "virtual", "vmware", "parallels", "kvm", "bochs", "vagrant", "localhost",
}

func evalHostnameCheck(in AuditInput, target *RegionProfile) AuditCheck {
	if in.Telemetry == nil {
		return AuditCheck{ID: "env_hostname", Verdict: VerdictUnknown, Code: "guest_telemetry_unavailable"}
	}
	names := []string{in.Telemetry.LocalHostName, in.Telemetry.HostName, in.Telemetry.ComputerName}
	reported := false
	for _, n := range names {
		if strings.TrimSpace(n) != "" {
			reported = true
			break
		}
	}
	if !reported {
		return AuditCheck{ID: "env_hostname", Verdict: VerdictPass, Detail: "not_reported"}
	}
	targetCC := ""
	if target != nil {
		targetCC = target.Country
	}
	allowNonASCII := targetCC == "CN" || targetCC == "TW" || targetCC == "HK" || targetCC == "MO" || targetCC == "JP" || targetCC == "KR"
	for _, n := range names {
		trimmed := strings.TrimSpace(n)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		for _, m := range suspiciousHostnameMarkers {
			if strings.Contains(lower, m) {
				return AuditCheck{ID: "env_hostname", Verdict: VerdictWarn, Code: "suspicious_hostname", Detail: trimmed}
			}
		}
		if !allowNonASCII {
			for _, r := range trimmed {
				if r > 0x7f {
					return AuditCheck{ID: "env_hostname", Verdict: VerdictWarn, Code: "non_ascii_hostname", Detail: trimmed}
				}
			}
		}
	}
	return AuditCheck{ID: "env_hostname", Verdict: VerdictPass, Detail: in.Telemetry.LocalHostName}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
