package app

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/macos/opencore"
	"github.com/Nwflower/reims-go/internal/macos/reims"
	"github.com/Nwflower/reims-go/internal/macos/startprep"
	"github.com/Nwflower/reims-go/internal/plugin/builtin"
	rt "github.com/Nwflower/reims-go/internal/runtime"
)

// populateGuestLangDetail fills VMDetail.GuestLang from the VM's persisted
// sidecar preference, falling back to reading prev-lang:kbd directly from its
// OpenCore image so existing VMs accurately reflect their boot/recovery locale.
func (a *App) populateGuestLangDetail(d *reims.VMDetail) {
	if d == nil || d.Directory == "" {
		return
	}
	if saved := opencore.ReadSavedGuestLang(d.Directory); saved != "" {
		d.GuestLang = saved
		return
	}
	if ocPath := opencore.ResolveOpenCorePath(d.Directory); ocPath != "" {
		if lang, err := opencore.ReadImagePrevLang(ocPath); err == nil && lang != "" {
			d.GuestLang = lang
		}
	}
}

// prep returns the shared start/OpenCore helpers (internal/vmstart) for one VM,
// logging to that VM's log panel.
func (a *App) prep(name string) (*startprep.Prep, error) {
	if err := a.requireMacOSEnabled(); err != nil {
		return nil, err
	}
	return startprep.New(a.runtimeConfig(), func(line string) { a.emitVMLog(name, line) })
}

// GetVMSMBIOS reads the VM's OpenCore PlatformInfo > Generic identity
// (SystemProductName, SystemSerialNumber, MLB, SystemUUID, and read-only ROM).
// Values are returned directly to the UI and never written to app or VM logs.
func (a *App) GetVMSMBIOS(name string) (opencore.SMBIOSIdentity, error) {
	if err := a.requireMacOSEnabled(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	cfgCopy := a.runtimeConfig()
	active, err := rt.ResolveActive(&cfgCopy)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	c := reims.NewClient(&cfgCopy, *active)
	d, err := c.Show(a.baseCtx(), name)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	ocPath := opencore.ResolveOpenCorePath(d.Directory)
	if ocPath == "" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("VM %s has no OpenCore image", name)
	}
	return opencore.ReadImageSMBIOS(ocPath)
}

// GenerateVMSMBIOS creates a cryptographically random, format-valid Mac SMBIOS
// candidate (Serial, Base-34 checksummed MLB, and UUID v4) for the given model
// (defaulting to iMac20,1) without modifying disk state.
func (a *App) GenerateVMSMBIOS(model string) (opencore.SMBIOSIdentity, error) {
	return opencore.GenerateSMBIOS(model)
}

