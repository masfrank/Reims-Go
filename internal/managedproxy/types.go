// Package managedproxy owns Reims-Go's built-in Mihomo proxy core,
// multi-format subscription import/validation, multi-hop relay chaining, and
// per-VM IN-USER traffic isolation.
package managedproxy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	Group       = "REIMS"
	MaxImport   = 8 << 20
	maxStoreSize = 32 << 20
	DefaultPort = 17896
)

// Node represents a validated proxy node imported from a subscription or user input.
type Node struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

// NodeIssue records metadata for a skipped subscription entry without credentials.
type NodeIssue struct {
	Index  int    `json:"index"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"type,omitempty"`
	Reason string `json:"reason"`
}

// Source stores one imported subscription URL, YAML file, or manual node group.
type Source struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	URL       string                 `json:"url,omitempty"`
	Interval  int                    `json:"interval_hours"`
	Updated   time.Time              `json:"updated_at"`
	Attempted time.Time              `json:"attempted_at"`
	Error     string                 `json:"error,omitempty"`
	Usage     string                 `json:"usage,omitempty"`
	Nodes     []Node                 `json:"nodes"`
	Skipped   []NodeIssue            `json:"skipped,omitempty"`
	Relays    map[string]*RelayGroup `json:"relays,omitempty"`
	NodeDNS   []string               `json:"node_dns,omitempty"`
}

// VMRoute overrides the global selected exit or chain for a specific VM via an
// isolated Mihomo IN-USER rule.
type VMRoute struct {
	Selected  string     `json:"selected"`
	Chain     []string   `json:"chain,omitempty"`
	RouteHops []RouteHop `json:"route_hops,omitempty"`
}

// Store holds persisted sources, global route, per-VM routes, and runtime settings.
type Store struct {
	Version               int                `json:"version"`
	Active                bool               `json:"active"`
	Port                  int                `json:"port"`
	AutoPort              bool               `json:"auto_port"`
	BindPhysicalInterface bool               `json:"bind_physical_interface"`
	Auth                  string             `json:"auth"`
	Revision              string             `json:"revision"`
	Selected              string             `json:"selected"`
	Chain                 []string           `json:"chain,omitempty"`
	RouteHops             []RouteHop         `json:"route_hops,omitempty"`
	VMRoutes              map[string]VMRoute `json:"vm_routes,omitempty"`
	Sources               []Source           `json:"sources"`
	GuestDNS              []string           `json:"guest_dns,omitempty"`
	BootstrapDNS          []string           `json:"bootstrap_dns,omitempty"`

	validatePending bool
}

// ImportSourceRequest defines inputs for importing a URL, YAML/share-links, or manual node.
type ImportSourceRequest struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	Content       string `json:"content"`
	IntervalHours int    `json:"interval_hours"`
	HostDownload  bool   `json:"host_download"`
}

// ApplyRouteRequest configures the global built-in proxy route and optional port settings.
type ApplyRouteRequest struct {
	NodeIDs               []string   `json:"node_ids,omitempty"`
	Hops                  []RouteHop `json:"hops,omitempty"`
	Port                  int        `json:"port,omitempty"`
	AutoPort              *bool      `json:"auto_port,omitempty"`
	BindPhysicalInterface *bool      `json:"bind_physical_interface,omitempty"`
}

// VMRouteRequest assigns or clears a dedicated route for one VM.
type VMRouteRequest struct {
	NodeID  string     `json:"node_id,omitempty"`
	NodeIDs []string   `json:"node_ids,omitempty"`
	Hops    []RouteHop `json:"hops,omitempty"`
	Clear   bool       `json:"clear,omitempty"`
}

