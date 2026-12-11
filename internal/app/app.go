package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/Nwflower/reims-go/internal/cli"
	"github.com/Nwflower/reims-go/internal/config"
	"github.com/Nwflower/reims-go/internal/control"
	"github.com/Nwflower/reims-go/internal/dataroot"
	"github.com/Nwflower/reims-go/internal/driver"
	"github.com/Nwflower/reims-go/internal/egressguard"
	"github.com/Nwflower/reims-go/internal/guesttools"
	"github.com/Nwflower/reims-go/internal/host"
	"github.com/Nwflower/reims-go/internal/host/sessionoverlay"
	"github.com/Nwflower/reims-go/internal/i18n"
	vmlifecycle "github.com/Nwflower/reims-go/internal/lifecycle"
	"github.com/Nwflower/reims-go/internal/managedproxy"
	"github.com/Nwflower/reims-go/internal/packetbridge"
	"github.com/Nwflower/reims-go/internal/plugin"
	"github.com/Nwflower/reims-go/internal/plugin/market"
	"github.com/Nwflower/reims-go/internal/proxybridge"
	rt "github.com/Nwflower/reims-go/internal/runtime"
	"github.com/Nwflower/reims-go/internal/tray"
	"github.com/Nwflower/reims-go/internal/version"
	"github.com/wailsapp/wails/v2/pkg/options"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) OpenWindowsSecurityExclusions() error {
	a.emitLog("host", "Opening Windows Security settings...")
	return host.OpenWindowsSecurityExclusions()
}

func (a *App) GetDefenderExclusionCommand() string {
	a.mu.Lock()
	dataRoot := a.cfg.DataRoot
	a.mu.Unlock()
	return host.DefenderExclusionCommand(dataRoot)
}

type PendingChange struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

type AppState struct {
	QuitMode          string                     `json:"quit_mode,omitempty"`
	Config            *config.Config             `json:"config"`
	Host              host.Report                `json:"host"`
	Optimizations     []host.Optimization        `json:"optimizations"`
	Runtimes          []rt.Installed             `json:"runtimes"`
	ActiveRuntime     *rt.Installed              `json:"active_runtime,omitempty"`
	CanSuspend        bool                       `json:"can_suspend"`
	VMs               []driver.VMListItem        `json:"vms"`
	VMListError       string                     `json:"vm_list_error,omitempty"`
	Transitions       map[string]string          `json:"transitions"`
	PendingChanges    map[string][]PendingChange `json:"pending_changes"`
	ActiveGuides      []string                   `json:"active_guides,omitempty"`
	AgentSessions     []AgentSessionView         `json:"agent_sessions,omitempty"`
	ProvisionReadyVMs []string                   `json:"provision_ready_vms,omitempty"`
	// InstallGuideEnabled reports whether the VM-window install guide service is active.
	InstallGuideEnabled bool `json:"install_guide_enabled,omitempty"`
	// NeedsSetup is true on first launch, until a data folder is chosen (setup.go).
	NeedsSetup bool `json:"needs_setup"`
	// DataRoot says how the data folder opened; read_only means the app shows
	// the read-only screen instead of the workspace (dataroot_flow.go).
	DataRoot            dataroot.Status `json:"data_root_status"`
	DataRootMessage     string          `json:"data_root_message,omitempty"` // why it is read-only, localized
	AppVersion          string          `json:"app_version"`
	CurrentAgentVersion int             `json:"current_agent_version"`
	SafeMode            bool            `json:"safe_mode,omitempty"`
	PluginCrashDetected bool            `json:"plugin_crash_detected,omitempty"`
	DetectedLocale      string          `json:"detected_locale,omitempty"`
	EffectiveLocale     string          `json:"effective_locale,omitempty"`
	MissingFontHint     string          `json:"missing_font_hint,omitempty"`

	RuntimeCaptureSupported bool `json:"runtime_capture_supported"`
}

type rebootWatcherEntry struct {
	id     uint64
	cancel context.CancelFunc
}

