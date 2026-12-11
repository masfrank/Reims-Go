package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/plugin"
)

const serviceProxyProvider = "network.proxy.provider"

type proxyProviderEndpoint struct {
	Assigned    bool   `json:"assigned"`
	VM          string `json:"vm"`
	ProxyType   string `json:"proxy_type"`
	ProxyHost   string `json:"proxy_host"`
	ProxyPort   int    `json:"proxy_port"`
	NodeID      string `json:"node_id"`
	NodeName    string `json:"node_name"`
	Country     string `json:"country"`
	HighRisk    bool   `json:"high_risk"`
	CoreRunning bool   `json:"core_running"`
	CoreError   string `json:"core_error"`
}

func (a *App) activeProxyProviderPlugin(mgr *plugin.Manager) (string, bool) {
	if mgr == nil || mgr.Registry() == nil {
		return "", false
	}
	raw, ok := mgr.Registry().LookupService(serviceProxyProvider)
	if !ok {
		return "", false
	}
	pluginID, _ := raw.(string)
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return "", false
	}
	return pluginID, true
}

func (a *App) resolveExternalProxyProviderWithOptions(ctx context.Context, mgr *plugin.Manager, vmName string, allowAutoStart bool) (proxyProviderEndpoint, bool, string, error) {
	if strings.TrimSpace(vmName) == "" {
		return proxyProviderEndpoint{}, false, "", nil
	}
	pluginID, ok := a.activeProxyProviderPlugin(mgr)
	if !ok {
		return proxyProviderEndpoint{}, false, "", nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	raw, err := mgr.Registry().InvokeCommand(callCtx, pluginID, "resolve_vm_proxy", map[string]any{
		"vm":               vmName,
		"allow_auto_start": allowAutoStart,
	})
	if err != nil {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("external proxy provider (%s): %w", pluginID, err)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("encode proxy provider response: %w", err)
	}
	var ep proxyProviderEndpoint
	if err := json.Unmarshal(encoded, &ep); err != nil {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("decode proxy provider response: %w", err)
	}
	if !ep.Assigned {
		return proxyProviderEndpoint{}, false, "", nil
	}
	if !ep.CoreRunning {
		detail := strings.TrimSpace(ep.CoreError)
		if detail == "" {
			detail = "external proxy core is stopped"
		}
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("VM %q is assigned to hosted proxy %q, but external core is not running (%s)", vmName, ep.NodeName, detail)
	}
	if !isLoopbackProxyHost(ep.ProxyHost) {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("proxy provider returned non-loopback host %q; refusing unisolated endpoint", ep.ProxyHost)
	}
	pType := strings.ToLower(strings.TrimSpace(ep.ProxyType))
	if pType != "socks5" && pType != "http" {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("proxy provider returned unsupported protocol %q", ep.ProxyType)
	}
	ep.ProxyType = pType
	ep.ProxyHost = strings.TrimSpace(ep.ProxyHost)
	if ep.ProxyPort < 1 || ep.ProxyPort > 65535 {
		return proxyProviderEndpoint{}, false, pluginID, fmt.Errorf("proxy provider returned invalid port %d", ep.ProxyPort)
	}
	return ep, true, pluginID, nil
}

func isLoopbackProxyHost(host string) bool {
	trimmed := strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	ip := net.ParseIP(trimmed)
	return ip != nil && ip.IsLoopback()
}

func (a *App) invokePluginCommandWithSync(mgr *plugin.Manager, pluginID, commandID string, args map[string]any) (any, error) {
	res, err := mgr.Registry().InvokeCommand(context.Background(), pluginID, commandID, args)
	if err != nil {
		return nil, err
	}
	activeID, ok := a.activeProxyProviderPlugin(mgr)
	if !ok || activeID != pluginID {
		return res, nil
	}
	switch strings.TrimSpace(commandID) {
	case "stop_core":
		a.onExternalProxyProviderStopped(pluginID)
	case "assign_vm", "unassign_vm", "start_core", "reload_core", "configure", "refresh_subscription", "remove_subscription", "import_subscription":
		vmArg := ""
		if args != nil {
			vmArg, _ = args["vm"].(string)
		}
		a.forceResetProxyBridgeEpochs(vmArg, "external proxy provider "+strings.TrimSpace(commandID))
		a.onProxySettingsChanged(vmArg)
	}
	return res, nil
}
