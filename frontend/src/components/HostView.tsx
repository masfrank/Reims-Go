import {
  AlertTriangle,
  ChevronRight,
  CircleCheck,
  Cpu,
  FolderOpen,
  PackagePlus,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Trash,
} from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../i18n/domains/settings.gen'
import '../i18n/domains/wizard.gen'
import { I18nKey, t } from '../i18n'
import { STAMBHA_RUNTIME_KIND } from '../lib/endpoints'
import { formatBytes, gpuCompatHint, gpuKey, gpuMetaLine, sameGPU } from '../lib/format'
import { isAppleSilicon } from '../lib/guestDrivers'
import { getHostAdviceFlags } from '../lib/hostAdvice'
import { describeHostWHPX, hasHypervisorBlockingWork } from '../lib/hypervisor'
import { isDefaultRuntime, runtimePackages, sameRuntimeId } from '../lib/runtimeStatus'
import { AppState, Locale, StorageBreakdown, Task } from '../types'
import { Button, IconButton } from '../ui/controls'
import { api } from '../wails'
import { HypervisorConfirmModal } from './appSettings/HypervisorSettingsSection'
import { formatQemuVersion, RuntimeOnline } from './RuntimeOnline'

interface Props {
  state: AppState
  locale: Locale
  onRefresh: () => Promise<void>
  onOpenTroubleshoot?: () => void
  hostReady: boolean
  onError: (title: string, e: unknown) => void
  onToast?: (title: string) => void
  runtimeTask: Task | null
  onChannel: (alpha: boolean) => void
  onInstallRuntime: (commit: string) => void
  onImportRuntime: () => Promise<void>
  onCancelTask: (id: string) => void
}

interface EnvCheckItem {
  id: string
  label: string
  value: string
  ok: boolean
}

