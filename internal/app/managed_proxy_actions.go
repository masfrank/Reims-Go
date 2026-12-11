package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/managedproxy"
	"github.com/Nwflower/reims-go/internal/proxyimport"
)

var managedNodeHostname = regexp.MustCompile(`^(?i:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)(?:\.(?i:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?))*$`)

// GetManagedProxyStatus returns sanitized status, sources, nodes, route hops,
// VM assignments, and core availability for the Built-in Proxy page and VM cards.
func (a *App) GetManagedProxyStatus() (map[string]any, error) {
	a.managedProxyMu.Lock()
	defer a.managedProxyMu.Unlock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		return nil, err
	}
	return a.buildManagedProxyStatusLocked(store, dataRoot), nil
}

func (a *App) buildManagedProxyStatusLocked(store managedproxy.Store, dataRoot string) map[string]any {
	blocked := store.BlockedNodes()
	sources := make([]any, 0, len(store.Sources))
	for _, src := range store.Sources {
		sources = append(sources, sanitizeSourceForUI(src, blocked))
	}

	mgr := a.ensureManagedProxyLocked(dataRoot)
	ctx, cancel := context.WithTimeout(a.baseCtx(), 2*time.Second)
	defer cancel()

	corePath, coreErr := managedproxy.CorePath(dataRoot)
	coreError := ""
	if coreErr != nil {
		coreError = coreErr.Error()
	}
	meta, _ := managedproxy.ReadCoreMeta(dataRoot)

	running, stage := mgr.Running(ctx, store)
	version := ""
	if running {
		version = mgr.Version(ctx)
	}
	if version == "" && meta.DetectedVersion != "" {
		version = meta.DetectedVersion
	}

	route, routeErr := store.Route()
	if route == nil {
		route = append([]string{}, store.Chain...)
	}
	routeHops := a.resolveDisplayRouteHops(ctx, mgr, store, route, running)
	routeError := ""
	if routeErr != nil && store.Selected != "" {
		routeError = routeErr.Error()
	}

	port := store.Port
	if store.AutoPort && store.Revision == "" {
		port = 0
	}
	endpoint := ""
	if port > 0 {
		endpoint = fmt.Sprintf("127.0.0.1:%d", port)
	}

	vmRoutes := map[string]any{}
	for vmKey, vr := range store.VMRoutes {
		vmRoutes[vmKey] = map[string]any{
			"selected":   vr.Selected,
			"chain":      vr.Chain,
			"route_hops": vr.RouteHops,
		}
	}

	return map[string]any{
		"core_available":          coreErr == nil,
		"core_version":            managedproxy.CoreVersion,
		"core_detected_version":   version,
		"core_path":               corePath,
		"core_error":              coreError,
		"running":                 running,
		"ready_stage":             stage,
		"active":                  store.Active,
		"manually_stopped":        a.managedProxyManuallyStopped,
		"proxy_plugin_enabled":    a.proxyPluginEnabled(),
		"port":                    port,
		"endpoint":                endpoint,
		"auto_port":               store.AutoPort,
		"bind_physical_interface": store.BindPhysicalInterface,
		"bound_interface":         mgr.BoundInterface(),
		"revision":                store.Revision,
		"selected":                store.Selected,
		"chain":                   store.Chain,
		"route":                   route,
		"route_hops":              routeHops,
		"route_error":             routeError,
		"vm_routes":               vmRoutes,
		"vm_states":               a.collectManagedProxyVMStates(store),
		"sources":                 sources,
		"bootstrap_dns":           strings.Join(store.NodeResolvers(), "、"),
		"last_error":              mgr.LastError(),
	}
}