func vmKey(name string) string { return driver.NewVMRef("", name).Key() }

func vmKeyForDriver(driverID, name string) string { return driver.NewVMRef(driverID, name).Key() }

func vmNameFromKey(key string) string {
	if ref, ok := driver.ParseVMRef(key); ok {
		return ref.Name
	}
	return key
}

type App struct {
	packetMu             sync.Mutex
	packetBridges        map[string]*packetbridge.Bridge
	packetBridgesStopped bool
	proxyMu                     sync.Mutex
	proxyBridges                map[string]*proxybridge.Bridge
	managedProxyVMs             map[string]bool
	proxyBridgesStopped         bool
	proxyVMOpLocks              map[string]*sync.Mutex
	managedProxyMu              sync.Mutex
	managedProxy                *managedproxy.Manager
	managedProxyRoot            string
	pendingProxyRefresh         *pendingProxyRefresh
	managedProxySessionKey      []byte
	managedProxyManuallyStopped bool
	egressMu             sync.Mutex
	egressOpMu           sync.Mutex
	egressOpLocks        map[string]*sync.Mutex
	quarantineOpMu       sync.Mutex
	quarantineOpLocks    map[string]*sync.Mutex
	egressMonitors       map[string]context.CancelFunc
	egressReports        map[string]*egressguard.StatusReport
	egressVMDirs         map[string]string
	egressProbeEndpoints []string
	vmNetworkLocks       sync.Map
	vmNetworkLocksMu     sync.Mutex
	ctx                  context.Context
	mu                   sync.Mutex
	configMu             sync.Mutex // serializes config writes and data root changes
	selectionMu          sync.Mutex // keeps a GUI selection in its data root across UAC
	cfg                  *config.Config
	transitions          map[string]string
	stoppingVMs          map[string]int
	pendingChanges       map[string][]PendingChange
	rebootWatchers       map[string]rebootWatcherEntry
	nextWatcherID        uint64

	stopPoll              context.CancelFunc
	guestTools            *guesttools.Server
	guestToolsConfigLocks sync.Map
	appWindowGate         sync.Mutex
	vmDeleteEpochs        map[string]uint64
	resolveFolderVolume   func(string) (host.DirectoryVolume, error)
	imeBridge             *host.IMEBridge

	trayMgr            *tray.Manager
	allowQuit          bool
	launchPrevDataRoot string
	quitMode           string
	vmStarts           sync.WaitGroup
	vmCreateCtx        context.Context
	cancelVMCreates    context.CancelFunc
	lastVMs            []driver.VMListItem
	lastVMsAt          time.Time // when pollVMs last refreshed lastVMs; zero = stale
	lastVMListErr      error
	pollWake           chan struct{} // wakePoll: run pollVMs now instead of at its next tick
	diskPaths          map[string]cachedDiskPath
	procSamples        map[string]host.ProcessSample
	recentLogs         []string
	needsSetup         bool
	migratingData      bool                     // protected by mu until the old files have been cleaned up
	root               dataroot.Status          // how the current data folder opened (dataroot_flow.go)
	launch             cli.WindowArgs           // flags this window was started with (window_launch.go)
	trayIcon           []byte                   // embedded PNG passed in from package main
	logCaptures        map[string][]*logCapture // emitLog source → captures (window_launch.go)
	pluginMgr          *plugin.Manager
	pluginMarket       *market.MarketClient
	controlServer      *control.Server
	driverRouter       *driver.Router
	vmStateTable       *driver.StateTable
	lifecycleSvc       *vmlifecycle.Service
	runtimeKinds       *rt.KindRegistry
	uiHealth           uiHealthState
	appleVZProbeOnce   sync.Once
	appleVZProbe       host.AppleVirtualizationStatus
	themeMode          string
	vmClosePrompts     sync.Map
	displayHost        vmDisplayHost

	displayPlacements sync.Map

	inputShuttingDown           bool
	fullscreenHotkey            host.FullscreenHotkeyService
	fullscreenSyncMu            sync.Mutex
	fullscreenTargets           fullscreenHotkeyTargetCache
	aspectLock                  host.AspectLockService
	aspectLockSyncMu            sync.Mutex
	aspectLockStarting          map[string]*bool
	nativeAspectLocks           map[string]nativeAspectLock
	aspectLockResolutions       map[string]cachedAspectLockResolution
	aspectLockProcessCreateTime func(uint32) (int64, bool)

	// Host-side plugin API service (computer-use, secrets, downloads, elevation, file grants).
	hostAPI HostAPIService

	// #105 host confirmation & protected-phase grants (confirm_flow.go).
	confirmMu              sync.Mutex
	confirmPending         map[string]chan ConfirmResolution
	confirmSeq             uint64
	confirmEmit            func(ConfirmPrompt)
	confirmDismiss         func(id, reason string)
	protectedPhaseGrants   map[phaseGrantKey]protectedPhaseGrant
	protectedPhaseInFlight map[phaseGrantKey]bool
	lastVMPhases           map[string]string

	// #103 Agent sessions, physical input takeover, and Win32 overlay (agent_session_flow.go).
	sessionMu           sync.Mutex
	agentSessions       map[string]*agentSession
	completedOverlays   map[string]completedOverlayEntry
	ephemeralVMAccess   map[string]map[string]bool
	takeoverMon         *host.TakeoverMonitor
	sessionOverlay      *sessionoverlay.Manager
	sessionShuttingDown bool

	// Install guide recheck & post-install handoff state (install_guide.go, guarded by mu).
	guideRecheckVMs      map[string]bool
	pendingGuideHandoffs map[string]string

	// Read-only VM runtime telemetry snapshots (vm_monitor.go / computer_use_host.go).
	telemetryMu sync.Mutex
	vmTelemetry map[string]*vmTelemetryState

	// Per-session structured VM activity timeline (activity_store.go).
	activityMu       sync.Mutex
	activity         *vmActivityStore
	activityEmitHook func(string)
}

