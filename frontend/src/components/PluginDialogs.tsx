import { AlertTriangle, CheckCircle2, ShieldAlert } from 'lucide-react'
import React from 'react'
import { I18nKey, locText, t } from '../i18n'
import type {
  CustomThemeScheme,
  Locale,
  PanelContribution,
  PluginInfo,
  ScanReport,
  ViewContribution,
} from '../types'
import { Button } from '../ui/controls'
import { ConfirmDialog, Modal } from '../ui/dialog'
import { PluginPanelFrame } from './PluginPanelFrame'
import { PluginApprovalBody } from './PluginParts'
import { ProxyPluginStatusBanner } from './proxy/ProxyPluginStatusBanner'
import { SchemaForm } from './SchemaForm'

interface Props {
  locale: Locale
  appearance: 'light' | 'dark'
  assetToken: string
  scanModal: { archivePath: string; report: ScanReport } | null
  scanBusy: boolean
  onCloseScan: () => void
  onConfirmScanInstall: () => void
  approveTarget: PluginInfo | null
  approveReport: ScanReport | null
  approveChecked: boolean
  onApproveChecked: (checked: boolean) => void
  onCloseApprove: () => void
  onConfirmApprove: () => void
  settingsTarget: PluginInfo | null
  settingsRuntimeWarning?: string
  hasAppSettings: (p: PluginInfo) => boolean
  settingsValues: Record<string, unknown>
  settingsPanels: PanelContribution[]
  onSaveSettings: (patch: Record<string, unknown>) => void
  onCloseSettings: () => void
  onOpenView?: (view: ViewContribution, vm?: string) => void
  onNavigate?: (target: { page?: string; vm?: string }) => void
  disableTarget: PluginInfo | null
  onCloseDisable: () => void
  onConfirmDisable: (target: PluginInfo) => void
  removeTarget: PluginInfo | null
  onCloseRemove: () => void
  onConfirmRemove: (target: PluginInfo) => void
  deleteSchemeTarget: CustomThemeScheme | null
  onCloseDeleteScheme: () => void
  onConfirmDeleteScheme: (target: CustomThemeScheme) => void
  schemeEditorOpen: boolean
  schemeName: string
  seedAccent: string
  seedSurface: string
  onSchemeName: (v: string) => void
  onSeedAccent: (v: string) => void
  onSeedSurface: (v: string) => void
  onCloseSchemeEditor: () => void
  onSaveScheme: () => void
}

