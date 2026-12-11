package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/Nwflower/reims-go/internal/proxybridge"
)

func normalizeVMMapKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func (a *App) lockEgressVM(name string) func() {
	key := normalizeVMMapKey(name)
	a.egressOpMu.Lock()
	if a.egressOpLocks == nil {
		a.egressOpLocks = make(map[string]*sync.Mutex)
	}
	mu := a.egressOpLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		a.egressOpLocks[key] = mu
	}
	a.egressOpMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (a *App) forgetVMEgressState(name string) {
	key := normalizeVMMapKey(name)
	if key == "" {
		return
	}
	a.stopProxyEgressMonitor(name)
	a.egressMu.Lock()
	delete(a.egressReports, key)
	delete(a.egressVMDirs, key)
	a.egressMu.Unlock()

	a.egressOpMu.Lock()
	delete(a.egressOpLocks, key)
	a.egressOpMu.Unlock()

	a.proxyMu.Lock()
	delete(a.proxyProviderVMs, key)
	a.proxyMu.Unlock()
}

func (a *App) rememberProxyVMDir(name, vmDir string) {
	key := normalizeVMMapKey(name)
	if key == "" || strings.TrimSpace(vmDir) == "" {
		return
	}
	a.egressMu.Lock()
	if a.egressVMDirs == nil {
		a.egressVMDirs = make(map[string]string)
	}
	a.egressVMDirs[key] = vmDir
	a.egressMu.Unlock()
}

func (a *App) resolveProxyVMDir(name string) string {
	key := normalizeVMMapKey(name)
	if key == "" {
		return ""
	}
	a.egressMu.Lock()
	dir := a.egressVMDirs[key]
	a.egressMu.Unlock()
	if dir != "" {
		return dir
	}
	a.proxyMu.Lock()
	if b := a.proxyBridges[key]; b != nil {
		dir = b.Config().VMDir
	}
	a.proxyMu.Unlock()
	if dir != "" {
		return dir
	}
	if vm, err := a.resolveVMInfo(driver.BuiltinReimsMacOSDriverID, name); err == nil && vm.Directory != "" {
		a.rememberProxyVMDir(name, vm.Directory)
		return vm.Directory
	}
	return ""
}

func (a *App) resolveEgressPolicy(vmName string) egressguard.ExitPolicy {
	policy := egressguard.ExitPolicy{
		Mode:              egressguard.GateModeEnforce,
		AutoPinFirstIP:    true,
		MaxDistinctIPs48h: 3,
		MaxCountries48h:   1,
		CheckIntervalSec:  300,
		ProbeTimeoutSec:   8,
		FailOnUnknown:     true,
	}
	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr != nil {
		m := mgr.GetSettings(builtin.IDProxyBridge, "", false)
		if scopeKey, ok := a.proxyVMOverrideScope(mgr, vmName); ok {
			m = mgr.GetSettings(builtin.IDProxyBridge, scopeKey, false)
		}
		policy.Mode = settingString(m, "egress_gate_mode", egressguard.GateModeEnforce)
		if raw, has := m["egress_blocked_countries"].(string); has {
			policy.BlockedCountries = egressguard.ParseCountryList(raw)
		}
		policy.AllowedCountries = egressguard.ParseCountryList(settingString(m, "egress_allowed_countries", ""))
		policy.PinExitIP = settingString(m, "egress_pin_ip", "")
		policy.AutoPinFirstIP = settingBool(m, "egress_auto_pin_first_ip", true)
		policy.MaxDistinctIPs48h = settingInt(m, "egress_max_ips_48h", 3)
		policy.MaxCountries48h = settingInt(m, "egress_max_countries_48h", 1)
		policy.CheckIntervalSec = settingInt(m, "egress_check_interval_sec", 300)
		policy.FailOnUnknown = settingBool(m, "egress_fail_on_unknown", true)
	}
	a.egressMu.Lock()
	if len(a.egressProbeEndpoints) > 0 {
		policy.Endpoints = append([]string(nil), a.egressProbeEndpoints...)
	}
	a.egressMu.Unlock()
	return egressguard.NormalizePolicy(policy)
}

func effectivePinnedIP(policy egressguard.ExitPolicy, st egressguard.VMState) string {
	if pin := strings.TrimSpace(policy.PinExitIP); pin != "" {
		return pin
	}
	if policy.AutoPinFirstIP {
		return strings.TrimSpace(st.PinnedIP)
	}
	return ""
}

