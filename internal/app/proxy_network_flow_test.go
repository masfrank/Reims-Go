package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/Nwflower/reims-go/internal/proxybridge"
)

func newTestProxyPluginApp(t *testing.T) (*App, *plugin.Manager) {
	t.Helper()
	root := t.TempDir()
	mgr, err := plugin.NewManager(plugin.ManagerOptions{DataRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Close() })
	if err := builtin.RegisterAll(mgr.Registry(), builtin.HostCallbacks{}, mgr.DesiredFor); err != nil {
		t.Fatal(err)
	}
	mgr.Registry().Reconcile(t.Context())
	app := &App{
		cfg:       &config.Config{DataRoot: root},
		pluginMgr: mgr,
	}
	return app, mgr
}

func shortProxySockPath(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	p := filepath.Join(d, "p.sock")
	if len(p) <= 95 {
		return p
	}
	t.Chdir(d)
	return "p.sock"
}

func TestResolveProxyRuntimeConfigAndPasswordInheritance(t *testing.T) {
	app, mgr := newTestProxyPluginApp(t)
	vmName := "mac-dev"
	vmKeyStr := driver.NewVMRef(driver.BuiltinReimsMacOSDriverID, vmName).Key()

	// Configure global defaults with secret password.
	if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
		"proxy_type":     "socks5",
		"proxy_host":     "127.0.0.1",
		"proxy_port":     7890,
		"proxy_username": "guser",
		"proxy_password": "gpass",
		"dns_mode":       "doh",
	}); err != nil {
		t.Fatal(err)
	}

	// Without override_enabled, VM uses global settings & password.
	cfg, err := app.resolveProxyRuntimeConfig(vmName)
	if err != nil {
		t.Fatalf("resolve global: %v", err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 7890 || cfg.Password != "gpass" || cfg.DNSMode != "doh" {
		t.Fatalf("unexpected global cfg: %+v", cfg)
	}

	// Enable override WITHOUT changing host/port or setting password -> inherits global password.
	if err := mgr.SetSettings(builtin.IDProxyBridge, vmKeyStr, map[string]any{
		"override_enabled": true,
		"dns_mode":         "fake_ip",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = app.resolveProxyRuntimeConfig(vmName)
	if err != nil {
		t.Fatalf("resolve same-host override: %v", err)
	}
	if cfg.DNSMode != "fake_ip" || cfg.Password != "gpass" {
		t.Fatalf("same-host override = %+v, want fake_ip + inherited global password", cfg)
	}

	// Explicitly clear VM password ("") while host/port unchanged -> MUST clear to empty (NO global password).
	if err := mgr.SetSettings(builtin.IDProxyBridge, vmKeyStr, map[string]any{
		"proxy_password": "",
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = app.resolveProxyRuntimeConfig(vmName)
	if err != nil {
		t.Fatalf("resolve explicit empty password: %v", err)
	}
	if cfg.Password != "" {
		t.Fatalf("explicitly cleared VM password leaked global secret: %q", cfg.Password)
	}

	// Change proxy_host on a fresh VM without ever setting proxy_password -> MUST NOT inherit global password.
	vmOther := "mac-other"
	vmOtherKey := driver.NewVMRef(driver.BuiltinReimsMacOSDriverID, vmOther).Key()
	if err := mgr.SetSettings(builtin.IDProxyBridge, vmOtherKey, map[string]any{
		"override_enabled": true,
		"proxy_host":       "10.8.8.8",
	}); err != nil {
		t.Fatal(err)
	}
	cfgOther, err := app.resolveProxyRuntimeConfig(vmOther)
	if err != nil {
		t.Fatalf("resolve changed-host override: %v", err)
	}
	if cfgOther.Host != "10.8.8.8" || cfgOther.Password != "" {
		t.Fatalf("changed host unexpectedly inherited global password: %+v", cfgOther)
	}
}

func TestProxyBridgeLiveHotSwitchAndCloseLifecycle(t *testing.T) {
	app, mgr := newTestProxyPluginApp(t)
	vmName := "mac-live"
	vmKeyStr := driver.NewVMRef(driver.BuiltinReimsMacOSDriverID, vmName).Key()

	if err := mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{
		"proxy_type":       "socks5",
		"proxy_host":       "127.0.0.1",
		"proxy_port":       7890,
		"dns_mode":         "doh",
		"egress_gate_mode": "off",
	}); err != nil {
		t.Fatal(err)
	}

	sock := shortProxySockPath(t)
	initCfg, err := app.resolveProxyRuntimeConfig(vmName)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := app.ensureProxyBridgeWithOptions(vmName, "", "", "52:54:00:aa:bb:cc", sock, initCfg, false)
	if err != nil {
		t.Fatalf("ensureProxyBridgeWithOptions: %v", err)
	}

	// Calling ensureProxyBridgeWithOptions again with identical socket/MAC updates in place rather than reopening.
	sameBridge, err := app.ensureProxyBridgeWithOptions(vmName, "", "", "52:54:00:aa:bb:cc", sock, initCfg, false)
	if err != nil || sameBridge != bridge {
		t.Fatalf("expected same bridge instance reused, got (%v, %v)", sameBridge == bridge, err)
	}

	// Simulate UI VM setting override change -> triggers hot-switch via onProxySettingsChanged.
	if err := mgr.SetSettings(builtin.IDProxyBridge, vmKeyStr, map[string]any{
		"override_enabled": true,
		"dns_mode":         "fake_ip",
		"proxy_port":       10808,
	}); err != nil {
		t.Fatal(err)
	}
	app.onProxySettingsChanged(vmKeyStr)
	if got := bridge.Config().Runtime; got.DNSMode != "fake_ip" || got.Port != 10808 {
		t.Fatalf("hot-switch did not update running bridge config: %+v", got)
	}

	// closeProxyBridges marks stopped and closes active bridges; subsequent open must fail-closed.
	app.closeProxyBridges()
	if _, err := app.ensureProxyBridgeWithOptions(vmName, "", "", "52:54:00:aa:bb:cc", sock, initCfg, false); err == nil {
		t.Fatal("expected fail-closed error when opening proxy bridge after closeProxyBridges")
	}
	if err := proxybridge.ValidateRuntimeConfig(initCfg); err != nil {
		t.Fatal(err)
	}
}

func TestDisableSavedHostDNSForProxyNoDeadlockAndEnforcesIsolation(t *testing.T) {
	app, _ := newTestProxyPluginApp(t)
	srv := guesttools.NewTransportServer(nil)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })
	app.guestTools = srv

	vmName := "mac-dns-proxy"
	vmDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vmDir, "vm.toml"), []byte("[vm]\nname = \"mac-dns-proxy\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vmDir, ".reims-go-network.json"), []byte(`{"version":1,"mode":"proxy"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := guesttools.LoadOrCreateVMConfig(vmDir, vmName, t.TempDir(), port)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DriverID = driver.BuiltinReimsMacOSDriverID
	cfg.HostDNSEnabled = true
	if err := guesttools.SaveVMConfig(vmDir, cfg); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		app.disableSavedHostDNSForProxy(vmName, vmDir)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("disableSavedHostDNSForProxy deadlocked")
	}

	updated, ok := guesttools.ReadVMConfig(vmDir)
	if !ok || updated.HostDNSEnabled || updated.GuestTimezone != "egress" {
		t.Fatalf("expected HostDNSEnabled=false and GuestTimezone=egress, got (%+v, %v)", updated, ok)
	}
}
