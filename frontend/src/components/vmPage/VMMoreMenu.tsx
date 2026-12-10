import * as Menu from '@radix-ui/react-dropdown-menu'
import {
  Archive,
  Camera,
  ChevronDown,
  CopyPlus,
  Cpu,
  FolderOpen,
  Keyboard,
  LifeBuoy,
  Maximize2,
  Minimize2,
  Pause,
  Pencil,
  Power,
  RotateCw,
  Settings,
  Square,
  Terminal,
  Trash,
} from 'lucide-react'
import React, { useState } from 'react'
import { I18nKey, localeDir, locText, t } from '../../i18n'
import type { Locale, PluginUIContributions, VMAction, VMBusyAction, VMDetail, VMStats } from '../../types'
import { Button } from '../../ui/controls'
import { ConfirmDialog } from '../../ui/dialog'
import { ActionMenu } from '../../ui/menu'
import { HostIcon } from '../../ui/themeVisuals'

export function ShutdownButton({
  locale,
  busyAction,
  onAction,
}: {
  locale: Locale
  busyAction?: VMBusyAction
  onAction: (action: VMAction) => void
}) {
  const [confirmForceStop, setConfirmForceStop] = useState(false)
  const label = t(locale, 'shutdownMode')

  return (
    <>
      <div className="shutdown-button" role="group" aria-label={label}>
        <Button
          variant="secondary"
          icon={<Square size={13} aria-hidden="true" />}
          busy={busyAction === 'stop' || busyAction === 'forceStop'}
          disabled={!!busyAction}
          onClick={() => onAction('stop')}
        >
          {t(locale, 'stop')}
        </Button>
        <Menu.Root dir={localeDir(locale)}>
          <Menu.Trigger asChild>
            <Button variant="secondary" disabled={!!busyAction} aria-label={label} title={label}>
              <ChevronDown size={13} aria-hidden="true" />
            </Button>
          </Menu.Trigger>
          <Menu.Portal>
            <Menu.Content className="menu rg-p-menu" align="end" sideOffset={4} collisionPadding={8}>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={!!busyAction} onSelect={() => onAction('stop')}>
                <Square size={14} aria-hidden="true" /> {t(locale, 'stop')}
              </Menu.Item>
              <Menu.Item className="menu-item rg-p-menu-item danger" disabled={busyAction === 'forceStop'} onSelect={() => setConfirmForceStop(true)}>
                <HostIcon name="force-stop"><Power size={14} aria-hidden="true" /></HostIcon> {t(locale, 'forceStop')}
              </Menu.Item>
            </Menu.Content>
          </Menu.Portal>
        </Menu.Root>
      </div>
      {confirmForceStop && (
        <ConfirmDialog
          title={t(locale, 'forceStop')}
          description={t(locale, 'forceStopConfirmDesc')}
          cancelLabel={t(locale, 'cancel')}
          confirmLabel={t(locale, 'forceStop')}
          onCancel={() => setConfirmForceStop(false)}
          onConfirm={() => { setConfirmForceStop(false); onAction('forceStop') }}
        />
      )}
    </>
  )
}

interface MoreMenuProps {
  locale: Locale
  vmKey: string
  running: boolean
  suspended: boolean
  transitioning: boolean
  busy: boolean
  busyAction?: VMBusyAction
  canSuspend: boolean
  isMacOSDriver: boolean
  installing: boolean
  exportingDiagnostics: boolean
  fullscreenHotkey?: string
  detail: VMDetail | null
  detailStale?: boolean
  stats: VMStats | null
  features: {
    fullscreen: boolean
    sendText: boolean
    screenshot: boolean
    clone: boolean
    affinity: boolean
  }
  toolbarMenus: NonNullable<PluginUIContributions['menus']>
  onCloseFocus: () => boolean
  onStartRename: () => void
  onSettings: () => void
  onOpenAffinity: () => void
  onViewLogs: () => void
  onDelete: () => void
  onAction: (action: VMAction) => void
  onPluginCommand: (pluginID: string, command: string, title: string) => void
}

