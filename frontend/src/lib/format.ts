import { I18nKey, t } from '../i18n'
import { formatLocaleNumber } from '../i18n/icu'
import { DisplayInfo, DisplayPreset, GPUInfo, HostReport, Locale, VMDetail } from '../types'

function currentDocLocale(): string {
  if (typeof document === 'undefined') return 'en-US'
  return document.documentElement.dataset.locale || document.documentElement.lang || 'en-US'
}

// Human-readable values for the main view (see docs/design-guidelines.md).
// Raw values stay available under "Technical details".

const MEMORY_CHOICES = [4, 6, 8, 12, 16, 24, 32, 48, 64]

/**
 * Largest offered memory size that fits in 60% of physical RAM and in the
 * commit memory free now, minus 1 GB for QEMU and 2 GB for the host. Mirrors
 * host.RecommendedMemoryGB (internal/host/memory.go).
 */
export function recommendedMemoryGB(host: HostReport): number {
  let limit = host.total_ram_gb * 0.6
  if (host.commit_avail_gb > 0) limit = Math.min(limit, host.commit_avail_gb - 3)
  return MEMORY_CHOICES.reduce((best, m) => (m <= limit ? m : best), MEMORY_CHOICES[0])
}

/** Memory sizes offered as quick picks, in GB. */
export const MEMORY_MARKS = MEMORY_CHOICES

/**
 * Largest memory size in GB that still fits the same limits
 * recommendedMemoryGB applies; above it the settings slider turns amber.
 */
export function memorySafeLimitGB(host: HostReport): number {
  let limit = host.total_ram_gb * 0.6
  if (host.commit_avail_gb > 0) limit = Math.min(limit, host.commit_avail_gb - 3)
  return Math.max(Math.floor(limit), recommendedMemoryGB(host))
}

/** vCPU count suggested for a new VM; same rule as the create wizard. */
export function recommendedCPUs(host: HostReport): number {
  const rec = host.logical_cpus >= 12 ? 8 : 4
  return host.logical_cpus > 0 ? Math.min(rec, host.logical_cpus) : rec
}

/** "16G" / "16384M" / "16GiB" → 16. Null when the shape is unknown. */
export function parseMemoryGB(raw: string | undefined): number | null {
  const m = /^\s*(\d+(?:\.\d+)?)\s*([KMGT])?(?:i?B)?\s*$/i.exec(raw ?? '')
  if (!m) return null
  const n = Number(m[1])
  const unit = (m[2] ?? 'M').toUpperCase()
  return unit === 'T' ? n * 1024 : unit === 'G' ? n : unit === 'M' ? n / 1024 : n / 1024 / 1024
}

/** "16G" / "16384M" / "16GiB" → "16 GB" (or "16,5 GB" in comma-decimal locales). */
export function formatMemory(raw: string, locale?: Locale): string {
  const gb = parseMemoryGB(raw)
  if (gb === null) return raw
  const rounded = gb >= 10 ? Math.round(gb) : Math.round(gb * 10) / 10
  const loc = locale ?? currentDocLocale()
  const precision = Number.isInteger(rounded) ? 0 : 1
  return `${formatLocaleNumber(loc, rounded, precision)} GB`
}

export function controllerLabel(raw: string): string {
  switch ((raw ?? '').toLowerCase()) {
    case 'ahci': case 'sata': return 'SATA'
    case 'nvme': return 'NVMe'
    case 'virtio': return 'VirtIO'
    default: return raw ? raw.toUpperCase() : '—'
  }
}

