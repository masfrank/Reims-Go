package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"testing"

	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/i18n"
)

type failingStartSvc struct {
	err error
}

func (f failingStartSvc) Start(context.Context, driver.VMRef, io.Writer, io.Writer) (driver.StartResult, error) {
	return driver.StartResult{}, f.err
}

func TestVMActivityGetValidationAndEmptySliceJSON(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}

	for _, badKey := range []string{"", "macos-tahoe", ":macos", "driver:"} {
		_, err := a.GetVMActivity(VMActivityQuery{VMKey: badKey})
		var coded *i18n.CodedError
		if !errors.As(err, &coded) || coded.Code != "E_VM_ACTIVITY_INVALID_KEY" {
			t.Fatalf("badKey %q err = %v, want E_VM_ACTIVITY_INVALID_KEY", badKey, err)
		}
	}

	key := vmKey("macos-tahoe")
	for _, badLimit := range []int{-1, 101, 500} {
		_, err := a.GetVMActivity(VMActivityQuery{VMKey: key, Limit: badLimit})
		var coded *i18n.CodedError
		if !errors.As(err, &coded) || coded.Code != "E_VM_ACTIVITY_INVALID_LIMIT" {
			t.Fatalf("badLimit %d err = %v, want E_VM_ACTIVITY_INVALID_LIMIT", badLimit, err)
		}
	}

	// Valid key with no events returns non-nil empty slice that marshals to [].
	events, err := a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil {
		t.Fatalf("GetVMActivity: %v", err)
	}
	if events == nil || len(events) != 0 {
		t.Fatalf("events = %#v, want non-nil empty slice", events)
	}
	raw, err := json.Marshal(events)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("json.Marshal(events) = %q, %v; want []", string(raw), err)
	}
}

func TestVMActivityRingBufferLimitDefensiveCopiesAndRedaction(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	var emitted []string
	a.activityEmitHook = func(vmKey string) { emitted = append(emitted, vmKey) }

	keyA := vmKey("vm-a")
	keyB := vmKey("vm-b")
	for i := 1; i <= 1050; i++ {
		target := keyA
		if i%5 == 0 {
			target = keyB
		}
		a.recordVMActivity(VMActivityEvent{
			VMKey:    target,
			Level:    "info",
			Category: "lifecycle",
			Code:     fmt.Sprintf("ev_%d", i),
			TitleKey: "vmActivityVMRunning",
			Params:   map[string]string{"seq": strconv.Itoa(i), "secret": "mac 52:54:00:bc:bc:0d"},
			Actions:  []string{"export_diagnostics"},
		})
	}
	if len(emitted) != 1050 {
		t.Fatalf("emitted count = %d, want 1050", len(emitted))
	}

	// Limit 0 defaults to 30, newest-first.
	gotDefault, err := a.GetVMActivity(VMActivityQuery{VMKey: keyA})
	if err != nil {
		t.Fatalf("GetVMActivity default limit: %v", err)
	}
	if len(gotDefault) != 30 {
		t.Fatalf("default limit len = %d, want 30", len(gotDefault))
	}
	if gotDefault[0].Code != "ev_1049" || gotDefault[1].Code != "ev_1048" {
		t.Fatalf("newest-first order broken: got %q, %q", gotDefault[0].Code, gotDefault[1].Code)
	}
	if gotDefault[0].Params["secret"] == "mac 52:54:00:bc:bc:0d" {
		t.Fatalf("expected MAC address to be redacted in Params, got %q", gotDefault[0].Params["secret"])
	}

	// Mutating returned event must not mutate internal store.
	gotDefault[0].Params["seq"] = "mutated"
	gotDefault[0].Actions[0] = "mutated"
	again, err := a.GetVMActivity(VMActivityQuery{VMKey: keyA, Limit: 1})
	if err != nil {
		t.Fatalf("GetVMActivity limit 1: %v", err)
	}
	if again[0].Params["seq"] != "1049" || again[0].Actions[0] != "export_diagnostics" {
		t.Fatalf("defensive copy violated: %+v", again[0])
	}

	// Entries older than the 1024-entry global ring must be evicted.
	if s := a.activityStore(); s.count != vmActivityRingCapacity {
		t.Fatalf("ring count = %d, want %d", s.count, vmActivityRingCapacity)
	}
}