// ApplyVMSMBIOS writes new SystemSerialNumber, MLB, and SystemUUID values into
// a stopped VM's OpenCore image while keeping ROM untouched so it stays synced
// with the VM's network MAC address.
func (a *App) ApplyVMSMBIOS(name string, id opencore.SMBIOSIdentity) (opencore.SMBIOSIdentity, error) {
	if err := a.requireMacOSEnabled(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if err := a.requireWritableDataRoot(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	rotateMAC := strings.EqualFold(strings.TrimSpace(id.ROM), "rotate")
	norm, err := opencore.NormalizeAndValidateSMBIOS(id)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	cfgCopy := a.runtimeConfig()
	active, err := rt.ResolveActive(&cfgCopy)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	c := reims.NewClient(&cfgCopy, *active)
	ctx := a.baseCtx()

	d, release, err := startprep.LockVM(ctx, c, name)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	defer release()
	if c.IsRunning(ctx, d) {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("stop %s before updating its SMBIOS identity", name)
	}
	if d.State == "suspended" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("resume or discard suspend state for %s before updating its SMBIOS identity", name)
	}
	if info, serr := reims.ReadSuspendInfo(d.Directory); serr == nil && info != nil {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("resume or discard suspend state for %s before updating its SMBIOS identity", name)
	}
	ocPath := opencore.ResolveOpenCorePath(d.Directory)
	if ocPath == "" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("VM %s has no OpenCore image", name)
	}

	env := rt.BuildChildEnv(&cfgCopy, *active)
	var changed bool
	if rotateMAC {
		rom, rerr := opencore.GenerateROM()
		if rerr != nil {
			return opencore.SMBIOSIdentity{}, rerr
		}
		norm.ROM = rom
		changed, err = opencore.PatchImageSMBIOSWithROM(ctx, ocPath, norm, active.QemuImgPath(), env)
	} else if strings.TrimSpace(id.ROM) != "" {
		_, canonROM, rerr := opencore.NormalizeROM(id.ROM)
		if rerr != nil {
			return opencore.SMBIOSIdentity{}, rerr
		}
		norm.ROM = canonROM
		changed, err = opencore.PatchImageSMBIOSWithROM(ctx, ocPath, norm, active.QemuImgPath(), env)
	} else {
		changed, err = opencore.PatchImageSMBIOS(ctx, ocPath, norm, active.QemuImgPath(), env)
	}
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	updated, err := opencore.ReadImageSMBIOS(ocPath)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if err := opencore.WriteSavedSMBIOS(d.Directory, updated); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if rotateMAC && updated.ROM != "" {
		if err := reims.SaveVMGuestMAC(d.Directory, updated.ROM); err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
	}
	if changed || rotateMAC {
		modelLabel := updated.Model
		if modelLabel == "" {
			modelLabel = "default"
		}
		// Never log Serial, MLB, UUID, or ROM into VM/app logs.
		a.emitVMLog(name, fmt.Sprintf("Updated OpenCore SMBIOS identity (%s)", modelLabel))
		a.emitStateChanged()
	}
	return updated, nil
}

// RotateVMHardwareIdentity generates a fresh SMBIOS identity (Serial/MLB/UUID)
// and optionally rotates OpenCore ROM linked to .reims-go-network.json GuestMAC.
func (a *App) RotateVMHardwareIdentity(name, model string, rotateMAC bool) (opencore.SMBIOSIdentity, error) {
	if err := a.requireMacOSEnabled(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if err := a.requireWritableDataRoot(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	cfgCopy := a.runtimeConfig()
	active, err := rt.ResolveActive(&cfgCopy)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	c := reims.NewClient(&cfgCopy, *active)
	ctx := a.baseCtx()

	d, release, err := startprep.LockVM(ctx, c, name)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	defer release()
	if c.IsRunning(ctx, d) {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("stop %s before rotating its hardware identity", name)
	}
	if d.State == "suspended" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("resume or discard suspend state for %s before rotating hardware identity", name)
	}
	if info, serr := reims.ReadSuspendInfo(d.Directory); serr == nil && info != nil {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("resume or discard suspend state for %s before rotating hardware identity", name)
	}
	ocPath := opencore.ResolveOpenCorePath(d.Directory)
	if ocPath == "" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("VM %s has no OpenCore image", name)
	}

	next, err := opencore.GenerateSMBIOS(model)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	env := rt.BuildChildEnv(&cfgCopy, *active)
	if rotateMAC {
		rom, err := opencore.GenerateROM()
		if err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
		next.ROM = rom
		if _, err := opencore.PatchImageSMBIOSWithROM(ctx, ocPath, next, active.QemuImgPath(), env); err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
	} else {
		if _, err := opencore.PatchImageSMBIOS(ctx, ocPath, next, active.QemuImgPath(), env); err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
	}
	updated, err := opencore.ReadImageSMBIOS(ocPath)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if err := opencore.WriteSavedSMBIOS(d.Directory, updated); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if rotateMAC && updated.ROM != "" {
		if err := reims.SaveVMGuestMAC(d.Directory, updated.ROM); err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
	}
	label := updated.Model
	if label == "" {
		label = "default"
	}
	if rotateMAC {
		a.emitVMLog(name, fmt.Sprintf("Rotated OpenCore hardware identity with linked MAC (%s)", label))
	} else {
		a.emitVMLog(name, fmt.Sprintf("Rotated OpenCore SMBIOS identity (%s)", label))
	}
	a.emitStateChanged()
	return updated, nil
}

