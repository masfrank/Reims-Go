package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/guestenv"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
)

func readNetworkRecordMode(vmDir string) string {
	if strings.TrimSpace(vmDir) == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(vmDir, ".reims-go-network.json"))
	if err != nil {
		return ""
	}
	var rec struct {
		Version int    `json:"version"`
		Mode    string `json:"mode"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return ""
	}
	if rec.Version != 0 && rec.Version != 1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(rec.Mode))
}

func (a *App) isProxyModeVM(vmName, vmDir string) bool {
	if key := normalizeVMMapKey(vmName); key != "" {
		a.proxyMu.Lock()
		_, open := a.proxyBridges[key]
		a.proxyMu.Unlock()
		if open {
			return true
		}
	}
	return readNetworkRecordMode(vmDir) == "proxy"
}

func (a *App) resolveGuestEnvSettings(vmName string) (autoAlignTZ bool, localeMode string, auditIntervalSec int) {
	autoAlignTZ = true
	localeMode = guestenv.LocaleModeEnglish
	auditIntervalSec = 300

	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr == nil {
		return autoAlignTZ, localeMode, auditIntervalSec
	}
	m := mgr.GetSettings(builtin.IDProxyBridge, "", false)
	if scopeKey, ok := a.proxyVMOverrideScope(mgr, vmName); ok {
		m = mgr.GetSettings(builtin.IDProxyBridge, scopeKey, false)
	}
	autoAlignTZ = settingBool(m, "env_auto_align_timezone", true)
	localeMode = guestenv.NormalizeLocaleMode(settingString(m, "env_locale_mode", guestenv.LocaleModeEnglish))
	auditIntervalSec = settingInt(m, "env_audit_interval_sec", 300)
	if auditIntervalSec < 0 {
		auditIntervalSec = 0
	} else if auditIntervalSec > 3600 {
		auditIntervalSec = 3600
	}
	return autoAlignTZ, localeMode, auditIntervalSec
}

func (a *App) resolveTransferScrubEnabled(vmName, vmDir string) bool {
	if !a.isProxyModeVM(vmName, vmDir) {
		return false
	}
	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr == nil {
		return true
	}
	m := mgr.GetSettings(builtin.IDProxyBridge, "", false)
	if scopeKey, ok := a.proxyVMOverrideScope(mgr, vmName); ok {
		m = mgr.GetSettings(builtin.IDProxyBridge, scopeKey, false)
	}
	return settingBool(m, "transfer_scrub_metadata", true)
}

func (a *App) observedExitForVM(vmName, vmDir string) (country, timezone string) {
	var snap *egressguard.ExitSnapshot
	if key := normalizeVMMapKey(vmName); key != "" {
		a.egressMu.Lock()
		if rep := a.egressReports[key]; rep != nil && rep.Snapshot != nil {
			cp := *rep.Snapshot
			snap = &cp
		}
		a.egressMu.Unlock()
	}
	if snap == nil && strings.TrimSpace(vmDir) != "" {
		if st, err := egressguard.LoadState(vmDir); err == nil && st.LastExit != nil {
			snap = st.LastExit
		}
	}
	if snap == nil {
		return "", ""
	}
	cc := strings.ToUpper(strings.TrimSpace(snap.Country))
	tz := strings.TrimSpace(snap.Timezone)
	if cc != "" || tz != "" {
		prof := guestenv.ResolveProfile(cc, tz, guestenv.LocaleModeOff)
		tz = prof.Timezone
	}
	return cc, tz
}

func (a *App) buildGuestToolsEnvPolicy(vmName, vmDir string, exitOverride ...*egressguard.ExitSnapshot) guesttools.EnvAlignPolicy {
	proxyIsolated := a.isProxyModeVM(vmName, vmDir)
	autoAlignTZ, localeMode, auditIntervalSec := a.resolveGuestEnvSettings(vmName)
	policy := guesttools.EnvAlignPolicy{
		ProxyIsolated:         proxyIsolated,
		AutoAlignTimezone:     autoAlignTZ,
		ScrubTransferMetadata: a.resolveTransferScrubEnabled(vmName, vmDir),
		AuditIntervalSec:      auditIntervalSec,
		AuditDisabled:         auditIntervalSec == 0,
	}
	if !proxyIsolated {
		return policy
	}
	var exitCC, exitTZ string
	if len(exitOverride) > 0 && exitOverride[0] != nil && (exitOverride[0].Country != "" || exitOverride[0].Timezone != "") {
		exitCC = strings.ToUpper(strings.TrimSpace(exitOverride[0].Country))
		exitTZ = strings.TrimSpace(exitOverride[0].Timezone)
	} else {
		exitCC, exitTZ = a.observedExitForVM(vmName, vmDir)
	}
	profile := guestenv.ResolveProfile(exitCC, exitTZ, localeMode)
	policy.Country = profile.Country
	policy.Measurement = profile.Measurement
	policy.TemperatureUnit = profile.TemperatureUnit
	policy.CollationOrder = profile.CollationOrder
	policy.Force24HourTime = profile.Force24HourTime
	policy.HasForce24H = profile.Country != ""
	if autoAlignTZ {
		policy.TargetTimezone = profile.Timezone
	}
	if exitCC != "" || exitTZ != "" || localeMode == guestenv.LocaleModeEnglish {
		policy.TargetLocale = profile.Locale
		policy.TargetLanguages = profile.Languages
	}
	return policy
}

func (a *App) applyGuestToolsEnvPolicy(srv *guesttools.Server, vmDir string, cfg guesttools.VMConfig) {
	if srv == nil || strings.TrimSpace(cfg.VMName) == "" {
		return
	}
	policy := a.buildGuestToolsEnvPolicy(cfg.VMName, vmDir)
	vmKey := driver.NewVMRef(cfg.DriverID, cfg.VMName).Key()
	srv.SetEnvAlignPolicy(vmKey, cfg.Token, policy)
}

func (a *App) enforceProxyTimezoneIsolation(vmName, vmDir string) {
	if strings.TrimSpace(vmName) == "" || strings.TrimSpace(vmDir) == "" {
		return
	}
	unlock := a.lockGuestToolsVM(vmName)
	defer unlock()
	if err := requireGuestToolsVM(vmDir); err != nil {
		return
	}
	cfg, configured, err := guesttools.ReadVMConfigStrict(vmDir)
	if err != nil || !configured {
		return
	}
	if cfg.GuestTimezone == "" || cfg.GuestTimezone == "host" {
		cfg.GuestTimezone = "egress"
		_ = guesttools.SaveVMConfig(vmDir, cfg)
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil {
		srv.SetTimezone(driver.NewVMRef(cfg.DriverID, cfg.VMName).Key(), cfg.Token, cfg.GuestTimezone)
		a.applyGuestToolsEnvPolicy(srv, vmDir, cfg)
	}
}

func (a *App) clearProxyTimezoneIsolation(vmName, vmDir string) {
	if strings.TrimSpace(vmName) == "" || strings.TrimSpace(vmDir) == "" {
		return
	}
	unlock := a.lockGuestToolsVM(vmName)
	defer unlock()
	if err := requireGuestToolsVM(vmDir); err != nil {
		return
	}
	cfg, configured, err := guesttools.ReadVMConfigStrict(vmDir)
	if err != nil || !configured {
		return
	}
	if cfg.GuestTimezone == "egress" {
		cfg.GuestTimezone = "off"
		_ = guesttools.SaveVMConfig(vmDir, cfg)
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil {
		srv.SetTimezone(driver.NewVMRef(cfg.DriverID, cfg.VMName).Key(), cfg.Token, cfg.GuestTimezone)
		a.applyGuestToolsEnvPolicy(srv, vmDir, cfg)
	}
}

func (a *App) syncProxyEgressGuestEnv(vmName, vmDir string, rep egressguard.StatusReport) {
	if strings.TrimSpace(vmName) == "" || strings.TrimSpace(vmDir) == "" {
		return
	}
	unlock := a.lockGuestToolsVM(vmName)
	cfg, configured, err := guesttools.ReadVMConfigStrict(vmDir)
	unlock()
	if err == nil && configured {
		a.mu.Lock()
		srv := a.guestTools
		a.mu.Unlock()
		if srv != nil {
			policy := a.buildGuestToolsEnvPolicy(vmName, vmDir, rep.Snapshot)
			srv.SetEnvAlignPolicy(driver.NewVMRef(cfg.DriverID, cfg.VMName).Key(), cfg.Token, policy)
		}
	}
	a.emit("reims:guest-env-updated", map[string]string{"vm": vmName})
}

func (a *App) handleGuestEnvAuditReported(_, vmName string) {
	if strings.TrimSpace(vmName) == "" {
		return
	}
	a.emit("reims:guest-env-updated", map[string]string{"vm": vmName})
}

// GetVMGuestEnvAudit returns the latest read-only guest environment & fingerprint audit.
func (a *App) GetVMGuestEnvAudit(name string) (report guestenv.EnvAuditReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	vm, err := a.resolveVMInfo("", name)
	if err != nil {
		return report, err
	}
	return a.collectGuestEnvAuditReport(vm), nil
}

// RunVMGuestEnvAudit refreshes environment alignment policy and requests a fresh guest audit snapshot.
func (a *App) RunVMGuestEnvAudit(name string) (report guestenv.EnvAuditReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	vm, err := a.resolveVMInfo("", name)
	if err != nil {
		return report, err
	}
	var cfg guesttools.VMConfig
	var configured bool
	if vm.Directory != "" {
		unlock := a.lockGuestToolsVM(vm.Name)
		cfg, configured, _ = guesttools.ReadVMConfigStrict(vm.Directory)
		unlock()
	}

	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil && configured {
		a.applyGuestToolsEnvPolicy(srv, vm.Directory, cfg)
		vmKey := driver.NewVMRef(cfg.DriverID, vm.Name).Key()
		status := srv.Status(vmKey, 30*time.Second)
		if vm.State == "running" && status.Connected && status.AgentVersion >= guesttools.EnvGuardAgentVersion {
			_, waitCh := srv.RequestEnvAudit(vmKey)
			select {
			case <-waitCh:
			case <-time.After(12 * time.Second):
			}
		}
	}
	report = a.collectGuestEnvAuditReport(vm)
	a.emit("reims:guest-env-updated", map[string]string{"vm": vm.Name})
	return report, nil
}

// SyncVMGuestEnv enforces proxy timezone isolation and aligns guest locale/languages to the active exit.
func (a *App) SyncVMGuestEnv(name string) (report guestenv.EnvAuditReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	vm, err := a.resolveVMInfo("", name)
	if err != nil {
		return report, err
	}
	if a.isProxyModeVM(vm.Name, vm.Directory) {
		a.enforceProxyTimezoneIsolation(vm.Name, vm.Directory)
	}
	var cfg guesttools.VMConfig
	var configured bool
	if vm.Directory != "" {
		unlock := a.lockGuestToolsVM(vm.Name)
		cfg, configured, _ = guesttools.ReadVMConfigStrict(vm.Directory)
		unlock()
	}

	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil && configured {
		a.applyGuestToolsEnvPolicy(srv, vm.Directory, cfg)
		vmKey := driver.NewVMRef(cfg.DriverID, vm.Name).Key()
		status := srv.Status(vmKey, 30*time.Second)
		if vm.State == "running" && status.Connected && status.AgentVersion >= guesttools.EnvGuardAgentVersion {
			_, waitCh := srv.RequestEnvAudit(vmKey)
			select {
			case <-waitCh:
			case <-time.After(12 * time.Second):
			}
		}
	}
	report = a.collectGuestEnvAuditReport(vm)
	a.emit("reims:guest-env-updated", map[string]string{"vm": vm.Name})
	a.emitStateChanged()
	return report, nil
}

func (a *App) collectGuestEnvAuditReport(vm driver.VMInfo) guestenv.EnvAuditReport {
	var cfg guesttools.VMConfig
	var configured bool
	if vm.Directory != "" {
		unlock := a.lockGuestToolsVM(vm.Name)
		cfg, configured, _ = guesttools.ReadVMConfigStrict(vm.Directory)
		unlock()
	}
	netMode := "direct"
	if a.isProxyModeVM(vm.Name, vm.Directory) {
		netMode = "proxy"
	} else if recMode := readNetworkRecordMode(vm.Directory); recMode != "" {
		netMode = recMode
	}
	proxyIsolated := netMode == "proxy"
	autoAlignTZ, localeMode, _ := a.resolveGuestEnvSettings(vm.Name)
	exitCC, exitTZ := a.observedExitForVM(vm.Name, vm.Directory)

	in := guestenv.AuditInput{
		VMName:               vm.Name,
		NetworkMode:          netMode,
		ProxyIsolated:        proxyIsolated,
		HostTimezone:         host.DetectHostTimezone(),
		TimezoneSetting:      cfg.GuestTimezone,
		AutoAlignTimezone:    autoAlignTZ,
		LocaleMode:           localeMode,
		ExitCountry:          exitCC,
		ExitTimezone:         exitTZ,
		RequiredAgentVersion: guesttools.EnvGuardAgentVersion,
		Now:                  time.Now(),
	}

	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil {
		vmKey := vm.Ref().Key()
		if configured {
			vmKey = driver.NewVMRef(cfg.DriverID, vm.Name).Key()
		}
		if vm.State == "running" {
			gs := srv.Status(vmKey, 30*time.Second)
			in.GuestConnected = gs.Connected
			in.GuestAgentVersion = gs.AgentVersion
			in.GuestAppliedTZ = gs.TimezoneApplied
			in.TimezoneHelperReady = gs.TimezoneHelperReady
			in.TimezoneError = gs.TimezoneError
		}
		if tel, ok := srv.EnvAuditSnapshot(vmKey, 0); ok {
			cp := tel
			if cp.AgentVersion > in.GuestAgentVersion {
				in.GuestAgentVersion = cp.AgentVersion
			}
			in.Telemetry = &cp
		}
	}
	return guestenv.EvaluateAudit(in)
}
