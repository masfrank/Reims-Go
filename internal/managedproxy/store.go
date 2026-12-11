package managedproxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/atomicfile"
	"go.yaml.in/yaml/v3"
)

// Dir returns the managed proxy configuration/runtime directory under dataRoot.
func Dir(dataRoot string) string {
	return filepath.Join(dataRoot, "proxy")
}

func storeFilePath(dataRoot string) string {
	return filepath.Join(Dir(dataRoot), "sources.json")
}

// DefaultStore returns an initialized, inactive Store.
func DefaultStore() Store {
	return Store{
		Version:               2,
		Active:                false,
		Port:                  DefaultPort,
		AutoPort:              true,
		BindPhysicalInterface: false,
		Auth:                  Token(),
		Sources:               []Source{},
		VMRoutes:              map[string]VMRoute{},
	}
}

// Load reads <dataRoot>/proxy/sources.json or returns a fresh DefaultStore when absent.
func Load(dataRoot string) (Store, error) {
	if strings.TrimSpace(dataRoot) == "" {
		return DefaultStore(), nil
	}
	f, err := os.Open(storeFilePath(dataRoot))
	if os.IsNotExist(err) {
		return DefaultStore(), nil
	}
	if err != nil {
		return Store{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStoreSize+1))
	if err != nil {
		return Store{}, err
	}
	return parseStore(b)
}

func parseStore(b []byte) (Store, error) {
	var record struct {
		Store
		AutoPort              *bool `json:"auto_port"`
		BindPhysicalInterface *bool `json:"bind_physical_interface"`
	}
	if len(b) > maxStoreSize || json.Unmarshal(b, &record) != nil || (record.Version != 1 && record.Version != 2) || record.Port < 1024 || record.Port > 65535 || len(record.Auth) != 48 {
		return record.Store, errors.New("内置代理配置无效，请检查或重置 proxy/sources.json")
	}
	if record.AutoPort != nil {
		record.Store.AutoPort = *record.AutoPort
	}
	if record.Version == 1 {
		record.Store.BindPhysicalInterface = false
		record.Store.Version = 2
	} else if record.BindPhysicalInterface != nil {
		record.Store.BindPhysicalInterface = *record.BindPhysicalInterface
	}
	if record.Store.Sources == nil {
		record.Store.Sources = []Source{}
	}
	if record.Store.VMRoutes == nil {
		record.Store.VMRoutes = map[string]VMRoute{}
	}
	return record.Store, nil
}

