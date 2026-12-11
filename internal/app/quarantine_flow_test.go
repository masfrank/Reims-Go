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

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/i18n"
	vmlifecycle "github.com/Nwflower/reims-go/internal/lifecycle"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
)

func TestQuarantineConfirmationAndBatchRestoreLifecycle(t *testing.T) {
	const driverID = driver.BuiltinReimsMacOSDriverID
	app, mgr := newTestProxyPluginApp(t)
	vm := folderTestVM(t, t.TempDir())
	if err := os.WriteFile(filepath.Join(vm.Directory, ".reims-go-network.json"), []byte(`{"version":1,"mode":"proxy"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	drv := &appSecondDriver{id: driverID, vms: []driver.VMInfo{{
		Name:      vm.Name,
		DriverID:  driverID,
		Directory: vm.Directory,
		State:     "running",
	}}}

	r := plugin.NewRegistry(nil)
	_ = r.Register(plugin.PluginDef{
		Manifest: plugin.Manifest{ID: "test.q", Version: "1.0.0"}, Source: plugin.SourceBuiltin, Desired: true,
		Activate: func(_ context.Context, scope *plugin.Scope) error {
			r.RegisterGuestDriver(scope, driverID, drv)
			return nil
		},
	})
	r.Reconcile(context.Background())

	srv := guesttools.NewTransportServer(nil)
	port, err := srv.Start(-1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	app.lifecycleSvc = vmlifecycle.New(r, driver.NewRouter(r, nil), nil)
	app.guestTools = srv
	srv.SetQuarantineResultHandler(app.handleGuestQuarantineResult)

	cfg, err := guesttools.LoadOrCreateVMConfig(vm.Directory, vm.Name, t.TempDir(), port)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DriverID = driverID
	_ = guesttools.SaveVMConfig(vm.Directory, cfg)
	_ = app.registerGuestToolsConfig(srv, vm.Directory, cfg)

	// Mark guest connected at v25.
	sReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/status", port), bytes.NewBufferString(`{"agent_version":25}`))
	sReq.Header.Set("Authorization", "Bearer "+cfg.Token)
	sRes, err := http.DefaultClient.Do(sReq)
	if err != nil {
		t.Fatal(err)
	}
	sRes.Body.Close()

	// 1. Transfer metadata scrubbing flag follows transfer_scrub_metadata setting.
	view, err := app.GetVMQuarantineLedger(vm.Name)
	if err != nil || !view.ScrubMetadataEnabled || !view.GuestConnected {
		t.Fatalf("GetVMQuarantineLedger = (%+v, %v)", view, err)
	}
	_ = mgr.SetSettings(builtin.IDProxyBridge, "", map[string]any{"transfer_scrub_metadata": false})
	view2, _ := app.GetVMQuarantineLedger(vm.Name)
	if view2.ScrubMetadataEnabled {
		t.Fatal("expected ScrubMetadataEnabled=false when setting is disabled")
	}

	// 2. Rejects unconfirmed quarantine or restore calls cleanly.
	_, err = app.RunVMQuarantine(vm.Name, []string{"claude_cli_cache"}, false)
	var coded *i18n.CodedError
	if !errors.As(err, &coded) || coded.Code != "E_NETWORK_QUARANTINE_CONFIRM_REQUIRED" {
		t.Fatalf("expected E_NETWORK_QUARANTINE_CONFIRM_REQUIRED, got %v", err)
	}

	// 3. Simulated guest polling /v1/config and posting quarantine receipt then restore receipt.
	donePoll := make(chan struct{}, 2)
	go func() {
		for round := 0; round < 2; round++ {
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/v1/config", port), nil)
				req.Header.Set("Authorization", "Bearer "+cfg.Token)
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					time.Sleep(15 * time.Millisecond)
					continue
				}
				var c struct {
					JobID  string `json:"quarantine_job_id"`
					Action string `json:"quarantine_action"`
					Batch  string `json:"quarantine_batch_id"`
				}
				_ = json.NewDecoder(res.Body).Decode(&c)
				res.Body.Close()
				if c.JobID == "" {
					time.Sleep(15 * time.Millisecond)
					continue
				}
				status := "quarantined"
				if c.Action == "restore" {
					status = "restored"
				}
				body := fmt.Sprintf(`{"job_id":%q,"action":%q,"batch_id":%q,"status":%q,"items":[{"category":"claude_cli_cache","rel_path":".claude/cache","quarantined_path":".reims-quarantine/%s/claude_cli_cache/1","size_bytes":1024}]}`,
					c.JobID, c.Action, c.Batch, status, c.Batch)
				pr, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/v1/quarantine-result", port), bytes.NewBufferString(body))
				pr.Header.Set("Authorization", "Bearer "+cfg.Token)
				pres, perr := http.DefaultClient.Do(pr)
				if perr == nil {
					pres.Body.Close()
				}
				donePoll <- struct{}{}
				break
			}
		}
	}()

	batch, err := app.RunVMQuarantine(vm.Name, []string{"claude_cli_cache"}, true)
	if err != nil || batch.Status != "quarantined" || batch.ItemCount != 1 {
		t.Fatalf("RunVMQuarantine = (%+v, %v)", batch, err)
	}
	<-donePoll

	restored, err := app.RestoreVMQuarantineBatch(vm.Name, batch.BatchID, true)
	if err != nil || restored.Status != "restored" || !restored.Items[0].Restored {
		t.Fatalf("RestoreVMQuarantineBatch = (%+v, %v)", restored, err)
	}
	<-donePoll
}
