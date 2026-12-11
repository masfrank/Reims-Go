package app

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/networkmsg"
	"github.com/Nwflower/reims-go/internal/quarantine"
)

// QuarantineView summarizes transfer metadata scrubbing status and reversible quarantine batches.
type QuarantineView struct {
	VMName               string                       `json:"vm_name"`
	GuestConnected       bool                         `json:"guest_connected"`
	GuestAgentVersion    int                          `json:"guest_agent_version"`
	RequiredAgentVersion int                          `json:"required_agent_version"`
	ScrubMetadataEnabled bool                         `json:"scrub_metadata_enabled"`
	Categories           []quarantine.CategorySpec    `json:"categories"`
	Batches              []quarantine.QuarantineBatch `json:"batches"`
}

// GetVMQuarantineLedger returns the VM's recoverable quarantine batches and category metadata.
func (a *App) GetVMQuarantineLedger(name string) (view QuarantineView, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return view, networkmsg.Error("vm_name_missing", nil)
	}
	vm, err := a.resolveVMInfo("", name)
	if err != nil {
		return view, err
	}
	return a.collectQuarantineView(vm)
}

func (a *App) lockQuarantineVM(name string) func() {
	key := normalizeVMMapKey(name)
	a.quarantineOpMu.Lock()
	if a.quarantineOpLocks == nil {
		a.quarantineOpLocks = make(map[string]*sync.Mutex)
	}
	mu := a.quarantineOpLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		a.quarantineOpLocks[key] = mu
	}
	a.quarantineOpMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// RunVMQuarantine dispatches a reversible, user-confirmed cache quarantine batch inside macOS.
func (a *App) RunVMQuarantine(name string, categories []string, userConfirmed bool) (batch quarantine.QuarantineBatch, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return batch, networkmsg.Error("vm_name_missing", nil)
	}
	if !userConfirmed {
		return batch, networkmsg.Error("quarantine_confirm_required", nil)
	}
	cleanCats, catErr := quarantine.ValidateCategories(categories)
	if catErr != nil {
		return batch, networkmsg.Error("quarantine_categories_invalid", catErr)
	}
	vm, srv, vmKey, err := a.requireQuarantineCapableGuest(name)
	if err != nil {
		return batch, err
	}

	now := time.Now()
	batchID := quarantine.NewBatchID(now)
	batch = quarantine.QuarantineBatch{
		BatchID:     batchID,
		Status:      "pending",
		Categories:  cleanCats,
		RequestedAt: now.UnixMilli(),
	}
	unlock := a.lockQuarantineVM(vm.Name)
	ledger, err := quarantine.LoadLedger(vm.Directory)
	if err != nil {
		unlock()
		return batch, err
	}
	quarantine.UpsertBatch(&ledger, batch)
	if err := quarantine.SaveLedger(vm.Directory, ledger); err != nil {
		unlock()
		return batch, err
	}
	unlock()

	jobID := fmt.Sprintf("q-%d", now.UnixNano())
	waitCh := srv.DispatchQuarantineJob(vmKey, guesttools.QuarantineJob{
		JobID:      jobID,
		Action:     "quarantine",
		BatchID:    batchID,
		Categories: cleanCats,
	})
	defer srv.ClearQuarantineWaiter(vmKey, jobID)
	a.emit("reims:quarantine-updated", map[string]string{"vm": vm.Name})

	select {
	case receipt := <-waitCh:
		unlock := a.lockQuarantineVM(vm.Name)
		ledger, loadErr := quarantine.LoadLedger(vm.Directory)
		if loadErr == nil {
			if updated, ok := quarantine.ApplyReceipt(&ledger, receipt, time.Now()); ok {
				batch = updated
				_ = quarantine.SaveLedger(vm.Directory, ledger)
			}
		}
		unlock()
		a.emit("reims:quarantine-updated", map[string]string{"vm": vm.Name})
	case <-time.After(12 * time.Second):
	}
	return batch, nil
}