const normPath = (s: string) => s.replace(/\//g, '\\').toLowerCase()

export function gpuKey(g: GPUInfo, idx = 0): string {
  const pci = g.vendor_id && g.device_id ? `${g.vendor_id}:${g.device_id}` : ''
  return `${pci}|${normPath(g.vulkan_icd || '')}|${g.name}|${idx}`
}

export function sameGPU(a?: GPUInfo, b?: GPUInfo): boolean {
  if (!a || !b) return false
  if (a.vendor_id && a.device_id && b.vendor_id && b.device_id) {
    return a.vendor_id === b.vendor_id && a.device_id === b.device_id
  }
  return !!a.vulkan_icd && normPath(a.vulkan_icd) === normPath(b.vulkan_icd) && a.name === b.name
}

/** Stable `--gpu` value for a GPU: its ICD path when unique, else its name (for shared AMD ICDs). */
export function gpuOptionValue(g: GPUInfo, all: GPUInfo[]): string {
  if (g.vulkan_icd) {
    const target = normPath(g.vulkan_icd)
    const shared = all.filter((o) => o.vulkan_icd && normPath(o.vulkan_icd) === target).length > 1
    if (!shared) return g.vulkan_icd
  }
  return g.name
}

export function findGPU(host: HostReport, value: string | undefined): GPUInfo | undefined {
  if (!value || value === 'auto') return host.recommended_gpu
  const norm = normPath(value)
  return (host.gpus ?? []).find(
    (g) => (g.vulkan_icd && normPath(g.vulkan_icd) === norm) || g.name.toLowerCase() === value.toLowerCase(),
  )
}

export function gpuMetaLine(g: GPUInfo): string {
  const parts: string[] = []
  if (g.vendor_id && g.device_id) parts.push(`${g.vendor_id}:${g.device_id}`)
  if (g.vulkan_version) parts.push(`Vulkan ${g.vulkan_version}`)
  if (g.driver_version) parts.push(g.driver_version)
  return parts.join(' · ')
}

export function gpuCompatHint(locale: Locale, g?: GPUInfo): string {
  if (!g) return ''
  switch (g.compat_code) {
    case 'amd_legacy_win_driver':
      return t(locale, 'gpuWarnAmdLegacy', { ref: g.compat_detail || 'steelbrain/reims-vgpu#181' })
    case 'amd_rdna2_device_lost':
      return t(locale, 'gpuWarnAmdRdna2', { ref: g.compat_detail || 'steelbrain/reims-vgpu#173' })
    case 'vulkan_too_old':
      return t(locale, 'gpuErrVulkanTooOld', { ver: g.compat_detail || g.vulkan_version || '?' })
    case 'vulkan_missing_extensions':
      return t(locale, 'gpuErrMissingExt', { ext: g.compat_detail || '' })
    case 'vulkan_cpu':
      return t(locale, 'gpuErrVulkanCpu')
    default:
      return ''
  }
}

/** Drop vendor boilerplate: "NVIDIA GeForce RTX 4070 Ti" → "RTX 4070 Ti". */
export function shortGPUName(name: string): string {
  return name
    .replace(/^NVIDIA\s+(GeForce\s+)?/i, '')
    .replace(/^AMD\s+(Radeon\s+)?(?=RX|Pro)/i, 'Radeon ')
    .replace(/^Intel\(R\)\s+/i, 'Intel ')
    .trim()
}

/** "1920x1080" → "1080p"; non-16:9 sizes keep "W×H". */
function resolutionLabel(raw: string): string {
  const m = /^(\d+)\s*[x×]\s*(\d+)$/i.exec(raw ?? '')
  if (!m) return raw
  const w = Number(m[1]), h = Number(m[2])
  return Math.abs(w / h - 16 / 9) < 0.01 ? `${h}p` : `${w}×${h}`
}

/** A `gpu` value ("auto" or a Vulkan ICD path) as the card's short name, e.g. "RTX 4070 Ti". */
export function gpuLabel(locale: Locale, icd: string | undefined, host: HostReport): string {
  if (!icd || icd === 'auto') {
    return host.recommended_gpu ? shortGPUName(host.recommended_gpu.name) : t(locale, 'gpuAuto')
  }
  const found = findGPU(host, icd)
  return found ? shortGPUName(found.name) : t(locale, 'gpuAuto')
}

export function formatResolutionLabel(res: string, auto: boolean, tr: Tr): string {
  const displayRes = (res ?? '').trim().replace(/\s*[x×]\s*/i, ' × ')
  if (!auto) return displayRes
  return displayRes ? tr('resAutoValue', { res: displayRes }) : tr('resAuto')
}

export function graphicsParts(locale: Locale, d: VMDetail, host: HostReport): { primary: string; secondary: string } {
  if (d.graphics && d.graphics !== 'reims-vgpu') return { primary: t(locale, 'softwareGraphics'), secondary: '' }
  const gpu = gpuLabel(locale, d.gpu, host)
  const tr: Tr = (k, v) => t(locale, k, v)
  const isAuto = d.graphics !== 'vmware-svga' && !!d.auto_resolution
  const res = isAuto ? formatResolutionLabel(d.resolution, true, tr) : resolutionLabel(d.resolution)
  const screens = d.displays > 1 && res ? `${d.displays}×${res}` : res
  return { primary: gpu, secondary: screens }
}

export function graphicsLabel(locale: Locale, d: VMDetail, host: HostReport): string {
  if (d.graphics && d.graphics !== 'reims-vgpu') return t(locale, 'softwareGraphics')
  const gpu = gpuLabel(locale, d.gpu, host)
  const tr: Tr = (k, v) => t(locale, k, v)
  const isAuto = d.graphics !== 'vmware-svga' && !!d.auto_resolution
  const res = isAuto ? formatResolutionLabel(d.resolution, true, tr) : resolutionLabel(d.resolution)
  const screens = d.displays > 1 ? `${d.displays} × ${res}` : res
  return res ? `${gpu} · ${screens}` : gpu
}

export function sshCommand(port: number): string {
  return `ssh -p ${port} 127.0.0.1`
}

/** A point in time as a short date and time of day; empty when it is unknown. */
export function formatShortTime(ms: number, locale: Locale): string {
  if (!ms) return ''
  try {
    const loc = locale === 'en-XA' ? 'en-US' : locale
    return new Intl.DateTimeFormat(loc, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }).format(new Date(ms))
  } catch {
    return ''
  }
}

