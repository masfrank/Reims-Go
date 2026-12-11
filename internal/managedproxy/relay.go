package managedproxy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	RelayStrategyFallback = "fallback"
	RelayStrategyURLTest  = "url-test"

	relayGroupPrefix      = "REIMS-RELAY-"
	MaxRelayGroupNodes    = 300
	relayProbeURL         = "https://www.gstatic.com/generate_204"
	relayProbeIntervalSec = 180
	relayProbeTimeoutMs   = 5000
	relayURLTestTolerance = 50
)

// RelayGroup defines an automatic transit pool for a non-exit hop.
type RelayGroup struct {
	Strategy string   `json:"strategy"`
	SourceID string   `json:"source_id,omitempty"`
	NodeIDs  []string `json:"node_ids,omitempty"`
}

// RouteHop represents one hop from entry to exit in an explicit proxy chain.
type RouteHop struct {
	NodeID string      `json:"node_id,omitempty"`
	Direct bool        `json:"direct,omitempty"`
	Relay  *RelayGroup `json:"relay,omitempty"`
}

// ResolvedHop holds validated routing metadata ready for Mihomo YAML and UI status.
type ResolvedHop struct {
	NodeID         string      `json:"node_id,omitempty"`
	Direct         bool        `json:"direct,omitempty"`
	Relay          *RelayGroup `json:"relay,omitempty"`
	GroupName      string      `json:"group_name,omitempty"`
	Candidates     []string    `json:"-"`
	CandidateCount int         `json:"candidate_count,omitempty"`
	ActiveNodeID   string      `json:"active_node_id,omitempty"`
}

func (h ResolvedHop) targetName() string {
	if h.Relay != nil {
		return h.GroupName
	}
	return h.NodeID
}

func cloneRelayGroup(g *RelayGroup) *RelayGroup {
	if g == nil {
		return nil
	}
	return &RelayGroup{
		Strategy: g.Strategy,
		SourceID: g.SourceID,
		NodeIDs:  append([]string(nil), g.NodeIDs...),
	}
}

func cloneRouteHops(hops []RouteHop) []RouteHop {
	if len(hops) == 0 {
		return nil
	}
	out := make([]RouteHop, len(hops))
	for i, h := range hops {
		out[i] = RouteHop{
			NodeID: h.NodeID,
			Direct: h.Direct,
			Relay:  cloneRelayGroup(h.Relay),
		}
	}
	return out
}

func validRelayStrategy(strategy string) bool {
	return strategy == RelayStrategyFallback || strategy == RelayStrategyURLTest
}

func relayMihomoGroupType(strategy string) string {
	switch strategy {
	case RelayStrategyFallback:
		return "fallback"
	case RelayStrategyURLTest:
		return "url-test"
	default:
		return ""
	}
}

func (s Store) findSource(id string) (Source, bool) {
	for _, src := range s.Sources {
		if src.ID == id {
			return src, true
		}
	}
	return Source{}, false
}

func (s Store) importedRelay(id string) *RelayGroup {
	if strings.HasPrefix(id, "relay-") {
		for _, src := range s.Sources {
			if relay := src.Relays[id]; relay != nil {
				return relay
			}
		}
	}
	return nil
}

// Route returns the entry-to-exit sequence of target IDs for the global route.
func (s Store) Route() ([]string, error) {
	return s.routeFor(relayGroupPrefix, s.Selected, s.Chain, s.RouteHops, s.BlockedNodes())
}

func (s Store) routeFor(prefix, selected string, chain []string, routeHops []RouteHop, blocked map[string]string) ([]string, error) {
	if len(routeHops) == 0 {
		return s.routeLegacy(selected, chain, blocked)
	}
	hops, err := s.resolveRouteFor(prefix, selected, chain, routeHops, blocked, 1)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(hops))
	for i, hop := range hops {
		out[i] = hop.targetName()
	}
	return out, nil
}