func (a *App) collectManagedProxyVMStates(store managedproxy.Store) []map[string]any {
	ctx, cancel := context.WithTimeout(a.baseCtx(), 3*time.Second)
	defer cancel()
	vms, err := a.listVMsInternal(ctx)
	if err != nil {
		return []map[string]any{}
	}
	c, _ := a.client()
	a.mu.Lock()
	pluginMgr := a.pluginMgr
	a.mu.Unlock()

	out := make([]map[string]any, 0, len(vms))
	for _, vm := range vms {
		networkMode := "unknown"
		if c != nil {
			if det, showErr := c.Show(ctx, vm.Name); showErr == nil && strings.TrimSpace(det.NetworkMode) != "" {
				networkMode = det.NetworkMode
			}
		}
		hasOverride := false
		if pluginMgr != nil {
			_, hasOverride = a.proxyVMOverrideScope(pluginMgr, vm.Name)
		}
		vr, hasDedicated := store.VMRoutes[managedproxy.NormalizeVMKey(vm.Name)]
		var exitIP, exitCountry string
		a.egressMu.Lock()
		if rep := a.egressReports[normalizeVMMapKey(vm.Name)]; rep != nil && rep.Snapshot != nil {
			exitIP = rep.Snapshot.IP
			exitCountry = rep.Snapshot.Country
		}
		a.egressMu.Unlock()

		entry := map[string]any{
			"name":         vm.Name,
			"state":        vm.State,
			"network_mode": networkMode,
			"has_override": hasOverride,
			"uses_managed": networkMode == "proxy" && !hasOverride && (store.Active || hasDedicated),
		}
		if hasDedicated {
			entry["dedicated_node"] = vr.Selected
		}
		if exitIP != "" {
			entry["exit_ip"] = exitIP
		}
		if exitCountry != "" {
			entry["exit_country"] = exitCountry
		}
		out = append(out, entry)
	}
	return out
}

func sanitizeSourceForUI(src managedproxy.Source, blocked map[string]string) map[string]any {
	nodes := make([]any, 0, len(src.Nodes))
	for _, n := range src.Nodes {
		country, highRisk := managedproxy.InferNodeRegion(n.Name)
		item := map[string]any{
			"id":        n.ID,
			"name":      n.Name,
			"type":      n.Type,
			"country":   country,
			"high_risk": highRisk,
		}
		if src.URL == "" {
			item["server"] = n.Config["server"]
			item["port"] = n.Config["port"]
		}
		if n.NeedsRelay() {
			item["relay_required"] = true
		}
		if reason := blocked[n.ID]; reason != "" {
			item["blocked_reason"] = reason
		}
		nodes = append(nodes, item)
	}
	hostName := ""
	if u, err := url.Parse(src.URL); err == nil {
		hostName = u.Hostname()
	}
	return map[string]any{
		"id":             src.ID,
		"name":           src.Name,
		"remote":         src.URL != "",
		"host":           hostName,
		"interval_hours": src.Interval,
		"updated_at":     src.Updated,
		"error":          src.Error,
		"usage":          src.Usage,
		"nodes":          nodes,
		"skipped":        src.Skipped,
	}
}

func (a *App) resolveDisplayRouteHops(ctx context.Context, mgr *managedproxy.Manager, store managedproxy.Store, route []string, running bool) []managedproxy.ResolvedHop {
	routeHops, err := store.ResolveRoute()
	if err != nil {
		routeHops = make([]managedproxy.ResolvedHop, 0, len(store.RouteHops))
		for _, h := range store.RouteHops {
			routeHops = append(routeHops, managedproxy.ResolvedHop{NodeID: h.NodeID, Direct: h.Direct, Relay: h.Relay})
		}
		if len(routeHops) == 0 && len(route) > 0 {
			for _, id := range route {
				routeHops = append(routeHops, managedproxy.ResolvedHop{NodeID: id})
			}
		}
		return routeHops
	}
	if running {
		for i := range routeHops {
			if routeHops[i].Relay != nil && routeHops[i].GroupName != "" {
				routeHops[i].ActiveNodeID = mgr.ActiveRelayNode(ctx, routeHops[i].GroupName)
			}
		}
	}
	return routeHops
}

// DiscoverLocalProxyConfigs scans local Clash/FlClash/Party/Nyanpasu/Surge profiles.
func (a *App) DiscoverLocalProxyConfigs() ([]proxyimport.Config, error) {
	return proxyimport.Discover(a.managedProxyKey())
}

// ImportLocalProxyConfig imports a signed profile handle discovered on this host.
func (a *App) ImportLocalProxyConfig(handleID string) (map[string]any, error) {
	if strings.TrimSpace(handleID) == "" {
		return nil, errors.New("缺少本机配置句柄")
	}
	configs, err := proxyimport.Discover(a.managedProxyKey())
	if err != nil {
		return nil, err
	}
	for _, c := range configs {
		if c.ID != handleID {
			continue
		}
		if c.Error != "" {
			return nil, errors.New(c.Error)
		}
		return a.commitManagedSourceImport(c.Client+" · "+c.Name, c.URL, c.Data, c.SourceID, 0, "", "", false)
	}
	return nil, errors.New("这份本机配置已更新或不在原位置，请点击“重新检测”后再导入")
}

