import * as Menu from '@radix-ui/react-dropdown-menu'
import {
  AppWindow,
  FolderOpen,
  Pause,
  Play,
  Plus,
  Power,
  RotateCw,
  Settings,
  Square,
  Trash,
} from 'lucide-react'
import React, { useEffect, useState } from 'react'
import { I18nKey, t } from '../i18n'
import {
  defaultEndpointAction,
  type EndpointAction,
  guestFamilyOf,
  isMacOSDriver,
  primaryVMAccess,
  vmFeatures,
} from '../lib/endpoints'
import { formatMemory } from '../lib/format'
import { vmRefKey } from '../lib/vmRef'
import type { Locale, VMAction, VMBusyAction, VMListItem } from '../types'
import { Button } from '../ui/controls'
import { ActionMenu } from '../ui/menu'
import { HostIcon } from '../ui/themeVisuals'
import { api } from '../wails'
import { endpointIcon } from './vmPage/endpoints'
import { useVMThumbnail } from './vmPage/screen'

function overviewEndpointLabel(locale: Locale, kind: string, action?: EndpointAction): string {
  const tr = (k: I18nKey) => t(locale, k)
  switch (action) {
    case 'terminal': return tr('endpointOpenTerminal')
    case 'vscode': return tr('endpointOpenVSCode')
    case 'config': return tr('sshWriteConfig')
    case 'edit': return tr('endpointEditConnection')
    case 'shell': return tr('endpointOpenADBShell')
    case 'copy': return tr('endpointCopyADB')
    case 'open': return tr(kind === 'vmconnect' ? 'endpointOpenVMConnect' : 'endpointOpenRDP')
    default:
      switch (kind) {
        case 'ssh': return tr('endpointKindSSH')
        case 'wsl': return tr('endpointKindWSL')
        case 'rdp': return tr('endpointKindRDP')
        case 'vmconnect': return tr('endpointKindVMConnect')
        case 'adb': return tr('endpointKindADB')
        default: return tr('open')
      }
  }
}

interface CardProps {
  locale: Locale
  vm: VMListItem
  state: string
  displayName: string
  busyAction?: VMBusyAction
  canSuspend: boolean
  iconNode: React.ReactNode
  screenArt: React.ReactNode
  onOpen: () => void
  onPrimary: () => void
  onAction: (action: VMAction | 'settings') => void
}