func (a *App) preStartProxyEgressGate(ctx context.Context, vmName, vmDir string, cfg proxybridge.RuntimeConfig) error {
	policy := a.resolveEgressPolicy(vmName)
	if policy.Mode == egressguard.GateModeOff {
		return nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Duration(policy.ProbeTimeoutSec+5)*time.Second)
	defer cancel()
	rep := a.runAndApplyProxyEgress(probeCtx, vmName, vmDir, cfg, nil, true)
	if policy.Mode == egressguard.GateModeEnforce && !rep.LeaseOpen {
		return networkmsg.Error("egress_gate_blocked", nil, "reason", rep.LeaseRevokedReason)
	}
	return nil
}

func (a *App) runAndApplyProxyEgress(
	ctx context.Context,
	vmName, vmDir string,
	cfg proxybridge.RuntimeConfig,
	bridge *proxybridge.Bridge,
	persist bool,
) egressguard.StatusReport {
	unlock := a.lockEgressVM(vmName)
	defer unlock()

	policy := a.resolveEgressPolicy(vmName)
	st, _ := egressguard.LoadState(vmDir)
	now := time.Now()
	st.History = egressguard.PruneHistory(st.History, now)

	rep := egressguard.RunAudit(ctx, egressguard.AuditRequest{
		VMName:  vmName,
		Runtime: cfg,
		Policy:  policy,
		State:   st,
		Bridge:  bridge,
	})
	if persist {
		egressguard.RecordObservation(&st, rep.Snapshot, policy, rep.Overall, now)
		if err := egressguard.SaveState(vmDir, st); err != nil {
			a.emitVMLog(vmName, "[egress] persist state failed: "+err.Error())
		}
	}
	rep.PinnedIP = effectivePinnedIP(policy, st)
	rep.HistoryCount = len(st.History)
	a.applyEgressReportLocked(vmName, vmDir, bridge, rep)
	return rep
}

func (a *App) applyEgressReportLocked(vmName, vmDir string, bridge *proxybridge.Bridge, rep egressguard.StatusReport) {
	key := normalizeVMMapKey(vmName)
	a.egressMu.Lock()
	prev := a.egressReports[key]
	prevOpen := prev == nil || prev.LeaseOpen
	cp := rep
	if a.egressReports == nil {
		a.egressReports = make(map[string]*egressguard.StatusReport)
	}
	a.egressReports[key] = &cp
	a.egressMu.Unlock()

	if bridge != nil {
		bridge.SetGateBlocked(!rep.LeaseOpen, rep.LeaseRevokedReason)
	}

	if !rep.LeaseOpen && prevOpen {
		a.emitVMLog(vmName, networkmsg.Text(a.locale(), "log.egress_revoked", "reason", rep.LeaseRevokedReason))
		a.recordVMActivity(VMActivityEvent{
			VMKey:     a.normalizeVMKey(vmName),
			Level:     "error",
			Category:  "network",
			Code:      "egress_blocked",
			TitleKey:  "vmActivityEgressBlocked",
			DetailKey: "vmActivityEgressBlockedDetail",
			Params:    map[string]string{"reason": rep.LeaseRevokedReason},
		})
	} else if rep.LeaseOpen && prev != nil && !prevOpen {
		a.emitVMLog(vmName, networkmsg.Text(a.locale(), "log.egress_restored"))
		a.recordVMActivity(VMActivityEvent{
			VMKey:    a.normalizeVMKey(vmName),
			Level:    "info",
			Category: "network",
			Code:     "egress_restored",
			TitleKey: "vmActivityEgressRestored",
		})
	}
	a.syncProxyEgressGuestEnv(vmName, vmDir, rep)
	a.emit("reims:egress-updated", map[string]string{"vm": vmName})
}

func (a *App) startProxyEgressMonitor(vmName, vmDir string) {
	key := normalizeVMMapKey(vmName)
	if key == "" {
		return
	}
	a.stopProxyEgressMonitor(vmName)
	policy := a.resolveEgressPolicy(vmName)
	if policy.Mode == egressguard.GateModeOff || policy.CheckIntervalSec <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(a.baseCtx())
	a.egressMu.Lock()
	if a.egressMonitors == nil {
		a.egressMonitors = make(map[string]context.CancelFunc)
	}
	a.egressMonitors[key] = cancel
	a.egressMu.Unlock()

	interval := time.Duration(policy.CheckIntervalSec) * time.Second
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			a.proxyMu.Lock()
			bridge := a.proxyBridges[key]
			a.proxyMu.Unlock()
			if bridge == nil {
				return
			}
			dir := vmDir
			if dir == "" {
				dir = bridge.Config().VMDir
			}
			cfg, err := a.resolveProxyRuntimeConfig(vmName)
			if err != nil {
				bridge.SetGateBlocked(true, err.Error())
				continue
			}
			a.runAndApplyProxyEgress(ctx, vmName, dir, cfg, bridge, true)
		}
	}()
}

