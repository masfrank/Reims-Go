import { AlertTriangle, Gauge, Globe, Pencil, RefreshCw } from 'lucide-react'
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, parseAppError, t } from '../../i18n'
import type {
  ManagedProxyDelayResult,
  ManagedProxyExitResult,
  ManagedProxyNode,
  ManagedProxyRouteHop,
  ManagedProxyStatus,
} from '../../lib/managedProxyTypes'
import type { Locale, Task, VMListItem } from '../../types'
import { Button } from '../../ui/controls'
import type { ToastInput } from '../../ui/toast'
import { api, events } from '../../wails'
import { ProxyCoreBanner } from './ProxyCoreBanner'
import { ProxyDiagnosticsTab } from './ProxyDiagnosticsTab'
import { ProxyRouteBuilder } from './ProxyRouteBuilder'
import { ProxySourcesTab } from './ProxySourcesTab'
import { ProxyVMsTab } from './ProxyVMsTab'
import { flattenNodes, groupNodesByRegion } from './proxyRegion'
import { hopsEqual, nodeHop, serializeRouteHops } from './proxyRoute'

interface Props {
  locale: Locale
  vms: VMListItem[]
  displayNames: Record<string, string>
  tasks: Task[]
  onOpenSettings: () => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

type ProxyTab = 'nodes' | 'sources' | 'vms' | 'diag'

function savedHopsFromStatus(status: ManagedProxyStatus | null): ManagedProxyRouteHop[] {
  if (!status) return []
  if (status.route_hops?.length) {
    return status.route_hops.map((h) => (h.relay ? { relay: h.relay } : nodeHop(h.node_id ?? '', Boolean(h.direct))))
  }
  if (status.chain?.length) {
    return status.chain.map((id) => nodeHop(id))
  }
  if (status.selected) {
    return [nodeHop(status.selected, true)]
  }
  return []
}

export const ProxyPage: React.FC<Props> = ({
  locale,
  vms,
  displayNames,
  tasks,
  onOpenSettings,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [tab, setTab] = useState<ProxyTab>('nodes')
  const [status, setStatus] = useState<ManagedProxyStatus | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [draftHops, setDraftHops] = useState<ManagedProxyRouteHop[]>([])
  const [search, setSearch] = useState('')
  const [hideHighRisk, setHideHighRisk] = useState(false)
  const [delays, setDelays] = useState<Record<string, ManagedProxyDelayResult>>({})
  const [bestId, setBestId] = useState('')
  const [probing, setProbing] = useState(false)
  const [probingNodeId, setProbingNodeId] = useState('')
  const [applyingNodeId, setApplyingNodeId] = useState('')
  const [probingExit, setProbingExit] = useState(false)
  const [exitResult, setExitResult] = useState<ManagedProxyExitResult | null>(null)
  const [exitErr, setExitErr] = useState('')
  const [editNodeKey, setEditNodeKey] = useState('')
  const [editServer, setEditServer] = useState('')
  const [editPort, setEditPort] = useState('')
  const [savingNode, setSavingNode] = useState(false)
  const statusRef = useRef<ManagedProxyStatus | null>(null)
  const draftHopsRef = useRef<ManagedProxyRouteHop[]>([])

  useEffect(() => {
    statusRef.current = status
  }, [status])

  useEffect(() => {
    draftHopsRef.current = draftHops
  }, [draftHops])

  const savedHops = useMemo(() => savedHopsFromStatus(status), [status])

  const pullStatus = useCallback(async (syncDraft = false) => {
    setRefreshing(true)
    try {
      const next = await api.GetManagedProxyStatus()
      const prev = statusRef.current
      const nextSaved = savedHopsFromStatus(next)
      const prevSaved = savedHopsFromStatus(prev)
      setStatus(next)
      if (nextSaved.length > 0 && (syncDraft || !prev || hopsEqual(draftHopsRef.current, prevSaved))) {
        setDraftHops(serializeRouteHops(nextSaved))
      } else if (nextSaved.length === 0 && draftHopsRef.current.length === 0) {
        const firstNode = flattenNodes(next.sources ?? []).find((n) => !n.node.blocked_reason)?.node.id
        if (firstNode) setDraftHops([nodeHop(firstNode, true)])
      }
    } catch (e) {
      onError(tr('mpRefresh'), e)
    } finally {
      setRefreshing(false)
    }
  }, [onError])

  useEffect(() => {
    void pullStatus(true)
    const unsub = events.onProxyUpdated(() => {
      void pullStatus(false)
    })
    return unsub
  }, [])

  useEffect(() => {
    setExitResult(null)
    setExitErr('')
  }, [status?.revision])

  const applyUpdatedStatus = (next?: ManagedProxyStatus) => {
    if (!next) {
      void pullStatus(true)
      return
    }
    setStatus(next)
    setDraftHops(serializeRouteHops(savedHopsFromStatus(next)))
  }

  const allNodes = useMemo(() => flattenNodes(status?.sources ?? []), [status?.sources])
  const nodeMap = useMemo(() => new Map(allNodes.map((n) => [n.node.id, n])), [allNodes])

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase()
    return allNodes.filter((item) => {
      if (hideHighRisk && item.highRisk) return false
      if (!q) return true
      return (
        item.node.name.toLowerCase().includes(q) ||
        item.node.type.toLowerCase().includes(q) ||
        item.sourceName.toLowerCase().includes(q) ||
        item.country.toLowerCase().includes(q)
      )
    })
  }, [allNodes, hideHighRisk, search])

