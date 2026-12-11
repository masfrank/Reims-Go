package guesttools

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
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

func TestPhase6DNSIsolationZeroAuditWebDAVStatAndTextScrub(t *testing.T) {
	srv := NewServer(&memClipboard{})
	srv.SetClipboardActive(true)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(t.Context()) })

	cfg := VMConfig{VMName: "mac-p6", Token: "tok-p6", HostDNSEnabled: true}
	srv.RegisterVM(cfg)
	srv.SetEnvAlignPolicy(cfg.VMName, cfg.Token, EnvAlignPolicy{
		ProxyIsolated:         true,
		ScrubTransferMetadata: true,
		AuditDisabled:         true,
		AuditIntervalSec:      0,
	})

	// 1. ProxyIsolated blocks /v1/dns-query with HTTP 403 even with valid Bearer token.
	dnsReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/dns-query", port), bytes.NewBufferString("q"))
	dnsReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	dnsRes, err := http.DefaultClient.Do(dnsReq)
	if err != nil {
		t.Fatal(err)
	}
	dnsRes.Body.Close()
	if dnsRes.StatusCode != http.StatusForbidden {
		t.Fatalf("ProxyIsolated /v1/dns-query HTTP %d, want 403", dnsRes.StatusCode)
	}

	// 2. AuditDisabled preserves interval 0 instead of defaulting back to 300s.
	cfgReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
	cfgReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	cfgRes, err := http.DefaultClient.Do(cfgReq)
	if err != nil {
		t.Fatal(err)
	}
	var cfgPayload struct {
		AuditInterval  int  `json:"env_align_interval_sec"`
		HostDNSEnabled bool `json:"host_dns_enabled"`
	}
	_ = json.NewDecoder(cfgRes.Body).Decode(&cfgPayload)
	cfgRes.Body.Close()
	if cfgPayload.AuditInterval != 0 || cfgPayload.HostDNSEnabled {
		t.Fatalf("unexpected AuditDisabled/host_dns config: %+v", cfgPayload)
	}

	// 3. takeClipOverride (/v1/clipboard) & handleTextInput (/v1/text-input) scrub metadata when active.
	vmKey := vmRegistryKey("", cfg.VMName)
	servedOv := make(chan struct{})
	srv.mu.Lock()
	vmRec := srv.vms[vmKey]
	vmRec.clipOverride = &pendingClipOverride{
		text:     "ok 👨‍👩‍👧‍👦 \u202e\U000E0061x\u200d",
		hash:     "h1",
		servedCh: servedOv,
	}
	if vmRec.textActive == nil {
		vmRec.textActive = make(map[string]*pendingTextInput)
	}
	vmRec.textQueue = []*pendingTextInput{{
		id:     "t1",
		text:   "\ufeffhi\u202e!",
		ackCh:  make(chan struct{}),
		doneCh: make(chan struct{}),
	}}
	srv.mu.Unlock()

	clipReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/clipboard?wait=0", port), nil)
	clipReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	clipRes, err := http.DefaultClient.Do(clipReq)
	if err != nil {
		t.Fatal(err)
	}
	clipBytes, _ := io.ReadAll(clipRes.Body)
	clipRes.Body.Close()
	if clipRes.StatusCode != http.StatusOK || string(clipBytes) != "ok 👨‍👩‍👧‍👦 x" {
		t.Fatalf("clipOverride scrubbed = (%d, %q), want (200, %q)", clipRes.StatusCode, string(clipBytes), "ok 👨‍👩‍👧‍👦 x")
	}

	txtReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/text-input?wait=0", port), nil)
	txtReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	txtRes, err := http.DefaultClient.Do(txtReq)
	if err != nil {
		t.Fatal(err)
	}
	txtBytes, _ := io.ReadAll(txtRes.Body)
	txtRes.Body.Close()
	if txtRes.StatusCode != http.StatusOK || string(txtBytes) != "hi!" {
		t.Fatalf("handleTextInput text = (%d, %q), want (200, \"hi!\")", txtRes.StatusCode, string(txtBytes))
	}

	// 4. WebDAV Stat and GET report identical post-scrub PNG size when shouldScrub is true.
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var rawBuf bytes.Buffer
	_ = png.Encode(&rawBuf, img)
	orig := rawBuf.Bytes()
	var withMeta []byte
	withMeta = append(withMeta, orig[:len(orig)-12]...)
	textPayload := []byte("Author\x00Host")
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(textPayload)))
	copy(hdr[4:8], "tEXt")
	withMeta = append(withMeta, hdr[:]...)
	withMeta = append(withMeta, textPayload...)
	crcH := crc32.NewIEEE()
	_, _ = crcH.Write(hdr[4:8])
	_, _ = crcH.Write(textPayload)
	withMeta = binary.BigEndian.AppendUint32(withMeta, crcH.Sum32())
	withMeta = append(withMeta, orig[len(orig)-12:]...)
	pngPath := filepath.Join(t.TempDir(), "meta.png")
	_ = os.WriteFile(pngPath, withMeta, 0o600)
	store := newDropShareStore()
	if !store.register("d1", []DropShareEntry{{Name: "meta.png", HostPath: pngPath}}) {
		t.Fatal("register drop failed")
	}
	dfs := &dropWebDAVFS{store: store, shouldScrub: func() bool { return true }}
	st, err := dfs.Stat(t.Context(), "/d1/meta.png")
	if err != nil {
		t.Fatalf("dropWebDAVFS Stat: %v", err)
	}
	rec := httptest.NewRecorder()
	serveDropFile(dfs, rec, httptest.NewRequest(http.MethodGet, "/", nil), "d1", "meta.png", true)
	if rec.Code != http.StatusOK || st.Size() != int64(rec.Body.Len()) {
		t.Fatalf("WebDAV Stat (%d) != scrubbed GET (%d), code=%d", st.Size(), rec.Body.Len(), rec.Code)
	}
}
