package app

import (
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/i18n"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
)

const (
	vmActivityRingCapacity = 1024
	defaultVMActivityLimit = 30
	maxVMActivityLimit     = 100
)

// VMActivityQuery selects recent per-session activity events for a single VM.
type VMActivityQuery struct {
	VMKey string `json:"vm_key"`
	Limit int    `json:"limit"`
}

// VMActivityEvent is one structured timeline entry for a VM.
type VMActivityEvent struct {
	ID        string            `json:"id"`
	VMKey     string            `json:"vm_key"`
	AtMs      int64             `json:"at_ms"`
	Level     string            `json:"level"`
	Category  string            `json:"category"`
	Code      string            `json:"code"`
	TitleKey  string            `json:"title_key"`
	DetailKey string            `json:"detail_key,omitempty"`
	Params    map[string]string `json:"params,omitempty"`
	Actions   []string          `json:"actions,omitempty"`
}

type vmActivityStore struct {
	mu    sync.Mutex
	buf   [vmActivityRingCapacity]VMActivityEvent
	head  int
	count int
	seq   uint64

	stateBaselineReady    bool
	vmStates              map[string]string
	vmGuestToolsConnected map[string]bool
	vmBootWarnings        map[string]map[string]bool
}

func newVMActivityStore() *vmActivityStore {
	return &vmActivityStore{
		vmStates:              make(map[string]string),
		vmGuestToolsConnected: make(map[string]bool),
		vmBootWarnings:        make(map[string]map[string]bool),
	}
}

func cloneVMActivityEvent(ev VMActivityEvent) VMActivityEvent {
	out := ev
	if len(ev.Params) > 0 {
		out.Params = make(map[string]string, len(ev.Params))
		maps.Copy(out.Params, ev.Params)
	} else {
		out.Params = nil
	}
	if len(ev.Actions) > 0 {
		out.Actions = append([]string(nil), ev.Actions...)
	} else {
		out.Actions = nil
	}
	return out
}

func sanitizeVMActivityParams(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = host.RedactText(v)
	}
	return out
}

func (s *vmActivityStore) appendLocked(ev VMActivityEvent) (VMActivityEvent, bool) {
	ref, ok := driver.ParseVMRef(ev.VMKey)
	if !ok {
		return VMActivityEvent{}, false
	}
	s.seq++
	stored := VMActivityEvent{
		ID:        strconv.FormatUint(s.seq, 10),
		VMKey:     ref.Key(),
		AtMs:      ev.AtMs,
		Level:     ev.Level,
		Category:  ev.Category,
		Code:      ev.Code,
		TitleKey:  ev.TitleKey,
		DetailKey: ev.DetailKey,
		Params:    sanitizeVMActivityParams(ev.Params),
		Actions:   append([]string(nil), ev.Actions...),
	}
	if stored.AtMs == 0 {
		stored.AtMs = time.Now().UnixMilli()
	}
	if len(stored.Actions) == 0 {
		stored.Actions = nil
	}
	s.buf[s.head] = stored
	s.head = (s.head + 1) % vmActivityRingCapacity
	if s.count < vmActivityRingCapacity {
		s.count++
	}
	return cloneVMActivityEvent(stored), true
}

func (s *vmActivityStore) Record(ev VMActivityEvent) (VMActivityEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendLocked(ev)
}

func (s *vmActivityStore) Query(vmKey string, limit int) []VMActivityEvent {
	ref, ok := driver.ParseVMRef(vmKey)
	if !ok || limit <= 0 {
		return []VMActivityEvent{}
	}
	canonical := ref.Key()

	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]VMActivityEvent, 0, min(limit, s.count))
	for i := 0; i < s.count && len(out) < limit; i++ {
		idx := (s.head - 1 - i + vmActivityRingCapacity) % vmActivityRingCapacity
		if s.buf[idx].VMKey == canonical {
			out = append(out, cloneVMActivityEvent(s.buf[idx]))
		}
	}
	return out
}

