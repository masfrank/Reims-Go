package guestenv

import (
	"testing"
	"time"
)

func TestIsChinaOrRestrictedHostTZ(t *testing.T) {
	for _, tz := range []string{"Asia/Shanghai", " asia/hong_kong ", "PRC", "Asia/Macau"} {
		if !IsChinaOrRestrictedHostTZ(tz) {
			t.Fatalf("expected %q to be restricted host TZ", tz)
		}
	}
	for _, tz := range []string{"America/Los_Angeles", "Asia/Tokyo", "Europe/London", ""} {
		if IsChinaOrRestrictedHostTZ(tz) {
			t.Fatalf("expected %q not to be restricted host TZ", tz)
		}
	}
}

func TestResolveProfileModesAndFallbacks(t *testing.T) {
	us := ResolveProfile("US", "", LocaleModeEnglish)
	if us.Timezone != "America/Los_Angeles" || us.Locale != "en_US" || us.Measurement != "US" || len(us.Languages) == 0 || us.Languages[0] != "en-US" {
		t.Fatalf("ResolveProfile(US english) = %+v", us)
	}

	jpEn := ResolveProfile("JP", "Asia/Tokyo", LocaleModeEnglish)
	if jpEn.Timezone != "Asia/Tokyo" || jpEn.Locale != "en_US" || jpEn.Languages[0] != "en-US" {
		t.Fatalf("ResolveProfile(JP english) = %+v", jpEn)
	}

	jpCountry := ResolveProfile("JP", "", LocaleModeCountry)
	if jpCountry.Timezone != "Asia/Tokyo" || jpCountry.Locale != "ja_JP" || jpCountry.Languages[0] != "ja-JP" {
		t.Fatalf("ResolveProfile(JP country) = %+v", jpCountry)
	}

	deOverride := ResolveProfile("DE", "Europe/Berlin", LocaleModeOff)
	if deOverride.Timezone != "Europe/Berlin" || deOverride.Locale != "" || len(deOverride.Languages) != 0 {
		t.Fatalf("ResolveProfile(DE off) = %+v", deOverride)
	}
}

func TestSanitizeTelemetryRejectsSecretsAndArbitraryEnv(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	dirty := GuestTelemetry{
		GuestUnixSec: now.Unix() + 12,
		Timezone:     "../etc/passwd",
		Locale:       "en_US; rm -rf /",
		Languages:    []string{"en-US", "bad$lang", "en"},
		ChineseFonts: []string{"CustomSong.ttf", "foo=secret"},
		EnvLeaks: []string{
			"env:ANTHROPIC_BASE_URL",
			"ANTHROPIC_API_KEY=sk-ant-12345",
			"sessionKey=abc",
			"env:HTTP_PROXY",
		},
		ToolVersions: []ToolVersionInfo{
			{Name: "claude", Paths: []string{"/opt/homebrew/bin/claude", "sk-ant-999"}, Versions: []string{"1.0.5"}},
			{Name: "bad;cmd", Paths: []string{"/tmp/x"}, Versions: []string{"1"}},
		},
	}

	clean := SanitizeTelemetry(dirty, now)
	if clean.Timezone != "" || clean.Locale != "" || clean.ClockSkewSec != 12 {
		t.Fatalf("unexpected clean header fields: %+v", clean)
	}
	if len(clean.Languages) != 2 || len(clean.ChineseFonts) != 1 || len(clean.EnvLeaks) != 2 {
		t.Fatalf("unexpected filtered arrays: %+v", clean)
	}
	if len(clean.ToolVersions) != 1 || len(clean.ToolVersions[0].Paths) != 1 {
		t.Fatalf("unexpected sanitized tool versions: %+v", clean.ToolVersions)
	}
}

