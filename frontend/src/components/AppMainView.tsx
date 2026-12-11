import React, { Suspense, lazy, useRef, useState } from 'react'
import { CreatingVMView } from './CreatingVMView'
import {
  ABOUT_ID,
  HOST_ID,
  INSTALLERS_ID,
  OVERVIEW_ID,
  PLUGINS_ID,
  PROXY_ID,
  SETTINGS_ID,
  TROUBLESHOOT_ID,
} from './Sidebar'
import { VMOverviewPage } from './VMOverviewPage'
import { VMPage } from './VMPage'
import { I18nKey, locText, t } from '../i18n'
import type { LogLine } from '../lib/logs'
import { pluginViewKey, type PluginViewRoute } from '../lib/pluginViewRouter'
import type { PluginViewMeta } from '../lib/usePluginViews'
import type { UpdatePhase } from '../lib/useAppUpdate'
import type { VMIconChoice, VMIconsMap } from '../lib/vmIconPrefs'
import { vmRefKey } from '../lib/vmRef'
import type {
  AppState,
  AppUpdateInfo,
  AutoInstallerProviderView,
  Locale,
  PluginUIContributions,
  Task,
  VMAction,
  VMBusyAction,
  VMDetail,
  VMInfo,
  VMListItem,
  ViewContribution,
} from '../types'
import type { ToastInput } from '../ui/toast'
import { api } from '../wails'

const HostView = lazy(() => import('./HostView').then((m) => ({ default: m.HostView })))
const TroubleshootPage = lazy(() => import('./TroubleshootPage').then((m) => ({ default: m.TroubleshootPage })))
const ImagesPage = lazy(() => import('./ImagesPage').then((m) => ({ default: m.ImagesPage })))
const ProxyPage = lazy(() => import('./proxy/ProxyPage').then((m) => ({ default: m.ProxyPage })))
const PluginsPage = lazy(() => import('./PluginsPage').then((m) => ({ default: m.PluginsPage })))
const AppSettingsPage = lazy(() => import('./AppSettingsPage').then((m) => ({ default: m.AppSettingsPage })))
const AboutPage = lazy(() => import('./AboutPage').then((m) => ({ default: m.AboutPage })))

interface AppMainViewProps {
  state: AppState | null
  loadError: string
  locale: Locale
  theme: 'light' | 'dark'
  themeMode: 'system' | 'light' | 'dark'
  canLight: boolean
  canDark: boolean
  selected: string
  vms: VMListItem[]
  selectedVM: VMListItem | undefined
  selectedIsMacOS: boolean
  selectedCreating: { name: string; task?: Task } | undefined
  effectiveState: string
  detail: VMDetail | null
  detailStale?: boolean
  vmInfo: VMInfo | null
  pending: { field: string; from: string; to: string }[]
  fixedModeSupported: boolean
  hostReady: boolean
  canSuspendVM: (vm: VMListItem | undefined) => boolean
  busyActions: Record<string, VMBusyAction>
  diagExporting: boolean
  displayNames: Record<string, string>
  macosMajors: Record<string, number | null>
  vmIcons: VMIconsMap
  logLines: LogLine[]
  tasks: Task[]
  runtimeTask: Task | null
  pluginUI: PluginUIContributions | null
  activePluginRoute: PluginViewRoute | null
  activePluginView: ViewContribution | undefined
  pluginViewMeta: Record<string, PluginViewMeta>
  vmTabViews: ViewContribution[]
  settingsPluginViews: { id: string; title: string; badge?: string; onOpen: () => void }[]
  autoInstallers: AutoInstallerProviderView[]
  fullscreenHotkey?: string
  dropping: boolean
  appUpdateChannel: 'stable' | 'alpha' | 'dev'
  updateInfo: AppUpdateInfo | null
  updatePhase: UpdatePhase
  updateTask: Task | null
  updateInstalling: boolean
  overviewHeroArt: React.ReactNode
  renderVMIcon: (vm: VMListItem, size: number) => React.ReactNode
  renderVMScreenArt: (vm: VMListItem) => React.ReactNode
  renderNativeInstallerSource: (nativeId: string, opts: { refreshSignal: number; onBusyChange: (busy: boolean) => void }) => React.ReactNode
  renderPluginView: (route: PluginViewRoute, view: ViewContribution, dialog?: boolean) => React.ReactNode
  onSelect: (id: string) => void
  onOpenView: (view: ViewContribution, targetVM?: string) => void
  onOpenViewFromClick: (view: ViewContribution, targetVM?: string) => void
  onCloseView: () => void
  onNavigateHost: (target: { page?: string; vm?: string }) => void
  onRefresh: (reloadDetail?: boolean) => Promise<void>
  onThemeChanged: () => void
  onThemeMode: (mode: 'system' | 'light' | 'dark') => void
  onSetLocale: (l: Locale) => Promise<void>
  onCancelTask: (id: string) => void
  onOpenLogs: (tab?: 'app' | 'serial' | 'qemu') => void
  onPrimaryVM: (key: string) => void
  onSidebarContextAction: (name: string, action: VMAction | 'settings') => void
  onNewVM: () => void
  onExportDiagnostics: () => void
  onDisplayNameSaved: (refKey: string, name: string) => void
  onVMIconChange: (refKey: string, choice: VMIconChoice | undefined) => void
  onVMAction: (action: VMAction) => void
  onPluginCommand: (pluginID: string, command: string, title?: string) => void
  onOpenSettings: () => void
  onRetryDetail?: () => void
  onOpenAffinity: (target: { name: string; driverID: string }) => void
  onDeleteVM: (refKey: string) => void
  onCopy: (text: string) => Promise<void>
  onTypeText: (refKey: string, driverID: string, name: string, text: string) => void
  onAppUpdateChannel: (ch: 'stable' | 'alpha' | 'dev') => Promise<void>
  onAppUpdate: (info: AppUpdateInfo | null) => void
  onDownloadUpdate: () => void
  onInstallUpdate: () => void
  onChannel: (alpha: boolean) => void
  onInstallRuntime: (commit: string) => void
  onImportRuntime: () => Promise<void>
  onToast: (toast: ToastInput) => void
  onError: (title: string, error: unknown) => void
}

