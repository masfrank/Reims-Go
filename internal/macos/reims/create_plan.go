package reims

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/macos/opencore"
	"github.com/Nwflower/reims-go/internal/vmstart"
)

const (
	defaultCreateMacOSVersion = "tahoe"
	defaultCreateDiskSize     = "128G"
	defaultCreateDiskCtrl     = "nvme"
	defaultCreateGPU          = "auto"
)

// CreatePlanInput carries read-only host, runtime, and user context for
// computing recommended macOS VM creation defaults.
type CreatePlanInput struct {
	SourceMode         string
	MacOSVersion       string
	Host               host.Report
	Locale             i18n.Locale
	ExistingNames      []string
	FixedModeSupported bool
	CaptureSupported   bool
}

// CreatePlan is the unified recommended configuration returned to the GUI
// wizard and CLI `--defaults=recommended`.
type CreatePlan struct {
	SourceMode      string `json:"source_mode"`
	MacOSVersion    string `json:"macos_version"`
	RecommendedName string `json:"recommended_name"`
	CPUs            int    `json:"cpus"`
	Memory          string `json:"memory"`
	DiskSize        string `json:"disk_size"`
	DiskController  string `json:"disk_controller"`
	Graphics        string `json:"graphics"`
	GPU             string `json:"gpu"`
	Resolution      string `json:"resolution"`
	AutoResolution  bool   `json:"auto_resolution"`
	NetworkMode     string `json:"network_mode"`
	Network         bool   `json:"network"`
	GuestLang       string `json:"guest_lang"`
	Displays        int    `json:"displays"`
	Borderless      bool   `json:"borderless"`
	Audio           bool   `json:"audio"`
	Logs            bool   `json:"logs"`
	SSHPort         int    `json:"ssh_port"`
	Capture         *bool  `json:"capture,omitempty"`
}

var reCreatePlanVersionNum = regexp.MustCompile(`^[0-9]{2}(?:\.[0-9]{1,2}){0,2}$`)

// BuildCreatePlan computes deterministic, read-only macOS VM creation defaults
// shared by the GUI create wizard and CLI `--defaults=recommended`.
func BuildCreatePlan(in CreatePlanInput) (CreatePlan, error) {
	loc := i18n.EffectiveLocale(in.Locale)
	sourceMode, ok := normalizeCreateSourceMode(in.SourceMode)
	if !ok {
		return CreatePlan{}, i18n.NewCodedError(
			loc,
			"E_CREATE_PLAN_INVALID_SOURCE",
			"err.create_plan.invalid_source",
			i18n.Vars{"source": in.SourceMode},
			nil,
		)
	}

	macOSVersion, ok := normalizeCreatePlanMacOSVersion(in.MacOSVersion)
	if !ok {
		return CreatePlan{}, i18n.NewCodedError(
			loc,
			"E_CREATE_PLAN_INVALID_VERSION",
			"err.create_plan.invalid_version",
			i18n.Vars{"version": in.MacOSVersion},
			nil,
		)
	}
	if macOSVersion == "" && (sourceMode == "offline" || sourceMode == "apple") {
		macOSVersion = defaultCreateMacOSVersion
	}

	graphics := "vmware-svga"
	if in.Host.RecommendedGPU != nil {
		graphics = "reims-vgpu"
	}

	primary := in.Host.PrimaryDisplay
	if primary == nil {
		primary = host.PrimaryDisplayOf(in.Host.Displays)
	}
	resolution, _ := host.RecommendAutoResolution(primary, false, in.FixedModeSupported)
	autoResolution := vmstart.SupportsAutoResolution(graphics)

	diskSize := defaultCreateDiskSize
	if sourceMode == "disk" {
		diskSize = ""
	}

	networkMode := "nat"
	network := true
	if sourceMode == "offline" {
		networkMode = "off"
		network = false
	}

	var capture *bool
	if in.CaptureSupported {
		off := false
		capture = &off
	}

	return CreatePlan{
		SourceMode:      sourceMode,
		MacOSVersion:    macOSVersion,
		RecommendedName: recommendCreateVMName(macOSVersion, in.ExistingNames),
		CPUs:            recommendCreateCPUs(in.Host.LogicalCPUs),
		Memory:          fmt.Sprintf("%dG", int(host.RecommendedMemoryGB(in.Host))),
		DiskSize:        diskSize,
		DiskController:  defaultCreateDiskCtrl,
		Graphics:        graphics,
		GPU:             defaultCreateGPU,
		Resolution:      resolution,
		AutoResolution:  autoResolution,
		NetworkMode:     networkMode,
		Network:         network,
		GuestLang:       opencore.DefaultGuestLang(loc),
		Displays:        1,
		Borderless:      false,
		Audio:           true,
		Logs:            true,
		SSHPort:         0,
		Capture:         capture,
	}, nil
}

func normalizeCreateSourceMode(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "offline", true
	}
	switch s {
	case "offline", "apple", "installer", "disk":
		return s, true
	default:
		return "", false
	}
}

func normalizeCreatePlanMacOSVersion(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "", true
	}
	switch s {
	case "tahoe", "sequoia", "sonoma", "ventura", "monterey", "catalina", "latest":
		return s, true
	case "big-sur", "bigsur", "big sur":
		return "big-sur", true
	}
	if !reCreatePlanVersionNum.MatchString(s) {
		return "", false
	}
	parts := strings.Split(s, ".")
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return "", false
	}
	if major == 10 {
		if len(parts) < 2 {
			return "", false
		}
		minor, err := strconv.Atoi(parts[1])
		if err != nil || minor < 15 {
			return "", false
		}
		return s, true
	}
	if major >= 11 && major <= 99 {
		return s, true
	}
	return "", false
}

func recommendCreateCPUs(logicalCPUs int) int {
	rec := 4
	if logicalCPUs >= 12 {
		rec = 8
	}
	if logicalCPUs > 0 && rec > logicalCPUs {
		rec = logicalCPUs
	}
	return rec
}

func macOSVersionNameSlug(macOSVersion string) string {
	v := strings.ToLower(strings.TrimSpace(macOSVersion))
	if v == "" || v == "latest" {
		return ""
	}
	parts := strings.Split(v, ".")
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return v
	}
	switch major {
	case 26:
		return "tahoe"
	case 15:
		return "sequoia"
	case 14:
		return "sonoma"
	case 13:
		return "ventura"
	case 12:
		return "monterey"
	case 11:
		return "big-sur"
	case 10:
		if len(parts) >= 2 && parts[1] == "15" {
			return "catalina"
		}
	}
	return v
}

func recommendCreateVMName(macOSVersion string, existing []string) string {
	base := "macos"
	if slug := macOSVersionNameSlug(macOSVersion); slug != "" {
		base = "macos-" + slug
	}
	taken := make(map[string]bool, len(existing))
	for _, name := range existing {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			taken[strings.ToLower(trimmed)] = true
		}
	}
	if !taken[strings.ToLower(base)] {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if !taken[strings.ToLower(candidate)] {
			return candidate
		}
	}
}