// RestoreVMQuarantineBatch restores a quarantined batch back to its original cache paths inside macOS.
func (a *App) RestoreVMQuarantineBatch(name, batchID string, userConfirmed bool) (batch quarantine.QuarantineBatch, err error) {
	defer a.localizeNetworkError(&err)
	if strings.TrimSpace(name) == "" {
		return batch, networkmsg.Error("vm_name_missing", nil)
	}
	if !userConfirmed {
		return batch, networkmsg.Error("quarantine_confirm_required", nil)
	}
	batchID = strings.TrimSpace(batchID)
	vm, srv, vmKey, err := a.requireQuarantineCapableGuest(name)
	if err != nil {
		return batch, err
	}

	unlock := a.lockQuarantineVM(vm.Name)
	ledger, err := quarantine.LoadLedger(vm.Directory)
	if err != nil {
		unlock()
		return batch, err
	}
	foundIdx := -1
	for i := range ledger.Batches {
		if ledger.Batches[i].BatchID == batchID {
			foundIdx = i
			break
		}
	}
	canRestore := false
	if foundIdx >= 0 {
		b := ledger.Batches[foundIdx]
		if b.Status == "quarantined" {
			canRestore = true
		} else if b.Status == "failed" {
			for _, it := range b.Items {
				if !it.Restored && strings.TrimSpace(it.QuarantinedPath) != "" {
					canRestore = true
					break
				}
			}
		}
	}
	if !canRestore {
		unlock()
		return batch, networkmsg.Error("quarantine_batch_not_found", nil)
	}

	ledger.Batches[foundIdx].Status = "restoring"
	batch = ledger.Batches[foundIdx]
	if err := quarantine.SaveLedger(vm.Directory, ledger); err != nil {
		unlock()
		return batch, err
	}
	unlock()

	jobID := fmt.Sprintf("r-%d", time.Now().UnixNano())
	waitCh := srv.DispatchQuarantineJob(vmKey, guesttools.QuarantineJob{
		JobID:   jobID,
		Action:  "restore",
		BatchID: batchID,
	})
	defer srv.ClearQuarantineWaiter(vmKey, jobID)
	a.emit("reims:quarantine-updated", map[string]string{"vm": vm.Name})

	select {
	case receipt := <-waitCh:
		unlock := a.lockQuarantineVM(vm.Name)
		ledger, loadErr := quarantine.LoadLedger(vm.Directory)
		if loadErr == nil {
			if updated, ok := quarantine.ApplyReceipt(&ledger, receipt, time.Now()); ok {
				batch = updated
				_ = quarantine.SaveLedger(vm.Directory, ledger)
			}
		}
		unlock()
		a.emit("reims:quarantine-updated", map[string]string{"vm": vm.Name})
	case <-time.After(12 * time.Second):
	}
	return batch, nil
}

func (a *App) handleGuestQuarantineResult(_, vmName string, receipt quarantine.QuarantineReceipt) {
	if strings.TrimSpace(vmName) == "" || receipt.BatchID == "" {
		return
	}
	vm, err := a.resolveVMInfo("", vmName)
	if err != nil || vm.Directory == "" {
		return
	}
	unlock := a.lockQuarantineVM(vm.Name)
	defer unlock()
	ledger, err := quarantine.LoadLedger(vm.Directory)
	if err != nil {
		return
	}
	if _, ok := quarantine.ApplyReceipt(&ledger, receipt, time.Now()); ok {
		if saveErr := quarantine.SaveLedger(vm.Directory, ledger); saveErr != nil {
			a.emitVMLog(vm.Name, "[quarantine] persist receipt failed: "+saveErr.Error())
		}
	}
	a.emit("reims:quarantine-updated", map[string]string{"vm": vm.Name})
}

func (a *App) requireQuarantineCapableGuest(name string) (driver.VMInfo, *guesttools.Server, string, error) {
	vm, err := a.resolveVMInfo("", name)
	if err != nil {
		return driver.VMInfo{}, nil, "", err
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv == nil || vm.State != "running" {
		return vm, nil, "", networkmsg.Error("quarantine_guest_offline", nil)
	}
	var cfg guesttools.VMConfig
	var configured bool
	if vm.Directory != "" {
		unlock := a.lockGuestToolsVM(vm.Name)
		cfg, configured, _ = guesttools.ReadVMConfigStrict(vm.Directory)
		unlock()
	}
	vmKey := vm.Ref().Key()
	if configured {
		vmKey = driver.NewVMRef(cfg.DriverID, vm.Name).Key()
	}
	gs := srv.Status(vmKey, 30*time.Second)
	if !gs.Connected {
		return vm, nil, "", networkmsg.Error("quarantine_guest_offline", nil)
	}
	if gs.AgentVersion < guesttools.QuarantineAgentVersion {
		return vm, nil, "", networkmsg.Error("quarantine_agent_outdated", nil, "version", guesttools.QuarantineAgentVersion)
	}
	return vm, srv, vmKey, nil
}

func (a *App) collectQuarantineView(vm driver.VMInfo) (QuarantineView, error) {
	ledger, err := quarantine.LoadLedger(vm.Directory)
	if err != nil {
		return QuarantineView{}, err
	}
	view := QuarantineView{
		VMName:               vm.Name,
		RequiredAgentVersion: guesttools.QuarantineAgentVersion,
		ScrubMetadataEnabled: a.resolveTransferScrubEnabled(vm.Name, vm.Directory),
		Categories:           quarantine.AllowedCategories(),
		Batches:              ledger.Batches,
	}
	if view.Batches == nil {
		view.Batches = []quarantine.QuarantineBatch{}
	}
	var cfg guesttools.VMConfig
	var configured bool
	if vm.Directory != "" {
		unlock := a.lockGuestToolsVM(vm.Name)
		cfg, configured, _ = guesttools.ReadVMConfigStrict(vm.Directory)
		unlock()
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil && vm.State == "running" {
		vmKey := vm.Ref().Key()
		if configured {
			vmKey = driver.NewVMRef(cfg.DriverID, vm.Name).Key()
		}
		gs := srv.Status(vmKey, 30*time.Second)
		view.GuestConnected = gs.Connected
		view.GuestAgentVersion = gs.AgentVersion
	}
	return view, nil
}