func TestVMActivityPollStateTransitionsBaselineAndClear(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	key := vmKey("macos-tahoe")

	// First poll establishes baseline and emits nothing.
	a.observeVMPollActivity([]driver.VMListItem{
		{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "running"},
	})
	events, err := a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil || len(events) != 0 {
		t.Fatalf("first poll should not emit transitions, got %+v, %v", events, err)
	}

	// Transitions: running -> suspended -> running -> stopped.
	a.observeVMPollActivity([]driver.VMListItem{
		{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "suspended"},
	})
	a.observeVMPollActivity([]driver.VMListItem{
		{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "running"},
	})
	a.observeVMPollActivity([]driver.VMListItem{
		{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "stopped"},
	})

	events, err = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil {
		t.Fatalf("GetVMActivity: %v", err)
	}
	if len(events) != 3 || events[0].Code != "vm_stopped" || events[1].Code != "vm_running" || events[2].Code != "vm_suspended" {
		t.Fatalf("unexpected transition history: %+v", events)
	}

	// Deleting/forgetting the VM clears its history and baseline.
	a.clearVMActivity(key)
	events, err = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil || len(events) != 0 {
		t.Fatalf("expected empty history after clearVMActivity, got %+v, %v", events, err)
	}

	// Recreated same-name VM starting stopped must not emit a bogus vm_stopped.
	a.observeVMPollActivity([]driver.VMListItem{
		{Name: "macos-tahoe", DriverID: driver.BuiltinReimsMacOSDriverID, State: "stopped"},
	})
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 0 {
		t.Fatalf("recreated stopped VM should not emit vm_stopped, got %+v", events)
	}
}

func TestVMActivityGuestToolsEdgeAndDisplayDedup(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	key := vmKey("macos-tahoe")

	// Initial false -> no event; false -> true -> connected; true -> true -> dedup; true -> false -> disconnected.
	srv0 := guesttools.NewServer(nil)
	if _, err := srv0.Start(0); err != nil {
		t.Fatalf("srv0.Start: %v", err)
	}
	defer func() { _ = srv0.Close(context.Background()) }()
	a.mu.Lock()
	a.guestTools = srv0
	a.mu.Unlock()
	a.observeGuestToolsActivityFrom(srv0, key, "macos-tahoe", false)
	a.observeGuestToolsActivityFrom(srv0, key, "macos-tahoe", true)
	a.observeGuestToolsActivityFrom(srv0, key, "macos-tahoe", true)
	a.observeGuestToolsActivityFrom(srv0, key, "macos-tahoe", false)
	a.observeGuestToolsActivityFrom(srv0, key, "macos-tahoe", false)

	events, err := a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil {
		t.Fatalf("GetVMActivity: %v", err)
	}
	if len(events) != 2 || events[0].Code != "guest_tools_disconnected" || events[0].Level != "warn" || events[1].Code != "guest_tools_connected" {
		t.Fatalf("unexpected guest tools events: %+v", events)
	}

	// Display warnings deduplicate per boot and re-enable after boot reset.
	gpuLine := "the rt platform's device: llvmpipe (LLVM 19.0); extensions"
	a.recordVMMonitorQemuActivity(key, "macos-tahoe", "qemu:gpu", "[gpu] ...", gpuLine)
	a.recordVMMonitorQemuActivity(key, "macos-tahoe", "qemu:gpu", "[gpu] ...", gpuLine)
	a.recordVMMonitorQemuActivity(key, "macos-tahoe", "qemu:window", "[window] ...", "windows open through SDL")
	a.recordVMMonitorQemuActivity(key, "macos-tahoe", "qemu:window", "[window] ...", "windows open through SDL")

	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 4 {
		t.Fatalf("expected 4 events (2 gt + 1 gpu + 1 window), got %d: %+v", len(events), events)
	}
	if events[1].Code != "display_warning" || events[1].Level != "warn" || len(events[1].Actions) != 1 || events[1].Actions[0] != "export_diagnostics" {
		t.Fatalf("expected llvmpipe display_warning with export_diagnostics, got %+v", events[1])
	}

	a.resetVMActivityBootWarnings(key)
	a.recordVMMonitorQemuActivity(key, "macos-tahoe", "qemu:reset", "[gpu] reset", "the device was reset")
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 5 || events[0].Code != "display_warning" || events[0].DetailKey != "vmActivityDisplayGpuReset" {
		t.Fatalf("expected qemu:reset warning after boot reset, got %+v", events)
	}

	// Interleaved stopGuestTools + stale server sample: once StopGuestTools closes
	// srv1 and emits disconnect, a late sample from srv1 must not emit a bogus
	// reconnect, even before or after a replacement server srv2 starts.
	srv1 := guesttools.NewServer(nil)
	if _, err := srv1.Start(0); err != nil {
		t.Fatalf("srv1.Start: %v", err)
	}
	a.mu.Lock()
	a.guestTools = srv1
	a.mu.Unlock()
	a.observeGuestToolsActivityFrom(srv1, key, "macos-tahoe", true)
	a.stopGuestTools()
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 7 || events[0].Code != "guest_tools_disconnected" || events[1].Code != "guest_tools_connected" {
		t.Fatalf("expected immediate disconnect when Guest Tools stops, got %+v", events)
	}
	// Stale poll/detail holding srv1 still sees connected=true -> must be rejected.
	a.observeGuestToolsActivityFrom(srv1, key, "macos-tahoe", true)
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 7 || events[0].Code != "guest_tools_disconnected" {
		t.Fatalf("expected stale sample from stopped srv1 to be ignored, got %+v", events)
	}
	// New server starts -> stale srv1 is still rejected, while srv2 records reconnect.
	srv2 := guesttools.NewServer(nil)
	if _, err := srv2.Start(0); err != nil {
		t.Fatalf("srv2.Start: %v", err)
	}
	defer func() { _ = srv2.Close(context.Background()) }()
	a.mu.Lock()
	a.guestTools = srv2
	a.mu.Unlock()
	a.observeGuestToolsActivityFrom(srv1, key, "macos-tahoe", true)
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 7 {
		t.Fatalf("expected stale sample from replaced srv1 to be ignored, got %+v", events)
	}
	a.observeGuestToolsActivityFrom(srv2, key, "macos-tahoe", true)
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 8 || events[0].Code != "guest_tools_connected" {
		t.Fatalf("expected reconnect from active srv2, got %+v", events)
	}
	// Delayed nil-server poll sample after srv2 reconnected must not emit a bogus disconnect.
	a.disconnectAllGuestToolsActivity(map[string]string{key: "macos-tahoe"})
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 8 || events[0].Code != "guest_tools_connected" {
		t.Fatalf("expected stale nil-server disconnect to be ignored while srv2 is active, got %+v", events)
	}
}

