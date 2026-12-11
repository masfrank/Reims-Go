package app

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/managedproxy"
	"github.com/Nwflower/reims-go/internal/netproxy"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	"github.com/Nwflower/reims-go/internal/proxybridge"
)

type pendingProxyRefresh struct {
	token     string
	sourceID  string
	sourceURL string
	updated   time.Time
	revision  string
	data      []byte
	usage     string
}

type managedProxyEndpoint struct {
	ProxyType string
	ProxyHost string
	ProxyPort int
	Username  string
	Password  string
}

func (a *App) managedProxyDataRoot() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg != nil && strings.TrimSpace(a.cfg.DataRoot) != "" {
		return a.cfg.DataRoot
	}
	return ""
}

func (a *App) managedProxyManager() (*managedproxy.Manager, string) {
	dataRoot := a.managedProxyDataRoot()
	a.managedProxyMu.Lock()
	defer a.managedProxyMu.Unlock()
	if a.managedProxy == nil || a.managedProxyRoot != dataRoot {
		if a.managedProxy != nil {
			_ = a.managedProxy.Stop()
		}
		mgr := managedproxy.NewManager(dataRoot)
		mgr.SetOnUnexpectedExit(func(error) {
			a.onManagedProxyStopped("managed_proxy_exited")
			a.emit("reims:proxy-updated", true)
		})
		a.managedProxy = mgr
		a.managedProxyRoot = dataRoot
	}
	return a.managedProxy, dataRoot
}

func (a *App) managedProxyKey() []byte {
	a.managedProxyMu.Lock()
	defer a.managedProxyMu.Unlock()
	if len(a.managedProxySessionKey) == 0 {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			panic(err)
		}
		a.managedProxySessionKey = key
	}
	return append([]byte(nil), a.managedProxySessionKey...)
}

func (a *App) guestDNSForManagedProxy(mgr *plugin.Manager) []string {
	if mgr != nil {
		settings := mgr.GetSettings(builtin.IDProxyBridge, "", false)
		if u := strings.TrimSpace(settingString(settings, "doh_url", "")); u != "" {
			return []string{u}
		}
	}
	return []string{proxybridge.DefaultDoHURL}
}

func (a *App) resolveManagedProxyEndpoint(ctx context.Context, pluginMgr *plugin.Manager, vmName string, allowAutoStart bool) (managedProxyEndpoint, bool, error) {
	a.managedProxyMu.Lock()
	defer a.managedProxyMu.Unlock()
	return a.resolveManagedProxyEndpointLocked(ctx, pluginMgr, vmName, allowAutoStart)
}

func (a *App) resolveManagedProxyEndpointLocked(ctx context.Context, pluginMgr *plugin.Manager, vmName string, allowAutoStart bool) (managedProxyEndpoint, bool, error) {
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		return managedProxyEndpoint{}, true, err
	}
	hasVM := store.HasVMRoute(vmName)
	if !store.Active && !hasVM {
		return managedProxyEndpoint{}, false, nil
	}
	if a.managedProxyManuallyStopped {
		return managedProxyEndpoint{}, true, errors.New("内置 Mihomo 代理核心已手动停止；请在「内置代理」页面点击重启")
	}
	if _, err := managedproxy.CorePath(dataRoot); err != nil {
		return managedProxyEndpoint{}, true, err
	}
	if hasVM {
		if _, _, err := store.ResolveVMRoute(vmName); err != nil {
			return managedProxyEndpoint{}, true, err
		}
	} else {
		if _, err := store.ResolveRoute(); err != nil {
			return managedProxyEndpoint{}, true, err
		}
	}

	mgr := a.ensureManagedProxyLocked(dataRoot)
	if ctx == nil {
		ctx = context.Background()
	}
	running, _ := mgr.Running(ctx, store)
	if !running && allowAutoStart {
		store.GuestDNS = a.guestDNSForManagedProxy(pluginMgr)
		store.BootstrapDNS = managedproxy.BootstrapDNSURLs()
		prevPort := store.Port
		if err := mgr.Start(ctx, &store); err != nil {
			return managedProxyEndpoint{}, true, err
		}
		if store.Port != prevPort {
			if err := store.Save(dataRoot); err != nil {
				return managedProxyEndpoint{}, true, err
			}
		}
	}

	user, pass := store.VMCredentials(vmName)
	return managedProxyEndpoint{
		ProxyType: "socks5",
		ProxyHost: "127.0.0.1",
		ProxyPort: store.Port,
		Username:  user,
		Password:  pass,
	}, true, nil
}