func (s Store) routeLegacy(selected string, chain []string, blocked map[string]string) ([]string, error) {
	if _, ok := s.Find(selected); !ok {
		return nil, errors.New("请先选择有效的最终出口")
	}
	if len(chain) > 0 {
		if chain[len(chain)-1] != selected {
			return nil, errors.New("代理链与最终出口不一致，请重新配置代理")
		}
		seen := map[string]bool{}
		for i, id := range chain {
			n, ok := s.Find(id)
			if !ok {
				return nil, errors.New("代理链中的节点已被移除，请重新选择；原配置已保留")
			}
			if i == 0 && n.NeedsRelay() {
				return nil, ErrRelayRequired
			}
			if seen[id] {
				return nil, errors.New("代理链不能重复使用同一个节点")
			}
			seen[id] = true
		}
		return s.checkRouteNodes(append([]string(nil), chain...), blocked)
	}
	var reversed []string
	seen := map[string]bool{}
	for id := selected; id != ""; {
		if id == pendingDialer {
			if s.validatePending {
				break
			}
			return nil, ErrRelayRequired
		}
		if relay := s.importedRelay(id); relay != nil {
			reversed = append(reversed, id)
			break
		}
		n, ok := s.Find(id)
		if !ok || seen[id] {
			return nil, errors.New("导入的代理链存在循环或缺失节点，请检查来源配置")
		}
		seen[id] = true
		reversed = append(reversed, id)
		id, _ = n.Config["dialer-proxy"].(string)
	}
	slices.Reverse(reversed)
	return s.checkRouteNodes(reversed, blocked)
}

// ResolveRoute validates and expands the global route into structured hops.
func (s Store) ResolveRoute() ([]ResolvedHop, error) {
	return s.resolveRouteFor(relayGroupPrefix, s.Selected, s.Chain, s.RouteHops, s.BlockedNodes(), 1)
}

// ResolveVMRoute validates and expands a per-VM dedicated route into structured hops.
func (s Store) ResolveVMRoute(vmName string) ([]ResolvedHop, bool, error) {
	key := NormalizeVMKey(vmName)
	vr, ok := s.VMRoutes[key]
	if !ok || vr.Selected == "" {
		return nil, false, nil
	}
	hops, err := s.resolveRouteFor(vmRelayPrefix(key), vr.Selected, vr.Chain, vr.RouteHops, s.BlockedNodes(), 1)
	return hops, true, err
}

func (s Store) resolveRouteFor(
	groupPrefix, selected string,
	chain []string,
	routeHops []RouteHop,
	blocked map[string]string,
	minRelayNodes int,
) ([]ResolvedHop, error) {
	if len(routeHops) == 0 {
		ids, err := s.routeLegacy(selected, chain, blocked)
		if err != nil {
			return nil, err
		}
		out := make([]ResolvedHop, len(ids))
		for i, id := range ids {
			if relay := s.importedRelay(id); relay != nil {
				out[i] = ResolvedHop{GroupName: id, Relay: relay, Candidates: relay.NodeIDs, CandidateCount: len(relay.NodeIDs)}
			} else {
				out[i] = ResolvedHop{NodeID: id}
			}
		}
		return out, nil
	}
	fixedNodes, err := s.validateFixedHops(selected, routeHops, blocked)
	if err != nil {
		return nil, err
	}
	return s.expandResolvedHops(groupPrefix, routeHops, fixedNodes, blocked, minRelayNodes)
}

