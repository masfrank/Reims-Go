package guesttools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	if CurrentAgentVersion != 25 {
		t.Fatalf("CurrentAgentVersion = %d, want 25", CurrentAgentVersion)
	}
	for _, needle := range []string{"sync_env_align", "maybe_report_env_audit", "/v1/env-audit", "sync_quarantine_job", "/v1/quarantine-result"} {
		if !strings.Contains(script, needle) {
			t.Fatalf("GuestAgentScript missing %q", needle)
		}
	}
	for _, forbidden := range []string{".claude/projects", "Cookies", "Keychains", "sessionKey"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("GuestAgentScript must not reference %q", forbidden)
		}
	}
	if strings.Contains(guestQuarantineAgent, "rm -rf") {
		t.Fatal("guestQuarantineAgent must never call rm -rf")
	}
}

func TestTransferMetadataScrubAndQuarantine(t *testing.T) {
	srv := NewServer(nil)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(t.Context()) })

	cfg := VMConfig{VMName: "mac-q", Token: "tok-q"}
	srv.RegisterVM(cfg)
	srv.SetEnvAlignPolicy(cfg.VMName, cfg.Token, EnvAlignPolicy{
		ProxyIsolated:         true,
		ScrubTransferMetadata: true,
	})

	txt, changed := srv.scrubClipboardPayload(vmRegistryKey("", cfg.VMName), ClipPayload{Kind: ClipText, Data: []byte("\ufeffhello\u200b\r\n")})
	if !changed || string(txt.Data) != "hello\n" {
		t.Fatalf("scrubClipboardPayload(text) = (%q, %v)", string(txt.Data), changed)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 12, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngScrubbed, _ := srv.scrubClipboardPayload(vmRegistryKey("", cfg.VMName), ClipPayload{Kind: ClipPNG, Data: buf.Bytes()})
	if _, err := png.Decode(bytes.NewReader(pngScrubbed.Data)); err != nil {
		t.Fatalf("scrubbed PNG decode failed: %v", err)
	}

	dropDir := t.TempDir()
	pdfPath := filepath.Join(dropDir, "brief.pdf")
	pdfOrig := []byte("%PDF-1.4\n1 0 obj\n<< /Author (Secret User) >>\nendobj\n%%EOF\n")
	if err := os.WriteFile(pdfPath, pdfOrig, 0o600); err != nil {
		t.Fatal(err)
	}
	store := newDropShareStore()
	if !store.register("drop1", []DropShareEntry{{Name: "brief.pdf", HostPath: pdfPath}}) {
		t.Fatal("register drop failed")
	}
	fs := &dropWebDAVFS{store: store}
	rec := httptest.NewRecorder()
	serveDropFile(fs, rec, httptest.NewRequest(http.MethodGet, "/", nil), "drop1", "brief.pdf", true)
	if rec.Code != http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte("Secret User")) {
		t.Fatalf("served PDF still contained metadata or failed (%d)", rec.Code)
	}
	if rawDisk, _ := os.ReadFile(pdfPath); !bytes.Equal(rawDisk, pdfOrig) {
		t.Fatal("host PDF file on disk was unexpectedly modified")
	}

	gotCh := srv.DispatchQuarantineJob(vmRegistryKey("", cfg.VMName), QuarantineJob{
		JobID:      "job-q1",
		Action:     "quarantine",
		BatchID:    "q-20261211-0001",
		Categories: []string{"claude_cli_cache"},
	})
	cfgReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
	cfgReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	cfgRes, err := http.DefaultClient.Do(cfgReq)
	if err != nil {
		t.Fatal(err)
	}
	var liveCfg struct {
		JobID  string `json:"quarantine_job_id"`
		Action string `json:"quarantine_action"`
		Cats   string `json:"quarantine_categories"`
	}
	_ = json.NewDecoder(cfgRes.Body).Decode(&liveCfg)
	cfgRes.Body.Close()
	if liveCfg.JobID != "job-q1" || liveCfg.Action != "quarantine" || liveCfg.Cats != "claude_cli_cache" {
		t.Fatalf("unexpected quarantine job in /v1/config: %+v", liveCfg)
	}

	postBody := `{"job_id":"job-q1","action":"quarantine","batch_id":"q-20261211-0001","status":"quarantined","items":[{"category":"claude_cli_cache","rel_path":".claude/cache","size_bytes":2048}]}`
	pReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/quarantine-result", port), bytes.NewBufferString(postBody))
	pReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	pRes, err := http.DefaultClient.Do(pReq)
	if err != nil {
		t.Fatal(err)
	}
	pRes.Body.Close()
	if pRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/quarantine-result HTTP %d", pRes.StatusCode)
	}
	select {
	case recvd := <-gotCh:
		if recvd.BatchID != "q-20261211-0001" || len(recvd.Items) != 1 || recvd.Items[0].SizeBytes != 2048 {
			t.Fatalf("received quarantine receipt = %+v", recvd)
		}
	case <-time.After(time.Second):
		t.Fatal("quarantine waiter timed out")
	}
}
