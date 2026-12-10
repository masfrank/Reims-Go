import React, { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AppDialogs } from './components/AppDialogs'
import { AppMainView } from './components/AppMainView'
import { CommandPalette } from './components/CommandPalette'
import { DataRootReadOnly } from './components/DataRootReadOnly'
import { DiagnosticsExportDialog } from './components/DiagnosticsExportDialog'
import { GuestArt, hasGuestArt } from './components/GuestIcon'
import { CustomVMIconsBadge } from './components/IconCustomizerPopover'
import { LogPanel } from './components/LogPanel'
import {
  ABOUT_ID, HOST_ID, INSTALLERS_ID, OVERVIEW_ID, PAGE_IDS, PLUGINS_ID, SETTINGS_ID, Sidebar, TROUBLESHOOT_ID,
} from './components/Sidebar'
import { Titlebar } from './components/Titlebar'
import { UpdateCapsule } from './components/UpdateCapsule'
import { ApplicationMenu } from './macos/ApplicationMenu'
import { macOSMajor } from './macos/macosRelease'
import { OnlineRecoveryDialog } from './macos/OnlineRecoveryDialog'
import { VersionArt } from './macos/VersionArt'
import { buildFallbackChain, I18nKey, localeDir, parseAppError, resolveActiveLocale, setPluginLocales, t } from './i18n'
import { hasVisibleDialog } from './lib/dialogState'
import { guestFamilyOf, hasStambhaRuntime, isMacOSDriver, liveVMInfo, vmFeatures } from './lib/endpoints'
import { resolveFullscreenHotkey } from './lib/fullscreenHotkey'
import { isAppleSilicon, needsRuntimeSetup } from './lib/guestDrivers'
import { countHostAdvice } from './lib/hostAdvice'
import { pluginViewKey, type PluginViewRoute } from './lib/pluginViewRouter'
import { creatingVMTasks, isActiveInstallerTask } from './lib/tasks'
import { applyActiveLocaleFonts, applyActiveTheme, disposeActiveThemeAndLocaleFonts, notifyInteractiveThemeState } from './lib/themeEngine'
import type { TitleMenuProps } from './lib/titleMenu'
import type { UIStateSnapshot } from './lib/uiSdk'
import { useAppearance } from './lib/useAppearance'
import { useAppUpdate } from './lib/useAppUpdate'
import { useCreateVMFlow } from './lib/useCreateVMFlow'
import { useFileDrop } from './lib/useFileDrop'
import { useHostStreams } from './lib/useHostStreams'
import { usePluginViews } from './lib/usePluginViews'
import { useThemeEvents } from './lib/useThemeEvents'
import { useVMActions } from './lib/useVMActions'
import { useVMBusy } from './lib/useVMBusy'
import { readVMIconPrefs, type VMIconChoice, type VMIconsMap, writeVMIconPrefs } from './lib/vmIconPrefs'
import { vmRefKey } from './lib/vmRef'
import { AppState, Locale, Task, VMDetail, VMInfo, VMListItem, ViewContribution } from './types'
import { TooltipProvider } from './ui/controls'
import { ThemeDecorations, ThemeVisualsProvider } from './ui/themeVisuals'
import { Toaster, type ToastInput, useToasts } from './ui/toast'
import { api, DROP_NETWORK_VOLUMES_DENIED, events, WindowMinimise, WindowToggleMaximise } from './wails'

const Setup = lazy(() => import('./components/Setup').then((m) => ({ default: m.Setup })))
const InstallersPage = lazy(() => import('./macos/InstallersPage').then((m) => ({ default: m.InstallersPage })))
const PluginViewHost = lazy(() => import('./components/PluginViewHost').then((m) => ({ default: m.PluginViewHost })))

const nativeTitlebar = navigator.platform.startsWith('Mac')
const titleMenuPages = { installers: INSTALLERS_ID, plugins: PLUGINS_ID, host: HOST_ID, settings: SETTINGS_ID, about: ABOUT_ID }
const errText = (e: unknown) => parseAppError(e).summary

type HostDropAck = { status: string; error?: string }

export function showHostDropAck(
  ack: HostDropAck,
  locale: Locale,
  pushToast: (toast: ToastInput) => void,
  fail: (title: string, error: string) => void,
) {
  if (ack.status !== 'failed') return
  if (ack.error === DROP_NETWORK_VOLUMES_DENIED) {
    pushToast({ kind: 'error', title: t(locale, 'gtDropAccessLimited'), description: t(locale, 'gtDropAccessHint') })
    return
  }
  fail(t(locale, 'failDrop'), ack.error || '')
}