// Lifecycle exposes Wails lifecycle callbacks without exporting them as
// frontend-bound methods on *App.
type Lifecycle struct {
	OnStartup              func(context.Context)
	OnBeforeClose          func(context.Context) bool
	OnShutdown             func(context.Context)
	OnSecondInstanceLaunch func(options.SecondInstanceData)
	OnSuspend              func()
	OnResume               func()
}

func New(trayIcon []byte, launch cli.WindowArgs) (*App, Lifecycle) {
	i18n.SetDetailRedactor(host.RedactText)
	cfg, needsSetup, err := config.Resolve()
	launchPrevDataRoot := ""
	if launch.DataRoot != "" {
		cfg, err = config.Load(filepath.Join(launch.DataRoot, "reims-go.json"))
		if err != nil {
			cfg = config.Default()
		} else if cfg.DataRoot != "" && !sameDataFolder(cfg.DataRoot, launch.DataRoot) {
			launchPrevDataRoot = cfg.DataRoot
		}
		cfg.DataRoot = launch.DataRoot
		needsSetup = false
	} else if err != nil {
		cfg = config.Default()
	}
	a := &App{
		cfg:                cfg,
		needsSetup:         needsSetup,
		launch:             launch,
		launchPrevDataRoot: launchPrevDataRoot,
		trayIcon:           trayIcon,
		transitions:        make(map[string]string),
		pendingChanges:     make(map[string][]PendingChange),
		rebootWatchers:     make(map[string]rebootWatcherEntry),
		pollWake:           make(chan struct{}, 1),
		diskPaths:          make(map[string]cachedDiskPath),
		procSamples:        make(map[string]host.ProcessSample),
		uiHealth:           uiHealthState{windowHidden: launch.Background},
		displayHost:        vmDisplayHost{displays: host.ConnectedDisplays, move: host.MoveProcessWindowToDisplay},
	}
	a.hostAPI.app = a
	a.hostAPI.pluginFiles = make(map[string]pluginFileGrant)
	a.syncGitHubMirrorLocked()
	return a, Lifecycle{
		OnStartup:              a.startup,
		OnBeforeClose:          a.beforeClose,
		OnShutdown:             a.shutdown,
		OnSecondInstanceLaunch: a.onSecondInstance,
		OnSuspend:              a.onSystemSuspend,
		OnResume:               a.onSystemResume,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	pollCtx, cancel := context.WithCancel(ctx)
	a.stopPoll = cancel
	a.bindGuideEvents(ctx)
	a.startTray()
	a.mu.Lock()
	needsSetup := a.needsSetup
	a.mu.Unlock()
	// Before first-run setup there is no chosen folder to open; CompleteSetup
	// opens the one the user picks and starts plugins then.
	if !needsSetup {
		a.openDataRoot()
	}
	a.initPlugins()
	a.syncFullscreenHotkeyTargets()
	a.syncAspectLockTargets()
	go a.runManagedProxyLoops(pollCtx)
	// Without a plugin manager, run the IME bridge and Guest Tools directly.
	// With one, their plugins own them, and a plugin switched off stays off.
	a.mu.Lock()
	pluginsUp := a.pluginMgr != nil
	a.mu.Unlock()
	if !pluginsUp {
		a.startIMEBridge()
		if a.dataRootUsable() {
			go a.registerExistingGuestTools(pollCtx)
			go a.registerExistingPacketBridges(pollCtx)
			go a.registerExistingProxyBridges(pollCtx)
		}
	}
	go a.finishAppUpdate()
	a.startUIHealthWatchdog(pollCtx)
	go a.pollVMs(pollCtx)
	a.afterStartup()
}

func (a *App) startIMEBridge() {
	bridge, err := host.StartIMEBridge(func(target host.IMETarget, text string) {
		go a.injectRemoteText(target.VMName, target.VMDir, text)
	})
	if err != nil {
		a.emitLog("app", "Remote IME hook unavailable: "+err.Error())
		return
	}
	a.mu.Lock()
	a.imeBridge = bridge
	a.mu.Unlock()
}

func (a *App) beforeClose(ctx context.Context) bool {
	a.mu.Lock()
	allow := a.allowQuit
	quitting := a.quitMode != "" || a.migratingData
	toTray := a.cfg.ShouldMinimizeToTray()
	hasTray := a.trayMgr != nil
	a.mu.Unlock()
	if allow {
		return false
	}
	if quitting {
		return true
	}
	if toTray && hasTray {
		a.setWindowHidden(true)
		wailsRuntime.WindowHide(ctx)
		return true
	}
	if tasks.hasRunningDownload() || tasks.hasRunningRestore() {
		// Closing now would abort a download or restore: ask first. The window's
		// confirmation calls QuitApp, which lets the next close through.
		a.emit("reims:confirm-close-downloads", true)
		return true
	}
	return false
}

func (a *App) shutdown(ctx context.Context) {
	a.closePacketBridges()
	a.closeProxyBridges()
	a.stopManagedProxyOnShutdown()
	if a.stopPoll != nil {
		a.stopPoll()
	}
	tasks.cancelAll()
	a.cancelPendingElevations()
	a.cancelPendingConfirmations()
	a.closeAgentSessions()
	stopAllVMMonitors()
	a.stopPluginControlServer()
	a.mu.Lock()
	a.inputShuttingDown = true
	a.mu.Unlock()
	a.fullscreenHotkey.Close()
	a.aspectLock.Close()
	a.shutdownPlugins()
	a.mu.Lock()
	for name, entry := range a.rebootWatchers {
		entry.cancel()
		delete(a.rebootWatchers, vmKey(name))
	}
	gt := a.guestTools
	ib := a.imeBridge
	tm := a.trayMgr
	a.imeBridge = nil
	a.trayMgr = nil
	a.mu.Unlock()
	if ib != nil {
		ib.Close()
	}
	if tm != nil {
		tm.Close()
	}
	if gt != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = gt.Close(shutCtx)
		cancel()
	}
	releaseVMTyping("")
}

