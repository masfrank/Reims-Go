package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// isolate points the user config dir and the legacy default at temp folders.
func isolate(t *testing.T) (legacy string) {
	t.Helper()
	cfgHome := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", cfgHome)
	} else {
		t.Setenv("XDG_CONFIG_HOME", cfgHome)
		t.Setenv("HOME", cfgHome)
	}
	t.Setenv("REIMS_GO_DATA_ROOT", "")
	t.Setenv("REIMS_GO_LOCATION_FILE", "")
	legacy = filepath.Join(t.TempDir(), "legacy")
	old := legacyDataRoot
	legacyDataRoot = func() string { return legacy }
	t.Cleanup(func() { legacyDataRoot = old })
	return legacy
}

func TestFirstLaunchNeedsSetupUntilAFolderIsChosen(t *testing.T) {
	isolate(t)
	_, needs, err := Resolve()
	if err != nil || !needs {
		t.Fatalf("fresh machine: needs=%v err=%v", needs, err)
	}
	chosen := filepath.Join(t.TempDir(), "Data", "reims-go")
	cfg := Default()
	cfg.DataRoot = chosen
	if err := Save("", cfg); err != nil {
		t.Fatal(err)
	}
	if err := SaveLocation(chosen); err != nil {
		t.Fatal(err)
	}
	got, needs, err := Resolve()
	if err != nil || needs || got.DataRoot != chosen {
		t.Fatalf("after choosing: root=%q needs=%v err=%v", got.DataRoot, needs, err)
	}
	if CurrentDataRoot() != chosen {
		t.Fatalf("CurrentDataRoot = %q", CurrentDataRoot())
	}
}

func TestWindowsMigrationUsesReadOnlyLocationLock(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows read-only file attribute")
	}
	path := filepath.Join(t.TempDir(), "location.json")
	t.Setenv("REIMS_GO_LOCATION_FILE", path)
	if err := os.WriteFile(path+".lock", nil, 0o444); err != nil {
		t.Fatal(err)
	}
	release, err := LockForMigration("en-US")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if unlock, err := LockForUse("en-US"); err == nil {
		unlock()
		t.Fatal("shared lock acquired during migration")
	}
}

func TestLoadFullscreenHotkeyFields(t *testing.T) {
	for _, tc := range []struct {
		name, raw, hotkey string
		enabled           bool
	}{
		{"invalid key", `{"auto_pin_pcores":false,"fullscreen_hotkey":123,"fullscreen_hotkey_enabled":true}`, "", true},
		{"invalid enabled", `{"auto_pin_pcores":false,"fullscreen_hotkey":"  Ctrl+F  ","fullscreen_hotkey_enabled":"yes"}`, "Ctrl+F", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "reims-go.json")
			if err := os.WriteFile(path, []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AutoPinPCores || cfg.FullscreenHotkey != tc.hotkey || cfg.FullscreenHotkeyEnabled != tc.enabled {
				t.Fatalf("unexpected config: %+v", cfg)
			}
		})
	}
}

func TestExistingInstallIsAdoptedWithoutAsking(t *testing.T) {
	legacy := isolate(t)
	cfg := Default()
	cfg.DataRoot = legacy
	cfg.ActiveRuntime = "3731afd"
	if err := Save(filepath.Join(legacy, "reims-go.json"), cfg); err != nil {
		t.Fatal(err)
	}
	got, needs, err := Resolve()
	if err != nil || needs || got.ActiveRuntime != "3731afd" {
		t.Fatalf("legacy: %+v needs=%v err=%v", got, needs, err)
	}
	if root, ok := ReadLocation(); !ok || root != legacy {
		t.Fatalf("location not recorded: %q %v", root, ok)
	}
}

func TestEnvOverridesEverything(t *testing.T) {
	isolate(t)
	env := t.TempDir()
	t.Setenv("REIMS_GO_DATA_ROOT", env)
	cfg, needs, err := Resolve()
	if err != nil || needs || cfg.DataRoot != env {
		t.Fatalf("env: root=%q needs=%v err=%v", cfg.DataRoot, needs, err)
	}
	if _, err := os.Stat(LocationPath()); !os.IsNotExist(err) {
		t.Fatal("env override must not write the location file")
	}
}

