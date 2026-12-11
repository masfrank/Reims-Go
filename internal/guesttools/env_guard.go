package guesttools

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/guestenv"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/quarantine"
)

// EnvAlignPolicy configures exit-aligned guest timezone, locale, metadata scrubbing, and periodic audit cadence.
type EnvAlignPolicy struct {
	ProxyIsolated         bool
	AutoAlignTimezone     bool
	ScrubTransferMetadata bool
	TargetTimezone        string
	TargetLocale          string
	TargetLanguages       []string
	Country               string
	Measurement           string
	TemperatureUnit       string
	CollationOrder        string
	HasForce24H           bool
	Force24HourTime       bool
	AuditIntervalSec      int
	AuditDisabled         bool
}

type vmEnvGuardState struct {
	policy           EnvAlignPolicy
	auditSeq         uint64
	lastAudit        *guestenv.GuestTelemetry
	lastAuditSeq     uint64
	auditNotify      chan struct{}
	pendingJob       *QuarantineJob
	jobWaiters       map[string]chan quarantine.QuarantineReceipt
	lastScrubKind    ClipKind
	lastScrubHash    string
	lastScrubPayload ClipPayload
	lastScrubChanged bool
}

type envGuardStore struct {
	vms          map[string]*vmEnvGuardState
	onEnvAudit   func(vmKey, vmName string)
	onQuarantine func(vmKey, vmName string, rec quarantine.QuarantineReceipt)
}

func (g *envGuardStore) stateFor(vmKey string, create bool) *vmEnvGuardState {
	key := normalizeVMRegistryKey(vmKey)
	if g.vms == nil {
		if !create {
			return nil
		}
		g.vms = make(map[string]*vmEnvGuardState)
	}
	st := g.vms[key]
	if st == nil && create {
		st = &vmEnvGuardState{}
		g.vms[key] = st
	}
	return st
}