func (s Store) validateFixedHops(selected string, routeHops []RouteHop, blocked map[string]string) (map[string]bool, error) {
	if _, ok := s.Find(selected); !ok {
		return nil, errors.New("请先选择有效的最终出口")
	}
	last := routeHops[len(routeHops)-1]
	if last.Relay != nil {
		return nil, errors.New("最终出口必须为单个固定节点，不能使用自动切换组")
	}
	if last.NodeID != selected {
		return nil, errors.New("代理链与最终出口不一致，请重新配置代理")
	}
	fixedNodes := map[string]bool{}
	fixedList := make([]string, 0, len(routeHops))
	for i, hop := range routeHops {
		hasNode := hop.NodeID != ""
		hasRelay := hop.Relay != nil
		if hasNode == hasRelay {
			return nil, errors.New("代理链配置无效，请重新配置代理")
		}
		if hasNode {
			n, ok := s.Find(hop.NodeID)
			if !ok {
				return nil, errors.New("代理链中的节点已被移除，请重新选择；原配置已保留")
			}
			if i == 0 && n.NeedsRelay() && !hop.Direct {
				return nil, ErrRelayRequired
			}
			if fixedNodes[hop.NodeID] {
				return nil, errors.New("代理链不能重复使用同一个节点")
			}
			fixedNodes[hop.NodeID] = true
			fixedList = append(fixedList, hop.NodeID)
		}
	}
	if _, err := s.checkRouteNodes(fixedList, blocked); err != nil {
		return nil, err
	}
	return fixedNodes, nil
}

func (s Store) expandResolvedHops(
	groupPrefix string,
	routeHops []RouteHop,
	fixedNodes map[string]bool,
	blocked map[string]string,
	minRelayNodes int,
) ([]ResolvedHop, error) {
	usedSources := map[string]bool{}
	relayClaimed := map[string]bool{}
	resolved := make([]ResolvedHop, len(routeHops))
	for i, hop := range routeHops {
		if hop.Relay == nil {
			resolved[i] = ResolvedHop{NodeID: hop.NodeID, Direct: hop.Direct}
			continue
		}
		candidates, err := s.resolveRelayCandidates(i, hop.Relay, fixedNodes, usedSources, relayClaimed, blocked, minRelayNodes)
		if err != nil {
			return nil, err
		}
		resolved[i] = ResolvedHop{
			Relay:          cloneRelayGroup(hop.Relay),
			GroupName:      fmt.Sprintf("%s%d", groupPrefix, i),
			Candidates:     candidates,
			CandidateCount: len(candidates),
		}
	}
	return resolved, nil
}

func (s Store) resolveRelayCandidates(
	hopIndex int,
	relay *RelayGroup,
	fixedNodes, usedSources, relayClaimed map[string]bool,
	blocked map[string]string,
	minRelayNodes int,
) ([]string, error) {
	if !validRelayStrategy(relay.Strategy) {
		return nil, errors.New("自动切换中转策略无效，请选择故障转移或最低延迟")
	}
	hasSource := strings.TrimSpace(relay.SourceID) != ""
	hasNodes := len(relay.NodeIDs) > 0
	if hasSource == hasNodes {
		return nil, errors.New("自动切换中转组需要指定来源或自选节点列表")
	}
	var candidates []string
	if hasSource {
		if usedSources[relay.SourceID] {
			return nil, errors.New("多跳代理链不能重复使用同一个中转来源")
		}
		usedSources[relay.SourceID] = true
		src, ok := s.findSource(relay.SourceID)
		if !ok {
			return nil, errors.New("自动切换中转组引用的来源已被移除，请重新选择；原配置已保留")
		}
		for _, n := range src.Nodes {
			if blocked[n.ID] != "" || fixedNodes[n.ID] || (hopIndex == 0 && n.NeedsRelay()) {
				continue
			}
			if relayClaimed[n.ID] {
				return nil, errors.New("多跳代理链的中转节点池存在重叠，请调整各跳范围")
			}
			candidates = append(candidates, n.ID)
		}
	} else {
		if len(relay.NodeIDs) > MaxRelayGroupNodes {
			return nil, fmt.Errorf("自动切换中转组最多包含 %d 个候选节点；请改用自选节点缩小范围", MaxRelayGroupNodes)
		}
		seen := map[string]bool{}
		for _, id := range relay.NodeIDs {
			if id == "" {
				return nil, errors.New("自动切换中转组包含无效节点")
			}
			if seen[id] {
				return nil, errors.New("自动切换中转组不能包含重复节点")
			}
			seen[id] = true
			n, ok := s.Find(id)
			if !ok {
				return nil, errors.New("自动切换中转组中的节点已被移除，请重新选择；原配置已保留")
			}
			if hopIndex == 0 && n.NeedsRelay() {
				return nil, ErrRelayRequired
			}
			if _, err := s.checkRouteNodes([]string{id}, blocked); err != nil {
				return nil, err
			}
			if fixedNodes[id] {
				return nil, errors.New("自动切换中转组不能包含最终出口或其他固定跳节点")
			}
			if relayClaimed[id] {
				return nil, errors.New("多跳代理链的中转节点池存在重叠，请调整各跳范围")
			}
			candidates = append(candidates, id)
		}
	}
	if len(candidates) > MaxRelayGroupNodes {
		return nil, fmt.Errorf("自动切换中转组最多包含 %d 个候选节点；请改用自选节点缩小范围", MaxRelayGroupNodes)
	}
	if len(candidates) < minRelayNodes {
		if minRelayNodes >= 2 {
			return nil, errors.New("自动切换中转组至少需要 2 个可用中转节点")
		}
		return nil, errors.New("自动切换中转组没有可用的中转节点，请重新选择；原配置已保留")
	}
	for _, id := range candidates {
		relayClaimed[id] = true
	}
	return candidates, nil
}

