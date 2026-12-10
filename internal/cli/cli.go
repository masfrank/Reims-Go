package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/dataroot"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/lifecycle"
	"github.com/Nwflower/reims-go/internal/netproxy"
	"github.com/Nwflower/reims-go/internal/plugin"
	rt "github.com/Nwflower/reims-go/internal/runtime"
	"github.com/Nwflower/reims-go/internal/version"
)

// Package cli is reims-go's command-line mode. The single reims-go.exe opens
// the desktop window when started without a command and runs this package
// when given one (see main.go); both share the internal/ packages.

// Main runs one command and returns the process exit code.
func Main(args []string) int {
	i18n.SetDetailRedactor(host.RedactText)
	loc, err := run(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %s\n", i18n.FormatCLIError(loc, err))
		return 1
	}
	return 0
}

// IsCommand reports whether args ask for command-line mode rather than the
// desktop window: anything except no arguments or the window's own flags.
func IsCommand(args []string) bool {
	_, isWindow := ParseWindowArgs(args)
	return !isWindow
}

func run(args []string) (i18n.Locale, error) {
	fs := flag.NewFlagSet("reims-go", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	langFlag := fs.String("lang", "", "UI/CLI language: auto | zh-CN | en-US | <BCP-47> | en-XA")
	dataRootFlag := fs.String("data-root", "", "Override reims-go data root directory")
	helpFlag := fs.Bool("help", false, "Show CLI usage")
	hFlag := fs.Bool("h", false, "Show CLI usage")
	if err := fs.Parse(args); err != nil {
		return i18n.Detect(), err
	}

	rest := fs.Args()
	usage := len(rest) == 0 || *helpFlag || *hFlag
	loc := i18n.EffectiveLocale(i18n.ParsePreference(*langFlag))
	safeRead := usage || readOnlySafeCommand(rest[0]) && rest[0] != "doctor"
	var root dataroot.Status
	var release func()
	var err error
	cfgPath := ""
	if *dataRootFlag != "" {
		cfgPath = filepath.Join(*dataRootFlag, "reims-go.json")
		if !safeRead {
			root, release, err = dataroot.OpenForUse(*dataRootFlag, version.Version, loc)
		}
	} else {
		// Lock before reading the pointer so the command cannot write to a stale location.
		release, err = config.LockForUse(loc)
	}
	if err != nil && !safeRead {
		return loc, err
	}
	if release != nil {
		release = sync.OnceFunc(release)
		defer release()
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return i18n.Detect(), err
	}
	if *dataRootFlag != "" {
		cfg.DataRoot = *dataRootFlag
	}
	netproxy.SetGitHubMirrorConfig(netproxy.GitHubMirrorConfig{
		Enabled: cfg.GitHubMirrorEnabled,
		URL:     cfg.GitHubMirrorURL,
	})
	// Same check and upgrade the GUI runs on startup (internal/dataroot).
	if *dataRootFlag == "" && release != nil {
		root = dataroot.Open(cfg.DataRoot, version.Version)
	}
	// Load enabled static language packs from <DataRoot>/plugins before resolving
	// effective locale so "auto" and custom --lang tags (e.g. ja-JP, zh-TW) work in CLI.
	plugin.LoadStaticLocalePacks(cfg.DataRoot)

	if *langFlag != "" {
		cfg.Locale = i18n.ParsePreference(*langFlag)
	}
	loc = i18n.EffectiveLocale(cfg.Locale)
	cfg.Locale = loc

	if usage {
		printUsage(loc)
		return loc, nil
	}
	// A folder open read-only (written by a newer release, damaged version
	// record, failed upgrade) only serves commands that never write to it.
	if root.ReadOnly && !readOnlySafeCommand(rest[0]) {
		return loc, dataroot.Error(loc, root)
	}

	switch rest[0] {
	case "doctor":
		return loc, cmdDoctor(cfg, loc, root, rest[1:])
	case "runtime":
		return loc, cmdRuntime(cfg, loc, rest[1:])
	case "vm":
		return loc, cmdVM(cfg, loc, rest[1:], canHandoffDataRoot(cfg.DataRoot))
	case "installer":
		return loc, cmdInstaller(cfg, loc, rest[1:])
	case "plugin":
		if len(rest) > 1 && rest[1] == "connect" {
			// The long-lived stdio bridge runs subsequent operations in the desktop.
			release()
		}
		return loc, cmdPlugin(cfg, loc, rest[1:])
	case "host":
		return loc, cmdHost(cfg, rest[1:])
	case "version", "-v", "--version":
		fmt.Printf("reims-go %s\n", version.Version)
		return loc, nil
	case "help", "-h", "--help":
		printUsage(loc)
		return loc, nil
	default:
		return loc, fmt.Errorf("unknown command %q", rest[0])
	}
}

func printUsage(loc i18n.Locale) {
	if isAppleCreateDriver(defaultCreateDriver()) {
		printAppleUsage(loc)
		return
	}
	fmt.Println(i18n.T(loc, "cli.usage.header"))
	fmt.Println("\n" + i18n.T(loc, "cli.usage.section_usage"))
	fmt.Println(i18n.T(loc, "cli.usage.line_gui"))
	fmt.Println(i18n.T(loc, "cli.usage.line_cmd"))
	fmt.Println("\n" + i18n.T(loc, "cli.usage.ps_hint"))
	fmt.Println("\n" + i18n.T(loc, "cli.usage.section_commands"))
	for _, k := range []string{
		"cli.usage.cmd_doctor",
		"cli.usage.cmd_rt_avail",
		"cli.usage.cmd_rt_fetch",
		"cli.usage.cmd_rt_install",
		"cli.usage.cmd_rt_list",
		"cli.usage.cmd_rt_use",
		"cli.usage.cmd_rt_remove",
		"cli.usage.cmd_vm_list",
		"cli.usage.cmd_vm_create",
		"cli.usage.cmd_vm_set",
		"cli.usage.cmd_vm_resize",
		"cli.usage.cmd_vm_compact",
		"cli.usage.cmd_vm_start",
		"cli.usage.cmd_vm_stop",
		"cli.usage.cmd_vm_suspend",
		"cli.usage.cmd_vm_resume",
		"cli.usage.cmd_vm_discard_suspend",
		"cli.usage.cmd_vm_type",
		"cli.usage.cmd_inst_list",
		"cli.usage.cmd_inst_dl",
		"cli.usage.cmd_inst_cached",
		"cli.usage.cmd_inst_del",
		"cli.usage.cmd_plugin",
		"cli.usage.cmd_version",
	} {
		fmt.Println(i18n.T(loc, k))
	}
}

func cmdDoctor(cfg *config.Config, loc i18n.Locale, root dataroot.Status, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep := host.Inspect(cfg.DataRoot)
	if native, err := nativeVirtualizationStatus(context.Background()); native {
		rep.AppleVirtualization = &host.AppleVirtualizationStatus{Ready: err == nil}
		if err != nil {
			rep.AppleVirtualization.Detail = i18n.FormatCLIError(loc, err)
		}
	}
	active, _ := rt.ResolveActive(cfg)

	if *asJSON {
		payload := map[string]any{
			"host":      rep,
			"config":    cfg,
			"runtime":   active,
			"data_root": root,
		}
		return printJSON(payload)
	}

	fmt.Printf("=== %s ===\n", i18n.T(loc, "doctor.title"))
	fmt.Printf("%-36s: %s/%s\n", i18n.T(loc, "doctor.os"), rep.OS, rep.Arch)
	fmt.Printf("%-36s: %dC / %dT\n", i18n.T(loc, "doctor.cpu"), rep.PhysicalCores, rep.LogicalCPUs)
	if rep.HasHybridCores {
		writeDoctorHybridCores(os.Stdout, loc, rep)
	}
	if rep.TotalRAMGB > 0 {
		memory := i18n.M(loc, "doctor.ram.total_only", i18n.Vars{"total": rep.TotalRAMGB})
		if rep.MemoryUsageKnown {
			memory = i18n.T(loc, "doctor.ram.detail", rep.TotalRAMGB, rep.AvailRAMGB)
		}
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.ram"), memory)
	}
	if rep.AppleVirtualization != nil {
		printAppleVirtualizationStatus(loc, rep.AppleVirtualization)
	}
	if rep.FreeDiskGB > 0 {
		fmt.Printf("%-36s: %.1f GB (%s)\n", i18n.T(loc, "doctor.disk"), rep.FreeDiskGB, rep.DataRoot)
	}
	if err := dataroot.Error(loc, root); err != nil {
		fmt.Fprintln(os.Stderr, i18n.FormatCLIError(loc, err))
	}

	if rep.AppleVirtualization == nil {
		whpxKey := "doctor.whpx.unsupported"
		switch rep.WHPX {
		case host.WHPXReady:
			whpxKey = "doctor.whpx.ok"
		case host.WHPXHypervisorOff:
			whpxKey = "doctor.whpx.hypervisor_off"
		case host.WHPXNoHypervisor:
			whpxKey = "doctor.whpx.no_hv"
		case host.WHPXMissing:
			whpxKey = "doctor.whpx.missing"
		}
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.whpx"), i18n.T(loc, whpxKey))
	}

	printDoctorVulkan(loc, rep)
	if active == nil {
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.runtime"), i18n.T(loc, "doctor.runtime.none"))
	} else {
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.runtime"), i18n.T(loc, "doctor.runtime.active", active.Commit, active.Dir))
	}
	if len(rep.DeepBackingChains) > 0 {
		fmt.Printf("%s:\n", i18n.T(loc, "doctor.cow_chain"))
		for _, c := range rep.DeepBackingChains {
			if c.Broken {
				fmt.Printf("  ! %s\n", i18n.T(loc, "doctor.cow_chain.broken", c.VMName, c.Depth, c.Path))
			} else {
				fmt.Printf("  ! %s\n", i18n.T(loc, "doctor.cow_chain.item", c.VMName, c.Depth, host.BackingChainWarnDepth))
			}
		}
	}
	return nil
}

func writeDoctorHybridCores(w io.Writer, loc i18n.Locale, rep host.Report) {
	fmt.Fprintf(w, "%-36s: %s\n", i18n.T(loc, "doctor.pcores"), i18n.T(loc, "doctor.pcores.detail", rep.PCoreCount, rep.PCoreMaskHex, rep.PCoreLogicalCPUs))
	if rep.ECoreCount > 0 || rep.LPECoreCount == 0 {
		fmt.Fprintf(w, "%-36s: %s\n", i18n.T(loc, "doctor.ecores"), i18n.T(loc, "doctor.ecores.detail", rep.ECoreCount, rep.ECoreLogicalCPUs))
	}
	if rep.LPECoreCount > 0 {
		fmt.Fprintf(w, "%-36s: %s\n", i18n.T(loc, "doctor.lpecores"), i18n.T(loc, "doctor.lpecores.detail", rep.LPECoreCount, lpeLogicalCPUs(rep)))
	}
}

func lpeLogicalCPUs(rep host.Report) []int {
	var cpus []int
	for _, cpu := range rep.CPUTopology {
		if cpu.Tier == "lpe" {
			cpus = append(cpus, cpu.Index)
		}
	}
	if len(cpus) == 0 && rep.NonLPEMask > 0 && rep.LogicalCPUs > 0 {
		cpus = host.MaskToCPUs(host.AllCPUsMask(rep.LogicalCPUs)&^rep.NonLPEMask, rep.LogicalCPUs)
	}
	return cpus
}

func printDoctorVulkan(loc i18n.Locale, rep host.Report) {
	if rep.AppleVirtualization != nil && rep.VulkanProbeError == "" && len(rep.GPUs) == 0 {
		return // The native host does not use or probe Vulkan.
	}
	if rep.VulkanProbeError != "" {
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.gpu"), i18n.M(loc, "doctor.gpu.probe_failed", i18n.Vars{"detail": rep.VulkanProbeError}))
	}
	if len(rep.GPUs) == 0 && rep.VulkanProbeError == "" {
		fmt.Printf("%-36s: %s\n", i18n.T(loc, "doctor.gpu"), i18n.T(loc, "doctor.gpu.none"))
	} else if len(rep.GPUs) > 0 {
		fmt.Printf("%s:\n", i18n.T(loc, "doctor.gpu"))
		for _, g := range rep.GPUs {
			tags := []string{}
			if rep.RecommendedGPU != nil && sameGPU(rep.RecommendedGPU, &g) {
				tags = append(tags, i18n.T(loc, "doctor.gpu.recommended"))
			}
			if g.Compat != "" {
				tags = append(tags, i18n.T(loc, "doctor.gpu.compat."+string(g.Compat)))
			}
			tagStr := ""
			if len(tags) > 0 {
				tagStr = " [" + strings.Join(tags, " | ") + "]"
			}
			meta := []string{}
			if g.VendorID != "" && g.DeviceID != "" {
				meta = append(meta, g.VendorID+":"+g.DeviceID)
			}
			if g.VulkanVersion != "" {
				meta = append(meta, "Vulkan "+g.VulkanVersion)
			}
			if g.DriverVersion != "" {
				meta = append(meta, "drv "+g.DriverVersion)
			}
			metaStr := ""
			if len(meta) > 0 {
				metaStr = " (" + strings.Join(meta, ", ") + ")"
			}
			fmt.Printf("  - [%s] %s%s%s\n", g.Kind, g.Name, metaStr, tagStr)
			if g.VulkanICD != "" {
				fmt.Printf("      ICD: %s\n", g.VulkanICD)
			}
			if note := formatGPUCompatNote(loc, g); note != "" {
				fmt.Printf("      ! %s\n", note)
			}
		}
	}
}

func sameGPU(a, b *host.GPUInfo) bool {
	if a == nil || b == nil {
		return false
	}
	if a.VendorID != "" && a.DeviceID != "" && b.VendorID != "" && b.DeviceID != "" {
		return a.VendorID == b.VendorID && a.DeviceID == b.DeviceID
	}
	return a.VulkanICD != "" && a.VulkanICD == b.VulkanICD && a.Name == b.Name
}

func formatGPUCompatNote(loc i18n.Locale, g host.GPUInfo) string {
	switch g.CompatCode {
	case "amd_legacy_win_driver":
		return i18n.T(loc, "doctor.gpu.warn.amd_legacy", g.CompatDetail)
	case "amd_rdna2_device_lost":
		return i18n.T(loc, "doctor.gpu.warn.amd_rdna2", g.CompatDetail)
	case "vulkan_too_old":
		return i18n.T(loc, "doctor.gpu.err.vulkan_too_old", g.CompatDetail)
	case "vulkan_missing_extensions":
		return i18n.T(loc, "doctor.gpu.err.missing_ext", g.CompatDetail)
	case "vulkan_cpu":
		return i18n.T(loc, "doctor.gpu.err.vulkan_cpu")
	default:
		return ""
	}
}

func activateRuntime(ctx context.Context, cfg *config.Config, loc i18n.Locale, commit string) error {
	return rt.Activate(ctx, cfg, commit, func(warning error) {
		fmt.Fprintln(os.Stderr, i18n.FormatCLIError(loc, warning))
	})
}

func cmdRuntime(cfg *config.Config, loc i18n.Locale, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: reims-go runtime <available|fetch|install|list|use|remove>")
	}
	switch args[0] {
	case "install":
		if len(args) < 2 {
			return fmt.Errorf("usage: reims-go runtime install <archive.tar.zst|zip>")
		}
		inst, err := rt.InstallFromArchive(cfg, args[1])
		if err != nil {
			if errors.Is(err, rt.ErrRuntimeInUse) {
				return i18n.NewCodedError(loc, "E_RUNTIME_IN_USE", "runtime.install_in_use", nil, err)
			}
			return err
		}
		if inst.Kind != rt.StambhaKind {
			if err := activateRuntime(context.Background(), cfg, loc, inst.Commit); err != nil {
				return err
			}
		}
		fmt.Println(i18n.T(loc, "runtime.installed", inst.Commit, inst.Dir))
		return nil
	case "list":
		list, err := rt.List(cfg)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println(i18n.T(loc, "runtime.empty"))
			return nil
		}
		modes := make(map[string]rt.Installed)
		for _, item := range list {
			if item.BundledWith != "" {
				modes[item.BundledWith] = item
			}
		}
		for _, item := range list {
			if item.BundledWith != "" {
				continue
			}
			mark := " "
			if item.Active {
				mark = "*"
			}
			kind := item.Kind
			if kind == "" {
				kind = item.Manifest.EffectiveKind()
			}
			apiVer := item.Manifest.EffectiveRuntimeAPI()
			caps := strings.Join(item.Manifest.EffectiveCapabilities(), ",")
			if caps != "" {
				caps = " [" + caps + "]"
			}
			fmt.Printf("%s %-11s %-12s api=%-6s %s%s (%s)\n", mark, kind, item.Commit, apiVer, item.Manifest.QemuVersion, caps, item.Dir)
			if mode, ok := modes[item.Commit]; kind == rt.DefaultKind && ok {
				modeMark := " "
				if mode.Active {
					modeMark = "*"
				}
				fmt.Printf("    %s %s  %s\n", modeMark, mode.Commit, i18n.T(loc, "runtime.bundled_legacy_graphics", item.Commit))
			}
		}
		return nil
	case "use":
		if len(args) < 2 {
			return fmt.Errorf("usage: reims-go runtime use <commit>")
		}
		if err := activateRuntime(context.Background(), cfg, loc, args[1]); err != nil {
			if errors.Is(err, rt.ErrNotFound) {
				return errors.New(i18n.T(loc, "runtime.not_found", args[1]))
			}
			return err
		}
		fmt.Println(i18n.T(loc, "runtime.activated", cfg.ActiveRuntime))
		return nil
	case "remove", "rm", "delete":
		if len(args) < 2 {
			return fmt.Errorf("usage: reims-go runtime remove <commit>")
		}
		inst, err := rt.Remove(cfg, args[1])
		if err != nil {
			switch {
			case errors.Is(err, rt.ErrNotFound):
				return fmt.Errorf("%s", i18n.T(loc, "runtime.not_found", args[1]))
			case errors.Is(err, rt.ErrRemoveActive):
				return fmt.Errorf("%s", i18n.T(loc, "runtime.remove_active", args[1]))
			case errors.Is(err, rt.ErrBundledRuntime):
				return errors.New(i18n.T(loc, "runtime.remove_bundled"))
			case errors.Is(err, rt.ErrRuntimeInUse):
				return fmt.Errorf("%s", i18n.T(loc, "runtime.remove_in_use", args[1]))
			default:
				return err
			}
		}
		fmt.Println(i18n.T(loc, "runtime.removed", inst.Commit, inst.Dir))
		return nil
	case "available":
		return cmdRuntimeAvailable(cfg, loc, args[1:])
	case "fetch":
		return cmdRuntimeFetch(cfg, loc, args[1:])
	default:
		return fmt.Errorf("unknown runtime subcommand %q", args[0])
	}
}