func (s *vmActivityStore) ObserveVMStates(vms []driver.VMListItem) []VMActivityEvent {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.stateBaselineReady {
		for _, vm := range vms {
			key := vmKeyForDriver(vm.DriverID, vm.Name)
			s.vmStates[key] = vm.State
		}
		s.stateBaselineReady = true
		return nil
	}

	var emitted []VMActivityEvent
	for _, vm := range vms {
		key := vmKeyForDriver(vm.DriverID, vm.Name)
		prev, known := s.vmStates[key]
		s.vmStates[key] = vm.State
		if !known {
			if vm.State != "running" && vm.State != "suspended" {
				continue
			}
		} else if prev == vm.State {
			continue
		}
		ev, ok := vmStateTransitionEvent(key, vm.Name, vm.State)
		if !ok {
			continue
		}
		if rec, ok := s.appendLocked(ev); ok {
			emitted = append(emitted, rec)
		}
	}
	return emitted
}

func vmStateTransitionEvent(vmKey, name, state string) (VMActivityEvent, bool) {
	switch state {
	case "running":
		return VMActivityEvent{
			VMKey:    vmKey,
			Level:    "info",
			Category: "lifecycle",
			Code:     "vm_running",
			TitleKey: "vmActivityVMRunning",
			Params:   map[string]string{"name": name},
		}, true
	case "stopped":
		return VMActivityEvent{
			VMKey:    vmKey,
			Level:    "info",
			Category: "lifecycle",
			Code:     "vm_stopped",
			TitleKey: "vmActivityVMStopped",
			Params:   map[string]string{"name": name},
		}, true
	case "suspended":
		return VMActivityEvent{
			VMKey:    vmKey,
			Level:    "info",
			Category: "lifecycle",
			Code:     "vm_suspended",
			TitleKey: "vmActivityVMSuspended",
			Params:   map[string]string{"name": name},
		}, true
	default:
		return VMActivityEvent{}, false
	}
}

func (s *vmActivityStore) ObserveGuestTools(vmKey, name string, connected bool, allow func() bool) (VMActivityEvent, bool) {
	ref, ok := driver.ParseVMRef(vmKey)
	if !ok {
		return VMActivityEvent{}, false
	}
	canonical := ref.Key()

	s.mu.Lock()
	defer s.mu.Unlock()
	if allow != nil && !allow() {
		return VMActivityEvent{}, false
	}

	prev, known := s.vmGuestToolsConnected[canonical]
	if !known {
		s.vmGuestToolsConnected[canonical] = connected
		if !connected {
			return VMActivityEvent{}, false
		}
		return s.appendLocked(VMActivityEvent{
			VMKey:    canonical,
			Level:    "info",
			Category: "guest_tools",
			Code:     "guest_tools_connected",
			TitleKey: "vmActivityGuestToolsConnected",
			Params:   map[string]string{"name": name},
		})
	}
	if prev == connected {
		return VMActivityEvent{}, false
	}
	s.vmGuestToolsConnected[canonical] = connected
	if connected {
		return s.appendLocked(VMActivityEvent{
			VMKey:    canonical,
			Level:    "info",
			Category: "guest_tools",
			Code:     "guest_tools_connected",
			TitleKey: "vmActivityGuestToolsConnected",
			Params:   map[string]string{"name": name},
		})
	}
	return s.appendLocked(VMActivityEvent{
		VMKey:    canonical,
		Level:    "warn",
		Category: "guest_tools",
		Code:     "guest_tools_disconnected",
		TitleKey: "vmActivityGuestToolsDisconnected",
		Params:   map[string]string{"name": name},
	})
}

func (s *vmActivityStore) DisconnectAllGuestTools(names map[string]string, allow func() bool) []VMActivityEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if allow != nil && !allow() {
		return nil
	}

	var emitted []VMActivityEvent
	for key, wasConnected := range s.vmGuestToolsConnected {
		if wasConnected {
			name := names[key]
			if name == "" {
				if ref, ok := driver.ParseVMRef(key); ok {
					name = ref.Name
				} else {
					name = key
				}
			}
			if ev, ok := s.appendLocked(VMActivityEvent{
				VMKey:    key,
				Level:    "warn",
				Category: "guest_tools",
				Code:     "guest_tools_disconnected",
				TitleKey: "vmActivityGuestToolsDisconnected",
				Params:   map[string]string{"name": name},
			}); ok {
				emitted = append(emitted, ev)
			}
		}
		delete(s.vmGuestToolsConnected, key)
	}
	return emitted
}