func compileHopsTarget(hops []RouteHop, blocked map[string]string, prefix string, s Store) (selected string, chain []string, routeHops []RouteHop, err error) {
	if len(hops) == 0 {
		return "", nil, nil, errors.New("请至少选择一个最终出口")
	}
	last := hops[len(hops)-1]
	if last.Relay != nil {
		return "", nil, nil, errors.New("最终出口必须为单个固定节点，不能使用自动切换组")
	}
	if last.NodeID == "" {
		return "", nil, nil, errors.New("请先选择有效的最终出口")
	}
	hasRelay := slices.ContainsFunc(hops, func(h RouteHop) bool { return h.Relay != nil })
	hasDirect := slices.ContainsFunc(hops, func(h RouteHop) bool { return h.Direct })
	if !hasRelay && !hasDirect {
		ids := make([]string, len(hops))
		for i, h := range hops {
			if h.NodeID == "" {
				return "", nil, nil, errors.New("代理链配置无效，请重新配置代理")
			}
			ids[i] = h.NodeID
		}
		sel := ids[len(ids)-1]
		var ch []string
		if len(ids) > 1 {
			ch = ids
		}
		if _, err := s.routeFor(prefix, sel, ch, nil, blocked); err != nil {
			return "", nil, nil, err
		}
		return sel, ch, nil, nil
	}
	cloned := cloneRouteHops(hops)
	minRelay := 1
	if hasRelay {
		minRelay = 2
	}
	if _, err := s.resolveRouteFor(prefix, last.NodeID, nil, cloned, blocked, minRelay); err != nil {
		return "", nil, nil, err
	}
	return last.NodeID, nil, cloned, nil
}

// SetRouteHops validates and persists the global route hops.
func (s *Store) SetRouteHops(hops []RouteHop) error {
	sel, ch, rh, err := compileHopsTarget(hops, s.BlockedNodes(), relayGroupPrefix, *s)
	if err != nil {
		return err
	}
	s.Selected, s.Chain, s.RouteHops = sel, ch, rh
	return nil
}

// SetVMRouteHops validates and persists a per-VM dedicated route override.
func (s *Store) SetVMRouteHops(vmName string, hops []RouteHop) error {
	key := NormalizeVMKey(vmName)
	if key == "" {
		return errors.New("虚拟机名称不能为空")
	}
	sel, ch, rh, err := compileHopsTarget(hops, s.BlockedNodes(), vmRelayPrefix(key), *s)
	if err != nil {
		return err
	}
	if s.VMRoutes == nil {
		s.VMRoutes = make(map[string]VMRoute)
	}
	s.VMRoutes[key] = VMRoute{Selected: sel, Chain: ch, RouteHops: rh}
	return nil
}

// ClearVMRoute removes any dedicated route override for vmName.
func (s *Store) ClearVMRoute(vmName string) {
	key := NormalizeVMKey(vmName)
	if key == "" || len(s.VMRoutes) == 0 {
		return
	}
	delete(s.VMRoutes, key)
}

