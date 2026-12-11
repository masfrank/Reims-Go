import { AlertTriangle, Pencil, RefreshCw, Trash2 } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyNodeIssue, ManagedProxySource, ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import { PopupSelect } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'
import { LocalConfigImportSection } from './LocalConfigImportSection'
import { formatSubscriptionUsage } from './proxyRoute'
import { ProxySourceForm } from './ProxySourceForm'

interface Props {
  locale: Locale
  status: ManagedProxyStatus | null
  onUpdated: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const ProxySourcesTab: React.FC<Props> = ({
  locale,
  status,
  onUpdated,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const isZh = locale.toLowerCase().startsWith('zh')
  const coreAvailable = Boolean(status?.core_available)
  const sources = status?.sources ?? []

  const [refreshHostMap, setRefreshHostMap] = useState<Record<string, boolean>>({})
  const [busySourceId, setBusySourceId] = useState('')
  const [editingId, setEditingId] = useState('')
  const [editName, setEditName] = useState('')
  const [editURL, setEditURL] = useState('')
  const [editInterval, setEditInterval] = useState(24)
  const [pendingConfirm, setPendingConfirm] = useState<{ sourceId: string; token: string; message: string; hostDownload: boolean } | null>(null)
  const [expandedSkipped, setExpandedSkipped] = useState<Record<string, boolean>>({})

  const startEdit = (src: ManagedProxySource) => {
    setEditingId(src.id)
    setEditName(src.name)
    setEditURL('')
    setEditInterval(src.interval_hours)
  }

  const handleSaveEdit = async (src: ManagedProxySource) => {
    if (busySourceId) return
    setBusySourceId(src.id)
    try {
      const res = await api.EditManagedProxySource(src.id, editName.trim(), src.remote ? editURL.trim() : '', editInterval)
      setEditingId('')
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpEditSourceBtn'), e)
    } finally {
      setBusySourceId('')
    }
  }

  const handleRefresh = async (src: ManagedProxySource, confirmToken = '') => {
    if (busySourceId) return
    const useHost = confirmToken
      ? Boolean(pendingConfirm?.hostDownload)
      : (refreshHostMap[src.id] ?? !status?.running)
    setBusySourceId(src.id)
    try {
      const res = await api.RefreshManagedProxySource(src.id, useHost, '', confirmToken)
      if (res.needs_confirm && res.confirm_token) {
        setPendingConfirm({
          sourceId: src.id,
          token: res.confirm_token,
          message: res.message || '',
          hostDownload: useHost,
        })
        if (res.status) onUpdated(res.status)
        return
      }
      setPendingConfirm(null)
      onToast({ kind: 'ok', title: res.message || tr('mpRefreshBtn') })
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpRefreshBtn'), e)
    } finally {
      setBusySourceId('')
    }
  }

  const handleDelete = async (src: ManagedProxySource) => {
    if (busySourceId) return
    setBusySourceId(src.id)
    try {
      const res = await api.DeleteManagedProxySource(src.id)
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpDeleteSourceBtn'), e)
    } finally {
      setBusySourceId('')
    }
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
      <LocalConfigImportSection
        locale={locale}
        coreAvailable={coreAvailable}
        onImported={onUpdated}
        onToast={onToast}
        onError={onError}
      />

      <ProxySourceForm
        locale={locale}
        coreAvailable={coreAvailable}
        onImported={onUpdated}
        onToast={onToast}
        onError={onError}
      />

      <section className="mp-panel">
        {sources.length === 0 ? (
          <div className="mp-muted">{tr('mpSourcesEmpty')}</div>
        ) : (
          sources.map((src) => {
            const skipped: ManagedProxyNodeIssue[] = src.skipped ?? []
            const usageLine = formatSubscriptionUsage(src.usage, isZh)
            const hostDownload = refreshHostMap[src.id] ?? !status?.running
            const isEditing = editingId === src.id
            const showSkipped = Boolean(expandedSkipped[src.id])

            return (
              <div key={src.id} className="mp-source-card">
                <div className="mp-panel-head">
                  <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', minWidth: 0 }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                      <span className="mp-node-name">{src.name}</span>
                      <span className="mp-pill">{src.nodes.length}</span>
                      {src.remote && src.host && <span className="mp-pill">{src.host}</span>}
                      {usageLine && <span className="mp-pill is-accent">{usageLine}</span>}
                    </div>
                    {src.updated_at && (
                      <div className="mp-muted">{new Date(src.updated_at).toLocaleString()}</div>
                    )}
                  </div>

                  <div className="mp-toolbar">
                    {src.remote && (
                      <>
                        <label className="mp-check-row">
                          <input
                            type="checkbox"
                            checked={hostDownload}
                            onChange={(e) => setRefreshHostMap((prev) => ({ ...prev, [src.id]: e.target.checked }))}
                          />
                          <span>{tr(hostDownload ? 'mpRefreshViaHost' : 'mpRefreshViaProxy')}</span>
                        </label>
                        <Button
                          variant="secondary"
                          busy={busySourceId === src.id}
                          disabled={busySourceId !== ''}
                          icon={<RefreshCw size={13} />}
                          onClick={() => void handleRefresh(src)}
                        >
                          {tr('mpRefreshBtn')}
                        </Button>
                      </>
                    )}
                    <Button variant="ghost" icon={<Pencil size={13} />} onClick={() => startEdit(src)}>
                      {tr('mpEditSourceBtn')}
                    </Button>
                    <Button
                      variant="danger-outline"
                      busy={busySourceId === src.id}
                      disabled={busySourceId !== ''}
                      icon={<Trash2 size={13} />}
                      onClick={() => void handleDelete(src)}
                    >
                      {tr('mpDeleteSourceBtn')}
                    </Button>
                  </div>
                </div>

                {src.error && <div className="notice notice-error">{src.error}</div>}

                {pendingConfirm?.sourceId === src.id && (
                  <div className="notice notice-warn">
                    <div className="notice-main">
                      <AlertTriangle size={14} className="notice-icon" aria-hidden="true" />
                      <div className="notice-text" style={{ flex: 1 }}>
                        <span className="notice-title">{pendingConfirm.message}</span>
                      </div>
                      <Button variant="ghost" onClick={() => setPendingConfirm(null)}>
                        {tr('mpCancel')}
                      </Button>
                      <Button
                        variant="primary"
                        busy={busySourceId === src.id}
                        onClick={() => void handleRefresh(src, pendingConfirm.token)}
                      >
                        {tr('mpConfirmDropRouteBtn')}
                      </Button>
                    </div>
                  </div>
                )}

                {isEditing && (
                  <div className="mp-grid-2" style={{ paddingTop: '6px' }}>
                    <div className="mp-field">
                      <label className="mp-field-label">{tr('mpSourceName')}</label>
                      <input className="mp-input" value={editName} onChange={(e) => setEditName(e.target.value)} />
                    </div>
                    {src.remote && (
                      <>
                        <div className="mp-field">
                          <label className="mp-field-label">{tr('mpSourceURL')}</label>
                          <input className="mp-input" value={editURL} onChange={(e) => setEditURL(e.target.value)} placeholder="https://..." />
                        </div>
                        <div className="mp-field">
                          <label className="mp-field-label">{tr('mpSourceInterval')}</label>
                          <PopupSelect
                            wide
                            label={tr('mpSourceInterval')}
                            value={String(editInterval)}
                            onChange={(v) => setEditInterval(Number(v))}
                            options={[
                              { value: '0', label: tr('mpIntervalManual') },
                              { value: '1', label: tr('mpInterval1h') },
                              { value: '6', label: tr('mpInterval6h') },
                              { value: '24', label: tr('mpInterval24h') },
                              { value: '168', label: tr('mpInterval7d') },
                            ]}
                          />
                        </div>
                      </>
                    )}
                    <div className="mp-toolbar" style={{ alignItems: 'flex-end' }}>
                      <Button variant="ghost" onClick={() => setEditingId('')}>{tr('mpCancel')}</Button>
                      <Button variant="primary" busy={busySourceId === src.id} onClick={() => void handleSaveEdit(src)}>
                        {tr('mpSave')}
                      </Button>
                    </div>
                  </div>
                )}

                {skipped.length > 0 && (
                  <div>
                    <Button
                      variant="ghost"
                      onClick={() => setExpandedSkipped((prev) => ({ ...prev, [src.id]: !prev[src.id] }))}
                    >
                      {tr('mpSkippedList', { n: skipped.length })}
                    </Button>
                    {showSkipped && (
                      <div className="mp-muted" style={{ marginTop: '6px', display: 'flex', flexDirection: 'column', gap: '3px' }}>
                        {skipped.slice(0, 50).map((issue, idx) => (
                          <div key={idx}>
                            #{issue.index} {issue.name || issue.type || 'node'}: {issue.reason}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>
            )
          })
        )}
      </section>
    </div>
  )
}