func cmdVM(cfg *config.Config, loc i18n.Locale, args []string, viaWindow bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: reims-go vm <list|create|set|start|stop|suspend|resume|discard-suspend|delete|eject|type|resize|compact|provision|autoinstall>")
	}
	ctx := context.Background()

	switch args[0] {
	case "provision":
		return cmdVMMacOSProvision(ctx, cfg, loc, args[1:])
	case "autoinstall":
		return cmdVMAutoInstall(cfg, loc, args[1:])
	case "list":
		svc, closeService, err := openCLILifecycle(cfg)
		if err != nil {
			return err
		}
		defer closeService()
		vms, err := svc.List(ctx)
		if len(vms) == 0 {
			if err != nil {
				return err
			}
			fmt.Println(i18n.T(loc, "vm.empty"))
			return nil
		}
		return errors.Join(printJSON(vms), err)
	case "create":
		return vmCreate(ctx, cfg, loc, args[1:], viaWindow)
	case "set":
		return vmSet(ctx, cfg, args[1:])
	case "start":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		return startVM(ctx, cfg, driverID, name, viaWindow)
	case "stop":
		fs := flag.NewFlagSet("vm stop", flag.ContinueOnError)
		driverID := fs.String("driver", "", "Owning driver ID when VM names are ambiguous")
		force := fs.Bool("force", false, "Force stop without waiting for guest shutdown")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: reims-go vm stop [--driver <id>] [--force] <name>")
		}
		return stopVM(ctx, cfg, *driverID, fs.Arg(0), *force)
	case "suspend":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		return suspendVM(ctx, cfg, driverID, name)
	case "resume":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		return resumeVM(ctx, cfg, driverID, name, viaWindow)
	case "discard-suspend":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		return discardSuspendVM(ctx, cfg, driverID, name)
	case "delete":
		fs := flag.NewFlagSet("vm delete", flag.ContinueOnError)
		driverID := fs.String("driver", "", "Owning driver ID when VM names are ambiguous")
		keepFiles := fs.Bool("keep-files", false, "Delete registration but keep VM files")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: reims-go vm delete [--driver <id>] [--keep-files] <name>")
		}
		return deleteVM(ctx, cfg, *driverID, fs.Arg(0), *keepFiles)
	case "eject":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		return actionVM(ctx, cfg, driverID, name, "eject", nil)
	case "type":
		return typeMacOSVM(ctx, cfg, loc, args)
	case "resize":
		fs := flag.NewFlagSet("vm resize", flag.ContinueOnError)
		driverID := fs.String("driver", "", "Owning driver ID when VM names are ambiguous")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: reims-go vm resize [--driver <id>] <name> <size>  (e.g. 256G or +64G)")
		}
		res, err := resizeVM(ctx, cfg, *driverID, fs.Arg(0), fs.Arg(1))
		if err != nil {
			return err
		}
		fmt.Println(i18n.T(loc, "vm.resize.done", fs.Arg(0), float64(res.OldVirtualBytes)/float64(1<<30), float64(res.NewVirtualBytes)/float64(1<<30), res.GuestExpandCmd))
		return nil
	case "compact":
		driverID, name, err := parseVMTarget(args)
		if err != nil {
			return err
		}
		res, err := compactVM(ctx, cfg, driverID, name)
		if err != nil {
			return err
		}
		fmt.Println(i18n.T(loc, "vm.compact.done", name, float64(res.BeforeBytes)/float64(1<<30), float64(res.AfterBytes)/float64(1<<30), float64(res.ReclaimedBytes)/float64(1<<30)))
		return nil
	default:
		return fmt.Errorf("unknown vm subcommand %q", strings.Join(args, " "))
	}
}

