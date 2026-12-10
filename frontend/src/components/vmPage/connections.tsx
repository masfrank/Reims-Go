import { Copy, Disc, FolderOpen, Keyboard, Upload } from 'lucide-react'
import React, { useId } from 'react'
import { I18nKey, t } from '../../i18n'
import { Locale, PendingChange, VMAction, VMBusyAction, VMDetail, VMStats } from '../../types'
import { Button, IconButton, Tip } from '../../ui/controls'
import { SSHRow, useSSHAccess } from './ssh'

const GUEST_TOOLS_INSTALL_CMD = 'sh /Volumes/REIMSTOOLS/Install-Reims-Tools.command'

interface Props {
  locale: Locale
  vmKey: string
  state: string
  detail: VMDetail
  stats: VMStats | null
  pending: PendingChange[]
  currentAgentVersion: number
  /** macOS is still being installed, so it has no Guest Tools yet. */
  installing: boolean
  guestToolsLocked: boolean
  ssh: ReturnType<typeof useSSHAccess>
  busyAction?: VMBusyAction
  onAction: (action: VMAction) => void
  onCopy: (text: string) => void
  onTypeText: (text: string) => void
  onDeliverFile: () => void
}

/** How Windows and a macOS VM reach each other: SSH, Guest Tools, and shared files. */
export const ConnectionSection: React.FC<Props> = ({
  locale, vmKey, state, detail, stats, pending, currentAgentVersion, installing, guestToolsLocked, ssh,
  busyAction, onAction, onCopy, onTypeText, onDeliverFile,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const busy = busyAction !== undefined
  const running = state === 'running'
  const suspended = state === 'suspended'
  const guestToolsHintId = useId()
  const tools = !installing
  if (!tools && detail.ssh_port <= 0) return null
  const gtConnected = stats?.guest_tools_connected ?? detail.guest_tools_connected ?? false
  const gtDropAccessDenied = stats?.guest_tools_drop_access_denied ?? detail.guest_tools_drop_access_denied ?? false
  const gtMountMode = stats?.guest_tools_mount_mode || detail.guest_tools_mount_mode || ''
  const gtAgentVersion = stats?.guest_tools_agent_version ?? detail.guest_tools_agent_version ?? 0
  const needsUpgrade = gtConnected && gtAgentVersion > 0 && gtAgentVersion < currentAgentVersion
  const gtAttachPending = running && pending.some((p) => p.field === 'guest_tools' && p.to === 'attached')
  // Plugin switched off: show the state and hide controls that would only fail.
  const gtOff = !!detail.guest_tools_disabled
  const gtAttached = detail.guest_tools_attached
  const showToolsAction = !gtOff && (gtAttached || !gtConnected || needsUpgrade)
  const toolsAction = gtAttached ? 'detachGuestTools' : 'attachGuestTools'
  const toolsActionLabel = gtAttached ? 'detachGuestTools' : needsUpgrade ? 'gtUpdate' : 'gtInstall'

  // One status word per state; how files are shared goes in the tooltip.
  let gtTone: 'ok' | 'warn' | 'idle' = 'idle'
  let gtStatus: string
  let gtTip: string
  if (gtOff) {
    gtStatus = tr('gtStatusOff'); gtTip = tr('gtStatusOffTip')
  } else if (needsUpgrade) {
    gtTone = 'warn'; gtStatus = tr('gtStatusUpgrade'); gtTip = tr('guestToolsUpgradeHint')
  } else if (gtConnected) {
    gtTone = 'ok'; gtStatus = tr('gtStatusConnected')
    gtTip = gtMountMode === 'webdav' ? tr('guestToolsModeWebDAV') : gtMountMode === 'sync' ? tr('guestToolsModeSync') : tr('gtStatusConnected')
  } else if (detail.guest_tools_configured) {
    gtStatus = running ? tr('gtStatusWaiting') : tr('gtStatusEnabled')
    gtTip = tr('gtStatusWaitingTip')
  } else {
    gtStatus = tr('gtStatusNone'); gtTip = tr('gtNotInstalledDesc')
  }
  const showInstallCmd = !gtOff && detail.guest_tools_attached && !gtAttachPending && (!gtConnected || needsUpgrade)

  return (
    <section className="vm-stage-conn" aria-label={tr('connGroup')}>
      <div className="conn-list">
        {detail.ssh_port > 0 && <SSHRow locale={locale} vmKey={vmKey} port={detail.ssh_port} state={ssh} onCopy={onCopy} />}
        {tools && (
          <div className="conn-row">
            <div className="conn-main">
              <span className="conn-title">{tr('guestToolsTitle')}</span>
              <Tip label={gtTip}>
                <span className={`conn-status is-${gtTone}`} tabIndex={0}>
                  <span className="conn-status-dot" aria-hidden="true" />
                  {gtStatus}
                </span>
              </Tip>
            </div>
            {suspended && showToolsAction && (
              <span id={guestToolsHintId} className="hint">{tr('suspendedGuestToolsHint')}</span>
            )}
            <div className="conn-ctrl">
              {showToolsAction && (
                <Button
                  variant={gtAttached || detail.guest_tools_configured || guestToolsLocked ? 'secondary' : 'primary'}
                  icon={gtAttached ? undefined : <Disc size={13} aria-hidden="true" />}
                  busy={busyAction === toolsAction}
                  disabled={busy || guestToolsLocked}
                  aria-describedby={suspended ? guestToolsHintId : undefined}
                  onClick={() => onAction(toolsAction)}
                >
                  {tr(toolsActionLabel)}
                </Button>
              )}
            </div>
          </div>
        )}
        {tools && gtConnected && !gtOff && gtDropAccessDenied && (
          <div className="conn-row conn-sub conn-drop-access">
            <span className="conn-status is-idle">
              <span className="conn-status-dot" aria-hidden="true" />
              {tr('gtDropAccessLimited')}
            </span>
            <span className="conn-meta">{tr('gtDropAccessHint')}</span>
          </div>
        )}
        {tools && showInstallCmd && (
          <div className="conn-row conn-sub">
            <div className="conn-main">
              <span className="conn-meta">{tr('gtInstallSub')}</span>
            </div>
            <div className="conn-ctrl conn-ctrl-grow">
              <div className="ssh-pill">
                <code title={GUEST_TOOLS_INSTALL_CMD}>{GUEST_TOOLS_INSTALL_CMD}</code>
                <IconButton small label={tr('copy')} icon={<Copy size={13} />} onClick={() => onCopy(GUEST_TOOLS_INSTALL_CMD)} />
                {running && (
                  <IconButton small label={tr('typeIntoVM')} icon={<Keyboard size={13} />} busy={busyAction === 'type'} disabled={busy} onClick={() => onTypeText(GUEST_TOOLS_INSTALL_CMD)} />
                )}
              </div>
            </div>
          </div>
        )}
        {tools && !gtOff && (
          <div className="conn-row">
            <div className="conn-main">
              <span className="conn-title">{tr('sharedFolder')}</span>
              <span className="conn-meta mono" title="~/Desktop/ReimsShare">~/Desktop/ReimsShare</span>
            </div>
            <div className="conn-ctrl">
              <Button icon={<Upload size={13} aria-hidden="true" />} disabled={busy} onClick={onDeliverFile}>{tr('deliverFileShort')}</Button>
              <Button icon={<FolderOpen size={13} aria-hidden="true" />} disabled={busy} onClick={() => onAction('openSharedFolder')}>{tr('openShort')}</Button>
            </div>
          </div>
        )}
      </div>
    </section>
  )
}
