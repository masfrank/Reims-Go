import { Archive, Link2, Monitor, Network, Play, RefreshCw, Settings, TriangleAlert } from 'lucide-react'
import React, { useEffect, useRef, useState } from 'react'
import { I18nKey, t } from '../../i18n'
import type { LogLine } from '../../lib/logs'
import { vmRefKey } from '../../lib/vmRef'
import type { Locale, PendingChange, VMActivityEvent } from '../../types'
import { Button, IconButton } from '../../ui/controls'
import { Segmented } from '../../ui/settings'
import { api, events } from '../../wails'

interface Props {
  locale: Locale
  driverID: string
  vmName: string
  shownName: string
  running: boolean
  guestToolsConnected: boolean
  pending: PendingChange[]
  logLines: LogLine[]
  exportingDiagnostics: boolean
  onExportDiagnostics: () => void
  onOpenRawLogsDrawer: () => void
}

function formatActivityTime(atMs: number): string {
  if (!Number.isFinite(atMs) || atMs <= 0) return ''
  const d = new Date(atMs)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}

function eventTone(ev: VMActivityEvent): 'warn' | 'ok' | 'accent' {
  if (ev.level === 'error' || ev.level === 'warn') return 'warn'
  if (ev.category === 'guest_tools' || ev.code === 'vm_running') return 'ok'
  return 'accent'
}

function EventIcon({ ev }: { ev: VMActivityEvent }) {
  if (ev.level === 'error' || ev.level === 'warn') return <TriangleAlert size={12} />
  if (ev.category === 'guest_tools') return <Link2 size={12} />
  if (ev.category === 'display') return <Monitor size={12} />
  if (ev.category === 'network') return <Network size={12} />
  if (ev.category === 'config') return <Settings size={12} />
  return <Play size={12} />
}

