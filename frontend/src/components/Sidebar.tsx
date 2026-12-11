import * as Ctx from '@radix-ui/react-context-menu'
import {
  AppWindow,
  Bot,
  Camera,
  CopyPlus,
  Disc,
  FolderOpen,
  Globe,
  LayoutGrid,
  Maximize2,
  Monitor,
  Pause,
  Play,
  Plus,
  Power,
  Puzzle,
  RotateCw,
  Settings,
  Square,
  Trash,
} from 'lucide-react'
import React, { useRef } from 'react'
import { I18nKey, localeDir, t } from '../i18n'
import { hasVisibleDialog } from '../lib/dialogState'
import { guestFamilyOf, vmFeatures } from '../lib/endpoints'
import type { VMIconsMap } from '../lib/vmIconPrefs'
import { vmRefKey } from '../lib/vmRef'
import { VersionArt } from '../macos/VersionArt'
import { AgentSessionView, Locale, VMAction, VMBusyAction, VMListItem } from '../types'
import { StatusShape, Tip, statusKind } from '../ui/controls'
import { HostIcon } from '../ui/themeVisuals'
import { GuestArt, hasGuestArt } from './GuestIcon'
import { CustomVMIconsBadge } from './IconCustomizerPopover'

export const OVERVIEW_ID = '__overview__'
export const HOST_ID = '__host__'
export const TROUBLESHOOT_ID = '__troubleshoot__'
export const INSTALLERS_ID = '__installers__'
export const PROXY_ID = '__proxy__'
export const PLUGINS_ID = '__plugins__'
export const SETTINGS_ID = '__settings__'
export const ABOUT_ID = '__about__'

/** Pages that are not VMs; everything else selectable in the sidebar is a VM ref. */
export const PAGE_IDS: readonly string[] = [
  OVERVIEW_ID,
  HOST_ID,
  TROUBLESHOOT_ID,
  INSTALLERS_ID,
  PROXY_ID,
  PLUGINS_ID,
  SETTINGS_ID,
  ABOUT_ID,
]

interface Props {
  locale: Locale
  vms: VMListItem[]
  transitions: Record<string, string>
  busyActions?: Record<string, VMBusyAction>
  selected: string
  hostReady: boolean
  hostAdviceCount?: number
  canSuspend: boolean
  onSelect: (id: string) => void
  displayNames?: Record<string, string>
  macosMajors?: Record<string, number | null>
  vmIcons?: VMIconsMap
  onActivate?: (name: string) => void
  onNew: () => void
  onVMContextAction?: (name: string, action: VMAction | 'settings') => void
  downloading?: boolean
  safeMode?: boolean
  updateCard?: React.ReactNode
  updateDot?: boolean
  pluginViews?: { id: string; title: string; badge?: string; icon?: string }[]
  agentSessions?: AgentSessionView[]
  creatingVMs?: { name: string; percent: number }[]
}