func (a *App) ensureManagedProxyLocked(dataRoot string) *managedproxy.Manager {
	if a.managedProxy == nil || a.managedProxyRoot != dataRoot {
		if a.managedProxy != nil {
			_ = a.managedProxy.Stop()
		}
		mgr := managedproxy.NewManager(dataRoot)
		mgr.SetOnUnexpectedExit(func(error) {
			a.onManagedProxyStopped("managed_proxy_exited")
			a.emit("reims:proxy-updated", true)
		})
		a.managedProxy = mgr
		a.managedProxyRoot = dataRoot
	}
	return a.managedProxy
}

func (a *App) stopManagedProxyOnShutdown() {
	a.managedProxyMu.Lock()
	mgr := a.managedProxy
	a.managedProxyMu.Unlock()
	if mgr != nil {
		_ = mgr.Stop()
	}
}

func (a *App) resetManagedProxyOnDataRootChange() {
	a.managedProxyMu.Lock()
	mgr := a.managedProxy
	a.managedProxy = nil
	a.managedProxyRoot = ""
	a.managedProxyManuallyStopped = false
	a.pendingProxyRefresh = nil
	a.managedProxyMu.Unlock()
	if mgr != nil {
		_ = mgr.Stop()
	}
	a.emit("reims:proxy-updated", true)
}

func (a *App) autoStartManagedProxy(ctx context.Context) {
	a.managedProxyMu.Lock()
	if a.managedProxyManuallyStopped {
		a.managedProxyMu.Unlock()
		return
	}
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil || (!store.Active && len(store.VMRoutes) == 0) {
		a.managedProxyMu.Unlock()
		return
	}
	if _, err := managedproxy.CorePath(dataRoot); err != nil {
		a.managedProxyMu.Unlock()
		return
	}
	startCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err = a.reloadCoreWithStoreLocked(startCtx, &store, dataRoot)
	a.managedProxyMu.Unlock()
	if err != nil {
		a.emitLog("proxy", "auto-start managed proxy failed: "+err.Error())
		return
	}
	a.onProxySettingsChanged("")
	a.emit("reims:proxy-updated", true)
}

func (a *App) runManagedProxyLoops(ctx context.Context) {
	a.autoStartManagedProxy(ctx)
	healthTicker := time.NewTicker(5 * time.Second)
	refreshTicker := time.NewTicker(10 * time.Minute)
	defer healthTicker.Stop()
	defer refreshTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-healthTicker.C:
			a.checkManagedProxyHealth(ctx)
		case <-refreshTicker.C:
			a.refreshDueManagedProxySources(ctx)
		}
	}
}

func (a *App) checkManagedProxyHealth(ctx context.Context) {
	a.proxyMu.Lock()
	hasActiveVMs := false
	for key, b := range a.proxyBridges {
		if b != nil && a.managedProxyVMs[key] {
			hasActiveVMs = true
			break
		}
	}
	a.proxyMu.Unlock()
	if !hasActiveVMs {
		return
	}

	if !a.managedProxyMu.TryLock() {
		return
	}
	dataRoot := a.managedProxyDataRoot()
	mgr := a.ensureManagedProxyLocked(dataRoot)
	store, err := managedproxy.Load(dataRoot)
	if err != nil || (!store.Active && len(store.VMRoutes) == 0) {
		a.managedProxyMu.Unlock()
		return
	}
	ok, _ := mgr.Running(ctx, store)
	a.managedProxyMu.Unlock()
	if !ok {
		a.onManagedProxyStopped("managed_proxy_unready")
		a.emit("reims:proxy-updated", true)
	}
}

