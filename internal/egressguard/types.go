package egressguard

import (
	"crypto/tls"
	"strings"

	"github.com/Nwflower/reims-go/internal/proxybridge"
)

// Verdict captures a strict tri-state audit result without coercing unknown errors into pass.
type Verdict string

const (
	VerdictPass    Verdict = "pass"
	VerdictFail    Verdict = "fail"
	VerdictUnknown Verdict = "unknown"
)

const (
	GateModeEnforce = "enforce"
	GateModeAudit   = "audit"
	GateModeOff     = "off"
)

// DefaultBlockedCountries lists high-risk egress regions blocked by default under enforce mode.
var DefaultBlockedCountries = []string{"CN", "HK", "MO", "RU", "BY", "KP", "IR", "SY", "CU"}

// DefaultProbeEndpoints defines the ordered GeoIP / trace URLs dialed strictly through the proxy.
var DefaultProbeEndpoints = []string{
	"https://ipwho.is/",
	"https://ipinfo.io/json",
	"https://1.1.1.1/cdn-cgi/trace",
}

// ExitPolicy defines per-VM or global exit compliance rules and 48h drift limits.
type ExitPolicy struct {
	Mode              string   `json:"mode"`
	BlockedCountries  []string `json:"blocked_countries,omitempty"`
	AllowedCountries  []string `json:"allowed_countries,omitempty"`
	PinExitIP         string   `json:"pin_exit_ip,omitempty"`
	AutoPinFirstIP    bool     `json:"auto_pin_first_ip"`
	MaxDistinctIPs48h int      `json:"max_distinct_ips_48h"`
	MaxCountries48h   int      `json:"max_countries_48h"`
	CheckIntervalSec  int      `json:"check_interval_sec"`
	ProbeTimeoutSec   int      `json:"probe_timeout_sec"`
	FailOnUnknown     bool     `json:"fail_on_unknown"`
	Endpoints         []string `json:"endpoints,omitempty"`
}

// ExitSnapshot holds the observed external exit identity reported via the proxy tunnel.
type ExitSnapshot struct {
	IP         string `json:"ip"`
	Country    string `json:"country,omitempty"`
	Region     string `json:"region,omitempty"`
	City       string `json:"city,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	ASN        string `json:"asn,omitempty"`
	Org        string `json:"org,omitempty"`
	Source     string `json:"source,omitempty"`
	ObservedAt int64  `json:"observed_at"`
}

// HistoryEntry records one exit observation inside the rolling 48-hour window.
type HistoryEntry struct {
	IP         string  `json:"ip"`
	Country    string  `json:"country,omitempty"`
	ObservedAt int64   `json:"observed_at"`
	Verdict    Verdict `json:"verdict"`
}

// ProbeCheck describes a single sub-check in StatusReport.
type ProbeCheck struct {
	ID      string  `json:"id"`
	Verdict Verdict `json:"verdict"`
	Code    string  `json:"code,omitempty"`
	Detail  string  `json:"detail,omitempty"`
}

// VMState persists per-VM pinned exit identity, drift baseline, and 48h history.
type VMState struct {
	Version    int            `json:"version"`
	PinnedIP   string         `json:"pinned_ip,omitempty"`
	ApprovedAt int64          `json:"approved_at,omitempty"`
	LastExit   *ExitSnapshot  `json:"last_exit,omitempty"`
	History    []HistoryEntry `json:"history,omitempty"`
}

// StatusReport summarizes the latest exit audit, Kill Switch probe, and lease state.
type StatusReport struct {
	VMName             string        `json:"vm_name"`
	GateMode           string        `json:"gate_mode"`
	Overall            Verdict       `json:"overall"`
	LeaseOpen          bool          `json:"lease_open"`
	LeaseRevokedReason string        `json:"lease_revoked_reason,omitempty"`
	PinnedIP           string        `json:"pinned_ip,omitempty"`
	NeedsApproval      bool          `json:"needs_approval"`
	HistoryCount       int           `json:"history_count"`
	DistinctIPs48h     int           `json:"distinct_ips_48h"`
	Countries48h       []string      `json:"countries_48h"`
	Snapshot           *ExitSnapshot `json:"snapshot,omitempty"`
	Checks             []ProbeCheck  `json:"checks"`
	CheckedAt          int64         `json:"checked_at"`
}

// AuditRequest configures a single full egress audit pass.
type AuditRequest struct {
	VMName      string
	Runtime     proxybridge.RuntimeConfig
	Policy      ExitPolicy
	State       VMState
	Bridge      *proxybridge.Bridge
	TestTLSConf *tls.Config
}

// ParseCountryList splits comma/semicolon/space-separated ISO 3166-1 alpha-2 codes.
// Empty input returns a non-nil empty slice so explicit empty overrides stay empty.
func ParseCountryList(raw string) []string {
	out := []string{}
	seen := make(map[string]bool)
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	for _, f := range fields {
		cc := strings.ToUpper(strings.TrimSpace(f))
		if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
			continue
		}
		if !seen[cc] {
			seen[cc] = true
			out = append(out, cc)
		}
	}
	return out
}