export const Sidebar: React.FC<Props> = ({
  locale,
  vms,
  transitions,
  busyActions = {},
  selected,
  hostReady,
  hostAdviceCount = 0,
  canSuspend,
  onSelect,
  displayNames = {},
  macosMajors = {},
  vmIcons = {},
  onActivate,
  onNew,
  onVMContextAction,
  downloading,
  safeMode,
  updateCard,
  updateDot,
  pluginViews = [],
  agentSessions = [],
  creatingVMs = [],
}) => {
  const tr = (k: I18nKey) => t(locale, k)
  const listRef = useRef<HTMLDivElement>(null)
  const ctxOpenedByPointerRef = useRef(false)
  const ids = [
    OVERVIEW_ID,
    ...vms.map((v) => vmRefKey(v)),
    ...creatingVMs.map((v) => v.name),
    INSTALLERS_ID,
    PROXY_ID,
    PLUGINS_ID,
    ...pluginViews.map((view) => view.id),
    HOST_ID,
    SETTINGS_ID,
  ]

  const effectiveSelected = selected === TROUBLESHOOT_ID ? HOST_ID : selected === ABOUT_ID ? SETTINGS_ID : selected

  const onKeyDown = (e: React.KeyboardEvent) => {
    const idx = ids.indexOf(effectiveSelected)
    let next = -1
    if (e.key === 'ArrowDown') next = idx < 0 ? 0 : Math.min(ids.length - 1, idx + 1)
    else if (e.key === 'ArrowUp') next = idx < 0 ? ids.length - 1 : Math.max(0, idx - 1)
    else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = ids.length - 1
    if (next < 0) return
    e.preventDefault()
    onSelect(ids[next])
    listRef.current?.querySelector<HTMLElement>(`[data-id="${CSS.escape(ids[next])}"]`)?.focus()
  }

  const hasSelectedInList = ids.includes(effectiveSelected)
  const isHostActive = effectiveSelected === HOST_ID
  const isPrefsActive = effectiveSelected === SETTINGS_ID

  const navBtn = (
    id: string,
    label: string,
    icon: React.ReactNode,
    opts: {
      active?: boolean
      bold?: boolean
      stateLabel?: string
      kind?: ReturnType<typeof statusKind> | null
      onDoubleClick?: () => void
      dot?: boolean
      countPill?: number
      badgeText?: string
      cornerStatus?: 'running' | 'suspended' | 'busy' | 'error' | null
      vm?: { state: string; driver: string; busy: boolean; family: string; remoteControlled?: boolean; remoteLabel?: string }
    } = {},
  ) => {
    const isSelected = opts.active ?? selected === id
    return (
      <button
        key={id}
        type="button"
        role="option"
        data-id={id}
        className={`nav-item rg-p-nav-item${opts.bold ? ' is-parent' : ''}`}
        data-selected={isSelected ? 'true' : 'false'}
        data-vm-state={opts.vm?.state}
        data-driver={opts.vm?.driver}
        data-guest-family={opts.vm?.family}
        data-busy={opts.vm ? (opts.vm.busy ? 'true' : 'false') : undefined}
        data-remote-control={opts.vm?.remoteControlled ? 'true' : undefined}
        aria-selected={isSelected}
        aria-label={opts.stateLabel ? t(locale, 'sidebarItemAria', { label, state: opts.stateLabel }) : label}
        title={opts.stateLabel ? `${label} · ${opts.stateLabel}` : label}
        tabIndex={isSelected || (!hasSelectedInList && id === ids[0]) ? 0 : -1}
        onClick={() => onSelect(id)}
        onDoubleClick={opts.onDoubleClick}
      >
        <span className="nav-icon-slot" aria-hidden="true">
          {icon}
          {opts.cornerStatus && (
            <span className={`nav-corner-dot is-${opts.cornerStatus}`} />
          )}
        </span>
        <span className="nav-label">{label}</span>
        {opts.vm?.remoteControlled && (
          <Tip label={opts.vm.remoteLabel || tr('remoteControlActive')} side="right">
            <span className="hstack" aria-hidden="true">
              <HostIcon name="remote-control"><Bot size={13} aria-hidden="true" /></HostIcon>
            </span>
          </Tip>
        )}
        {opts.dot && <span className="nav-dot" aria-hidden="true" />}
        {opts.countPill !== undefined && opts.countPill > 0 && (
          <span className="nav-count-pill">{opts.countPill}</span>
        )}
        {opts.badgeText && <span className="badge rg-p-badge badge-idle">{opts.badgeText}</span>}
        {opts.kind && opts.kind !== 'stopped' && !opts.cornerStatus && (
          <Tip label={opts.stateLabel || ''} side="right">
            <span className="hstack"><StatusShape kind={opts.kind} /></span>
          </Tip>
        )}
        {opts.vm && (
          <span className="rg-slot-anchor nav-item-trailing" data-rg-slot="nav.item.trailing" data-rg-key={id} aria-hidden="true" />
        )}
      </button>
    )
  }

  return (
    <div className="sidebar-wrap">
      <aside className="sidebar rg-p-sidebar">
        <div className="rg-slot-anchor" data-rg-slot="sidebar.header" />
        {updateCard}
        <div className="nav rg-p-nav" role="listbox" aria-label={tr('sidebarVMs')} ref={listRef} onKeyDown={onKeyDown}>
          <div className="nav-group rg-p-nav-group nav-vms" role="group" aria-label={tr('sidebarVMs')}>
            <div className="sidebar-head rg-p-sidebar-head">
              {navBtn(OVERVIEW_ID, tr('sidebarVMs'), <LayoutGrid size={16} aria-hidden="true" />, { bold: true })}
            </div>

            {vms.length === 0 && creatingVMs.length === 0 && (
              <div className="nav-empty rg-p-empty sr-only" data-rg-slot="empty.state">{tr('emptyVMs')}</div>
            )}

            {vms.map((vm) => {
              const key = vmRefKey(vm)
              const st = transitions[key] ?? vm.state
              const running = st === 'running'
              const stopped = st === 'stopped'
              const suspended = st === 'suspended'
              const transitioning = st === 'starting' || st === 'stopping' || st === 'suspending' || st === 'resuming'
              const busyAction = Object.prototype.hasOwnProperty.call(busyActions, key) ? busyActions[key] : undefined
              const vmBusy = !!busyAction
              const label = displayNames[key] || vm.name
              const features = vmFeatures(vm)
              const family = guestFamilyOf(vm)
              const vmCanSuspend = features.macos ? canSuspend : features.suspend
              const guestArt = hasGuestArt(family)
              const customIcon = vmIcons[key]
              const session = agentSessions.find((s) => s.vm_key === key || (!s.driver_id && s.vm_name === vm.name))
              const remoteLabel = session
                ? t(locale, 'remoteControlActive', { plugin: session.plugin_name || session.plugin_id })
                : undefined
              const cornerStatus = running ? 'running'
                : suspended ? 'suspended'
                : transitioning ? 'busy'
                : (st === 'broken' || st === 'driver_unavailable') ? 'error'
                : null

              const vmArtwork = (
                <span className="nav-vm-art">
                  {customIcon ? (
                    <CustomVMIconsBadge choice={customIcon} size={18} />
                  ) : guestArt ? (
                    <GuestArt family={family} shape="tile" />
                  ) : (
                    <VersionArt shape="tile" major={macosMajors[key] ?? null} name={label} />
                  )}
                </span>
              )

              const trigger = navBtn(key, label, vmArtwork, {
                stateLabel: t(locale, `state_${st}` as I18nKey),
                kind: statusKind(st),
                cornerStatus,
                onDoubleClick: onActivate ? () => onActivate(key) : undefined,
                vm: { state: st, driver: vm.driver_id ?? '', busy: vmBusy || transitioning, family, remoteControlled: !!session, remoteLabel },
              })

              if (!onVMContextAction) return trigger
              return (
                <Ctx.Root key={key} dir={localeDir(locale)}>
                  <Ctx.Trigger
                    asChild
                    onContextMenu={(e) => {
                      ctxOpenedByPointerRef.current = e.button === 2 && (e.clientX !== 0 || e.clientY !== 0)
                    }}
                  >
                    {trigger}
                  </Ctx.Trigger>
                  <Ctx.Portal>
                    <Ctx.Content
                      className="menu rg-p-menu"
                      onCloseAutoFocus={(e) => {
                        if (ctxOpenedByPointerRef.current || hasVisibleDialog()) e.preventDefault()
                      }}
                    >
                      {stopped && (
                        <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'start')}>
                          <HostIcon name="start"><Play size={14} /></HostIcon> {tr('start')}
                        </Ctx.Item>
                      )}
                      {suspended && (
                        <>
                          <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy || !vmCanSuspend} onSelect={() => onVMContextAction(key, 'resume')}>
                            <HostIcon name="resume"><Play size={14} /></HostIcon> {tr('resume')}
                          </Ctx.Item>
                          {!vmCanSuspend && <Ctx.Label className="menu-group-label">{tr('resumeUnavailable')}</Ctx.Label>}
                          <Ctx.Item className="menu-item rg-p-menu-item danger" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'discardSuspend')}>
                            <Power size={14} /> {tr('discardSuspend')}
                          </Ctx.Item>
                        </>
                      )}
                      {running && (
                        <>
                          {features.window && (
                            <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'focus')}>
                              <HostIcon name="window"><AppWindow size={14} /></HostIcon> {tr('showWindow')}
                            </Ctx.Item>
                          )}
                          {features.fullscreen && (
                            <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'fullscreen')}>
                              <HostIcon name="fullscreen"><Maximize2 size={14} /></HostIcon> {tr('toggleFullscreen')}
                            </Ctx.Item>
                          )}
                          {features.screenshot && (
                            <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'screenshot')}>
                              <HostIcon name="screenshot"><Camera size={14} /></HostIcon> {tr('copyScreenshot')}
                            </Ctx.Item>
                          )}
                          {vmCanSuspend && (
                            <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'suspend')}>
                              <HostIcon name="suspend"><Pause size={14} /></HostIcon> {tr('suspend')}
                            </Ctx.Item>
                          )}
                          <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'stop')}>
                            <HostIcon name="stop"><Square size={14} /></HostIcon> {tr('stop')}
                          </Ctx.Item>
                          <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'restart')}>
                            <HostIcon name="restart"><RotateCw size={14} /></HostIcon> {tr('restart')}
                          </Ctx.Item>
                        </>
                      )}
                      {(running || transitioning) && (
                        <Ctx.Item className="menu-item rg-p-menu-item danger" disabled={busyAction === 'forceStop'} onSelect={() => onVMContextAction(key, 'forceStop')}>
                          <HostIcon name="force-stop"><Power size={14} /></HostIcon> {tr('forceStop')}
                        </Ctx.Item>
                      )}
                      <Ctx.Separator className="menu-sep" />
                      {features.macos && (
                        <>
                          <Ctx.Item className="menu-item rg-p-menu-item" disabled={suspended || transitioning} onSelect={() => onVMContextAction(key, 'settings')}>
                            <HostIcon name="settings"><Settings size={14} /></HostIcon> {tr('settingsEllipsis')}
                          </Ctx.Item>
                          <Ctx.Item className="menu-item rg-p-menu-item" onSelect={() => onVMContextAction(key, 'openSharedFolder')}>
                            <HostIcon name="folder"><FolderOpen size={14} /></HostIcon> {tr('openSharedFolder')}
                          </Ctx.Item>
                        </>
                      )}
                      {stopped && features.clone && (
                        <Ctx.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onVMContextAction(key, 'cloneVM')}>
                          <HostIcon name="clone"><CopyPlus size={14} /></HostIcon> {tr('cloneVM')}
                        </Ctx.Item>
                      )}
                      {features.macos && (
                        <Ctx.Item className="menu-item rg-p-menu-item" onSelect={() => onVMContextAction(key, 'openFolder')}>
                          <HostIcon name="folder"><FolderOpen size={14} /></HostIcon> {tr('openFolder')}
                        </Ctx.Item>
                      )}
                      <Ctx.Separator className="menu-sep" />
                      <Ctx.Item className="menu-item rg-p-menu-item danger" disabled={vmBusy || running || suspended || transitioning} onSelect={() => onVMContextAction(key, 'delete')}>
                        <HostIcon name="delete"><Trash size={14} /></HostIcon> {tr('delete')}
                      </Ctx.Item>
                    </Ctx.Content>
                  </Ctx.Portal>
                </Ctx.Root>
              )
            })}

            {creatingVMs.map((item) => navBtn(
              item.name,
              item.name,
              <span className="nav-vm-art"><VersionArt shape="tile" major={null} name={item.name} /></span>,
              {
                stateLabel: t(locale, 'state_creating'),
                kind: statusKind('creating'),
                cornerStatus: 'busy',
                badgeText: item.percent >= 0 ? `${Math.floor(item.percent)}%` : undefined,
                vm: { state: 'creating', driver: '', busy: true, family: 'macos' },
              },
            ))}

            {(vms.length > 0 || creatingVMs.length > 0) && (
              <Tip label={tr('newVM')} shortcut="Ctrl+N" side="right">
                <button type="button" className="nav-item nav-new-vm-ghost" onClick={onNew}>
                  <span className="nav-icon-slot" aria-hidden="true">
                    <HostIcon name="new-vm"><Plus size={15} aria-hidden="true" /></HostIcon>
                  </span>
                  <span className="nav-label">{tr('newVM')}</span>
                </button>
              </Tip>
            )}
          </div>

          <div className="nav-section-heading" aria-hidden="true">{tr('sidebarResources')}</div>
          <div className="nav-group rg-p-nav-group nav-resources" role="group" aria-label={tr('sidebarResources')}>
            {navBtn(INSTALLERS_ID, tr('sidebarInstallers'), <Disc size={16} aria-hidden="true" />, {
              stateLabel: downloading ? tr('installersDownloading') : '',
              kind: downloading ? 'busy' : null,
            })}
            {navBtn(PROXY_ID, tr('sidebarProxy'), <Globe size={16} aria-hidden="true" />)}
            {navBtn(PLUGINS_ID, tr('sidebarPlugins'), <HostIcon name="plugin"><Puzzle size={16} aria-hidden="true" /></HostIcon>, {
              stateLabel: safeMode ? tr('pluginSafeModeShort') : '',
              kind: safeMode ? 'warn' : null,
            })}
            {pluginViews.map((view) => navBtn(
              view.id,
              view.title,
              view.icon
                ? <span className="plugin-view-icon" aria-hidden="true" style={{ WebkitMaskImage: `url("${view.icon}")`, maskImage: `url("${view.icon}")` }} />
                : <Puzzle size={16} aria-hidden="true" />,
              { badgeText: view.badge },
            ))}
          </div>

          <div className="nav-spacer" aria-hidden="true" />

          <div className="nav-group rg-p-nav-group nav-system nav-footer-group" role="group" aria-label={tr('sidebarSystem')}>
            {navBtn(HOST_ID, tr('sidebarHost'), <Monitor size={16} aria-hidden="true" />, {
              active: isHostActive,
              stateLabel: hostReady ? '' : tr('hostNeedsAction'),
              countPill: hostAdviceCount > 0 ? hostAdviceCount : (!hostReady ? 1 : undefined),
            })}
            {navBtn(SETTINGS_ID, tr('sidebarSettings'), <HostIcon name="settings"><Settings size={16} aria-hidden="true" /></HostIcon>, {
              active: isPrefsActive,
              dot: updateDot,
            })}
          </div>
        </div>
        <div className="rg-slot-anchor" data-rg-slot="sidebar.footer" />
      </aside>
    </div>
  )
}