func (s *vmActivityStore) RecordBootDedup(vmKey, dedupKey string, ev VMActivityEvent) (VMActivityEvent, bool) {
	ref, ok := driver.ParseVMRef(vmKey)
	if !ok || dedupKey == "" {
		return VMActivityEvent{}, false
	}
	canonical := ref.Key()

	s.mu.Lock()
	defer s.mu.Unlock()

	seen := s.vmBootWarnings[canonical]
	if seen == nil {
		seen = make(map[string]bool)
		s.vmBootWarnings[canonical] = seen
	}
	if seen[dedupKey] {
		return VMActivityEvent{}, false
	}
	seen[dedupKey] = true
	ev.VMKey = canonical
	return s.appendLocked(ev)
}

func (s *vmActivityStore) ResetBootWarnings(vmKey string) {
	ref, ok := driver.ParseVMRef(vmKey)
	if !ok {
		return
	}
	s.mu.Lock()
	delete(s.vmBootWarnings, ref.Key())
	s.mu.Unlock()
}

func (s *vmActivityStore) ClearVM(vmKey string) {
	ref, ok := driver.ParseVMRef(vmKey)
	if !ok {
		return
	}
	canonical := ref.Key()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.count > 0 {
		start := (s.head - s.count + vmActivityRingCapacity) % vmActivityRingCapacity
		kept := make([]VMActivityEvent, 0, s.count)
		for i := 0; i < s.count; i++ {
			ev := s.buf[(start+i)%vmActivityRingCapacity]
			if ev.VMKey != canonical {
				kept = append(kept, ev)
			}
		}
		clear(s.buf[:])
		for i, ev := range kept {
			s.buf[i] = ev
		}
		s.count = len(kept)
		s.head = len(kept) % vmActivityRingCapacity
	}
	delete(s.vmStates, canonical)
	delete(s.vmGuestToolsConnected, canonical)
	delete(s.vmBootWarnings, canonical)
}

func (s *vmActivityStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	clear(s.buf[:])
	s.head = 0
	s.count = 0
	s.stateBaselineReady = false
	clear(s.vmStates)
	clear(s.vmGuestToolsConnected)
	clear(s.vmBootWarnings)
}

func (a *App) activityStore() *vmActivityStore {
	a.activityMu.Lock()
	defer a.activityMu.Unlock()
	if a.activity == nil {
		a.activity = newVMActivityStore()
	}
	return a.activity
}

func (a *App) safeLocale() i18n.Locale {
	a.mu.Lock()
	var raw i18n.Locale
	if a.cfg != nil {
		raw = a.cfg.Locale
	}
	a.mu.Unlock()
	return i18n.EffectiveLocale(raw)
}

func (a *App) emitVMActivity(vmKey string) {
	a.emit("reims:vm-activity", map[string]string{"vm_key": vmKey})
	if a.activityEmitHook != nil {
		a.activityEmitHook(vmKey)
	}
}

func (a *App) recordVMActivity(ev VMActivityEvent) {
	if rec, ok := a.activityStore().Record(ev); ok {
		a.emitVMActivity(rec.VMKey)
	}
}

func (a *App) resetVMActivityBootWarnings(vmKey string) {
	a.activityStore().ResetBootWarnings(vmKey)
}

func (a *App) clearVMActivity(vmKey string) {
	a.activityStore().ClearVM(vmKey)
}

func (a *App) resetVMActivity() {
	a.activityStore().Reset()
}