// SetEnvAuditHandler registers an optional callback invoked after valid guest telemetry arrives.
func (s *Server) SetEnvAuditHandler(fn func(vmKey, vmName string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.envGuard.onEnvAudit = fn
}

// SetEnvAlignPolicy updates the proxy-isolated timezone/locale policy for vmKey.
func (s *Server) SetEnvAlignPolicy(vmKey, token string, policy EnvAlignPolicy) {
	policy.TargetTimezone = strings.TrimSpace(policy.TargetTimezone)
	if !host.ValidateIANATimezone(policy.TargetTimezone) {
		policy.TargetTimezone = ""
	}
	policy.TargetLocale = strings.TrimSpace(policy.TargetLocale)
	if !guestenv.ValidateLocale(policy.TargetLocale) {
		policy.TargetLocale = ""
	}
	var langs []string
	for _, l := range policy.TargetLanguages {
		if guestenv.ValidateLanguageTag(l) {
			langs = append(langs, strings.TrimSpace(l))
		}
	}
	policy.TargetLanguages = langs
	if policy.AuditIntervalSec < 0 {
		policy.AuditIntervalSec = 300
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if vm := s.vms[normalizeVMRegistryKey(vmKey)]; vm == nil || (token != "" && vm.token != token) {
		return
	}
	st := s.envGuard.stateFor(vmKey, true)
	st.policy = policy
}

// RequestEnvAudit bumps the monotonic audit sequence served in /v1/config and returns a waiter channel.
func (s *Server) RequestEnvAudit(vmKey string) (uint64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.envGuard.stateFor(vmKey, true)
	st.auditSeq++
	if st.auditSeq == 0 {
		st.auditSeq = 1
	}
	if st.auditNotify == nil {
		st.auditNotify = make(chan struct{})
	}
	return st.auditSeq, st.auditNotify
}

// EnvAuditSnapshot returns the most recent sanitized telemetry within maxAge (0 = any age).
func (s *Server) EnvAuditSnapshot(vmKey string, maxAge time.Duration) (guestenv.GuestTelemetry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.envGuard.stateFor(vmKey, false)
	if st == nil || st.lastAudit == nil {
		return guestenv.GuestTelemetry{}, false
	}
	if maxAge > 0 && time.Since(time.UnixMilli(st.lastAudit.ReportedAt)) > maxAge {
		return guestenv.GuestTelemetry{}, false
	}
	cp := *st.lastAudit
	cp.Languages = append([]string(nil), cp.Languages...)
	cp.Keyboards = append([]string(nil), cp.Keyboards...)
	cp.ChineseFonts = append([]string(nil), cp.ChineseFonts...)
	cp.EnvLeaks = append([]string(nil), cp.EnvLeaks...)
	return cp, true
}

func (s *Server) registerEnvGuardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/v1/env-audit", s.handleEnvAudit)
	mux.HandleFunc("/v1/quarantine-result", s.handleQuarantineResult)
}

func (s *Server) handleEnvAudit(w http.ResponseWriter, r *http.Request) {
	vm := s.authenticate(r)
	if vm == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var raw guestenv.GuestTelemetry
	if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&raw); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	clean := guestenv.SanitizeTelemetry(raw, time.Now())

	s.mu.Lock()
	var fn func(string, string)
	if cur := s.vms[vm.key]; cur != nil && cur.token == vm.token {
		st := s.envGuard.stateFor(vm.key, true)
		st.lastAudit = &clean
		if clean.AuditSeq == 0 || clean.AuditSeq >= st.auditSeq {
			if clean.AuditSeq > 0 {
				st.lastAuditSeq = clean.AuditSeq
			} else {
				st.lastAuditSeq = st.auditSeq
			}
			if st.auditNotify != nil {
				close(st.auditNotify)
				st.auditNotify = make(chan struct{})
			}
		}
		fn = s.envGuard.onEnvAudit
	}
	s.mu.Unlock()

	if fn != nil {
		go fn(vm.key, vm.name)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) buildConfigPayloadLocked(vm *registeredVM, policy ClipboardPolicy) map[string]any {
	st := s.envGuard.stateFor(vm.key, false)
	var env EnvAlignPolicy
	var auditSeq uint64
	var qJob QuarantineJob
	if st != nil {
		env = st.policy
		auditSeq = st.auditSeq
		if st.pendingJob != nil {
			qJob = *st.pendingJob
		}
	}
	tz := resolveConfigTimezone(vm.guestTimezone, env)
	langs := ""
	if len(env.TargetLanguages) > 0 {
		langs = strings.Join(env.TargetLanguages, ",")
	}
	interval := env.AuditIntervalSec
	if env.AuditDisabled {
		interval = 0
	} else if interval == 0 {
		interval = 300
	}
	payload := map[string]any{
		"vm":                       vm.name,
		"window_report_generation": vm.windowReportGen,
		"prevent_sleep":            vm.preventSleep,
		"webdav_drop_path":         "/dav-drop/" + vm.name + "/",
		"host_dns_enabled":         vm.hostDNSEnabled && !env.ProxyIsolated,
		"timezone":                 tz,
		"env_country":              strings.ToUpper(strings.TrimSpace(env.Country)),
		"env_locale":               env.TargetLocale,
		"env_languages":            langs,
		"env_measurement":          strings.TrimSpace(env.Measurement),
		"env_temperature":          strings.TrimSpace(env.TemperatureUnit),
		"env_collation":            strings.TrimSpace(env.CollationOrder),
		"env_audit_seq":            auditSeq,
		"env_align_interval_sec":   interval,
		"host_utc_unix":            time.Now().Unix(),
		"quarantine_job_id":        qJob.JobID,
		"quarantine_action":        qJob.Action,
		"quarantine_batch_id":      qJob.BatchID,
		"quarantine_categories":    strings.Join(qJob.Categories, ","),
		"webdav_path":              "/dav/" + vm.name + "/",
		"shared_drives":            enabledDriveLetters(vm),
		"shared_folders_count":     len(vm.resolvedFolders),
		"clipboard_enabled":        policy.Enabled,
		"clipboard_direction":      policy.Direction,
		"clipboard_sync_images":    policy.SyncImages,
		"clipboard_max_bytes":      policy.MaxImageBytes,
		"clipboard_sync_files":     policy.Enabled && policy.SyncFiles,
		"clipboard_max_file_bytes": policy.MaxFileBytes,
		"clipboard_upload_files":   policy.allowsGuestToHostFiles() && s.clipboardFileUploadsAvailableLocked(),
	}
	if env.HasForce24H {
		payload["env_force_24h"] = env.Force24HourTime
	}
	return payload
}

func resolveConfigTimezone(setting string, env EnvAlignPolicy) string {
	if env.ProxyIsolated {
		switch setting {
		case "off":
			return ""
		case "", "host", "egress":
			if env.AutoAlignTimezone && host.ValidateIANATimezone(env.TargetTimezone) {
				return env.TargetTimezone
			}
			return ""
		default:
			return ResolveEffectiveTimezone(setting, "")
		}
	}
	if setting == "egress" {
		if host.ValidateIANATimezone(env.TargetTimezone) {
			return env.TargetTimezone
		}
		return ""
	}
	return effectiveTimezone(setting)
}
