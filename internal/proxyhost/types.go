// Package proxyhost implements subscription parsing, per-VM loopback port
// allocation, config generation, and isolated external proxy-core supervision
// (`mihomo` / `sing-box`) for the optional L3 proxy-hosting sidecar plugin.
package proxyhost

import (
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultPortStart = 17891
	DefaultPortEnd   = 17990
	MinAllowedPort   = 1024
	MaxAllowedPort   = 65535
)

// CoreType identifies the user-supplied external proxy kernel format.
type CoreType string

const (
	CoreAuto    CoreType = "auto"
	CoreMihomo  CoreType = "mihomo"
	CoreSingBox CoreType = "sing-box"
)

// HostConfig stores persistent proxy-hosting configuration inside the plugin data directory.
type HostConfig struct {
	CorePath  string   `json:"core_path"`
	CoreType  CoreType `json:"core_type"`
	PortStart int      `json:"port_start"`
	PortEnd   int      `json:"port_end"`
	AutoStart bool     `json:"auto_start"`
	HTTPProxy string   `json:"http_proxy,omitempty"`
}

// DefaultConfig returns safe loopback-only defaults.
func DefaultConfig() HostConfig {
	return HostConfig{
		CoreType:  CoreAuto,
		PortStart: DefaultPortStart,
		PortEnd:   DefaultPortEnd,
		AutoStart: true,
	}
}

// NormalizeConfig clamps ports and normalizes core type while preserving paths.
func NormalizeConfig(in HostConfig) HostConfig {
	out := in
	if out.CoreType != CoreMihomo && out.CoreType != CoreSingBox {
		out.CoreType = CoreAuto
	}
	out.CorePath = strings.TrimSpace(out.CorePath)
	out.HTTPProxy = strings.TrimSpace(out.HTTPProxy)
	if out.PortStart <= 0 {
		out.PortStart = DefaultPortStart
	}
	if out.PortEnd <= 0 {
		out.PortEnd = DefaultPortEnd
	}
	if out.PortStart < MinAllowedPort {
		out.PortStart = MinAllowedPort
	}
	if out.PortEnd > MaxAllowedPort {
		out.PortEnd = MaxAllowedPort
	}
	if out.PortEnd < out.PortStart {
		out.PortEnd = out.PortStart
	}
	return out
}

// ProxyNode describes one parsed outbound proxy node from a subscription.
type ProxyNode struct {
	ID               string   `json:"id"`
	SubscriptionID   string   `json:"subscription_id"`
	Name             string   `json:"name"`
	Protocol         string   `json:"protocol"`
	Server           string   `json:"server"`
	Port             int      `json:"port"`
	Username         string   `json:"username,omitempty"`
	Password         string   `json:"password,omitempty"`
	UUID             string   `json:"uuid,omitempty"`
	Method           string   `json:"method,omitempty"`
	AlterID          int      `json:"alter_id,omitempty"`
	Flow             string   `json:"flow,omitempty"`
	Network          string   `json:"network,omitempty"`
	TLS              bool     `json:"tls,omitempty"`
	SNI              string   `json:"sni,omitempty"`
	SkipCertVerify   bool     `json:"skip_cert_verify,omitempty"`
	ALPN             []string `json:"alpn,omitempty"`
	Fingerprint      string   `json:"fingerprint,omitempty"`
	WSPath           string   `json:"ws_path,omitempty"`
	WSHost           string   `json:"ws_host,omitempty"`
	GRPCServiceName  string   `json:"grpc_service_name,omitempty"`
	RealityPublicKey string   `json:"reality_public_key,omitempty"`
	RealityShortID   string   `json:"reality_short_id,omitempty"`
	Obfs             string   `json:"obfs,omitempty"`
	ObfsPassword     string   `json:"obfs_password,omitempty"`
	Plugin           string   `json:"plugin,omitempty"`
	PluginOpts       string   `json:"plugin_opts,omitempty"`
	Country          string   `json:"country,omitempty"`
	HighRisk         bool     `json:"high_risk,omitempty"`
}