// GetVMActivity returns recent structured per-session activity events for a VM
// in newest-first order. Purely in-memory and read-only.
func (a *App) GetVMActivity(query VMActivityQuery) ([]VMActivityEvent, error) {
	loc := a.safeLocale()
	ref, ok := driver.ParseVMRef(query.VMKey)
	if !ok {
		return nil, i18n.NewCodedError(
			loc,
			"E_VM_ACTIVITY_INVALID_KEY",
			"err.vm_activity.invalid_key",
			i18n.Vars{"vm_key": query.VMKey},
			nil,
		)
	}
	limit := query.Limit
	if limit == 0 {
		limit = defaultVMActivityLimit
	}
	if limit < 0 || limit > maxVMActivityLimit {
		return nil, i18n.NewCodedError(
			loc,
			"E_VM_ACTIVITY_INVALID_LIMIT",
			"err.vm_activity.invalid_limit",
			i18n.Vars{"limit": query.Limit},
			nil,
		)
	}
	return a.activityStore().Query(ref.Key(), limit), nil
}

func (a *App) disconnectAllGuestToolsActivity(names map[string]string) {
	for _, ev := range a.activityStore().DisconnectAllGuestTools(names, func() bool {
		return a.activeGuestToolsServer() == nil
	}) {
		a.emitVMActivity(ev.VMKey)
	}
}

func (a *App) observeVMPollActivity(vms []driver.VMListItem) {
	for _, ev := range a.activityStore().ObserveVMStates(vms) {
		a.emitVMActivity(ev.VMKey)
	}
	srv := a.activeGuestToolsServer()
	if srv == nil {
		names := make(map[string]string, len(vms))
		for _, vm := range vms {
			names[vmKeyForDriver(vm.DriverID, vm.Name)] = vm.Name
		}
		a.disconnectAllGuestToolsActivity(names)
		return
	}
	for _, vm := range vms {
		if !driver.SupportsCapability(vm.Capabilities, driver.CapGuestTools) {
			continue
		}
		key := vmKeyForDriver(vm.DriverID, vm.Name)
		connected := srv.Status(key, 15*time.Second).Connected
		a.observeGuestToolsActivityFrom(srv, key, vm.Name, connected)
	}
}

func (a *App) activeGuestToolsServer() *guesttools.Server {
	a.mu.Lock()
	mgr := a.pluginMgr
	srv := a.guestTools
	a.mu.Unlock()
	if mgr != nil {
		raw, _ := mgr.Registry().LookupService(builtin.ServiceGuestToolsTransport)
		if pluginSrv, ok := raw.(*guesttools.Server); ok && pluginSrv != nil && pluginSrv.Port() > 0 {
			return pluginSrv
		}
		return nil
	}
	return srv
}

func (a *App) isActiveGuestToolsServer(srv *guesttools.Server) bool {
	if srv == nil || srv.Port() <= 0 {
		return false
	}
	return a.activeGuestToolsServer() == srv
}

func (a *App) observeGuestToolsActivityFrom(srv *guesttools.Server, vmKey, name string, connected bool) {
	if srv == nil {
		return
	}
	if rec, ok := a.activityStore().ObserveGuestTools(vmKey, name, connected, func() bool {
		return a.isActiveGuestToolsServer(srv)
	}); ok {
		a.emitVMActivity(rec.VMKey)
	}
}

func (a *App) recordVMSettingsApplied(vmKey, name string, pendingCount int) {
	ev := VMActivityEvent{
		VMKey:    vmKey,
		Level:    "info",
		Category: "config",
		Code:     "settings_applied",
		TitleKey: "vmActivitySettingsApplied",
		Params:   map[string]string{"name": name},
	}
	if pendingCount > 0 {
		ev.DetailKey = "vmActivitySettingsAppliedPending"
		ev.Params["count"] = strconv.Itoa(pendingCount)
	}
	a.recordVMActivity(ev)
}

func (a *App) recordVMNetworkChanged(vmKey, name, mode, uplinkName string) {
	params := map[string]string{
		"name": name,
		"mode": mode,
	}
	detailKey := ""
	if trimmed := strings.TrimSpace(uplinkName); trimmed != "" {
		params["uplink"] = trimmed
		detailKey = "vmActivityNetworkChangedUplink"
	}
	a.recordVMActivity(VMActivityEvent{
		VMKey:     vmKey,
		Level:     "info",
		Category:  "network",
		Code:      "network_changed",
		TitleKey:  "vmActivityNetworkChanged",
		DetailKey: detailKey,
		Params:    params,
	})
}

