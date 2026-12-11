package app

import (
	"fmt"
	"os"
	"time"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/networkmsg"
)

type VMTimezoneStatus struct {
	Mode                 string `json:"mode"`
	Timezone             string `json:"timezone"`
	HostTimezone         string `json:"host_timezone"`
	EffectiveTimezone    string `json:"effective_timezone"`
	GuestApplied         string `json:"guest_applied"`
	TimezoneError        string `json:"timezone_error"`
	HelperReady          bool   `json:"helper_ready"`
	GuestConnected       bool   `json:"guest_connected"`
	GuestAgentVersion    int    `json:"guest_agent_version"`
	RequiredAgentVersion int    `json:"required_agent_version"`
	Running              bool   `json:"running"`
}

func (a *App) GetVMTimezone(driverID, name string) (VMTimezoneStatus, error) {
	vm, err := a.resolveVMInfo(driverID, name)
	if err != nil {
		return VMTimezoneStatus{}, err
	}
	unlock := a.lockGuestToolsVM(vm.Name)
	defer unlock()
	cfg, _, err := guesttools.ReadVMConfigStrict(vm.Directory)
	if err != nil {
		return VMTimezoneStatus{}, err
	}
	return a.timezoneStatus(vm, cfg.GuestTimezone), nil
}

func (a *App) SetVMTimezone(driverID, name, setting string) (VMTimezoneStatus, error) {
	if err := a.requireWritableDataRoot(); err != nil {
		return VMTimezoneStatus{}, err
	}
	switch setting {
	case "", "host", "off", "egress":
	default:
		if !host.ValidateIANATimezone(setting) {
			return VMTimezoneStatus{}, fmt.Errorf("invalid IANA timezone: %q", setting)
		}
	}
	epoch := a.vmDeleteEpoch(name)
	vm, err := a.resolveVMInfo(driverID, name)
	if err != nil {
		return VMTimezoneStatus{}, err
	}
	if a.isProxyModeVM(vm.Name, vm.Directory) && (setting == "" || setting == "host") {
		return VMTimezoneStatus{}, networkmsg.Localize(networkmsg.Error("timezone_host_proxy_conflict", nil), a.locale())
	}
	if vm.Directory == "" {
		return VMTimezoneStatus{}, fmt.Errorf("VM %s has no directory", vm.Name)
	}
	unlock := a.lockGuestToolsVM(vm.Name)
	defer unlock()
	if a.vmDeleteEpoch(name) != epoch {
		return VMTimezoneStatus{}, os.ErrNotExist
	}
	if vm.Ref().DriverID == driver.BuiltinReimsMacOSDriverID {
		if err := requireGuestToolsVM(vm.Directory); err != nil {
			return VMTimezoneStatus{}, err
		}
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	cfg, err := guesttools.LoadOrCreateVMConfig(vm.Directory, vm.Name, "", 0)
	if err != nil {
		return VMTimezoneStatus{}, err
	}
	cfg.DriverID = vm.DriverID
	cfg.GuestTimezone = setting
	if err := guesttools.SaveVMConfig(vm.Directory, cfg); err != nil {
		return VMTimezoneStatus{}, err
	}
	if srv != nil {
		srv.SetTimezone(vm.Ref().Key(), cfg.Token, setting)
		a.applyGuestToolsEnvPolicy(srv, vm.Directory, cfg)
	}
	a.emitStateChanged()
	return a.timezoneStatus(vm, setting), nil
}

func (a *App) timezoneStatus(vm driver.VMInfo, setting string) VMTimezoneStatus {
	hostTZ := host.DetectHostTimezone()
	proxyMode := a.isProxyModeVM(vm.Name, vm.Directory)
	effectiveTZ := guesttools.ResolveEffectiveTimezone(setting, hostTZ)
	mode := "custom"
	switch setting {
	case "", "host":
		if proxyMode {
			mode = "egress"
			_, exitTZ := a.observedExitForVM(vm.Name, vm.Directory)
			effectiveTZ = exitTZ
		} else {
			mode = "host"
		}
	case "egress":
		mode = "egress"
		_, exitTZ := a.observedExitForVM(vm.Name, vm.Directory)
		effectiveTZ = exitTZ
	case "off":
		mode = "off"
	}
	status := VMTimezoneStatus{
		Mode:                 mode,
		HostTimezone:         hostTZ,
		EffectiveTimezone:    effectiveTZ,
		RequiredAgentVersion: guesttools.TimezoneAgentVersion,
		Running:              vm.State == "running",
	}
	if mode == "custom" {
		status.Timezone = setting
	}
	a.mu.Lock()
	srv := a.guestTools
	a.mu.Unlock()
	if srv != nil && status.Running {
		guest := srv.Status(vm.Ref().Key(), 30*time.Second)
		status.GuestApplied = guest.TimezoneApplied
		status.TimezoneError = guest.TimezoneError
		status.HelperReady = guest.TimezoneHelperReady
		status.GuestConnected = guest.Connected
		status.GuestAgentVersion = guest.AgentVersion
	}
	return status
}