export function formatBytes(bytes: number, locale?: Locale): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = bytes
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  const digits = v >= 100 || i === 0 ? 0 : v >= 10 ? 1 : 2
  const loc = locale ?? currentDocLocale()
  return `${formatLocaleNumber(loc, v, digits)} ${units[i]}`
}

/** Compact "54 / 128 GB" when both are gigabytes, falling back to full units. */
export function formatDiskUsage(actual: number, virtual: number, locale?: Locale): string {
  const GiB = 1024 ** 3
  const loc = locale ?? currentDocLocale()
  if (actual >= GiB && virtual >= GiB && virtual < 1024 * GiB) {
    const a = actual / GiB
    const v = virtual / GiB
    const aStr = a >= 10 ? formatLocaleNumber(loc, Math.round(a), 0) : formatLocaleNumber(loc, a, 1)
    const vStr = formatLocaleNumber(loc, Math.round(v), 0)
    return `${aStr} / ${vStr} GB`
  }
  return `${formatBytes(actual, loc)} / ${formatBytes(virtual, loc)}`
}

export function formatUptime(sec: number, locale: Locale): string {
  if (!sec || sec <= 0) return '—'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = sec % 60
  if (h > 0) return t(locale, 'uptimeHoursMinutes', { h, m })
  if (m > 0) return t(locale, 'uptimeMinutesSeconds', { m, s })
  return t(locale, 'uptimeSeconds', { s })
}

// Used only when the host report has no presets: with nothing known about the
// screen, no size can be called HiDPI (internal/host/display.go).
const DEFAULT_DISPLAY_PRESETS: DisplayPreset[] = [
  { resolution: '1920x1080', label: '1920 × 1080', hidpi: false, recommended: true },
  { resolution: '2560x1440', label: '2560 × 1440', hidpi: false },
  { resolution: '2880x1800', label: '2880 × 1800', hidpi: false },
]

/** Extract 1-based monitor index from Windows device names like `\\.\DISPLAY2`. */
function displayNumber(name: string | undefined, fallbackIndex = 1): number {
  const m = /display(\d+)$/i.exec((name ?? '').trim())
  return m ? Number(m[1]) : fallbackIndex
}

const GENERIC_MONITOR_RE = /^(?:generic\s+(?:non-)?pnp\s+monitor|generic\s+monitor|通用(?:非)?即插即用监视器)$/i

function cleanDisplayModel(friendlyName: string | undefined): string {
  const s = (friendlyName ?? '').trim()
  if (!s || /^\\\\\.\\/i.test(s) || GENERIC_MONITOR_RE.test(s)) return ''
  return s
}

/** Human-readable display title such as "Display 1 · DELL U2723QE" or "Display 2". */
export function humanDisplayTitle(
  d: Pick<DisplayInfo, 'name' | 'friendly_name'>,
  fallbackIndex: number,
  numberedLabel: (n: number) => string,
): string {
  const base = numberedLabel(displayNumber(d.name, fallbackIndex))
  const model = cleanDisplayModel(d.friendly_name)
  return model ? `${base} · ${model}` : base
}

/** Human-readable fallback title for a disconnected saved target display string. */
export function humanDisplayFallbackName(rawName: string, numberedLabel: (n: number) => string): string {
  return numberedLabel(displayNumber(rawName))
}