// RedactedNode omits credentials and Reality key material for safe UI/log display.
type RedactedNode struct {
	ID             string `json:"id"`
	SubscriptionID string `json:"subscription_id"`
	Name           string `json:"name"`
	Protocol       string `json:"protocol"`
	Server         string `json:"server"`
	Port           int    `json:"port"`
	Network        string `json:"network,omitempty"`
	TLS            bool   `json:"tls,omitempty"`
	Country        string `json:"country,omitempty"`
	HighRisk       bool   `json:"high_risk,omitempty"`
}

// Redacted returns a credential-free projection of n.
func (n ProxyNode) Redacted() RedactedNode {
	return RedactedNode{
		ID:             n.ID,
		SubscriptionID: n.SubscriptionID,
		Name:           n.Name,
		Protocol:       n.Protocol,
		Server:         n.Server,
		Port:           n.Port,
		Network:        n.Network,
		TLS:            n.TLS,
		Country:        n.Country,
		HighRisk:       n.HighRisk,
	}
}

// Subscription stores one imported proxy feed and its parsed nodes.
type Subscription struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	URL       string      `json:"url,omitempty"`
	Format    string      `json:"format"`
	UpdatedAt time.Time   `json:"updated_at"`
	NodeCount int         `json:"node_count"`
	Nodes     []ProxyNode `json:"nodes"`
}

// SubscriptionSummary is a credential-free view of a Subscription.
type SubscriptionSummary struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	URL           string    `json:"url,omitempty"`
	Format        string    `json:"format"`
	UpdatedAt     time.Time `json:"updated_at"`
	NodeCount     int       `json:"node_count"`
	HighRiskCount int       `json:"high_risk_count"`
}