// ImportManagedProxySource imports a new HTTPS subscription URL, Clash/Mihomo YAML,
// share-link list, Base64 text, or manual SOCKS5/HTTP/SSH node.
func (a *App) ImportManagedProxySource(req managedproxy.ImportSourceRequest) (map[string]any, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		return nil, errors.New("请填写 1–100 字节的来源名称")
	}
	if req.IntervalHours < 0 || req.IntervalHours > 168 {
		return nil, errors.New("更新间隔应为 0–168 小时，0 表示手动更新")
	}
	rawURL := strings.TrimSpace(req.URL)
	content := req.Content
	if rawURL == "" && strings.TrimSpace(content) == "" {
		return nil, errors.New("请填写 HTTPS 订阅链接或提供 Clash/Mihomo YAML、节点分享链接文本")
	}
	if len(content) > managedproxy.MaxImport {
		return nil, errors.New("配置超过 8 MiB 上限")
	}

	var data []byte
	usage := ""
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return nil, errors.New("订阅需要完整的 HTTPS 网址，不支持地址内用户名和密码")
		}
		store, err := managedproxy.Load(a.managedProxyDataRoot())
		if err != nil {
			return nil, err
		}
		client, err := a.buildSubscriptionHTTPClient(store, req.HostDownload)
		if err != nil {
			return nil, err
		}
		defer client.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(a.baseCtx(), 35*time.Second)
		defer cancel()
		data, usage, err = managedproxy.Fetch(ctx, client, rawURL)
		if err != nil {
			return nil, err
		}
	} else {
		data = []byte(content)
	}
	return a.commitManagedSourceImport(name, rawURL, data, "", req.IntervalHours, usage, "", false)
}

// RefreshManagedProxySource refreshes a remote or local proxy source, supporting
// two-step confirmation when an update drops a node in an active route.
func (a *App) RefreshManagedProxySource(id string, hostDownload bool, content, confirmRefresh string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("缺少来源 ID")
	}
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		return nil, err
	}
	var target managedproxy.Source
	found := false
	for _, src := range store.Sources {
		if src.ID == id {
			target = src
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("订阅来源不存在")
	}

	if confirmRefresh != "" {
		a.managedProxyMu.Lock()
		pending := a.pendingProxyRefresh
		a.pendingProxyRefresh = nil
		a.managedProxyMu.Unlock()
		if pending == nil || pending.token != confirmRefresh || pending.sourceID != target.ID ||
			pending.sourceURL != target.URL || !pending.updated.Equal(target.Updated) || pending.revision != store.Revision {
			return nil, errors.New("这次更新的确认已过期，请重新刷新订阅")
		}
		return a.commitManagedSourceImport(target.Name, target.URL, pending.data, target.ID, target.Interval, pending.usage, confirmRefresh, true)
	}

	var data []byte
	usage := ""
	if target.URL == "" {
		if strings.TrimSpace(content) == "" {
			return nil, errors.New("本地来源需要提供新的配置内容才能更新")
		}
		if len(content) > managedproxy.MaxImport {
			return nil, errors.New("配置超过 8 MiB 上限")
		}
		data = []byte(content)
	} else {
		if content != "" {
			return nil, errors.New("订阅来源从订阅链接更新，不能用粘贴内容替换")
		}
		client, err := a.buildSubscriptionHTTPClient(store, hostDownload)
		if err != nil {
			a.recordSourceFailure(id, err)
			return nil, err
		}
		defer client.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(a.baseCtx(), 35*time.Second)
		defer cancel()
		data, usage, err = managedproxy.Fetch(ctx, client, target.URL)
		if err != nil {
			a.recordSourceFailure(id, err)
			return nil, err
		}
	}
	return a.commitManagedSourceImport(target.Name, target.URL, data, target.ID, target.Interval, usage, "", false)
}