func TestLegacyCandidateChannelReadsAsAlpha(t *testing.T) {
	p := filepath.Join(t.TempDir(), "reims-go.json")
	if err := os.WriteFile(p, []byte(`{"data_root":"x","runtime_channel":"candidate"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RuntimeChannel != "alpha" {
		t.Fatalf("runtime_channel = %q, want alpha", cfg.RuntimeChannel)
	}
}

// The first-run test mode must not be able to repoint the real data folder
// record, so it needs its own location file.
func TestFirstRunNeedsItsOwnLocationFile(t *testing.T) {
	t.Setenv("REIMS_GO_FIRST_RUN", "1")
	t.Setenv("REIMS_GO_LOCATION_FILE", "")
	if err := CheckFirstRunIsolation(); !errors.Is(err, ErrFirstRunNotIsolated) {
		t.Fatalf("FIRST_RUN without location file: err = %v", err)
	}
	t.Setenv("REIMS_GO_LOCATION_FILE", filepath.Join(t.TempDir(), "location.json"))
	if err := CheckFirstRunIsolation(); err != nil {
		t.Fatalf("FIRST_RUN with location file: %v", err)
	}
	t.Setenv("REIMS_GO_FIRST_RUN", "")
	t.Setenv("REIMS_GO_LOCATION_FILE", "")
	if err := CheckFirstRunIsolation(); err != nil {
		t.Fatalf("normal launch: %v", err)
	}
}

func TestHypervisorSwitchDefaultsOffAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "reims-go.json")

	def := Default()
	def.DataRoot = dir
	if def.EnableHypervisorSwitch {
		t.Fatalf("Default().EnableHypervisorSwitch must be false by default")
	}
	if err := Save(path, def); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) == "" || filepath.Base(path) != "reims-go.json" {
		t.Fatalf("unexpected saved config: %q", string(raw))
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.EnableHypervisorSwitch {
		t.Fatalf("loaded default config must keep EnableHypervisorSwitch=false")
	}

	loaded.EnableHypervisorSwitch = true
	if err := Save(path, loaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.EnableHypervisorSwitch {
		t.Fatalf("expected EnableHypervisorSwitch=true after opting in")
	}
}

func TestGitHubMirrorUpgradeCompatibilityAndRoundTrip(t *testing.T) {
	// Fresh install defaults to disabled and empty URL.
	def := Default()
	if def.GitHubMirrorEnabled || def.GitHubMirrorURL != "" {
		t.Fatalf("Default() mirror = (%v, %q), want (false, \"\")", def.GitHubMirrorEnabled, def.GitHubMirrorURL)
	}

	// Legacy v0.2.16 config without mirror fields must stay disabled on upgrade.
	legacyDir := t.TempDir()
	legacyPath := filepath.Join(legacyDir, "reims-go.json")
	legacyJSON := `{
  "data_root": "` + filepath.ToSlash(legacyDir) + `",
  "locale": "zh-CN",
  "auto_pin_pcores": false,
  "runtime_channel": "alpha",
  "host_dns_mode": "doh",
  "host_dns_doh_url": "https://dns.alidns.com/dns-query"
}`
	if err := os.WriteFile(legacyPath, []byte(legacyJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.GitHubMirrorEnabled || loaded.GitHubMirrorURL != "" {
		t.Fatalf("legacy upgrade mirror = (%v, %q), want (false, \"\")", loaded.GitHubMirrorEnabled, loaded.GitHubMirrorURL)
	}
	if loaded.HostDNSMode != "doh" || loaded.RuntimeChannel != "alpha" || loaded.AutoPinPCores {
		t.Fatalf("legacy unrelated fields altered: %+v", loaded)
	}

	// Explicit opt-in persists and round-trips cleanly.
	loaded.GitHubMirrorEnabled = true
	loaded.GitHubMirrorURL = "https://ghfast.top"
	if err := Save(legacyPath, loaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.GitHubMirrorEnabled || reloaded.GitHubMirrorURL != "https://ghfast.top" {
		t.Fatalf("reloaded mirror = (%v, %q), want (true, https://ghfast.top)", reloaded.GitHubMirrorEnabled, reloaded.GitHubMirrorURL)
	}

	// Explicit disable preserves the stored mirror URL.
	reloaded.GitHubMirrorEnabled = false
	if err := Save(legacyPath, reloaded); err != nil {
		t.Fatal(err)
	}
	disabled, err := Load(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if disabled.GitHubMirrorEnabled || disabled.GitHubMirrorURL != "https://ghfast.top" {
		t.Fatalf("disabled mirror = (%v, %q), want (false, https://ghfast.top)", disabled.GitHubMirrorEnabled, disabled.GitHubMirrorURL)
	}

	// Type-mismatched optional fields fall back safely without breaking config load.
	badPath := filepath.Join(t.TempDir(), "reims-go.json")
	if err := os.WriteFile(badPath, []byte(`{"auto_pin_pcores":false,"github_mirror_enabled":"yes","github_mirror_url":123}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tol, err := Load(badPath)
	if err != nil {
		t.Fatal(err)
	}
	if tol.GitHubMirrorEnabled || tol.GitHubMirrorURL != "" || tol.AutoPinPCores {
		t.Fatalf("tolerant load = %+v", tol)
	}
}

func TestConcurrentSaveAndLoadExistingStress(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "reims-go.json")
	initCfg := Default()
	initCfg.DataRoot = dir
	if err := Save(cfgPath, initCfg); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 128)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				c := Default()
				c.DataRoot = dir
				c.AutoPinPCores = (id+i)%2 == 0
				if err := Save(cfgPath, c); err != nil {
					errCh <- err
					return
				}
				loaded, err := LoadExisting(cfgPath)
				if err != nil {
					errCh <- err
					return
				}
				if loaded.DataRoot != dir {
					errCh <- errors.New("loaded config had mismatched DataRoot")
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Save/LoadExisting failed: %v", err)
	}
}