// cachedDiskPath is one VM's disk path from `reims-ctl show`, kept for
// diskPathTTL so GetVMStats doesn't run `show` every few seconds.
type cachedDiskPath struct {
	path string
	at   time.Time
}

func (a *App) emitVMLog(name, line string) { a.emitLog(vmKey(name), line) }

func (a *App) emitLog(source, line string) {
	redacted := host.RedactLine(line)
	ts := time.Now().Format("15:04:05")
	a.mu.Lock()
	a.recentLogs = append(a.recentLogs, fmt.Sprintf("%s [%s] %s", ts, source, redacted))
	if len(a.recentLogs) > 1000 {
		a.recentLogs = a.recentLogs[len(a.recentLogs)-1000:]
	}
	for _, c := range a.logCaptures[source] {
		c.add(redacted)
	}
	a.mu.Unlock()
	if a.ctx == nil {
		return
	}
	a.emit("reims:log", map[string]string{
		"ts":     ts,
		"source": source,
		"line":   redacted,
	})
}

func (a *App) GetState() AppState {
	a.noteUIAlive()
	cfgCopy := a.runtimeConfig()
	a.mu.Lock()
	trCopy := make(map[string]string, len(a.transitions))
	for k, v := range a.transitions {
		trCopy[k] = v
	}
	pcCopy := make(map[string][]PendingChange, len(a.pendingChanges))
	for k, v := range a.pendingChanges {
		pcCopy[k] = append([]PendingChange(nil), v...)
	}
	needsSetup := a.needsSetup
	migrating := a.migratingData
	var vms []driver.VMListItem
	if migrating {
		vms = append(vms, a.lastVMs...)
	}
	rootStatus := a.root
	a.mu.Unlock()

	rep := host.Inspect(cfgCopy.DataRoot)
	rep.AppleVirtualization = a.nativeVirtualizationStatus()
	if needsSetup || rootStatus.ReadOnly {
		rep.PendingHypervisorBoot = host.ReadPendingHypervisorBoot("", rep.WHPX)
	}
	runtimes, _ := rt.List(&cfgCopy)
	active, _ := rt.ResolveActive(&cfgCopy)
	// The poller's list (鈮?polledMaxAge old, and invalidated by wakePoll after
	// start/stop/delete) instead of another `reims-ctl list` per refresh.
	var listError string
	if !needsSetup && !rootStatus.ReadOnly && !migrating {
		var err error
		vms, err = a.polledVMs(context.Background())
		if err != nil {
			listError = host.RedactText(err.Error())
		}
	}

	opts := a.evaluateOptimizations(rep)

	a.mu.Lock()
	mgr := a.pluginMgr
	a.mu.Unlock()
	safeMode := a.launch.SafeMode
	crashDetected := false
	if mgr != nil {
		safeMode = mgr.SafeMode()
		crashDetected = mgr.CrashDetected()
	}

	guideMgr := a.getInstallGuideManager()
	installGuideEnabled := guideMgr != nil
	var activeGuides []string
	if guideMgr != nil {
		activeGuides = guideMgr.ActiveNames()
	}

	a.mu.Lock()
	quitMode := a.quitMode
	a.mu.Unlock()
	return AppState{
		QuitMode:            quitMode,
		Config:              &cfgCopy,
		Host:                rep,
		Optimizations:       opts,
		Runtimes:            runtimes,
		ActiveRuntime:       active,
		CanSuspend:          active != nil && active.Manifest.HasCapability("vm-suspend"),
		VMs:                 vms,
		VMListError:         listError,
		Transitions:         trCopy,
		PendingChanges:      pcCopy,
		ActiveGuides:        activeGuides,
		AgentSessions:       a.activeAgentSessions(),
		ProvisionReadyVMs:   a.provisionReadyVMKeys(),
		InstallGuideEnabled: installGuideEnabled,
		NeedsSetup:          needsSetup,
		DataRoot:            rootStatus,
		DataRootMessage:     dataRootMessage(i18n.EffectiveLocale(cfgCopy.Locale), rootStatus),
		AppVersion:          version.Version,
		CurrentAgentVersion: guesttools.CurrentAgentVersion,
		SafeMode:            safeMode,
		PluginCrashDetected: crashDetected,
		DetectedLocale:      string(i18n.DetectOSLocaleTag()),
		EffectiveLocale:     string(i18n.EffectiveLocale(cfgCopy.Locale)),
		MissingFontHint:     host.CheckMissingLocaleFontsForUI(string(i18n.EffectiveLocale(cfgCopy.Locale)), i18n.EffectiveLocale(cfgCopy.Locale)),

		RuntimeCaptureSupported: !needsSetup && !rootStatus.ReadOnly && !migrating && active != nil && runtimeAllowsCapture(*active),
	}
}

