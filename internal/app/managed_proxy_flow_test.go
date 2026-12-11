package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/managedproxy"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/Nwflower/reims-go/internal/proxybridge"
)

func TestResolveProxyRuntimeConfigBuiltInManagedProxyPrecedenceAndIsolation(t *testing.T) {
	app, mgr := newTestProxyPluginApp(t)
	dataRoot := app.managedProxyDataRoot()
	vmGlobal := "mac-global"
	vmDedicated := "mac-dedicated"
	vmOverride := "mac-manual-override"

	if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
		"proxy_type":       "socks5",
		"proxy_host":       "127.0.0.1",
		"proxy_port":       7890,
		"egress_gate_mode": "enforce",
	}); err != nil {
		t.Fatal(err)
	}

	// Inactive built-in managed proxy -> falls back to global manual settings.
	cfg, err := app.resolveProxyRuntimeConfigReadOnly(vmGlobal)
	if err != nil || cfg.Port != 7890 {
		t.Fatalf("inactive managed proxy got (%+v, %v), want port 7890", cfg, err)
	}

	// Activate built-in managed proxy store with global + per-VM dedicated route.
	s := managedproxy.DefaultStore()
	raw := "proxies:\n  - name: US-A\n    type: socks5\n    server: 198.51.100.1\n    port: 1080\n  - name: JP-B\n    type: socks5\n    server: 198.51.100.2\n    port: 1080\n"
	if _, err := s.ImportWithPruned("TestSub", "", []byte(raw), "s1", 0, ""); err != nil {
		t.Fatal(err)
	}
	usID := s.Sources[0].Nodes[0].ID
	jpID := s.Sources[0].Nodes[1].ID
	if err := s.SetRouteHops([]managedproxy.RouteHop{{NodeID: usID}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVMRouteHops(vmDedicated, []managedproxy.RouteHop{{NodeID: jpID}}); err != nil {
		t.Fatal(err)
	}
	s.Port = 18896
	s.AutoPort = false
	s.Active = true
	if err := s.Save(dataRoot); err != nil {
		t.Fatal(err)
	}

	// Before core binary exists, active built-in proxy MUST fail closed rather than falling back to 7890.
	if _, err := app.resolveProxyRuntimeConfigReadOnly(vmGlobal); err == nil {
		t.Fatal("expected missing core binary to fail closed")
	}

	// Install dummy executable in dataRoot/proxy-core/mihomo.exe (read-only resolve does not execute it).
	coreBin := managedproxy.CoreBinaryPath(dataRoot)
	if err := os.MkdirAll(filepath.Dir(coreBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coreBin, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgGlobal, err := app.resolveProxyRuntimeConfigReadOnly(vmGlobal)
	if err != nil {
		t.Fatalf("resolve global managed proxy: %v", err)
	}
	if cfgGlobal.Host != "127.0.0.1" || cfgGlobal.Port != 18896 || cfgGlobal.Username != "reims" || cfgGlobal.Password != s.Auth {
		t.Fatalf("unexpected global managed cfg: %+v", cfgGlobal)
	}

	cfgDed, err := app.resolveProxyRuntimeConfigReadOnly(vmDedicated)
	if err != nil {
		t.Fatalf("resolve dedicated VM managed proxy: %v", err)
	}
	if !strings.HasPrefix(cfgDed.Username, "vm-") || cfgDed.Username == cfgGlobal.Username || cfgDed.Password == cfgGlobal.Password {
		t.Fatalf("dedicated VM must use isolated IN-USER credentials, got %+v", cfgDed)
	}

	// Per-VM manual override supersedes built-in managed proxy.
	ovKey := driver.NewVMRef(driver.BuiltinReimsMacOSDriverID, vmOverride).Key()
	if err := mgr.SetSettings(builtin.IDProxyBridge, ovKey, map[string]any{
		"override_enabled": true,
		"proxy_type":       "http",
		"proxy_host":       "10.0.0.9",
		"proxy_port":       8080,
	}); err != nil {
		t.Fatal(err)
	}
	cfgOv, err := app.resolveProxyRuntimeConfigReadOnly(vmOverride)
	if err != nil {
		t.Fatalf("resolve manual override: %v", err)
	}
	if cfgOv.ProxyType != "http" || cfgOv.Host != "10.0.0.9" || cfgOv.Port != 8080 {
		t.Fatalf("per-VM manual override failed to take precedence: %+v", cfgOv)
	}

	// Open an isolated bridge for vmGlobal and verify onManagedProxyStopped revokes lease cleanly.
	sock := shortProxySockPath(t)
	bridge, err := app.ensureProxyBridgeWithOptions(vmGlobal, "", "", "52:54:00:cc:dd:ee", sock, cfgGlobal, true)
	if err != nil {
		t.Fatalf("open bridge: %v", err)
	}
	defer bridge.Close()
	app.onManagedProxyStopped("managed_proxy_stopped")
	blocked, reason := bridge.GateStatus()
	if !blocked || reason != "managed_proxy_stopped" {
		t.Fatalf("expected bridge gate blocked after onManagedProxyStopped, got (%v, %q)", blocked, reason)
	}
	report, err := app.GetVMProxyEgressStatus(vmGlobal)
	if err != nil || report.LeaseOpen || report.Overall != egressguard.VerdictFail || report.LeaseRevokedReason != "managed_proxy_stopped" {
		t.Fatalf("unexpected egress report after stop: %+v err=%v", report, err)
	}
	if err := proxybridge.ValidateRuntimeConfig(cfgGlobal); err != nil {
		t.Fatal(err)
	}
}
