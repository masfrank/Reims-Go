import { Cpu, HardDrive, MemoryStick, Monitor } from 'lucide-react'
import React from 'react'
import { I18nKey, t } from '../../i18n'
import {
  controllerLabel,
  formatBytes,
  formatDiskUsage,
  formatMemory,
  graphicsLabel,
  graphicsParts,
  parseMemoryGB,
} from '../../lib/format'
import { HostReport, Locale, VMDetail, VMInfo, VMStats } from '../../types'
import { Tip } from '../../ui/controls'

const clampPct = (v: number) => Math.min(100, Math.max(0, v))

export type MetricField = 'cpu' | 'mem' | 'disk' | 'gfx'

interface MetricCardItem {
  key: MetricField
  icon: React.ReactNode
  label: string
  value: string
  secondary?: string
  tip: string
  pct?: number
  idle: boolean
}

interface Props {
  locale: Locale
  running: boolean
  detail: VMDetail | null
  vmInfo?: VMInfo | null
  isMacOSDriver: boolean
  guestFamily: string
  host: HostReport
  stats: VMStats | null
  onInspectField?: (field: MetricField) => void
}

function buildMetrics({ locale, running, detail, vmInfo, isMacOSDriver, host, stats }: Props): MetricCardItem[] {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const items: MetricCardItem[] = []
  const live = running && !!stats

  if (detail) {
    const cpuPct = live ? clampPct(stats!.cpu_percent || 0) : 0
    const memGB = parseMemoryGB(detail.memory) ?? 0
    const rss = live ? stats!.memory_rss_bytes : 0
    const memPct = memGB > 0 && rss > 0 ? clampPct((rss / (memGB * 1024 ** 3)) * 100) : 0
    const mem = formatMemory(detail.memory, locale)
    const gfx = graphicsLabel(locale, detail, host)
    const gfxSplit = graphicsParts(locale, detail, host)
    const diskKnown = !!stats && stats.disk_virtual_bytes > 0 && stats.disk_actual_bytes > 0
    const diskPct = diskKnown ? clampPct((stats!.disk_actual_bytes / stats!.disk_virtual_bytes) * 100) : 0
    const diskController = controllerLabel(detail.disk_controller)

    items.push(
      {
        key: 'cpu',
        icon: <Cpu size={13} aria-hidden="true" />,
        label: tr('factCPU'),
        value: tr('cores', { n: detail.cpus }),
        secondary: live ? `${Math.round(cpuPct)}%` : undefined,
        tip: live ? tr('specCPULiveTip', { n: detail.cpus, pct: Math.round(cpuPct) }) : tr('specCPUTip', { n: detail.cpus }),
        pct: cpuPct,
        idle: !live,
      },
      {
        key: 'mem',
        icon: <MemoryStick size={13} aria-hidden="true" />,
        label: tr('factMemory'),
        value: mem,
        secondary: live && memPct > 0 ? `${Math.round(memPct)}%` : undefined,
        tip: live && rss > 0 ? tr('specMemLiveTip', { mem, used: formatBytes(rss, locale) }) : tr('specMemTip', { mem }),
        pct: memPct,
        idle: !live || memPct <= 0,
      },
      {
        key: 'disk',
        icon: <HardDrive size={13} aria-hidden="true" />,
        label: tr('factDisk'),
        value: diskKnown ? formatBytes(stats!.disk_actual_bytes, locale) : diskController,
        secondary: diskKnown ? `/ ${formatBytes(stats!.disk_virtual_bytes, locale)}` : undefined,
        tip: diskKnown
          ? `${formatDiskUsage(stats!.disk_actual_bytes, stats!.disk_virtual_bytes, locale)} · ${diskController}`
          : diskController,
        pct: diskKnown ? diskPct : undefined,
        idle: !diskKnown,
      },
      {
        key: 'gfx',
        icon: <Monitor size={13} aria-hidden="true" />,
        label: tr('factGraphics'),
        value: gfxSplit.primary,
        secondary: gfxSplit.secondary || undefined,
        tip: tr('specGraphicsTip', { gfx }),
        idle: !live,
      },
    )
  } else if (vmInfo && !isMacOSDriver) {
    if ((vmInfo.cpus ?? 0) > 0) {
      const cpus = vmInfo.cpus ?? 0
      const cpuPct = live ? clampPct(stats!.cpu_percent || 0) : 0
      items.push({
        key: 'cpu',
        icon: <Cpu size={13} aria-hidden="true" />,
        label: tr('factCPU'),
        value: tr('cores', { n: cpus }),
        secondary: live ? `${Math.round(cpuPct)}%` : undefined,
        tip: live ? tr('specCPULiveTip', { n: cpus, pct: Math.round(cpuPct) }) : tr('specCPUTip', { n: cpus }),
        pct: cpuPct,
        idle: !live,
      })
    }
    if (vmInfo.memory) {
      const memGB = parseMemoryGB(vmInfo.memory) ?? 0
      const rss = live ? stats!.memory_rss_bytes : 0
      const memPct = memGB > 0 && rss > 0 ? clampPct((rss / (memGB * 1024 ** 3)) * 100) : 0
      const mem = formatMemory(vmInfo.memory, locale)
      items.push({
        key: 'mem',
        icon: <MemoryStick size={13} aria-hidden="true" />,
        label: tr('factMemory'),
        value: mem,
        secondary: live && memPct > 0 ? `${Math.round(memPct)}%` : undefined,
        tip: live && rss > 0 ? tr('specMemLiveTip', { mem, used: formatBytes(rss, locale) }) : tr('specMemTip', { mem }),
        pct: memPct,
        idle: !live || memPct <= 0,
      })
    }
  }
  return items
}

export const VMSummary: React.FC<Props> = (props) => {
  const items = buildMetrics(props)
  if (items.length === 0) return null
  const clickable = !!props.onInspectField && props.isMacOSDriver
  return (
    <div
      className={`vm-metrics rg-p-vm-summary${props.running ? ' is-live' : ''}`}
      data-count={items.length}
      style={{ '--metric-cols': items.length } as React.CSSProperties}
      role="list"
      data-rg-slot="vm.card"
    >
      {items.map((item) => {
        const inner = (
          <>
            <span className="vm-metric-top">
              <span className="vm-metric-icon">{item.icon}</span>
              <span className="vm-metric-label">{item.label}</span>
            </span>
            <span className="vm-metric-mid">
              <span className="vm-metric-val tnum">{item.value}</span>
              {item.secondary && <span className="vm-metric-sub mono tnum">{item.secondary}</span>}
            </span>
            <span className="vm-metric-bar" data-idle={item.pct === undefined || item.idle || undefined} aria-hidden="true">
              {item.pct !== undefined && (
                <span
                  className="vm-metric-fill"
                  style={{ transform: `scaleX(${item.idle ? 0 : Math.max(0.05, item.pct / 100)})` }}
                />
              )}
            </span>
          </>
        )
        return (
          <Tip key={item.key} label={item.tip}>
            {clickable ? (
              <button
                type="button"
                className="vm-metric-card is-interactive"
                role="listitem"
                onClick={() => props.onInspectField?.(item.key)}
              >
                {inner}
              </button>
            ) : (
              <div className="vm-metric-card" role="listitem" tabIndex={0}>
                {inner}
              </div>
            )}
          </Tip>
        )
      })}
    </div>
  )
}
