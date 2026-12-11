package proxyhost_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/market"
	"github.com/Nwflower/reims-go/internal/version"
)

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestProxyHostPluginPackageScanInstallAndLiveSidecarIPC(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stageDir := filepath.Join(t.TempDir(), "proxy-host-stage")
	srcPluginDir := filepath.Join(repoRoot, "plugins", "proxy-host")

	copyFile(t, filepath.Join(srcPluginDir, "assets", "icon.svg"), filepath.Join(stageDir, "assets", "icon.svg"))
	copyFile(t, filepath.Join(srcPluginDir, "panel", "index.html"), filepath.Join(stageDir, "panel", "index.html"))

	rawManifest, err := os.ReadFile(filepath.Join(srcPluginDir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man map[string]any
	if err := json.Unmarshal(rawManifest, &man); err != nil {
		t.Fatal(err)
	}
	binName := "reims-proxy-host"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	entryMap := man["entry"].(map[string]any)
	entryMap["sidecar"] = "bin/" + binName
	updatedManifest, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "plugin.json"), updatedManifest, 0o644); err != nil {
		t.Fatal(err)
	}

	sidecarBin := filepath.Join(stageDir, "bin", binName)
	if err := os.MkdirAll(filepath.Dir(sidecarBin), 0o755); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", sidecarBin, "./cmd/reims-proxy-host")
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/reims-proxy-host failed: %v\n%s", err, out)
	}

	outZip := filepath.Join(t.TempDir(), "reims.proxy.host-1.0.0.zip")
	packRes, err := market.PackDirectory(stageDir, market.PackOptions{
		HostVersion: version.Version,
		OutputPath:  outZip,
	})
	if err != nil {
		t.Fatalf("PackDirectory: %v\n%s", err, packRes.Report.SummaryText("en-US"))
	}
	if packRes.Report.HardBlocked || !packRes.Report.Passed {
		t.Fatalf("packed plugin failed static gate: %+v", packRes.Report.HardFindings)
	}
	scanRep, err := plugin.ScanArchive(outZip, plugin.NewPluginsLayout(t.TempDir()).TmpDir(), version.Version, plugin.ScanOptions{
		Keyring: plugin.DefaultKeyring(),
	})
	if err != nil {
		t.Fatalf("ScanArchive: %v", err)
	}
	if scanRep.HardBlocked || !scanRep.Passed {
		t.Fatalf("archive scan failed: %+v", scanRep.HardFindings)
	}
	for _, df := range scanRep.ToDoctorFindings() {
		if df.Severity == "error" || df.Severity == "warn" {
			t.Fatalf("unexpected plugin doctor finding: %+v", df)
		}
	}

	dataRoot := t.TempDir()
	mgr, err := plugin.NewManager(plugin.ManagerOptions{
		DataRoot:    dataRoot,
		HostVersion: version.Version,
		RedactFn:    host.RedactText,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })

	info, err := mgr.InstallLocalArchive(context.Background(), outZip, plugin.PackageInstallOptions{})
	if err != nil {
		t.Fatalf("InstallLocalArchive: %v", err)
	}
	if !info.NeedsApproval {
		t.Fatal("expected L3 sidecar with process:spawn to require explicit user approval before enabling")
	}

	if err := mgr.Enable(context.Background(), "reims.proxy.host", true); err != nil {
		t.Fatalf("Enable(reims.proxy.host): %v", err)
	}
	mgr.Registry().Reconcile(context.Background())

	svcOwner, ok := mgr.Registry().LookupService("network.proxy.provider")
	if !ok || svcOwner != "reims.proxy.host" {
		t.Fatalf("LookupService(network.proxy.provider) = (%v, %v), want reims.proxy.host", svcOwner, ok)
	}

	// Invoke live JSON-RPC commands across stdio against the compiled sidecar process.
	statusRaw, err := mgr.Registry().InvokeCommand(context.Background(), "reims.proxy.host", "status", nil)
	if err != nil {
		t.Fatalf("live sidecar command status: %v", err)
	}
	statusMap := statusRaw.(map[string]any)
	if _, ok := statusMap["config"]; !ok {
		t.Fatalf("unexpected live status payload: %+v", statusMap)
	}

	impRaw, err := mgr.Registry().InvokeCommand(context.Background(), "reims.proxy.host", "import_subscription", map[string]any{
		"name":    "Live IPC Sub",
		"content": "vless://u-live@us.example.com:443?security=tls&sni=us.example.com#🇺🇸 Live US Node",
	})
	if err != nil {
		t.Fatalf("live sidecar command import_subscription: %v", err)
	}
	nodes := impRaw.(map[string]any)["nodes"].([]any)
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node via live sidecar IPC, got %d", len(nodes))
	}
}
