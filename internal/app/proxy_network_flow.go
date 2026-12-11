package app

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/packetbridge"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/Nwflower/reims-go/internal/proxybridge"
	rt "github.com/Nwflower/reims-go/internal/runtime"
)

type proxyBridgeTarget struct {
	name   string
	bridge *proxybridge.Bridge
}

func (a *App) proxyPluginEnabled() bool {
	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr == nil {
		return true
	}
	if mgr.Registry().IsActive(builtin.IDProxyBridge) {
		return true
	}
	return mgr.DesiredFor(builtin.IDProxyBridge, true) && mgr.Registry().StateOf(builtin.IDProxyBridge) != plugin.StateFailed
}

func (a *App) lockProxyVM(name string) func() {
	key := strings.ToLower(strings.TrimSpace(name))
	a.proxyMu.Lock()
	if a.proxyVMOpLocks == nil {
		a.proxyVMOpLocks = make(map[string]*sync.Mutex)
	}
	mu := a.proxyVMOpLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		a.proxyVMOpLocks[key] = mu
	}
	a.proxyMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (a *App) ensureProxyBridge(name, vmDir, qemuPath, mac, socketPath string, cfg proxybridge.RuntimeConfig) (*proxybridge.Bridge, error) {
	unlock := a.lockProxyVM(name)
	defer unlock()
	a.rememberProxyVMDir(name, vmDir)

	socketPath = normalizeSocketPath(socketPath)
	a.proxyMu.Lock()
	if a.proxyBridgesStopped {
		a.proxyMu.Unlock()
		return nil, networkmsg.Error("proxy_plugin_disabled", nil)
	}
	if a.proxyBridges == nil {
		a.proxyBridges = make(map[string]*proxybridge.Bridge)
	}
	existing := a.proxyBridges[name]
	a.proxyMu.Unlock()

	if existing != nil {
		cur := existing.Config()
		if cur.GuestMAC == mac &&
			sameSocketPath(cur.SocketPath, socketPath) &&
			cur.VMDir == vmDir &&
			cur.QEMUPath == qemuPath {
			if err := existing.UpdateConfig(cfg); err != nil {
				return nil, err
			}
			a.startProxyEgressMonitor(name, vmDir)
			a.enforceProxyTimezoneIsolation(name, vmDir)
			return existing, nil
		}
		_ = existing.Close()
		a.proxyMu.Lock()
		if a.proxyBridges[name] == existing {
			delete(a.proxyBridges, name)
		}
		a.proxyMu.Unlock()
	}

	if err := a.preStartProxyEgressGate(a.baseCtx(), name, vmDir, cfg); err != nil {
		return nil, err
	}

	bridge, err := proxybridge.Open(proxybridge.BridgeConfig{
		SocketPath: socketPath,
		GuestMAC:   mac,
		VMDir:      vmDir,
		QEMUPath:   qemuPath,
		Runtime:    cfg,
		OnLog: func(line string) {
			a.emitVMLog(name, "[proxy] "+line)
		},
	})
	if err != nil {
		return nil, err
	}
	a.proxyMu.Lock()
	if a.proxyBridgesStopped {
		a.proxyMu.Unlock()
		_ = bridge.Close()
		return nil, networkmsg.Error("proxy_plugin_disabled", nil)
	}
	a.proxyBridges[name] = bridge
	a.proxyMu.Unlock()
	a.startProxyEgressMonitor(name, vmDir)
	a.enforceProxyTimezoneIsolation(name, vmDir)
	return bridge, nil
}

func (a *App) stopProxyBridge(name string) {
	a.stopProxyEgressMonitor(name)
	unlock := a.lockProxyVM(name)
	defer unlock()
	a.proxyMu.Lock()
	bridge := a.proxyBridges[name]
	delete(a.proxyBridges, name)
	a.proxyMu.Unlock()
	if bridge != nil {
		_ = bridge.Close()
	}
}

func (a *App) closeProxyBridges() {
	a.stopAllProxyEgressMonitors()
	a.proxyMu.Lock()
	a.proxyBridgesStopped = true
	bridges := a.proxyBridges
	a.proxyBridges = nil
	a.proxyMu.Unlock()
	for name, bridge := range bridges {
		unlock := a.lockProxyVM(name)
		_ = bridge.Close()
		unlock()
	}
}

