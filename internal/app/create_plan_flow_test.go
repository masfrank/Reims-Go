package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
)

func TestAppGetCreatePlanRejectsUnsupportedDriver(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	_, err := a.GetCreatePlan(CreatePlanRequest{DriverID: driver.BuiltinStambhaDriverID})
	var coded *i18n.CodedError
	if !errors.As(err, &coded) || coded.Code != "E_CREATE_PLAN_UNSUPPORTED_DRIVER" {
		t.Fatalf("err = %v, want E_CREATE_PLAN_UNSUPPORTED_DRIVER", err)
	}
}

func TestAppGetCreatePlanReadOnlyAndDeterministic(t *testing.T) {
	dataRoot := filepath.Join(t.TempDir(), "fresh-root")
	a := &App{
		cfg: &config.Config{
			DataRoot: dataRoot,
			Locale:   i18n.ZhCN,
		},
		lastVMs: []driver.VMListItem{
			{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "stopped"},
		},
		lastVMsAt: time.Now(),
	}

	gpu := &host.GPUInfo{Name: "NVIDIA GeForce RTX 4080", Kind: host.GPUDiscrete, VulkanVersion: "1.3"}
	disp := &host.DisplayInfo{Width: 2560, Height: 1440, ScalePct: 125, Primary: true}

	plan, err := a.getCreatePlan(CreatePlanRequest{}, createPlanDeps{
		inspectHost: func(string) host.Report {
			return host.Report{
				LogicalCPUs:    16,
				TotalRAMGB:     32,
				CommitAvailGB:  24,
				RecommendedGPU: gpu,
				PrimaryDisplay: disp,
			}
		},
		runtimeCaps: func(*config.Config) (bool, bool) { return true, true },
		existingVMNames: func(ctx context.Context, cfg config.Config) []string {
			return a.createPlanExistingVMNames(ctx, cfg)
		},
	})
	if err != nil {
		t.Fatalf("getCreatePlan: %v", err)
	}
	if plan.RecommendedName != "macos-tahoe-2" {
		t.Fatalf("recommended_name = %q, want macos-tahoe-2", plan.RecommendedName)
	}
	if plan.CPUs != 8 || plan.Memory != "16G" || plan.Graphics != "reims-vgpu" || !plan.AutoResolution {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if plan.NetworkMode != "off" || plan.Network {
		t.Fatalf("offline network = (%q, %v)", plan.NetworkMode, plan.Network)
	}
	if plan.Capture == nil || *plan.Capture {
		t.Fatalf("capture = %v, want pointer to false", plan.Capture)
	}
	if _, err := os.Stat(dataRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GetCreatePlan must be read-only and not create %s (stat err=%v)", dataRoot, err)
	}

	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal plan: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal plan: %v", err)
	}
	for _, wantKey := range []string{
		"source_mode", "macos_version", "recommended_name", "cpus", "memory",
		"disk_size", "disk_controller", "graphics", "gpu", "resolution",
		"auto_resolution", "network_mode", "network", "guest_lang",
		"displays", "borderless", "audio", "logs", "ssh_port", "capture",
	} {
		if _, ok := fields[wantKey]; !ok {
			t.Errorf("JSON missing expected key %q: %s", wantKey, string(raw))
		}
	}
}

func TestAppGetCreatePlanInvalidSourceAndVersion(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	_, err := a.getCreatePlan(CreatePlanRequest{SourceMode: "bad"}, createPlanDeps{})
	var coded *i18n.CodedError
	if !errors.As(err, &coded) || coded.Code != "E_CREATE_PLAN_INVALID_SOURCE" {
		t.Fatalf("invalid source err = %v, want E_CREATE_PLAN_INVALID_SOURCE", err)
	}

	_, err = a.getCreatePlan(CreatePlanRequest{SourceMode: "apple", MacOSVersion: "not-a-macos"}, createPlanDeps{})
	coded = nil
	if !errors.As(err, &coded) || coded.Code != "E_CREATE_PLAN_INVALID_VERSION" {
		t.Fatalf("invalid version err = %v, want E_CREATE_PLAN_INVALID_VERSION", err)
	}
}
