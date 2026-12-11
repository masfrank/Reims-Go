package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Nwflower/reims-go/internal/managedproxy"
)

// ApplyManagedProxyRoute validates, saves, activates, and starts Mihomo on req.
func (a *App) ApplyManagedProxyRoute(req managedproxy.ApplyRouteRequest) (map[string]any, error) {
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
	hops := req.Hops
	if len(hops) == 0 && len(req.NodeIDs) > 0 {
		for _, id := range req.NodeIDs {
			hops = append(hops, managedproxy.RouteHop{NodeID: id})
		}
	}
	if len(hops) == 0 {
		a.managedProxyMu.Unlock()
		return nil, errors.New("请至少选择一个最终出口节点")
	}
	if err := store.SetRouteHops(hops); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	if req.AutoPort != nil {
		store.AutoPort = *req.AutoPort
	}
	if req.Port != 0 {
		if req.Port < 1024 || req.Port > 65535 {
			a.managedProxyMu.Unlock()
			return nil, errors.New("代理端口应为 1024–65535")
		}
		store.Port = req.Port
		if req.AutoPort == nil {
			store.AutoPort = false
		}
	}
	if req.BindPhysicalInterface != nil {
		store.BindPhysicalInterface = *req.BindPhysicalInterface
	}
	store.Active = true

	ctx, cancel := context.WithTimeout(a.baseCtx(), 25*time.Second)
	defer cancel()
	if err := a.reloadCoreWithStoreLocked(ctx, &store, dataRoot); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()

	a.forceResetProxyBridgeEpochs("", "managed proxy route applied")
	a.onProxySettingsChanged("")
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}

// SetVMManagedProxyRoute sets or clears a dedicated route for one VM.
func (a *App) SetVMManagedProxyRoute(vmName string, req managedproxy.VMRouteRequest) (map[string]any, error) {
	vmName = strings.TrimSpace(vmName)
	if vmName == "" {
		return nil, errors.New("虚拟机名称不能为空")
	}
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	if req.Clear {
		store.ClearVMRoute(vmName)
	} else {
		hops := req.Hops
		if len(hops) == 0 && len(req.NodeIDs) > 0 {
			for _, id := range req.NodeIDs {
				hops = append(hops, managedproxy.RouteHop{NodeID: id})
			}
		}
		if len(hops) == 0 && strings.TrimSpace(req.NodeID) != "" {
			hops = []managedproxy.RouteHop{{NodeID: strings.TrimSpace(req.NodeID)}}
		}
		if err := store.SetVMRouteHops(vmName, hops); err != nil {
			a.managedProxyMu.Unlock()
			return nil, err
		}
		if _, err := managedproxy.CorePath(dataRoot); err != nil {
			a.managedProxyMu.Unlock()
			return nil, err
		}
	}
	if store.Active {
		ctx, cancel := context.WithTimeout(a.baseCtx(), 25*time.Second)
		defer cancel()
		if err := a.reloadCoreWithStoreLocked(ctx, &store, dataRoot); err != nil {
			a.managedProxyMu.Unlock()
			return nil, err
		}
	} else if err := store.Save(dataRoot); err != nil {
		a.managedProxyMu.Unlock()
		return nil, err
	}
	status := a.buildManagedProxyStatusLocked(store, dataRoot)
	a.managedProxyMu.Unlock()

	a.forceResetProxyBridgeEpochs(vmName, "vm managed proxy route updated")
	a.onProxySettingsChanged(vmName)
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}

// StopManagedProxyCore stops Mihomo immediately and optionally deactivates built-in routing.
func (a *App) StopManagedProxyCore(deactivate bool) (map[string]any, error) {
	a.managedProxyMu.Lock()
	dataRoot := a.managedProxyDataRoot()
	mgr := a.ensureManagedProxyLocked(dataRoot)
	err := mgr.Stop()
	if !deactivate {
		a.managedProxyManuallyStopped = true
	} else {
		a.managedProxyManuallyStopped = false
	}
	store, loadErr := managedproxy.Load(dataRoot)
	var saveErr error
	if loadErr == nil && deactivate {
		store.Active = false
		saveErr = store.Save(dataRoot)
	}
	var status map[string]any
	if loadErr == nil {
		status = a.buildManagedProxyStatusLocked(store, dataRoot)
	}
	a.managedProxyMu.Unlock()

	if err != nil {
		return nil, err
	}
	if saveErr != nil {
		return nil, saveErr
	}
	if deactivate {
		a.onProxySettingsChanged("")
	} else {
		a.onManagedProxyStopped("managed_proxy_stopped")
	}
	a.emit("reims:proxy-updated", true)
	return map[string]any{"status": status}, nil
}

// ProbeManagedProxyDelay runs concurrent latency tests via Mihomo's controller API.
func (a *App) ProbeManagedProxyDelay(nodeIDs []string) (map[string]any, error) {
	mgr, dataRoot := a.managedProxyManager()
	store, err := managedproxy.Load(dataRoot)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(a.baseCtx(), 30*time.Second)
	defer cancel()
	results, best, err := mgr.ProbeBatchDelay(ctx, store, nodeIDs)
	if err != nil {
		return nil, err
	}
	return map[string]any{"results": results, "best": best}, nil
}

// GetManagedProxyRuntimeDetails returns live connections, sanitized logs, and core version.
func (a *App) GetManagedProxyRuntimeDetails() (map[string]any, error) {
	mgr, _ := a.managedProxyManager()
	ctx, cancel := context.WithTimeout(a.baseCtx(), 3*time.Second)
	defer cancel()
	snap, _ := mgr.Connections(ctx)
	return map[string]any{
		"running":         mgr.IsRunning(),
		"version":         mgr.Version(ctx),
		"bound_interface": mgr.BoundInterface(),
		"last_error":      mgr.LastError(),
		"logs":            mgr.Logs(),
		"connections":     snap,
	}, nil
}