export const PluginDialogs: React.FC<Props> = ({
  locale,
  appearance,
  assetToken,
  scanModal,
  scanBusy,
  onCloseScan,
  onConfirmScanInstall,
  approveTarget,
  approveReport,
  approveChecked,
  onApproveChecked,
  onCloseApprove,
  onConfirmApprove,
  settingsTarget,
  settingsRuntimeWarning,
  hasAppSettings,
  settingsValues,
  settingsPanels,
  onSaveSettings,
  onCloseSettings,
  onOpenView,
  onNavigate,
  disableTarget,
  onCloseDisable,
  onConfirmDisable,
  removeTarget,
  onCloseRemove,
  onConfirmRemove,
  deleteSchemeTarget,
  onCloseDeleteScheme,
  onConfirmDeleteScheme,
  schemeEditorOpen,
  schemeName,
  seedAccent,
  seedSurface,
  onSchemeName,
  onSeedAccent,
  onSeedSurface,
  onCloseSchemeEditor,
  onSaveScheme,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  const renderScanReportBody = (report: ScanReport) => {
    const hard = report.hard_findings ?? []
    const caps = report.capabilities ?? []
    const pending = report.pending_findings ?? []
    const execs = report.executables ?? []
    return (
      <div className="stack-3 plugin-scan-list">
        <div className={`notice ${report.hard_blocked ? 'notice-error' : report.needs_approval ? 'notice-warn' : 'notice-ok'}`}>
          <span className="notice-main">
            {report.hard_blocked
              ? <ShieldAlert size={15} className="notice-icon" aria-hidden="true" />
              : report.needs_approval
                ? <AlertTriangle size={15} className="notice-icon" aria-hidden="true" />
                : <CheckCircle2 size={15} className="notice-icon" aria-hidden="true" />}
            <span>{locText(report.headline, locale, report.hard_blocked ? 'Blocked' : 'Passed')}</span>
          </span>
        </div>

        {report.native_exec_notice && locText(report.native_exec_notice, locale, '') && (
          <div className="notice notice-warn">
            <span className="notice-main">
              <ShieldAlert size={15} className="notice-icon" aria-hidden="true" />
              <span>{locText(report.native_exec_notice, locale, '')}</span>
            </span>
          </div>
        )}

        {hard.length > 0 && (
          <div className="plugin-scan-section">
            <div className="plugin-scan-section-title is-danger">{tr('pluginScanHardSection')}</div>
            <div className="list">
              {hard.map((f, idx) => (
                <div className="row" key={`${f.check}-${idx}`}>
                  <div className="row-main">
                    <div className="row-title">
                      <span className="badge rg-p-badge badge-danger">{f.check}</span>
                      {f.target && <span className="mono">{f.target}</span>}
                    </div>
                    <div className="row-sub">{locText(f.localized, locale, f.message)}</div>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {caps.length > 0 && (
          <div className="plugin-scan-section">
            <div className="plugin-scan-section-title">{tr('pluginScanCapabilitiesSection')}</div>
            <div className="list">
              {caps.map((c) => (
                <div className="row" key={c.id}>
                  <div className="row-main">
                    <div className="row-title">
                      <span className={`badge rg-p-badge${c.level === 'high' ? ' badge-warn' : ''}`}>{c.level.toUpperCase()}</span>
                      <span>{locText(c.title, locale, c.id)}</span>
                      <span className="mono muted" style={{ fontSize: 'var(--fs-11)' }}>{c.id}</span>
                    </div>
                    <div className="row-sub">{locText(c.summary, locale, '')}</div>
                    {(c.examples?.length ?? 0) > 0 && (
                      <div className="plugin-scan-examples mono">
                        {c.examples!.map((ex, i) => <div key={i}>· {ex}</div>)}
                        {(c.extra_count ?? 0) > 0 && (
                          <div className="muted">· {tr('pluginScanMoreItems', { count: c.extra_count! })}</div>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {(pending.length > 0 || execs.length > 0) && (
          <div className="plugin-scan-section">
            <div className="plugin-scan-section-title">{tr('pluginScanAdvisoriesSection')}</div>
            <div className="list">
              {pending.map((f, idx) => (
                <div className="row" key={`pend-${f.check}-${idx}`}>
                  <div className="row-main">
                    <div className="row-title">
                      <span className="badge rg-p-badge">{f.check}</span>
                      {f.target && <span className="mono">{f.target}</span>}
                    </div>
                    <div className="row-sub">{locText(f.localized, locale, f.message)}</div>
                  </div>
                </div>
              ))}
              {execs.map((ex) => (
                <div className="row" key={ex.path}>
                  <div className="row-main">
                    <div className="row-title">
                      <span className={`badge rg-p-badge${ex.declared ? '' : ' badge-danger'}`}>{ex.declared ? 'EXE' : 'UNLISTED'}</span>
                      <span className="mono">{ex.path}</span>
                    </div>
                    <div className="row-sub mono selectable">SHA-256: {ex.sha256}</div>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    )
  }

  return (
    <>
      {scanModal && (
        <Modal
          title={tr('pluginScanArchiveTitle')}
          subtitle={scanModal.report.plugin_id ? `${locText(scanModal.report.name, locale, scanModal.report.plugin_id)} · v${scanModal.report.version || '—'}` : scanModal.archivePath}
          closeLabel={tr('close')}
          onClose={() => { if (!scanBusy) onCloseScan() }}
        >
          <div className="dialog-body">{renderScanReportBody(scanModal.report)}</div>
          <div className="dialog-foot">
            <span className="muted mono" style={{ fontSize: 'var(--fs-11)' }}>
              {scanModal.report.tier ? `${scanModal.report.tier} · ${scanModal.report.trust || 'community'}` : ''}
            </span>
            <span className="hstack">
              <Button variant="ghost" disabled={scanBusy} onClick={onCloseScan}>{tr('cancel')}</Button>
              <Button variant="primary" disabled={scanBusy || scanModal.report.hard_blocked} onClick={onConfirmScanInstall}>
                {scanModal.report.hard_blocked ? tr('pluginScanBlockedBtn') : tr('pluginScanInstallConfirm')}
              </Button>
            </span>
          </div>
        </Modal>
      )}

      {approveTarget && (
        <Modal
          title={tr('pluginApproveTitle')}
          subtitle={locText(approveTarget.name, locale, approveTarget.id)}
          closeLabel={tr('close')}
          onClose={onCloseApprove}
        >
          <div className="dialog-body">
            <PluginApprovalBody locale={locale} plugin={approveTarget} report={approveReport} />
            <label className="choice">
              <input type="checkbox" checked={approveChecked} onChange={(e) => onApproveChecked(e.target.checked)} />
              <span>{tr('pluginApproveCheckbox')}</span>
            </label>
          </div>
          <div className="dialog-foot">
            <span />
            <span className="hstack">
              <Button variant="ghost" onClick={onCloseApprove}>{tr('cancel')}</Button>
              <Button variant="primary" disabled={!approveChecked} onClick={onConfirmApprove}>
                {tr('pluginApproveConfirm')}
              </Button>
            </span>
          </div>
        </Modal>
      )}

      {settingsTarget && (
        <Modal
          title={locText(settingsTarget.name, locale, settingsTarget.id)}
          subtitle={tr('pluginGlobalSettings')}
          closeLabel={tr('close')}
          onClose={onCloseSettings}
        >
          <div className="dialog-body">
            {settingsTarget.id === 'builtin.network.proxy' && (
              <ProxyPluginStatusBanner
                locale={locale}
                onOpenProxy={onNavigate ? () => { onCloseSettings(); onNavigate({ page: 'proxy' }) } : undefined}
              />
            )}
            {settingsRuntimeWarning && (
              <div className="notice notice-warn">
                <AlertTriangle size={15} className="notice-icon" aria-hidden="true" />
                <span>{settingsRuntimeWarning}</span>
              </div>
            )}
            {hasAppSettings(settingsTarget) && (
              <SchemaForm
                locale={locale}
                schema={settingsTarget.settings!}
                values={settingsValues}
                scopeFilter="app"
                onChange={(_, patch) => onSaveSettings(patch)}
              />
            )}
            {settingsPanels.map((panel) => (
              <PluginPanelFrame
                key={panel.id}
                locale={locale}
                panel={panel}
                assetToken={assetToken}
                appearance={appearance}
                onOpenView={onOpenView && ((view, vm) => { onCloseSettings(); onOpenView(view, vm) })}
                onNavigate={onNavigate && ((target) => { onCloseSettings(); onNavigate(target) })}
              />
            ))}
          </div>
          <div className="dialog-foot">
            <span />
            <Button variant="primary" onClick={onCloseSettings}>{tr('pluginDone')}</Button>
          </div>
        </Modal>
      )}

      {disableTarget && (
        <ConfirmDialog
          title={tr('pluginDisableInUseTitle')}
          description={tr('pluginDisableInUseBody')}
          cancelLabel={tr('cancel')}
          confirmLabel={tr('pluginDisable')}
          onCancel={onCloseDisable}
          onConfirm={() => onConfirmDisable(disableTarget)}
        >
          <div className="row-sub">{locText(disableTarget.name, locale, disableTarget.id)}</div>
        </ConfirmDialog>
      )}

      {removeTarget && (
        <ConfirmDialog
          title={tr('pluginRemove')}
          description={locText(removeTarget.name, locale, removeTarget.id)}
          cancelLabel={tr('cancel')}
          confirmLabel={tr('pluginRemove')}
          onCancel={onCloseRemove}
          onConfirm={() => onConfirmRemove(removeTarget)}
        >
          <div className="row-sub mono">{removeTarget.id}@{removeTarget.version}</div>
        </ConfirmDialog>
      )}

      {deleteSchemeTarget && (
        <ConfirmDialog
          title={tr('pluginDeleteScheme')}
          description={deleteSchemeTarget.name}
          cancelLabel={tr('cancel')}
          confirmLabel={tr('pluginDeleteScheme')}
          onCancel={onCloseDeleteScheme}
          onConfirm={() => onConfirmDeleteScheme(deleteSchemeTarget)}
        />
      )}

      {schemeEditorOpen && (
        <Modal
          title={tr('pluginSchemeModalTitle')}
          closeLabel={tr('close')}
          onClose={onCloseSchemeEditor}
        >
          <div className="dialog-body">
            <label className="field">
              <span className="field-label">{tr('pluginSchemeName')}</span>
              <input className="input rg-p-input" value={schemeName} onChange={(e) => onSchemeName(e.target.value)} placeholder={tr('pluginSchemePlaceholder')} />
            </label>
            <label className="hstack">
              <span className="field-label">{tr('pluginAccentSeed')}</span>
              <input type="color" value={seedAccent} onChange={(e) => onSeedAccent(e.target.value)} />
              <span className="mono">{seedAccent}</span>
            </label>
            <label className="field">
              <span className="field-label">{tr('pluginSurfaceSeed')}</span>
              <input className="input rg-p-input mono" value={seedSurface} onChange={(e) => onSeedSurface(e.target.value)} placeholder="#1d1e23" />
            </label>
          </div>
          <div className="dialog-foot">
            <span />
            <span className="hstack">
              <Button variant="ghost" onClick={onCloseSchemeEditor}>{tr('cancel')}</Button>
              <Button variant="primary" disabled={!schemeName.trim()} onClick={onSaveScheme}>{tr('save')}</Button>
            </span>
          </div>
        </Modal>
      )}
    </>
  )
}