/** Concise specs for a physical display option: "2560 × 1440 · 144 Hz · 150% · Primary". */
export function humanDisplayMeta(d: DisplayInfo, primaryLabel?: string): string {
  const parts: string[] = []
  if (d.width > 0 && d.height > 0) parts.push(`${d.width} × ${d.height}`)
  if (d.refresh_hz && d.refresh_hz > 0) parts.push(`${d.refresh_hz} Hz`)
  parts.push(`${d.scale_pct || 100}%`)
  if (d.primary && primaryLabel) parts.push(primaryLabel)
  return parts.join(' · ')
}

/** Sort physical monitors by display number so Display 1, Display 2… appear in order. */
export function sortDisplaysForPicker(displays: DisplayInfo[]): DisplayInfo[] {
  return displays
    .map((d, idx) => ({ d, idx, num: displayNumber(d.name, idx + 1) }))
    .sort((a, b) => a.num - b.num || Number(b.d.primary) - Number(a.d.primary) || a.idx - b.idx)
    .map((x) => x.d)
}

type Tr = (k: I18nKey, v?: Record<string, string | number>) => string

// The resolution row's description: the target display (or main display) and its scaling.
export function hostDisplayDesc(
  host: HostReport,
  tr: Tr,
  targetDisplay?: DisplayInfo,
  formatNonPrimary?: (d: DisplayInfo) => string,
): string | undefined {
  const d = targetDisplay ?? host.primary_display
  if (!d || d.width <= 0 || d.height <= 0) return undefined
  if (targetDisplay && !targetDisplay.primary && formatNonPrimary) {
    return formatNonPrimary(d)
  }
  return tr('hostDisplayHint', { w: d.width, h: d.height, scale: d.scale_pct || 100 })
}

// How to get a HiDPI (sharp-text) macOS desktop when no window size gives
// one on this screen; undefined when one does.
export function hostDisplayAdvice(host: HostReport, tr: Tr, windowPresets: DisplayPreset[] = recommendedDisplayPresets(host)): string | undefined {
  if (host.hidpi_advice === 'fullscreen' && windowPresets.some((p) => p.hidpi)) return undefined
  const tip: Record<string, I18nKey> = {
    fullscreen: 'hidpiTipFullscreen',
    scale: 'hidpiTipScale',
    unavailable: 'hidpiTipUnavailable',
  }
  const adviceCode = host.hidpi_advice
  const key = adviceCode ? tip[adviceCode] : undefined
  return key ? tr(key) : undefined
}

// "Looks like" size of a HiDPI preset: macOS draws it at half each way.
export function hidpiLooksLike(resolution: string, tr: Tr): string | undefined {
  const m = /^(\d+)\s*[x×]\s*(\d+)$/i.exec(resolution)
  return m ? tr('resLooksLike', { w: Math.round(Number(m[1]) / 2), h: Math.round(Number(m[2]) / 2) }) : undefined
}

export function recommendedDisplayPresets(host: HostReport): DisplayPreset[] {
  if (host.display_presets && host.display_presets.length > 0) {
    return host.display_presets
  }
  return DEFAULT_DISPLAY_PRESETS
}

export interface FullscreenDisplayPreset extends DisplayPreset {
  native?: boolean
  scaleBadge?: string
  scaleToFit?: boolean
}

/** Scaling into a window is opt-in, not an automatic fullscreen-to-window fallback. */
export function canKeepDisplayPreset(preset: FullscreenDisplayPreset, resolution: string | undefined, borderless: boolean): boolean {
  const normalize = (value: string) => value.trim().toLowerCase().replace(/\s+/g, '').replace('×', 'x')
  return resolution !== undefined && normalize(preset.resolution) === normalize(resolution) && (borderless || !preset.scaleToFit)
}

/** Preserve fit recommendations; fixed-mode runtimes can scale native guest pixels into a window. */
export function windowDisplayPresets(host: HostReport, fixedModeSupported: boolean): FullscreenDisplayPreset[] {
  const presets = recommendedDisplayPresets(host)
  const d = host.primary_display
  if (!fixedModeSupported || !d || d.width < 2560 || d.height < 1440 || d.width > 5120 || d.height > 3200) return presets
  const resolution = `${d.width}x${d.height}`
  if (presets.some((p) => p.resolution === resolution)) return presets
  return [...presets, {
    resolution,
    label: `${d.width} × ${d.height}`,
    hidpi: !!host.fullscreen_hidpi,
    scaleToFit: true,
  }]
}

