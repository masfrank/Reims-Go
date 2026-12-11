import { Copy, GitFork, RotateCcw, ShieldAlert, ShieldCheck, Trash2 } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, parseAppError, t } from '../../i18n'
import type { Locale, QuarantineBatch, QuarantineCategory, QuarantineView } from '../../types'
import { Button, IconButton } from '../../ui/controls'
import { Modal } from '../../ui/dialog'
import type { ToastInput } from '../../ui/toast'
import { api, events } from '../../wails'

interface Props {
  locale: Locale
  vmName: string
  running?: boolean
  disabled?: boolean
  onCopy: (text: string) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

const INSTALL_CMD = 'sh /Volumes/REIMSTOOLS/Install-Reims-Tools.command'

const BATCH_STATUS_KEYS: Record<string, I18nKey> = {
  pending: 'shieldQuarantineStatusPending',
  quarantined: 'shieldQuarantineStatusQuarantined',
  restoring: 'shieldQuarantineStatusRestoring',
  restored: 'shieldQuarantineStatusRestored',
  failed: 'shieldQuarantineStatusFailed',
}

function formatBytes(n: number): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

export const ShieldToolkitCard: React.FC<Props> = ({
  locale,
  vmName,
  running = false,
  disabled = false,
  onCopy,
  onToast,
  onError,
}) => {
  const tr = (key: I18nKey, vars?: Record<string, string | number>) => t(locale, key, vars)
  const [view, setView] = useState<QuarantineView | null>(null)
  const [selectedCats, setSelectedCats] = useState<string[]>(['claude_cli_cache', 'claude_desktop_cache'])
  const [busyAction, setBusyAction] = useState<'derive' | 'quarantine' | 'restore' | null>(null)
  const [loadError, setLoadError] = useState('')
  const [deriveOpen, setDeriveOpen] = useState(false)
  const [cloneName, setCloneName] = useState('')
  const [proxyPortText, setProxyPortText] = useState('0')
  const [confirmQuarantine, setConfirmQuarantine] = useState(false)
  const [pendingRestore, setPendingRestore] = useState<QuarantineBatch | null>(null)

  useEffect(() => {
    let live = true
    const pull = () => {
      api.GetVMQuarantineLedger(vmName)
        .then((next) => {
          if (live) {
            setView(next)
            setLoadError('')
          }
        })
        .catch((e) => {
          console.warn('[quarantine] GetVMQuarantineLedger failed:', e)
          if (live) setLoadError(parseAppError(e).summary)
        })
    }
    pull()
    const unsub = events.onQuarantineUpdated((payload) => {
      if (payload?.vm === vmName) pull()
    })
    return () => {
      live = false
      unsub()
    }
  }, [vmName])

  const categories: QuarantineCategory[] = view?.categories ?? []
  const batches: QuarantineBatch[] = view?.batches ?? []
  const needsUpgrade = Boolean(
    view?.guest_connected &&
    view.required_agent_version > 0 &&
    view.guest_agent_version < view.required_agent_version,
  )

  const toggleCategory = (id: string) => {
    setSelectedCats((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]))
  }

