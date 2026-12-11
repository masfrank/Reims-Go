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

func floatPtr(v float64) *float64 { return &v }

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
			"egress_gate_mode", "egress_blocked_countries", "egress_allowed_countries",
			"egress_pin_ip", "egress_auto_pin_first_ip",
			"egress_max_ips_48h", "egress_max_countries_48h",
			"egress_check_interval_sec", "egress_fail_on_unknown",
			"env_auto_align_timezone", "env_locale_mode", "env_audit_interval_sec", "transfer_scrub_metadata",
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
			"egress_gate_mode": {
				Type:  "string",
				Title: plugin.LocalizedText{ZhCN: "联网前安检门禁", EnUS: "Pre-start & live egress gate"},
				Description: plugin.LocalizedText{
					ZhCN: "强制模式在违背地区/固定 IP/48h 漂移策略时阻断启动并即时熔断在途连接；仅审计只记录告警；关闭则跳过出口检测",
					EnUS: "Enforce blocks launch and revokes live leases on country/pin/drift violations; Audit logs warnings only; Off disables probing",
				},
				Enum: []string{"enforce", "audit", "off"},
				EnumLabels: []plugin.LocalizedText{
					{ZhCN: "强制拦截与熔断（推荐）", EnUS: "Enforce & Kill Lease (Recommended)"},
					{ZhCN: "仅审计告警", EnUS: "Audit only"},
					{ZhCN: "关闭出口检测", EnUS: "Off"},
				},
				Default: "enforce",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"egress_blocked_countries": {
				Type:        "string",
				Title:       plugin.LocalizedText{ZhCN: "禁止出口国家/地区代码", EnUS: "Blocked exit country codes"},
				Description: plugin.LocalizedText{ZhCN: "逗号分隔 ISO 两字母代码，留空表示不限制禁止国家", EnUS: "Comma-separated ISO 3166-1 alpha-2 codes; empty disables blocked-country checks"},
				Default:     "CN,HK,MO,RU,BY,KP,IR,SY,CU",
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"egress_allowed_countries": {
				Type:        "string",
				Title:       plugin.LocalizedText{ZhCN: "仅允许出口国家/地区白名单（可选）", EnUS: "Allowed exit country allowlist (optional)"},
				Description: plugin.LocalizedText{ZhCN: "填写后（如 US,JP）仅允许白名单内的国家/地区放行", EnUS: "When non-empty (e.g. US,JP), only matching exit countries are permitted"},
				Default:     "",
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"egress_pin_ip": {
				Type:        "string",
				Title:       plugin.LocalizedText{ZhCN: "固定出口 IP 或网段（可选）", EnUS: "Pinned exit IP or CIDR (optional)"},
				Description: plugin.LocalizedText{ZhCN: "填写精确公网 IP 或 CIDR 前缀以禁止未授权出口切换", EnUS: "Pin a specific public IPv4/IPv6 address or CIDR prefix to block unapproved exit hops"},
				Default:     "",
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"egress_auto_pin_first_ip": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "首次通过后自动锚定出口 IP", EnUS: "Auto-pin first passing exit IP"},
				Description: plugin.LocalizedText{ZhCN: "未手动填写固定 IP 时，自动记住首次通过安检的出口 IP，后续更换出口需确认放行", EnUS: "When no manual pin is set, locks onto the first passing exit IP until explicitly approved"},
				Default:     true,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"egress_max_ips_48h": {
				Type:    "integer",
				Title:   plugin.LocalizedText{ZhCN: "48 小时最多不同出口 IP 数（0 为不限）", EnUS: "Max distinct exit IPs in 48h (0 = unlimited)"},
				Minimum: minOptPort,
				Maximum: floatPtr(100),
				Default: 3,
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"egress_max_countries_48h": {
				Type:    "integer",
				Title:   plugin.LocalizedText{ZhCN: "48 小时最多跨区国家数（0 为不限）", EnUS: "Max distinct countries in 48h (0 = unlimited)"},
				Minimum: minOptPort,
				Maximum: floatPtr(20),
				Default: 1,
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"egress_check_interval_sec": {
				Type:    "integer",
				Title:   plugin.LocalizedText{ZhCN: "运行期定期巡检间隔（秒，0 关闭）", EnUS: "Live egress re-check interval (sec, 0 = off)"},
				Minimum: minOptPort,
				Maximum: floatPtr(3600),
				Default: 300,
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"egress_fail_on_unknown": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "探测未能确认时拒绝放行", EnUS: "Block lease when exit cannot be verified"},
				Description: plugin.LocalizedText{ZhCN: "严格 Fail-Closed：探针超时或返回无法确认结果时不放行连接", EnUS: "Fail-closed guard when GeoIP probe times out or returns an unknown status"},
				Default:     true,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"env_auto_align_timezone": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "代理模式下客体时区自动对齐出口", EnUS: "Align guest timezone to proxy exit"},
				Description: plugin.LocalizedText{ZhCN: "代理模式禁用同步宿主机时区；开启后在「跟随安全代理出口」模式下自动同步为当前出口节点时区", EnUS: "Under Secure Proxy mode, host timezone sync is disabled; align guest timezone automatically with the active proxy exit"},
				Default:     true,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"env_locale_mode": {
				Type:  "string",
				Title: plugin.LocalizedText{ZhCN: "客体区域与语言对齐模式", EnUS: "Guest region & language alignment"},
				Description: plugin.LocalizedText{ZhCN: "控制客体系统的区域与首选语言对齐策略（非中国出口避免残留 zh_CN）", EnUS: "Align guest AppleLocale and AppleLanguages when using an isolated proxy exit"},
				Enum:  []string{"english", "country", "off"},
				EnumLabels: []plugin.LocalizedText{
					{ZhCN: "跟随出口区域英文环境（推荐）", EnUS: "English locale for exit region (recommended)"},
					{ZhCN: "跟随出口所在国家/地区语言", EnUS: "Match exit country native language"},
					{ZhCN: "关闭（保留系统现有设置）", EnUS: "Off (keep current macOS locale)"},
				},
				Default: "english",
				Effect:  "immediate",
				Scope:   "both",
				Group:   "network",
			},
			"env_audit_interval_sec": {
				Type:        "integer",
				Title:       plugin.LocalizedText{ZhCN: "客体环境周期体检间隔（秒）", EnUS: "Guest environment audit interval (sec)"},
				Description: plugin.LocalizedText{ZhCN: "客体 Guest Tools 上报时区、语言、时钟偏差与环境变量体检结果的周期（0 表示仅按需或连接时触发）", EnUS: "Interval in seconds between read-only guest environment audits (0 = manual and connect only)"},
				Minimum:     minOptPort,
				Maximum:     floatPtr(3600),
				Default:     300,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
			"transfer_scrub_metadata": {
				Type:        "boolean",
				Title:       plugin.LocalizedText{ZhCN: "清洗宿客剪切板与拖放文件元数据", EnUS: "Scrub clipboard & dropped file metadata"},
				Description: plugin.LocalizedText{ZhCN: "仅在安全代理模式下生效：剥离传入客体的 PNG/JPEG EXIF/XMP、PDF 文档属性及零宽字符/BOM（不修改宿主机原文件）", EnUS: "Active under Secure Proxy mode only: strips EXIF/XMP, PDF Info attributes, and zero-width markers in memory before delivery without altering host originals"},
				Default:     true,
				Effect:      "immediate",
				Scope:       "both",
				Group:       "network",
			},
		},
	}
}