export const VMActivityTab: React.FC<Props> = ({
  locale,
  driverID,
  vmName,
  shownName,
  running,
  guestToolsConnected,
  pending,
  exportingDiagnostics,
  onExportDiagnostics,
  onOpenRawLogsDrawer,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const vmKey = vmRefKey({ driver_id: driverID, name: vmName })
  const [mode, setMode] = useState<'events' | 'raw'>('events')
  const [activityState, setActivityState] = useState<{ vmKey: string; list: VMActivityEvent[] }>({ vmKey: '', list: [] })
  const [rawLogs, setRawLogs] = useState<{ vmKey: string; text: string }>({ vmKey: '', text: '' })
  const [loadingRaw, setLoadingRaw] = useState(false)
  const activityReqSeq = useRef(0)
  const rawReqSeq = useRef(0)

  const activity = activityState.vmKey === vmKey ? activityState.list : []
  const displayedRawLogs = rawLogs.vmKey === vmKey ? rawLogs.text : ''

  useEffect(() => {
    let live = true
    activityReqSeq.current += 1
    rawReqSeq.current += 1
    setActivityState({ vmKey, list: [] })
    setRawLogs({ vmKey, text: '' })
    setLoadingRaw(false)
    const loadActivity = () => {
      const reqKey = vmKey
      const seq = ++activityReqSeq.current
      api.GetVMActivity({ vm_key: reqKey, limit: 30 })
        .then((list) => {
          if (live && seq === activityReqSeq.current) {
            setActivityState({ vmKey: reqKey, list: list ?? [] })
          }
        })
        .catch((e) => console.warn('[activity] GetVMActivity failed:', reqKey, e))
    }
    loadActivity()
    const off = events.onVMActivity((payload) => {
      if (payload?.vm_key === vmKey) loadActivity()
    })
    return () => {
      live = false
      activityReqSeq.current += 1
      rawReqSeq.current += 1
      off()
    }
  }, [vmKey])

  const loadRaw = () => {
    const reqKey = vmKey
    const seq = ++rawReqSeq.current
    setLoadingRaw(true)
    api.ReadVMLogs(driverID, vmName, false)
      .then((txt) => { if (seq === rawReqSeq.current) setRawLogs({ vmKey: reqKey, text: txt || '' }) })
      .catch((e) => console.warn('[activity] ReadVMLogs failed:', e))
      .finally(() => { if (seq === rawReqSeq.current) setLoadingRaw(false) })
  }

  useEffect(() => {
    if (mode === 'raw') loadRaw()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, vmKey])

  // Keep a concise live status fallback only when session buffer has no events yet.
  const fallbackRows: { id: string; tone: 'warn' | 'ok' | 'accent'; icon: 'warn' | 'link' | 'play'; title: string }[] = []
  if (pending.length > 0) {
    fallbackRows.push({
      id: 'pending',
      tone: 'warn',
      icon: 'warn',
      title: tr('inspectorActivityPending', { n: pending.length }),
    })
  }
  if (activity.length === 0) {
    if (guestToolsConnected) {
      fallbackRows.push({
        id: 'guest-tools',
        tone: 'ok',
        icon: 'link',
        title: tr('inspectorActivityGuestTools'),
      })
    }
    if (running) {
      fallbackRows.push({
        id: 'running',
        tone: 'accent',
        icon: 'play',
        title: tr('inspectorActivityStarted', { name: shownName }),
      })
    }
  }

  const totalRows = fallbackRows.length + activity.length

  return (
    <div className="insp-activity-stack">
      <div className="insp-activity-bar">
        <Segmented
          label={tr('inspectorTabActivity')}
          value={mode}
          options={[
            { value: 'events', label: tr('inspectorActivityEvents') },
            { value: 'raw', label: tr('inspectorActivityRawLogs') },
          ]}
          onChange={(v) => setMode(v as 'events' | 'raw')}
        />
        <div className="insp-activity-actions">
          <Button
            variant="secondary"
            icon={<Archive size={13} aria-hidden="true" />}
            busy={exportingDiagnostics}
            onClick={onExportDiagnostics}
          >
            {tr('exportDiagnostics')}
          </Button>
          {mode === 'raw' && (
            <IconButton
              small
              label={tr('refresh')}
              icon={<RefreshCw size={13} aria-hidden="true" />}
              busy={loadingRaw}
              onClick={loadRaw}
            />
          )}
        </div>
      </div>

      {mode === 'events' ? (
        <div className="insp-timeline-card">
          {totalRows === 0 ? (
            <div className="insp-timeline-empty">{tr('inspectorActivityEmpty')}</div>
          ) : (
            <>
              {fallbackRows.map((row, idx) => {
                const isLast = activity.length === 0 && idx === fallbackRows.length - 1
                return (
                  <div key={row.id} className={`insp-event-row${isLast ? ' is-last' : ''}`}>
                    <div className="insp-event-rail">
                      <span className={`insp-event-ic is-${row.tone}`} aria-hidden="true">
                        {row.icon === 'warn' ? <TriangleAlert size={12} /> : row.icon === 'link' ? <Link2 size={12} /> : <Play size={12} />}
                      </span>
                      {!isLast && <span className="insp-event-line" aria-hidden="true" />}
                    </div>
                    <div className="insp-event-body">
                      <div className="insp-event-top">
                        <span className={`insp-event-title${row.tone === 'warn' ? ' is-strong' : ''}`}>{row.title}</span>
                      </div>
                    </div>
                  </div>
                )
              })}
              {activity.map((ev, idx) => {
                const isLast = idx === activity.length - 1
                const tone = eventTone(ev)
                const title = tr(ev.title_key as I18nKey, ev.params)
                const detail = ev.detail_key ? tr(ev.detail_key as I18nKey, ev.params) : ''
                const time = formatActivityTime(ev.at_ms)
                const canExport = ev.actions?.includes('export_diagnostics')
                return (
                  <div key={ev.id} className={`insp-event-row${isLast ? ' is-last' : ''}`}>
                    <div className="insp-event-rail">
                      <span className={`insp-event-ic is-${tone}`} aria-hidden="true">
                        <EventIcon ev={ev} />
                      </span>
                      {!isLast && <span className="insp-event-line" aria-hidden="true" />}
                    </div>
                    <div className="insp-event-body">
                      <div className="insp-event-top">
                        <span className={`insp-event-title${tone === 'warn' ? ' is-strong' : ''}`}>{title}</span>
                        {time && <span className="insp-event-time mono">{time}</span>}
                      </div>
                      {detail && <div className="insp-event-detail">{detail}</div>}
                      {canExport && (
                        <div className="insp-event-actions">
                          <Button variant="ghost" busy={exportingDiagnostics} onClick={onExportDiagnostics}>
                            {tr('exportDiagnostics')}
                          </Button>
                        </div>
                      )}
                    </div>
                  </div>
                )
              })}
            </>
          )}
        </div>
      ) : (
        <div className="insp-raw-log-card">
          <pre className="insp-raw-log-pre">{displayedRawLogs || tr('inspectorActivityEmpty')}</pre>
          <div className="insp-raw-log-foot">
            <Button variant="ghost" onClick={onOpenRawLogsDrawer}>{tr('viewLogs')}</Button>
          </div>
        </div>
      )}
    </div>
  )
}
