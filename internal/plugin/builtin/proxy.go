package builtin

import (
	"context"

	"github.com/Nwflower/reims-go/internal/macos/reims"
	"github.com/Nwflower/reims-go/internal/plugin"
)

const (
	// IDProxyBridge identifies the pure-Go userspace proxy gateway builtin plugin.
	IDProxyBridge      = "builtin.network.proxy"
	ServiceProxyBridge = "network.proxy"
)

func defProxyBridge(ver string, cb HostCallbacks, desiredFn func(string, bool) bool) plugin.PluginDef {
	minPort := 1.0
	maxPort := 65535.0
	minOptPort := 0.0
	return plugin.PluginDef{
		Manifest: plugin.Manifest{
			Schema:  1,
			ID:      IDProxyBridge,
			Version: ver,
			Name:    plugin.LocalizedText{ZhCN: "安全代理网关", EnUS: "Secure Proxy Gateway"},
			Description: plugin.LocalizedText{
				ZhCN: "通过纯 Go 用户态协议栈将虚拟机流量严格隧道化到 SOCKS5/HTTP 代理，并阻断 IPv6/QUIC/UDP/LAN 泄漏",
				EnUS: "Pure-Go userspace L2 gateway tunneling VM traffic over SOCKS5/HTTP with hard Kill Switch leak protection",
			},
			Publisher:      "Reims-Go",
			License:        "Apache-2.0",
			Icon:           iconProxy,
			Provides:       []plugin.ServiceProvision{{Service: ServiceProxyBridge, Version: "1.0.0"}},
			Permissions:    []string{"vm:intent"},
			DefaultEnabled: true,
			Settings:       proxyBridgeSettingsSchema(&minPort, &maxPort, &minOptPort),
		},
		Source:  plugin.SourceBuiltin,
		Trust:   plugin.TrustOfficial,
		Desired: desiredFn(IDProxyBridge, true),
		Activate: func(ctx context.Context, sc *plugin.Scope) error {
			sc.Provide(ServiceProxyBridge, "1.0.0", struct{}{})
			sc.OnDispose(func() {
				if cb.StopProxyBridges != nil {
					cb.StopProxyBridges()
				}
			})
			if cb.RestoreProxyBridges != nil {
				// 激活请求结束不取消常驻恢复任务；生命周期由本插件 scope 管理。
				sc.OnDispose(cb.RestoreProxyBridges(context.WithoutCancel(ctx)))
			}
			sc.Registry().Hooks().Subscribe(sc, plugin.HookRegistration{
				Event:   plugin.EventVMBeforeStart,
				Builtin: true,
				Handler: func(_ context.Context, raw any) (any, error) {
					p, ok := raw.(plugin.BeforeStartPayload)
					if !ok || p.VMDir == "" || p.DriverID != IDDriverReimsMacOS {
						return nil, nil
					}
					intent := plugin.StartIntent{PluginID: IDProxyBridge}
					rec, err := reims.ReadNetworkRecord(p.VMDir)
					if err != nil || rec.Corrupt || rec.Pending {
						return intent, nil
					}
					netEnabled, _ := reims.ReadVMNetworkEnabled(p.VMDir)
					mode := reims.EffectiveNetworkMode(netEnabled, p.ExtraArgs, rec)
					if mode != "proxy" {
						intent.ClearKeys = append(intent.ClearKeys, "bridge-proxy-network", "proxy-bridge")
						return intent, nil
					}
					mac, err := reims.ReadVMNetworkMAC(p.VMDir)
					if err != nil {
						return nil, err
					}
					tmpDir := ""
					if cb.GetConfig != nil {
						cfg := cb.GetConfig()
						tmpDir = cfg.TempDir()
					}
					sockPath := rec.SocketPath
					if sockPath == "" {
						sockPath = reims.VMUnixSocketPath(p.VMDir, tmpDir, p.VMName, "proxy.sock")
					}
					tokens, err := reims.ProxyBridgeUnixTokens(mac, sockPath)
					if err != nil {
						return nil, err
					}
					// Key "bridge-proxy-network" sorts before "guest-tools-network" so addr=0x3 is never preempted by management NIC.
					intent.ClearKeys = append(intent.ClearKeys, "proxy-bridge")
					intent.Args = append(intent.Args, plugin.ArgFragment{
						PluginID: IDProxyBridge,
						Key:      "bridge-proxy-network",
						Tokens:   tokens,
						Builtin:  true,
						Priority: 78,
					})
					return intent, nil
				},
			})
			return nil
		},
	}
}