  const handleDerive = async () => {
    const trimmed = cloneName.trim()
    if (!trimmed || busyAction) return
    const parsedPort = Number.parseInt(proxyPortText.trim() || '0', 10)
    const proxyPort = Number.isFinite(parsedPort) && parsedPort >= 0 && parsedPort <= 65535 ? parsedPort : 0
    setBusyAction('derive')
    try {
      await api.DeriveAccountVM(vmName, trimmed, '', proxyPort)
      setDeriveOpen(false)
      onToast({ kind: 'ok', title: tr('shieldDeriveSuccess', { name: trimmed }) })
    } catch (e) {
      console.warn('[shield] DeriveAccountVM failed:', e)
      onError(tr('shieldDeriveTitle'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const handleConfirmQuarantine = async () => {
    if (selectedCats.length === 0 || busyAction) return
    setBusyAction('quarantine')
    try {
      const batch = await api.RunVMQuarantine(vmName, selectedCats, true)
      setConfirmQuarantine(false)
      const next = await api.GetVMQuarantineLedger(vmName)
      setView(next)
      if (batch.status === 'failed') {
        onError(tr('shieldQuarantineTitle'), new Error(batch.error || tr('shieldQuarantineStatusFailed')))
      } else if (batch.status === 'quarantined') {
        onToast({ kind: 'ok', title: tr('shieldQuarantineToastDone') })
      } else {
        onToast({ kind: 'warning', title: tr(BATCH_STATUS_KEYS[batch.status] ?? 'shieldQuarantineStatusPending') })
      }
    } catch (e) {
      console.warn('[quarantine] RunVMQuarantine failed:', e)
      onError(tr('shieldQuarantineTitle'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const handleConfirmRestore = async () => {
    if (!pendingRestore || busyAction) return
    const batchID = pendingRestore.batch_id
    setBusyAction('restore')
    try {
      const batch = await api.RestoreVMQuarantineBatch(vmName, batchID, true)
      setPendingRestore(null)
      const next = await api.GetVMQuarantineLedger(vmName)
      setView(next)
      if (batch.status === 'failed') {
        onError(tr('shieldQuarantineRestoreBtn'), new Error(batch.error || tr('shieldQuarantineStatusFailed')))
      } else if (batch.status === 'restored') {
        onToast({ kind: 'ok', title: tr('shieldQuarantineToastRestored') })
      } else {
        onToast({ kind: 'warning', title: tr(BATCH_STATUS_KEYS[batch.status] ?? 'shieldQuarantineStatusRestoring') })
      }
    } catch (e) {
      console.warn('[quarantine] RestoreVMQuarantineBatch failed:', e)
      onError(tr('shieldQuarantineRestoreBtn'), e)
    } finally {
      setBusyAction(null)
    }
  }

  return (
    <div className="insp-field-block has-sep">
      <div className="insp-row">
        <div className="insp-dns-head">
          <span className="insp-field-label">{tr('shieldToolkitTitle')}</span>
          <span className={view?.scrub_metadata_enabled ? 'conn-status is-ok' : 'conn-status'}>
            <span className="conn-status-dot" aria-hidden="true" />
            {tr(view?.scrub_metadata_enabled ? 'shieldMetadataScrubOn' : 'shieldMetadataScrubOff')}
          </span>
        </div>
        <div className="insp-commit-actions">
          <Button
            variant="ghost"
            disabled={disabled || running || busyAction !== null}
            icon={<GitFork size={12} />}
            onClick={() => {
              setCloneName(`${vmName}-acct2`)
              setProxyPortText('0')
              setDeriveOpen(true)
            }}
          >
            {tr('shieldDeriveBtn')}
          </Button>
          <Button
            variant="ghost"
            disabled={disabled || busyAction !== null || selectedCats.length === 0 || !view?.guest_connected || needsUpgrade}
            icon={<Trash2 size={12} />}
            onClick={() => setConfirmQuarantine(true)}
          >
            {tr('shieldQuarantineRunBtn')}
          </Button>
        </div>
      </div>

      <span className="insp-field-hint">{tr('shieldQuarantinePrivacyHint')}</span>

      {needsUpgrade && view && (
        <div className="notice notice-warn" role="status">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <div className="notice-text">
              <span className="notice-title">
                {tr('shieldQuarantineUpgradeHint', { version: view.required_agent_version })}
              </span>
              <div className="ssh-pill">
                <code title={INSTALL_CMD}>{INSTALL_CMD}</code>
                <IconButton small label={tr('copy')} icon={<Copy size={13} />} onClick={() => onCopy(INSTALL_CMD)} />
              </div>
            </div>
          </div>
        </div>
      )}

      {categories.length > 0 && (
        <div className="stack-1" style={{ marginTop: '4px' }}>
          {categories.map((cat) => (
            <label key={cat.id} className="hstack" style={{ gap: '8px', cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={selectedCats.includes(cat.id)}
                disabled={disabled || busyAction !== null}
                onChange={() => toggleCategory(cat.id)}
              />
              <span className="insp-field-hint">{tr(cat.title_key as I18nKey)}</span>
            </label>
          ))}
        </div>
      )}

      <div className="stack-1" style={{ marginTop: '6px' }}>
        <span className="insp-field-hint">{tr('shieldQuarantineTitle')}:</span>
        {batches.length === 0 ? (
          <span className="insp-field-hint">{tr('shieldQuarantineEmpty')}</span>
        ) : (
          batches.slice(0, 5).map((b) => {
            const stKey = BATCH_STATUS_KEYS[b.status] ?? 'shieldQuarantineStatusPending'
            const canRestore =
              b.status === 'quarantined' ||
              (b.status === 'failed' && Boolean(b.items?.some((it) => !it.restored && Boolean(it.quarantined_path))))
            return (
              <div key={b.batch_id} className="stack-1" style={{ gap: '2px' }}>
                <div className="insp-row" style={{ minHeight: '24px' }}>
                  <span className="insp-field-hint">
                    <code>{b.batch_id}</code> · {tr(stKey)} ({b.item_count} · {formatBytes(b.total_bytes)})
                  </span>
                  {canRestore && (
                    <Button
                      variant="ghost"
                      disabled={disabled || busyAction !== null || !view?.guest_connected || needsUpgrade}
                      icon={<RotateCcw size={12} />}
                      onClick={() => setPendingRestore(b)}
                    >
                      {tr('shieldQuarantineRestoreBtn')}
                    </Button>
                  )}
                </div>
                {b.error && <span className="insp-field-hint warn-text">{b.error}</span>}
                {b.items && b.items.length > 0 && (
                  <div className="insp-field-hint" style={{ opacity: 0.78, paddingLeft: '8px' }}>
                    {b.items.slice(0, 4).map((it) => `${it.rel_path} (${formatBytes(it.size_bytes)})`).join(', ')}
                    {b.items.length > 4 ? ` +${b.items.length - 4}` : ''}
                  </div>
                )}
              </div>
            )
          })
        )}
      </div>

      {loadError && (
        <div className="notice notice-error" role="alert">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <span className="notice-text">{loadError}</span>
          </div>
        </div>
      )}

      {deriveOpen && (
        <Modal
          title={tr('shieldDeriveTitle')}
          subtitle={tr('shieldDeriveSub')}
          closeLabel={tr('close')}
          dismissable={busyAction !== 'derive'}
          onClose={() => setDeriveOpen(false)}
        >
          <div className="dialog-body">
            <label className="field">
              <span className="field-label">{tr('shieldDeriveNameLabel')}</span>
              <input
                className="input rg-p-input"
                value={cloneName}
                disabled={busyAction === 'derive'}
                onChange={(e) => setCloneName(e.target.value)}
              />
            </label>
            <label className="field">
              <span className="field-label">{tr('shieldDerivePortLabel')}</span>
              <input
                className="input rg-p-input mono"
                type="number"
                min={0}
                max={65535}
                value={proxyPortText}
                disabled={busyAction === 'derive'}
                onChange={(e) => setProxyPortText(e.target.value)}
              />
            </label>
            <div className="srow-desc">{tr('shieldDerivePortHint')}</div>
          </div>
          <div className="dialog-foot">
            <span />
            <span className="hstack">
              <Button variant="ghost" disabled={busyAction === 'derive'} onClick={() => setDeriveOpen(false)}>
                {tr('cancel')}
              </Button>
              <Button
                variant="primary"
                busy={busyAction === 'derive'}
                disabled={!cloneName.trim() || busyAction !== null}
                onClick={() => void handleDerive()}
              >
                {tr('shieldDeriveConfirm')}
              </Button>
            </span>
          </div>
        </Modal>
      )}

      {confirmQuarantine && (
        <Modal
          title={tr('shieldQuarantineConfirmTitle')}
          subtitle={tr('shieldQuarantineConfirmDesc')}
          closeLabel={tr('close')}
          dismissable={busyAction !== 'quarantine'}
          onClose={() => setConfirmQuarantine(false)}
        >
          <div className="dialog-body">
            <div className="notice notice-warn">
              <ShieldCheck size={14} className="notice-icon" aria-hidden="true" />
              <span>{selectedCats.join(', ')}</span>
            </div>
          </div>
          <div className="dialog-foot">
            <span />
            <span className="hstack">
              <Button variant="ghost" disabled={busyAction === 'quarantine'} onClick={() => setConfirmQuarantine(false)}>
                {tr('cancel')}
              </Button>
              <Button variant="primary" busy={busyAction === 'quarantine'} onClick={() => void handleConfirmQuarantine()}>
                {tr('shieldQuarantineConfirmBtn')}
              </Button>
            </span>
          </div>
        </Modal>
      )}

      {pendingRestore && (
        <Modal
          title={tr('shieldQuarantineRestoreConfirmTitle', { batch: pendingRestore.batch_id })}
          subtitle={tr('shieldQuarantineRestoreConfirmDesc')}
          closeLabel={tr('close')}
          dismissable={busyAction !== 'restore'}
          onClose={() => setPendingRestore(null)}
        >
          <div className="dialog-foot">
            <span />
            <span className="hstack">
              <Button variant="ghost" disabled={busyAction === 'restore'} onClick={() => setPendingRestore(null)}>
                {tr('cancel')}
              </Button>
              <Button variant="primary" busy={busyAction === 'restore'} onClick={() => void handleConfirmRestore()}>
                {tr('shieldQuarantineRestoreBtn')}
              </Button>
            </span>
          </div>
        </Modal>
      )}
    </div>
  )
}