/**
 * Resolution presets for borderless fullscreen mode, decoupled from the host
 * monitor's physical pixels (requires runtime with display-fixed-mode patch
 * for non-native sizes). On a 4K screen, 5120x2880 renders 2x HiDPI and
 * downscales to 3840x2160 for a crisp 1.5x ("looks like 2560x1440") desktop.
 */
export function fullscreenDisplayPresets(host: HostReport): FullscreenDisplayPreset[] {
  const d = host.primary_display
  if (!d || d.width <= 0 || d.height <= 0) {
    return [
      { resolution: '5120x2880', label: '5120 × 2880', hidpi: true, scaleBadge: '1.5×' },
      { resolution: '3840x2160', label: '3840 × 2160', hidpi: true, native: true, recommended: true },
      { resolution: '2560x1440', label: '2560 × 1440', hidpi: false },
    ]
  }
  const w = d.width
  const h = d.height
  const scalePct = d.scale_pct || 100
  const align16 = (n: number) => Math.max(16, Math.floor(n / 16) * 16)
  const align2 = (n: number) => Math.max(2, Math.floor(n / 2) * 2)
  const out: FullscreenDisplayPreset[] = []
  const seen = new Set<string>()
  const push = (p: FullscreenDisplayPreset) => {
    if (!seen.has(p.resolution)) {
      seen.add(p.resolution)
      out.push(p)
    }
  }

  // 1.5× HiDPI supersampling for ~4K+ displays (e.g. 3840×2160 -> 5120×2880,
  // 3840×2400 -> 5120×3200; macOS renders 2× HiDPI = looks like 2560×1440 / 1600).
  if (w >= 3200) {
    const sw = align16((w * 4) / 3)
    const sh = align2((h * 4) / 3)
    if (sw <= 5120 && sh <= 3200 && (sw !== w || sh !== h)) {
      push({
        resolution: `${sw}x${sh}`,
        label: `${sw} × ${sh}`,
        hidpi: true,
        scaleBadge: '1.5×',
        recommended: scalePct >= 125 && scalePct < 175,
      })
    }
  } else if (w >= 1920) {
    // Supersampled 2× HiDPI for 1080p / 1440p displays (capped at 5120×3200;
    // on 2560×1440, 3840×2160 gives crisp "looks like 1920×1080").
    const factor = w <= 1920 ? 2 : 1.5
    const sw = Math.min(5120, align16(w * factor))
    const sh = Math.min(3200, align2((sw * h) / w))
    if (sw >= 3840 && sh >= 2160 && (sw !== w || sh !== h)) {
      push({
        resolution: `${sw}x${sh}`,
        label: `${sw} × ${sh}`,
        hidpi: true,
      })
    }
  }

  // Native 1:1 monitor resolution (zero-copy blit path).
  const nativeRecommended = !out.some((p) => p.recommended)
  push({
    resolution: `${w}x${h}`,
    label: `${w} × ${h}`,
    hidpi: !!host.fullscreen_hidpi,
    native: true,
    recommended: nativeRecommended,
  })

  // 1× scaled option for 4K+ monitors (e.g. 2560×1440 on 4K = 1.5× logical size without HiDPI).
  if (w >= 3840) {
    const lw = align16((w * 2) / 3)
    const lh = align2((h * 2) / 3)
    if (lw >= 1920 && lh >= 1080) {
      push({
        resolution: `${lw}x${lh}`,
        label: `${lw} × ${lh}`,
        hidpi: false,
      })
    }
  }

  return out
}

export function resolveAutoDisplayPreset(
  host: HostReport,
  borderless: boolean,
  fixedModeSupported: boolean,
): FullscreenDisplayPreset {
  if (!borderless) {
    const presets = recommendedDisplayPresets(host)
    return presets.find((p) => p.recommended) ?? presets[0]
  }
  const d = host.primary_display
  if (!d || d.width <= 0 || d.height <= 0) {
    return {
      resolution: '1920x1080',
      label: '1920 × 1080',
      hidpi: false,
      native: true,
      recommended: true,
    }
  }
  const fsPresets = fullscreenDisplayPresets(host)
  if (fixedModeSupported) {
    return fsPresets.find((p) => p.recommended) ?? fsPresets[0]
  }
  return {
    resolution: `${d.width}x${d.height}`,
    label: `${d.width} × ${d.height}`,
    hidpi: !!host.fullscreen_hidpi,
    native: true,
    recommended: true,
  }
}

