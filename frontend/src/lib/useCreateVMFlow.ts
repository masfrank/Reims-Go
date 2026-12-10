import { useEffect, useRef, useState } from 'react'
import type { WizardDraft } from '../components/CreateWizard'
import { I18nKey, parseAppError, t } from '../i18n'
import { initialWizardResolution } from './displayResolution'
import { defaultGuestLang, recommendedMemoryGB } from './format'
import { defaultGuestDriver, eligibleGuestDrivers, needsRuntimeSetup } from './guestDrivers'
import type {
  AppState,
  AutoInstallStartRequest,
  CachedInstaller,
  CreateOpts,
  DriverSummary,
  Locale,
  ProvisionRequest,
  VMDetail,
} from '../types'
import { errorToast, type ToastInput } from '../ui/toast'
import { api } from '../wails'

const errText = (e: unknown) => parseAppError(e).summary

export function useCreateVMFlow(opts: {
  state: AppState | null
  locale: Locale
  hostPageID: string
  stambhaAvailable: boolean
  fixedModeSupported: boolean
  /** Optional current page/VM selection so background-navigation checks stay exact. */
  selected?: string
  setSelected: (id: string) => void
  setDetail: (detail: VMDetail | null) => void
  setShowSettings: (open: boolean) => void
  onTrackPendingCreate?: (name: string) => void
  refresh: (reloadDetail?: boolean) => Promise<void>
  pushToast: (toast: ToastInput) => void
  fail: (title: string, error: unknown) => void
}) {
  const {
    state, locale, hostPageID, stambhaAvailable, fixedModeSupported,
    setSelected, setDetail, setShowSettings, onTrackPendingCreate, refresh, pushToast, fail,
  } = opts
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  const selectedRef = useRef<string | undefined>(opts.selected)
  selectedRef.current = opts.selected

  const [showWizard, setShowWizard] = useState(false)
  const [wizardDrivers, setWizardDrivers] = useState<DriverSummary[]>([])
  const loadingWizardDrivers = useRef(false)
  const [wizardDraft, setWizardDraft] = useState<WizardDraft | null>(null)
  const [pendingCreates, setPendingCreates] = useState<string[]>([])

  useEffect(() => {
    const vms = state?.vms
    if (!vms?.length) return
    const existing = new Set(vms.map((v) => v.name))
    setPendingCreates((prev) => (prev.some((n) => existing.has(n)) ? prev.filter((n) => !existing.has(n)) : prev))
  }, [state?.vms])

  const loadWizardDrivers = async (kind?: 'offline' | 'online' | 'ipsw') => {
    if (!state || loadingWizardDrivers.current) return false
    loadingWizardDrivers.current = true
    try {
      const drivers = eligibleGuestDrivers(await api.ListDrivers() ?? [], !!state.active_runtime, stambhaAvailable)
      if (defaultGuestDriver(drivers, state.host, kind)) {
        setWizardDrivers(drivers)
        return true
      }
      setSelected(hostPageID)
      pushToast({ kind: 'error', title: tr(needsRuntimeSetup(state.host, !!state.active_runtime || stambhaAvailable) ? 'noRuntimeAlert' : 'wizardNoDriver') })
      return false
    } catch (e) {
      fail(tr('wizardDriverListFailed'), e)
      return false
    } finally {
      loadingWizardDrivers.current = false
    }
  }

  const openWizard = async () => {
    if (!(await loadWizardDrivers())) return
    setWizardDraft(null)
    setShowWizard(true)
  }

  const openWizardWithInstaller = async (item: CachedInstaller) => {
    if (!state || item.partial || item.kind === 'other' || !item.path || !(await loadWizardDrivers(item.kind))) return
    const existing = new Set((state.vms ?? []).map((v) => v.name.toLowerCase()))
    const baseName = item.kind === 'ipsw' ? 'macos' : 'macos-tahoe'
    let defaultName = baseName
    for (let i = 2; existing.has(defaultName.toLowerCase()); i++) {
      defaultName = `${baseName}-${i}`
    }
    if (item.kind === 'ipsw') {
      setWizardDraft({ step: 1, restoreImage: item, name: defaultName })
      setShowWizard(true)
      return
    }
    const isOffline = item.kind === 'offline' && !!item.version
    const sourceMode = isOffline ? 'offline' : 'installer'
    let plan: Awaited<ReturnType<typeof api.GetCreatePlan>> | null = null
    try {
      plan = await api.GetCreatePlan({
        driver_id: '',
        source_mode: sourceMode,
        macos_version: isOffline ? item.version : '',
      })
    } catch (e) {
      console.warn('[create] GetCreatePlan failed, falling back to local defaults:', e)
    }
    const graphics = plan?.graphics || (state.host.recommended_gpu ? 'reims-vgpu' : 'vmware-svga')
    const resFallback = initialWizardResolution(state.host, fixedModeSupported, graphics)
    setWizardDraft({
      step: 2,
      opts: {
        name: plan?.recommended_name || defaultName,
        dir: '',
        source_mode: sourceMode,
        macos: isOffline ? (plan?.macos_version || item.version) : '',
        offline: isOffline,
        installer: isOffline ? '' : item.path,
        cpus: plan?.cpus ?? (state.host.logical_cpus >= 12 ? 8 : 4),
        memory: plan?.memory || `${recommendedMemoryGB(state.host)}G`,
        disk_size: plan?.disk_size || '128G',
        disk_mode: 'copy',
        disk_controller: plan?.disk_controller || 'nvme',
        graphics,
        gpu: plan?.gpu || 'auto',
        resolution: plan?.resolution || resFallback.resolution,
        auto_resolution: plan ? plan.auto_resolution : resFallback.auto_resolution,
        displays: plan?.displays ?? 1,
        borderless: plan?.borderless ?? false,
        capture: plan?.capture ?? false,
        audio: plan?.audio ?? true,
        network: plan ? plan.network : !isOffline,
        network_mode: plan?.network_mode || (isOffline ? 'off' : 'nat'),
        ssh_port: plan?.ssh_port ?? 0,
        logs: plan?.logs ?? true,
        guest_lang: plan?.guest_lang || defaultGuestLang(locale),
        start: true,
      },
    })
    setShowWizard(true)
  }

  const closeWizard = () => {
    setShowWizard(false)
    setWizardDraft(null)
  }

  const submitCreate = (payload: CreateOpts, draft: WizardDraft, autoInstall?: AutoInstallStartRequest, provision?: ProvisionRequest) => {
    setShowWizard(false)
    setWizardDraft(null)
    const name = payload.name
    const hasDownload = payload.source_mode === 'offline' || payload.source_mode === 'apple'
    const startAfterCreate = !!payload.start
    const createPayload = { ...payload, start: false }
    onTrackPendingCreate?.(name)
    setPendingCreates((prev) => (prev.includes(name) ? prev : [...prev, name]))
    setSelected(name)
    api.CreateVM(createPayload)
      .then(async () => {
        // Respect background navigation: if the user stayed on CreatingVMView, refresh()
        // preserves `selected === name` and transitions straight into VMPage; if they
        // navigated away (e.g. "Continue in background"), keep them on their current page
        // and offer a toast action to open the newly created VM.
        const stillWatching = selectedRef.current !== undefined && selectedRef.current === name
        pushToast({
          kind: 'ok',
          title: tr('toastCreated', { name }),
          action: stillWatching ? undefined : {
            label: tr('openShort'),
            onClick: () => setSelected(name),
          },
        })
        if (provision) {
          try {
            await api.PrepareVMProvision(name, provision)
          } catch (err) {
            fail(tr('failProvision'), err)
            return refresh()
          }
        }
        if (autoInstall) {
          try {
            await api.StartAutoInstall({ ...autoInstall, vm_name: name, start_vm_if_stopped: true })
          } catch (err) {
            fail(tr('autoInstallStart'), err)
            if (!/start VM for auto-install/i.test(errText(err))) {
              try {
                const latest = await api.GetState()
                const created = latest?.vms?.find((v) => v.name === name && (!v.driver_id || v.driver_id === 'builtin.driver.reims-macos'))
                if (!created || created.state === 'stopped') {
                  await api.StartVM('builtin.driver.reims-macos', name)
                }
              } catch (startErr) {
                fail(tr('failGeneric'), startErr)
              }
            }
          }
          return refresh()
        }
        if (startAfterCreate) {
          try {
            await api.StartVM('builtin.driver.reims-macos', name)
          } catch (err) {
            fail(tr('failGeneric'), err)
          }
        }
        return refresh()
      })
      .catch((e) => {
        void refresh()
        if (parseAppError(e).code === 'E_NETWORK_CREATE_BRIDGE_PENDING') {
          pushToast({
            ...errorToast(locale, tr('toastCreated', { name }), e),
            action: {
              label: tr('settings'),
              onClick: () => {
                api.GetVMDetail(name).then((d) => { setDetail(d); setSelected(name); setShowSettings(true) }).catch((err) => fail(tr('failGeneric'), err))
              },
            },
          })
          return
        }
        setPendingCreates((prev) => prev.filter((item) => item !== name))
        if (/\bcontext canceled\b/i.test(errText(e))) {
          pushToast({
            kind: 'ok',
            title: tr('toastCreateCanceled', { name }),
            description: hasDownload ? tr('toastCreateCanceledPartial') : undefined,
            action: { label: tr('backToEdit'), onClick: () => { setWizardDraft(draft); setShowWizard(true) } },
          })
          return
        }
        pushToast({
          ...errorToast(locale, tr('failCreate', { name }), e),
          action: { label: tr('backToEdit'), onClick: () => { setWizardDraft(draft); setShowWizard(true) } },
        })
      })
  }

  return {
    showWizard,
    wizardDrivers,
    wizardDraft,
    pendingCreates,
    openWizard,
    openWizardWithInstaller,
    closeWizard,
    submitCreate,
  }
}
