import { CircleAlert } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/settings.gen'
import { I18nKey, t } from '../../i18n'
import { buildHypervisorSettingsView, hasHypervisorBlockingWork } from '../../lib/hypervisor'
import type { AppState, HostReport, Locale, Task } from '../../types'
import { Button, Tip } from '../../ui/controls'
import { Modal } from '../../ui/dialog'
import { Switch } from '../../ui/settings'
import { api } from '../../wails'

interface ConfirmModalProps {
  locale: Locale
  host: Pick<HostReport, 'hvci_enabled' | 'vbs_running'>
  enable: boolean
  busy: boolean
  blockingWork?: boolean
  onClose: () => void
  onConfirm: () => void
}

export const HypervisorConfirmModal: React.FC<ConfirmModalProps> = ({
  locale,
  host,
  enable,
  busy,
  blockingWork = false,
  onClose,
  onConfirm,
}) => {
  const tr = (k: I18nKey) => t(locale, k)
  const blocked = !enable && blockingWork
  return (
    <Modal
      className="md"
      title={tr(enable ? 'hypervisorConfirmOnTitle' : 'hypervisorConfirmOffTitle')}
      closeLabel={tr('close')}
      tone={enable ? 'neutral' : 'warn'}
      dismissable={!busy}
      onClose={onClose}
    >
      <div className="dialog-body dialog-prose">
        {enable ? (
          <>
            <p>{tr('hypervisorConfirmOnBody')}</p>
            {(host.hvci_enabled || host.vbs_running) && (
              <p className="warn-text">{tr('hypervisorHVCINotice')}</p>
            )}
          </>
        ) : (
          <>
            <p>{tr('hypervisorConfirmOffBody')}</p>
            {(host.hvci_enabled || host.vbs_running) && (
              <p className="warn-text">{tr('hypervisorHVCINotice')}</p>
            )}
            <p>{tr('hypervisorConfirmOffBitLocker')}</p>
          </>
        )}
        {blocked && <p className="warn-text">{tr('hypervisorStopVMsFirst')}</p>}
      </div>
      <div className="dialog-foot">
        <span />
        <span className="hstack">
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {tr('cancel')}
          </Button>
          <Button variant="primary" busy={busy} disabled={blocked} onClick={onConfirm}>
            {tr(enable ? 'hypervisorConfirmEnableBtn' : 'hypervisorConfirmDisableBtn')}
          </Button>
        </span>
      </div>
    </Modal>
  )
}

interface SectionProps {
  state: AppState
  locale: Locale
  tasks?: Task[]
  onOpenHost?: () => void
  onRefresh: () => void
  onToast?: (title: string) => void
  onError: (title: string, e: unknown) => void
}

export const HypervisorSettingsSection: React.FC<SectionProps> = ({
  state,
  locale,
  tasks,
  onOpenHost,
  onRefresh,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey) => t(locale, k)
  const { host, config } = state
  const [hypervisorBusy, setHypervisorBusy] = useState(false)
  const [confirmHypervisor, setConfirmHypervisor] = useState<{ enable: boolean; isUndo: boolean } | null>(null)

  const blockingWork = hasHypervisorBlockingWork(state.vms, state.transitions, tasks)
  const hvView = buildHypervisorSettingsView(locale, host, config, blockingWork)

  const toggleGate = async (checked: boolean) => {
    try {
      await api.SetEnableHypervisorSwitch(checked)
      onRefresh()
    } catch (e) {
      onError(tr('failGeneric'), e)
    }
  }

  const openCoreIsolation = async () => {
    try {
      await api.OpenWindowsCoreIsolation()
    } catch (e) {
      onError(tr('failGeneric'), e)
    }
  }

  const runSetHypervisorBoot = async (target: { enable: boolean; isUndo: boolean }) => {
    setConfirmHypervisor(null)
    setHypervisorBusy(true)
    try {
      const changed = await api.SetHypervisorBoot(target.enable)
      if (!changed) return
      onToast?.(tr(
        target.isUndo
          ? 'toastHypervisorUndone'
          : target.enable
            ? 'toastHypervisorPendingOn'
            : 'toastHypervisorPendingOff',
      ))
      onRefresh()
    } catch (e) {
      onError(tr('failGeneric'), e)
    } finally {
      setHypervisorBusy(false)
    }
  }

  return (
    <section className="section">
      <div className="section-title">
        <span>{tr('settingsVirtualization')}</span>
        {onOpenHost && (
          <Button variant="ghost" onClick={onOpenHost}>{tr('hostHealthTitle')}</Button>
        )}
      </div>
      <div className="list">
        <div className="row">
          <div className="row-main">
            <div className="row-title">{tr('hypervisorSwitchGateTitle')}</div>
            <div className="row-sub">
              {hvView.supported ? tr('hypervisorSwitchGateSub') : tr('whpxUnsupported')}
            </div>
          </div>
          <div className="row-right">
            <Switch
              label={tr('hypervisorSwitchGateTitle')}
              disabled={!hvView.supported || hypervisorBusy}
              checked={hvView.gateEnabled}
              onChange={(checked) => void toggleGate(checked)}
            />
          </div>
        </div>
        {hvView.expanded && (
          <div className="row row-stack">
            <div className="row-head">
              <div className="row-main">
                <div className="row-title">
                  {tr('hypervisorBootRowTitle')}
                  <span className={`badge rg-p-badge ${hvView.badgeClass}`}>{hvView.badgeLabel}</span>
                </div>
                <div className="row-sub">{hvView.subLabel}</div>
              </div>
              <div className="row-right">
                <Tip label={tr('hypervisorStopVMsFirst')} disabled={!hvView.disableBlockedByVMs}>
                  <span className="tip-anchor" tabIndex={hvView.disableBlockedByVMs ? 0 : undefined}>
                    <Button
                      variant={hvView.actionVariant}
                      busy={hypervisorBusy}
                      disabled={hypervisorBusy || hvView.disableBlockedByVMs}
                      onClick={() => setConfirmHypervisor({ enable: hvView.targetEnable, isUndo: hvView.isUndo })}
                    >
                      {hvView.actionLabel}
                    </Button>
                  </span>
                </Tip>
              </div>
            </div>
            {hvView.showHVCINotice && (
              <div className="host-dns-extra">
                <div className="hypervisor-hvci-notice warn-text">
                  <CircleAlert size={13} aria-hidden="true" />
                  <span>
                    {tr('hypervisorHVCINotice')}{' '}
                    <button type="button" className="link-btn" onClick={() => void openCoreIsolation()}>
                      {tr('hypervisorOpenCoreIsolation')}
                    </button>
                  </span>
                </div>
              </div>
            )}
          </div>
        )}
      </div>
      {confirmHypervisor && (
        <HypervisorConfirmModal
          locale={locale}
          host={host}
          enable={confirmHypervisor.enable}
          busy={hypervisorBusy}
          blockingWork={blockingWork}
          onClose={() => setConfirmHypervisor(null)}
          onConfirm={() => void runSetHypervisorBoot(confirmHypervisor)}
        />
      )}
    </section>
  )
}