export const AppMainView: React.FC<AppMainViewProps> = (props) => {
  const {
    state, loadError, locale, theme, themeMode, canLight, canDark,
    selected, vms, selectedVM, selectedIsMacOS, selectedCreating,
    effectiveState, detail, detailStale = false, vmInfo, pending, fixedModeSupported,
    hostReady, canSuspendVM, busyActions, diagExporting,
    displayNames, macosMajors, vmIcons, logLines, tasks, runtimeTask,
    pluginUI, activePluginRoute, activePluginView, pluginViewMeta,
    vmTabViews, settingsPluginViews, autoInstallers, fullscreenHotkey,
    dropping, appUpdateChannel, updateInfo, updatePhase, updateTask,
    updateInstalling, overviewHeroArt, renderVMIcon, renderVMScreenArt,
    renderNativeInstallerSource, renderPluginView,
    onSelect, onOpenView, onOpenViewFromClick, onCloseView, onNavigateHost,
    onRefresh, onThemeChanged, onThemeMode, onSetLocale, onCancelTask,
    onOpenLogs, onPrimaryVM, onSidebarContextAction, onNewVM,
    onExportDiagnostics, onDisplayNameSaved, onVMIconChange, onVMAction,
    onPluginCommand, onOpenSettings, onRetryDetail, onOpenAffinity, onDeleteVM,
    onCopy, onTypeText, onAppUpdateChannel, onAppUpdate,
    onDownloadUpdate, onInstallUpdate, onChannel, onInstallRuntime,
    onImportRuntime, onToast, onError,
  } = props

  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const sleepBusyRef = useRef<Set<string>>(new Set())
  const [sleepBusyByVM, setSleepBusyByVM] = useState<Record<string, boolean>>({})

  const renderVMTabs = () => {
    if (!selectedVM || vmTabViews.length === 0) return null
    return (
      <div className="tabs rg-p-tabs" role="tablist" aria-label={tr('overview')}>
        <button type="button" role="tab" className="tab rg-p-tab" aria-selected={!activePluginRoute || activePluginRoute.location !== 'vm.tab'} onClick={onCloseView}>
          {tr('overview')}
        </button>
        {vmTabViews.map((view) => {
          const key = pluginViewKey({ pluginId: view.pluginId ?? '', viewId: view.id })
          const selectedTab = activePluginRoute?.location === 'vm.tab' && pluginViewKey(activePluginRoute) === key
          const badge = pluginViewMeta[key]?.badge
          return (
            <button key={key} type="button" role="tab" className="tab rg-p-tab" aria-selected={selectedTab} onClick={() => onOpenViewFromClick(view, vmRefKey(selectedVM))}>
              {locText(view.title, locale, view.id)}{badge ? ` · ${badge.text}` : ''}
            </button>
          )
        })}
      </div>
    )
  }

  return (
    <main className="main rg-p-main">
      <div className="scroll">
        {state?.vm_list_error && <div className="notice notice-error" role="alert">{state.vm_list_error}</div>}
        <Suspense fallback={null}>
          {!state ? (
            <div className="page">
              {loadError ? <div className="notice notice-error">{loadError}</div> : <span className="muted">…</span>}
            </div>
          ) : activePluginRoute && activePluginView ? (
            <>
              {activePluginRoute.location === 'vm.tab' && renderVMTabs()}
              {renderPluginView(activePluginRoute, activePluginView)}
            </>
          ) : selected === INSTALLERS_ID ? (
            <ImagesPage
              locale={locale}
              appearance={theme}
              pluginUI={pluginUI}
              onOpenPlugins={() => onSelect(PLUGINS_ID)}
              renderNativeSource={renderNativeInstallerSource}
            />
          ) : selected === PROXY_ID ? (
            <ProxyPage
              locale={locale}
              vms={vms}
              displayNames={displayNames}
              tasks={tasks}
              onOpenSettings={() => onSelect(SETTINGS_ID)}
              onToast={onToast}
              onError={onError}
            />
          ) : selected === PLUGINS_ID ? (
            <PluginsPage
              locale={locale}
              appearance={theme}
              safeMode={state.safe_mode}
              runtimeCommit={state.active_runtime?.commit}
              onRefresh={onRefresh}
              onError={onError}
              onThemeChanged={onThemeChanged}
              onLocaleSwitch={(l) => void onSetLocale(l)}
              onOpenView={onOpenView}
              onNavigate={(target) => {
                if (target.page === 'proxy') {
                  onSelect(PROXY_ID)
                  return
                }
                onNavigateHost(target)
              }}
            />
          ) : selectedCreating ? (
            <CreatingVMView
              locale={locale}
              name={selectedCreating.name}
              task={selectedCreating.task}
              onCancel={onCancelTask}
              onContinueBackground={() => onSelect(OVERVIEW_ID)}
              onViewLogs={() => onOpenLogs('app')}
            />
          ) : selected === OVERVIEW_ID ? (
            <VMOverviewPage
              locale={locale}
              vms={vms}
              transitions={state.transitions ?? {}}
              busyActions={busyActions}
              displayNames={displayNames}
              canSuspendVM={canSuspendVM}
              heroArt={overviewHeroArt}
              renderVMIcon={renderVMIcon}
              renderVMScreenArt={renderVMScreenArt}
              onSelectVM={onSelect}
              onPrimaryVM={onPrimaryVM}
              onVMAction={onSidebarContextAction}
              onNewVM={onNewVM}
              onOpenImages={() => onSelect(INSTALLERS_ID)}
            />
          ) : selected === TROUBLESHOOT_ID ? (
            <TroubleshootPage
              state={state}
              locale={locale}
              exportingDiagnostics={diagExporting}
              onExportDiagnostics={onExportDiagnostics}
              onOpenLogs={() => onOpenLogs('app')}
              onRefresh={onRefresh}
              onError={onError}
            />
          ) : selectedVM ? (
            <>
              {renderVMTabs()}
              <VMPage
                locale={locale}
                name={selectedVM.name}
                driverID={selectedVM.driver_id ?? ''}
                displayName={displayNames[vmRefKey(selectedVM)] ?? ''}
                onDisplayNameSaved={(n) => onDisplayNameSaved(vmRefKey(selectedVM), n)}
                macosMajor={macosMajors[vmRefKey(selectedVM)] ?? null}
                vmIconChoice={vmIcons[vmRefKey(selectedVM)]}
                onVMIconChange={(choice) => onVMIconChange(vmRefKey(selectedVM), choice)}
                state={effectiveState}
                canSuspend={canSuspendVM(selectedVM)}
                currentAgentVersion={state.current_agent_version}
                guideActive={selectedIsMacOS && (state.active_guides?.includes(selectedVM.name) ?? false)}
                installGuideEnabled={!!state.install_guide_enabled}
                detail={detail}
                detailStale={detailStale}
                vmInfo={vmInfo}
                host={state.host}
                pending={pending}
                fixedModeSupported={fixedModeSupported}
                logLines={logLines}
                busyAction={busyActions[vmRefKey(selectedVM)]}
                preventSleepBusy={!!sleepBusyByVM[vmRefKey(selectedVM)]}
                exportingDiagnostics={diagExporting}
                onAction={onVMAction}
                onPluginCommand={onPluginCommand}
                onSettings={onOpenSettings}
                onRetryDetail={onRetryDetail}
                onOpenAffinity={() => onOpenAffinity({ name: selectedVM.name, driverID: selectedVM.driver_id ?? '' })}
                onDelete={() => onDeleteVM(vmRefKey(selectedVM))}
                onViewLogs={() => onOpenLogs('serial')}
                onCopy={onCopy}
                onTypeText={(text) => onTypeText(vmRefKey(selectedVM), selectedVM.driver_id ?? '', selectedVM.name, text)}
                onTogglePreventSleep={(enabled) => {
                  const targetKey = vmRefKey(selectedVM)
                  const targetName = selectedVM.name
                  if (sleepBusyRef.current.has(targetKey)) return
                  sleepBusyRef.current.add(targetKey)
                  setSleepBusyByVM((prev) => ({ ...prev, [targetKey]: true }))
                  return api.SetGuestPreventSleep(targetName, enabled)
                    .then(() => {
                      onToast({ kind: 'ok', title: tr(enabled ? 'toastPreventSleepOn' : 'toastPreventSleepOff') })
                      return onRefresh(true)
                    })
                    .catch((e) => onError(tr('failGuestTools'), e))
                    .finally(() => {
                      sleepBusyRef.current.delete(targetKey)
                      setSleepBusyByVM((prev) => {
                        if (!prev[targetKey]) return prev
                        const next = { ...prev }
                        delete next[targetKey]
                        return next
                      })
                    })
                }}
                onDeliverFile={() => {
                  api.DeliverFileToGuest(selectedVM.name)
                    .then((fileName) => {
                      if (fileName) onToast({ kind: 'ok', title: tr('toastFileDelivered', { name: fileName }) })
                    })
                    .catch((e) => onError(tr('failGuestTools'), e))
                }}
                onSavedConfig={() => {
                  onToast({ kind: 'ok', title: tr(effectiveState === 'running' ? 'toastSavedNextStart' : 'toastSaved') })
                  void onRefresh(true)
                }}
                onToast={(title) => onToast({ kind: 'ok', title })}
                onToastObj={onToast}
                onError={onError}
                fullscreenHotkey={fullscreenHotkey}
                dropping={dropping}
                pluginUI={pluginUI}
                agentSession={(state.agent_sessions ?? []).find((s) => s.vm_key === vmRefKey(selectedVM) || (!s.driver_id && s.vm_name === selectedVM.name)) ?? null}
                provisionReady={selectedIsMacOS && (state.provision_ready_vms?.includes(vmRefKey(selectedVM)) ?? false)}
                autoInstallers={autoInstallers}
                onStopAgentSession={() => {
                  api.StopAgentSession(selectedVM.driver_id ?? '', selectedVM.name)
                    .then(() => onRefresh())
                    .catch((e) => onError(tr('remoteControlStop'), e))
                }}
                onPauseAgentSession={() => {
                  api.PauseAgentSession(selectedVM.driver_id ?? '', selectedVM.name)
                    .then(() => onRefresh())
                    .catch((e) => onError(tr('remoteControlPause'), e))
                }}
                onResumeAgentSession={() => {
                  api.ResumeAgentSession(selectedVM.driver_id ?? '', selectedVM.name)
                    .then(() => onRefresh())
                    .catch((e) => onError(tr('remoteControlResume'), e))
                }}
              />
            </>
          ) : selected === SETTINGS_ID || selected === ABOUT_ID ? (
            <AppSettingsPage
              state={state}
              locale={locale}
              locales={pluginUI?.locales}
              tasks={tasks}
              themeMode={themeMode}
              canLight={canLight}
              canDark={canDark}
              pluginViews={settingsPluginViews}
              initialTab={selected === ABOUT_ID ? 'about' : 'general'}
              updateDot={!!updateInfo?.has_update}
              aboutContent={(
                <Suspense fallback={null}>
                  <AboutPage
                    embedded
                    locale={locale}
                    appVersion={state.app_version}
                    appUpdateChannel={appUpdateChannel}
                    onAppUpdateChannel={onAppUpdateChannel}
                    appUpdate={updateInfo}
                    onAppUpdate={onAppUpdate}
                    updatePhase={updatePhase}
                    updateTask={updateTask}
                    installing={updateInstalling}
                    onDownloadUpdate={onDownloadUpdate}
                    onCancelUpdate={() => { if (updateTask) onCancelTask(updateTask.id) }}
                    onInstallUpdate={onInstallUpdate}
                    onCopy={onCopy}
                    onError={onError}
                  />
                </Suspense>
              )}
              onThemeMode={onThemeMode}
              onSetLocale={onSetLocale}
              onRefresh={onRefresh}
              onOpenPlugins={() => onSelect(PLUGINS_ID)}
              onOpenTroubleshoot={() => onSelect(TROUBLESHOOT_ID)}
              onOpenHost={() => onSelect(HOST_ID)}
              onToast={(title) => onToast({ kind: 'ok', title })}
              onError={onError}
            />
          ) : (
            <HostView
              state={state}
              locale={locale}
              onRefresh={onRefresh}
              onOpenTroubleshoot={() => onSelect(TROUBLESHOOT_ID)}
              hostReady={hostReady}
              onError={onError}
              onToast={(title) => onToast({ kind: 'ok', title })}
              runtimeTask={runtimeTask}
              onChannel={onChannel}
              onInstallRuntime={onInstallRuntime}
              onImportRuntime={onImportRuntime}
              onCancelTask={onCancelTask}
            />
          )}
        </Suspense>
      </div>
    </main>
  )
}