// parseVMTarget parses "<subcommand> [--driver <id>] <name>".
func parseVMTarget(args []string) (driverID, name string, err error) {
	fs := flag.NewFlagSet("vm "+args[0], flag.ContinueOnError)
	fs.StringVar(&driverID, "driver", "", "Owning driver ID when VM names are ambiguous")
	if err := fs.Parse(args[1:]); err != nil {
		return "", "", err
	}
	if fs.NArg() < 1 {
		return "", "", fmt.Errorf("usage: reims-go vm %s [--driver <id>] <name>", args[0])
	}
	return driverID, fs.Arg(0), nil
}

func vmCreate(ctx context.Context, cfg *config.Config, loc i18n.Locale, args []string, viaWindow bool) error {
	fs := flag.NewFlagSet("vm create", flag.ContinueOnError)
	driverID := fs.String("driver", defaultCreateDriver(), "Guest VM driver ID")
	ipsw := fs.String("ipsw", "", "Local Apple macOS restore image (Apple Virtualization only)")
	dir := fs.String("dir", "", "Custom VM directory")
	cpus := fs.Int("cpus", 8, "vCPU count")
	mem := fs.String("memory", "16G", "RAM size (e.g. 8G, 16G)")
	diskSize := fs.String("disk-size", "128G", "New disk size (e.g. 128G)")
	disk := fs.String("disk", "", "Existing disk image or Windows raw partition path")
	gpu := fs.String("gpu", "auto", "GPU selector or Vulkan ICD JSON path")
	start := fs.Bool("start", false, "Start VM immediately after creation")
	macFlags := registerMacOSCreateFlags(fs, loc)
	stambhaFlags := registerStambhaVMFlags(fs, disk)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: reims-go vm create [flags] <name>")
	}
	name := fs.Arg(0)
	stambhaOpts := collectStambhaVMFlags(fs, stambhaFlags)
	if len(stambhaOpts) > 0 && *driverID != driver.BuiltinStambhaDriverID {
		return fmt.Errorf("Stambha VM flags require --driver %s", driver.BuiltinStambhaDriverID)
	}
	if *ipsw != "" && !isAppleCreateDriver(*driverID) {
		return fmt.Errorf("--ipsw is only supported by the Apple Virtualization driver")
	}
	if isAppleCreateDriver(*driverID) {
		return createAppleVM(ctx, cfg, *driverID, name, *dir, *ipsw, *cpus, *mem, *diskSize, *start, fs)
	}
	// Route non-reims guest drivers through the plugin Driver Router (§5.3, §10).
	if strings.TrimSpace(*driverID) != "" && *driverID != driver.BuiltinReimsMacOSDriverID {
		mgr, router, err := openCLIPluginManager(cfg, false)
		if err != nil {
			return err
		}
		defer mgr.Close()
		drv, err := router.DriverByID(*driverID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*macFlags.defaults) != "" {
			return fmt.Errorf("--defaults is only supported by the %s driver", driver.BuiltinReimsMacOSDriverID)
		}
		if strings.TrimSpace(*macFlags.diskMode) != "" || strings.TrimSpace(*macFlags.diskCache) != "" {
			return fmt.Errorf("--disk-mode and --disk-cache are only supported by the %s driver", driver.BuiltinReimsMacOSDriverID)
		}
		if drv.ID() != driver.BuiltinStambhaDriverID && strings.TrimSpace(*disk) != "" {
			return fmt.Errorf("--disk is not supported by the %s driver", drv.ID())
		}
		req := driver.CreateRequest{
			DriverID: drv.ID(),
			Name:     name,
			Dir:      *dir,
			Options: map[string]any{
				"cpus":      *cpus,
				"memory":    *mem,
				"disk_size": *diskSize,
			},
		}
		if drv.ID() == driver.BuiltinStambhaDriverID {
			delete(req.Options, "disk_size")
			req.Options["gpu"] = *gpu
			req.Options["raw_disk"] = *disk
			for key, value := range stambhaOpts {
				req.Options[key] = value
			}
		}
		if issues := drv.ValidateCreate(ctx, req); len(issues) > 0 {
			return fmt.Errorf("%s", issues[0].Message)
		}
		if err := drv.Create(ctx, req, os.Stdout, os.Stderr); err != nil {
			return err
		}
		if *start {
			svc := lifecycle.New(mgr.Registry(), router, nil)
			_, err := svc.Start(ctx, driver.NewVMRef(drv.ID(), name), os.Stdout, os.Stderr)
			return err
		}
		return nil
	}
	return createMacOSVM(ctx, cfg, loc, macFlags.options(fs, name, *dir, *cpus, *mem, *diskSize, *disk, *gpu), *start, viaWindow)
}

