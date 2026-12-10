package reims

import (
	"errors"
	"testing"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
)

func TestBuildCreatePlanDefaultsAndHardwareRules(t *testing.T) {
	gpu := &host.GPUInfo{Name: "NVIDIA GeForce RTX 4070", Kind: host.GPUDiscrete, VulkanVersion: "1.3"}
	display := &host.DisplayInfo{Width: 3840, Height: 2160, ScalePct: 150, Primary: true}

	plan, err := BuildCreatePlan(CreatePlanInput{
		Host: host.Report{
			LogicalCPUs:    16,
			TotalRAMGB:     32,
			CommitAvailGB:  28,
			RecommendedGPU: gpu,
			PrimaryDisplay: display,
		},
		Locale:             i18n.ZhCN,
		FixedModeSupported: true,
		CaptureSupported:   true,
	})
	if err != nil {
		t.Fatalf("BuildCreatePlan: %v", err)
	}
	if plan.SourceMode != "offline" || plan.MacOSVersion != "tahoe" || plan.RecommendedName != "macos-tahoe" {
		t.Fatalf("identity = (%q, %q, %q)", plan.SourceMode, plan.MacOSVersion, plan.RecommendedName)
	}
	if plan.CPUs != 8 || plan.Memory != "16G" || plan.DiskSize != "128G" || plan.DiskController != "nvme" {
		t.Fatalf("compute/disk = (%d, %q, %q, %q)", plan.CPUs, plan.Memory, plan.DiskSize, plan.DiskController)
	}
	if plan.Graphics != "reims-vgpu" || plan.GPU != "auto" || !plan.AutoResolution || plan.Resolution == "" {
		t.Fatalf("graphics = (%q, %q, %v, %q)", plan.Graphics, plan.GPU, plan.AutoResolution, plan.Resolution)
	}
	if plan.NetworkMode != "off" || plan.Network {
		t.Fatalf("offline network = (%q, %v), want (off, false)", plan.NetworkMode, plan.Network)
	}
	if plan.GuestLang != "zh-Hans:0" {
		t.Fatalf("guest_lang = %q, want zh-Hans:0", plan.GuestLang)
	}
	if plan.Displays != 1 || plan.Borderless || !plan.Audio || !plan.Logs || plan.SSHPort != 0 {
		t.Fatalf("fixed fields = %+v", plan)
	}
	if plan.Capture == nil || *plan.Capture {
		t.Fatalf("capture = %v, want pointer to false", plan.Capture)
	}
}

func TestBuildCreatePlanFallbackWithoutGPUAndLowHardware(t *testing.T) {
	plan, err := BuildCreatePlan(CreatePlanInput{
		SourceMode:   "apple",
		MacOSVersion: "Sequoia",
		Host: host.Report{
			LogicalCPUs:   2,
			TotalRAMGB:    8,
			CommitAvailGB: 6,
		},
		Locale:           i18n.EnUS,
		CaptureSupported: false,
	})
	if err != nil {
		t.Fatalf("BuildCreatePlan: %v", err)
	}
	if plan.CPUs != 2 {
		t.Fatalf("cpus = %d, want clamped 2", plan.CPUs)
	}
	if plan.Memory != "4G" {
		t.Fatalf("memory = %q, want 4G", plan.Memory)
	}
	if plan.Graphics != "vmware-svga" || plan.AutoResolution {
		t.Fatalf("graphics/auto_resolution = (%q, %v), want (vmware-svga, false)", plan.Graphics, plan.AutoResolution)
	}
	if plan.NetworkMode != "nat" || !plan.Network {
		t.Fatalf("apple network = (%q, %v), want (nat, true)", plan.NetworkMode, plan.Network)
	}
	if plan.MacOSVersion != "sequoia" || plan.RecommendedName != "macos-sequoia" {
		t.Fatalf("version/name = (%q, %q)", plan.MacOSVersion, plan.RecommendedName)
	}
	if plan.GuestLang != "en-US:0" {
		t.Fatalf("guest_lang = %q, want en-US:0", plan.GuestLang)
	}
	if plan.Capture != nil {
		t.Fatalf("capture = %v, want nil when unsupported", *plan.Capture)
	}
}

func TestBuildCreatePlanSourceModesAndNameCollision(t *testing.T) {
	diskPlan, err := BuildCreatePlan(CreatePlanInput{
		SourceMode:    "disk",
		ExistingNames: []string{"MACOS", "macos-2"},
		Host:          host.Report{LogicalCPUs: 8, TotalRAMGB: 16},
	})
	if err != nil {
		t.Fatalf("disk plan: %v", err)
	}
	if diskPlan.DiskSize != "" {
		t.Fatalf("disk_size = %q, want empty for disk source", diskPlan.DiskSize)
	}
	if diskPlan.MacOSVersion != "" || diskPlan.RecommendedName != "macos-3" {
		t.Fatalf("disk version/name = (%q, %q), want (\"\", \"macos-3\")", diskPlan.MacOSVersion, diskPlan.RecommendedName)
	}
	if diskPlan.NetworkMode != "nat" || !diskPlan.Network {
		t.Fatalf("disk network = (%q, %v), want (nat, true)", diskPlan.NetworkMode, diskPlan.Network)
	}
	if diskPlan.CPUs != 4 {
		t.Fatalf("8 logical CPUs -> cpus = %d, want 4", diskPlan.CPUs)
	}

	verPlan, err := BuildCreatePlan(CreatePlanInput{
		SourceMode:    "offline",
		MacOSVersion:  "26.7.3",
		ExistingNames: []string{"macos-tahoe"},
		Host:          host.Report{LogicalCPUs: 12, TotalRAMGB: 32},
	})
	if err != nil {
		t.Fatalf("numeric version plan: %v", err)
	}
	if verPlan.MacOSVersion != "26.7.3" || verPlan.RecommendedName != "macos-tahoe-2" || verPlan.CPUs != 8 {
		t.Fatalf("got version=%q name=%q cpus=%d, want 26.7.3, macos-tahoe-2 and 8", verPlan.MacOSVersion, verPlan.RecommendedName, verPlan.CPUs)
	}
}

func TestBuildCreatePlanValidationErrors(t *testing.T) {
	_, err := BuildCreatePlan(CreatePlanInput{SourceMode: "iso"})
	var coded *i18n.CodedError
	if !errors.As(err, &coded) || coded.Code != "E_CREATE_PLAN_INVALID_SOURCE" {
		t.Fatalf("invalid source err = %v, want E_CREATE_PLAN_INVALID_SOURCE", err)
	}

	for _, bad := range []string{"ubuntu", "9", "10.14", "tahoe/evil", "1.2.3.4"} {
		_, err := BuildCreatePlan(CreatePlanInput{MacOSVersion: bad})
		coded = nil
		if !errors.As(err, &coded) || coded.Code != "E_CREATE_PLAN_INVALID_VERSION" {
			t.Fatalf("bad version %q err = %v, want E_CREATE_PLAN_INVALID_VERSION", bad, err)
		}
	}

	for _, okVer := range []string{"", "tahoe", "sequoia", "sonoma", "ventura", "monterey", "big sur", "big-sur", "latest", "26", "26.7.3", "15.8.3", "10.15.7"} {
		if _, err := BuildCreatePlan(CreatePlanInput{MacOSVersion: okVer}); err != nil {
			t.Fatalf("valid version %q rejected: %v", okVer, err)
		}
	}
}