func vmRouteUsesSource(nodeIDs map[string]bool, sourceID, selected string, chain []string, routeHops []RouteHop, hasRelays bool) bool {
	if len(routeHops) > 0 {
		for _, hop := range routeHops {
			if hop.NodeID != "" && nodeIDs[hop.NodeID] {
				return true
			}
			if hop.Relay != nil {
				if hop.Relay.SourceID == sourceID {
					return true
				}
				for _, id := range hop.Relay.NodeIDs {
					if nodeIDs[id] {
						return true
					}
				}
			}
		}
		return false
	}
	if len(chain) > 1 {
		for _, id := range chain {
			if nodeIDs[id] {
				return true
			}
		}
	}
	return nodeIDs[selected] && (len(chain) > 1 || hasRelays || selected != "")
}

// UsesSource reports whether the global route or any per-VM route uses sourceID.
func (s Store) UsesSource(sourceID string) bool {
	nodeIDs := map[string]bool{}
	if src, ok := s.findSource(sourceID); ok {
		for _, n := range src.Nodes {
			nodeIDs[n.ID] = true
		}
	}
	if vmRouteUsesSource(nodeIDs, sourceID, s.Selected, s.Chain, s.RouteHops, s.HasRelayGroups()) {
		return true
	}
	for _, vr := range s.VMRoutes {
		if vmRouteUsesSource(nodeIDs, sourceID, vr.Selected, vr.Chain, vr.RouteHops, false) {
			return true
		}
	}
	return false
}

// HasRelayGroups reports whether the active global route uses an auto-switch relay group.
func (s Store) HasRelayGroups() bool {
	if len(s.RouteHops) != 0 || len(s.Chain) != 0 {
		return slices.ContainsFunc(s.RouteHops, func(h RouteHop) bool { return h.Relay != nil })
	}
	for _, src := range s.Sources {
		if len(src.Relays) > 0 {
			ids, _ := s.routeLegacy(s.Selected, s.Chain, nil)
			return len(ids) > 0 && s.importedRelay(ids[0]) != nil
		}
	}
	return false
}

func (s Store) relayProxyGroups(hops []ResolvedHop, blocked map[string]string, accountTarget func(string) string) []any {
	groups := make([]any, 0, len(hops)+2)
	globalTarget := s.Selected
	if globalTarget == "" {
		globalTarget = "REJECT"
	}
	groups = append(groups, map[string]any{
		"name":    Group,
		"type":    "select",
		"proxies": []string{globalTarget},
	})
	for _, hop := range hops {
		if hop.Relay != nil && s.importedRelay(hop.GroupName) == nil {
			groups = append(groups, relayProxyGroup(hop.GroupName, hop.Relay.Strategy, hop.Candidates, false))
		}
	}
	for _, src := range s.Sources {
		for _, id := range slices.Sorted(maps.Keys(src.Relays)) {
			if blocked[id] != "" {
				continue
			}
			relay := src.Relays[id]
			members := make([]string, len(relay.NodeIDs))
			for i, member := range relay.NodeIDs {
				members[i] = accountTarget(member)
			}
			groups = append(groups, relayProxyGroup(id, relay.Strategy, members, len(hops) == 0 || hops[0].GroupName != id))
		}
	}
	return groups
}

func relayProxyGroup(name, strategy string, members []string, lazy bool) map[string]any {
	group := map[string]any{
		"name": name, "type": relayMihomoGroupType(strategy), "proxies": members,
		"url": relayProbeURL, "interval": relayProbeIntervalSec, "timeout": relayProbeTimeoutMs, "lazy": lazy,
	}
	if strategy == RelayStrategyURLTest {
		group["tolerance"] = relayURLTestTolerance
	}
	return group
}

func hopDialers(hops []ResolvedHop, explicit bool) map[string]string {
	dialers := map[string]string{}
	if !explicit {
		return dialers
	}
	for i, hop := range hops {
		upstream := ""
		if i > 0 {
			upstream = hops[i-1].targetName()
		}
		if hop.Relay != nil {
			for _, id := range hop.Candidates {
				dialers[id] = upstream
			}
		} else {
			dialers[hop.NodeID] = upstream
		}
	}
	return dialers
}