const VMOverviewCard: React.FC<CardProps> = ({
  locale,
  vm,
  state,
  displayName,
  busyAction,
  canSuspend,
  iconNode,
  screenArt,
  onOpen,
  onPrimary,
  onAction,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const running = state === 'running'
  const stopped = state === 'stopped'
  const suspended = state === 'suspended'
  const transitioning = state === 'starting' || state === 'stopping' || state === 'suspending' || state === 'resuming'
  const vmBusy = !!busyAction
  const features = vmFeatures(vm)
  const thumb = useVMThumbnail(vm.driver_id ?? '', vm.name, running, features.screenshot)
  const family = guestFamilyOf(vm)
  const access = running ? primaryVMAccess(features, vm.endpoints) : undefined
  const promotedEndpoint = access?.kind === 'endpoint' ? access.endpoint : undefined

  const badgeTone = running ? 'badge-ok' : suspended ? 'badge-warn' : state === 'broken' ? 'badge-danger' : ''
  const [specs, setSpecs] = useState<{ cpus?: number; memory?: string } | null>(null)
  useEffect(() => {
    let live = true
    const req = isMacOSDriver(vm.driver_id)
      ? api.GetVMDetail(vm.name).then((d) => ({ cpus: d?.cpus, memory: d?.memory }))
      : api.GetVMInfo(vm.driver_id ?? '', vm.name).then((info) => ({ cpus: info?.cpus, memory: info?.memory }))
    req
      .then((res) => { if (live) setSpecs(res) })
      .catch((e) => console.warn('[overview] load VM specs failed:', vm.name, e))
    return () => { live = false }
  }, [vm.driver_id, vm.name])

  const specsParts: string[] = []
  if ((specs?.cpus ?? 0) > 0) specsParts.push(tr('cores', { n: specs?.cpus ?? 0 }))
  if (specs?.memory) specsParts.push(formatMemory(specs.memory, locale))

  const endpointLabel = promotedEndpoint
    ? overviewEndpointLabel(locale, promotedEndpoint.kind, defaultEndpointAction(promotedEndpoint.kind))
    : ''
  const ctaVariant = running ? 'primary' : 'soft'
  const ctaLabel = running
    ? (promotedEndpoint ? endpointLabel : access?.kind === 'window' ? tr('showWindow') : tr('open'))
    : suspended
      ? tr('resume')
      : transitioning
        ? tr(`state_${state}` as I18nKey)
        : tr('start')
  const ctaIcon = running
    ? (promotedEndpoint ? endpointIcon(promotedEndpoint.kind, 14) : <AppWindow size={14} aria-hidden="true" />)
    : <Play size={13} aria-hidden="true" />
  const ctaDisabled = vmBusy || transitioning || (suspended && !canSuspend)
  const onPrimaryClick = running && !access ? onOpen : onPrimary

  return (
    <article
      className={`vm-overview-card rg-p-card${running ? ' is-running' : suspended ? ' is-suspended' : ' is-stopped'}`}
      data-guest-family={family}
    >
      <button
        type="button"
        className={`vm-overview-thumb${running ? ' is-live' : ' is-dimmed'}`}
        onClick={onOpen}
        aria-label={displayName}
      >
        {thumb?.data_url ? (
          <img className="vm-overview-thumb-img" src={thumb.data_url} alt="" draggable={false} />
        ) : (
          <div className="vm-overview-thumb-art">{screenArt}</div>
        )}
      </button>

      <div className="vm-overview-meta">
        <button type="button" className="vm-overview-title-btn" onClick={onOpen}>
          <span className="vm-overview-icon">{iconNode}</span>
          <span className="vm-overview-name">{displayName}</span>
        </button>
        <span className={`badge rg-p-badge ${badgeTone}`}>{tr(`state_${state}` as I18nKey)}</span>
      </div>

      {specsParts.length > 0 && (
        <div className="vm-overview-specs">{specsParts.join(' · ')}</div>
      )}

      <div className="vm-overview-foot">
        <Button
          variant={ctaVariant}
          icon={ctaIcon}
          busy={vmBusy || transitioning}
          disabled={ctaDisabled}
          onClick={onPrimaryClick}
        >
          {ctaLabel}
        </Button>
        <ActionMenu locale={locale} label={tr('more')} small>
          {stopped && (
            <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onAction('start')}>
              <HostIcon name="start"><Play size={14} /></HostIcon> {tr('start')}
            </Menu.Item>
          )}
          {suspended && (
            <>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy || !canSuspend} onSelect={() => onAction('resume')}>
                <HostIcon name="resume"><Play size={14} /></HostIcon> {tr('resume')}
              </Menu.Item>
              <Menu.Item className="menu-item rg-p-menu-item danger" disabled={vmBusy} onSelect={() => onAction('discardSuspend')}>
                <Power size={14} /> {tr('discardSuspend')}
              </Menu.Item>
            </>
          )}
          {running && (
            <>
              {access?.kind === 'window' && (
                <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onAction('focus')}>
                  <HostIcon name="window"><AppWindow size={14} /></HostIcon> {tr('showWindow')}
                </Menu.Item>
              )}
              {promotedEndpoint && (
                <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={onPrimary}>
                  {endpointIcon(promotedEndpoint.kind, 14)} {endpointLabel}
                </Menu.Item>
              )}
              {canSuspend && (
                <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onAction('suspend')}>
                  <HostIcon name="suspend"><Pause size={14} /></HostIcon> {tr('suspend')}
                </Menu.Item>
              )}
              <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onAction('restart')}>
                <HostIcon name="restart"><RotateCw size={14} /></HostIcon> {tr('restart')}
              </Menu.Item>
              <Menu.Item className="menu-item rg-p-menu-item" disabled={vmBusy} onSelect={() => onAction('stop')}>
                <HostIcon name="stop"><Square size={14} /></HostIcon> {tr('stop')}
              </Menu.Item>
            </>
          )}
          {features.macos && (
            <>
              <Menu.Separator className="menu-sep" />
              {!suspended && !transitioning && (
                <Menu.Item className="menu-item rg-p-menu-item" onSelect={() => onAction('settings')}>
                  <HostIcon name="settings"><Settings size={14} /></HostIcon> {tr('settingsEllipsis')}
                </Menu.Item>
              )}
              <Menu.Item className="menu-item rg-p-menu-item" onSelect={() => onAction('openFolder')}>
                <HostIcon name="folder"><FolderOpen size={14} /></HostIcon> {tr('openFolder')}
              </Menu.Item>
            </>
          )}
          <Menu.Separator className="menu-sep" />
          <Menu.Item className="menu-item rg-p-menu-item danger" disabled={vmBusy || running || suspended || transitioning} onSelect={() => onAction('delete')}>
            <HostIcon name="delete"><Trash size={14} /></HostIcon> {tr('delete')}
          </Menu.Item>
        </ActionMenu>
      </div>
    </article>
  )
}

