import { AlertTriangle, Check, ChevronDown, ChevronUp, Clock, Download, ExternalLink, Info, LoaderCircle, Pause, Plus, Trash, X } from 'lucide-react'
import React, { useEffect, useRef, useState } from 'react'
import '../i18n/domains/settings.gen'
import '../i18n/domains/wizard.gen'
import { WordmarkLoader } from '../components/WordmarkLoader'
import { I18nKey, parseAppError, t } from '../i18n'
import { macOSMajor } from './macosRelease'
import { isAppleSilicon } from '../lib/guestDrivers'
import { matchesRestoreImage, restoreImagePathMissing } from '../lib/restoreImages'
import {
  ActiveInstallerMatch,
  findActiveCachedTask,
  findActiveInstallerTask,
  groupUnmatchedInstallerTasks,
  isActiveInstallerTask,
  isInstallerTask,
  taskDetail,
  taskInstallerKey,
  taskInstallerKind,
  taskInstallerPhase,
  taskInstallerVersion,
  taskStopAction,
  taskTitle,
} from '../lib/tasks'
import { CachedInstaller, HostReport, Locale, Release, Task } from '../types'
import { Button, IconButton } from '../ui/controls'
import { api } from '../wails'
import { VersionArt } from './VersionArt'

const APPLE_SLA_URL = 'https://www.apple.com/legal/sla'

interface Props {
  locale: Locale
  host: HostReport
  tasks: Task[]
  refreshSignal?: number
  onBusyChange?: (busy: boolean) => void
  onCreateWithInstaller: (item: CachedInstaller) => void
  onError: (title: string, e: unknown) => void
  onToast: (title: string) => void
}

const gb = (b: number) => (b >= 1e9 ? `${(b / 1e9).toFixed(1)} GB` : `${Math.max(1, Math.ceil(b / 1e6))} MB`)
const needBytes = (r: Release) => r.size * 1.1

type ReleaseGroup = { key: string; title: string; major: number | null; releases: Release[] }

type DownloadedRow = {
  key: string
  title: string
  version: string
  kind: CachedInstaller['kind']
  cached?: CachedInstaller
  active: ActiveInstallerMatch | null
}

/** Newest point release first, one card per macOS major version. */
function groupReleases(releases: Release[]): ReleaseGroup[] {
  const groups = new Map<string, ReleaseGroup>()
  for (const release of releases) {
    const major = macOSMajor(release.version, release.title)
    const key = major === null ? release.title : String(major)
    const group = groups.get(key) ?? { key, title: release.title, major, releases: [] }
    group.releases.push(release)
    groups.set(key, group)
  }
  return [...groups.values()]
    .map((group) => ({ ...group, releases: group.releases.sort((a, b) => b.version.localeCompare(a.version, undefined, { numeric: true })) }))
    .sort((a, b) => (b.major ?? -1) - (a.major ?? -1) || a.title.localeCompare(b.title))
}

function formatOnlineTitle(version: string): string {
  const v = version.trim()
  if (!v || v.toLowerCase() === 'latest') return 'macOS'
  const words = v.split(/[-_\s]+/).filter(Boolean).map((w) => w[0].toUpperCase() + w.slice(1))
  return `macOS ${words.join(' ')}`
}