func resolvedRouteHasIPv6Server(hops []ResolvedHop, nodes map[string]map[string]any) bool {
	ids := make([]string, 0, len(hops))
	for _, hop := range hops {
		if hop.Relay != nil {
			ids = append(ids, hop.Candidates...)
		} else if hop.NodeID != "" {
			ids = append(ids, hop.NodeID)
		}
	}
	return routeHasIPv6Server(ids, nodes)
}

func (s *Store) refreshRouteHopsForSource(sourceIndex int, updated Source) ([]RouteHop, int, error) {
	oldSource := s.Sources[sourceIndex]
	available := make(map[string]bool, len(updated.Nodes))
	for _, n := range updated.Nodes {
		available[n.ID] = true
	}
	oldIDs := make(map[string]Node, len(oldSource.Nodes))
	for _, n := range oldSource.Nodes {
		oldIDs[n.ID] = n
	}
	for _, hop := range s.RouteHops {
		if hop.NodeID == "" {
			continue
		}
		if old, existed := oldIDs[hop.NodeID]; existed && !available[old.ID] {
			reason := "节点未包含在更新中"
			for _, issue := range updated.Skipped {
				if issue.Name == old.Name {
					reason = issue.Reason
					break
				}
			}
			return nil, 0, &RouteRemovedError{fmt.Sprintf("订阅更新移除或跳过了当前出口或中转节点 %q：%s；原配置已保留，请先应用其他节点再更新", old.Name, reason)}
		}
	}
	nextHops := cloneRouteHops(s.RouteHops)
	pruned := 0
	for i := range nextHops {
		relay := nextHops[i].Relay
		if relay == nil || len(relay.NodeIDs) == 0 {
			continue
		}
		kept := make([]string, 0, len(relay.NodeIDs))
		for _, id := range relay.NodeIDs {
			if _, fromOld := oldIDs[id]; fromOld && !available[id] {
				pruned++
				continue
			}
			kept = append(kept, id)
		}
		if len(kept) == 0 {
			return nil, 0, &RouteRemovedError{"订阅更新移除了当前自动切换中转组中的全部可用节点；原配置已保留，请先调整代理链再更新"}
		}
		relay.NodeIDs = kept
	}
	trial := *s
	trial.Sources = append([]Source(nil), s.Sources...)
	trial.Sources[sourceIndex] = updated
	trial.RouteHops = nextHops
	if _, err := trial.resolveRouteFor(relayGroupPrefix, trial.Selected, trial.Chain, trial.RouteHops, trial.BlockedNodes(), 1); err != nil {
		if errors.Is(err, ErrLocalProxyNode) {
			return nil, 0, err
		}
		return nil, 0, &RouteRemovedError{"订阅更新后当前自动切换中转组无可用节点；原配置已保留，请先调整代理链再更新"}
	}
	return nextHops, pruned, nil
}

func vmShortHash(vmKey string) string {
	h := sha256.Sum256([]byte(NormalizeVMKey(vmKey)))
	return hex.EncodeToString(h[:6])
}

func vmGroupName(vmKey string) string { return "REIMS-VM-" + vmShortHash(vmKey) }
func vmRelayPrefix(vmKey string) string { return vmGroupName(vmKey) + "-RELAY-" }
func vmUserName(vmKey string) string { return "vm-" + vmShortHash(vmKey) }

func relayGroupMatches(groupType string, members []string, hop ResolvedHop) bool {
	if hop.Relay == nil {
		return false
	}
	want := relayMihomoGroupType(hop.Relay.Strategy)
	typeOK := strings.EqualFold(groupType, want) ||
		(hop.Relay.Strategy == RelayStrategyURLTest && strings.EqualFold(groupType, "URLTest")) ||
		(hop.Relay.Strategy == RelayStrategyFallback && strings.EqualFold(groupType, "Fallback"))
	return typeOK && slices.Equal(members, hop.Candidates)
}