func TestVMActivityStartLifecycleAndDataRootReset(t *testing.T) {
	a := &App{
		cfg:            &config.Config{Locale: i18n.EnUS},
		transitions:    make(map[string]string),
		pendingChanges: make(map[string][]PendingChange),
		pollWake:       make(chan struct{}, 1),
	}
	vm := driver.VMInfo{Name: "my-vm", DriverID: driver.BuiltinStambhaDriverID, State: "stopped"}
	key := vm.Ref().Key()

	err := a.startResolvedVMLocked(context.Background(), failingStartSvc{err: errors.New("boom")}, vm)
	if err == nil {
		t.Fatal("expected start error")
	}
	events, err := a.GetVMActivity(VMActivityQuery{VMKey: key})
	if err != nil {
		t.Fatalf("GetVMActivity: %v", err)
	}
	if len(events) != 2 || events[0].Code != "start_failed" || events[0].Level != "error" || events[1].Code != "start_requested" {
		t.Fatalf("unexpected start failure activity: %+v", events)
	}
	if len(events[0].Actions) != 1 || events[0].Actions[0] != "export_diagnostics" {
		t.Fatalf("start_failed missing export_diagnostics action: %+v", events[0])
	}

	a.recordVMSettingsApplied(key, "my-vm", 2)
	a.recordVMNetworkChanged(key, "my-vm", "bridge", "Ethernet")
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 4 || events[0].Code != "network_changed" || events[1].Code != "settings_applied" || events[1].Params["count"] != "2" {
		t.Fatalf("unexpected settings/network activity: %+v", events)
	}

	// Data root cache reset clears store AND state baseline.
	a.resetDataRootCaches()
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 0 {
		t.Fatalf("expected empty activity after resetDataRootCaches, got %+v", events)
	}
	a.observeVMPollActivity([]driver.VMListItem{{Name: "my-vm", DriverID: driver.BuiltinStambhaDriverID, State: "running"}})
	events, _ = a.GetVMActivity(VMActivityQuery{VMKey: key})
	if len(events) != 0 {
		t.Fatalf("expected first poll after data root reset to establish baseline silently, got %+v", events)
	}
}

func TestVMActivityConcurrentSafety(t *testing.T) {
	a := &App{cfg: &config.Config{Locale: i18n.EnUS}}
	key := vmKey("concurrent-vm")
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 100 {
				a.recordVMActivity(VMActivityEvent{
					VMKey:    key,
					Level:    "info",
					Category: "lifecycle",
					Code:     fmt.Sprintf("g%d_%d", id, i),
					TitleKey: "vmActivityVMRunning",
				})
				_, _ = a.GetVMActivity(VMActivityQuery{VMKey: key, Limit: 10})
			}
		}(g)
	}
	wg.Wait()
	events, err := a.GetVMActivity(VMActivityQuery{VMKey: key, Limit: 100})
	if err != nil || len(events) != 100 {
		t.Fatalf("got %d events, err=%v; want 100", len(events), err)
	}
}