  const groupedNodes = useMemo(() => groupNodesByRegion(filteredNodes, locale), [filteredNodes, locale])

  const handleProbeAll = async () => {
    if (probing || !status?.running || filteredNodes.length === 0) return
    const ids = filteredNodes.filter((n) => !n.node.blocked_reason).slice(0, 300).map((n) => n.node.id)
    if (ids.length === 0) return
    setProbing(true)
    try {
      const res = await api.ProbeManagedProxyDelay(ids)
      const map: Record<string, ManagedProxyDelayResult> = { ...delays }
      for (const r of res.results ?? []) {
        map[r.node_id] = r
      }
      setDelays(map)
      setBestId(res.best || '')
    } catch (e) {
      onError(tr('mpProbeAll'), e)
    } finally {
      setProbing(false)
    }
  }

  const handleProbeSingle = async (nodeId: string) => {
    if (probing || probingNodeId || !status?.running) return
    setProbingNodeId(nodeId)
    try {
      const res = await api.ProbeManagedProxyDelay([nodeId])
      const map: Record<string, ManagedProxyDelayResult> = { ...delays }
      for (const r of res.results ?? []) {
        map[r.node_id] = r
      }
      setDelays(map)
    } catch (e) {
      onError(tr('mpProbeSingleNode'), e)
    } finally {
      setProbingNodeId('')
    }
  }

  const handleProbeExit = async () => {
    if (probingExit || !status?.running) return
    setProbingExit(true)
    setExitErr('')
    try {
      const res = await api.ProbeManagedProxyExit('')
      setExitResult(res)
    } catch (e) {
      setExitResult(null)
      setExitErr(parseAppError(e).summary)
    } finally {
      setProbingExit(false)
    }
  }

  const selectExitNode = async (node: ManagedProxyNode) => {
    if (draftHops.length <= 1) {
      const single = [nodeHop(node.id, true)]
      setDraftHops(single)
      if (status?.core_available && !applyingNodeId) {
        setApplyingNodeId(node.id)
        try {
          const res = await api.ApplyManagedProxyRoute({ hops: single })
          onToast({ kind: 'ok', title: tr('mpRouteAppliedToast') })
          applyUpdatedStatus(res.status)
        } catch (e) {
          onError(tr('mpApplyRoute'), e)
        } finally {
          setApplyingNodeId('')
        }
      }
      return
    }
    const next = serializeRouteHops(draftHops)
    next[next.length - 1] = nodeHop(node.id)
    setDraftHops(next)
  }

  const startNodeEdit = (sourceId: string, node: ManagedProxyNode) => {
    setEditNodeKey(`${sourceId}:${node.id}`)
    setEditServer(node.server || '')
    setEditPort(node.port ? String(node.port) : '')
  }

  const handleSaveNode = async (sourceId: string, nodeId: string) => {
    if (savingNode) return
    setSavingNode(true)
    try {
      const res = await api.EditManagedProxyNode(sourceId, nodeId, editServer.trim(), Number(editPort))
      setEditNodeKey('')
      applyUpdatedStatus(res.status)
    } catch (e) {
      onError(tr('mpEditNode'), e)
    } finally {
      setSavingNode(false)
    }
  }

  const stateLabel = status?.running
    ? tr('mpStateRunning')
    : status?.active
      ? tr('mpStateStopped')
      : tr('mpStateInactive')

  const globalExitLabel = status?.selected ? (nodeMap.get(status.selected)?.node.name || status.selected) : '—'
  const nonProxyVMs = (status?.vm_states ?? []).filter((v) => v.network_mode && v.network_mode !== 'proxy' && v.network_mode !== 'off')
  const exitGeo = [exitResult?.country, exitResult?.region || exitResult?.city].filter(Boolean).join(' / ')
  const exitLine = [exitResult?.ip, exitGeo, exitResult?.org || exitResult?.asn, exitResult?.timezone, exitResult?.endpoint].filter(Boolean).join(' · ')