// VMAssignment binds one VM to a dedicated loopback port and proxy node.
type VMAssignment struct {
	VMName         string    `json:"vm_name"`
	LocalPort      int       `json:"local_port"`
	NodeID         string    `json:"node_id"`
	NodeName       string    `json:"node_name"`
	SubscriptionID string    `json:"subscription_id,omitempty"`
	Country        string    `json:"country,omitempty"`
	HighRisk       bool      `json:"high_risk,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// HostState is the root state persisted in <DataDir>/state.json.
type HostState struct {
	Config        HostConfig              `json:"config"`
	Subscriptions []Subscription          `json:"subscriptions"`
	Assignments   map[string]VMAssignment `json:"assignments"`
}

// CoreStatus describes the live status of the managed external proxy process.
type CoreStatus struct {
	Running     bool     `json:"running"`
	PID         int      `json:"pid,omitempty"`
	CoreType    CoreType `json:"core_type"`
	CorePath    string   `json:"core_path,omitempty"`
	ConfigPath  string   `json:"config_path,omitempty"`
	ActivePorts []int    `json:"active_ports,omitempty"`
	LastError   string   `json:"last_error,omitempty"`
	RecentLogs  []string `json:"recent_logs,omitempty"`
}

// ResolvedVMProxy is returned to the Reims-Go host by resolve_vm_proxy.
type ResolvedVMProxy struct {
	Assigned    bool   `json:"assigned"`
	VM          string `json:"vm"`
	ProxyType   string `json:"proxy_type,omitempty"`
	ProxyHost   string `json:"proxy_host,omitempty"`
	ProxyPort   int    `json:"proxy_port,omitempty"`
	NodeID      string `json:"node_id,omitempty"`
	NodeName    string `json:"node_name,omitempty"`
	Country     string `json:"country,omitempty"`
	HighRisk    bool   `json:"high_risk,omitempty"`
	CoreRunning bool   `json:"core_running"`
	CoreError   string `json:"core_error,omitempty"`
}

// SanitizeURLForLog strips userinfo and query parameters so subscription tokens stay private.
func SanitizeURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "<invalid-url>"
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "redacted=1"
	}
	u.Fragment = ""
	return u.String()
}

var highRiskCountryCodes = map[string]bool{
	"CN": true,
	"HK": true,
	"MO": true,
	"RU": true,
	"BY": true,
	"KP": true,
	"IR": true,
	"SY": true,
	"CU": true,
}

type countryPattern struct {
	code string
	re   *regexp.Regexp
	zh   []string
}

var countryMatchers = []countryPattern{
	{code: "HK", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(hk|hong[\s_-]*kong|hkg)(?:$|[^a-z])`), zh: []string{"香港", "港台", "港日"}},
	{code: "MO", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(mo|macau|macao|mfm)(?:$|[^a-z])`), zh: []string{"澳门"}},
	{code: "CN", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(cn|china|shanghai|beijing|shenzhen|guangzhou)(?:$|[^a-z])`), zh: []string{"中国", "回国", "上海", "北京", "广州", "深圳"}},
	{code: "RU", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(ru|russia|moscow|svo)(?:$|[^a-z])`), zh: []string{"俄罗斯", "莫斯科"}},
	{code: "BY", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(by|belarus|minsk)(?:$|[^a-z])`), zh: []string{"白俄罗斯"}},
	{code: "KP", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(kp|north[\s_-]*korea)(?:$|[^a-z])`), zh: []string{"朝鲜"}},
	{code: "IR", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(ir|iran|tehran)(?:$|[^a-z])`), zh: []string{"伊朗"}},
	{code: "SY", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(sy|syria)(?:$|[^a-z])`), zh: []string{"叙利亚"}},
	{code: "CU", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(cu|cuba)(?:$|[^a-z])`), zh: []string{"古巴"}},
	{code: "US", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(us|usa|united[\s_-]*states|los[\s_-]*angeles|san[\s_-]*jose|seattle|new[\s_-]*york|dallas|silicon|lax|sjc|sea|nyc|iad|ord)(?:$|[^a-z])`), zh: []string{"美国", "美西", "美东", "洛杉矶", "圣何塞", "西雅图", "纽约"}},
	{code: "JP", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(jp|japan|tokyo|osaka|nrt|kix|tyo)(?:$|[^a-z])`), zh: []string{"日本", "东京", "大阪"}},
	{code: "SG", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(sg|singapore|sin)(?:$|[^a-z])`), zh: []string{"新加坡", "狮城"}},
	{code: "GB", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(uk|gb|britain|england|london|lhr|man)(?:$|[^a-z])`), zh: []string{"英国", "伦敦"}},
	{code: "DE", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(de|germany|frankfurt|fra)(?:$|[^a-z])`), zh: []string{"德国", "法兰克福"}},
	{code: "NL", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(nl|netherlands|amsterdam|ams)(?:$|[^a-z])`), zh: []string{"荷兰", "阿姆斯特丹"}},
	{code: "CA", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(ca|canada|toronto|vancouver|yyz|yvr)(?:$|[^a-z])`), zh: []string{"加拿大", "多伦多", "温哥华"}},
	{code: "AU", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(au|australia|sydney|melbourne|syd)(?:$|[^a-z])`), zh: []string{"澳大利亚", "澳洲", "悉尼"}},
	{code: "KR", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(kr|korea|seoul|icn)(?:$|[^a-z])`), zh: []string{"韩国", "首尔"}},
	{code: "TW", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(tw|taiwan|taipei|tpe)(?:$|[^a-z])`), zh: []string{"台湾", "台北", "新北"}},
	{code: "FR", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(fr|france|paris|cdg)(?:$|[^a-z])`), zh: []string{"法国", "巴黎"}},
	{code: "IE", re: regexp.MustCompile(`(?i)(?:^|[^a-z])(ie|ireland|dublin)(?:$|[^a-z])`), zh: []string{"爱尔兰", "都柏林"}},
}

// InferNodeRegion guesses a 2-letter ISO country code from emoji flags, node names,
// or server hostnames, and marks high-risk regions commonly blocked by Claude.
func InferNodeRegion(name, server string) (string, bool) {
	if code := extractFlagCountry(name); code != "" {
		return code, highRiskCountryCodes[code]
	}
	target := name + " " + server
	for _, m := range countryMatchers {
		for _, kw := range m.zh {
			if strings.Contains(name, kw) {
				return m.code, highRiskCountryCodes[m.code]
			}
		}
		if m.re.MatchString(target) {
			return m.code, highRiskCountryCodes[m.code]
		}
	}
	return "", false
}

func extractFlagCountry(s string) string {
	var first rune
	for len(s) > 0 {
		r, sz := utf8.DecodeRuneInString(s)
		s = s[sz:]
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			if first == 0 {
				first = r
				continue
			}
			a := byte('A' + (first - 0x1F1E6))
			b := byte('A' + (r - 0x1F1E6))
			return string([]byte{a, b})
		}
		first = 0
	}
	return ""
}
