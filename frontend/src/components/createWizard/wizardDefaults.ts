import { CloudDownload, Disc3, HardDrive, LucideIcon, Package } from 'lucide-react'
import { I18nKey, t } from '../../i18n'
import type { AutoInstallDraftFields } from '../../lib/autoInstallDraft'
import { initialWizardResolution } from '../../lib/displayResolution'
import { STAMBHA_DRIVER_ID } from '../../lib/endpoints'
import { defaultGuestLang, recommendedCPUs, recommendedMemoryGB } from '../../lib/format'
import type {
  AutoInstallerProviderView,
  AutoInstallStartRequest,
  CachedInstaller,
  CreateOpts,
  HostReport,
  Locale,
  ProvisionRequest,
  Release,
  ValidationIssue,
} from '../../types'
export type WizardDraft =
  | { opts: CreateOpts; step: number; manualResolution?: boolean; restoreImage?: never; name?: never }
  | { step: number; restoreImage: CachedInstaller; name: string; opts?: never; manualResolution?: never }

export const SUMMARY_STEP = 2

export type WizardSourceMode = 'offline' | 'apple' | 'installer' | 'disk'

interface WizardSourceOption {
  mode: WizardSourceMode
  icon: LucideIcon
  title: I18nKey
  sub: I18nKey
}

export const SOURCES: WizardSourceOption[] = [
  { mode: 'offline', icon: Package, title: 'srcOfflineTitle', sub: 'srcOfflineSub' },
  { mode: 'apple', icon: CloudDownload, title: 'srcAppleTitle', sub: 'srcAppleSub' },
  { mode: 'installer', icon: Disc3, title: 'srcInstallerTitle', sub: 'srcInstallerSub' },
  { mode: 'disk', icon: HardDrive, title: 'srcDiskTitle', sub: 'srcDiskSub' },
]

const STEP1_FIELDS = new Set(['installer', 'disk', 'macos'])
const CUSTOMIZE_FIELDS = new Set([
  'cpus', 'memory', 'disk_size', 'disk_controller', 'dir',
  'graphics', 'gpu', 'resolution', 'displays', 'ssh_port',
  'network_mode', 'uplink_guid', 'guest_lang',
])

export function stepOfIssue(issue: ValidationIssue): 1 | 2 {
  return STEP1_FIELDS.has(issue.field) ? 1 : SUMMARY_STEP
}

export function isCustomizeIssue(issue: ValidationIssue): boolean {
  return CUSTOMIZE_FIELDS.has(issue.field)
}

function wizardFileName(p?: string): string {
  return (p ?? '').split(/[\\/]/).pop() || (p ?? '')
}

export function defaultCreateOpts(params: {
  host: HostReport
  locale: Locale
  driverID: string
  fixedModeSupported: boolean
  captureSupported: boolean
  draft?: WizardDraft | null
}): CreateOpts {
  const { host, locale, driverID, fixedModeSupported, captureSupported, draft } = params
  if (draft?.opts) return draft.opts
  const defaultGraphics = host.recommended_gpu ? 'reims-vgpu' : 'vmware-svga'
  return {
    name: draft?.name ?? (driverID === STAMBHA_DRIVER_ID ? 'macos-arm64' : 'macos-tahoe'),
    dir: '',
    // Offline installs default to network off to keep recovery clean; users can customize in Step 2.
    source_mode: 'offline',
    macos: '',
    offline: true,
    installer: '',
    cpus: recommendedCPUs(host),
    memory: `${recommendedMemoryGB(host)}G`,
    disk_size: '128G',
    disk: '',
    disk_mode: 'copy',
    disk_controller: 'nvme',
    graphics: defaultGraphics,
    // Default to "auto" rather than a DriverStore FileRepository ICD path so GPU driver updates stay resilient.
    gpu: 'auto',
    ...initialWizardResolution(host, fixedModeSupported, defaultGraphics),
    displays: 1,
    borderless: false,
    ...(captureSupported ? { capture: false } : {}),
    audio: true,
    network: false,
    network_mode: 'off',
    ssh_port: 0,
    logs: true,
    guest_lang: defaultGuestLang(locale),
    start: true,
  }
}

