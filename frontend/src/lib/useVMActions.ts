import { useEffect, useRef, useState } from 'react'
import { I18nKey, parseAppError, t } from '../i18n'
import { isMacOSDriver, primaryVMAccess, vmFeatures } from './endpoints'
import type { useVMBusy } from './useVMBusy'
import { vmRefKey } from './vmRef'
import { refreshVMStats } from './vmStats'
import type { AppState, DiagnosticsExportResult, Locale, VMAction, VMBusyAction, VMDetail, VMListItem } from '../types'
import type { ToastInput } from '../ui/toast'
import { api } from '../wails'

const errText = (e: unknown) => parseAppError(e).summary

const failKey: Record<VMBusyAction, I18nKey> = {
  start: 'failStart',
  suspend: 'failSuspend',
  resume: 'failResume',
  discardSuspend: 'failDiscardSuspend',
  focus: 'failFocus',
  fullscreen: 'failFullscreen',
  screenshot: 'failScreenshot',
  pluginCommand: 'failGeneric',
  stop: 'failStop',
  forceStop: 'failStop',
  restart: 'failRestart',
  eject: 'failEject',
  finishInstall: 'failFinishInstall',
  enterRecovery: 'failEnterRecovery',
  attachInstaller: 'failAttachInstaller',
  attachGuestTools: 'failGuestTools',
  detachGuestTools: 'failGuestTools',
  openSharedFolder: 'failOpenFolder',
  upgradeNVMe: 'failUpgradeNVMe',
  exportDiagnostics: 'failExportDiagnostics',
  cloneVM: 'failCloneVM',
  type: 'failType',
  sendText: 'failType',
  delete: 'failDelete',
  openFolder: 'failOpenFolder',
}

// Actions that only the macOS driver implements (name-based or macOS guest features).
const MACOS_ONLY_ACTIONS: readonly VMAction[] = [
  'finishInstall', 'enterRecovery', 'attachInstaller', 'attachGuestTools', 'detachGuestTools',
  'openSharedFolder', 'upgradeNVMe', 'openFolder',
]