export const HostView: React.FC<Props> = ({
  state,
  locale,
  onRefresh,
  onOpenTroubleshoot,
  hostReady,
  onError,
  onToast,
  runtimeTask,
  onChannel,
  onInstallRuntime,
  onImportRuntime,
  onCancelTask,
}) => {
  const [importing, setImporting] = useState(false)
  const [enabling, setEnabling] = useState(false)
  const [confirmHypervisorEnable, setConfirmHypervisorEnable] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState('')
  const [latestRuntimeCommit, setLatestRuntimeCommit] = useState('')
  const [removing, setRemoving] = useState('')
  const [storage, setStorage] = useState<StorageBreakdown | null>(null)
  const [envExpanded, setEnvExpanded] = useState(false)
  const [hwExpanded, setHwExpanded] = useState(false)
  const { host, config, runtimes } = state
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  useEffect(() => {
    let live = true
    api.GetStorageBreakdown()
      .then((s) => { if (live) setStorage(s) })
      .catch((e) => console.warn('[host] GetStorageBreakdown failed:', e))
    return () => { live = false }
  }, [config?.data_root, state.vms?.length, state.runtimes?.length])

  const nativeHost = isAppleSilicon(host)
  const virtualization = nativeHost ? {
    short: tr(hostReady ? 'hostReady' : 'hostNeedsAction'),
    hint: host.apple_virtualization?.detail,
    tone: hostReady ? 'ok' : 'warn',
    canEnable: false,
  } : describeHostWHPX(locale, host)

  const guard = (fn: () => Promise<unknown>) => async () => {
    try {
      await fn()
      await onRefresh()
    } catch (e) {
      onError(tr('failGeneric'), e)
    }
  }
  const activateRuntime = (commit: string) => guard(() => api.UseRuntime(commit))()

  const enableWHPX = async () => {
    setConfirmHypervisorEnable(false)
    setEnabling(true)
    try {
      const changed = await api.SetHypervisorBoot(true)
      if (!changed) return
      onToast?.(tr('toastHypervisorPendingOn'))
      await onRefresh()
    } catch (e) {
      onError(tr('failGeneric'), e)
    } finally {
      setEnabling(false)
    }
  }

  const importRuntime = async () => {
    setImporting(true)
    try {
      await onImportRuntime()
    } finally {
      setImporting(false)
    }
  }

  const removeRuntime = async (commit: string) => {
    setRemoving(commit)
    try {
      await api.RemoveRuntime(commit)
      setConfirmDelete('')
      onToast?.(tr('runtimeDeleted', { commit }))
      await onRefresh()
    } catch (e) {
      onError(tr('failDelete'), e)
    } finally {
      setRemoving('')
    }
  }

  const openDataRoot = () => {
    if (!dataRootPath) return
    api.OpenDataRootFolder().catch((e) => onError(tr('failOpenFolder'), e))
  }

  const gpuKind = (k: string) =>
    tr(k === 'discrete' ? 'gpuDiscrete' : k === 'integrated' ? 'gpuIntegrated' : k === 'virtual' ? 'gpuVirtual' : 'gpuUnknown')

  const realGPUs = (host.gpus ?? []).filter((g) => g.kind !== 'virtual')
  const blockingWork = hasHypervisorBlockingWork(state.vms, state.transitions)

  const adviceFlags = getHostAdviceFlags(state, hostReady)
  const dataRootPath = adviceFlags.dataRootPath

  // Build actionable advice items
  const advices: { id: string; icon: 'sparkles' | 'shield'; title: string; desc: string; actionLabel?: string; busy?: boolean; onAction?: () => void }[] = []
  if (adviceFlags.virtualization) {
    advices.push({
      id: 'whpx',
      icon: 'shield',
      title: `${tr(nativeHost ? 'appleVirtualizationTitle' : 'whpxTitle')}：${virtualization.short}`,
      desc: virtualization.hint || tr('hostNeedsAction'),
      actionLabel: virtualization.canEnable ? tr('enableWHPX') : undefined,
      busy: enabling,
      onAction: virtualization.canEnable ? () => setConfirmHypervisorEnable(true) : undefined,
    })
  }
  if (adviceFlags.processorScheduling) {
    advices.push({
      id: 'sched',
      icon: 'sparkles',
      title: tr('optSchedTitle'),
      desc: tr('optSchedNowPrograms'),
      actionLabel: tr('optSchedOpen'),
      onAction: () => { api.OpenProcessorScheduling().catch((e) => onError(tr('failGeneric'), e)) },
    })
  }
  if (adviceFlags.defenderExclusion) {
    advices.push({
      id: 'defender',
      icon: 'shield',
      title: tr('defenderExclusionTitle'),
      desc: tr('defenderExclusionDesc', { path: dataRootPath }),
      actionLabel: tr('defenderOpenSecurity'),
      onAction: () => { api.OpenWindowsSecurityExclusions().catch((e) => onError(tr('failGeneric'), e)) },
    })
  }

  // Compute dynamic environment checks instead of static "healthy" badge
  const hasUsableRuntime = nativeHost || Boolean(state.active_runtime)
  const checks: EnvCheckItem[] = [
    {
      id: 'virt',
      label: tr(nativeHost ? 'appleVirtualizationTitle' : 'whpxTitle'),
      value: virtualization.short,
      ok: virtualization.tone === 'ok',
    },
  ]
  if (!nativeHost) {
    checks.push({
      id: 'runtime',
      label: tr('hostRuntime'),
      value: state.active_runtime?.commit ? state.active_runtime.commit.slice(0, 10) : tr('hostNeedsAction'),
      ok: Boolean(state.active_runtime),
    })
  }
  if (host.recommended_gpu?.name) {
    checks.push({
      id: 'gpu',
      label: tr('hostGPUs'),
      value: host.recommended_gpu.name,
      ok: host.recommended_gpu.compat !== 'unsupported',
    })
  }
  if (host.memory_usage_known || host.total_ram_gb > 0) {
    checks.push({
      id: 'ram',
      label: tr('hostRAM'),
      value: host.memory_usage_known
        ? tr('hostRAMAvail', { n: host.avail_ram_gb.toFixed(1) })
        : tr('hostRAMTotal', { n: host.total_ram_gb.toFixed(1) }),
      ok: !host.memory_usage_known || host.avail_ram_gb >= 4,
    })
  }
  if (host.free_disk_gb > 0) {
    checks.push({
      id: 'disk',
      label: tr('hostDisk'),
      value: tr('footerDiskValue', { gb: Math.round(host.free_disk_gb) }),
      ok: host.free_disk_gb >= 15,
    })
  }

  const passedChecks = checks.filter((c) => c.ok).length
  const failedChecks = checks.length - passedChecks
  const envHealthy = failedChecks === 0 && virtualization.tone === 'ok'

  const envParts: string[] = []
  if (virtualization.tone === 'ok') envParts.push(tr(nativeHost ? 'appleVirtualizationTitle' : 'whpxTitle'))
  if (state.active_runtime?.commit) envParts.push(state.active_runtime.commit.slice(0, 10))
  if (host.recommended_gpu?.name) envParts.push(host.recommended_gpu.name)
  if (host.p_core_count > 0 && host.e_core_count > 0) envParts.push(`${host.p_core_count}P+${host.e_core_count}E`)
  else if (host.logical_cpus > 0) envParts.push(tr('hostCoresThreads', { c: host.physical_cores, t: host.logical_cpus }))
  if (host.memory_usage_known) envParts.push(tr('hostRAMAvail', { n: host.avail_ram_gb.toFixed(1) }))
  else if (host.total_ram_gb > 0) envParts.push(tr('hostRAMTotal', { n: host.total_ram_gb.toFixed(1) }))

  const otherRuntimePackages = runtimePackages(runtimes ?? []).filter(({ runtime, legacy }) => !runtime.active && !legacy?.active)

  const runtimeSection = !nativeHost ? (
    <section className="section">
      <div className="section-title">
        <span>{tr('hostRuntime')}</span>
        <Button className="runtime-import-btn" variant="secondary" icon={<PackagePlus size={13} aria-hidden="true" />} busy={importing} onClick={importRuntime}>
          {tr('importRuntime')}
        </Button>
      </div>
      <div className="list">
        <RuntimeOnline
          locale={locale}
          channel={config?.runtime_channel === 'alpha' ? 'alpha' : 'stable'}
          installed={runtimes ?? []}
          task={runtimeTask}
          onChannel={onChannel}
          onInstall={onInstallRuntime}
          onActivate={activateRuntime}
          onCancel={onCancelTask}
          onLatestCommit={setLatestRuntimeCommit}
        />
      </div>
      {otherRuntimePackages.length > 0 && (
        <>
          <div className="runtime-sub-head">
            <span>{tr('runtimeOtherInstalled')}</span>
            <span className="section-count">{otherRuntimePackages.length}</span>
          </div>
          <div className="list">
            {otherRuntimePackages.map(({ runtime: rt }) => {
              const stambha = rt.kind === STAMBHA_RUNTIME_KIND
              const ref = stambha ? STAMBHA_RUNTIME_KIND + '/' + rt.commit : rt.commit
              return (
                <div className="row" key={ref}>
                  <div className="row-main">
                    <div className="row-title">
                      <span className="mono">{stambha ? rt.manifest.name || rt.commit : rt.commit}</span>
                      {(stambha || isDefaultRuntime(rt)) && (
                        <span className="badge rg-p-badge">{tr(stambha ? 'armRuntimeLabel' : 'x86RuntimeLabel')}</span>
                      )}
                      {isDefaultRuntime(rt) && latestRuntimeCommit && sameRuntimeId(rt.commit, latestRuntimeCommit) && (
                        <span className="badge rg-p-badge badge-ok">{tr('runtimeLatestBadge')}</span>
                      )}
                    </div>
                    <div className="row-sub">{formatQemuVersion(rt.manifest.qemu_version)}</div>
                  </div>
                  <div className="row-right">
                    {confirmDelete === ref ? (
                      <>
                        <Button variant="ghost" disabled={removing === ref} onClick={() => setConfirmDelete('')}>
                          {tr('cancel')}
                        </Button>
                        <Button variant="danger" busy={removing === ref} onClick={() => removeRuntime(ref)}>
                          {tr('runtimeDeleteConfirm')}
                        </Button>
                      </>
                    ) : (
                      <>
                        {!stambha && (
                          <Button disabled={removing === ref} onClick={() => activateRuntime(rt.commit)}>
                            {tr('activate')}
                          </Button>
                        )}
                        <IconButton
                          label={tr('runtimeDelete')}
                          icon={<Trash size={15} />}
                          disabled={removing !== ''}
                          onClick={() => setConfirmDelete(ref)}
                        />
                      </>
                    )}
                  </div>
                </div>
              )
            })}
          </div>
        </>
      )}
    </section>
  ) : null

  return (
    <div className="page host-health-page">
      <header className="page-head">
        <div className="page-title"><h1>{tr('hostHealthTitle')}</h1></div>
        <div className="actions">
          {onOpenTroubleshoot && (
            <Button variant="ghost" onClick={onOpenTroubleshoot}>{tr('troubleshootTitle')}</Button>
          )}
          <Button variant="secondary" icon={<RefreshCw size={13} aria-hidden="true" />} onClick={() => void onRefresh()}>
            {tr('hostRecheck')}
          </Button>
        </div>
      </header>

      {advices.length > 0 && (
        <section className="section">
          <div className="section-title">{tr('hostAdviceSection')}</div>
          <div className="list">
            {advices.map((a, idx) => (
              <div className="row health-advice-row" key={a.id}>
                <div className="health-advice-left">
                  <span className="health-advice-ic" aria-hidden="true">
                    {a.icon === 'sparkles' ? <Sparkles size={14} /> : <ShieldAlert size={14} />}
                  </span>
                  <div className="row-main">
                    <div className="row-title">{a.title}</div>
                    <div className="row-sub">{a.desc}</div>
                  </div>
                </div>
                {a.actionLabel && a.onAction && (
                  <div className="row-right">
                    <Button variant={idx === 0 ? 'soft-outline' : 'secondary'} busy={a.busy} onClick={a.onAction}>
                      {a.actionLabel}
                    </Button>
                  </div>
                )}
              </div>
            ))}
          </div>
        </section>
      )}

      {!hasUsableRuntime && runtimeSection}

      <div className="list">
        <button
          type="button"
          className="row health-hw-toggle health-env-row"
          aria-expanded={envExpanded}
          onClick={() => setEnvExpanded((v) => !v)}
        >
          <span className="health-env-left">
            {envHealthy
              ? <CircleCheck size={15} className="health-env-ok-ic" aria-hidden="true" />
              : <AlertTriangle size={15} className="health-env-warn-ic" aria-hidden="true" />}
            <span className="health-env-title">
              {envHealthy ? tr('hostEnvNormal', { n: Math.max(1, passedChecks) }) : tr('hostNeedsAction')}
            </span>
            {!envHealthy && (
              <span className="badge rg-p-badge badge-warn">
                {tr('hostAdvicePendingCount', { n: Math.max(1, failedChecks) })}
              </span>
            )}
            {envParts.length > 0 && <span className="health-env-summary">{envParts.join(' · ')}</span>}
          </span>
          <ChevronRight size={14} className={`muted health-chev${envExpanded ? ' is-open' : ''}`} aria-hidden="true" />
        </button>

        {envExpanded && (
          <div className="health-hw-body health-env-checks">
            {checks.map((c) => (
              <div className="health-check-item" key={c.id}>
                <span className="health-check-left">
                  {c.ok
                    ? <CircleCheck size={13} className="health-env-ok-ic" aria-hidden="true" />
                    : <AlertTriangle size={13} className="health-env-warn-ic" aria-hidden="true" />}
                  <span className="health-check-label">{c.label}</span>
                </span>
                <span className={`health-check-val${c.ok ? '' : ' warn-text'}`}>{c.value}</span>
              </div>
            ))}
          </div>
        )}

        <button
          type="button"
          className="row health-hw-toggle"
          aria-expanded={hwExpanded}
          onClick={() => setHwExpanded((v) => !v)}
        >
          <span className="health-env-left">
            <Cpu size={15} className="muted" aria-hidden="true" />
            <span className="health-env-title">{tr('hostHardwareInfo')}</span>
          </span>
          <ChevronRight size={14} className={`muted health-chev${hwExpanded ? ' is-open' : ''}`} aria-hidden="true" />
        </button>

        {hwExpanded && (
          <div className="health-hw-body">
            {!nativeHost && realGPUs.length > 0 && (
              <div className="health-hw-block">
                <div className="health-hw-sub">{tr('hostGPUs')}</div>
                {realGPUs.map((g, idx) => {
                  const meta = gpuMetaLine(g)
                  const hint = gpuCompatHint(locale, g)
                  const isRec = sameGPU(host.recommended_gpu, g)
                  return (
                    <div className="health-hw-item" key={gpuKey(g, idx)}>
                      <div className="row-title" title={g.vulkan_icd}>
                        {g.name}
                        <span className={`badge rg-p-badge ${g.kind === 'discrete' ? 'badge-accent' : ''}`}>{gpuKind(g.kind)}</span>
                        {g.compat === 'unsupported' && <span className="badge rg-p-badge badge-warn">{tr('gpuCompatUnsupported')}</span>}
                        {g.compat === 'warn' && <span className="badge rg-p-badge badge-warn">{tr('gpuCompatWarn')}</span>}
                        {isRec && g.compat !== 'warn' && g.compat !== 'unsupported' && <span className="badge rg-p-badge badge-ok">{tr('gpuRecommended')}</span>}
                      </div>
                      {meta && <div className="row-sub">{meta}</div>}
                      {hint && <div className="row-sub warn-text">{hint}</div>}
                    </div>
                  )
                })}
              </div>
            )}
            {(host.displays?.length ?? 0) > 0 && (
              <div className="health-hw-block">
                <div className="health-hw-sub">{tr('hostDisplays')}</div>
                {(host.displays ?? []).map((d, idx) => (
                  <div className="health-hw-item" key={d.name || idx}>
                    <div className="row-title">
                      {d.width} × {d.height}
                      {d.refresh_hz ? ` @ ${d.refresh_hz}Hz` : ''}
                      <span className="badge rg-p-badge">{d.scale_pct || 100}%</span>
                      {d.primary && <span className="badge rg-p-badge badge-ok">{tr('hostDisplayPrimary')}</span>}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      {storage && storage.total_bytes > 0 && (() => {
        const tot = Math.max(storage.total_bytes, 1)
        const vmsPct = (storage.vms_bytes / tot) * 100
        const instPct = (storage.installers_bytes / tot) * 100
        const rtPct = (storage.runtimes_bytes / tot) * 100
        return (
          <section className="card rg-p-card health-storage-card">
            <div className="health-storage-head">
              <div className="health-storage-left">
                <span className="health-storage-title">{tr('dataRootReadOnlyFolder')}</span>
                {config?.data_root && <span className="health-storage-path mono">{config.data_root}</span>}
                {config?.data_root && (
                  <IconButton small label={tr('openFolder')} icon={<FolderOpen size={13} aria-hidden="true" />} onClick={openDataRoot} />
                )}
              </div>
              <span className="health-storage-tot mono">
                {formatBytes(storage.total_bytes, locale)}
                {host.free_disk_gb > 0 ? ` · ${tr('footerDiskValue', { gb: Math.round(host.free_disk_gb) })}` : ''}
              </span>
            </div>
            <div className="storage-bar" aria-hidden="true">
              {vmsPct > 0 && <div className="storage-seg-vms" style={{ width: `${vmsPct}%` }} />}
              {instPct > 0 && <div className="storage-seg-inst" style={{ width: `${instPct}%` }} />}
              {rtPct > 0 && <div className="storage-seg-rt" style={{ width: `${rtPct}%` }} />}
            </div>
            <div className="storage-legend">
              <span className="storage-legend-item">
                <span className="storage-dot storage-seg-vms" aria-hidden="true" />
                {tr('storageVMs')} · {formatBytes(storage.vms_bytes, locale)}
              </span>
              <span className="storage-legend-item">
                <span className="storage-dot storage-seg-inst" aria-hidden="true" />
                {tr('storageInstallers')} · {formatBytes(storage.installers_bytes, locale)}
              </span>
              <span className="storage-legend-item">
                <span className="storage-dot storage-seg-rt" aria-hidden="true" />
                {tr('storageRuntimes')} · {formatBytes(storage.runtimes_bytes, locale)}
              </span>
            </div>
          </section>
        )
      })()}

      {hasUsableRuntime && runtimeSection}

      {confirmHypervisorEnable && (
        <HypervisorConfirmModal
          locale={locale}
          host={host}
          enable
          busy={enabling}
          blockingWork={blockingWork}
          onClose={() => setConfirmHypervisorEnable(false)}
          onConfirm={() => void enableWHPX()}
        />
      )}
    </div>
  )
}
