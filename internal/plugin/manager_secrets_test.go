package plugin

import (
	"testing"
)

func TestSecretSettingWithPresence(t *testing.T) {
	const pid = "test.proxy.secrets"
	m, err := NewManager(ManagerOptions{DataRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	if err := m.Registry().Register(PluginDef{
		Manifest: Manifest{
			Schema:  1,
			ID:      pid,
			Version: "1.0.0",
			Settings: &SettingsSchema{
				Scope: "both",
				Properties: map[string]SettingProperty{
					"proxy_password": {Type: "string", Secret: true, Scope: "both"},
				},
			},
		},
		Source:  SourceBuiltin,
		Trust:   TrustOfficial,
		Desired: true,
	}); err != nil {
		t.Fatal(err)
	}
	m.Registry().Reconcile(t.Context())

	// Never saved -> present=false on both app and VM scopes.
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password"); err != nil || ok || val != "" {
		t.Fatalf("unset app = (%q, %v, %v), want ('', false, nil)", val, ok, err)
	}
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password", "mac1"); err != nil || ok || val != "" {
		t.Fatalf("unset vm = (%q, %v, %v), want ('', false, nil)", val, ok, err)
	}

	// Save global password: app is present, VM override is still absent (does NOT bleed across scopes).
	if err := m.SetSettings(pid, "", map[string]any{"proxy_password": "global-pass"}); err != nil {
		t.Fatal(err)
	}
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password"); err != nil || !ok || val != "global-pass" {
		t.Fatalf("saved app = (%q, %v, %v)", val, ok, err)
	}
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password", "mac1"); err != nil || ok || val != "" {
		t.Fatalf("vm with only global set = (%q, %v, %v), want ('', false, nil)", val, ok, err)
	}

	// Explicitly clear password on VM -> present=true, val=""!
	if err := m.SetSettings(pid, "mac1", map[string]any{"proxy_password": ""}); err != nil {
		t.Fatal(err)
	}
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password", "mac1"); err != nil || !ok || val != "" {
		t.Fatalf("cleared vm = (%q, %v, %v), want ('', true, nil)", val, ok, err)
	}

	// Set non-empty password on VM -> present=true, decrypted value returned.
	if err := m.SetSettings(pid, "mac1", map[string]any{"proxy_password": "vm-pass"}); err != nil {
		t.Fatal(err)
	}
	if val, ok, err := m.SecretSettingWithPresence(pid, "proxy_password", "mac1"); err != nil || !ok || val != "vm-pass" {
		t.Fatalf("saved vm = (%q, %v, %v)", val, ok, err)
	}
}
