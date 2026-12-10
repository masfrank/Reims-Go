import {
  AppWindow,
  Bot,
  Check,
  Pencil,
  Play,
  RotateCw,
  SlidersHorizontal,
  Terminal,
  Upload,
} from 'lucide-react'
import React, { Suspense, lazy, useEffect, useId, useRef, useState } from 'react'
import { I18nKey, t } from '../i18n'
import { hasVisibleDialog } from '../lib/dialogState'
import {
  defaultEndpointAction,
  endpointKey,
  guestFamilyOf,
  isMacOSDriver as isMacOSDriverID,
  primaryVMAccess,
  vmFeatures,
} from '../lib/endpoints'
import { formatUptime } from '../lib/format'
import type { LogLine } from '../lib/logs'
import type { VMIconChoice } from '../lib/vmIconPrefs'
import { useVMStats } from '../lib/vmStats'
import { VersionArt } from '../macos/VersionArt'
import {
  AgentSessionView,
  AutoInstallerProviderView,
  HostReport,
  Locale,
  PendingChange,
  PluginUIContributions,
  VMAction,
  VMBusyAction,
  VMDetail,
  VMInfo,
} from '../types'
import { Button, IconButton, StatusShape, Tip, statusKind } from '../ui/controls'
import { HostIcon } from '../ui/themeVisuals'
import type { ToastInput } from '../ui/toast'
import { api } from '../wails'
import { VMAutoInstallPanel } from './AutoInstallPanel'
import { GuestArt, hasGuestArt } from './GuestIcon'
import { CustomVMIconsBadge, IconCustomizerPopover } from './IconCustomizerPopover'
import { ConnectionSection } from './vmPage/connections'
import { endpointIcon, EndpointSection, useEndpointActions } from './vmPage/endpoints'
import { useHostDNS } from './vmPage/hostDNS'
import { InstallCard } from './vmPage/installCard'
import { VMNotices } from './vmPage/notices'
import { useVMThumbnail, VMScreen } from './vmPage/screen'
import { SnapshotSection } from './vmPage/snapshots'
import { SSHUserDialog, useSSHAccess } from './vmPage/ssh'
import { type MetricField, VMSummary } from './vmPage/summary'
import { TechInfo } from './vmPage/techInfo'
import type { InspectorTab } from './vmPage/VMInspector'
import { ShutdownButton, VMMoreMenu } from './vmPage/VMMoreMenu'

const VMInspector = lazy(() => import('./vmPage/VMInspector').then((m) => ({ default: m.VMInspector })))

const PRIMARY_SHORTCUT = 'Ctrl+Enter'
const noop = () => {}

interface Props {
  locale: Locale
  name: string
  driverID: string
  displayName?: string
  onDisplayNameSaved?: (displayName: string) => void
  macosMajor: number | null
  vmIconChoice?: VMIconChoice
  onVMIconChange?: (choice: VMIconChoice | undefined) => void
  state: string
  canSuspend?: boolean
  currentAgentVersion: number
  guideActive?: boolean
  installGuideEnabled?: boolean
  detail: VMDetail | null
  detailStale?: boolean
  vmInfo?: VMInfo | null
  host: HostReport
  pending: PendingChange[]
  fixedModeSupported?: boolean
  logLines?: LogLine[]
  busyAction?: VMBusyAction
  preventSleepBusy?: boolean
  exportingDiagnostics?: boolean
  onAction?: (action: VMAction) => void
  onPluginCommand?: (pluginID: string, command: string, title: string) => void
  onSettings?: () => void
  onRetryDetail?: () => void
  onOpenAffinity?: () => void
  onDelete?: () => void
  onViewLogs?: () => void
  onCopy?: (text: string) => void
  onTypeText?: (text: string) => void
  onTogglePreventSleep?: (enabled: boolean) => Promise<void> | void
  onDeliverFile?: () => void
  onSavedConfig?: () => void
  onToast?: (title: string) => void
  onToastObj?: (toast: ToastInput) => void
  onError?: (title: string, e: unknown) => void
  fullscreenHotkey?: string
  dropping?: boolean
  pluginUI?: PluginUIContributions | null
  agentSession?: AgentSessionView | null
  provisionReady?: boolean
  autoInstallers?: AutoInstallerProviderView[]
  onStopAgentSession?: () => void
  onPauseAgentSession?: () => void
  onResumeAgentSession?: () => void
}