// DeriveAccountVM creates a CoW clone with rotated SMBIOS + linked MAC/ROM,
// isolated Secure Proxy configuration, reset 48h egress history, and optional per-VM proxy port.
func (a *App) DeriveAccountVM(sourceName, cloneName, model string, proxyPort int) (opencore.SMBIOSIdentity, error) {
	if err := a.requireMacOSEnabled(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	if err := a.requireWritableDataRoot(); err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	cloneName = strings.TrimSpace(cloneName)
	if cloneName == "" {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("clone name is required")
	}
	if proxyPort < 0 || proxyPort > 65535 {
		return opencore.SMBIOSIdentity{}, fmt.Errorf("invalid proxy port: %d", proxyPort)
	}

	if strings.TrimSpace(model) == "" {
		if srcID, sErr := a.GetVMSMBIOS(sourceName); sErr == nil && strings.TrimSpace(srcID.Model) != "" {
			model = srcID.Model
		}
	}

	cloned, err := a.cloneVM(driver.BuiltinReimsMacOSDriverID, sourceName, cloneName)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	updated, err := a.RotateVMHardwareIdentity(cloned.Name, model, true)
	if err != nil {
		return opencore.SMBIOSIdentity{}, err
	}
	c, cerr := a.client()
	if cerr != nil {
		return opencore.SMBIOSIdentity{}, cerr
	}
	netOff := false
	if serr := c.Set(a.baseCtx(), reims.SetOpts{Name: cloned.Name, Network: &netOff}, io.Discard, io.Discard); serr != nil {
		return opencore.SMBIOSIdentity{}, serr
	}
	if cloned.Directory != "" {
		sockPath := reims.VMUnixSocketPath(cloned.Directory, a.tempDir(), cloned.Name, "proxy.sock")
		rec := reims.NetworkRecord{
			Version:    1,
			Mode:       "proxy",
			SocketPath: sockPath,
			GuestMAC:   strings.ToLower(strings.TrimSpace(updated.ROM)),
		}
		if err := reims.SaveNetworkRecord(cloned.Directory, rec); err != nil {
			return opencore.SMBIOSIdentity{}, err
		}
		_ = os.Remove(filepath.Join(cloned.Directory, egressguard.StateFile))
		if prep, perr := a.prep(cloned.Name); perr == nil {
			if lerr := prep.ApplyGuestLang(a.baseCtx(), cloned.Directory, "en-US:0", false); lerr != nil {
				return opencore.SMBIOSIdentity{}, lerr
			}
		}

		unlock := a.lockGuestToolsVM(cloned.Name)
		gtCfg, loadErr := guesttools.LoadOrCreateVMConfig(cloned.Directory, cloned.Name, a.vmSharedDir(cloned.Name), guesttools.DefaultPort)
		if loadErr == nil {
			gtCfg.DriverID = driver.BuiltinReimsMacOSDriverID
			gtCfg.GuestTimezone = "egress"
			gtCfg.HostDNSEnabled = false
			gtCfg.ExpectedUUID = updated.UUID
			loadErr = guesttools.SaveVMConfig(cloned.Directory, gtCfg)
		}
		unlock()
		if loadErr != nil {
			return opencore.SMBIOSIdentity{}, loadErr
		}
	}

	if proxyPort > 0 {
		a.mu.Lock()
		mgr := a.pluginMgr
		a.mu.Unlock()
		if mgr != nil {
			global := mgr.GetSettings(builtin.IDProxyBridge, "", false)
			perVM := map[string]any{}
			maps.Copy(perVM, global)
			delete(perVM, "proxy_password")
			delete(perVM, "relay_password")
			perVM["override_enabled"] = true
			if strings.TrimSpace(settingString(perVM, "proxy_host", "")) == "" {
				perVM["proxy_host"] = "127.0.0.1"
			}
			perVM["proxy_port"] = proxyPort
			perVM["egress_pin_ip"] = ""
			if err := mgr.SetSettings(builtin.IDProxyBridge, a.normalizeVMKey(cloned.Name), perVM); err != nil {
				return opencore.SMBIOSIdentity{}, err
			}
		}
	}
	a.emit("reims:egress-updated", map[string]string{"vm": cloned.Name})
	a.emit("reims:guest-env-updated", map[string]string{"vm": cloned.Name})
	a.emitStateChanged()
	return updated, nil
}