export function recommendedResolution(host: HostReport): string {
  if (host.recommended_resolution) return host.recommended_resolution
  const rec = recommendedDisplayPresets(host).find((p) => p.recommended)
  return rec?.resolution ?? '1920x1080'
}

interface GuestLangPreset {
  value: string
  labelKey: I18nKey
  detailKey?: I18nKey
}

export const GUEST_LANG_PRESETS: GuestLangPreset[] = [
  { value: 'zh-Hans:0', labelKey: 'guestLangZhHansUS', detailKey: 'guestKbdUSRecommended' },
  { value: 'zh-Hans:252', labelKey: 'guestLangZhHansUS', detailKey: 'guestKbdPinyin' },
  { value: 'zh-Hant:0', labelKey: 'guestLangZhHantUS', detailKey: 'guestKbdUS' },
  { value: 'en-US:0', labelKey: 'guestLangEnUS' },
  { value: 'ja-JP:0', labelKey: 'guestLangJaJP', detailKey: 'guestKbdUS' },
  { value: 'ko-KR:0', labelKey: 'guestLangKoKR', detailKey: 'guestKbdUS' },
]

export function guestLangOptions(locale: Locale): Array<{ value: string; label: string; detail?: string }> {
  return GUEST_LANG_PRESETS.map((p) => ({
    value: p.value,
    label: t(locale, p.labelKey),
    detail: p.detailKey ? t(locale, p.detailKey) : undefined,
  }))
}

export function defaultGuestLang(locale: Locale): string {
  const l = locale.toLowerCase()
  if (l === 'zh-tw' || l === 'zh-hk' || l === 'zh-mo' || l.startsWith('zh-hant')) return 'zh-Hant:0'
  if (l.startsWith('zh')) return 'zh-Hans:0'
  if (l.startsWith('ja')) return 'ja-JP:0'
  if (l.startsWith('ko')) return 'ko-KR:0'
  return 'en-US:0'
}

export function resolveGuestLang(locale: Locale, code: string | undefined): { label: string; detail?: string } {
  const target = code || defaultGuestLang(locale)
  const hit = GUEST_LANG_PRESETS.find((p) => p.value === target)
  if (!hit) return { label: target }
  const label = t(locale, hit.labelKey)
  const detail = hit.detailKey ? t(locale, hit.detailKey) : undefined
  return { label, detail }
}

export function guestLangLabel(locale: Locale, code: string | undefined): string {
  const { label, detail } = resolveGuestLang(locale, code)
  return detail ? `${label} (${detail})` : label
}

/**
 * A change saved while the VM runs, as the user would say it:
 * `memory 8G→16G` becomes "内存 8 GB → 16 GB". Field names come from
 * PendingChange in internal/app/app.go.
 */
export function pendingChangeText(locale: Locale, p: { field: string; from: string; to: string }, host: HostReport): string {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const bool = (v: string) => tr(v === 'true' ? 'on' : 'off')
  const lang = (v: string) => resolveGuestLang(locale, v).label
  const fields: Record<string, { label: I18nKey; fmt: (v: string) => string }> = {
    cpus: { label: 'factCPU', fmt: (v) => tr('cores', { n: v }) },
    memory: { label: 'factMemory', fmt: (v) => formatMemory(v, locale) },
    resolution: { label: 'resolution', fmt: resolutionLabel },
    auto_resolution: { label: 'autoResolution', fmt: bool },
    gpu: { label: 'factGraphics', fmt: (v) => gpuLabel(locale, v, host) },
    displays: { label: 'displays', fmt: (v) => v },
    borderless: { label: 'borderless', fmt: bool },
    lock_aspect_ratio: { label: 'lockAspectRatio', fmt: bool },
    nested_virt: { label: 'nestedVirtLabel', fmt: bool },
    audio: { label: 'fieldAudio', fmt: bool },
    audio_backend: { label: 'fieldAudio', fmt: (v) => v },
    guest_lang: { label: 'specLang', fmt: lang },
  }
  const f = fields[p.field]
  if (!f) return `${p.field} ${p.from} → ${p.to}`
  return `${tr(f.label)} ${f.fmt(p.from)} → ${f.fmt(p.to)}`
}