export const VMPage: React.FC<Props> = ({
  locale,
  name,
  driverID,
  displayName = '',
  onDisplayNameSaved = noop,
  macosMajor,
  vmIconChoice,
  onVMIconChange,
  state,
  canSuspend = false,
  currentAgentVersion,
  guideActive = false,
  installGuideEnabled = false,
  detail,
  detailStale = false,
  vmInfo,
  host,
  pending,
  fixedModeSupported = false,
  logLines = [],
  busyAction,
  preventSleepBusy = false,
  exportingDiagnostics = false,
  onAction = noop,
  onPluginCommand = noop,
  onSettings = noop,
  onRetryDetail = noop,
  onOpenAffinity = noop,
  onDelete = noop,
  onViewLogs = noop,
  onCopy = noop,
  onTypeText = noop,
  onTogglePreventSleep = noop,
  onDeliverFile = noop,
  onSavedConfig = noop,
  onToast = noop,
  onToastObj,
  onError = noop,
  dropping,
  pluginUI,
  fullscreenHotkey,
  agentSession,
  provisionReady,
  autoInstallers,
  onStopAgentSession,
  onPauseAgentSession,
  onResumeAgentSession,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const busy = busyAction !== undefined
  const running = state === 'running'
  const suspended = state === 'suspended'
  const guestToolsLocked = suspended || state === 'suspending' || state === 'resuming'
  const resumeHintId = useId()
  const installing = !!detail && (detail.has_installer || detail.recovery_mode)
  const vmKey = `${driverID}:${name}`
  const transitioning = state === 'starting' || state === 'stopping' || state === 'suspending' || state === 'resuming'
  const isMacOSDriver = isMacOSDriverID(driverID)

  const [inspectorTab, setInspectorTab] = useState<InspectorTab>('config')
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [inspectorCollapsed, setInspectorCollapsed] = useState(false)
  const [iconPickerOpen, setIconPickerOpen] = useState(false)
  const [focusRequest, setFocusRequest] = useState<{ field: 'cpu' | 'mem' | 'gfx'; seq: number } | null>(null)
  const iconTriggerRef = useRef<HTMLButtonElement>(null)

  const toggleInspector = () => {
    if (window.matchMedia('(max-width: 1120px)').matches) setDrawerOpen((o) => !o)
    else setInspectorCollapsed((c) => !c)
  }

  const handleInspectField = (field: MetricField) => {
    if (field === 'disk') {
      setInspectorTab('details')
    } else {
      setInspectorTab('config')
      setFocusRequest((prev) => ({ field, seq: (prev?.seq ?? 0) + 1 }))
    }
    if (window.matchMedia('(max-width: 1120px)').matches) setDrawerOpen(true)
    else setInspectorCollapsed(false)
  }

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.key.toLowerCase() !== 'i') return
      if (hasVisibleDialog()) return
      e.preventDefault()
      toggleInspector()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const toolbarMenus = (pluginUI?.menus ?? []).filter(({ slot, when }) => {
    if (slot !== 'vm.toolbar') return false
    switch (when) {
      case undefined:
      case '': return true
      case 'vm.running': return running
      case 'vm.stopped': return state === 'stopped'
      case 'vm.macos.running': return running && isMacOSDriver && detail?.name === name && !installing && !guideActive
      default: return false
    }
  })

  const canUseHostDNS = !!detail && !installing && !detail.guest_tools_disabled && isMacOSDriver && state !== 'broken'
  const features = vmFeatures({ driver_id: driverID, capabilities: vmInfo?.capabilities })
  const guestFamily = guestFamilyOf({ driver_id: driverID, guest_os: vmInfo?.guest_os })
  const guestArt = !isMacOSDriver && hasGuestArt(guestFamily)
  const phase = vmInfo?.phase
  const access = running ? primaryVMAccess(features, vmInfo?.endpoints) : undefined
  const promotedEndpoint = access?.kind === 'endpoint' ? access.endpoint : undefined
  const endpoints = useEndpointActions({ locale, driverID, name, onCopy, onError })
  const { endpointBusy, runEndpointAction, endpointActionLabel, endpointKindLabel } = endpoints
  const stats = useVMStats(driverID, name, running)
  const hostDNS = useHostDNS({ locale, driverID, name, state, detail, available: canUseHostDNS, locked: guestToolsLocked, onToast, onError })
  const thumb = useVMThumbnail(driverID, name, running, features.screenshot)

  const shownName = displayName || name
  const [editingName, setEditingName] = useState(false)
  const [nameDraft, setNameDraft] = useState('')
  const startRename = () => { setNameDraft(shownName); setEditingName(true) }
  const renameFromMenu = useRef(false)
  const nameInputRef = useRef<HTMLInputElement>(null)
  const saveName = async () => {
    setEditingName(false)
    let next = nameDraft.trim()
    if (next === name) next = ''
    if (next === displayName) return
    try {
      await api.SetVMNote(driverID, name, next)
      onDisplayNameSaved(next)
    } catch (e) {
      onError(tr('failGeneric'), e)
    }
  }

  useEffect(() => {
    setEditingName(false)
    setDrawerOpen(false)
    setIconPickerOpen(false)
  }, [driverID, name])

  const ssh = useSSHAccess({ locale, driverID, name, enabled: isMacOSDriver, onToast, onError })

  const isQcow2 = !!detail && /\.qcow2$/i.test(detail.disk ?? '')
  const showSnapshots = isMacOSDriver
    ? !!detail && !detail.has_installer && !detail.recovery_mode && isQcow2
    : features.snapshot && state !== 'broken' && state !== 'driver_unavailable'

  const gtConnected = !!(stats?.guest_tools_connected ?? detail?.guest_tools_connected)

  let primary: React.ReactNode = null
  let secondary: React.ReactNode = null
  if (state === 'stopped') {
    primary = (
      <Tip label={tr('start')} shortcut={PRIMARY_SHORTCUT}>
        <Button variant="primary" icon={<Play size={14} aria-hidden="true" />} busy={busyAction === 'start'} disabled={busy} onClick={() => onAction('start')}>
          {tr('start')}
        </Button>
      </Tip>
    )
  } else if (suspended) {
    primary = (
      <Tip label={tr('resume')} shortcut={PRIMARY_SHORTCUT} disabled={!canSuspend}>
        <Button
          variant={canSuspend ? 'primary' : 'secondary'}
          icon={<Play size={14} aria-hidden="true" />}
          busy={busyAction === 'resume'}
          disabled={busy || !canSuspend}
          aria-describedby={!canSuspend ? resumeHintId : undefined}
          onClick={() => onAction('resume')}
        >
          {tr('resume')}
        </Button>
      </Tip>
    )
  } else if (state === 'starting') {
    primary = <Button variant="primary" busy>{tr('state_starting')}</Button>
  } else if (state === 'stopping') {
    primary = <Button busy>{tr('state_stopping')}</Button>
  } else if (state === 'suspending') {
    primary = <Button busy>{tr('state_suspending')}</Button>
  } else if (state === 'resuming') {
    primary = <Button variant="primary" busy>{tr('state_resuming')}</Button>
  } else if (running) {
    const showLabel = tr(guideActive ? 'showInstallGuide' : 'showWindow')
    if (promotedEndpoint) {
      const action = defaultEndpointAction(promotedEndpoint.kind)
      const label = action ? endpointActionLabel(promotedEndpoint.kind, action) : endpointKindLabel(promotedEndpoint.kind)
      primary = (
        <Tip label={label} shortcut={PRIMARY_SHORTCUT}>
          <Button
            variant="primary"
            icon={endpointIcon(promotedEndpoint.kind, 14)}
            busy={endpointBusy === `${endpointKey(promotedEndpoint)}:`}
            disabled={busy}
            onClick={() => runEndpointAction(promotedEndpoint, '')}
          >
            {label}
          </Button>
        </Tip>
      )
    } else if (access?.kind === 'window') {
      primary = (
        <Tip label={showLabel} shortcut={PRIMARY_SHORTCUT}>
          <Button variant="primary" icon={<AppWindow size={14} aria-hidden="true" />} busy={busyAction === 'focus'} disabled={busy} onClick={() => onAction('focus')}>
            {showLabel}
          </Button>
        </Tip>
      )
    }
    secondary = <ShutdownButton key={name} locale={locale} busyAction={busyAction} onAction={onAction} />
  } else if (state === 'broken') {
    primary = <Button variant="primary" icon={<Terminal size={14} aria-hidden="true" />} onClick={onViewLogs}>{tr('viewLogs')}</Button>
  }

  const pillClass = running ? ' is-running' : suspended ? ' is-suspended' : state === 'broken' ? ' is-broken' : transitioning ? ' is-busy' : ''
  const uptimeTip = running && stats && stats.uptime_seconds > 0 ? formatUptime(stats.uptime_seconds, locale) : undefined
  const dropStyle = detail && !installing
    ? ({ '--wails-drop-target': 'drop' } as React.CSSProperties)
    : undefined

  const matchedAutoInstaller = (autoInstallers ?? []).find((p) => !p.guest_families?.length || p.guest_families.includes(guestFamily))
  const showAutoInstaller = !!matchedAutoInstaller && (
    installing || phase === 'installer' || phase === 'recovery' || agentSession?.plugin_id === matchedAutoInstaller.plugin_id
  )

  const defaultTileArt = guestArt
    ? <GuestArt family={guestFamily} shape="tile" />
    : <VersionArt shape="tile" major={macosMajor} name={shownName} />

  const detailsContent = (
    <TechInfo locale={locale} name={name} driverID={driverID} detail={detail} vmInfo={vmInfo} onCopy={onCopy} />
  )

  const snapshotsContent = (
    <SnapshotSection
      locale={locale}
      driverID={driverID}
      name={name}
      state={state}
      shown={showSnapshots}
      locked={running || suspended || transitioning}
      onToast={onToast}
      onError={onError}
    />
  )

  return (
    <div
      className="vm-workbench vm-page vm-page-drop rg-p-vm-page"
      data-vm-state={state}
      data-driver={driverID}
      data-guest-family={guestFamily}
      data-remote-control={agentSession ? 'true' : undefined}
      style={dropStyle}
    >
      <div className="vm-stage">
        {dropping && (
          <div className="drop-banner" role="status" aria-live="polite">
            <Upload size={16} aria-hidden="true" />
            <span>{tr('dropFilesHint')}</span>
          </div>
        )}

        <header className="vm-stage-header rg-p-vm-header" aria-labelledby="vm-name">
          <div className="vm-stage-title-group">
            <Tip label={tr('iconCustomTitle')} disabled={iconPickerOpen}>
              <button
                ref={iconTriggerRef}
                type="button"
                className="vm-stage-icon-btn"
                aria-label={tr('iconCustomTitle')}
                aria-expanded={iconPickerOpen}
                onClick={() => onVMIconChange && setIconPickerOpen((o) => !o)}
              >
                {vmIconChoice ? <CustomVMIconsBadge choice={vmIconChoice} size={26} /> : defaultTileArt}
              </button>
            </Tip>

            {editingName ? (
              <input
                ref={nameInputRef}
                className="vm-name-input"
                value={nameDraft}
                maxLength={60}
                placeholder={name}
                aria-label={tr('displayNameLabel')}
                autoFocus
                onFocus={(e) => e.currentTarget.select()}
                onChange={(e) => setNameDraft(e.target.value)}
                onBlur={() => void saveName()}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') { e.preventDefault(); void saveName() }
                  if (e.key === 'Escape') { e.preventDefault(); setEditingName(false) }
                }}
              />
            ) : (
              <h1 className="vm-stage-name" id="vm-name">
                <Tip label={displayName ? tr('displayNameTip', { name }) : tr('displayNameEdit')}>
                  <button type="button" className="vm-name-btn" onClick={startRename}>
                    <span>{shownName}</span>
                    <Pencil size={13} className="vm-name-pencil" aria-hidden="true" />
                  </button>
                </Tip>
              </h1>
            )}

            <div className={`vm-stage-pill${pillClass}`} role="status" title={uptimeTip}>
              <StatusShape kind={statusKind(state)} />
              <span>{tr(`state_${state}` as I18nKey)}</span>
              {uptimeTip && <span className="vm-stage-uptime"> · {uptimeTip}</span>}
            </div>

            <span className="rg-slot-anchor" data-rg-slot="vm.header.trailing" />
          </div>

          <div className="vm-stage-actions rg-p-vm-actions">
            {running && pending.length > 0 && (
              <Button
                variant="soft-outline"
                icon={<RotateCw size={12} aria-hidden="true" />}
                busy={busyAction === 'restart'}
                disabled={busy}
                onClick={() => onAction('restart')}
              >
                {tr('inspectorRestartApply')}
              </Button>
            )}
            {primary}
            {secondary}
            <IconButton
              className={`vm-insp-toggle-btn${inspectorCollapsed ? ' is-visible' : ''}`}
              label={tr('inspectorToggle')}
              shortcut="Ctrl+I"
              aria-expanded={drawerOpen}
              icon={<SlidersHorizontal size={14} aria-hidden="true" />}
              onClick={toggleInspector}
            />
            <VMMoreMenu
              locale={locale}
              vmKey={vmKey}
              running={running}
              suspended={suspended}
              transitioning={transitioning}
              busy={busy}
              busyAction={busyAction}
              canSuspend={canSuspend}
              isMacOSDriver={isMacOSDriver}
              installing={installing}
              exportingDiagnostics={exportingDiagnostics}
              fullscreenHotkey={fullscreenHotkey}
              detail={detail}
              detailStale={detailStale}
              stats={stats}
              features={features}
              toolbarMenus={toolbarMenus}
              onCloseFocus={() => {
                if (!renameFromMenu.current) return false
                renameFromMenu.current = false
                nameInputRef.current?.focus()
                return true
              }}
              onStartRename={() => { renameFromMenu.current = true; startRename() }}
              onSettings={onSettings}
              onOpenAffinity={onOpenAffinity}
              onViewLogs={onViewLogs}
              onDelete={onDelete}
              onAction={onAction}
              onPluginCommand={onPluginCommand}
            />
            <span className="rg-slot-anchor" data-rg-slot="vm.toolbar" />
          </div>
        </header>

        <div className="vm-stage-ambient">
          <div className="rg-p-vm-preview vm-stage-preview-wrap">
            <span data-rg-slot="vm.preview.tl" className="rg-preview-anchor tl" />
            <span data-rg-slot="vm.preview.tr" className="rg-preview-anchor tr" />
            <span data-rg-slot="vm.preview.bl" className="rg-preview-anchor bl" />
            <span data-rg-slot="vm.preview.br" className="rg-preview-anchor br" />
            <VMScreen
              thumb={thumb}
              art={guestArt
                ? <GuestArt family={guestFamily} shape="screen" className="vm-screen-art" />
                : <VersionArt shape="screen" className="vm-screen-art" major={macosMajor} name={shownName} />}
              running={running}
              startLabel={suspended ? tr('resume') : tr('start')}
              showLabel={tr('showWindow')}
              shotLabel={tr('copyScreenshot')}
              fullscreenLabel={features.fullscreen && detail?.graphics !== 'vmware-svga' ? tr('toggleFullscreen') : undefined}
              onStart={!busy && (state === 'stopped' || (suspended && canSuspend)) ? () => onAction(suspended ? 'resume' : 'start') : undefined}
              onShow={running && !busy && features.window ? () => onAction('focus') : undefined}
              onScreenshot={running && !busy && features.screenshot ? () => onAction('screenshot') : undefined}
              onFullscreen={running && !busy && features.fullscreen && detail?.graphics !== 'vmware-svga' ? () => onAction('fullscreen') : undefined}
            />
          </div>
        </div>

        <VMSummary
          locale={locale}
          running={running}
          detail={detail}
          vmInfo={vmInfo}
          isMacOSDriver={isMacOSDriver}
          guestFamily={guestFamily}
          host={host}
          stats={stats}
          onInspectField={handleInspectField}
        />

        {agentSession && (() => {
          const paused = !!(agentSession.paused_for_user || agentSession.takeover_paused)
          const title = tr('remoteControlActive', { plugin: agentSession.plugin_name || agentSession.plugin_id })
          return (
            <div className="notice notice-info" role="status" aria-live="polite">
              <span className="notice-main">
                <HostIcon name="remote-control"><Bot size={15} className="notice-icon" aria-hidden="true" /></HostIcon>
                <span className="notice-text">
                  <span className="notice-title">{title}</span>
                  {agentSession.message && <span className="notice-sub">{agentSession.message}</span>}
                </span>
              </span>
              <div className="hstack">
                {!paused && onPauseAgentSession && <Button onClick={onPauseAgentSession}>{tr('remoteControlPause')}</Button>}
                {paused && onResumeAgentSession && <Button variant="primary" onClick={onResumeAgentSession}>{tr('remoteControlResume')}</Button>}
                {onStopAgentSession && <Button variant="danger" onClick={onStopAgentSession}>{tr('remoteControlStop')}</Button>}
              </div>
            </div>
          )
        })()}

        {provisionReady && installing && !agentSession && (
          <div className="notice notice-info" role="status" aria-live="polite">
            <span className="notice-main">
              <Check size={15} className="notice-icon" aria-hidden="true" />
              <span className="notice-text">
                <span className="notice-title">{tr('provisionReadyNoticeTitle')}</span>
                <span className="notice-sub">{tr('provisionReadyNoticeDesc')}</span>
              </span>
            </span>
            <Button variant="primary" busy={busyAction === 'finishInstall'} disabled={busy} onClick={() => onAction('finishInstall')}>
              {tr('finishInstall')}
            </Button>
          </div>
        )}

        <VMNotices
          locale={locale}
          state={state}
          canSuspend={canSuspend}
          resumeHintId={resumeHintId}
          detail={detail}
          stats={stats}
          host={host}
          pending={pending}
          busyAction={busyAction}
          onAction={onAction}
        />

        {detail && (
          <ConnectionSection
            locale={locale}
            vmKey={vmKey}
            state={state}
            detail={detail}
            stats={stats}
            pending={pending}
            currentAgentVersion={currentAgentVersion}
            installing={installing}
            guestToolsLocked={guestToolsLocked}
            ssh={ssh}
            busyAction={busyAction}
            onAction={onAction}
            onCopy={onCopy}
            onTypeText={onTypeText}
            onDeliverFile={onDeliverFile}
          />
        )}

        {!isMacOSDriver && (
          <div className="vm-stage-conn">
            <EndpointSection locale={locale} endpoints={vmInfo?.endpoints} promotedEndpoint={promotedEndpoint} state={endpoints} />
          </div>
        )}

        {running && isMacOSDriver && (
          <div className="vm-shortcut-foot" aria-hidden="true">
            <span className="vm-shortcut-item">
              <kbd className="vm-shortcut-kbd">Ctrl+Alt+Win</kbd>
              <span>{tr('shortcutBarRelease')}</span>
            </span>
            {fullscreenHotkey && features.fullscreen && detail?.graphics !== 'vmware-svga' && (
              <>
                <span className="vm-shortcut-sep">·</span>
                <span className="vm-shortcut-item">
                  <kbd className="vm-shortcut-kbd">{fullscreenHotkey}</kbd>
                  <span>{tr('toggleFullscreen')}</span>
                </span>
              </>
            )}
          </div>
        )}

        {showAutoInstaller && matchedAutoInstaller && (
          <VMAutoInstallPanel
            locale={locale}
            provider={matchedAutoInstaller}
            driverID={driverID}
            vmName={name}
            guestLang={detail?.guest_lang || 'zh-Hans:0'}
            sessionRefreshKey={agentSession ? `${agentSession.plugin_id}:${agentSession.status ?? ''}:${agentSession.stage ?? ''}` : ''}
            onCopy={onCopy}
            onError={onError}
            onToast={onToast}
          />
        )}

        {detail && installing && (!installGuideEnabled || state === 'stopped') && (
          <InstallCard
            key={name}
            locale={locale}
            name={name}
            detail={detail}
            running={running}
            installGuideEnabled={installGuideEnabled}
            busyAction={busyAction}
            onAction={onAction}
            onCopy={onCopy}
            onTypeText={onTypeText}
          />
        )}
      </div>

      <Suspense fallback={null}>
        <VMInspector
          locale={locale}
          driverID={driverID}
          vmName={name}
          shownName={shownName}
          isMacOSDriver={isMacOSDriver}
          detail={detail}
          detailStale={detailStale}
          stats={stats}
          vmInfo={vmInfo}
          host={host}
          running={running}
          suspended={suspended}
          installing={installing}
          pending={pending}
          fixedModeSupported={fixedModeSupported}
          guestToolsConnected={gtConnected}
          hostDNS={hostDNS}
          canUseHostDNS={canUseHostDNS}
          busyAction={busyAction}
          preventSleepBusy={preventSleepBusy}
          logLines={logLines}
          exportingDiagnostics={exportingDiagnostics}
          tab={inspectorTab}
          onTabChange={setInspectorTab}
          focusRequest={focusRequest}
          drawerOpen={drawerOpen}
          collapsed={inspectorCollapsed}
          onCloseDrawer={() => setDrawerOpen(false)}
          detailsContent={detailsContent}
          snapshotsContent={snapshotsContent}
          onCopy={onCopy}
          onTypeText={onTypeText}
          onTogglePreventSleep={onTogglePreventSleep}
          onOpenAdvancedSettings={onSettings}
          onRetryDetail={onRetryDetail}
          onSaved={onSavedConfig}
          onRestart={() => onAction('restart')}
          onExportDiagnostics={() => onAction('exportDiagnostics')}
          onOpenRawLogsDrawer={onViewLogs}
          onToast={(toast) => {
            if (onToastObj) onToastObj(toast)
            else onToast(toast.title)
          }}
          onError={onError}
        />
      </Suspense>

      <SSHUserDialog locale={locale} state={ssh} />

      {onVMIconChange && (
        <IconCustomizerPopover
          open={iconPickerOpen}
          anchorRef={iconTriggerRef}
          locale={locale}
          vmLabel={shownName}
          value={vmIconChoice}
          defaultArt={defaultTileArt}
          onChange={onVMIconChange}
          onClose={() => setIconPickerOpen(false)}
        />
      )}
    </div>
  )
}