// DelayResult captures one node's latency probe outcome.
type DelayResult struct {
	NodeID string `json:"node_id"`
	Delay  int    `json:"delay,omitempty"`
	Target string `json:"target,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ConnectionInfo summarizes one active connection from Mihomo /connections.
type ConnectionInfo struct {
	ID       string `json:"id"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	Network  string `json:"network"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
}

// ConnectionsSnapshot captures Mihomo connection totals and top active streams.
type ConnectionsSnapshot struct {
	UploadTotal   int64            `json:"upload_total"`
	DownloadTotal int64            `json:"download_total"`
	Connections   []ConnectionInfo `json:"connections"`
}

// Token returns a random 48-character hex token.
func Token() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// NormalizeVMKey canonicalizes a VM name lookup key consistently across callers.
func NormalizeVMKey(vm string) string {
	return strings.ToLower(strings.TrimSpace(vm))
}

var (
	// ErrLocalProxyNode marks local listener nodes that cannot act as upstream exits.
	ErrLocalProxyNode = errors.New("本机代理端口不能用作节点。请导入具体远程节点后应用")
	// ErrRelayRequired marks nodes whose imported dialer chain cannot act as entry hop.
	ErrRelayRequired = errors.New("请在代理链中为此节点配置中转")
	// ErrSourceNodeDNS marks an invalid source-specific DoH configuration.
	ErrSourceNodeDNS = errors.New("unsupported source node DNS")
)

// RouteRemovedError reports a subscription refresh that drops an active route hop.
type RouteRemovedError struct{ Message string }

func (e *RouteRemovedError) Error() string { return e.Message }

var highRiskRegions = map[string]bool{
	"CN": true, "HK": true, "MO": true, "RU": true,
	"BY": true, "IR": true, "KP": true, "SY": true, "CU": true,
}

type regionRule struct {
	country string
	re      *regexp.Regexp
}

var regionRules = []regionRule{
	{"HK", regexp.MustCompile(`(?i)(?:^|[^a-z])hk(?:[^a-z]|$)|hong\s*kong|香港`)},
	{"TW", regexp.MustCompile(`(?i)(?:^|[^a-z])tw(?:[^a-z]|$)|taiwan|台北|台湾|台灣`)},
	{"MO", regexp.MustCompile(`(?i)(?:^|[^a-z])mo(?:[^a-z]|$)|macau|macao|澳门`)},
	{"CN", regexp.MustCompile(`(?i)(?:^|[^a-z])cn(?:[^a-z]|$)|china|回国|国内|北京|上海|广州|深圳`)},
	{"JP", regexp.MustCompile(`(?i)(?:^|[^a-z])jp(?:[^a-z]|$)|japan|tokyo|osaka|日本|东京|大阪`)},
	{"SG", regexp.MustCompile(`(?i)(?:^|[^a-z])sg(?:[^a-z]|$)|singapore|新加坡|狮城`)},
	{"US", regexp.MustCompile(`(?i)(?:^|[^a-z])us(?:[^a-z]|$)|united\s*states|america|los\s*angeles|san\s*jose|silicon|seattle|new\s*york|dallas|chicago|ashburn|美国|洛杉矶|圣何塞|硅谷|西雅图|纽约|达拉斯`)},
	{"GB", regexp.MustCompile(`(?i)(?:^|[^a-z])(?:uk|gb)(?:[^a-z]|$)|britain|london|england|英国|伦敦`)},
	{"DE", regexp.MustCompile(`(?i)(?:^|[^a-z])de(?:[^a-z]|$)|germany|frankfurt|德国|法兰克福`)},
	{"NL", regexp.MustCompile(`(?i)(?:^|[^a-z])nl(?:[^a-z]|$)|netherlands|amsterdam|荷兰|阿姆斯特丹`)},
	{"FR", regexp.MustCompile(`(?i)(?:^|[^a-z])fr(?:[^a-z]|$)|france|paris|法国|巴黎`)},
	{"CA", regexp.MustCompile(`(?i)(?:^|[^a-z])ca(?:[^a-z]|$)|canada|toronto|vancouver|montreal|加拿大|多伦多|温哥华`)},
	{"AU", regexp.MustCompile(`(?i)(?:^|[^a-z])au(?:[^a-z]|$)|australia|sydney|melbourne|澳大利亚|澳洲|悉尼`)},
	{"KR", regexp.MustCompile(`(?i)(?:^|[^a-z])kr(?:[^a-z]|$)|korea|seoul|韩国|首尔`)},
	{"IN", regexp.MustCompile(`(?i)(?:^|[^a-z])in(?:[^a-z]|$)|india|mumbai|印度|孟买`)},
	{"RU", regexp.MustCompile(`(?i)(?:^|[^a-z])ru(?:[^a-z]|$)|russia|moscow|俄罗斯|莫斯科`)},
}

// InferNodeRegion returns an ISO-like region code inferred from a node name and
// whether Claude typically blocks or restricts that region.
func InferNodeRegion(name string) (string, bool) {
	n := strings.TrimSpace(name)
	for _, r := range regionRules {
		if r.re.MatchString(n) {
			return r.country, highRiskRegions[r.country]
		}
	}
	return "", false
}

func cloneConfigMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = deepCloneValue(v)
	}
	return out
}

func deepCloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneConfigMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepCloneValue(item)
		}
		return out
	case []string:
		return append([]string(nil), x...)
	default:
		return v
	}
}

// Clone returns a deep copy of Store safe for speculative mutations.
func (s Store) Clone() Store {
	out := s
	out.Chain = append([]string(nil), s.Chain...)
	out.RouteHops = cloneRouteHops(s.RouteHops)
	out.GuestDNS = append([]string(nil), s.GuestDNS...)
	out.BootstrapDNS = append([]string(nil), s.BootstrapDNS...)
	if s.VMRoutes != nil {
		out.VMRoutes = make(map[string]VMRoute, len(s.VMRoutes))
		for k, v := range s.VMRoutes {
			out.VMRoutes[k] = VMRoute{
				Selected:  v.Selected,
				Chain:     append([]string(nil), v.Chain...),
				RouteHops: cloneRouteHops(v.RouteHops),
			}
		}
	}
	out.Sources = make([]Source, len(s.Sources))
	for i, src := range s.Sources {
		copied := src
		copied.Skipped = append([]NodeIssue(nil), src.Skipped...)
		copied.NodeDNS = append([]string(nil), src.NodeDNS...)
		copied.Nodes = make([]Node, len(src.Nodes))
		for j, n := range src.Nodes {
			copied.Nodes[j] = Node{
				ID:     n.ID,
				Name:   n.Name,
				Type:   n.Type,
				Config: cloneConfigMap(n.Config),
			}
		}
		if src.Relays != nil {
			copied.Relays = make(map[string]*RelayGroup, len(src.Relays))
			for rk, rv := range src.Relays {
				copied.Relays[rk] = cloneRelayGroup(rv)
			}
		}
		out.Sources[i] = copied
	}
	return out
}