func (a *App) startProxyBridgeRestore(parent context.Context, restore func(context.Context)) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	a.proxyMu.Lock()
	a.proxyBridgesStopped = false
	a.proxyMu.Unlock()
	go func() {
		defer close(done)
		restore(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

func (a *App) restoreProxyBridgesHook(ctx context.Context) func() {
	return a.startProxyBridgeRestore(ctx, func(ctx context.Context) {
		if a.dataRootUsable() {
			a.registerExistingProxyBridges(ctx)
		}
	})
}

func (a *App) resolveProxyRuntimeConfig(vmName string) (proxybridge.RuntimeConfig, error) {
	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr == nil {
		return proxybridge.RuntimeConfig{}, networkmsg.Error("proxy_plugin_disabled", nil)
	}

	globalMap := mgr.GetSettings(builtin.IDProxyBridge, "", false)
	globalPass, _, err := mgr.SecretSettingWithPresence(builtin.IDProxyBridge, "proxy_password")
	if err != nil {
		return proxybridge.RuntimeConfig{}, networkmsg.Error("proxy_config_invalid", err)
	}
	globalRelayPass, _, err := mgr.SecretSettingWithPresence(builtin.IDProxyBridge, "relay_password")
	if err != nil {
		return proxybridge.RuntimeConfig{}, networkmsg.Error("proxy_config_invalid", err)
	}
	globalCfg := runtimeConfigFromSettingsMap(globalMap, globalPass, globalRelayPass)

	cfg := globalCfg
	hasVMOverride := false
	if scopeKey, ok := a.proxyVMOverrideScope(mgr, vmName); ok {
		hasVMOverride = true
		vmMap := mgr.GetSettings(builtin.IDProxyBridge, scopeKey, false)
		cfg = runtimeConfigFromSettingsMap(vmMap, "", "")

		vmPass, passPresent, err := mgr.SecretSettingWithPresence(builtin.IDProxyBridge, "proxy_password", scopeKey)
		if err != nil {
			return proxybridge.RuntimeConfig{}, networkmsg.Error("proxy_config_invalid", err)
		}
		switch {
		case passPresent:
			cfg.Password = vmPass
		case strings.EqualFold(strings.TrimSpace(cfg.Host), strings.TrimSpace(globalCfg.Host)) && cfg.Port == globalCfg.Port:
			cfg.Password = globalPass
		default:
			cfg.Password = ""
		}

		vmRelayPass, relayPresent, err := mgr.SecretSettingWithPresence(builtin.IDProxyBridge, "relay_password", scopeKey)
		if err != nil {
			return proxybridge.RuntimeConfig{}, networkmsg.Error("proxy_config_invalid", err)
		}
		switch {
		case relayPresent:
			cfg.RelayPassword = vmRelayPass
		case strings.EqualFold(strings.TrimSpace(cfg.RelayHost), strings.TrimSpace(globalCfg.RelayHost)) && cfg.RelayPort == globalCfg.RelayPort:
			cfg.RelayPassword = globalRelayPass
		default:
			cfg.RelayPassword = ""
		}
	}
	if !hasVMOverride {
		ep, assigned, pErr := a.resolveExternalProxyProvider(a.baseCtx(), mgr, vmName)
		if pErr != nil {
			return proxybridge.RuntimeConfig{}, pErr
		}
		if assigned {
			cfg.ProxyType = ep.ProxyType
			cfg.Host = ep.ProxyHost
			cfg.Port = ep.ProxyPort
			cfg.Username = ""
			cfg.Password = ""
		}
	}

	norm := proxybridge.NormalizeRuntimeConfig(cfg)
	if err := proxybridge.ValidateRuntimeConfig(norm); err != nil {
		return proxybridge.RuntimeConfig{}, err
	}
	return norm, nil
}

func (a *App) proxyVMOverrideScope(mgr *plugin.Manager, vmName string) (string, bool) {
	if vmName == "" {
		return "", false
	}
	normKey := a.normalizeVMKey(vmName)
	if normKey != "" && mgr.SavedBoolSetting(builtin.IDProxyBridge, normKey, "override_enabled") {
		return normKey, true
	}
	if mgr.SavedBoolSetting(builtin.IDProxyBridge, vmName, "override_enabled") {
		return vmName, true
	}
	return "", false
}

func runtimeConfigFromSettingsMap(m map[string]any, pass, relayPass string) proxybridge.RuntimeConfig {
	return proxybridge.RuntimeConfig{
		ProxyType:     settingString(m, "proxy_type", "socks5"),
		Host:          settingString(m, "proxy_host", ""),
		Port:          settingInt(m, "proxy_port", 7890),
		Username:      settingString(m, "proxy_username", ""),
		Password:      pass,
		DNSMode:       settingString(m, "dns_mode", "doh"),
		DoHURL:        settingString(m, "doh_url", proxybridge.DefaultDoHURL),
		UpstreamDNS:   settingString(m, "upstream_dns", proxybridge.DefaultUpstreamDNS),
		AllowLAN:      settingBool(m, "allow_lan", false),
		RelayType:     settingString(m, "relay_type", "none"),
		RelayHost:     settingString(m, "relay_host", ""),
		RelayPort:     settingInt(m, "relay_port", 0),
		RelayUsername: settingString(m, "relay_username", ""),
		RelayPassword: relayPass,
	}
}

func settingString(m map[string]any, key, def string) string {
	if m == nil {
		return def
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return def
}

func settingBool(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}

func settingInt(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return def
	}
}

func (a *App) onProxySettingsChanged(scopeKey string) {
	a.proxyMu.Lock()
	var targets []proxyBridgeTarget
	if scopeKey == "" {
		for name, b := range a.proxyBridges {
			if b != nil {
				targets = append(targets, proxyBridgeTarget{name: name, bridge: b})
			}
		}
	} else {
		name := vmNameFromKey(scopeKey)
		if b := a.proxyBridges[name]; b != nil {
			targets = append(targets, proxyBridgeTarget{name: name, bridge: b})
		} else if name != scopeKey {
			if b2 := a.proxyBridges[scopeKey]; b2 != nil {
				targets = append(targets, proxyBridgeTarget{name: scopeKey, bridge: b2})
			}
		}
	}
	a.proxyMu.Unlock()

	for _, t := range targets {
		unlock := a.lockProxyVM(t.name)
		cfg, err := a.resolveProxyRuntimeConfig(t.name)
		if err != nil {
			a.emitVMLog(t.name, networkmsg.Localize(err, a.locale()).Error())
			unlock()
			continue
		}
		prev := t.bridge.Config().Runtime
		if !proxybridge.RuntimeConfigEqual(prev, cfg) {
			if err := t.bridge.UpdateConfig(cfg); err != nil {
				a.emitVMLog(t.name, fmt.Sprintf("[proxy] reload failed: %v", err))
			} else {
				a.emitVMLog(t.name, networkmsg.Text(a.locale(), "log.proxy_reloaded"))
			}
		}
		unlock()
	}
	a.recheckRunningProxyEgress(targets)
}

func (a *App) disableSavedHostDNSForProxy(vmName, vmDir string) {
	if strings.TrimSpace(vmDir) == "" {
		return
	}
	cfg, ok := guesttools.ReadVMConfig(vmDir)
	if !ok || !cfg.HostDNSEnabled {
		return
	}
	unlock := a.lockGuestToolsVM(vmName)
	defer unlock()
	cfg, ok = guesttools.ReadVMConfig(vmDir)
	if !ok || !cfg.HostDNSEnabled {
		return
	}
	cfg.HostDNSEnabled = false
	if err := guesttools.SaveVMConfig(vmDir, cfg); err != nil {
		log.Printf("[app] clear host DNS for proxy VM %s failed: %v", vmName, err)
		return
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil {
		if err := a.registerGuestToolsConfig(srv, vmDir, cfg); err != nil {
			log.Printf("[app] refresh guest tools config after disabling host DNS (%s): %v", vmName, err)
		}
	}
	a.enforceProxyTimezoneIsolation(vmName, vmDir)
}

func (a *App) activeQemuPath() string {
	cfg := a.runtimeConfig()
	if cfg.DataRoot == "" {
		return ""
	}
	active, err := rt.ResolveActive(&cfg)
	if err != nil || active == nil {
		return ""
	}
	return active.QemuPath()
}

func (a *App) npcapPluginEnabled() bool {
	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr == nil {
		return true
	}
	if mgr.Registry().IsActive(builtin.IDNpcapBridge) {
		return true
	}
	return mgr.DesiredFor(builtin.IDNpcapBridge, true) && mgr.Registry().StateOf(builtin.IDNpcapBridge) != plugin.StateFailed
}

func adapterGUIDKey(guid string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(guid), "{}"))
}

func selectPacketUplink(adapters []packetbridge.Adapter, guid string) (packetbridge.Adapter, error) {
	for _, adapter := range adapters {
		if guid != "" && adapterGUIDKey(adapter.GUID) == adapterGUIDKey(guid) && adapter.Status == "Up" {
			return adapter, nil
		}
	}
	return packetbridge.Adapter{}, networkmsg.Error("physical_uplink_select", nil)
}

func sameSocketPath(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return a == b
	}
	return strings.EqualFold(filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b)))
}

func normalizeSocketPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(p))
}

func clearManagedNetworkLedger(vmDir string) {
	if strings.TrimSpace(vmDir) == "" {
		return
	}
	ledger, err := plugin.LoadArgLedger(vmDir)
	if err != nil || ledger == nil || len(ledger.Owners) == 0 {
		return
	}
	changed := false
	for _, id := range []string{builtin.IDNpcapBridge, builtin.IDProxyBridge} {
		if _, ok := ledger.Owners[id]; ok {
			delete(ledger.Owners, id)
			changed = true
		}
	}
	if frags, ok := ledger.Owners[builtin.IDGuestTools]; ok {
		kept := frags[:0]
		for _, f := range frags {
			if f.Key == "guest-tools-network" {
				changed = true
				continue
			}
			kept = append(kept, f)
		}
		if len(kept) == 0 {
			delete(ledger.Owners, builtin.IDGuestTools)
		} else {
			ledger.Owners[builtin.IDGuestTools] = kept
		}
	}
	if changed {
		if err := plugin.SaveArgLedger(vmDir, ledger); err != nil {
			log.Printf("[app] save plugin arg ledger failed (%s): %v", vmDir, err)
		}
	}
}
