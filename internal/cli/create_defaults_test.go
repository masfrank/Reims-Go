package cli

import (
	"flag"
	"strings"
	"testing"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/vmstart"
)

func parseMacOSCreateTestFlags(t *testing.T, loc i18n.Locale, args []string) (macOSCreateOptions, bool) {
	t.Helper()
	fs := flag.NewFlagSet("vm create", flag.ContinueOnError)
	dir := fs.String("dir", "", "")
	cpus := fs.Int("cpus", 8, "")
	mem := fs.String("memory", "16G", "")
	diskSize := fs.String("disk-size", "128G", "")
	disk := fs.String("disk", "", "")
	gpu := fs.String("gpu", "auto", "")
	start := fs.Bool("start", false, "")
	macFlags := registerMacOSCreateFlags(fs, loc)
	if err := fs.Parse(args); err != nil {
		t.Fatalf("parse flags %v: %v", args, err)
	}
	if fs.NArg() < 1 {
		t.Fatalf("missing VM name in %v", args)
	}
	return macFlags.options(fs, fs.Arg(0), *dir, *cpus, *mem, *diskSize, *disk, *gpu), *start
}

func TestCLIResolveMacOSCreateOptsLegacyPreserved(t *testing.T) {
	in, start := parseMacOSCreateTestFlags(t, i18n.EnUS, []string{"--start", "my-vm"})
	if !start {
		t.Fatal("expected --start=true to be preserved")
	}
	opts, err := resolveMacOSCreateOpts(in, host.Report{LogicalCPUs: 4, TotalRAMGB: 8}, i18n.EnUS, true, true)
	if err != nil {
		t.Fatalf("resolveMacOSCreateOpts: %v", err)
	}
	if opts.CPUs != 8 || opts.Memory != "16G" || opts.DiskSize != "128G" || opts.MacOS != "tahoe" {
		t.Fatalf("legacy defaults altered: %+v", opts)
	}
	if opts.AutoResolution != nil || opts.Graphics != "" || opts.Resolution != "" {
		t.Fatalf("legacy mode should not inject recommended display fields: %+v", opts)
	}
	if opts.Logs == nil || !*opts.Logs || opts.Capture == nil || *opts.Capture {
		t.Fatalf("legacy logs/capture altered: logs=%v capture=%v", opts.Logs, opts.Capture)
	}
	if opts.GuestLang != "en-US:0" {
		t.Fatalf("guest_lang = %q, want en-US:0", opts.GuestLang)
	}
}

func TestCLIResolveMacOSCreateOptsRecommendedAndExplicitOverrides(t *testing.T) {
	gpu := &host.GPUInfo{Name: "NVIDIA GeForce RTX 4070", Kind: host.GPUDiscrete, VulkanVersion: "1.3"}
	disp := &host.DisplayInfo{Width: 3840, Height: 2160, ScalePct: 150, Primary: true}
	rep := host.Report{
		LogicalCPUs:    8,
		TotalRAMGB:     16,
		CommitAvailGB:  14,
		RecommendedGPU: gpu,
		PrimaryDisplay: disp,
	}

	in, start := parseMacOSCreateTestFlags(t, i18n.ZhCN, []string{
		"--defaults=recommended",
		"--logs=false",
		"--guest-lang=",
		"--cpus=6",
		"--start",
		"rec-vm",
	})
	if !start {
		t.Fatal("expected --start=true to be preserved with --defaults=recommended")
	}
	opts, err := resolveMacOSCreateOpts(in, rep, i18n.ZhCN, true, true)
	if err != nil {
		t.Fatalf("resolveMacOSCreateOpts: %v", err)
	}
	if opts.CPUs != 6 {
		t.Fatalf("explicit --cpus=6 was overridden: got %d", opts.CPUs)
	}
	if opts.Memory != "8G" {
		t.Fatalf("recommended memory = %q, want 8G", opts.Memory)
	}
	if opts.Graphics != "reims-vgpu" || opts.AutoResolution == nil || !*opts.AutoResolution || opts.Resolution == "" {
		t.Fatalf("recommended display = (%q, %v, %q)", opts.Graphics, opts.AutoResolution, opts.Resolution)
	}
	if opts.Logs == nil || *opts.Logs {
		t.Fatalf("explicit --logs=false was overridden: got %v", opts.Logs)
	}
	if opts.GuestLang != "" {
		t.Fatalf("explicit --guest-lang= was overridden: got %q", opts.GuestLang)
	}
	if opts.Network == nil || !*opts.Network || opts.NetworkMode != "nat" {
		t.Fatalf("CLI recommended online create network = (%v, %q), want (true, nat)", opts.Network, opts.NetworkMode)
	}
	if opts.Capture == nil || *opts.Capture {
		t.Fatalf("capture = %v, want pointer to false", opts.Capture)
	}

	vmDir := t.TempDir()
	if err := persistCLIAutoResolution(vmDir, opts); err != nil {
		t.Fatalf("persistCLIAutoResolution: %v", err)
	}
	if cfg := vmstart.ReadVMDisplay(vmDir); !cfg.AutoResolution {
		t.Fatalf("expected auto_resolution=true to be persisted, got %+v", cfg)
	}
}

func TestCLIResolveMacOSCreateOptsRecommendedNoGPUDoesNotPersistAutoResolution(t *testing.T) {
	in, _ := parseMacOSCreateTestFlags(t, i18n.EnUS, []string{"--defaults=recommended", "sw-vm"})
	opts, err := resolveMacOSCreateOpts(in, host.Report{LogicalCPUs: 16, TotalRAMGB: 32}, i18n.EnUS, false, false)
	if err != nil {
		t.Fatalf("resolveMacOSCreateOpts: %v", err)
	}
	if opts.Graphics != "vmware-svga" || opts.AutoResolution == nil || *opts.AutoResolution {
		t.Fatalf("without GPU expected vmware-svga and auto_resolution=false, got (%q, %v)", opts.Graphics, opts.AutoResolution)
	}
	if opts.Capture != nil {
		t.Fatalf("expected nil capture when unsupported, got %v", *opts.Capture)
	}

	vmDir := t.TempDir()
	if err := persistCLIAutoResolution(vmDir, opts); err != nil {
		t.Fatalf("persistCLIAutoResolution: %v", err)
	}
	if cfg := vmstart.ReadVMDisplay(vmDir); cfg.AutoResolution {
		t.Fatalf("expected auto_resolution=false for vmware-svga, got %+v", cfg)
	}
}

func TestCLIResolveMacOSCreateOptsInvalidDefaultsValue(t *testing.T) {
	in, _ := parseMacOSCreateTestFlags(t, i18n.EnUS, []string{"--defaults=turbo", "bad-vm"})
	_, err := resolveMacOSCreateOpts(in, host.Report{}, i18n.EnUS, false, false)
	if err == nil || !strings.Contains(err.Error(), "recommended") {
		t.Fatalf("expected invalid --defaults error, got %v", err)
	}
}