func vmSet(ctx context.Context, cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("vm set", flag.ContinueOnError)
	driverID := fs.String("driver", "", "Owning driver ID when VM names are ambiguous")
	cpus := fs.Int("cpus", 0, "vCPU count")
	mem := fs.String("memory", "", "RAM size")
	diskCache := fs.String("disk-cache", "", "Disk I/O cache mode (default, writeback, none, unsafe)")
	gpu := fs.String("gpu", "", "GPU selector or Vulkan ICD JSON")
	res := fs.String("resolution", "", "Window resolution WIDTHxHEIGHT")
	audioBackend := fs.String("audio-backend", "", "Audio backend (auto, dsound, none, wav)")
	guestLang := fs.String("guest-lang", "", "macOS boot/recovery language prev-lang:kbd")
	nestedVirt := fs.Bool("nested-virt", false, "Enable nested virtualization on the next cold start (macOS only)")
	stambhaFlags := registerStambhaVMFlags(fs, nil)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: reims-go vm set [--driver <id>] [flags] <name>")
	}
	changes := collectStambhaVMFlags(fs, stambhaFlags)
	if len(changes) > 0 && *driverID != driver.BuiltinStambhaDriverID {
		return fmt.Errorf("Stambha VM flags require --driver %s", driver.BuiltinStambhaDriverID)
	}
	if *cpus != 0 {
		changes["cpus"] = *cpus
	}
	if *mem != "" {
		changes["memory"] = *mem
	}
	if *diskCache != "" {
		changes["disk_cache"] = *diskCache
	}
	if *gpu != "" {
		changes["gpu"] = *gpu
	}
	if *res != "" {
		changes["resolution"] = *res
	}
	if *audioBackend != "" {
		changes["audio_backend"] = *audioBackend
	}
	if *guestLang != "" {
		changes["guest_lang"] = *guestLang
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "nested-virt" {
			changes["nested_virt"] = *nestedVirt
		}
	})
	return setVM(ctx, cfg, *driverID, fs.Arg(0), changes)
}