func (a *App) SetLocale(raw string) error {
	if err := a.setPreference(func(cfg *config.Config) { cfg.Locale = i18n.ParsePreference(raw) }); err != nil {
		return err
	}
	a.mu.Lock()
	eff := i18n.EffectiveLocale(a.cfg.Locale)
	mgr := a.pluginMgr
	a.mu.Unlock()
	if mgr != nil {
		mgr.NotifyLocaleChanged(eff)
	}
	a.emitStateChanged()
	return nil
}

func (a *App) SetAutoPinPCores(enabled bool) error {
	return a.setPreference(func(cfg *config.Config) { cfg.AutoPinPCores = enabled })
}

func (a *App) SetMinimizeToTray(enabled bool) error {
	return a.setPreference(func(cfg *config.Config) { cfg.MinimizeToTray = &enabled })
}

// SetAgentTakeoverPauseSec updates how long Agent input pauses after physical
// keyboard/mouse takeover on a VM window (0 = pause until manual Resume).
func (a *App) SetAgentTakeoverPauseSec(seconds int) error {
	if seconds < 0 {
		seconds = 0
	}
	if seconds > 300 {
		seconds = 300
	}
	v := seconds
	return a.setPreference(func(cfg *config.Config) { cfg.AgentTakeoverPauseSec = &v })
}