func (a *App) commitManagedSourceImport(name, rawURL string, data []byte, sourceID string, interval int, usage, confirmToken string, dropRoute bool) (map[string]any, error) {
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	if _, err := managedproxy.CorePath(dataRoot); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	beforeUpdated := time.Time{}
	if sourceID != "" {
		for _, s := range store.Sources {
			if s.ID == sourceID {
				beforeUpdated = s.Updated
				break
			}
		}
	}

	var pruned int
	if dropRoute {
		pruned, err = store.ImportDroppingRoute(name, rawURL, data, sourceID, interval, usage)
	} else {
		pruned, err = store.ImportWithPruned(name, rawURL, data, sourceID, interval, usage)
	}
	if err != nil {
		var removed *managedproxy.RouteRemovedError
		if errors.As(err, &removed) && sourceID != "" && !dropRoute {
			tok := managedproxy.Token()[:16]
			a.pendingProxyRefresh = &pendingProxyRefresh{
				token: tok, sourceID: sourceID, sourceURL: rawURL,
				updated: beforeUpdated, revision: store.Revision, data: data, usage: usage,
			}
			status := a.buildManagedProxyStatusLocked(store, dataRoot)
			a.managedProxyMu.Unlock()
			return map[string]any{
				"needs_confirm": true,
				"confirm_token": tok,
				"message":       removed.Error(),
				"status":        status,
			}, nil
		}
		a.managedProxyMu.Unlock()
		a.recordSourceFailure(sourceID, err)
		return nil, err
	}

	candidate := store
	if _, ok := candidate.Find(candidate.Selected); !ok {
		added := store.Sources[len(store.Sources)-1]
		if sourceID != "" {
			for _, src := range store.Sources {
				if src.ID == sourceID {
					added = src
					break
				}
			}
		}
		if len(added.Nodes) > 0 {
			candidate = store.ForNodeValidation(added.Nodes[0].ID)
		}
	}
	ctx, cancel := context.WithTimeout(a.baseCtx(), 20*time.Second)
	defer cancel()
	if err := managedproxy.Validate(ctx, dataRoot, candidate); err != nil {
		a.managedProxyMu.Unlock()
		a.recordSourceFailure(sourceID, err)
		return nil, err
	}
	if _, ok := store.Find(store.Selected); !ok {
		store.Selected = ""
		store.Active = false
	}

	needReload, err := a.syncCoreAfterStoreChangeLocked(ctx, &store, dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		a.recordSourceFailure(sourceID, err)
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()

	if needReload {
		a.forceResetProxyBridgeEpochs("", "managed proxy source updated")
		a.onProxySettingsChanged("")
	}
	a.emit("reims:proxy-updated", true)
	msg := "已导入节点来源"
	if pruned > 0 {
		msg = fmt.Sprintf("已更新订阅，并从中转组自动移除 %d 个已下线候选节点", pruned)
	}
	return map[string]any{"status": status, "message": msg}, nil
}

func (a *App) reloadCoreWithStoreLocked(ctx context.Context, store *managedproxy.Store, dataRoot string) error {
	a.mu.Lock()
	pluginMgr := a.pluginMgr
	a.mu.Unlock()
	store.GuestDNS = a.guestDNSForManagedProxy(pluginMgr)
	store.BootstrapDNS = managedproxy.BootstrapDNSURLs()
	store.Revision = managedproxy.Token()
	a.managedProxyManuallyStopped = false

	mgr := a.ensureManagedProxyLocked(dataRoot)
	if err := mgr.Start(ctx, store); err != nil {
		return err
	}
	return store.Save(dataRoot)
}

func (a *App) syncCoreAfterStoreChangeLocked(ctx context.Context, store *managedproxy.Store, dataRoot string) (bool, error) {
	shouldRun := (store.Active || len(store.VMRoutes) > 0) && !a.managedProxyManuallyStopped
	if shouldRun {
		if err := a.reloadCoreWithStoreLocked(ctx, store, dataRoot); err != nil {
			return false, err
		}
		return true, nil
	}
	if !store.Active && len(store.VMRoutes) == 0 {
		_ = a.ensureManagedProxyLocked(dataRoot).Stop()
	}
	if err := store.Save(dataRoot); err != nil {
		return false, err
	}
	return false, nil
}

func (a *App) recordSourceFailure(id string, failure error) {
	if id == "" || failure == nil {
		return
	}
	a.managedProxyMu.Lock()
	defer a.managedProxyMu.Unlock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		return
	}
	for i := range store.Sources {
		if store.Sources[i].ID == id {
			store.Sources[i].Error = failure.Error()
			store.Sources[i].Attempted = time.Now()
			_ = store.Save(dataRoot)
			return
		}
	}
}