func proxyBridgeSettingsSchema(minPort, maxPort, minOptPort *float64) *plugin.SettingsSchema {
	return &plugin.SettingsSchema{
		Title: plugin.LocalizedText{ZhCN: "安全代理网关", EnUS: "Secure Proxy Gateway"},
		Group: "network",
		Scope: "both",
		Order: []string{
			"override_enabled",
			"proxy_type", "proxy_host", "proxy_port", "proxy_username", "proxy_password",
			"dns_mode", "doh_url", "upstream_dns", "allow_lan",
			"relay_type", "relay_host", "relay_port", "relay_username", "relay_password",
		},
		Properties: map[string]plugin.SettingProperty{
			"override_enabled": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "单独覆盖全局代理设置", EnUS: "Override global proxy settings"},
				Description: plugin.LocalizedText{ZhCN: "开启后仅此虚拟机使用下方独立出口与 DNS 配置，不共享全局密码以外的出口覆盖", EnUS: "When enabled, this VM uses its own proxy endpoint and DNS configuration"},
				Default:     false,
				Effect:      "immediate",
				Scope:       "vm",
				Group:       "network",
			},
			"proxy_type": {
				Type:       "string",
				Title:      plugin.LocalizedText{ZhCN: "上游代理协议", EnUS: "Upstream proxy protocol"},
				Enum:       []string{"socks5", "http"},
				EnumLabels: []plugin.LocalizedText{{ZhCN: "SOCKS5", EnUS: "SOCKS5"}, {ZhCN: "HTTP CONNECT", EnUS: "HTTP CONNECT"}},
				Default:    "socks5",
				Effect:     "immediate",
				Scope:      "both",
				Group:      "network",
			},
			"proxy_host": {
				Type:        "string",
				Title:       plugin.LocalizedText{ZhCN: "代理服务器地址", EnUS: "Proxy server host"},
				Description: plugin.LocalizedText{ZhCN: "例如 127.0.0.1（宿主机本地客户端）或上游代理域名/IP", EnUS: "For example 127.0.0.1 or upstream proxy hostname/IP"},
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"proxy_port": {
				Type:    "integer",
				Title:   plugin.LocalizedText{ZhCN: "代理端口", EnUS: "Proxy port"},
				Minimum: minPort,
				Maximum: maxPort,
				Default: 7890,
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"proxy_username": {
				Type:   "string",
				Title:  plugin.LocalizedText{ZhCN: "代理用户名（可选）", EnUS: "Proxy username (optional)"},
				Effect: "immediate",
				Scope:  "both",
				Group:  "network",
			},
			"proxy_password": {
				Type:   "string",
				Title:  plugin.LocalizedText{ZhCN: "代理密码（可选）", EnUS: "Proxy password (optional)"},
				Secret: true,
				Effect: "immediate",
				Scope:  "both",
				Group:  "network",
			},
			"dns_mode": {
				Type:  "string",
				Title: plugin.LocalizedText{ZhCN: "DNS 解析模式", EnUS: "DNS resolution mode"},
				Description: plugin.LocalizedText{
					ZhCN: "DoH 经代理隧道发起加密解析（防污染）；FakeIP 为域名分配 198.18.0.0/15 虚拟地址并按域名拨号；Proxy TCP 直接走代理 TCP 查询",
					EnUS: "DoH resolves over the proxy tunnel; FakeIP maps domains to 198.18.0.0/15 for domain dialing; Proxy TCP sends DNS over proxied TCP",
				},
				Enum: []string{"doh", "proxy_tcp", "fake_ip"},
				EnumLabels: []plugin.LocalizedText{
					{ZhCN: "DoH（默认）", EnUS: "DoH (Default)"},
					{ZhCN: "代理 TCP DNS", EnUS: "Proxy TCP DNS"},
					{ZhCN: "FakeIP", EnUS: "FakeIP"},
				},
				Default: "doh",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"doh_url": {
				Type:    "string",
				Title:   plugin.LocalizedText{ZhCN: "DoH 解析地址", EnUS: "DoH resolver URL"},
				Default: "https://1.1.1.1/dns-query",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"upstream_dns": {
				Type:    "string",
				Title:   plugin.LocalizedText{ZhCN: "上游 DNS（代理 TCP 模式）", EnUS: "Upstream DNS (Proxy TCP mode)"},
				Default: "1.1.1.1:53",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"allow_lan": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "允许访问私有网段", EnUS: "Allow private / LAN IP targets"},
				Description: plugin.LocalizedText{ZhCN: "默认关闭。开启后允许虚拟访问 RFC1918/内网目标（不推荐用于防封隔离环境）", EnUS: "Disabled by default for strict isolation against LAN and host probing"},
				Default:     false,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"relay_type": {
				Type:  "string",
				Title: plugin.LocalizedText{ZhCN: "前置中继协议（可选两跳链路）", EnUS: "Pre-hop relay protocol (optional 2-hop chain)"},
				Enum:  []string{"none", "socks5", "http"},
				EnumLabels: []plugin.LocalizedText{
					{ZhCN: "不使用中继", EnUS: "None"},
					{ZhCN: "SOCKS5", EnUS: "SOCKS5"},
					{ZhCN: "HTTP CONNECT", EnUS: "HTTP CONNECT"},
				},
				Default: "none",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"relay_host": {
				Type:   "string",
				Title:  plugin.LocalizedText{ZhCN: "中继服务器地址", EnUS: "Relay host"},
				Effect: "immediate",
				Scope:  "both",
				Group:  "network",
			},
			"relay_port": {
				Type:    "integer",
				Title:   plugin.LocalizedText{ZhCN: "中继端口", EnUS: "Relay port"},
				Minimum: minOptPort,
				Maximum: maxPort,
				Default: 0,
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"relay_username": {
				Type:   "string",
				Title:  plugin.LocalizedText{ZhCN: "中继用户名（可选）", EnUS: "Relay username (optional)"},
				Effect: "immediate",
				Scope:  "both",
				Group:  "network",
			},
			"relay_password": {
				Type:   "string",
				Title:  plugin.LocalizedText{ZhCN: "中继密码（可选）", EnUS: "Relay password (optional)"},
				Secret: true,
				Effect: "immediate",
				Scope:  "both",
				Group:  "network",
			},
		},
	}
}