func TestEvaluateAuditChecks(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	base := AuditInput{
		VMName:               "mac-claude",
		NetworkMode:          "proxy",
		ProxyIsolated:        true,
		HostTimezone:         "Asia/Shanghai",
		TimezoneSetting:      "egress",
		AutoAlignTimezone:    true,
		LocaleMode:           LocaleModeEnglish,
		ExitCountry:          "US",
		ExitTimezone:         "America/Los_Angeles",
		GuestConnected:       true,
		GuestAgentVersion:    24,
		RequiredAgentVersion: 24,
		Now:                  now,
	}

	t.Run("offline telemetry yields unknown without false pass", func(t *testing.T) {
		rep := EvaluateAudit(base)
		if rep.Overall != VerdictUnknown || !rep.HostTimezoneBlocked {
			t.Fatalf("offline audit = %+v", rep)
		}
	})

	t.Run("clean aligned guest passes", func(t *testing.T) {
		in := base
		in.Telemetry = &GuestTelemetry{
			GuestUnixSec: now.Unix() + 3,
			Timezone:     "America/Los_Angeles",
			AutoTimezone: false,
			Locale:       "en_US",
			Languages:    []string{"en-US", "en"},
			Keyboards:    []string{"com.apple.keylayout.ABC"},
			ToolVersions: []ToolVersionInfo{{Name: "claude", Paths: []string{"~/.local/bin/claude"}, Versions: []string{"1.0.1"}}},
		}
		rep := EvaluateAudit(in)
		if rep.Overall != VerdictPass || rep.DriftDetected {
			t.Fatalf("aligned audit failed: %+v", rep)
		}
	})

	t.Run("detects timezone drift, zh_CN leak, CJK font/IME, dual claude, and env pollution", func(t *testing.T) {
		in := base
		in.Telemetry = &GuestTelemetry{
			GuestUnixSec: now.Unix() + 200,
			Timezone:     "Asia/Shanghai",
			AutoTimezone: true,
			Locale:       "zh_CN",
			Languages:    []string{"zh-Hans-CN", "en"},
			Keyboards:    []string{"com.apple.inputmethod.SCIM.ITABC"},
			ChineseFonts: []string{"FangSong.ttf"},
			EnvLeaks:     []string{"env:ANTHROPIC_BASE_URL", "env:HTTP_PROXY"},
			ToolVersions: []ToolVersionInfo{{Name: "claude", Paths: []string{"/opt/homebrew/bin/claude", "~/.local/bin/claude"}, Versions: []string{"1.0.0", "1.0.2"}}},
		}
		rep := EvaluateAudit(in)
		if rep.Overall != VerdictFail || !rep.DriftDetected {
			t.Fatalf("expected fail + drift detected, got %+v", rep)
		}
		byID := map[string]AuditCheck{}
		for _, c := range rep.Checks {
			byID[c.ID] = c
		}
		for _, id := range []string{"env_timezone", "env_locale_language", "env_clock_skew", "env_var_pollution"} {
			if byID[id].Verdict != VerdictFail {
				t.Fatalf("check %s = %+v, want fail", id, byID[id])
			}
		}
		for _, id := range []string{"env_fonts_input", "env_tool_conflicts"} {
			if byID[id].Verdict != VerdictWarn {
				t.Fatalf("check %s = %+v, want warn", id, byID[id])
			}
		}
	})

	t.Run("detects locale rg=cnzzzz, secondary zh in AppleLanguages, missing helper, and VM hostname leak", func(t *testing.T) {
		if !ValidateLocale("en_US@rg=uszzzz") {
			t.Fatal("ValidateLocale rejected @rg=uszzzz modifier")
		}
		prof := ResolveProfile("US", "", LocaleModeEnglish)
		if prof.TemperatureUnit == "" || prof.CollationOrder == "" {
			t.Fatalf("expected regional TemperatureUnit and CollationOrder, got %+v", prof)
		}
		in := base
		in.TimezoneHelperReady = false
		in.Telemetry = &GuestTelemetry{
			GuestUnixSec:  now.Unix() + 2,
			Timezone:      "Europe/London",
			Locale:        "en_US@rg=cnzzzz",
			Languages:     []string{"en-US", "zh-Hans-CN"},
			Keyboards:     []string{"com.apple.keylayout.ABC"},
			ComputerName:  "QEMU-Desktop-Win11",
			LocalHostName: "QEMU-Desktop-Win11.local",
		}
		rep := EvaluateAudit(in)
		byID := map[string]AuditCheck{}
		for _, c := range rep.Checks {
			byID[c.ID] = c
		}
		if byID["env_timezone"].Verdict != VerdictFail || byID["env_timezone"].Code != "timezone_helper_missing" {
			t.Fatalf("expected timezone_helper_missing on drift without helper, got %+v", byID["env_timezone"])
		}
		if byID["env_locale_language"].Verdict != VerdictFail {
			t.Fatalf("expected @rg=cnzzzz + secondary zh-Hans-CN failure, got %+v", byID["env_locale_language"])
		}
		if byID["env_hostname"].Verdict == VerdictPass {
			t.Fatalf("expected env_hostname to flag QEMU-Desktop-Win11, got %+v", byID["env_hostname"])
		}
	})
}