export function buildCreatePayload(effectiveOpts: CreateOpts, captureSupported: boolean): CreateOpts {
  const p: CreateOpts = { ...effectiveOpts, offline: effectiveOpts.source_mode === 'offline' }
  if (!captureSupported) {
    delete p.capture
  }
  if (p.source_mode === 'offline') {
    p.installer = ''
    p.disk = ''
  } else if (p.source_mode === 'apple') {
    p.installer = ''
    p.disk = ''
  } else if (p.source_mode === 'installer') {
    p.macos = ''
    p.disk = ''
  } else {
    p.macos = ''
    p.installer = ''
    p.disk_size = ''
  }
  return p
}

export function describeWizardSource(
  locale: Locale,
  opts: CreateOpts,
  releases: Release[] | null,
  cached: boolean,
): { title: string; subtitle: string; mode: WizardSourceMode } {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const mode: WizardSourceMode = opts.source_mode ?? 'offline'
  if (mode === 'offline') {
    const rel = releases?.find((r) => r.version === opts.macos)
    const ver = opts.macos ? `macOS ${opts.macos}` : tr('srcOfflineTitle')
    const title = rel?.title ? `${rel.title} ${rel.version}` : ver
    const parts = [
      tr('srcOfflineTitle'),
      rel && rel.size > 0 ? `${(rel.size / 1e9).toFixed(1)} GB` : '',
      cached ? tr('offlineCached') : '',
    ].filter(Boolean)
    return { title, subtitle: parts.join(' · '), mode }
  }
  if (mode === 'apple') {
    const title = opts.macos === 'tahoe' || !opts.macos ? 'macOS 26 Tahoe' : `macOS ${opts.macos}`
    return { title, subtitle: tr('srcAppleTitle'), mode }
  }
  if (mode === 'installer') {
    const file = wizardFileName(opts.installer)
    return { title: file || tr('wizNoFile'), subtitle: tr('srcInstallerTitle'), mode }
  }
  const file = wizardFileName(opts.disk)
  return { title: file || tr('wizNoFile'), subtitle: tr('srcDiskTitle'), mode }
}

export function buildSubmitRequests(params: {
  payload: CreateOpts
  autoDraft: AutoInstallDraftFields
  provisionActive: boolean
  autoInstallActive: boolean
  macAutoInstaller?: AutoInstallerProviderView
  activeDriverID?: string
  slaAccepted: boolean
}): {
  finalPayload: CreateOpts
  autoInstall?: AutoInstallStartRequest
  provision?: ProvisionRequest
} {
  const { payload, autoDraft, provisionActive, autoInstallActive, macAutoInstaller, activeDriverID, slaAccepted } = params
  const provision: ProvisionRequest | undefined = provisionActive
    ? {
        full_name: autoDraft.fullName.trim(),
        account_name: autoDraft.accountName.trim().toLowerCase(),
        password: autoDraft.password,
        appearance: autoDraft.appearance,
        sla_accepted: slaAccepted,
        install_guest_tools: autoDraft.installGuestTools,
      }
    : undefined
  if (autoInstallActive && macAutoInstaller) {
    const autoInstall: AutoInstallStartRequest = {
      plugin_id: macAutoInstaller.plugin_id,
      driver_id: activeDriverID || 'builtin.driver.reims-macos',
      vm_name: payload.name,
      mode: provisionActive ? 'full' : 'recovery_only',
      guest_lang: payload.guest_lang || 'zh-Hans:0',
      full_name: provisionActive ? autoDraft.fullName.trim() : '',
      account_name: provisionActive ? autoDraft.accountName.trim().toLowerCase() : '',
      password: provisionActive ? autoDraft.password : '',
      appearance: provisionActive ? autoDraft.appearance : undefined,
      sla_accepted: slaAccepted,
      save_unlock_credential: provisionActive && autoDraft.saveUnlockCredential,
      install_guest_tools: provisionActive ? autoDraft.installGuestTools : undefined,
      start_vm_if_stopped: true,
    }
    return { finalPayload: { ...payload, start: false }, autoInstall, provision }
  }
  return { finalPayload: payload, provision }
}