interface Props {
  locale: Locale
  vms: VMListItem[]
  transitions: Record<string, string>
  busyActions: Record<string, VMBusyAction>
  displayNames: Record<string, string>
  canSuspendVM: (vm: VMListItem) => boolean
  heroArt: React.ReactNode
  renderVMIcon: (vm: VMListItem, size: number) => React.ReactNode
  renderVMScreenArt: (vm: VMListItem) => React.ReactNode
  onSelectVM: (refKey: string) => void
  onPrimaryVM: (refKey: string) => void
  onVMAction: (refKey: string, action: VMAction | 'settings') => void
  onNewVM: () => void
  onOpenImages: () => void
}

export const VMOverviewPage: React.FC<Props> = ({
  locale,
  vms,
  transitions,
  busyActions,
  displayNames,
  canSuspendVM,
  heroArt,
  renderVMIcon,
  renderVMScreenArt,
  onSelectVM,
  onPrimaryVM,
  onVMAction,
  onNewVM,
  onOpenImages,
}) => {
  const tr = (k: I18nKey) => t(locale, k)

  if (vms.length === 0) {
    return (
      <div className="empty-onboarding-stage">
        <div className="empty-onboarding-hero">
          <div className="empty-onboarding-icon">{heroArt}</div>
          <div className="empty-onboarding-copy">
            <h1>{tr('emptyHeroTitle')}</h1>
            <p>{tr('emptyHeroSub')}</p>
          </div>
          <div className="empty-onboarding-actions">
            <Button variant="primary" icon={<Plus size={14} aria-hidden="true" />} onClick={onNewVM}>
              {tr('newVM')}
            </Button>
            <Button variant="secondary" onClick={onOpenImages}>
              {tr('emptyImportVM')}
            </Button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="overview-page">
      <header className="overview-head">
        <h1>{tr('overviewTitle')}</h1>
      </header>
      <div className="vm-overview-grid">
        {vms.map((vm) => {
          const key = vmRefKey(vm)
          const st = transitions[key] ?? vm.state
          const name = displayNames[key] || vm.name
          return (
            <VMOverviewCard
              key={key}
              locale={locale}
              vm={vm}
              state={st}
              displayName={name}
              busyAction={busyActions[key]}
              canSuspend={canSuspendVM(vm)}
              iconNode={renderVMIcon(vm, 24)}
              screenArt={renderVMScreenArt(vm)}
              onOpen={() => onSelectVM(key)}
              onPrimary={() => onPrimaryVM(key)}
              onAction={(action) => onVMAction(key, action)}
            />
          )
        })}
      </div>
    </div>
  )
}
