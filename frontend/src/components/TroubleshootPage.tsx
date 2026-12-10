import { Archive, FileSearch, FolderOpen } from 'lucide-react'
import React, { useState } from 'react'
import '../i18n/domains/settings.gen'
import { I18nKey, t } from '../i18n'
import { isAppleSilicon } from '../lib/guestDrivers'
import type { AppState, Locale } from '../types'
import { Button } from '../ui/controls'
import { ConfirmDialog } from '../ui/dialog'
import { Switch } from '../ui/settings'
import { api } from '../wails'

interface Props {
  state: AppState
  locale: Locale
  exportingDiagnostics: boolean
  onExportDiagnostics: () => void
  onOpenLogs: () => void
  onOpenOverview?: () => void
  onRefresh: () => Promise<void>
  onError: (title: string, e: unknown) => void
}

export const TroubleshootPage: React.FC<Props> = ({
  state,
  locale,
  exportingDiagnostics,
  onExportDiagnostics,
  onOpenLogs,
  onRefresh,
  onError,
}) => {
  const tr = (k: I18nKey) => t(locale, k)
  const [savingASLR, setSavingASLR] = useState(false)
  const [quitting, setQuitting] = useState(false)
  const [confirmForceQuit, setConfirmForceQuit] = useState(false)
  const nativeHost = isAppleSilicon(state.host)
  const dataRoot = state.config.data_root || state.host.data_root || ''

  const openDataRoot = () => {
    if (!dataRoot) return
    api.OpenDataRootFolder().catch((e) => onError(tr('failOpenFolder'), e))
  }

  const toggleASLR = async (enabled: boolean) => {
    setSavingASLR(true)
    try {
      await api.SetQEMUASLR(enabled)
      await onRefresh()
    } catch (e) {
      onError(tr('failGeneric'), e)
    } finally {
      setSavingASLR(false)
    }
  }

  const forceQuit = async () => {
    setConfirmForceQuit(false)
    setQuitting(true)
    try {
      await api.ForceQuitApp()
    } catch (e) {
      setQuitting(false)
      onError(tr('quitFailed'), e)
    }
  }

  return (
    <div className="page troubleshoot-page">
      <header className="troubleshoot-head">
        <h1>{tr('troubleshootTitle')}</h1>
        <span className="troubleshoot-sub">{tr('troubleshootSub')}</span>
      </header>

      <section className="section">
        <div className="section-title">{tr('troubleshootOnceSection')}</div>
        <div className="troubleshoot-grid">
          <div className="troubleshoot-card">
            <span className="tile-badge is-indigo" aria-hidden="true"><Archive size={16} /></span>
            <div className="troubleshoot-card-copy">
              <div className="troubleshoot-card-title">{tr('troubleshootExportTitle')}</div>
              <div className="troubleshoot-card-desc">{tr('troubleshootExportDesc')}</div>
            </div>
            <Button variant="secondary" busy={exportingDiagnostics} onClick={onExportDiagnostics}>
              {tr('troubleshootExportAction')}
            </Button>
          </div>

          <div className="troubleshoot-card">
            <span className="tile-badge is-sky" aria-hidden="true"><FileSearch size={16} /></span>
            <div className="troubleshoot-card-copy">
              <div className="troubleshoot-card-title">{tr('troubleshootLogsTitle')}</div>
              <div className="troubleshoot-card-desc">{tr('troubleshootLogsDesc')}</div>
            </div>
            <Button variant="secondary" onClick={onOpenLogs}>{tr('troubleshootVerboseLogAction')}</Button>
          </div>

          <div className="troubleshoot-card">
            <span className="tile-badge is-amber" aria-hidden="true"><FolderOpen size={16} /></span>
            <div className="troubleshoot-card-copy">
              <div className="troubleshoot-card-title">{tr('troubleshootDataDirTitle')}</div>
              <div className="troubleshoot-card-desc mono path-text" title={dataRoot}>{dataRoot || '—'}</div>
            </div>
            <Button variant="secondary" disabled={!dataRoot} onClick={openDataRoot}>
              {tr('troubleshootDataDirAction')}
            </Button>
          </div>
        </div>
      </section>

      {!nativeHost && (
        <section className="section">
          <div className="section-title">{tr('troubleshootCompatSection')}</div>
          <div className="list">
            <div className="row">
              <div className="row-main">
                <div className="row-title">{tr('troubleshootAslrTitle')}</div>
                <div className="row-sub">{tr('troubleshootAslrDesc')}</div>
              </div>
              <div className="row-right">
                <Switch
                  label={tr('troubleshootAslrTitle')}
                  checked={!!state.config.qemu_aslr}
                  disabled={savingASLR}
                  onChange={(v) => void toggleASLR(v)}
                />
              </div>
            </div>
          </div>
        </section>
      )}

      <div className="troubleshoot-danger-card">
        <div className="row-main">
          <div className="row-title">{tr('troubleshootForceQuitTitle')}</div>
          <div className="row-sub">{tr('troubleshootForceQuitDesc')}</div>
        </div>
        <Button variant="danger-outline" busy={quitting} onClick={() => setConfirmForceQuit(true)}>
          {tr('troubleshootForceQuitBtn')}
        </Button>
      </div>

      {confirmForceQuit && (
        <ConfirmDialog
          tone="danger"
          title={tr('troubleshootForceQuitTitle')}
          description={tr('troubleshootForceQuitDesc')}
          cancelLabel={tr('cancel')}
          confirmLabel={tr('troubleshootForceQuitBtn')}
          onCancel={() => setConfirmForceQuit(false)}
          onConfirm={() => void forceQuit()}
        />
      )}
    </div>
  )
}
