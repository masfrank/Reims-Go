import { ArrowLeftRight, ArrowRight, Play, Plus, RotateCcw, Trash2 } from 'lucide-react'
import React, { useMemo, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyResolvedHop, ManagedProxyRouteHop, ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import { PopupSelect, Segmented } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'
import type { NodeWithSource } from './proxyRegion'
import {
  customRelayHop,
  hopRelayMode,
  hopsEqual,
  moveRelayCandidate,
  nodeHop,
  normalizeRelayStrategy,
  serializeRouteHops,
  sourceRelayHop,
  swapTwoHopRoute,
  toggleRelayCandidate,
  validateRouteHops,
} from './proxyRoute'

interface Props {
  locale: Locale
  status: ManagedProxyStatus | null
  allNodes: NodeWithSource[]
  draftHops: ManagedProxyRouteHop[]
  savedHops: ManagedProxyRouteHop[]
  onChangeDraft: (hops: ManagedProxyRouteHop[]) => void
  onApplied: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const ProxyRouteBuilder: React.FC<Props> = ({
  locale,
  status,
  allNodes,
  draftHops,
  savedHops,
  onChangeDraft,
  onApplied,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const isZh = locale.toLowerCase().startsWith('zh')
  const [applying, setApplying] = useState(false)
  const [candFilter, setCandFilter] = useState('')

  const sources = status?.sources ?? []
  const nodeMap = useMemo(() => new Map(allNodes.map((n) => [n.node.id, n])), [allNodes])
  const sourceCount = (id: string) => sources.find((s) => s.id === id)?.nodes.length ?? 0

  const validationMsg = useMemo(
    () => validateRouteHops(draftHops, { findNode: (id) => nodeMap.get(id)?.node, sourceCount, isZh }),
    [draftHops, nodeMap, sources, isZh],
  )

  const dirty = !hopsEqual(draftHops, savedHops)
  const isChain = draftHops.length > 1
  const resolvedHops: ManagedProxyResolvedHop[] = status?.route_hops ?? []

  const firstUsableNodeId = allNodes.find((n) => !n.node.blocked_reason)?.node.id ?? allNodes[0]?.node.id ?? ''
  const firstSourceId = sources.find((s) => s.nodes.length > 0)?.id ?? sources[0]?.id ?? ''

  const setChainMode = (mode: 'single' | 'chain') => {
    if (mode === 'single') {
      const exitHop = draftHops[draftHops.length - 1]
      const targetId = exitHop?.node_id || firstUsableNodeId
      onChangeDraft(targetId ? [nodeHop(targetId, true)] : [])
      return
    }
    if (draftHops.length >= 2) return
    const entry = firstSourceId ? sourceRelayHop(firstSourceId, 'fallback') : firstUsableNodeId ? nodeHop(firstUsableNodeId) : null
    const exit = draftHops[0] ?? (firstUsableNodeId ? nodeHop(firstUsableNodeId) : null)
    if (entry && exit) onChangeDraft([entry, exit])
  }

  const updateHop = (idx: number, nextHop: ManagedProxyRouteHop) => {
    const next = [...draftHops]
    next[idx] = nextHop
    onChangeDraft(next)
  }

  const addTransitHop = () => {
    if (draftHops.length >= 4) return
    const entry = firstSourceId ? sourceRelayHop(firstSourceId, 'fallback') : firstUsableNodeId ? nodeHop(firstUsableNodeId) : null
    if (entry) onChangeDraft([entry, ...draftHops])
  }

  const removeHop = (idx: number) => {
    if (draftHops.length <= 1) return
    onChangeDraft(draftHops.filter((_, i) => i !== idx))
  }

  const hopSummaryLabel = (hop: ManagedProxyRouteHop): string => {
    if (!hop.relay) {
      const n = nodeMap.get(hop.node_id ?? '')
      return n ? n.node.name : (hop.node_id || '—')
    }
    if (hop.relay.source_id) {
      const s = sources.find((src) => src.id === hop.relay?.source_id)
      return s ? `${s.name} (${s.nodes.length})` : hop.relay.source_id
    }
    return `${tr('mpHopTypeCustom')} (${hop.relay.node_ids?.length ?? 0})`
  }

  const handleApply = async () => {
    if (applying || validationMsg || !status?.core_available) return
    setApplying(true)
    try {
      const res = await api.ApplyManagedProxyRoute({ hops: serializeRouteHops(draftHops) })
      onToast({ kind: 'ok', title: tr('mpRouteAppliedToast') })
      onApplied(res.status)
    } catch (e) {
      onError(tr('mpApplyRoute'), e)
    } finally {
      setApplying(false)
    }
  }

  const canSwapTwo = draftHops.length === 2 && !draftHops[0]?.relay && !draftHops[1]?.relay
  const candNeedle = candFilter.trim().toLowerCase()
  const filteredNodes = candNeedle
    ? allNodes.filter((n) => n.node.name.toLowerCase().includes(candNeedle) || n.sourceName.toLowerCase().includes(candNeedle))
    : allNodes

  return (
    <section className="mp-panel">
      <div className="mp-panel-head">
        <div className="mp-panel-title">{tr('mpRouteTitle')}</div>
        <div className="mp-toolbar">
          <Segmented
            label={tr('mpRouteTitle')}
            value={isChain ? 'chain' : 'single'}
            onChange={setChainMode}
            options={[
              { value: 'single', label: tr('mpRouteSingle') },
              { value: 'chain', label: tr('mpRouteChain'), disabled: allNodes.length === 0 },
            ]}
          />
          {isChain && draftHops.length < 4 && (
            <Button variant="ghost" icon={<Plus size={13} />} onClick={addTransitHop}>
              {tr('mpAddRelayHop')}
            </Button>
          )}
          {canSwapTwo && (
            <Button variant="ghost" icon={<ArrowLeftRight size={13} />} onClick={() => onChangeDraft(swapTwoHopRoute(draftHops))}>
              {tr('mpSwapTwoHops')}
            </Button>
          )}
        </div>
      </div>

      {!isChain && <div className="mp-muted">{tr('mpRouteSingleHint')}</div>}

      {draftHops.length > 0 && (
        <div className="mp-flow-bar">
          {draftHops.map((hop, idx) => (
            <React.Fragment key={idx}>
              {idx > 0 && <ArrowRight size={13} aria-hidden="true" />}
              <span className="mp-pill is-accent">{hopSummaryLabel(hop)}</span>
            </React.Fragment>
          ))}
        </div>
      )}

      {draftHops.map((hop, idx) => {
        const isExit = idx === draftHops.length - 1
        const mode = hopRelayMode(hop)
        const resolved = !dirty ? resolvedHops[idx] : undefined
        const activeRelayName = resolved?.active_node_id ? (nodeMap.get(resolved.active_node_id)?.node.name || resolved.active_node_id) : ''

        return (
          <div key={idx} className="mp-hop-card">
            <div className="mp-panel-head">
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                <span className="mp-field-label">
                  {isExit ? tr('mpHopExitTag') : tr('mpHopRelayTag', { n: idx + 1 })}
                </span>
                {activeRelayName && (
                  <span className="mp-pill is-ok">{tr('mpActiveRelayNow', { name: activeRelayName })}</span>
                )}
              </div>
              <div className="mp-toolbar">
                {!isExit && (
                  <Segmented
                    label={tr('mpHopRelayTag', { n: idx + 1 })}
                    value={mode}
                    onChange={(nextMode) => {
                      if (nextMode === 'node') updateHop(idx, nodeHop(firstUsableNodeId))
                      else if (nextMode === 'source') updateHop(idx, sourceRelayHop(firstSourceId, normalizeRelayStrategy(hop.relay?.strategy)))
                      else updateHop(idx, customRelayHop([], normalizeRelayStrategy(hop.relay?.strategy)))
                    }}
                    options={[
                      { value: 'node', label: tr('mpHopTypeNode') },
                      { value: 'source', label: tr('mpHopTypeSource'), disabled: sources.length === 0 },
                      { value: 'custom', label: tr('mpHopTypeCustom') },
                    ]}
                  />
                )}
                {!isExit && draftHops.length > 2 && (
                  <Button variant="ghost" icon={<Trash2 size={13} />} onClick={() => removeHop(idx)}>
                    {tr('mpRemoveHop')}
                  </Button>
                )}
              </div>
            </div>

            {mode === 'node' && (
              <PopupSelect
                wide
                label={isExit ? tr('mpHopExitTag') : tr('mpHopRelayTag', { n: idx + 1 })}
                value={hop.node_id || undefined}
                placeholder="—"
                onChange={(v) => updateHop(idx, nodeHop(v))}
                options={allNodes.map((item) => ({
                  value: item.node.id,
                  label: `${item.sourceName} · ${item.node.name}`,
                  detail: item.node.type,
                  disabled: Boolean(item.node.blocked_reason),
                }))}
              />
            )}

            {mode === 'source' && hop.relay && (
              <div className="mp-grid-2">
                <PopupSelect
                  wide
                  label={tr('mpHopTypeSource')}
                  value={hop.relay.source_id || undefined}
                  placeholder="—"
                  onChange={(v) => updateHop(idx, sourceRelayHop(v, normalizeRelayStrategy(hop.relay?.strategy)))}
                  options={sources.map((src) => ({
                    value: src.id,
                    label: src.name,
                    detail: String(src.nodes.length),
                  }))}
                />
                <PopupSelect
                  wide
                  label={tr('mpStrategyFallback')}
                  value={normalizeRelayStrategy(hop.relay.strategy)}
                  onChange={(v) => updateHop(idx, sourceRelayHop(hop.relay?.source_id ?? '', normalizeRelayStrategy(v)))}
                  options={[
                    { value: 'fallback', label: tr('mpStrategyFallback') },
                    { value: 'url-test', label: tr('mpStrategyUrlTest') },
                  ]}
                />
              </div>
            )}

            {mode === 'custom' && hop.relay && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                <div className="mp-grid-2">
                  <PopupSelect
                    wide
                    label={tr('mpStrategyFallback')}
                    value={normalizeRelayStrategy(hop.relay.strategy)}
                    onChange={(v) => updateHop(idx, customRelayHop(hop.relay?.node_ids ?? [], normalizeRelayStrategy(v)))}
                    options={[
                      { value: 'fallback', label: tr('mpStrategyFallback') },
                      { value: 'url-test', label: tr('mpStrategyUrlTest') },
                    ]}
                  />
                  <input
                    className="mp-input"
                    value={candFilter}
                    onChange={(e) => setCandFilter(e.target.value)}
                    placeholder={tr('mpSearchNodes')}
                  />
                </div>
                <div className="mp-field-label">
                  {tr('mpPickCandidates', { n: hop.relay.node_ids?.length ?? 0 })}
                </div>
                <div className="mp-candidate-list">
                  {filteredNodes.map((item) => {
                    const selected = (hop.relay?.node_ids ?? []).includes(item.node.id)
                    return (
                      <div key={item.node.id} className="mp-candidate-row">
                        <label className="mp-check-row" style={{ flex: 1 }}>
                          <input
                            type="checkbox"
                            checked={selected}
                            disabled={Boolean(item.node.blocked_reason)}
                            onChange={() => updateHop(idx, customRelayHop(
                              toggleRelayCandidate(hop.relay?.node_ids ?? [], item.node.id),
                              normalizeRelayStrategy(hop.relay?.strategy),
                            ))}
                          />
                          <span>{item.sourceName} · {item.node.name}</span>
                        </label>
                        {selected && (
                          <div className="mp-toolbar">
                            <Button variant="ghost" onClick={() => updateHop(idx, customRelayHop(
                              moveRelayCandidate(hop.relay?.node_ids ?? [], item.node.id, -1),
                              normalizeRelayStrategy(hop.relay?.strategy),
                            ))}>
                              {tr('mpMoveUp')}
                            </Button>
                            <Button variant="ghost" onClick={() => updateHop(idx, customRelayHop(
                              moveRelayCandidate(hop.relay?.node_ids ?? [], item.node.id, 1),
                              normalizeRelayStrategy(hop.relay?.strategy),
                            ))}>
                              {tr('mpMoveDown')}
                            </Button>
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              </div>
            )}
          </div>
        )
      })}

      {validationMsg && <div className="notice notice-warn">{validationMsg}</div>}

      <div className="mp-toolbar" style={{ justifyContent: 'flex-end' }}>
        {dirty && (
          <Button variant="ghost" icon={<RotateCcw size={13} />} onClick={() => onChangeDraft(serializeRouteHops(savedHops))}>
            {tr('mpRevertRoute')}
          </Button>
        )}
        <Button
          variant="primary"
          busy={applying}
          disabled={Boolean(validationMsg) || !status?.core_available}
          icon={<Play size={13} />}
          onClick={() => void handleApply()}
        >
          {tr('mpApplyRoute')}
        </Button>
      </div>
    </section>
  )
}
