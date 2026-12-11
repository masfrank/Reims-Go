package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/guestenv"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/i18n"
	vmlifecycle "github.com/Nwflower/reims-go/internal/lifecycle"
	"github.com/Nwflower/reims-go/internal/plugin"
)

func TestProxyGuestEnvIsolationSyncAndAudit(t *testing.T) {
	const driverID = driver.BuiltinReimsMacOSDriverID
	vm := folderTestVM(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(vm.Directory, ".reims-go-network.json"), []byte(`{"version":1,"mode":"proxy"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := egressguard.SaveState(vm.Directory, egressguard.VMState{
		Version:  1,
		PinnedIP: "198.51.100.10",
		LastExit: &egressguard.ExitSnapshot{IP: "198.51.100.10", Country: "US", ObservedAt: time.Now().UnixMilli()},
	}); err != nil {
		t.Fatal(err)
	}

	drv := &appSecondDriver{id: driverID, vms: []driver.VMInfo{{
		Name:      vm.Name,
		DriverID:  driverID,
		Directory: vm.Directory,
		State:     "running",
	}}}
	reg := plugin.NewRegistry(nil)
	if err := reg.Register(plugin.PluginDef{
		Manifest: plugin.Manifest{ID: "test.guestenv", Version: "1.0.0"}, Source: plugin.SourceBuiltin, Desired: true,
		Activate: func(_ context.Context, scope *plugin.Scope) error {
			reg.RegisterGuestDriver(scope, driverID, drv)
			return nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	reg.Reconcile(context.Background())

	srv := guesttools.NewTransportServer(nil)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	a := &App{
		cfg:          &config.Config{DataRoot: t.TempDir()},
		guestTools:   srv,
		lifecycleSvc: vmlifecycle.New(reg, driver.NewRouter(reg, nil), nil),
	}
	cfg, err := guesttools.LoadOrCreateVMConfig(vm.Directory, vm.Name, t.TempDir(), port)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DriverID = driverID
	cfg.GuestTimezone = ""
	if err := guesttools.SaveVMConfig(vm.Directory, cfg); err != nil {
		t.Fatal(err)
	}
	if err := a.registerGuestToolsConfig(srv, vm.Directory, cfg); err != nil {
		t.Fatal(err)
	}

	// 1. Proxy VM rejects setting host timezone explicitly or implicitly.
	for _, hostSetting := range []string{"host", ""} {
		_, err := a.SetVMTimezone(driverID, vm.Name, hostSetting)
		var coded *i18n.CodedError
		if !errors.As(err, &coded) || coded.Code != "E_NETWORK_TIMEZONE_HOST_PROXY_CONFLICT" {
			t.Fatalf("SetVMTimezone(%q) on proxy VM = %v, want E_NETWORK_TIMEZONE_HOST_PROXY_CONFLICT", hostSetting, err)
		}
	}

	// 2. GetVMTimezone reports egress mode aligned to US -> America/Los_Angeles (never host TZ).
	tzSt, err := a.GetVMTimezone(driverID, vm.Name)
	if err != nil || tzSt.Mode != "egress" || tzSt.EffectiveTimezone != "America/Los_Angeles" {
		t.Fatalf("GetVMTimezone(proxy) = (%+v, %v)", tzSt, err)
	}

	// 3. Live /v1/config serves America/Los_Angeles + en_US + en-US,en.
	cfgReq, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
	cfgReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	cfgRes, err := http.DefaultClient.Do(cfgReq)
	if err != nil {
		t.Fatal(err)
	}
	var liveCfg struct {
		Timezone     string `json:"timezone"`
		EnvLocale    string `json:"env_locale"`
		EnvLanguages string `json:"env_languages"`
	}
	_ = json.NewDecoder(cfgRes.Body).Decode(&liveCfg)
	cfgRes.Body.Close()
	if liveCfg.Timezone != "America/Los_Angeles" || liveCfg.EnvLocale != "en_US" || liveCfg.EnvLanguages != "en-US,en" {
		t.Fatalf("live /v1/config = %+v", liveCfg)
	}

	// 4. Report drifted telemetry -> fail + DriftDetected, then report aligned -> pass.
	post := func(payload string) {
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/env-audit", port), bytes.NewBufferString(payload))
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	// Mark guest connected & updated agent version via /v1/status.
	statusReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/status", port),
		bytes.NewBufferString(`{"agent_version":24,"timezone_helper_ready":true,"timezone_applied":"Asia/Shanghai"}`))
	statusReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	statusRes, err := http.DefaultClient.Do(statusReq)
	if err != nil {
		t.Fatal(err)
	}
	statusRes.Body.Close()

	nowSec := time.Now().Unix()
	post(fmt.Sprintf(`{"agent_version":24,"guest_unix_sec":%d,"timezone":"Asia/Shanghai","locale":"zh_CN","languages":["zh-Hans-CN","en"],"chinese_fonts":["SimHei.ttf"],"keyboards":["com.apple.inputmethod.SCIM.ITABC"],"env_leaks":["env:ANTHROPIC_BASE_URL"],"tool_versions":[{"name":"claude","paths":["/opt/homebrew/bin/claude","~/.local/bin/claude"],"versions":["1.0.0"]}]}`, nowSec))

	drifted, err := a.GetVMGuestEnvAudit(vm.Name)
	if err != nil || drifted.Overall != guestenv.VerdictFail || !drifted.DriftDetected {
		t.Fatalf("expected fail + drift on drifted telemetry, got (%+v, %v)", drifted, err)
	}

	// 5. SyncVMGuestEnv migrates saved "" timezone to "egress" and re-applies policy.
	_, err = a.SyncVMGuestEnv(vm.Name)
	if err != nil {
		t.Fatalf("SyncVMGuestEnv: %v", err)
	}
	stored, _, _ := guesttools.ReadVMConfigStrict(vm.Directory)
	if stored.GuestTimezone != "egress" {
		t.Fatalf("expected SyncVMGuestEnv to migrate timezone to egress, got %q", stored.GuestTimezone)
	}

	post(fmt.Sprintf(`{"agent_version":24,"guest_unix_sec":%d,"timezone":"America/Los_Angeles","locale":"en_US","languages":["en-US","en"],"keyboards":["com.apple.keylayout.ABC"]}`, time.Now().Unix()))
	aligned, err := a.GetVMGuestEnvAudit(vm.Name)
	if err != nil || aligned.Overall != guestenv.VerdictPass || aligned.DriftDetected {
		t.Fatalf("expected aligned audit pass, got (%+v, %v)", aligned, err)
	}
}