type stambhaVMFlag struct {
	option string
	value  func() any
}

func registerStambhaVMFlags(fs *flag.FlagSet, disk *string) map[string]stambhaVMFlag {
	boot := fs.String("boot-volume", "", "Stambha boot folder containing EFI/stela/stela.cfg")
	usb := fs.String("usb-image", "", "Stambha RAW boot image")
	bus := fs.String("media-bus", "", "Stambha RAW boot image bus (usb or nvme)")
	sharedDisk := disk != nil
	if !sharedDisk {
		disk = fs.String("disk", "", "Stambha writable RAW or QCOW2 virtual disk")
	}
	fs.StringVar(disk, "raw-disk", "", "Alias for --disk")
	accelerator := fs.String("accelerator", "", "Stambha accelerator (whpx or tcg)")
	hosted := fs.Bool("hosted-gpu", true, "Use Reims vGPU for a Stambha VM")
	headless := fs.Bool("headless", false, "Run Stambha without a display window")
	args := fs.String("stela-args", "", "Additional Stambha options for a boot folder")
	flags := map[string]stambhaVMFlag{
		"boot-volume": {"boot_volume", func() any { return *boot }},
		"usb-image":   {"usb_image", func() any { return *usb }},
		"media-bus":   {"media_bus", func() any { return *bus }},
		"disk":        {"raw_disk", func() any { return *disk }},
		"raw-disk":    {"raw_disk", func() any { return *disk }},
		"accelerator": {"accelerator", func() any { return *accelerator }},
		"hosted-gpu":  {"hosted_gpu", func() any { return *hosted }},
		"headless":    {"display", func() any { return !*headless }},
		"stela-args":  {"stela_args", func() any { return *args }},
	}
	if sharedDisk {
		delete(flags, "disk")
	}
	return flags
}