export const App: React.FC = () => {
  const [state, setState] = useState<AppState | null>(null)
  const [nativeMenuReady, setNativeMenuReady] = useState(false)
  const [selected, setSelectedPage] = useState<string>(OVERVIEW_ID)
  const [cmdPaletteOpen, setCmdPaletteOpen] = useState(false)
  const [vmIcons, setVMIcons] = useState<VMIconsMap>(() => readVMIconPrefs())
  const updateVMIcon = useCallback((refKey: string, choice: VMIconChoice | undefined) => {
    setVMIcons((prev) => {
      const next = { ...prev }
      if (choice) next[refKey] = choice
      else delete next[refKey]
      writeVMIconPrefs(next)
      return next
    })
  }, [])
  const [detail, setDetail] = useState<VMDetail | null>(null)
  const [detailStale, setDetailStale] = useState(false)
  const setFreshDetail = useCallback((d: VMDetail | null) => { setDetail(d); setDetailStale(false) }, [])
  const [vmInfoLoaded, setVMInfoLoaded] = useState<VMInfo | null>(null)
  const [detailRevision, setDetailRevision] = useState(0)
  const vmBusy = useVMBusy()
  const [loadError, setLoadError] = useState('')
  const [setupStage, setSetupStage] = useState<'folder' | 'runtime' | null>(null)

  const [sidebarOpen, setSidebarOpen] = useState<boolean>(() => {
    try { return localStorage.getItem('reims-go-sidebar') !== 'hidden' } catch (e) { console.warn('[app] read sidebar state failed:', e); return true }
  })
  const toggleSidebar = () => setSidebarOpen((open) => {
    try { localStorage.setItem('reims-go-sidebar', open ? 'hidden' : 'shown') } catch (e) { console.warn('[app] persist sidebar state failed:', e) }
    return !open
  })

  const toasts = useToasts()
  const pushToast = toasts.push
  const creatingNamesRef = useRef<Set<string>>(new Set())
  const stateReqSeqRef = useRef(0)
  const pendingSetupAdvanceRef = useRef(false)
  const setupDismissedRef = useRef(false)
  const pendingDetailReloadRef = useRef(false)
  const failGenericLabelRef = useRef('')
  const nativeHostRef = useRef(false)

  const refresh = useCallback(async (reloadDetail = false) => {
    if (reloadDetail) pendingDetailReloadRef.current = true
    const seq = ++stateReqSeqRef.current
    try {
      const s = await api.GetState()
      if (seq !== stateReqSeqRef.current) return
      setState(s)
      setLoadError('')
      setSelectedPage((cur) => {
        if (PAGE_IDS.includes(cur)) return cur
        if ((s.vms ?? []).some((v) => vmRefKey(v) === cur || v.name === cur)) return cur
        if (creatingNamesRef.current.has(cur)) return cur
        return OVERVIEW_ID
      })
      if (s.needs_setup) setupDismissedRef.current = false
      if (pendingSetupAdvanceRef.current) {
        pendingSetupAdvanceRef.current = false
        if (!setupDismissedRef.current) {
          setSetupStage(needsRuntimeSetup(s.host, !!s.active_runtime || hasStambhaRuntime(s.runtimes)) ? 'runtime' : null)
        }
      }
      if (pendingDetailReloadRef.current) {
        pendingDetailReloadRef.current = false
        setDetailRevision((revision) => revision + 1)
      }
    } catch (e) {
      if (seq !== stateReqSeqRef.current) return
      setLoadError(errText(e))
      if (pendingSetupAdvanceRef.current) {
        pendingSetupAdvanceRef.current = false
        console.warn('[app] GetState after setup failed:', e)
        failRef.current(failGenericLabelRef.current, e)
        if (!setupDismissedRef.current) setSetupStage(!nativeHostRef.current ? 'runtime' : null)
      }
    }
  }, [])

  const vms = state?.vms ?? []
  const vmsRef = useRef(vms)
  vmsRef.current = vms
  const findVM = useCallback(
    (ref: string | null | undefined) => (ref ? vms.find((v) => vmRefKey(v) === ref) ?? vms.find((v) => v.name === ref) : undefined),
    [vms],
  )
  const selectedVM = !PAGE_IDS.includes(selected) ? findVM(selected) : undefined
  const selectedIsMacOS = !!selectedVM && isMacOSDriver(selectedVM.driver_id)
  const selectedTransition = state?.transitions[selectedVM ? vmRefKey(selectedVM) : '']
  const effectiveState = selectedVM ? (state?.transitions[vmRefKey(selectedVM)] ?? selectedVM.state) : ''
  const pending = selectedVM ? (state?.pending_changes[vmRefKey(selectedVM)] ?? []) : []

  const [themeAppearanceCap, setThemeAppearanceCap] = useState<'light' | 'dark' | 'both'>('both')
  const { theme, themeMode, canLight, canDark, setThemeMode, reducedMotion } = useAppearance(themeAppearanceCap)
  const [resolvedLocale, setResolvedLocale] = useState<Locale>('zh-CN')
  const locale = resolvedLocale
  const dir = localeDir(locale)
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  failGenericLabelRef.current = tr('failGeneric')

  const bumpThemeRevisionRef = useRef<() => void>(() => {})
  const failRef = useRef<(title: string, error: unknown) => void>(() => {})
  const streams = useHostStreams({
    locale,
    vms,
    selectedVM,
    refresh,
    bumpThemeRevision: useCallback(() => bumpThemeRevisionRef.current(), []),
    pushToast,
    onHostDropAck: (ack) => showHostDropAck(ack, locale, pushToast, (title, err) => failRef.current(title, err)),
  })
  const fail = streams.fail
  failRef.current = fail

  const pv = usePluginViews({
    state, vms, selected, selectedVM, theme, locale,
    pageIDs: PAGE_IDS, settingsPageID: SETTINGS_ID, setSelectedPage, findVM,
    onOpenError: (error) => fail(tr('open'), error),
  })
  const { pluginUI, activeThemePayload, bumpThemeRevision, resetViews } = pv
  bumpThemeRevisionRef.current = bumpThemeRevision
  const setSelected = useCallback((id: string) => { resetViews(); setSelectedPage(id) }, [resetViews])

  const lastPluginLocalesRef = useRef<typeof pluginUI>(undefined)
  if (lastPluginLocalesRef.current !== pluginUI) {
    lastPluginLocalesRef.current = pluginUI
    setPluginLocales(pluginUI?.locales)
  }
  const computedLocale: Locale = resolveActiveLocale(state?.config.locale, pluginUI?.locales, state?.detected_locale)
  if (computedLocale !== resolvedLocale) setResolvedLocale(computedLocale)

  const activeThemeContrib = activeThemePayload?.theme
    ?? (pluginUI?.themes ?? []).find((th) => th.id === (activeThemePayload?.theme_id || 'builtin.theme.default'))
    ?? null
  const nextAppearanceCap: 'light' | 'dark' | 'both' =
    pluginUI === null ? 'both'
    : activeThemeContrib
      ? (activeThemeContrib.appearance === 'light' || activeThemeContrib.appearance === 'dark' ? activeThemeContrib.appearance : 'both')
      : 'light'
  if (nextAppearanceCap !== themeAppearanceCap) setThemeAppearanceCap(nextAppearanceCap)

  useEffect(() => {
    if (!selectedVM || !selectedIsMacOS) { setDetail(null); setDetailStale(false); return }
    setDetail((prev) => { if (prev?.name !== selectedVM.name) setDetailStale(false); return prev?.name === selectedVM.name ? prev : null })
    let live = true
    api.GetVMDetail(selectedVM.name)
      .then((d) => { if (live) { setDetail(d); setDetailStale(false) } })
      .catch((e) => {
        console.warn('[app] GetVMDetail failed:', selectedVM.name, e)
        if (live) { setDetail((prev) => (prev?.name === selectedVM.name ? prev : null)); setDetailStale(true) }
      })
    return () => { live = false }
  }, [selectedVM?.name, selectedVM?.driver_id, selectedVM?.state, selectedTransition, selectedIsMacOS, detailRevision, state?.active_runtime?.commit, state?.runtime_capture_supported])

  useEffect(() => {
    if (!selectedVM || selectedIsMacOS) { setVMInfoLoaded(null); return }
    setVMInfoLoaded((prev) => (prev?.name === selectedVM.name && (prev.driver_id ?? '') === (selectedVM.driver_id ?? '') ? prev : null))
    let live = true
    api.GetVMInfo(selectedVM.driver_id ?? '', selectedVM.name)
      .then((info) => { if (live) setVMInfoLoaded(info) })
      .catch((e) => { console.warn('[app] GetVMInfo failed:', selectedVM.name, e); if (live) setVMInfoLoaded(null) })
    return () => { live = false }
  }, [selectedVM?.name, selectedVM?.driver_id, selectedVM?.state, selectedTransition, selectedIsMacOS, detailRevision])

  const matchedDetail = detail && selectedVM && selectedIsMacOS && detail.name === selectedVM.name ? detail : null
  const freshDetail = !detailStale ? matchedDetail : null
  const vmInfo = selectedVM && !selectedIsMacOS ? liveVMInfo(selectedVM, vmInfoLoaded) : null
  const selectedFeatures = vmFeatures(selectedVM)
  const fixedModeSupported = state?.active_runtime?.manifest.capabilities?.some((c) => c.trim().toLowerCase() === 'display-fixed-mode') ?? false
  const diskCacheSupported = state?.active_runtime?.manifest.capabilities?.some((c) => c.trim().toLowerCase() === 'win32-native-aio') ?? false
  const aspectLockSupported = state?.active_runtime?.manifest.capabilities?.some((c) => c.trim().toLowerCase() === 'window-aspect-lock') ?? false
  const stambhaAvailable = hasStambhaRuntime(state?.runtimes)
  const nativeHost = isAppleSilicon(state?.host)
  nativeHostRef.current = nativeHost
  const hostReady = !!state && (nativeHost ? !!state.host.apple_virtualization?.ready : state.host.whpx === 'ready' && (!!state.active_runtime || stambhaAvailable))
  const canSuspend = state?.can_suspend ?? false
  const canSuspendVM = (vm: VMListItem | undefined) => {
    const f = vmFeatures(vm)
    return f.macos ? canSuspend : f.suspend
  }
  const fullscreenHotkey = state?.config.fullscreen_hotkey_enabled ? resolveFullscreenHotkey(state.config.fullscreen_hotkey) : undefined
  const showSetup = !!state && (state.needs_setup || (!nativeHost && setupStage === 'runtime'))
  const showReadOnly = !!state && !showSetup && !!state.data_root_status?.read_only

  const actions = useVMActions({
    state, vms, selected, selectedVM, locale, showReadOnly, vmBusy,
    canSuspendVM, findVM, setSelected, setDetail: setFreshDetail, refresh, pushToast, fail,
  })
  const wizard = useCreateVMFlow({
    state, locale, selected, hostPageID: HOST_ID, stambhaAvailable, fixedModeSupported,
    setSelected, setDetail: setFreshDetail, setShowSettings: actions.setShowSettings,
    onTrackPendingCreate: (name) => { creatingNamesRef.current.add(name) },
    refresh, pushToast, fail,
  })

  const existingVMNames = new Set(vms.map((v) => v.name))
  const creatingTasks = creatingVMTasks(streams.taskMap, existingVMNames)
  const creatingByName = new Map(creatingTasks.map((t) => [t.subject, t]))
  const creatingItems: { name: string; task?: Task }[] = [
    ...creatingTasks.map((t) => ({ name: t.subject, task: t })),
    ...wizard.pendingCreates.filter((name) => !existingVMNames.has(name) && !creatingByName.has(name)).map((name) => ({ name })),
  ]
  creatingNamesRef.current = new Set(creatingItems.map((item) => item.name))
  const runningVMCount = vms.filter((v) => (state?.transitions[vmRefKey(v)] ?? v.state) === 'running').length
  const selectedCreating = !selectedVM && !PAGE_IDS.includes(selected) ? creatingItems.find((item) => item.name === selected) : undefined

  const [displayNames, setDisplayNames] = useState<Record<string, string>>({})
  const [releases, setReleases] = useState<Record<string, string>>({})
  const vmRefsKey = vms.map((v) => vmRefKey(v)).join('|')
  useEffect(() => {
    let live = true
    for (const vm of vms) {
      const key = vmRefKey(vm)
      api.GetVMNote(vm.driver_id ?? '', vm.name)
        .then((n) => { if (live) setDisplayNames((m) => ({ ...m, [key]: (n ?? '').trim() })) })
        .catch((e) => console.warn('[app] GetVMNote failed:', key, e))
      if (isMacOSDriver(vm.driver_id)) {
        api.GetVMMacOS(vm.name)
          .then((r) => { if (live) setReleases((m) => ({ ...m, [key]: (r ?? '').trim() })) })
          .catch((e) => console.warn('[app] GetVMMacOS failed:', key, e))
      }
    }
    return () => { live = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [vmRefsKey])

  const macosMajors: Record<string, number | null> = {}
  for (const vm of vms) {
    const key = vmRefKey(vm)
    macosMajors[key] = isMacOSDriver(vm.driver_id) ? macOSMajor(releases[key], vm.name, displayNames[key]) : null
  }

  useEffect(() => {
    const html = document.documentElement
    html.lang = locale === 'en-XA' ? 'en' : locale
    html.dir = dir
    html.dataset.locale = locale
    const chain = buildFallbackChain(locale, pluginUI?.locales)
    const fontPack = chain.map((step) => pluginUI?.locales?.find((p) => p.locale === step)).find((p) => p?.fonts && p.fonts.length > 0)
    applyActiveLocaleFonts(fontPack?.fonts)
  }, [locale, dir, pluginUI?.locales])
  useEffect(() => () => { disposeActiveThemeAndLocaleFonts() }, [])

  const update = useAppUpdate({ ready: !!state, tasks: streams.taskMap, runningVMCount, onError: (e) => fail(tr('updateFailed'), e) })
  const appChannelSeqRef = useRef(0)
  const appChannelPendingRef = useRef<'stable' | 'alpha' | 'dev' | null>(null)
  const appChannelFlushRef = useRef<Promise<void> | null>(null)
  const appUpdateChannel = state?.config.app_update_channel === 'alpha' || state?.config.app_update_channel === 'dev' ? state.config.app_update_channel : 'stable'
  const setAppUpdateChannel = async (ch: 'stable' | 'alpha' | 'dev') => {
    const seq = ++appChannelSeqRef.current
    setState((prev) => (prev ? { ...prev, config: { ...prev.config, app_update_channel: ch } } : prev))
    appChannelPendingRef.current = ch
    if (!appChannelFlushRef.current) {
      appChannelFlushRef.current = (async () => {
        while (appChannelPendingRef.current !== null) {
          const target = appChannelPendingRef.current
          appChannelPendingRef.current = null
          await api.SetAppUpdateChannel(target)
        }
      })().finally(() => { appChannelFlushRef.current = null })
    }
    try { await appChannelFlushRef.current } catch (e) {
      if (appChannelSeqRef.current === seq) { appChannelPendingRef.current = null; void refresh(); throw e }
      return
    }
    if (appChannelSeqRef.current !== seq) return
    await update.recheck(false)
    if (appChannelSeqRef.current === seq) void refresh()
  }

  useEffect(() => {
    const v = state?.app_version
    if (!v || pluginUI === null) return
    try {
      const last = localStorage.getItem('reims-go-last-version')
      if (last && last !== v) pushToast({ kind: 'ok', title: tr('updateDoneToast', { v }) })
      localStorage.setItem('reims-go-last-version', v)
    } catch (e) { console.warn('[app] track last app version failed:', e) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state?.app_version, pluginUI !== null])

  const installRuntime = (commit: string) => { api.InstallRuntimeOnline(commit).catch((e) => fail(tr('failRuntime'), e)) }
  const setChannel = (alpha: boolean) => { api.SetRuntimeChannel(alpha ? 'alpha' : 'stable').then(() => refresh()).catch((e) => fail(tr('failGeneric'), e)) }
  const cancelTask = (id: string) => { api.CancelTask(id).catch((e) => fail(tr('failGeneric'), e)) }
  const importRuntime = async () => {
    try {
      const file = await api.PickFile(tr('importRuntime'), '*.tar.zst;*.zip')
      if (!file) return
      await api.InstallRuntimeArchive(file)
      await refresh()
    } catch (e) {
      if (parseAppError(e).code === 'E_RUNTIME_ACTIVATION') await refresh()
      fail(tr('failRuntime'), e)
    }
  }
  const folderDone = async () => {
    if (!setupDismissedRef.current) pendingSetupAdvanceRef.current = true
    await refresh()
  }

  const currentView = showSetup ? 'setup' : pv.activePluginRoute?.location === 'sidebar' ? 'plugins' : pv.activePluginRoute?.location === 'settings' ? 'settings' : pv.activePluginRoute?.location === 'vm.tab' ? 'vm' : selected === HOST_ID ? 'host' : selected === INSTALLERS_ID ? 'installers' : selected === PLUGINS_ID ? 'plugins' : selected === SETTINGS_ID ? 'settings' : selected === ABOUT_ID ? 'about' : 'vm'
  const isBusyAny = Object.keys(vmBusy.busy).length > 0 || streams.runningTasks > 0
  const hasAnyError = streams.unseenErrors > 0 || !!loadError
  const uiStateSnap: UIStateSnapshot = {
    appearance: theme, motion: reducedMotion ? 'reduced' : 'full', locale, dir, view: currentView,
    vmName: selectedVM?.name ?? '', vmState: effectiveState, busy: isBusyAny, hasError: hasAnyError,
    sidebarCollapsed: !sidebarOpen, safeMode: !!state?.safe_mode,
    vms: vms.map((v) => ({ name: v.name, state: state?.transitions[vmRefKey(v)] ?? v.state })),
  }
  const uiStateRef = useRef<UIStateSnapshot>(uiStateSnap)
  uiStateRef.current = uiStateSnap
  useEffect(() => {
    const el = document.documentElement
    el.dataset.view = currentView
    el.dataset.vmState = effectiveState || 'none'
    el.dataset.busy = String(isBusyAny)
    el.dataset.hasError = String(hasAnyError)
    el.dataset.sidebarCollapsed = String(!sidebarOpen)
    el.dataset.safeMode = String(!!state?.safe_mode)
    notifyInteractiveThemeState(uiStateRef.current)
  }, [currentView, effectiveState, isBusyAny, hasAnyError, sidebarOpen, state?.safe_mode, locale, dir, theme, reducedMotion])

  useThemeEvents({ view: currentView, selectedVM: selectedVM ? vmRefKey(selectedVM) : '', vms, transitions: state?.transitions, tasks: streams.taskMap })
  useEffect(() => {
    void applyActiveTheme(activeThemePayload, theme, () => uiStateRef.current, {
      toggleSidebar,
      openSettings: () => setSelected(SETTINGS_ID),
      focusVMWindow: (vmName) => {
        const vm = vmsRef.current.find((v) => vmRefKey(v) === vmName) ?? vmsRef.current.find((v) => v.name === vmName)
        void api.FocusVMWindow(vm?.driver_id ?? '', vm?.name ?? vmName).catch((e) => console.warn('[theme] FocusVMWindow failed:', vmName, e))
      },
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeThemePayload, theme])

  const copy = async (text: string) => {
    try { await navigator.clipboard.writeText(text); pushToast({ kind: 'ok', title: tr('toastCopied') }) }
    catch (e) { fail(tr('failGeneric'), e) }
  }
  const setLang = async (l: Locale) => { await api.SetLocale(l); void refresh() }

  const navigateHost = (target: { page?: string; vm?: string }) => {
    if (target.vm) {
      const vm = findVM(target.vm)
      if (!vm) throw new Error(`Unknown VM: ${target.vm}`)
      setSelected(vmRefKey(vm))
      return
    }
    const pages: Record<string, string> = { host: HOST_ID, images: INSTALLERS_ID, plugins: PLUGINS_ID, settings: SETTINGS_ID, about: ABOUT_ID }
    const page = pages[target.page ?? '']
    if (!page) throw new Error(`Unknown page: ${target.page}`)
    setSelected(page)
  }

  const renderPluginView = (route: PluginViewRoute, view: ViewContribution, dialog = false) => (
    <Suspense key={`${pluginViewKey(route)}:${route.vm ?? ''}:${dialog ? 'dialog' : 'page'}`} fallback={null}>
      <PluginViewHost
        view={view} locale={locale} appearance={theme} assetToken={pluginUI?.asset_token ?? ''}
        vm={route.vm} dialog={dialog} metadata={pv.pluginViewMeta[pluginViewKey(route)]}
        onMetadata={(metadata) => pv.updateViewMetadata(view, metadata)}
        onOpenView={pv.openView} onCloseView={dialog ? () => pv.closeDialog(route) : pv.closeView}
        onNavigate={navigateHost}
      />
    </Suspense>
  )

  const shortcutRef = useRef<(e: KeyboardEvent) => void>(() => {})
  const appDialogOpen = showSetup || showReadOnly || wizard.showWizard || actions.showSettings || cmdPaletteOpen || actions.affinityTarget || actions.deleteTarget ||
    actions.discardSuspendTarget || actions.sendTextTarget || actions.cloneSource || actions.onlineRecoveryTarget || actions.diagResult || update.confirming ||
    streams.closeDownloadsOpen || streams.elevationQueue.length > 0 || streams.confirmQueue.length > 0
  shortcutRef.current = (e: KeyboardEvent) => {
    if (!e.ctrlKey || e.altKey || e.metaKey) return
    const k = e.key.toLowerCase()
    if (k === 'k' && !showSetup && !showReadOnly) { e.preventDefault(); setCmdPaletteOpen((open) => !open); return }
    if (appDialogOpen || hasVisibleDialog()) return
    if (k === 'n') { e.preventDefault(); void wizard.openWizard() }
    else if (k === ',' && !showSetup && !showReadOnly) { e.preventDefault(); setSelected(SETTINGS_ID) }
    else if (k === 'l') { e.preventDefault(); streams.toggleLogs() }
    else if (k === 'b' && !showSetup) { e.preventDefault(); toggleSidebar() }
    else if (k === 'enter' && selectedVM && !e.shiftKey) { e.preventDefault(); actions.primaryAction(vmRefKey(selectedVM)) }
  }
  useEffect(() => {
    const h = (e: KeyboardEvent) => shortcutRef.current(e)
    window.addEventListener('keydown', h)
    return () => window.removeEventListener('keydown', h)
  }, [])

  const openWizardRef = useRef(wizard.openWizard)
  openWizardRef.current = wizard.openWizard
  useEffect(() => {
    const offSelect = events.onTraySelectVM((name) => { setSelected(name) })
    const offNew = events.onTrayNewVM(() => { void openWizardRef.current() })
    const offDiscard = events.onTrayDiscardSuspend((name) => { setSelected(name); actions.setDiscardSuspendTarget(name) })
    return () => { offSelect(); offNew(); offDiscard() }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [setSelected])

  const dropping = useFileDrop(!!selectedVM && !!matchedDetail && !matchedDetail.has_installer && !matchedDetail.recovery_mode, (paths) => {
    if (!selectedVM) return
    api.DeliverPathsToGuest(selectedVM.name, paths)
      .then((delivered) => {
        if (!delivered || delivered.length === 0) return
        pushToast({ kind: 'ok', title: delivered.length === 1 ? tr('toastFileDelivered', { name: delivered[0] }) : tr('toastFilesDelivered', { n: delivered.length }) })
      })
      .catch((e) => fail(tr('failGuestTools'), e))
  })

  const workspaceReady = !!state && !showSetup && !showReadOnly
  const openVMSettings = () => {
    if (effectiveState === 'suspended') return
    if (freshDetail) { actions.setShowSettings(true); return }
    if (detailStale) { setDetailRevision((r) => r + 1); pushToast({ kind: 'error', title: tr('failGeneric') }) }
  }
  const titleMenuProps: TitleMenuProps = {
    locale, sidebarOpen, logsOpen: streams.logsOpen, themeMode, canLight, canDark, fullscreenHotkey,
    vm: selectedVM ? {
      name: selectedVM.name, driver_id: selectedVM.driver_id, state: effectiveState,
      busy: vmRefKey(selectedVM) in vmBusy.busy, graphics: matchedDetail?.graphics,
      canSuspend: canSuspendVM(selectedVM), features: selectedFeatures,
    } : null,
    appVersion: state?.app_version,
    onToggleSidebar: toggleSidebar, onToggleLogs: streams.toggleLogs, onThemeMode: setThemeMode,
    onNewVM: wizard.openWizard, onVMAction: actions.onVMAction,
    onVMSettings: openVMSettings,
    onVMDelete: () => { if (selectedVM) actions.setDeleteTarget(vmRefKey(selectedVM)) },
    onNavigate: (page) => setSelected(titleMenuPages[page]),
    onOpenURL: (url) => { api.OpenURL(url).catch((e) => fail(tr('failGeneric'), e)) },
  }

  const hostAdviceCount = useMemo(() => countHostAdvice(state, hostReady), [state, hostReady])
  const isEmptyOverview = workspaceReady && selected === OVERVIEW_ID && vms.length === 0 && creatingItems.length === 0
  const sidebarSelected = pv.activePluginRoute?.location === 'sidebar' ? `__plugin_view__:${pluginViewKey(pv.activePluginRoute)}` : selected

  const renderVMIconNode = useCallback((vm: VMListItem, size: number) => {
    const key = vmRefKey(vm)
    const custom = vmIcons[key]
    if (custom) return <CustomVMIconsBadge choice={custom} size={size} />
    const family = guestFamilyOf(vm)
    if (hasGuestArt(family)) return <GuestArt family={family} shape="tile" />
    return <VersionArt shape="tile" major={macosMajors[key] ?? null} name={displayNames[key] || vm.name} />
  }, [vmIcons, macosMajors, displayNames])

  const renderVMScreenNode = useCallback((vm: VMListItem) => {
    const key = vmRefKey(vm)
    const family = guestFamilyOf(vm)
    if (hasGuestArt(family)) return <GuestArt family={family} shape="screen" className="vm-screen-art" />
    return <VersionArt shape="screen" className="vm-screen-art" major={macosMajors[key] ?? null} name={displayNames[key] || vm.name} />
  }, [macosMajors, displayNames])

  return (
    <ThemeVisualsProvider payload={activeThemePayload}>
    <TooltipProvider>
      {nativeTitlebar && <ApplicationMenu props={titleMenuProps} onReady={setNativeMenuReady} state={{
        workspaceReady, dialogOpen: workspaceReady && (!!appDialogOpen || pv.pluginViewState.dialogs.length > 0),
        selectedVMKey: selectedVM && vmRefKey(selectedVM), vmSettingsReady: !!freshDetail,
      }} />}
      <div className="app-shell rg-p-shell">
        <div className="rg-layer rg-layer-background" data-rg-layer="layer.background" aria-hidden="true" />
        <Titlebar
          locale={locale} workspaceReady={workspaceReady} nativeTitlebar={nativeTitlebar}
          nativeMenuReady={nativeMenuReady} titleMenuProps={titleMenuProps}
          theme={theme} canLight={canLight} canDark={canDark}
          onThemeToggle={() => setThemeMode(theme === 'light' ? 'dark' : 'light')}
          onOpenCommandPalette={() => setCmdPaletteOpen(true)}
          onMinimize={() => WindowMinimise()} onToggleMaximize={() => WindowToggleMaximise()}
          onClose={() => api.RequestClose()}
        />

        {state?.safe_mode && (
          <div className="safe-mode-banner" role="status">
            <span>{tr('safeModeBanner')}</span>
            <button type="button" className="link-btn" onClick={() => setSelected(PLUGINS_ID)}>{tr('safeModeManagePlugins')}</button>
          </div>
        )}

        {showSetup && state ? (
          <Suspense fallback={null}>
            <Setup
              locale={locale} locales={pluginUI?.locales} state={state}
              stage={state.needs_setup ? 'folder' : 'runtime'} runtimeTask={streams.runtimeTask}
              onLocale={setLang} onPluginsChanged={bumpThemeRevision} onFolderDone={folderDone}
              onFinish={() => { setupDismissedRef.current = true; pendingSetupAdvanceRef.current = false; setSetupStage(null) }} onError={fail} onChannel={setChannel}
              onInstallRuntime={installRuntime} onCancelTask={cancelTask} onImportRuntime={importRuntime}
            />
          </Suspense>
        ) : showReadOnly && state ? (
          <DataRootReadOnly locale={locale} status={state.data_root_status} message={state.data_root_message ?? ''} onChanged={() => { void refresh() }} onError={fail} />
        ) : (
          <div className={`workspace rg-p-workspace${sidebarOpen ? '' : ' sidebar-hidden'}`}>
            {sidebarOpen && <div className="sidebar-backdrop" aria-hidden="true" onClick={toggleSidebar} />}
            <Sidebar
              locale={locale} vms={vms} transitions={state?.transitions ?? {}} busyActions={vmBusy.busy}
              selected={sidebarSelected} hostReady={hostReady} hostAdviceCount={hostAdviceCount} canSuspend={canSuspend}
              onSelect={(id) => {
                if (id.startsWith('__plugin_view__:')) {
                  const item = pv.sidebarPluginViews.find((entry) => entry.id === id)
                  if (item) pv.openViewFromClick(item.view)
                } else setSelected(id)
                if (sidebarOpen && window.matchMedia('(max-width: 768px)').matches) toggleSidebar()
              }}
              displayNames={displayNames} macosMajors={macosMajors} vmIcons={vmIcons}
              onActivate={actions.primaryAction} onNew={wizard.openWizard}
              onVMContextAction={actions.onSidebarContextAction}
              downloading={Object.values(streams.taskMap).some(isActiveInstallerTask)}
              safeMode={state?.safe_mode} updateDot={!!update.info?.has_update}
              pluginViews={pv.sidebarPluginViews} agentSessions={state?.agent_sessions}
              creatingVMs={creatingItems.map((item) => ({ name: item.name, percent: item.task?.percent ?? -1 }))}
              updateCard={update.shown ? (
                <UpdateCapsule
                  locale={locale} phase={update.installing ? 'ready' : update.phase}
                  latest={update.info?.latest ?? ''} task={update.task}
                  onOpen={() => setSelected(ABOUT_ID)} onDownload={update.download}
                  onCancel={() => { if (update.task) cancelTask(update.task.id) }}
                  onInstall={update.install} onDismiss={update.dismiss}
                />
              ) : null}
            />

            <AppMainView
              state={state} loadError={loadError} locale={locale} theme={theme} themeMode={themeMode}
              canLight={canLight} canDark={canDark} selected={selected} vms={vms} selectedVM={selectedVM}
              selectedIsMacOS={selectedIsMacOS} selectedCreating={selectedCreating}
              effectiveState={effectiveState} detail={matchedDetail} detailStale={detailStale} vmInfo={vmInfo} pending={pending}
              fixedModeSupported={fixedModeSupported} hostReady={hostReady} canSuspendVM={canSuspendVM}
              busyActions={vmBusy.busy} diagExporting={actions.diagExporting}
              displayNames={displayNames} macosMajors={macosMajors} vmIcons={vmIcons}
              logLines={streams.logLines} tasks={Object.values(streams.taskMap)} runtimeTask={streams.runtimeTask}
              pluginUI={pluginUI} activePluginRoute={pv.activePluginRoute} activePluginView={pv.activePluginView}
              pluginViewMeta={pv.pluginViewMeta} vmTabViews={pv.vmTabViews}
              settingsPluginViews={pv.settingsPluginViews} autoInstallers={pv.autoInstallers}
              fullscreenHotkey={fullscreenHotkey} dropping={dropping}
              appUpdateChannel={appUpdateChannel} updateInfo={update.info} updatePhase={update.phase}
              updateTask={update.task} updateInstalling={update.installing}
              overviewHeroArt={<VersionArt shape="tile" major={26} name="macOS" />}
              renderVMIcon={renderVMIconNode} renderVMScreenArt={renderVMScreenNode}
              renderNativeInstallerSource={(nativeId, opts) => (
                nativeId === 'macos' && state ? (
                  <Suspense fallback={null}>
                    <InstallersPage
                      locale={locale} host={state.host} tasks={Object.values(streams.taskMap)}
                      refreshSignal={opts.refreshSignal} onBusyChange={opts.onBusyChange}
                      onCreateWithInstaller={wizard.openWizardWithInstaller}
                      onError={fail} onToast={(title) => pushToast({ kind: 'ok', title })}
                    />
                  </Suspense>
                ) : null
              )}
              renderPluginView={renderPluginView}
              onSelect={setSelected} onOpenView={pv.openView} onOpenViewFromClick={pv.openViewFromClick}
              onCloseView={pv.closeView} onNavigateHost={navigateHost}
              onRefresh={refresh} onThemeChanged={bumpThemeRevision} onThemeMode={setThemeMode}
              onSetLocale={setLang} onCancelTask={cancelTask}
              onOpenLogs={(tab) => { streams.openLogs(tab); if (tab === 'serial') void streams.loadVMLog(true) }}
              onPrimaryVM={actions.primaryAction} onSidebarContextAction={actions.onSidebarContextAction}
              onNewVM={() => void wizard.openWizard()} onExportDiagnostics={() => { void actions.handleExportDiagnostics() }}
              onDisplayNameSaved={(refKey, n) => setDisplayNames((m) => ({ ...m, [refKey]: n }))}
              onVMIconChange={updateVMIcon} onVMAction={actions.onVMAction}
              onPluginCommand={(pluginID, command, title) => {
                if (!selectedVM) return
                void actions.runVMAction(vmRefKey(selectedVM), 'pluginCommand', async () => {
                  await api.InvokePluginCommand(pluginID, command, { vm: selectedVM.name })
                }, title)
              }}
              onOpenSettings={openVMSettings}
              onRetryDetail={() => setDetailRevision((r) => r + 1)}
              onOpenAffinity={actions.setAffinityTarget} onDeleteVM={actions.setDeleteTarget}
              onCopy={copy}
              onTypeText={(refKey, driverID, name, text) => { void actions.typeInto(refKey, () => api.TypeText(driverID, name, text)) }}
              onAppUpdateChannel={setAppUpdateChannel} onAppUpdate={update.setInfo}
              onDownloadUpdate={update.download} onInstallUpdate={update.install}
              onChannel={setChannel} onInstallRuntime={installRuntime} onImportRuntime={importRuntime}
              onToast={pushToast} onError={fail}
            />
          </div>
        )}

        {!showSetup && (!isEmptyOverview || streams.logsOpen) && (
          <LogPanel
            resetRequest={streams.logResetRequest} locale={locale} open={streams.logsOpen} onToggle={streams.toggleLogs}
            tab={selectedVM ? streams.logTab : 'app'}
            onTab={(tab) => { streams.setLogTab(tab); if (tab === 'serial') void streams.loadVMLog(true); if (tab === 'qemu') void streams.loadVMLog(false) }}
            lines={streams.logLines} unseenErrors={streams.unseenErrors} onClear={streams.clearLogs}
            serialText={streams.serialLog} qemuText={streams.qemuLog} showSerial={!!selectedVM}
            onRefreshSerial={() => { void streams.loadVMLog(true) }} onRefreshQemu={() => { void streams.loadVMLog(false) }}
            task={streams.activeTask} runningTasks={streams.runningTasks} onCancelTask={cancelTask}
            host={state?.host} runningVMs={runningVMCount} onCopy={copy}
            onExportDiagnostics={showReadOnly ? undefined : () => { void actions.handleExportDiagnostics() }}
            exportingDiagnostics={actions.diagExporting} hostReady={hostReady}
            onOpenHost={() => setSelected(HOST_ID)}
          />
        )}

        <AppDialogs
          locale={locale} state={state} detail={matchedDetail} selectedVM={selectedVM} selectedIsMacOS={selectedIsMacOS}
          effectiveState={effectiveState} fixedModeSupported={fixedModeSupported}
          diskCacheSupported={diskCacheSupported} aspectLockSupported={aspectLockSupported}
          runningVMCount={runningVMCount} tasks={Object.values(streams.taskMap)} displayNames={displayNames}
          showWizard={wizard.showWizard} wizardDraft={wizard.wizardDraft}
          autoInstallers={pv.autoInstallers} wizardDrivers={wizard.wizardDrivers}
          onCloseWizard={wizard.closeWizard}
          onDriverCreated={(driverID, name) => {
            pushToast({ kind: 'ok', title: tr('toastCreated', { name }) })
            void refresh().then(() => setSelected(vmRefKey({ driver_id: driverID, name })))
          }}
          onSubmitCreate={wizard.submitCreate}
          showSettings={actions.showSettings} onCloseSettings={() => actions.setShowSettings(false)}
          onSavedSettings={(immediate) => {
            actions.setShowSettings(false)
            pushToast({ kind: 'ok', title: tr(effectiveState === 'running' && !immediate ? 'toastSavedNextStart' : 'toastSaved') })
            void refresh()
          }}
          affinityTarget={actions.affinityTarget} affinityVersion={actions.affinityVersion}
          onOpenAffinity={actions.setAffinityTarget} onCloseAffinity={() => actions.setAffinityTarget(null)}
          onAffinityApplied={(st) => {
            actions.setAffinityTarget(null)
            actions.setAffinityVersion((v) => v + 1)
            const count = st.effective_cpus?.length ?? 0
            const mask = st.live_mask_hex || st.effective_mask_hex || '0x0'
            pushToast({ kind: 'ok', title: st.running ? tr('toastAffinityApplied', { count, mask }) : tr('toastAffinitySaved') })
            void refresh()
          }}
          updateConfirming={update.confirming} updateLatest={update.info?.latest ?? ''}
          onCancelInstallUpdate={() => update.cancelInstall()} onConfirmInstallUpdate={update.confirmInstall}
          deleteTarget={actions.deleteTarget} onCancelDelete={() => actions.setDeleteTarget(null)} onConfirmDelete={actions.confirmDelete}
          closeDownloadsOpen={streams.closeDownloadsOpen} onCancelCloseDownloads={() => streams.setCloseDownloadsOpen(false)}
          elevationQueue={streams.elevationQueue} onResolveElevation={streams.resolveElevation}
          confirmQueue={streams.confirmQueue} onResolveConfirm={streams.resolveConfirm}
          discardSuspendTarget={actions.discardSuspendTarget}
          onCancelDiscardSuspend={() => actions.setDiscardSuspendTarget(null)} onConfirmDiscardSuspend={actions.confirmDiscardSuspend}
          cloneSource={actions.cloneSource} onCancelClone={() => actions.setCloneSource(null)} onConfirmClone={actions.confirmClone}
          sendTextTarget={actions.sendTextTarget} onCancelSendText={() => actions.setSendTextTarget(null)}
          onConfirmSendText={(key, driverID, name, text) => {
            actions.setSendTextTarget(null)
            void actions.typeInto(key, () => api.TypeText(driverID, name, text))
          }}
          pluginDialogs={pv.pluginViewState.dialogs} findRouteView={pv.findRouteView}
          renderPluginView={renderPluginView} findVM={findVM}
          onCopy={copy} onRefresh={refresh} onToast={pushToast}
        />

        {actions.onlineRecoveryTarget && (
          <OnlineRecoveryDialog locale={locale} name={actions.onlineRecoveryTarget} onCancel={() => actions.setOnlineRecoveryTarget(null)} onConfirm={actions.confirmOnlineRecovery} />
        )}

        {actions.diagResult && (
          <DiagnosticsExportDialog
            locale={locale} result={actions.diagResult}
            copyingFile={actions.diagCopyingFile} revealingFile={actions.diagRevealingFile}
            onCopyFile={() => { void actions.handleCopyDiagnosticsFile() }}
            onRevealFile={() => { void actions.handleRevealDiagnosticsFile() }}
            onCopySummary={() => { if (actions.diagResult?.summary_text) void copy(actions.diagResult.summary_text) }}
            onClose={() => actions.setDiagResult(null)}
          />
        )}

        <CommandPalette
          open={cmdPaletteOpen} onOpenChange={setCmdPaletteOpen} locale={locale} theme={theme}
          canToggleTheme={canLight && canDark} vms={vms} transitions={state?.transitions ?? {}}
          displayNames={displayNames} selectedVM={selectedVM} hostAdviceCount={hostAdviceCount}
          renderVMIcon={renderVMIconNode}
          onSelectOverview={() => setSelected(OVERVIEW_ID)} onSelectVM={(key) => setSelected(key)}
          onPrimaryVM={actions.primaryAction}
          onOpenVMSettings={openVMSettings}
          onNewVM={() => void wizard.openWizard()} onOpenImages={() => setSelected(INSTALLERS_ID)}
          onOpenPlugins={() => setSelected(PLUGINS_ID)} onOpenHost={() => setSelected(HOST_ID)}
          onOpenTroubleshoot={() => setSelected(TROUBLESHOOT_ID)} onOpenPreferences={() => setSelected(SETTINGS_ID)}
          onOpenAbout={() => setSelected(ABOUT_ID)}
          onOpenLogs={() => streams.openLogs('app')} onToggleTheme={() => setThemeMode(theme === 'light' ? 'dark' : 'light')}
        />

        <div className="rg-layer rg-layer-overlay" data-rg-layer="layer.overlay" aria-hidden="true" />
      </div>
      {/* Outside the isolated shell so toasts stay above dialogs and the overlay layer. */}
      <Toaster items={toasts.items} onRemove={toasts.remove} closeLabel={tr('close')} dir={dir} />
      <ThemeDecorations payload={activeThemePayload} snap={uiStateRef.current} locale={locale} />
    </TooltipProvider>
    </ThemeVisualsProvider>
  )
}