func (a *App) refreshDueManagedProxySources(ctx context.Context) {
	mgr, dataRoot := a.managedProxyManager()
	store, err := managedproxy.Load(dataRoot)
	if err != nil || (!store.Active && len(store.VMRoutes) == 0) {
		return
	}
	if ok, _ := mgr.Running(ctx, store); !ok {
		return
	}
	for _, src := range store.Sources {
		if src.URL == "" || src.Interval <= 0 {
			continue
		}
		if time.Since(src.Updated) < time.Duration(src.Interval)*time.Hour || time.Since(src.Attempted) <= 15*time.Minute {
			continue
		}
		// Scheduled auto-refresh always routes through the active built-in proxy.
		if _, err := a.RefreshManagedProxySource(src.ID, false, "", ""); err != nil {
			a.emitLog("proxy", "scheduled subscription refresh failed ("+src.Name+"): "+err.Error())
		}
		return
	}
}

// DownloadManagedProxyCore starts an asynchronous verified download of the
// pinned Mihomo core binary and returns the background task ID.
func (a *App) DownloadManagedProxyCore() (string, error) {
	for _, existing := range tasks.list() {
		if existing.Kind == "proxy-core" && existing.Status == TaskRunning {
			return existing.ID, nil
		}
	}
	_, dataRoot := a.managedProxyManager()
	if dataRoot == "" {
		return "", errors.New("请先选择数据目录")
	}

	taskCtx, cancel := context.WithCancel(a.baseCtx())
	taskID := tasks.start("proxy-core", "mihomo "+managedproxy.CoreVersion, "", cancel)
	tasks.update(taskID, host.Update{Kind: host.KindStep, Message: "downloading mihomo " + managedproxy.CoreVersion})

	go func() {
		a.managedProxyMu.Lock()
		_ = a.ensureManagedProxyLocked(dataRoot).Stop()
		a.managedProxyMu.Unlock()

		client := netproxy.NewClient()
		defer client.CloseIdleConnections()
		meta, err := managedproxy.DownloadCore(taskCtx, dataRoot, client, func(done, total int64) {
			pct := float64(-1)
			if total > 0 {
				pct = float64(done) * 100 / float64(total)
			}
			tasks.update(taskID, host.Update{
				Kind:    host.KindProgress,
				Done:    done,
				Total:   total,
				Percent: pct,
			})
		})
		if err != nil {
			tasks.finish(taskID, "", err)
			a.emit("reims:proxy-updated", true)
			return
		}
		tasks.finish(taskID, meta.DetectedVersion, nil)
		a.emit("reims:proxy-updated", true)
	}()

	return taskID, nil
}

func (a *App) buildSubscriptionHTTPClient(store managedproxy.Store, hostDownload bool) (*http.Client, error) {
	if hostDownload {
		return managedproxy.BootstrapClientWith(store.NodeResolvers()), nil
	}
	mgr, _ := a.managedProxyManager()
	if !store.Active {
		return nil, errors.New("还没有已应用的内置代理，无法经代理下载订阅；首次导入请勾选“通过主机网络下载这份订阅”，或粘贴配置内容")
	}
	ctx, cancel := context.WithTimeout(a.baseCtx(), 3*time.Second)
	defer cancel()
	if ok, _ := mgr.Running(ctx, store); !ok {
		return nil, errors.New("内置代理尚未运行，请先应用代理节点，或勾选“通过主机网络下载这份订阅”")
	}
	return managedproxy.ProxyFetchClient(store.Endpoint())
}
