import { X } from 'lucide-react'
import React, { useEffect, useRef } from 'react'
import '../../i18n/domains/settings.gen'
import { I18nKey, t } from '../../i18n'
import { hasVisibleDialog } from '../../lib/dialogState'
import type { LogLine } from '../../lib/logs'
import type { HostReport, Locale, PendingChange, VMBusyAction, VMDetail, VMInfo, VMStats } from '../../types'
import { Button, IconButton } from '../../ui/controls'
import { Segmented } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import type { useHostDNS } from './hostDNS'
import { VMActivityTab } from './VMActivityTab'
import { VMInspectorConfig } from './VMInspectorConfig'

export type InspectorTab = 'config' | 'snaps' | 'activity' | 'details'

interface Props {
  locale: Locale
  driverID: string
  vmName: string
  shownName: string
  isMacOSDriver: boolean
  detail: VMDetail | null
  detailStale?: boolean
  stats: VMStats | null
  vmInfo?: VMInfo | null
  host: HostReport
  running: boolean
  suspended: boolean
  installing: boolean
  pending: PendingChange[]
  fixedModeSupported: boolean
  guestToolsConnected: boolean
  hostDNS: ReturnType<typeof useHostDNS>
  canUseHostDNS: boolean
  busyAction?: VMBusyAction
  preventSleepBusy?: boolean
  logLines: LogLine[]
  exportingDiagnostics: boolean
  tab: InspectorTab
  onTabChange: (tab: InspectorTab) => void
  focusRequest?: { field: 'cpu' | 'mem' | 'gfx'; seq: number } | null
  drawerOpen: boolean
  collapsed?: boolean
  onCloseDrawer: () => void
  detailsContent: React.ReactNode
  snapshotsContent: React.ReactNode
  onCopy: (text: string) => void
  onTypeText: (text: string) => void
  onTogglePreventSleep: (enabled: boolean) => Promise<void> | void
  onOpenAdvancedSettings: () => void
  onRetryDetail?: () => void
  onSaved: () => void
  onRestart: () => void
  onExportDiagnostics: () => void
  onOpenRawLogsDrawer: () => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const VMInspector: React.FC<Props> = ({
  locale,
  driverID,
  vmName,
  shownName,
  isMacOSDriver,
  detail,
  detailStale = false,
  stats,
  host,
  running,
  suspended,
  installing,
  pending,
  fixedModeSupported,
  guestToolsConnected,
  hostDNS,
  canUseHostDNS,
  busyAction,
  preventSleepBusy = false,
  logLines,
  exportingDiagnostics,
  tab,
  onTabChange,
  focusRequest,
  drawerOpen,
  collapsed = false,
  onCloseDrawer,
  detailsContent,
  snapshotsContent,
  onCopy,
  onTypeText,
  onTogglePreventSleep,
  onOpenAdvancedSettings,
  onRetryDetail,
  onSaved,
  onRestart,
  onExportDiagnostics,
  onOpenRawLogsDrawer,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey) => t(locale, k)

  const tabs = isMacOSDriver
    ? [
        { value: 'config', label: tr('inspectorTabConfig') },
        { value: 'snaps', label: tr('inspectorTabSnapshots') },
        { value: 'activity', label: tr('inspectorTabActivity') },
        { value: 'details', label: tr('inspectorTabDetails') },
      ]
    : [
        { value: 'snaps', label: tr('inspectorTabSnapshots') },
        { value: 'activity', label: tr('inspectorTabActivity') },
        { value: 'details', label: tr('inspectorTabDetails') },
      ]

  const effectiveTab: InspectorTab = !isMacOSDriver && tab === 'config' ? 'details' : tab
  const asideRef = useRef<HTMLElement>(null)
  const prevFocusRef = useRef<HTMLElement | null>(null)
  const wasOpenRef = useRef(false)

  useEffect(() => {
    const isOverlay = typeof window !== 'undefined' && window.matchMedia('(max-width: 1120px)').matches
    if (drawerOpen && !wasOpenRef.current) {
      prevFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
      if (isOverlay) {
        requestAnimationFrame(() => {
          const root = asideRef.current
          if (!root) return
          const first = root.querySelector<HTMLElement>('button:not(:disabled), input:not(:disabled), [tabindex]:not([tabindex="-1"])')
          ;(first ?? root).focus({ preventScroll: true })
        })
      }
    } else if (!drawerOpen && wasOpenRef.current) {
      const prev = prevFocusRef.current
      prevFocusRef.current = null
      if (prev?.isConnected) prev.focus({ preventScroll: true })
    }
    wasOpenRef.current = drawerOpen
  }, [drawerOpen])

  useEffect(() => {
    if (!drawerOpen) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (hasVisibleDialog() || e.defaultPrevented) return
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        onCloseDrawer()
        return
      }
      if (e.key !== 'Tab' || !window.matchMedia('(max-width: 1120px)').matches) return
      const root = asideRef.current
      if (!root) return
      const focusables = Array.from(root.querySelectorAll<HTMLElement>(
        'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])',
      )).filter((el) => el.offsetParent !== null)
      if (focusables.length === 0) return
      const first = focusables[0]
      const last = focusables[focusables.length - 1]
      const active = document.activeElement as HTMLElement | null
      if (e.shiftKey) {
        if (!active || active === first || !root.contains(active)) {
          e.preventDefault()
          last.focus()
        }
      } else if (!active || active === last || !root.contains(active)) {
        e.preventDefault()
        first.focus()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [drawerOpen, onCloseDrawer])

  return (
    <>
      {drawerOpen && <div className="insp-drawer-scrim" aria-hidden="true" onClick={onCloseDrawer} />}
      <aside
        ref={asideRef}
        tabIndex={-1}
        className={`vm-inspector${drawerOpen ? ' is-drawer-open' : ''}${collapsed ? ' is-collapsed' : ''}`}
        aria-label={tr('inspectorDrawerTitle')}
      >
        <div className="insp-drawer-head">
          <span className="insp-drawer-title">{tr('inspectorDrawerTitle')}</span>
          <IconButton small label={tr('close')} icon={<X size={14} aria-hidden="true" />} onClick={onCloseDrawer} />
        </div>

        <div className="insp-tabs-wrap">
          <Segmented
            label={tr('inspectorDrawerTitle')}
            wide
            value={effectiveTab}
            options={tabs}
            onChange={(v) => onTabChange(v as InspectorTab)}
          />
        </div>

        <div className="insp-scroll">
          {isMacOSDriver && detailStale && (
            <div className="notice notice-warn" role="alert" style={{ marginBottom: 10 }}>
              <span className="notice-main">
                <span>{tr('failGeneric')}</span>
              </span>
              {onRetryDetail && <Button variant="ghost" onClick={onRetryDetail}>{tr('refresh')}</Button>}
            </div>
          )}
          {isMacOSDriver && (
            <div hidden={effectiveTab !== 'config'}>
              <VMInspectorConfig
                key={`${driverID}:${vmName}`}
                locale={locale}
                driverID={driverID}
                vmName={vmName}
                detail={detail}
                detailStale={detailStale}
                stats={stats}
                host={host}
                running={running}
                suspended={suspended}
                installing={installing}
                pending={pending}
                fixedModeSupported={fixedModeSupported}
                hostDNS={hostDNS}
                canUseHostDNS={canUseHostDNS}
                busyAction={busyAction}
                preventSleepBusy={preventSleepBusy}
                focusRequest={focusRequest}
                onCopy={onCopy}
                onTypeText={onTypeText}
                onTogglePreventSleep={onTogglePreventSleep}
                onOpenAdvancedSettings={onOpenAdvancedSettings}
                onSaved={onSaved}
                onRestart={onRestart}
                onToast={onToast}
                onError={onError}
              />
            </div>
          )}

          {effectiveTab === 'snaps' && (
            <div className="insp-pane-stack">{snapshotsContent}</div>
          )}

          {effectiveTab === 'activity' && (
            <VMActivityTab
              key={`${driverID}:${vmName}`}
              locale={locale}
              driverID={driverID}
              vmName={vmName}
              shownName={shownName}
              running={running}
              guestToolsConnected={guestToolsConnected}
              pending={pending}
              logLines={logLines}
              exportingDiagnostics={exportingDiagnostics}
              onExportDiagnostics={onExportDiagnostics}
              onOpenRawLogsDrawer={onOpenRawLogsDrawer}
            />
          )}

          {effectiveTab === 'details' && (
            <div className="insp-pane-stack">{detailsContent}</div>
          )}
        </div>
      </aside>
    </>
  )
}