// Save atomically persists Store under <dataRoot>/proxy/sources.json.
func (s Store) Save(dataRoot string) error {
	if strings.TrimSpace(dataRoot) == "" {
		return errors.New("data root directory is required")
	}
	if err := os.MkdirAll(Dir(dataRoot), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > maxStoreSize {
		return errors.New("代理来源配置总大小超过 32 MiB，请减少来源或节点；原配置已保留")
	}
	return atomicfile.Write(storeFilePath(dataRoot), append(b, '\n'), 0o600)
}

// NodeResolvers returns bootstrap DoH servers used by Mihomo for proxy domains.
func (s Store) NodeResolvers() []string {
	if len(s.BootstrapDNS) > 0 {
		return append([]string(nil), s.BootstrapDNS...)
	}
	return BootstrapDNSURLs()
}

// CoreDNS returns DoH endpoints resolved through the selected exit route.
func (s Store) CoreDNS() []string {
	out := make([]string, 0, len(s.GuestDNS))
	for _, raw := range s.GuestDNS {
		trimmed := strings.TrimSpace(raw)
		if hashIdx := strings.IndexByte(trimmed, '#'); hashIdx >= 0 {
			trimmed = strings.TrimSpace(trimmed[:hashIdx])
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "https://") {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return []string{"https://1.1.1.1/dns-query"}
	}
	return out
}

func (s Store) coreNameservers() []string {
	list := s.CoreDNS()
	if s.Selected == "" {
		return list
	}
	out := make([]string, 0, len(list))
	for _, endpoint := range list {
		out = append(out, endpoint+"#"+Group)
	}
	return out
}

const globalProxyUser = "reims"

// Endpoint returns the global SOCKS5 endpoint URI for Reims-Go bridges.
func (s Store) Endpoint() string {
	return fmt.Sprintf("socks5://%s@127.0.0.1:%d", url.UserPassword(globalProxyUser, s.Auth).String(), s.Port)
}

func (s Store) derivedPassword(user string) string {
	mac := hmac.New(sha256.New, []byte(s.Auth))
	mac.Write([]byte(user))
	return hex.EncodeToString(mac.Sum(nil))
}

// HasVMRoute reports whether vmName has a dedicated non-empty route override.
func (s Store) HasVMRoute(vmName string) bool {
	key := NormalizeVMKey(vmName)
	vr, ok := s.VMRoutes[key]
	if !ok || vr.Selected == "" {
		return false
	}
	_, found := s.Find(vr.Selected)
	return found
}

// VMCredentials returns the loopback SOCKS5 credentials for vmName: dedicated VM
// account if configured, otherwise the global reims account.
func (s Store) VMCredentials(vmName string) (user, pass string) {
	if s.HasVMRoute(vmName) {
		u := vmUserName(vmName)
		return u, s.derivedPassword(u)
	}
	return globalProxyUser, s.Auth
}

// Find looks up a node by ID across all sources.
func (s Store) Find(id string) (Node, bool) {
	for _, src := range s.Sources {
		for _, n := range src.Nodes {
			if n.ID == id {
				return n, true
			}
		}
	}
	return Node{}, false
}

// Count returns total imported usable nodes across all sources.
func (s Store) Count() int {
	n := 0
	for _, src := range s.Sources {
		n += len(src.Nodes)
	}
	return n
}

// ImportWithPruned imports or refreshes a source, preserving active routes where possible.
func (s *Store) ImportWithPruned(name, rawURL string, data []byte, id string, interval int, usage string) (int, error) {
	return s.importSource(name, rawURL, data, id, interval, usage, false)
}

// ImportDroppingRoute refreshes a source after explicit user confirmation, clearing
// broken routes so traffic never silently shifts to another exit.
func (s *Store) ImportDroppingRoute(name, rawURL string, data []byte, id string, interval int, usage string) (int, error) {
	return s.importSource(name, rawURL, data, id, interval, usage, true)
}

func (s *Store) clearRoute() {
	s.Selected, s.Chain, s.RouteHops = "", nil, nil
	s.Active = false
}

func (s *Store) importSource(name, rawURL string, data []byte, id string, interval int, usage string, dropRoute bool) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return 0, errors.New("请填写 1–100 字节的来源名称")
	}
	if interval < 0 || interval > 168 {
		return 0, errors.New("更新间隔应为 0–168 小时，0 表示手动更新")
	}
	if id == "" {
		id = Token()[:16]
	}
	relays := map[string]*RelayGroup{}
	nodes, skipped, err := ParseSourceNodes(data, id, relays)
	if err != nil {
		return 0, err
	}
	nodeDNS, err := subscriptionNodeDNS(data)
	if err != nil {
		return 0, err
	}
	src := Source{
		ID: id, Name: name, URL: rawURL, Interval: interval,
		Updated: time.Now(), Attempted: time.Now(),
		Nodes: nodes, Usage: usage, Skipped: skipped, NodeDNS: nodeDNS, Relays: relays,
	}
	for i := range s.Sources {
		if s.Sources[i].ID == id {
			return s.replaceExistingSource(i, src, dropRoute)
		}
	}
	s.Sources = append(s.Sources, src)
	return 0, nil
}