export const VMMoreMenu: React.FC<MoreMenuProps> = ({
  locale,
  vmKey,
  running,
  suspended,
  transitioning,
  busy,
  busyAction,
  canSuspend,
  isMacOSDriver,
  installing,
  exportingDiagnostics,
  fullscreenHotkey,
  detail,
  detailStale = false,
  stats,
  features,
  toolbarMenus,
  onCloseFocus,
  onStartRename,
  onSettings,
  onOpenAffinity,
  onViewLogs,
  onDelete,
  onAction,
  onPluginCommand,
}) => {
  const tr = (k: I18nKey) => t(locale, k)
  const [confirmForceStop, setConfirmForceStop] = useState(false)

  return (
    <>
    <ActionMenu key={vmKey} locale={locale} label={tr('more')} onCloseFocus={onCloseFocus}>
      {running && (
        <>
          {canSuspend && (
            <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('suspend')}>
              <HostIcon name="suspend"><Pause size={14} /></HostIcon> {tr('suspend')}
            </Menu.Item>
          )}
          {features.fullscreen && detail?.graphics !== 'vmware-svga' && (
            <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('fullscreen')}>
              {stats?.window_fullscreen ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
              <span className="menu-label">{tr(stats?.window_fullscreen ? 'exitFullscreen' : 'enterFullscreen')}</span>
              {fullscreenHotkey && <kbd className="menu-shortcut">{fullscreenHotkey}</kbd>}
            </Menu.Item>
          )}
          <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('restart')}>
            <HostIcon name="restart"><RotateCw size={14} /></HostIcon> {tr('restart')}
          </Menu.Item>
          {features.sendText && (
            <>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('sendText')}>
                <Keyboard size={14} /> {tr('sendText')}
              </Menu.Item>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('type')}>
                <Keyboard size={14} /> {tr('typeClipboard')}
              </Menu.Item>
            </>
          )}
          {features.screenshot && (
            <Menu.Item className="menu-item rg-p-menu-item" disabled={busy} onSelect={() => onAction('screenshot')}>
              <HostIcon name="screenshot"><Camera size={14} /></HostIcon> {tr('copyScreenshot')}
            </Menu.Item>
          )}
          <Menu.Separator className="menu-sep" />
        </>
      )}
      {isMacOSDriver && (
        <Menu.Item className="menu-item rg-p-menu-item" disabled={!detail || detailStale || suspended || transitioning} onSelect={onSettings}>
          <Settings size={14} /> {tr('inspectorAdvancedEntry')}
        </Menu.Item>
      )}
      {detail && (
        <>
          {installing ? (
            <Menu.Item className="menu-item rg-p-menu-item" disabled={busy || suspended || transitioning} onSelect={() => onAction('finishInstall')}>
              <LifeBuoy size={14} /> {tr('finishInstall')}
            </Menu.Item>
          ) : (
            <>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={busy || suspended || transitioning} onSelect={() => onAction('enterRecovery')}>
                <LifeBuoy size={14} /> {tr('enterRecovery')}
              </Menu.Item>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={running || suspended || transitioning || busy} onSelect={() => onAction('cloneVM')}>
                <HostIcon name="clone"><CopyPlus size={14} /></HostIcon> {tr('cloneVM')}
              </Menu.Item>
            </>
          )}
          <Menu.Item className="menu-item rg-p-menu-item" onSelect={onOpenAffinity}>
            <Cpu size={14} /> {tr('affinityMenu')}
          </Menu.Item>
        </>
      )}
      {!isMacOSDriver && features.clone && (
        <Menu.Item className="menu-item rg-p-menu-item" disabled={running || suspended || transitioning || busy} onSelect={() => onAction('cloneVM')}>
          <HostIcon name="clone"><CopyPlus size={14} /></HostIcon> {tr('cloneVM')}
        </Menu.Item>
      )}
      {!isMacOSDriver && features.affinity && (
        <Menu.Item className="menu-item rg-p-menu-item" onSelect={onOpenAffinity}>
          <Cpu size={14} /> {tr('affinityMenu')}
        </Menu.Item>
      )}
      <Menu.Item className="menu-item rg-p-menu-item" onSelect={onStartRename}>
        <Pencil size={14} /> {tr('displayNameEditEllipsis')}
      </Menu.Item>
      <Menu.Separator className="menu-sep" />
      {isMacOSDriver && (
        <Menu.Item className="menu-item rg-p-menu-item" onSelect={() => onAction('openFolder')}>
          <HostIcon name="folder"><FolderOpen size={14} /></HostIcon> {tr('openFolder')}
        </Menu.Item>
      )}
      <Menu.Item className="menu-item rg-p-menu-item" onSelect={onViewLogs}>
        <HostIcon name="logs"><Terminal size={14} /></HostIcon> {tr('viewLogs')}
      </Menu.Item>
      <Menu.Item className="menu-item rg-p-menu-item" disabled={exportingDiagnostics} onSelect={() => onAction('exportDiagnostics')}>
        <Archive size={14} /> {tr('exportDiagnostics')}
      </Menu.Item>
      {toolbarMenus.map((m) => {
        const title = locText(m.title as Record<string, string> | undefined, locale, m.id)
        return (
          <Menu.Item
            key={`${m.pluginId}:${m.id}`}
            className="menu-item rg-p-menu-item"
            disabled={busy}
            onSelect={() => onPluginCommand(m.pluginId ?? '', m.command, title)}
          >
            {title}
          </Menu.Item>
        )
      })}
      <Menu.Separator className="menu-sep" />
      {suspended && (
        <Menu.Item className="menu-item rg-p-menu-item danger" disabled={busy} onSelect={() => onAction('discardSuspend')}>
          <Power size={14} /> {tr('discardSuspend')}
        </Menu.Item>
      )}
      {(running || transitioning) && (
        <Menu.Item className="menu-item rg-p-menu-item danger" disabled={busyAction === 'forceStop'} onSelect={() => setConfirmForceStop(true)}>
          <HostIcon name="force-stop"><Power size={14} /></HostIcon> {tr('forceStop')}
        </Menu.Item>
      )}
      <Menu.Item className="menu-item rg-p-menu-item danger" disabled={running || suspended || transitioning || busy} onSelect={onDelete}>
        <HostIcon name="delete"><Trash size={14} /></HostIcon> {tr('delete')}
      </Menu.Item>
    </ActionMenu>
    {confirmForceStop && (
      <ConfirmDialog
        title={tr('forceStop')}
        description={t(locale, 'forceStopConfirmDesc')}
        cancelLabel={tr('cancel')}
        confirmLabel={tr('forceStop')}
        onCancel={() => setConfirmForceStop(false)}
        onConfirm={() => { setConfirmForceStop(false); onAction('forceStop') }}
      />
    )}
    </>
  )
}