// showMainWindow restores and focuses the Wails window from the system tray.
func (a *App) showMainWindow() {
	if a.ctx == nil {
		return
	}
	a.setWindowHidden(false)
	wailsRuntime.WindowUnminimise(a.ctx)
	wailsRuntime.WindowShow(a.ctx)
	a.scheduleUIHealthProbe("window restore", 1500*time.Millisecond)
}

// RequestClose handles the custom titlebar close button: hides to system tray
// when MinimizeToTray is enabled, or quits the application otherwise.
func (a *App) RequestClose() {
	if a.ctx != nil {
		wailsRuntime.Quit(a.ctx) // beforeClose applies the window-close preference.
	}
}

func (a *App) PickDirectory(title string) (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

func (a *App) PickFile(title, pattern string) (string, error) {
	opts := wailsRuntime.OpenDialogOptions{Title: title}
	if pattern != "" {
		opts.Filters = []wailsRuntime.FileFilter{{DisplayName: pattern, Pattern: pattern}}
	}
	return wailsRuntime.OpenFileDialog(a.ctx, opts)
}

// Opens Windows Performance Options as administrator (one UAC prompt) for the
// processor scheduling choice. Declining the prompt is not an error.
func (a *App) OpenProcessorScheduling() error {
	a.emitLog("host", "Requesting Windows UAC to open Performance Options (processor scheduling)...")
	err := host.OpenPerformanceOptionsElevated()
	if errors.Is(err, host.ErrElevationDeclined) {
		a.emitLog("host", "UAC prompt declined; Performance Options not opened")
		return nil
	}
	return err
}