func (s *Store) replaceExistingSource(idx int, src Source, dropRoute bool) (int, error) {
	if len(s.RouteHops) > 0 {
		nextHops, pruned, err := s.refreshRouteHopsForSource(idx, src)
		var removed *RouteRemovedError
		if dropRoute && errors.As(err, &removed) {
			s.Sources[idx] = src
			s.clearRoute()
			s.pruneMissingVMRoutes()
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		s.Sources[idx] = src
		s.RouteHops = nextHops
		s.pruneMissingVMRoutes()
		return pruned, nil
	}
	route, routeErr := s.Route()
	if s.Selected != "" && routeErr != nil && !errors.Is(routeErr, ErrLocalProxyNode) {
		return 0, routeErr
	}
	available := make(map[string]bool, len(src.Nodes))
	for _, n := range src.Nodes {
		available[n.ID] = true
	}
	required := make(map[string]bool, len(route))
	for _, hop := range route {
		required[hop] = true
	}
	for _, old := range s.Sources[idx].Nodes {
		if required[old.ID] && !available[old.ID] {
			if dropRoute {
				s.Sources[idx] = src
				s.clearRoute()
				s.pruneMissingVMRoutes()
				return 0, nil
			}
			reason := "节点未包含在更新中"
			for _, issue := range src.Skipped {
				if issue.Name == old.Name {
					reason = issue.Reason
					break
				}
			}
			return 0, &RouteRemovedError{fmt.Sprintf("订阅更新移除或跳过了当前出口或中转节点 %q：%s；原配置已保留，请先应用其他节点再更新", old.Name, reason)}
		}
	}
	entry := s.Selected
	if len(s.Chain) > 0 {
		entry = s.Chain[0]
	}
	for _, n := range src.Nodes {
		if n.ID == entry && n.NeedsRelay() {
			if !dropRoute {
				return 0, &RouteRemovedError{ErrRelayRequired.Error()}
			}
			s.clearRoute()
			break
		}
	}
	s.Sources[idx] = src
	s.pruneMissingVMRoutes()
	return 0, nil
}

func (s *Store) pruneMissingVMRoutes() {
	if len(s.VMRoutes) == 0 {
		return
	}
	blocked := s.BlockedNodes()
	for vmKey, vr := range s.VMRoutes {
		if _, err := s.routeFor(vmRelayPrefix(vmKey), vr.Selected, vr.Chain, vr.RouteHops, blocked); err != nil {
			delete(s.VMRoutes, vmKey)
		}
	}
}

// ForNodeValidation clones Store pointing solely at node id for mihomo -t checks.
func (s Store) ForNodeValidation(id string) Store {
	clone := s.Clone()
	clone.Selected, clone.Chain, clone.RouteHops = id, nil, nil
	clone.VMRoutes = nil
	clone.validatePending = true
	return clone
}

// Runtime generates the complete Mihomo runtime YAML configuration for Store.
func (s Store) Runtime(ctrlAddr, ctrlSecret, bindIface string) ([]byte, error) {
	blocked := s.BlockedNodes()
	var hops []ResolvedHop
	if s.Selected != "" || len(s.VMRoutes) == 0 {
		var err error
		hops, err = s.resolveRouteFor(relayGroupPrefix, s.Selected, s.Chain, s.RouteHops, blocked, 1)
		if err != nil {
			return nil, err
		}
	}
	dialers := hopDialers(hops, len(s.RouteHops) > 0 || len(s.Chain) > 0)
	proxies := []map[string]any{}
	originals := map[string]map[string]any{}
	for _, src := range s.Sources {
		for _, n := range src.Nodes {
			if blocked[n.ID] != "" {
				continue
			}
			config := cloneConfigMap(n.Config)
			if err := normalizeWebSocket(config); err != nil {
				return nil, fmt.Errorf("节点 %q：%w", n.Name, err)
			}
			originals[n.ID] = config
			if via, overridden := dialers[n.ID]; overridden {
				config = maps.Clone(config)
				delete(config, "dialer-proxy")
				if via != "" {
					config["dialer-proxy"] = via
				}
			}
			proxies = append(proxies, config)
		}
	}
	dns := map[string]any{
		"enable":                  true,
		"ipv6":                    false,
		"use-hosts":               false,
		"use-system-hosts":        false,
		"default-nameserver":      s.NodeResolvers(),
		"proxy-server-nameserver": s.NodeResolvers(),
		"nameserver":              s.coreNameservers(),
	}
	policies, err := s.sourceDNSPolicies(blocked)
	if err != nil {
		return nil, err
	}
	if len(policies) > 0 {
		dns["proxy-server-nameserver-policy"] = policies
	}
	ipv6Enabled := resolvedRouteHasIPv6Server(hops, originals)
	targets := map[string]string{}
	var accountTarget func(string) string
	accountTarget = func(id string) string {
		if target, ok := targets[id]; ok {
			return target
		}
		targets[id] = id
		original := originals[id]
		parent, _ := original["dialer-proxy"].(string)
		via := parent
		if parent != "" {
			via = accountTarget(parent)
		}
		applied, overridden := dialers[id]
		if via != parent || overridden && applied != parent {
			clone := maps.Clone(original)
			name := "route-" + id
			clone["name"] = name
			if via != "" {
				clone["dialer-proxy"] = via
			} else {
				delete(clone, "dialer-proxy")
			}
			proxies = append(proxies, clone)
			targets[id] = name
		}
		return targets[id]
	}
	auth := []string{fmt.Sprintf("%s:%s", globalProxyUser, s.Auth)}
	rules := []string{"IN-USER," + globalProxyUser + "," + Group}
	groups := s.relayProxyGroups(hops, blocked, accountTarget)
	for _, vmKey := range slices.Sorted(maps.Keys(s.VMRoutes)) {
		vr := s.VMRoutes[vmKey]
		if vr.Selected == "" {
			continue
		}
		vmHops, err := s.resolveRouteFor(vmRelayPrefix(vmKey), vr.Selected, vr.Chain, vr.RouteHops, blocked, 1)
		if err != nil {
			continue
		}
		if resolvedRouteHasIPv6Server(vmHops, originals) {
			ipv6Enabled = true
		}
		vmGroups, vmExtraProxies, entryTarget := s.buildVMGroupsAndProxies(vmKey, vr, vmHops, dialers, originals, accountTarget)
		proxies = append(proxies, vmExtraProxies...)
		groups = append(groups, vmGroups...)
		u := vmUserName(vmKey)
		auth = append(auth, u+":"+s.derivedPassword(u))
		rules = append(rules, "IN-USER,"+u+","+entryTarget)
	}
	config := map[string]any{
		"mixed-port":         s.Port,
		"bind-address":       "127.0.0.1",
		"allow-lan":          false,
		"skip-auth-prefixes": []string{},
		"mode":               "rule",
		"ipv6":               ipv6Enabled,
		"log-level":          "warning",
		"find-process-mode":  "off",
		"tun":                map[string]any{"enable": false},
		"dns":                dns,
		"geo-auto-update":    false,
		"profile":            map[string]any{"store-selected": false},
		"proxy-groups":       groups,
		"proxies":            proxies,
		"authentication":     auth,
		"rules":              append(rules, "MATCH,REJECT"),
		"unified-delay":      true,
	}
	if strings.TrimSpace(ctrlAddr) != "" {
		config["external-controller"] = ctrlAddr
	}
	if strings.TrimSpace(ctrlSecret) != "" {
		config["secret"] = ctrlSecret
	}
	if strings.TrimSpace(bindIface) != "" {
		config["interface-name"] = bindIface
	}
	return yaml.Marshal(config)
}

func (s Store) buildVMGroupsAndProxies(
	vmKey string,
	vr VMRoute,
	vmHops []ResolvedHop,
	globalDialers map[string]string,
	originals map[string]map[string]any,
	accountTarget func(string) string,
) (groups []any, extraProxies []map[string]any, entryTarget string) {
	explicit := len(vr.RouteHops) > 0 || len(vr.Chain) > 0
	if !explicit {
		return nil, nil, accountTarget(vr.Selected)
	}
	vmDialers := hopDialers(vmHops, true)
	hash := vmShortHash(vmKey)
	clonedNames := map[string]string{}
	visiting := map[string]bool{}
	var resolveHopNode func(id string) string
	resolveHopNode = func(id string) string {
		if existing, ok := clonedNames[id]; ok {
			return existing
		}
		if originals[id] == nil || visiting[id] {
			return id
		}
		visiting[id] = true
		defer delete(visiting, id)
		origParent, _ := originals[id]["dialer-proxy"].(string)
		effectiveGlobal, over := globalDialers[id]
		if !over {
			effectiveGlobal = origParent
		}
		wantVia := vmDialers[id]
		if wantVia != "" && originals[wantVia] != nil {
			wantVia = resolveHopNode(wantVia)
		}
		if wantVia == effectiveGlobal {
			clonedNames[id] = id
			return id
		}
		name := "vm-" + hash + "-" + id
		clone := maps.Clone(originals[id])
		clone["name"] = name
		if wantVia != "" {
			clone["dialer-proxy"] = wantVia
		} else {
			delete(clone, "dialer-proxy")
		}
		extraProxies = append(extraProxies, clone)
		clonedNames[id] = name
		return name
	}
	for _, hop := range vmHops {
		if hop.Relay != nil {
			members := make([]string, len(hop.Candidates))
			for i, id := range hop.Candidates {
				members[i] = resolveHopNode(id)
			}
			groups = append(groups, relayProxyGroup(hop.GroupName, hop.Relay.Strategy, members, false))
		} else if hop.NodeID != "" {
			resolveHopNode(hop.NodeID)
		}
	}
	exitName := resolveHopNode(vr.Selected)
	grp := vmGroupName(vmKey)
	groups = append(groups, map[string]any{
		"name":    grp,
		"type":    "select",
		"proxies": []string{exitName},
	})
	return groups, extraProxies, grp
}

func routeHasIPv6Server(route []string, nodes map[string]map[string]any) bool {
	for _, id := range route {
		server, _ := nodes[id]["server"].(string)
		server = strings.TrimSpace(server)
		if strings.HasPrefix(server, "[") && strings.HasSuffix(server, "]") {
			server = server[1 : len(server)-1]
		}
		if addr, err := netip.ParseAddr(server); err == nil && addr.Is6() && !addr.Is4In6() {
			return true
		}
	}
	return false
}