export function useVMActions(opts: {
  state: AppState | null
  vms: VMListItem[]
  selected: string
  selectedVM: VMListItem | undefined
  locale: Locale
  showReadOnly: boolean
  vmBusy: ReturnType<typeof useVMBusy>
  canSuspendVM: (vm: VMListItem | undefined) => boolean
  findVM: (ref: string | null | undefined) => VMListItem | undefined
  setSelected: (id: string) => void
  setDetail: (detail: VMDetail | null) => void
  refresh: (reloadDetail?: boolean) => Promise<void>
  pushToast: (toast: ToastInput) => void
  fail: (title: string, error: unknown) => void
}) {
  const {
    state, vms, selected, selectedVM, locale, showReadOnly, vmBusy,
    canSuspendVM, findVM, setSelected, setDetail, refresh, pushToast, fail,
  } = opts
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  const stateRef = useRef(state)
  stateRef.current = state
  const vmsRef = useRef(vms)
  vmsRef.current = vms
  const settingsReqRef = useRef(0)
  const expectedSettingsVMRef = useRef<string | null>(null)
  useEffect(() => {
    if (expectedSettingsVMRef.current && selected !== expectedSettingsVMRef.current) {
      expectedSettingsVMRef.current = null
    }
  }, [selected])

  const [showSettings, setShowSettings] = useState(false)
  const [affinityTarget, setAffinityTarget] = useState<{ name: string; driverID: string } | null>(null)
  const [affinityVersion, setAffinityVersion] = useState(0)
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const [discardSuspendTarget, setDiscardSuspendTarget] = useState<string | null>(null)
  const [cloneSource, setCloneSource] = useState<{ name: string; driverID: string } | null>(null)
  const [onlineRecoveryTarget, setOnlineRecoveryTarget] = useState<string | null>(null)
  const [sendTextTarget, setSendTextTarget] = useState<string | null>(null)

  const [diagResult, setDiagResult] = useState<DiagnosticsExportResult | null>(null)
  const [diagExporting, setDiagExporting] = useState(false)
  const diagExportingRef = useRef(false)
  const [diagCopyingFile, setDiagCopyingFile] = useState(false)
  const [diagRevealingFile, setDiagRevealingFile] = useState(false)

  const runVMAction = async (name: string, action: VMBusyAction, fn: () => Promise<void>, okTitle?: string) => {
    const token = vmBusy.begin(name, action)
    if (token === null) return
    try {
      await fn()
      if (okTitle) pushToast({ kind: 'ok', title: okTitle })
      await refresh()
    } catch (e) {
      fail(tr(failKey[action]), e)
    } finally {
      vmBusy.end(name, token)
    }
  }

  const typeInto = async (busyKey: string, fn: () => Promise<number>) => {
    const token = vmBusy.begin(busyKey, 'type')
    if (token === null) return
    try {
      const n = await fn()
      pushToast({ kind: 'ok', title: tr('toastTyped', { n }) })
    } catch (e) {
      if (errText(e).includes('not typeable')) {
        pushToast({ kind: 'error', title: tr('failType'), description: tr('typeUntypeable') })
      } else {
        fail(tr('failType'), e)
      }
    } finally {
      vmBusy.end(busyKey, token)
    }
  }

  const attachInstaller = async (busyKey: string, name: string, running: boolean) => {
    try {
      const cached = (await api.ListInstallers()) ?? []
      const hasCached = cached.some(
        (x) => !x.partial && (x.kind === 'offline' || x.kind === 'online' || /\.(img|dmg)$/i.test(x.name)),
      )
      let picked = ''
      if (!hasCached) {
        picked = await api.PickFile(tr('pickRecoveryTitle'), '*.img;*.dmg')
        if (!picked) {
          setOnlineRecoveryTarget(name)
          return
        }
      }
      const token = vmBusy.begin(busyKey, 'attachInstaller')
      if (token === null) return
      try {
        const fileName = await api.AttachInstaller(name, picked)
        pushToast({
          kind: 'ok',
          title: tr(running ? 'toastInstallerAttachedNextStart' : 'toastInstallerAttached', { name: fileName }),
        })
        await refresh()
      } finally {
        vmBusy.end(busyKey, token)
      }
    } catch (e) {
      fail(tr('failAttachInstaller'), e)
    }
  }

  const handleExportDiagnostics = async (target?: { driverID: string; name: string }) => {
    if (showReadOnly || diagExportingRef.current) return
    const resolved = target ?? (selectedVM ? { driverID: selectedVM.driver_id ?? '', name: selectedVM.name } : { driverID: '', name: '' })
    diagExportingRef.current = true
    setDiagExporting(true)
    try {
      const result = await api.ExportDiagnostics(resolved.driverID, resolved.name)
      setDiagResult(result)
    } catch (e) {
      fail(tr('failExportDiagnostics'), e)
    } finally {
      diagExportingRef.current = false
      setDiagExporting(false)
    }
  }

  const handleCopyDiagnosticsFile = async () => {
    if (!diagResult || diagCopyingFile) return
    setDiagCopyingFile(true)
    try {
      await api.CopyDiagnosticsFile(diagResult.path)
      pushToast({ kind: 'ok', title: tr('toastDiagFileCopied') })
    } catch (e) {
      fail(tr('failCopyDiagnosticsFile'), e)
    } finally {
      setDiagCopyingFile(false)
    }
  }

  const handleRevealDiagnosticsFile = async () => {
    if (!diagResult || diagRevealingFile) return
    setDiagRevealingFile(true)
    try {
      await api.RevealDiagnosticsFile(diagResult.path)
    } catch (e) {
      fail(tr('failOpenFolder'), e)
    } finally {
      setDiagRevealingFile(false)
    }
  }

  const onVMActionFor = (ref: string, action: VMAction, isRunning: boolean) => {
    const actionVM = findVM(ref)
    const actionDriverID = actionVM?.driver_id ?? ''
    const key = actionVM ? vmRefKey(actionVM) : ref
    const name = actionVM?.name ?? ref
    const features = vmFeatures(actionVM)
    if (!canSuspendVM(actionVM) && (action === 'suspend' || action === 'resume')) return
    if (!features.macos && MACOS_ONLY_ACTIONS.includes(action)) return
    if (action === 'focus' && !features.window) return
    if (action === 'fullscreen' && !features.fullscreen) return
    if (action === 'screenshot' && !features.screenshot) return
    if ((action === 'type' || action === 'sendText') && !features.sendText) return
    const activeBusy = vmBusy.current(key)
    if (
      activeBusy
      && action !== 'openFolder'
      && action !== 'openSharedFolder'
      && action !== 'exportDiagnostics'
      && (action !== 'forceStop' || activeBusy === 'forceStop')
    ) {
      return
    }
    switch (action) {
      case 'start': return runVMAction(key, action, () => api.StartVM(actionDriverID, name))
      case 'suspend': return runVMAction(key, action, () => api.SuspendVM(actionDriverID, name), tr('toastSuspended', { name }))
      case 'resume': return runVMAction(key, action, () => api.ResumeVM(actionDriverID, name), tr('toastResumed', { name }))
      case 'discardSuspend': return setDiscardSuspendTarget(key)
      case 'focus': return api.FocusVMWindow(actionDriverID, name).catch((e) => fail(tr('failFocus'), e))
      case 'fullscreen':
        return runVMAction(key, action, async () => {
          const isFullscreen = await api.ToggleVMFullscreen(actionDriverID, name)
          refreshVMStats(actionDriverID, name, { window_fullscreen: isFullscreen })
        })
      case 'screenshot': return runVMAction(key, action, () => api.CopyVMScreenshot(actionDriverID, name), tr('toastScreenshotCopied'))
      case 'stop': return runVMAction(key, action, () => api.StopVM(actionDriverID, name, false), tr('toastStopped', { name }))
      case 'forceStop': return runVMAction(key, action, () => api.StopVM(actionDriverID, name, true), tr('toastStopped', { name }))
      case 'restart': return runVMAction(key, action, () => api.RestartVM(actionDriverID, name))
      case 'eject': return runVMAction(key, action, () => api.EjectInstaller(actionDriverID, name), tr('toastEjected'))
      case 'finishInstall': return runVMAction(key, action, () => api.FinishInstall(name), tr(isRunning ? 'toastExitRecoveryNextStart' : 'toastInstallFinished'))
      case 'enterRecovery': return runVMAction(key, action, () => api.EnterRecovery(name), tr(isRunning ? 'toastEnterRecoveryNextStart' : 'toastEnterRecovery'))
      case 'attachInstaller': return attachInstaller(key, name, isRunning)
      case 'attachGuestTools': return runVMAction(key, action, () => api.AttachGuestTools(name), tr(isRunning ? 'toastGuestToolsAttachedNextStart' : 'toastGuestToolsAttached'))
      case 'detachGuestTools': return runVMAction(key, action, () => api.DetachGuestTools(name), tr(isRunning ? 'toastGuestToolsDetachedNextStart' : 'toastGuestToolsDetached'))
      case 'openSharedFolder': return api.OpenSharedFolder(name).catch((e) => fail(tr('failOpenFolder'), e))
      case 'upgradeNVMe': return runVMAction(key, action, () => api.UpgradeDiskToNVMe(name), tr(isRunning ? 'toastNVMeNextStart' : 'toastNVMeReady'))
      case 'exportDiagnostics': return void handleExportDiagnostics({ driverID: actionDriverID, name })
      case 'cloneVM':
        if (!features.clone) return
        return setCloneSource({ name, driverID: actionDriverID })
      case 'type': return typeInto(key, () => api.TypeClipboard(actionDriverID, name))
      case 'sendText': return setSendTextTarget(key)
      case 'openFolder': return api.OpenVMFolder(name).catch((e) => fail(tr('failOpenFolder'), e))
      case 'delete': return setDeleteTarget(key)
    }
  }

  const onVMAction = (action: VMAction) => {
    if (!selectedVM) return
    return onVMActionFor(vmRefKey(selectedVM), action, selectedVM.state === 'running')
  }

  const onSidebarContextAction = (name: string, action: VMAction | 'settings') => {
    const vm = vms.find((v) => vmRefKey(v) === name) ?? vms.find((v) => v.name === name)
    const st = state?.transitions[vm ? vmRefKey(vm) : name] ?? vm?.state ?? 'stopped'
    if (action === 'settings') {
      if (st === 'suspended' || st === 'suspending' || st === 'resuming') return
      if (vm && !isMacOSDriver(vm.driver_id)) return
      const targetName = vm?.name ?? name
      const targetKey = vm ? vmRefKey(vm) : name
      const req = ++settingsReqRef.current
      expectedSettingsVMRef.current = targetKey
      setSelected(targetKey)
      api.GetVMDetail(targetName)
        .then((d) => {
          if (req !== settingsReqRef.current || expectedSettingsVMRef.current !== targetKey) return
          const currentVM = vmsRef.current.find((v) => vmRefKey(v) === targetKey || v.name === targetName)
          if (!currentVM || !isMacOSDriver(currentVM.driver_id)) return
          const curState = stateRef.current?.transitions[vmRefKey(currentVM)] ?? currentVM.state
          if (curState === 'suspended' || curState === 'suspending' || curState === 'resuming') return
          if (!d || d.name !== currentVM.name) return
          expectedSettingsVMRef.current = null
          setDetail(d)
          setShowSettings(true)
        })
        .catch((e) => {
          if (req === settingsReqRef.current) fail(tr('failGeneric'), e)
        })
      return
    }
    onVMActionFor(name, action, st === 'running')
  }

  const primaryAction = (name: string) => {
    const vm = findVM(name)
    if (!vm) return
    const key = vmRefKey(vm)
    if (vmBusy.current(key)) return
    const st = state?.transitions[key] ?? vm.state
    if (st === 'stopped') onVMActionFor(key, 'start', false)
    else if (st === 'suspended') onVMActionFor(key, 'resume', false)
    else if (st === 'running') {
      const access = primaryVMAccess(vmFeatures(vm), vm.endpoints)
      if (access?.kind === 'window') onVMActionFor(key, 'focus', true)
      else if (access?.kind === 'endpoint') {
        api.OpenVMEndpoint(vm.driver_id ?? '', vm.name, access.endpoint.kind, '').catch((e) => fail(tr('failEndpointOpen'), e))
      }
    }
  }

  const confirmDelete = (keepFiles: boolean) => {
    const target = deleteTarget
    setDeleteTarget(null)
    const targetVM = findVM(target)
    const name = targetVM?.name ?? target
    const driverID = targetVM?.driver_id ?? ''
    const key = targetVM ? vmRefKey(targetVM) : (name ?? '')
    if (name) runVMAction(key, 'delete', () => api.DeleteVM(driverID, name, keepFiles), tr('toastDeleted', { name }))
  }

  const confirmDiscardSuspend = () => {
    const target = discardSuspendTarget
    setDiscardSuspendTarget(null)
    const targetVM = findVM(target)
    const name = targetVM?.name ?? target
    const driverID = targetVM?.driver_id ?? ''
    const key = targetVM ? vmRefKey(targetVM) : (name ?? '')
    if (name) runVMAction(key, 'discardSuspend', () => api.DiscardSuspend(driverID, name), tr('toastDiscardSuspend', { name }))
  }

  const confirmOnlineRecovery = () => {
    const name = onlineRecoveryTarget
    setOnlineRecoveryTarget(null)
    if (!name) return
    api.DownloadAndAttachOnlineRecovery(name, 'latest')
      .then(() => pushToast({ kind: 'ok', title: tr('toastOnlineRecoveryStarted') }))
      .catch((e) => fail(tr('failAttachInstaller'), e))
  }

  const confirmClone = (cloneName: string) => {
    const src = cloneSource
    setCloneSource(null)
    if (!src) return
    runVMAction(vmRefKey({ name: src.name, driver_id: src.driverID }), 'cloneVM', async () => {
      await api.CloneVMCoW(src.driverID, src.name, cloneName)
      setSelected(vmRefKey({ name: cloneName, driver_id: src.driverID }))
    }, tr('toastCloned', { name: cloneName }))
  }

  return {
    showSettings, setShowSettings,
    affinityTarget, setAffinityTarget,
    affinityVersion, setAffinityVersion,
    deleteTarget, setDeleteTarget,
    discardSuspendTarget, setDiscardSuspendTarget,
    cloneSource, setCloneSource,
    onlineRecoveryTarget, setOnlineRecoveryTarget,
    sendTextTarget, setSendTextTarget,
    diagResult, setDiagResult,
    diagExporting, diagCopyingFile, diagRevealingFile,
    runVMAction,
    typeInto,
    onVMAction,
    onSidebarContextAction,
    primaryAction,
    confirmDelete,
    confirmDiscardSuspend,
    confirmOnlineRecovery,
    confirmClone,
    handleExportDiagnostics,
    handleCopyDiagnosticsFile,
    handleRevealDiagnosticsFile,
  }
}
