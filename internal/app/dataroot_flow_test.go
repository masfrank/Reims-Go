package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Nwflower/reims-go/internal/cli"
	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/datamigrate"
	"github.com/Nwflower/reims-go/internal/dataroot"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/macos/reims"
	rt "github.com/Nwflower/reims-go/internal/runtime"
	"github.com/Nwflower/reims-go/internal/version"
)

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil && p != dir {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// Before first-run setup a.cfg only suggests a folder. Picking a language on
// the setup screen or starting plugins must not write anything into it.
func TestNothingWrittenBeforeSetup(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataRoot = dir
	a := &App{cfg: cfg, needsSetup: true}

	if err := a.SetLocale("en-US"); err != nil {
		t.Fatalf("SetLocale before setup: %v", err)
	}
	if a.cfg.Locale != "en-US" {
		t.Fatalf("locale not kept in memory: %q", a.cfg.Locale)
	}
	a.initPlugins()
	if a.pluginMgr != nil {
		t.Fatal("plugins started before setup")
	}
	a.appendUICrashLog("renderer unresponsive")
	if got := dirEntries(t, dir); len(got) != 0 {
		t.Fatalf("suggested folder written before setup: %v", got)
	}
	if err := a.StartVM("", "mac"); err == nil {
		t.Fatal("StartVM before setup must be refused")
	}
}

// A folder written by a newer release opens read-only: settings, VM starts
// and plugins are all refused, and the folder is left as it was.
func TestReadOnlyFolderRefusesWrites(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "reims-go.json")
	if err := os.WriteFile(cfgPath, []byte(`{"data_root": "x", "locale": "zh-CN"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, datamigrate.StampFile), []byte(`{"data_version": 999}`), 0o644); err != nil {
		t.Fatal(err)
	}
	before := dirEntries(t, dir)

	cfg := config.Default()
	cfg.DataRoot = dir
	a := &App{cfg: cfg, root: dataroot.Open(dir, version.Version)}
	if !a.root.ReadOnly {
		t.Fatalf("root = %+v, want read-only", a.root)
	}

	if err := a.SetLocale("en-US"); err == nil {
		t.Fatal("SetLocale on a read-only folder must fail")
	}
	if raw, _ := os.ReadFile(cfgPath); string(raw) != `{"data_root": "x", "locale": "zh-CN"}` {
		t.Fatalf("config rewritten: %s", raw)
	}
	if err := a.StartVM("", "mac"); err == nil {
		t.Fatal("StartVM on a read-only folder must be refused")
	}
	a.initPlugins()
	if a.pluginMgr != nil {
		t.Fatal("plugins started on a read-only folder")
	}
	a.appendUICrashLog("renderer unresponsive")
	if got := dirEntries(t, dir); len(got) != len(before) {
		t.Fatalf("read-only folder changed: before %v, after %v", before, got)
	}
}

// The copied test executable acts as reims-ctl when called with set --help.
func init() {
	marker := os.Getenv("REIMS_TEST_READ_ONLY_CAPTURE_MARKER")
	if marker == "" || len(os.Args) != 3 || os.Args[1] != "set" || os.Args[2] != "--help" {
		return
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("  --capture <BOOL>")
	os.Exit(0)
}

func TestReadOnlyFolderSkipsCaptureProbe(t *testing.T) {
	cfg := config.Default()
	cfg.DataRoot = t.TempDir()
	cfg.ActiveRuntime = "test-rt"
	installDummyRuntime(t, cfg.DataRoot)
	if err := os.WriteFile(filepath.Join(cfg.DataRoot, datamigrate.StampFile), []byte(`{"data_version": 999}`), 0o644); err != nil {
		t.Fatal(err)
	}
	active, err := rt.ResolveActive(cfg)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(active.ReimsCtlPath(), binary, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "capture-probed")
	t.Setenv("REIMS_TEST_READ_ONLY_CAPTURE_MARKER", marker)
	output, err := exec.CommandContext(t.Context(), active.ReimsCtlPath(), "set", "--help").CombinedOutput()
	if err != nil || !strings.Contains(string(output), "--capture") {
		t.Fatalf("test runtime help = %q, err = %v", output, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatalf("clear test runtime's probe marker: %v", err)
	}

	a := &App{cfg: cfg, root: dataroot.Open(cfg.DataRoot, version.Version)}
	state := a.GetState()
	if !state.DataRoot.ReadOnly || state.ActiveRuntime == nil || state.RuntimeCaptureSupported {
		t.Errorf("GetState: read-only = %t, active runtime = %v, capture supported = %t", state.DataRoot.ReadOnly, state.ActiveRuntime, state.RuntimeCaptureSupported)
	}
	off := false
	opts := reims.CreateOpts{Name: "test", Capture: &off}
	preview, err := a.PreviewCreate(opts)
	if err != nil || strings.Contains(preview, "--capture") {
		t.Errorf("read-only PreviewCreate = %q, err = %v", preview, err)
	}
	for _, path := range []string{cfg.TempDir(), marker} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %q = %v, want not exist", path, err)
		}
	}
}

func TestSetDataRoot_RelocatesMovedVMRegistry(t *testing.T) {
	t.Setenv("REIMS_CTL_CONFIG_DIR", "")
	base := t.TempDir()
	t.Setenv("REIMS_GO_LOCATION_FILE", filepath.Join(base, "location.json"))

	oldRoot := filepath.Join(base, "old-root")
	newRoot := filepath.Join(base, "new-root")
	if err := (&config.Config{DataRoot: oldRoot}).EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	// Simulate moving the entire data folder from oldRoot to newRoot:
	// reims-go.json and vms.toml inside newRoot still reference oldRoot.
	if err := (&config.Config{DataRoot: newRoot}).EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	oldCfg := config.Default()
	oldCfg.DataRoot = oldRoot
	if err := config.Save(filepath.Join(newRoot, "reims-go.json"), oldCfg); err != nil {
		t.Fatal(err)
	}
	_, newVMDir := writeMovedVMRegistry(t, oldRoot, newRoot)

	a := &App{
		cfg:  &config.Config{DataRoot: oldRoot, Locale: "zh-CN"},
		root: dataroot.Open(oldRoot, version.Version),
	}
	noopASLR := func(context.Context, string, string) error { return nil }
	if err := a.setDataRoot(newRoot, noopASLR); err != nil {
		t.Fatalf("setDataRoot: %v", err)
	}
	assertRegisteredVMDir(t, newRoot, newVMDir)
}

func TestOpenDataRoot_RepairsPreviouslySelectedVMRegistry(t *testing.T) {
	t.Setenv("REIMS_CTL_CONFIG_DIR", "")
	t.Setenv("REIMS_GO_DATA_ROOT", "")
	base := t.TempDir()
	t.Setenv("REIMS_GO_LOCATION_FILE", filepath.Join(base, "location.json"))
	oldRoot := filepath.Join(base, "old-drive")
	newRoot := filepath.Join(base, "new-drive")
	oldVMDir, newVMDir := writeMovedVMRegistry(t, oldRoot, newRoot)

	// An older release saved the new data root but left the old VM registration.
	cfg := &config.Config{DataRoot: newRoot}
	if err := config.Save("", cfg); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveLocation(newRoot); err != nil {
		t.Fatal(err)
	}

	assertRegisteredVMDir(t, newRoot, oldVMDir)
	a, _ := New(nil, cli.WindowArgs{})
	if st := a.openDataRoot(); !st.Writable() {
		t.Fatalf("openDataRoot: %+v", st)
	}
	assertRegisteredVMDir(t, newRoot, newVMDir)
}

func writeMovedVMRegistry(t *testing.T, oldRoot, newRoot string) (oldVMDir, newVMDir string) {
	t.Helper()
	newVMDir = filepath.Join(datamigrate.VMRoot(newRoot), "macos-tahoe")
	if err := os.MkdirAll(newVMDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newVMDir, "vm.toml"), []byte("name = \"macos-tahoe\"\ndisk = \"disk.qcow2\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldVMDir = filepath.Join(datamigrate.VMRoot(oldRoot), "macos-tahoe")
	regDir := filepath.Join((&config.Config{DataRoot: newRoot}).XDGConfigDir(), "reims-ctl")
	if err := os.MkdirAll(regDir, 0o755); err != nil {
		t.Fatal(err)
	}
	vmsToml := "[[vm]]\nname = 'macos-tahoe'\ndir = '" + strings.ReplaceAll(oldVMDir, "'", "''") + "'\n"
	if err := os.WriteFile(filepath.Join(regDir, "vms.toml"), []byte(vmsToml), 0o644); err != nil {
		t.Fatal(err)
	}

	return oldVMDir, newVMDir
}

func assertRegisteredVMDir(t *testing.T, root, want string) {
	t.Helper()
	vms, err := reims.ListRegisteredVMs(root)
	if err != nil {
		t.Fatalf("ListRegisteredVMs: %v", err)
	}
	if len(vms) != 1 {
		t.Fatalf("got %d vms, want 1", len(vms))
	}
	if vms[0].Directory != want {
		t.Fatalf("vm dir = %q, want %q", vms[0].Directory, want)
	}
}

// TestSetDataRootPreservesAllConfigFields uses reflection over config.Config so
// any new user preference field added to Config is automatically verified to
// survive switching to a fresh data folder without being silently reset.
func TestSetDataRootPreservesAllConfigFields(t *testing.T) {
	folderScoped := map[string]bool{
		"DataRoot":      true,
		"ActiveRuntime": true,
		"QEMUASLR":      true,
	}
	boolFalse := false
	pauseSec := 42
	src := config.Config{
		DataRoot:                filepath.Join(t.TempDir(), "old-root"),
		Locale:                  i18n.ZhCN,
		ActiveRuntime:           "old-commit",
		AutoPinPCores:           false,
		DefaultGPU:              "vulkan1",
		RuntimeChannel:          "alpha",
		QEMUASLR:                true,
		AppUpdateChannel:        "dev",
		MinimizeToTray:          &boolFalse,
		HostDNSMode:             "doh",
		HostDNSDoHURL:           "https://dns.example/dns-query",
		GitHubMirrorEnabled:     true,
		GitHubMirrorURL:         "https://mirror.example",
		EnableHypervisorSwitch:  true,
		FullscreenHotkeyEnabled: true,
		FullscreenHotkey:        "Ctrl+Alt+Enter",
		AgentTakeoverPauseSec:   &pauseSec,
	}

	// Ensure the fixture itself populates every non-folder-scoped field to a value
	// distinct from config.Default(), so newly added Config fields fail immediately.
	defVal := reflect.ValueOf(*config.Default())
	srcVal := reflect.ValueOf(src)
	cfgType := srcVal.Type()
	for i := 0; i < cfgType.NumField(); i++ {
		name := cfgType.Field(i).Name
		if folderScoped[name] {
			continue
		}
		if reflect.DeepEqual(srcVal.Field(i).Interface(), defVal.Field(i).Interface()) {
			t.Fatalf("config.Config.%s matches Default() in test fixture; add a distinct value to TestSetDataRootPreservesAllConfigFields", name)
		}
	}

	dst := config.Default()
	dst.DataRoot = filepath.Join(t.TempDir(), "new-root")
	dst.ActiveRuntime = ""
	dst.QEMUASLR = false
	copyUserPreferences(dst, src)

	if dst.DataRoot == src.DataRoot || dst.ActiveRuntime == src.ActiveRuntime || dst.QEMUASLR != false {
		t.Fatalf("folder-scoped fields overwritten: DataRoot=%q ActiveRuntime=%q QEMUASLR=%v", dst.DataRoot, dst.ActiveRuntime, dst.QEMUASLR)
	}
	dstVal := reflect.ValueOf(*dst)
	for i := 0; i < cfgType.NumField(); i++ {
		name := cfgType.Field(i).Name
		if folderScoped[name] {
			continue
		}
		if !reflect.DeepEqual(dstVal.Field(i).Interface(), srcVal.Field(i).Interface()) {
			t.Errorf("copyUserPreferences dropped config.Config.%s: got %#v, want %#v", name, dstVal.Field(i).Interface(), srcVal.Field(i).Interface())
		}
	}
}