// EditManagedProxySource updates source display name, update interval, and optional URL.
func (a *App) EditManagedProxySource(id, name, rawURL string, intervalHours int) (map[string]any, error) {
	id, name = strings.TrimSpace(id), strings.TrimSpace(name)
	if id == "" || name == "" || len(name) > 100 || intervalHours < 0 || intervalHours > 168 {
		return nil, errors.New("来源名称或更新间隔无效")
	}
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	found := false
	for i := range store.Sources {
		if store.Sources[i].ID == id {
			store.Sources[i].Name = name
			store.Sources[i].Interval = intervalHours
			if trimmedURL := strings.TrimSpace(rawURL); trimmedURL != "" {
				u, uErr := url.Parse(trimmedURL)
				if uErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
					a.managedProxyMu.Unlock()
					return nil, errors.New("订阅需要完整的 HTTPS 网址")
				}
				store.Sources[i].URL = trimmedURL
			}
			found = true
			break
		}
	}
	if !found {
		a.managedProxyMu.Unlock()
		return nil, errors.New("订阅来源不存在")
	}
	if err := store.Save(dataRoot); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}

// EditManagedProxyNode modifies server and port of a locally imported node in-place.
func (a *App) EditManagedProxyNode(sourceID, nodeID, server string, serverPort int) (map[string]any, error) {
	server = strings.Trim(strings.TrimSpace(server), "[]")
	if len(server) > 253 || (net.ParseIP(server) == nil && !managedNodeHostname.MatchString(server)) {
		return nil, errors.New("服务器地址无效，请填写 IP 地址或域名")
	}
	if serverPort < 1 || serverPort > 65535 {
		return nil, errors.New("节点端口应为 1–65535")
	}
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	updated := false
	for i := range store.Sources {
		if store.Sources[i].ID != sourceID {
			continue
		}
		if store.Sources[i].URL != "" {
			a.managedProxyMu.Unlock()
			return nil, errors.New("订阅节点会在更新订阅时被覆盖，仅可编辑本地导入的节点")
		}
		for j, n := range store.Sources[i].Nodes {
			if n.ID == nodeID {
				store.Sources[i].Nodes[j].Config["server"] = server
				store.Sources[i].Nodes[j].Config["port"] = serverPort
				updated = true
				break
			}
		}
		break
	}
	if !updated {
		a.managedProxyMu.Unlock()
		return nil, errors.New("节点或来源不存在")
	}
	candidate := store
	if candidate.Selected == "" {
		candidate = store.ForNodeValidation(nodeID)
	}
	ctx, cancel := context.WithTimeout(a.baseCtx(), 20*time.Second)
	defer cancel()
	if err := managedproxy.Validate(ctx, dataRoot, candidate); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	reloaded, err := a.syncCoreAfterStoreChangeLocked(ctx, &store, dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()

	if reloaded {
		a.forceResetProxyBridgeEpochs("", "managed proxy node edited")
		a.onProxySettingsChanged("")
	}
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}

// DeleteManagedProxySource removes an unused subscription or manual source.
func (a *App) DeleteManagedProxySource(id string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	idx := -1
	for i, src := range store.Sources {
		if src.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		a.managedProxyMu.Unlock()
		return nil, errors.New("订阅来源不存在")
	}
	if store.UsesSource(id) {
		a.managedProxyMu.Unlock()
		return nil, errors.New("该来源正用于当前全局链路或虚拟机专属节点，请先切换并应用其他节点后再删除")
	}
	store.Sources = append(store.Sources[:idx], store.Sources[idx+1:]...)
	ctx, cancel := context.WithTimeout(a.baseCtx(), 20*time.Second)
	defer cancel()
	reloaded, err := a.syncCoreAfterStoreChangeLocked(ctx, &store, dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()
	if reloaded {
		a.forceResetProxyBridgeEpochs("", "managed proxy source deleted")
	}
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}
