package guestenv

import "time"

// Verdict classifies a single check or overall guest environment audit outcome.
// Unknown results stay distinct so missing guest telemetry never reads as pass.
type Verdict string

const (
	VerdictPass    Verdict = "pass"
	VerdictWarn    Verdict = "warn"
	VerdictFail    Verdict = "fail"
	VerdictUnknown Verdict = "unknown"
)

const (
	LocaleModeEnglish = "english"
	LocaleModeCountry = "country"
	LocaleModeOff     = "off"
)

// RegionProfile defines the target timezone, macOS locale, and language order derived from an exit node.
type RegionProfile struct {
	Country         string   `json:"country,omitempty"`
	Timezone        string   `json:"timezone,omitempty"`
	Locale          string   `json:"locale,omitempty"`
	Languages       []string `json:"languages,omitempty"`
	Measurement     string   `json:"measurement,omitempty"`
	TemperatureUnit string   `json:"temperature_unit,omitempty"`
	Force24HourTime bool     `json:"force_24h_time"`
	CollationOrder  string   `json:"collation_order,omitempty"`
}

// ToolVersionInfo records read-only binary locations and versions of developer tools inside the guest.
type ToolVersionInfo struct {
	Name     string   `json:"name"`
	Paths    []string `json:"paths,omitempty"`
	Versions []string `json:"versions,omitempty"`
}

// GuestTelemetry carries sanitized, non-credential guest OS & CLI telemetry posted by ReimsGuestTools.
type GuestTelemetry struct {
	ReportedAt    int64             `json:"reported_at,omitempty"`
	AgentVersion  int               `json:"agent_version,omitempty"`
	AuditSeq      uint64            `json:"audit_seq,omitempty"`
	GuestUnixSec  int64             `json:"guest_unix_sec,omitempty"`
	Timezone      string            `json:"timezone,omitempty"`
	AutoTimezone  bool              `json:"auto_timezone,omitempty"`
	Locale        string            `json:"locale,omitempty"`
	Languages     []string          `json:"languages,omitempty"`
	Keyboards     []string          `json:"keyboards,omitempty"`
	ChineseFonts  []string          `json:"chinese_fonts,omitempty"`
	EnvLeaks      []string          `json:"env_leaks,omitempty"`
	ToolVersions  []ToolVersionInfo `json:"tool_versions,omitempty"`
	ComputerName  string            `json:"computer_name,omitempty"`
	LocalHostName string            `json:"local_host_name,omitempty"`
	HostName      string            `json:"host_name,omitempty"`
	LocaleApplied string            `json:"locale_applied,omitempty"`
	LocaleError   string            `json:"locale_error,omitempty"`
	ClockSkewSec  int64             `json:"clock_skew_sec,omitempty"`
}

// AuditCheck represents one check item inside EnvAuditReport.
type AuditCheck struct {
	ID      string  `json:"id"`
	Verdict Verdict `json:"verdict"`
	Code    string  `json:"code,omitempty"`
	Detail  string  `json:"detail,omitempty"`
}

// EnvAuditReport summarizes guest/exit alignment and read-only fingerprint leak diagnostics.
type EnvAuditReport struct {
	VMName               string          `json:"vm_name"`
	NetworkMode          string          `json:"network_mode"`
	ProxyIsolated        bool            `json:"proxy_isolated"`
	HostTimezoneBlocked  bool            `json:"host_timezone_blocked"`
	TimezoneMode         string          `json:"timezone_mode"`
	TargetProfile        *RegionProfile  `json:"target_profile,omitempty"`
	Telemetry            *GuestTelemetry `json:"telemetry,omitempty"`
	GuestConnected       bool            `json:"guest_connected"`
	GuestAgentVersion    int             `json:"guest_agent_version"`
	RequiredAgentVersion int             `json:"required_agent_version"`
	Overall              Verdict         `json:"overall"`
	DriftDetected        bool            `json:"drift_detected"`
	Checks               []AuditCheck    `json:"checks"`
	CheckedAt            int64           `json:"checked_at"`
}

// AuditInput supplies host policy, proxy exit observation, and guest telemetry to EvaluateAudit.
type AuditInput struct {
	VMName               string
	NetworkMode          string
	ProxyIsolated        bool
	HostTimezone         string
	TimezoneSetting      string
	AutoAlignTimezone    bool
	LocaleMode           string
	ExitCountry          string
	ExitTimezone         string
	GuestConnected       bool
	GuestAgentVersion    int
	RequiredAgentVersion int
	GuestAppliedTZ       string
	TimezoneHelperReady  bool
	TimezoneError        string
	Telemetry            *GuestTelemetry
	Now                  time.Time
}