  return (
    <div className="page mp-page">
      <header className="page-head">
        <div className="page-title">
          <h1>{tr('mpTitle')}</h1>
          <span>{tr('mpSubtitle')}</span>
        </div>
        <div className="actions">
          <Button variant="secondary" busy={refreshing} icon={<RefreshCw size={13} />} onClick={() => void pullStatus(false)}>
            {tr('mpRefresh')}
          </Button>
        </div>
      </header>

      <div className="mp-summary-row">
        <div className="mp-stat-card">
          <div className="mp-stat-label">{tr('mpStatCore')}</div>
          <div className="mp-stat-value">{stateLabel}</div>
          <div className="mp-stat-sub">{status?.bound_interface || status?.last_error || status?.core_version || '—'}</div>
        </div>
        <div className="mp-stat-card">
          <div className="mp-stat-label">{tr('mpStatRoute')}</div>
          <div className="mp-stat-value">{globalExitLabel}</div>
          <div className="mp-stat-sub">{status?.route_error || '—'}</div>
        </div>
        <div className="mp-stat-card">
          <div className="mp-stat-label">{tr('mpStatPort')}</div>
          <div className="mp-stat-value">{status?.endpoint || (status?.port ? `127.0.0.1:${status.port}` : '—')}</div>
          <div className="mp-stat-sub">SOCKS5 + HTTP</div>
        </div>
        <div className="mp-stat-card">
          <div className="mp-stat-label">{tr('mpStatSources')}</div>
          <div className="mp-stat-value">{allNodes.length}</div>
          <div className="mp-stat-sub">{status?.sources.length ?? 0}</div>
        </div>
      </div>

      <section className="mp-core-banner">
        <div className="mp-core-info">
          <div className="mp-core-icon" aria-hidden="true">
            <Globe size={18} />
          </div>
          <div style={{ minWidth: 0, flex: 1 }}>
            <div className="mp-core-title">{tr('mpExitResultTitle')}</div>
            <div className="mp-core-sub">
              {exitErr ? exitErr : (exitLine || tr('mpExitNotChecked'))}
            </div>
          </div>
        </div>
        <div className="mp-toolbar">
          <Button
            variant="secondary"
            busy={probingExit}
            disabled={!status?.running}
            icon={<Globe size={13} />}
            onClick={() => void handleProbeExit()}
          >
            {tr('mpProbeExitBtn')}
          </Button>
        </div>
      </section>

      {status?.active && nonProxyVMs.length > 0 && (
        <div className="notice notice-warn">
          <AlertTriangle size={15} className="notice-icon" aria-hidden="true" />
          <div className="notice-text" style={{ flex: 1 }}>
            <span className="notice-title">{tr('mpVMNatWarning')}</span>
            <span className="notice-sub">{nonProxyVMs.map((v) => `${v.name} (${v.network_mode})`).join(' · ')}</span>
          </div>
          <Button variant="secondary" onClick={() => setTab('vms')}>
            {tr('mpSwitchToVMsTab')}
          </Button>
        </div>
      )}

      <ProxyCoreBanner
        locale={locale}
        status={status}
        tasks={tasks}
        onOpenSettings={onOpenSettings}
        onToast={onToast}
        onError={onError}
      />

      <div className="tabs" role="tablist">
        <button type="button" role="tab" className="tab" aria-selected={tab === 'nodes'} onClick={() => setTab('nodes')}>
          {tr('mpTabNodes')}
        </button>
        <button type="button" role="tab" className="tab" aria-selected={tab === 'sources'} onClick={() => setTab('sources')}>
          {tr('mpTabSources')}
        </button>
        <button type="button" role="tab" className="tab" aria-selected={tab === 'vms'} onClick={() => setTab('vms')}>
          {tr('mpTabVMs')}
        </button>
        <button type="button" role="tab" className="tab" aria-selected={tab === 'diag'} onClick={() => setTab('diag')}>
          {tr('mpTabDiag')}
        </button>
      </div>

      {tab === 'nodes' && (
        <>
          <ProxyRouteBuilder
            locale={locale}
            status={status}
            allNodes={allNodes}
            draftHops={draftHops}
            savedHops={savedHops}
            onChangeDraft={setDraftHops}
            onApplied={applyUpdatedStatus}
            onToast={onToast}
            onError={onError}
          />

          <section className="mp-panel">
            <div className="mp-panel-head">
              <div className="mp-toolbar" style={{ flex: 1 }}>
                <input
                  className="mp-input mp-input-sm"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder={tr('mpSearchNodes')}
                />
                <label className="mp-check-row">
                  <input type="checkbox" checked={hideHighRisk} onChange={(e) => setHideHighRisk(e.target.checked)} />
                  <span>{tr('mpHideHighRisk')}</span>
                </label>
              </div>
              <Button
                variant="secondary"
                busy={probing}
                disabled={!status?.running || filteredNodes.length === 0}
                icon={<Gauge size={13} />}
                onClick={() => void handleProbeAll()}
              >
                {tr('mpProbeAll')}
              </Button>
            </div>

            {groupedNodes.map((grp) => (
              <div key={grp.region} className="mp-region-group">
                <div className="mp-region-head">
                  <span>{grp.label} ({grp.items.length})</span>
                  {grp.highRisk && <span className="mp-pill is-warn">{tr('mpHighRiskBadge')}</span>}
                </div>
                <div className="mp-node-grid">
                  {grp.items.map((item) => {
                    const exitHop = draftHops[draftHops.length - 1]
                    const isExitSelected = !exitHop?.relay && exitHop?.node_id === item.node.id
                    const delay = delays[item.node.id]
                    const isBest = bestId !== '' && bestId === item.node.id
                    const isEditing = editNodeKey === `${item.sourceId}:${item.node.id}`

                    return (
                      <div key={item.node.id} className={`mp-node-card${isExitSelected ? ' is-selected' : ''}`}>
                        <div className="mp-node-top">
                          <div className="mp-node-name">{item.node.name}</div>
                          {isBest && <span className="mp-pill is-ok">{tr('mpBestNodeBadge')}</span>}
                        </div>
                        <div className="mp-node-meta">
                          <span className="mp-pill">{item.node.type}</span>
                          <span>{item.sourceName}</span>
                          {item.highRisk && (
                            <span className="mp-pill is-warn">
                              <AlertTriangle size={11} aria-hidden="true" />
                              {item.country}
                            </span>
                          )}
                          {item.node.relay_required && <span className="mp-pill">{tr('mpNeedsRelayBadge')}</span>}
                          {delay && (
                            <span className={`mp-pill ${delay.error ? 'is-err' : 'is-ok'}`}>
                              {delay.error ? delay.error : `${delay.delay} ms`}
                            </span>
                          )}
                        </div>
                        {item.node.blocked_reason && <div className="mp-muted">{item.node.blocked_reason}</div>}

                        {isEditing ? (
                          <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                            <div className="mp-toolbar">
                              <input className="mp-input" style={{ flex: 1 }} value={editServer} onChange={(e) => setEditServer(e.target.value)} />
                              <input className="mp-input mp-port-input" type="number" min={1} max={65535} value={editPort} onChange={(e) => setEditPort(e.target.value)} />
                            </div>
                            <div className="mp-toolbar" style={{ justifyContent: 'flex-end' }}>
                              <Button variant="ghost" onClick={() => setEditNodeKey('')}>{tr('mpCancel')}</Button>
                              <Button variant="primary" busy={savingNode} onClick={() => void handleSaveNode(item.sourceId, item.node.id)}>
                                {tr('mpSave')}
                              </Button>
                            </div>
                          </div>
                        ) : (
                          <div className="mp-toolbar" style={{ justifyContent: 'flex-end' }}>
                            {!item.remote && item.node.server && (
                              <Button variant="ghost" icon={<Pencil size={12} />} onClick={() => startNodeEdit(item.sourceId, item.node)}>
                                {tr('mpEditNode')}
                              </Button>
                            )}
                            <Button
                              variant="ghost"
                              busy={probingNodeId === item.node.id}
                              disabled={!status?.running || Boolean(item.node.blocked_reason) || probing || Boolean(probingNodeId)}
                              icon={<Gauge size={12} />}
                              onClick={() => void handleProbeSingle(item.node.id)}
                            >
                              {tr('mpProbeSingleNode')}
                            </Button>
                            <Button
                              variant={isExitSelected ? 'primary' : 'secondary'}
                              busy={applyingNodeId === item.node.id}
                              disabled={Boolean(item.node.blocked_reason) || Boolean(applyingNodeId)}
                              onClick={() => void selectExitNode(item.node)}
                            >
                              {tr('mpUseAsExit')}
                            </Button>
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              </div>
            ))}
          </section>
        </>
      )}

      {tab === 'sources' && (
        <ProxySourcesTab locale={locale} status={status} onUpdated={applyUpdatedStatus} onToast={onToast} onError={onError} />
      )}

      {tab === 'vms' && (
        <ProxyVMsTab
          locale={locale}
          vms={vms}
          displayNames={displayNames}
          status={status}
          allNodes={allNodes}
          onUpdated={applyUpdatedStatus}
          onToast={onToast}
          onError={onError}
        />
      )}

      {tab === 'diag' && (
        <ProxyDiagnosticsTab locale={locale} status={status} onUpdated={applyUpdatedStatus} onToast={onToast} onError={onError} />
      )}
    </div>
  )
}