func collectStambhaVMFlags(fs *flag.FlagSet, declared map[string]stambhaVMFlag) map[string]any {
	options := make(map[string]any)
	fs.Visit(func(f *flag.Flag) {
		if spec, ok := declared[f.Name]; ok {
			options[spec.option] = spec.value()
		}
	})
	return options
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// readOnlySafeCommand reports whether cmd runs without writing to the data
// folder, so it may run while the folder is open read-only.
func cmdHost(cfg *config.Config, args []string) error {
	if len(args) == 0 || args[0] != "raw-disks" {
		return fmt.Errorf("usage: reims-go host raw-disks [--json]")
	}
	fs := flag.NewFlagSet("host raw-disks", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	list, err := host.ListRawPartitions(cfg.DataRoot)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(list)
	}
	if len(list) == 0 {
		fmt.Println("No eligible unmounted raw partitions or offline disks found.")
		return nil
	}
	for _, c := range list {
		apfs := ""
		if c.IsAPFS {
			apfs = " [APFS]"
		}
		fmt.Printf("%-46s  %7.1f GiB  disk=%d part=%d%s\n", c.DevicePath, float64(c.SizeBytes)/float64(1<<30), c.DiskNumber, c.PartitionNumber, apfs)
	}
	return nil
}

func readOnlySafeCommand(cmd string) bool {
	switch cmd {
	case "version", "-v", "--version", "help", "-h", "--help", "doctor", "host":
		return true
	}
	return false
}