func (a *App) stopProxyEgressMonitor(vmName string) {
	key := normalizeVMMapKey(vmName)
	a.egressMu.Lock()
	cancel := a.egressMonitors[key]
	delete(a.egressMonitors, key)
	a.egressMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) stopAllProxyEgressMonitors() {
	a.egressMu.Lock()
	mons := a.egressMonitors
	a.egressMonitors = nil
	a.egressMu.Unlock()
	for _, cancel := range mons {
		if cancel != nil {
			cancel()
		}
	}
}

func (a *App) recheckRunningProxyEgress(targets []proxyBridgeTarget) {
	for _, t := range targets {
		dir := t.bridge.Config().VMDir
		a.rememberProxyVMDir(t.name, dir)
		policy := a.resolveEgressPolicy(t.name)
		if policy.Mode == egressguard.GateModeOff {
			a.stopProxyEgressMonitor(t.name)
			cfg, err := a.resolveProxyRuntimeConfig(t.name)
			if err != nil {
				t.bridge.SetGateBlocked(true, err.Error())
				continue
			}
			t.bridge.SetGateBlocked(false, "")
			a.runAndApplyProxyEgress(a.baseCtx(), t.name, dir, cfg, t.bridge, false)
			continue
		}
		go func(target proxyBridgeTarget, vmDir string, timeoutSec int) {
			cfg, err := a.resolveProxyRuntimeConfig(target.name)
			if err != nil {
				target.bridge.SetGateBlocked(true, err.Error())
				return
			}
			probeCtx, cancel := context.WithTimeout(a.baseCtx(), time.Duration(timeoutSec+5)*time.Second)
			defer cancel()
			a.runAndApplyProxyEgress(probeCtx, target.name, vmDir, cfg, target.bridge, true)
			a.proxyMu.Lock()
			stillActive := a.proxyBridges[normalizeVMMapKey(target.name)] == target.bridge
			a.proxyMu.Unlock()
			if stillActive {
				a.startProxyEgressMonitor(target.name, vmDir)
			}
		}(t, dir, policy.ProbeTimeoutSec)
	}
}

// GetVMProxyEgressStatus returns the latest cached or persisted egress audit report.
func (a *App) GetVMProxyEgressStatus(name string) (report egressguard.StatusReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	key := normalizeVMMapKey(name)
	policy := a.resolveEgressPolicy(name)
	vmDir := a.resolveProxyVMDir(name)
	st, _ := egressguard.LoadState(vmDir)

	a.egressMu.Lock()
	cached := a.egressReports[key]
	a.egressMu.Unlock()

	if cached != nil {
		report = *cached
	} else {
		ks := proxybridge.VerifyKillSwitchClassifier(proxybridge.RuntimeConfig{})
		overall := egressguard.VerdictUnknown
		if policy.Mode == egressguard.GateModeOff {
			overall = egressguard.VerdictPass
		}
		report = egressguard.StatusReport{
			VMName:       name,
			GateMode:     policy.Mode,
			Overall:      overall,
			LeaseOpen:    true,
			PinnedIP:     effectivePinnedIP(policy, st),
			HistoryCount: len(st.History),
			Snapshot:     st.LastExit,
			Checks: []egressguard.ProbeCheck{
				{ID: "killswitch_ipv6", Verdict: boolVerdict(ks.IPv6Blocked && ks.AAAASuppressed)},
				{ID: "killswitch_stun", Verdict: boolVerdict(ks.STUNBlocked && ks.QUICBlocked)},
			},
		}
	}

	a.proxyMu.Lock()
	bridge := a.proxyBridges[key]
	a.proxyMu.Unlock()
	if bridge != nil {
		blocked, reason := bridge.GateStatus()
		report.LeaseOpen = !blocked
		if blocked {
			report.LeaseRevokedReason = reason
		}
		report.GateMode = policy.Mode
	}
	return report, nil
}

// CheckVMProxyEgress runs a fresh proxy exit, country/pin/48h drift, DNS, and Kill Switch audit.
func (a *App) CheckVMProxyEgress(name string) (report egressguard.StatusReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	if !a.proxyPluginEnabled() {
		return report, networkmsg.Error("proxy_plugin_disabled", nil)
	}
	cfg, err := a.resolveProxyRuntimeConfig(name)
	if err != nil {
		return report, err
	}
	a.proxyMu.Lock()
	bridge := a.proxyBridges[normalizeVMMapKey(name)]
	a.proxyMu.Unlock()
	vmDir := a.resolveProxyVMDir(name)
	policy := a.resolveEgressPolicy(name)
	probeCtx, cancel := context.WithTimeout(a.baseCtx(), time.Duration(policy.ProbeTimeoutSec+5)*time.Second)
	defer cancel()
	return a.runAndApplyProxyEgress(probeCtx, name, vmDir, cfg, bridge, true), nil
}