func (a *App) recordVMMonitorQemuActivity(vmKey, name, milestoneKey, msg, rawLine string) {
	var (
		dedupKey string
		ev       VMActivityEvent
	)
	switch milestoneKey {
	case "qemu:gpu":
		device := extractQemuGPUDevice(rawLine)
		dedupKey = "qemu:gpu"
		if device != "" && host.ClassifyGPU(device) == host.GPUVirtual {
			ev = VMActivityEvent{
				Level:     "warn",
				Category:  "display",
				Code:      "display_warning",
				TitleKey:  "vmActivityDisplayWarning",
				DetailKey: "vmActivityDisplayGpuFallback",
				Params:    map[string]string{"name": name, "device": device, "kind": "qemu:gpu"},
				Actions:   []string{"export_diagnostics"},
			}
		} else {
			ev = VMActivityEvent{
				Level:    "info",
				Category: "display",
				Code:     "display_gpu_ready",
				TitleKey: "vmActivityDisplayGpuReady",
				Params:   map[string]string{"name": name, "device": device, "kind": "qemu:gpu"},
			}
		}
	case "qemu:window":
		dedupKey = "qemu:window"
		ev = VMActivityEvent{
			Level:    "info",
			Category: "display",
			Code:     "display_window_opened",
			TitleKey: "vmActivityDisplayWindowOpened",
			Params:   map[string]string{"name": name, "kind": "qemu:window"},
		}
	case "qemu:reset":
		dedupKey = "qemu:reset"
		ev = VMActivityEvent{
			Level:     "warn",
			Category:  "display",
			Code:      "display_warning",
			TitleKey:  "vmActivityDisplayWarning",
			DetailKey: "vmActivityDisplayGpuReset",
			Params:    map[string]string{"name": name, "kind": "qemu:reset"},
			Actions:   []string{"export_diagnostics"},
		}
	case "qemu:ring-full":
		dedupKey = "qemu:ring-full"
		ev = VMActivityEvent{
			Level:     "warn",
			Category:  "display",
			Code:      "display_warning",
			TitleKey:  "vmActivityDisplayWarning",
			DetailKey: "vmActivityDisplayRingFull",
			Params:    map[string]string{"name": name, "kind": "qemu:ring-full"},
			Actions:   []string{"export_diagnostics"},
		}
	default:
		if !strings.HasPrefix(msg, "[QEMU] ") || !isQemuDisplayWarningLine(rawLine) {
			return
		}
		dedupKey = "qemu:display-error"
		ev = VMActivityEvent{
			Level:     "warn",
			Category:  "display",
			Code:      "display_warning",
			TitleKey:  "vmActivityDisplayWarning",
			DetailKey: "vmActivityDisplayWarningDetail",
			Params:    map[string]string{"name": name, "detail": rawLine, "kind": "qemu:display-error"},
			Actions:   []string{"export_diagnostics"},
		}
	}
	if rec, ok := a.activityStore().RecordBootDedup(vmKey, dedupKey, ev); ok {
		a.emitVMActivity(rec.VMKey)
	}
}

func extractQemuGPUDevice(line string) string {
	const marker = "the rt platform's device: "
	idx := strings.Index(line, marker)
	if idx < 0 {
		return ""
	}
	rest := line[idx+len(marker):]
	if semi := strings.IndexByte(rest, ';'); semi >= 0 {
		rest = rest[:semi]
	}
	return strings.TrimSpace(rest)
}

func isQemuDisplayWarningLine(line string) bool {
	low := strings.ToLower(line)
	for _, token := range []string{"vulkan", "vgpu", "sdl", "window", "device lost", "swapchain", "display"} {
		if strings.Contains(low, token) {
			return true
		}
	}
	return false
}