/** macOS image source view provided by the built-in `builtin.images.macos` plugin (v2.5 card layout). */
export const InstallersPage: React.FC<Props> = ({
  locale, host, tasks, refreshSignal = 0, onBusyChange, onCreateWithInstaller, onError, onToast,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [cached, setCached] = useState<CachedInstaller[] | null>(null)
  const [cacheError, setCacheError] = useState(false)
  const [releases, setReleases] = useState<Release[] | null>(null)
  const [releasesErr, setReleasesErr] = useState('')
  const [confirmDelete, setConfirmDelete] = useState('')
  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>({})
  const lastRefreshRef = useRef(refreshSignal)
  const onBusyChangeRef = useRef(onBusyChange)
  onBusyChangeRef.current = onBusyChange

  const toggleGroup = (key: string) => {
    setExpandedGroups((prev) => ({ ...prev, [key]: !prev[key] }))
  }

  const releaseKind = isAppleSilicon(host) ? 'ipsw' : 'offline'
  const installerTasks = tasks.filter((task) => isInstallerTask(task) && (releaseKind === 'ipsw') === (taskInstallerKind(task) === 'ipsw'))
  const activeInstallerTasks = installerTasks.filter(isActiveInstallerTask)
  const installerTasksSig = installerTasks
    .map((x) => `${x.id}:${x.status}:${x.installer_phase ?? ''}`)
    .sort()
    .join('|')

  const loadCached = () => api.ListInstallers()
    .then((l) => { setCached(l ?? []); setCacheError(false) })
    .catch((e) => { setCacheError(true); onError(tr('failGeneric'), e) })
  const loadReleases = () => {
    setReleases(null)
    setReleasesErr('')
    api.ListOfflineReleases()
      .then((l) => setReleases(l ?? []))
      .catch((e) => setReleasesErr(parseAppError(e).summary))
  }
  useEffect(() => { loadReleases() }, [])
  useEffect(() => {
    if (refreshSignal !== lastRefreshRef.current) {
      lastRefreshRef.current = refreshSignal
      loadCached()
      loadReleases()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshSignal])
  useEffect(() => {
    onBusyChangeRef.current?.(releases === null && !releasesErr)
  }, [releases, releasesErr])
  useEffect(() => () => { onBusyChangeRef.current?.(false) }, [])
  useEffect(() => {
    setConfirmDelete('')
    loadCached()
  }, [installerTasksSig])

  const openSLA = () => {
    api.OpenURL(APPLE_SLA_URL).catch((e) => onError(tr('failGeneric'), e))
  }

  const matchesRelease = (item: CachedInstaller, r: Release) => releaseKind === 'ipsw'
    ? matchesRestoreImage(item, r.version, r.build)
    : item.kind === 'offline' && item.version === r.version
  const downloaded = (r: Release) => (cached ?? []).find((c) => matchesRelease(c, r) && !!c.path && !c.partial)
  const partial = (r: Release) => (cached ?? []).find((c) => matchesRelease(c, r) && c.partial)
  const missingRestorePath = (r: Release) => releaseKind === 'ipsw' && restoreImagePathMissing(cached ?? [], r.version, r.build)
  const activeForRelease = (version: string) => findActiveInstallerTask(activeInstallerTasks, releaseKind, version)

  const download = (version: string) => {
    api.DownloadInstaller(version).catch((e) => onError(tr('failDownload'), e))
  }

  const cancelTask = (task: Task) => {
    api.CancelTask(task.id).catch((e) => onError(tr('failGeneric'), e))
  }

  const remove = async (name: string) => {
    if (confirmDelete !== name) { setConfirmDelete(name); return }
    setConfirmDelete('')
    try {
      await api.DeleteInstaller(name)
      onToast(tr('toastDeleted', { name }))
      loadCached()
    } catch (e) {
      onError(tr('failDelete'), e)
    }
  }

  const progress = (task: Task) => {
    if (taskInstallerPhase(task) === 'queued') {
      return (
        <span className="task-inline row-sub">
          <Clock size={13} aria-hidden="true" />
          <span>{tr('installersQueuedDesc')}</span>
        </span>
      )
    }
    return (
      <span className="task-inline row-sub">
        <LoaderCircle size={13} className="spin" aria-hidden="true" />
        {task.percent >= 0 && (
          <span className="progress rg-p-progress" aria-hidden="true">
            <span className="progress-fill" style={{ transform: `scaleX(${Math.max(0, Math.min(1, task.percent / 100))})` }} />
          </span>
        )}
        <span>{task.percent >= 0 ? `${Math.floor(task.percent)}%` : ''} {taskDetail(task)}</span>
      </span>
    )
  }

  const remainingGB = (r: Release) => releaseKind === 'ipsw'
    ? Math.max(0, r.size - (partial(r)?.bytes ?? 0)) / (2 ** 30)
    : needBytes(r) / 1e9
  const spaceShort = (r: Release) => !downloaded(r) && !missingRestorePath(r) && !activeForRelease(r.version) && host.free_disk_gb > 0 && host.free_disk_gb < remainingGB(r)

  const releaseAction = (r: Release, emphasize = false) => {
    const active = activeForRelease(r.version)
    if (active) {
      const task = active.primary
      const queued = taskInstallerPhase(task) === 'queued'
      if (queued) return <span className="badge rg-p-badge" role="status">{tr('installersQueued')}</span>
      return (
        <span className="badge rg-p-badge badge-accent installer-active-status" role="status">
          <LoaderCircle size={12} className="spin" aria-hidden="true" />
          <span>
            {task.percent >= 0
              ? tr('installersDownloadingPct', { p: Math.floor(task.percent) })
              : tr('installersDownloading')}
          </span>
        </span>
      )
    }
    const item = downloaded(r)
    if (item) {
      return (
        <Button variant={emphasize ? 'primary' : 'soft'} icon={<Plus size={14} />} onClick={() => onCreateWithInstaller(item)}>
          {tr('installersCreateVM')}
        </Button>
      )
    }
    if (missingRestorePath(r)) return <span className="warn-text" role="status">{tr('installersCacheUnavailable')}</span>
    if (releaseKind === 'ipsw' && cacheError) return <Button onClick={loadCached}>{tr('installersRetry')}</Button>
    return (
      <Button
        variant={emphasize ? 'primary' : 'soft-outline'}
        icon={<Download size={14} />}
        disabled={spaceShort(r) || (releaseKind === 'ipsw' && cached === null)}
        onClick={() => download(r.version)}
      >
        {partial(r) ? tr('installersResume') : tr('installersDownload')}
      </Button>
    )
  }

  const releaseMeta = (r: Release) => {
    const details = [r.posted, r.size > 0 ? gb(r.size) : ''].filter(Boolean).join(' · ')
    if (!details) return null
    return (
      <div className="v2-rel-meta">
        <span>{details}</span>
        {spaceShort(r) && (
          <span className="warn-text">
            {' · '}{tr('installersNoSpace', { need: Math.ceil(remainingGB(r)), free: host.free_disk_gb.toFixed(0) })}
          </span>
        )}
      </div>
    )
  }

  const matchedTaskIDs = new Set<string>()
  const cachedRows: DownloadedRow[] = (cached ?? []).filter((item) => releaseKind !== 'ipsw' || item.kind === 'ipsw').map((c) => {
    const active = findActiveCachedTask(activeInstallerTasks, c)
    if (active) {
      for (const id of active.matchedIDs) matchedTaskIDs.add(id)
    }
    return {
      key: c.name,
      title: c.title ?? c.name,
      version: c.version ?? '',
      kind: c.kind,
      cached: c,
      active,
    }
  })

  const virtualRows: DownloadedRow[] = groupUnmatchedInstallerTasks(activeInstallerTasks, matchedTaskIDs).map((active) => {
    const task = active.primary
    const kind = taskInstallerKind(task) || 'offline'
    const version = taskInstallerVersion(task)
    if (kind === 'offline' || kind === 'ipsw') {
      const rel = (releases ?? []).find((r) => r.version.toLowerCase() === version.toLowerCase())
      return {
        key: `active-${taskInstallerKey(task) || task.id}`,
        title: rel?.title ?? 'macOS',
        version: rel?.version ?? version,
        kind,
        active,
      }
    }
    if (kind === 'arm-ipsw') {
      return { key: `active-${task.id}`, title: task.subject, version, kind: 'ipsw', active }
    }
    return {
      key: `active-${taskInstallerKey(task) || task.id}`,
      title: formatOnlineTitle(version),
      version: '',
      kind: 'online',
      active,
    }
  })

  const rowPriority = (row: DownloadedRow) => {
    if (!row.active) return 2
    return taskInstallerPhase(row.active.primary) === 'queued' ? 1 : 0
  }
  const downloadedRows = [...virtualRows, ...cachedRows].sort((a, b) => rowPriority(a) - rowPriority(b))
  const totalCachedBytes = (cached ?? []).reduce((sum, item) => sum + (item.bytes > 0 ? item.bytes : 0), 0)

  const groups = groupReleases(releases ?? [])
  const [featuredGroup, ...otherGroups] = groups
  const showDownloaded = downloadedRows.length > 0

  const bannerTask = activeInstallerTasks.find((tItem) => taskInstallerPhase(tItem) === 'downloading') ?? activeInstallerTasks[0] ?? null
  const bannerQueued = !!bannerTask && taskInstallerPhase(bannerTask) === 'queued'
  const bannerHasPct = !!bannerTask && !bannerQueued && typeof bannerTask.percent === 'number' && bannerTask.percent >= 0
  const bannerPct = bannerHasPct ? Math.min(100, Math.max(0, Math.round(bannerTask.percent))) : null
  const bannerRadius = 21
  const bannerCirc = 2 * Math.PI * bannerRadius
  const bannerOffset = bannerCirc * (1 - (bannerPct ?? 14) / 100)
  const bannerStop = bannerTask ? taskStopAction(locale, bannerTask) : null
  const bannerSub = bannerTask
    ? (bannerQueued ? tr('installersQueuedDesc') : (taskDetail(bannerTask) || bannerTask.step || tr('ritualWhisper')))
    : ''

  const renderOlderToggle = (groupKey: string, count: number) => {
    if (count === 0) return null
    const open = !!expandedGroups[groupKey]
    return (
      <button
        type="button"
        className={`v2-older-toggle${open ? ' is-open' : ''}`}
        aria-expanded={open}
        onClick={() => toggleGroup(groupKey)}
      >
        <span>{tr('installersOlder', { count })}</span>
        {open ? <ChevronUp size={13} aria-hidden="true" /> : <ChevronDown size={13} aria-hidden="true" />}
      </button>
    )
  }

  const renderOlderSubList = (groupKey: string, older: Release[]) => {
    if (older.length === 0 || !expandedGroups[groupKey]) return null
    return (
      <div className="v2-rel-sub-list">
        {older.map((r) => (
          <div className="v2-rel-sub-row" key={r.product}>
            <div className="v2-rel-sub-info">
              <span className="v2-rel-sub-ver mono tnum">{r.version}</span>
              <span className="v2-rel-sub-build mono">{r.build}</span>
              {downloaded(r) && <span className="badge rg-p-badge badge-ok">{tr('offlineCached')}</span>}
              {releaseMeta(r)}
            </div>
            <div className="v2-img-cta-slot">{releaseAction(r)}</div>
          </div>
        ))}
      </div>
    )
  }

  return (
    <div className="macos-images-view v2-images-view">
      {bannerTask && (
        <div className="v2-dl-banner" role="status">
          <div className="v2-dl-banner-left">
            <div className="v2-dl-ring" aria-hidden="true">
              <svg className="v2-dl-ring-svg" viewBox="0 0 52 52">
                <circle className="v2-dl-ring-track" cx="26" cy="26" r={bannerRadius} />
                <circle
                  className={`v2-dl-ring-arc${bannerQueued ? ' is-queued' : ''}`}
                  cx="26"
                  cy="26"
                  r={bannerRadius}
                  strokeDasharray={bannerCirc}
                  strokeDashoffset={bannerOffset}
                />
              </svg>
              <span className="v2-dl-ring-label mono tnum">
                {bannerQueued ? <Clock size={14} /> : bannerPct !== null ? `${bannerPct}%` : '…'}
              </span>
            </div>
            <div className="v2-dl-banner-copy">
              <div className="v2-dl-banner-title">
                <span>{taskTitle(locale, bannerTask)}</span>
                <span className={`badge rg-p-badge ${bannerQueued ? '' : 'badge-accent'}`}>
                  {tr(bannerQueued ? 'installersQueued' : 'installersDownloading')}
                </span>
                {activeInstallerTasks.length > 1 && (
                  <span className="badge rg-p-badge">
                    {tr('tasksRunning', { n: activeInstallerTasks.length })}
                  </span>
                )}
              </div>
              <div className="v2-dl-banner-sub">{bannerSub}</div>
            </div>
          </div>
          {bannerStop && (
            <Button
              variant="ghost"
              icon={bannerStop.kind === 'cancel' ? <X size={14} aria-hidden="true" /> : <Pause size={14} aria-hidden="true" />}
              onClick={() => cancelTask(bannerTask)}
            >
              {bannerStop.label}
            </Button>
          )}
        </div>
      )}

      {showDownloaded && (
        <section className="section">
          <div className="section-title">
            <span className="v2-img-sec-head">
              <span>{tr('installersDownloaded')}</span>
              <span className="section-count">{downloadedRows.length}</span>
            </span>
            {totalCachedBytes > 0 && <span className="v2-img-sec-size mono tnum">{gb(totalCachedBytes)}</span>}
          </div>
          <div className="v2-cached-list">
            {downloadedRows.map((row) => {
              const c = row.cached
              const active = row.active
              const task = active?.primary
              const queued = !!task && taskInstallerPhase(task) === 'queued'
              const vmName = task
                ? (task.vm || (task.kind === 'vm-create' || task.kind === 'recovery-download' ? task.subject : ''))
                : ''
              const waitingVMs = active?.waitingVMs ?? []
              const stop = task ? taskStopAction(locale, task) : null
              return (
                <article className="v2-cached-row" key={row.key} title={c?.name ?? row.title}>
                  <div className="v2-cached-left">
                    <span className="installer-art v2-img-art">
                      <VersionArt shape="tile" major={macOSMajor(row.version, row.title)} name={row.title} />
                    </span>
                    <div className="v2-cached-copy">
                      <div className="v2-cached-title-row">
                        <span className="v2-cached-name">{row.title}</span>
                        {row.version && <span className="v2-rel-ver mono tnum">{row.version}</span>}
                        {!task && c?.kind === 'offline' && !c.partial && <span className="badge rg-p-badge badge-ok">{tr('installersKindOffline')}</span>}
                        {!task && c?.kind === 'ipsw' && !c.partial && <span className="badge rg-p-badge badge-ok">IPSW</span>}
                        {(!task && c?.kind === 'online' && !c.partial) || (task && row.kind === 'online')
                          ? <span className="badge rg-p-badge">{tr('installersKindOnline')}</span>
                          : null}
                        {c?.partial && !task && <span className="badge rg-p-badge badge-warn">{tr('installersPartial')}</span>}
                        {task && vmName && (
                          <span className={`badge rg-p-badge ${queued ? '' : 'badge-accent'}`}>
                            {tr(queued ? 'installersQueuedForVM' : 'installersDownloadingForVM', { vm: vmName })}
                          </span>
                        )}
                        {task && !vmName && waitingVMs.length > 0 && (
                          <span className="badge rg-p-badge badge-accent">
                            {tr('installersWaitingVM', { vm: waitingVMs.join(', ') })}
                          </span>
                        )}
                        {task && !vmName && queued && (
                          <span className="badge rg-p-badge">{tr('installersQueued')}</span>
                        )}
                      </div>
                      {task ? progress(task) : c ? (
                        <div className="v2-rel-meta tnum">{gb(c.bytes)}{c.build ? ` · ${c.build}` : ''}</div>
                      ) : null}
                    </div>
                  </div>
                  <div className="v2-cached-actions">
                    {task && stop ? (
                      <Button
                        variant="ghost"
                        icon={stop.kind === 'cancel' ? <X size={14} /> : <Pause size={14} />}
                        onClick={() => cancelTask(task)}
                      >
                        {stop.label}
                      </Button>
                    ) : c ? (
                      <>
                        {confirmDelete === c.name ? (
                          <Button variant="danger" onClick={() => remove(c.name)}>{tr('installersDeleteConfirm')}</Button>
                        ) : (
                          <IconButton small label={tr('installersDelete')} icon={<Trash size={14} />} onClick={() => remove(c.name)} />
                        )}
                        {!c.partial && !!c.path && c.kind !== 'other' && (c.kind !== 'ipsw' || releaseKind === 'ipsw') && (
                          <Button variant={c.kind === 'online' ? 'soft-outline' : 'soft'} icon={<Plus size={14} />} onClick={() => onCreateWithInstaller(c)}>
                            {tr('installersCreateVM')}
                          </Button>
                        )}
                        {c.partial && c.version && (c.kind === 'offline' || (c.kind === 'ipsw' && (releases ?? []).some((r) => matchesRelease(c, r)))) && (
                          <Button variant="soft" icon={<Download size={14} />} onClick={() => download(c.version!)}>
                            {tr('installersResume')}
                          </Button>
                        )}
                      </>
                    ) : null}
                  </div>
                </article>
              )
            })}
          </div>
        </section>
      )}

      <section className="section">
        <div className="section-title">{tr('installersAvailable')}</div>
        {releasesErr ? (
          <div className="notice notice-error" role="alert">
            <span className="notice-main">
              <AlertTriangle size={15} className="notice-icon" aria-hidden="true" />
              <span>{releaseKind === 'ipsw' ? releasesErr : tr('offlineListFailedDetail', { err: releasesErr })}</span>
            </span>
            <Button onClick={loadReleases}>{tr('installersRetry')}</Button>
          </div>
        ) : releases === null ? (
          <WordmarkLoader className="installers-loader" label={tr('offlineLoading')} />
        ) : (
          <div className="v2-catalog-stack">
            {featuredGroup && (() => {
              const [latest, ...older] = featuredGroup.releases
              const isCached = !!downloaded(latest)
              return (
                <article className="release-card v2-release-card v2-release-hero" key={featuredGroup.key}>
                  <div className="v2-rel-row v2-rel-hero-row">
                    <div className="v2-rel-left">
                      <span className="release-art v2-img-art">
                        <VersionArt shape="tile" major={featuredGroup.major} name={featuredGroup.title} />
                      </span>
                      <div className="v2-rel-copy">
                        <div className="v2-rel-hero-title">
                          <h2>{latest.title}</h2>
                          <span className="v2-rel-ver mono tnum">{latest.version}</span>
                          <span className="badge rg-p-badge badge-accent">{tr('installersLatest')}</span>
                          {isCached && (
                            <span className="badge rg-p-badge badge-ok v2-rel-cached-pill">
                              <Check size={11} aria-hidden="true" />
                              <span>{tr('offlineCached')}</span>
                            </span>
                          )}
                        </div>
                        {releaseMeta(latest)}
                      </div>
                    </div>
                    <div className="v2-rel-right">
                      {renderOlderToggle(featuredGroup.key, older.length)}
                      <div className="v2-img-cta-slot">{releaseAction(latest, true)}</div>
                    </div>
                  </div>
                  {renderOlderSubList(featuredGroup.key, older)}
                </article>
              )
            })()}

            {otherGroups.length > 0 && (
              <div className="release-card v2-release-card v2-catalog-list">
                {otherGroups.map((group) => {
                  const [latest, ...older] = group.releases
                  const isCached = !!downloaded(latest)
                  return (
                    <div className="v2-catalog-group" key={group.key}>
                      <div className="v2-rel-row">
                        <div className="v2-rel-left">
                          <span className="release-art v2-img-art">
                            <VersionArt shape="tile" major={group.major} name={group.title} />
                          </span>
                          <div className="v2-rel-copy">
                            <div className="v2-rel-row-title">
                              <span>{latest.title}</span>
                              <span className="v2-rel-ver mono tnum">{latest.version}</span>
                              {isCached && <Check size={14} className="ok-text" aria-label={tr('offlineCached')} />}
                            </div>
                            {releaseMeta(latest)}
                          </div>
                        </div>
                        <div className="v2-rel-right">
                          {renderOlderToggle(group.key, older.length)}
                          <div className="v2-img-cta-slot">{releaseAction(latest, false)}</div>
                        </div>
                      </div>
                      {renderOlderSubList(group.key, older)}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        )}
      </section>

      <footer className="v2-images-sla-foot" role="note">
        <Info size={13} aria-hidden="true" />
        <span>{tr('macosSlaNotice')}</span>
        <button type="button" className="link-btn v2-sla-link" onClick={openSLA}>
          <span>{tr('macosSlaButton')}</span>
          <ExternalLink size={11} aria-hidden="true" />
        </button>
      </footer>
    </div>
  )
}
