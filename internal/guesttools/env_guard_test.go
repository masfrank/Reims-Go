package guesttools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProxyIsolatedConfigAndEnvAuditEndpoint(t *testing.T) {
	srv := NewServer(nil)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(t.Context()) })

	cfg := VMConfig{
		VMName:        "mac-proxy",
		Token:         "secret-token",
		GuestTimezone: "",
	}
	srv.RegisterVM(cfg)
	srv.SetEnvAlignPolicy(cfg.VMName, cfg.Token, EnvAlignPolicy{
		ProxyIsolated:     true,
		AutoAlignTimezone: true,
		TargetTimezone:    "America/Los_Angeles",
		TargetLocale:      "en_US",
		TargetLanguages:   []string{"en-US", "en"},
		AuditIntervalSec:  120,
	})

	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/config HTTP %d", res.StatusCode)
	}
	var payload struct {
		Timezone      string `json:"timezone"`
		EnvLocale     string `json:"env_locale"`
		EnvLanguages  string `json:"env_languages"`
		AuditInterval int    `json:"env_align_interval_sec"`
		AuditSeq      uint64 `json:"env_audit_seq"`
	}
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.Timezone != "America/Los_Angeles" || payload.EnvLocale != "en_US" || payload.EnvLanguages != "en-US,en" || payload.AuditInterval != 120 {
		t.Fatalf("proxy /v1/config payload = %+v", payload)
	}

	// Clearing TargetTimezone under ProxyIsolated=true must return "" rather than leaking host TZ.
	srv.SetEnvAlignPolicy(cfg.VMName, cfg.Token, EnvAlignPolicy{
		ProxyIsolated:     true,
		AutoAlignTimezone: true,
		TargetTimezone:    "",
	})
	req2, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
	req2.Header.Set("Authorization", "Bearer "+cfg.Token)
	res2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if got := resolveConfigTimezone("host", EnvAlignPolicy{ProxyIsolated: true, AutoAlignTimezone: true}); got != "" {
		t.Fatalf("resolveConfigTimezone under proxy leaked host tz: %q", got)
	}

	notified := make(chan string, 1)
	srv.SetEnvAuditHandler(func(_, vmName string) {
		notified <- vmName
	})
	_, waitCh := srv.RequestEnvAudit(cfg.VMName)

	body := `{
		"agent_version": 24,
		"guest_unix_sec": 1700000010,
		"timezone": "America/Los_Angeles",
		"locale": "en_US",
		"languages": ["en-US", "en"],
		"env_leaks": ["env:HTTP_PROXY", "ANTHROPIC_API_KEY=sk-ant-leak"]
	}`
	postReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/env-audit", port), bytes.NewBufferString(body))
	postReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	postRes, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	postRes.Body.Close()
	if postRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/env-audit HTTP %d", postRes.StatusCode)
	}

	select {
	case <-waitCh:
	case <-time.After(time.Second):
		t.Fatal("RequestEnvAudit waiter did not wake up")
	}
	select {
	case vm := <-notified:
		if vm != cfg.VMName {
			t.Fatalf("callback vm = %q, want %q", vm, cfg.VMName)
		}
	case <-time.After(time.Second):
		t.Fatal("SetEnvAuditHandler did not fire")
	}

	snap, ok := srv.EnvAuditSnapshot(cfg.VMName, time.Minute)
	if !ok || snap.Locale != "en_US" || len(snap.EnvLeaks) != 1 || snap.EnvLeaks[0] != "env:HTTP_PROXY" {
		t.Fatalf("EnvAuditSnapshot = (%+v, %v)", snap, ok)
	}
}

func TestGuestAgentScriptEnvGuardAndPrivacy(t *testing.T) {
	script := string(GuestAgentScript())
	if CurrentAgentVersion != 24 {
		t.Fatalf("CurrentAgentVersion = %d, want 24", CurrentAgentVersion)
	}
	for _, needle := range []string{"sync_env_align", "maybe_report_env_audit", "/v1/env-audit"} {
		if !strings.Contains(script, needle) {
			t.Fatalf("GuestAgentScript missing %q", needle)
		}
	}
	for _, forbidden := range []string{".claude", "Cookies", "Keychains", "sessionKey"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("GuestAgentScript must not reference sensitive store %q", forbidden)
		}
	}
}
