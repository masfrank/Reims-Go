package proxyimport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestScanVergePartyFlClashAndSurgeLayouts(t *testing.T) {
	tmp := t.TempDir()
	key := []byte("secret-session-key")

	// Clash Verge Rev
	vergeDir := filepath.Join(tmp, "verge")
	_ = os.MkdirAll(filepath.Join(vergeDir, "profiles"), 0o755)
	_ = os.WriteFile(filepath.Join(vergeDir, "profiles.yaml"), []byte("current: u1\nitems:\n  - uid: u1\n    name: Airport-A\n    file: sub1.yaml\n    type: remote\n    url: https://sub.example.com/api\n"), 0o644)
	_ = os.WriteFile(filepath.Join(vergeDir, "profiles", "sub1.yaml"), []byte("proxies:\n  - name: US-Verge\n    type: socks5\n    server: 198.51.100.1\n    port: 1080\n"), 0o644)

	// FlClash
	flDir := filepath.Join(tmp, "flclash")
	_ = os.MkdirAll(filepath.Join(flDir, "profiles"), 0o755)
	_ = os.WriteFile(filepath.Join(flDir, "config.yaml"), []byte("proxies:\n  - name: JP-Fl\n    type: ss\n    server: 198.51.100.2\n    port: 8388\n    cipher: aes-128-gcm\n    password: p\n"), 0o644)

	// Age-encrypted oixCloud profile
	oixDir := filepath.Join(tmp, "oix")
	_ = os.MkdirAll(filepath.Join(oixDir, "profiles"), 0o755)
	_ = os.WriteFile(filepath.Join(oixDir, "profiles", "enc.age"), []byte("age-encryption.org/v1\n-> X25519 abc\n"), 0o644)

	// Surge profile
	surgeDir := filepath.Join(tmp, "surge")
	_ = os.MkdirAll(surgeDir, 0o755)
	_ = os.WriteFile(filepath.Join(surgeDir, "Work.conf"), []byte("[Proxy]\nUS-Surge = socks5, 203.0.113.5, 1080, username=u, password=p\n"), 0o644)

	configs := Scan([]Location{
		{Client: "Clash Verge Rev", Directory: vergeDir, Layout: Verge},
		{Client: "FlClash", Directory: flDir, Layout: FlClash},
		{Client: "FlClash for oixCloud", Directory: oixDir, Layout: OixCloud},
		{Client: "Surge", Directory: surgeDir, Layout: Surge, Selected: "Work.conf"},
	}, key)

	if len(configs) != 4 {
		t.Fatalf("got %d scanned configs, want 4: %+v", len(configs), configs)
	}
	validCount := 0
	var refreshableFound, encryptedErrorFound bool
	for _, c := range configs {
		if c.Error == "" && c.Nodes > 0 {
			validCount++
		}
		if c.Client == "Clash Verge Rev" && c.Refreshable && c.URL == "https://sub.example.com/api" {
			refreshableFound = true
		}
		if c.Client == "FlClash for oixCloud" && c.Error == encryptedConfigError {
			encryptedErrorFound = true
		}
	}
	if validCount != 3 || !refreshableFound || !encryptedErrorFound {
		t.Fatalf("unexpected scan summary: valid=%d refreshable=%v encrypted=%v configs=%+v", validCount, refreshableFound, encryptedErrorFound, configs)
	}
}

func TestDiscoverPreservesGroupsInlineProvidersAndSurgeStrategies(t *testing.T) {
	clashYAML := []byte(`
proxies:
  - name: Main-US
    type: socks5
    server: 198.51.100.10
    port: 1080
proxy-providers:
  inline-isp:
    type: inline
    payload:
      - name: Inline-Home
        type: http
        server: 198.51.100.11
        port: 8080
proxy-groups:
  - name: RelayPool
    type: url-test
    proxies:
      - Main-US
`)
	outBytes, warn, err := nodeData("", "", clashYAML)
	if err != nil || warn != "" {
		t.Fatalf("nodeData err=%v warn=%q", err, warn)
	}
	var parsed struct {
		Proxies     []map[string]any `json:"proxies"`
		ProxyGroups []map[string]any `json:"proxy-groups"`
	}
	if err := json.Unmarshal(outBytes, &parsed); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if len(parsed.Proxies) != 2 || len(parsed.ProxyGroups) != 1 || parsed.ProxyGroups[0]["name"] != "RelayPool" {
		t.Fatalf("unexpected nodeData output: %+v", parsed)
	}

	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "s.conf"), []byte("[Proxy]\nA = socks5, 198.51.100.1, 1080\nB = socks5, 198.51.100.2, 1080\n[Proxy Group]\nG1 = fallback, A, B\nG2 = url-test, A, B\n"), 0o644)
	surgeOut, _, sErr := surgeData(tmp, "s.conf")
	if sErr != nil {
		t.Fatalf("surgeData err: %v", sErr)
	}
	var surgeParsed struct {
		ProxyGroups []map[string]any `json:"proxy-groups"`
	}
	if err := json.Unmarshal(surgeOut, &surgeParsed); err != nil {
		t.Fatalf("surge json.Unmarshal: %v", err)
	}
	if len(surgeParsed.ProxyGroups) != 2 || surgeParsed.ProxyGroups[0]["type"] != "fallback" || surgeParsed.ProxyGroups[1]["type"] != "url-test" {
		t.Fatalf("expected fallback and url-test preserved in surgeData, got %+v", surgeParsed.ProxyGroups)
	}
}