// ApproveVMProxyExit trusts a newly observed non-blocked exit IP, re-pins it,
// resets the 48-hour drift baseline, and restores active lease enforcement.
func (a *App) ApproveVMProxyExit(name string) (report egressguard.StatusReport, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return report, networkmsg.Error("vm_name_missing", nil)
	}
	if !a.proxyPluginEnabled() {
		return report, networkmsg.Error("proxy_plugin_disabled", nil)
	}
	cfg, err := a.resolveProxyRuntimeConfig(name)
	if err != nil {
		return report, err
	}
	policy := a.resolveEgressPolicy(name)
	vmDir := a.resolveProxyVMDir(name)
	a.proxyMu.Lock()
	bridge := a.proxyBridges[normalizeVMMapKey(name)]
	a.proxyMu.Unlock()

	probeCtx, cancel := context.WithTimeout(a.baseCtx(), time.Duration(policy.ProbeTimeoutSec+5)*time.Second)
	defer cancel()
	pre := egressguard.RunAudit(probeCtx, egressguard.AuditRequest{
		VMName:  name,
		Runtime: cfg,
		Policy:  policy,
		Bridge:  bridge,
	})
	if pre.Snapshot == nil || strings.TrimSpace(pre.Snapshot.IP) == "" {
		reason := firstNonEmptyStr(pre.LeaseRevokedReason, "egress_probe_unknown")
		return pre, networkmsg.Error("egress_gate_blocked", nil, "reason", reason)
	}
	for _, c := range pre.Checks {
		switch c.ID {
		case "policy_country", "probe_dns", "killswitch_ipv6", "killswitch_stun":
			if c.Verdict != egressguard.VerdictPass {
				a.emit("reims:egress-updated", map[string]string{"vm": name})
				return pre, networkmsg.Error("egress_gate_blocked", nil, "reason", firstNonEmptyStr(c.Code, c.ID))
			}
		case "policy_ip_pin":
			if strings.TrimSpace(policy.PinExitIP) != "" && c.Verdict != egressguard.VerdictPass {
				a.emit("reims:egress-updated", map[string]string{"vm": name})
				return pre, networkmsg.Error("egress_gate_blocked", nil, "reason", firstNonEmptyStr(c.Code, c.ID))
			}
		}
	}

	unlock := a.lockEgressVM(name)
	defer unlock()

	now := time.Now()
	st, _ := egressguard.LoadState(vmDir)
	st.History = egressguard.PruneHistory(st.History, now)
	egressguard.ApproveExit(&st, pre.Snapshot, now)
	if err := egressguard.SaveState(vmDir, st); err != nil {
		return pre, err
	}

	effectivePin := effectivePinnedIP(policy, st)
	checks, overall, distinctIPs, countries, needsApproval, reason := egressguard.EvaluateExit(
		policy, pre.Snapshot, nil, false, st.History, effectivePin, st.ApprovedAt, now,
	)
	for _, c := range pre.Checks {
		if c.ID == "probe_dns" || c.ID == "killswitch_ipv6" || c.ID == "killswitch_stun" {
			checks = append(checks, c)
		}
	}
	leaseOpen := true
	revokedReason := ""
	if policy.Mode == egressguard.GateModeAudit {
		if overall != egressguard.VerdictPass {
			revokedReason = reason
		}
	} else if policy.Mode != egressguard.GateModeOff {
		if !(overall == egressguard.VerdictPass || (overall == egressguard.VerdictUnknown && !policy.FailOnUnknown)) {
			leaseOpen = false
			revokedReason = reason
		}
	}
	report = egressguard.StatusReport{
		VMName:             name,
		GateMode:           policy.Mode,
		Overall:            overall,
		LeaseOpen:          leaseOpen,
		LeaseRevokedReason: revokedReason,
		PinnedIP:           effectivePin,
		HistoryCount:       len(st.History),
		DistinctIPs48h:     distinctIPs,
		Countries48h:       countries,
		NeedsApproval:      needsApproval,
		Snapshot:           pre.Snapshot,
		Checks:             checks,
		CheckedAt:          now.UnixMilli(),
	}
	a.applyEgressReportLocked(name, vmDir, bridge, report)
	if !report.LeaseOpen {
		return report, networkmsg.Error("egress_gate_blocked", nil, "reason", report.LeaseRevokedReason)
	}
	return report, nil
}

func boolVerdict(ok bool) egressguard.Verdict {
	if ok {
		return egressguard.VerdictPass
	}
	return egressguard.VerdictFail
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
