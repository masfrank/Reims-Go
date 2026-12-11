import type { ManagedProxyRelayGroup, ManagedProxyRouteHop } from '../../lib/managedProxyTypes'

export function nodeHop(nodeId: string, direct = false): ManagedProxyRouteHop {
  return direct ? { node_id: nodeId, direct: true } : { node_id: nodeId }
}

export function sourceRelayHop(sourceId: string, strategy: 'fallback' | 'url-test' = 'fallback'): ManagedProxyRouteHop {
  return { relay: { strategy, source_id: sourceId } }
}

export function customRelayHop(nodeIds: string[], strategy: 'fallback' | 'url-test' = 'fallback'): ManagedProxyRouteHop {
  return { relay: { strategy, node_ids: [...nodeIds] } }
}

export function isRelayHop(hop: ManagedProxyRouteHop | undefined): boolean {
  return Boolean(hop?.relay)
}

export function hopRelayMode(hop: ManagedProxyRouteHop | undefined): 'node' | 'source' | 'custom' {
  if (!hop?.relay) return 'node'
  return hop.relay.source_id ? 'source' : 'custom'
}

export function normalizeRelayStrategy(strategy?: string): 'fallback' | 'url-test' {
  return strategy === 'url-test' ? 'url-test' : 'fallback'
}

export function hopKey(hop: ManagedProxyRouteHop): string {
  if (!hop.relay) return `node:${hop.node_id ?? ''}${hop.direct ? ':direct' : ''}`
  const st = normalizeRelayStrategy(hop.relay.strategy)
  if (hop.relay.source_id) return `source:${st}:${hop.relay.source_id}`
  return `custom:${st}:${(hop.relay.node_ids ?? []).join(',')}`
}

export function hopsEqual(a: ManagedProxyRouteHop[], b: ManagedProxyRouteHop[]): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i += 1) {
    if (hopKey(a[i]) !== hopKey(b[i])) return false
  }
  return true
}

export function cloneHops(hops: ManagedProxyRouteHop[]): ManagedProxyRouteHop[] {
  return hops.map((h) => {
    if (!h.relay) return h.direct ? { node_id: h.node_id ?? '', direct: true } : { node_id: h.node_id ?? '' }
    const relay: ManagedProxyRelayGroup = { strategy: normalizeRelayStrategy(h.relay.strategy) }
    if (h.relay.source_id) relay.source_id = h.relay.source_id
    else relay.node_ids = [...(h.relay.node_ids ?? [])]
    return { relay }
  })
}

export function toggleRelayCandidate(list: string[], id: string, maxNodes = 300): string[] {
  if (list.includes(id)) return list.filter((x) => x !== id)
  if (list.length >= maxNodes) return list
  return [...list, id]
}

export function setRelayCandidates(current: string[], ids: string[], add: boolean, maxNodes = 300): string[] {
  if (!add) {
    const drop = new Set(ids)
    return current.filter((x) => !drop.has(x))
  }
  const seen = new Set(current)
  const next = [...current]
  for (const id of ids) {
    if (next.length >= maxNodes) break
    if (!seen.has(id)) {
      seen.add(id)
      next.push(id)
    }
  }
  return next
}

export function moveRelayCandidate(list: string[], id: string, delta: number): string[] {
  const idx = list.indexOf(id)
  if (idx < 0) return list
  const target = idx + delta
  if (target < 0 || target >= list.length) return list
  const next = [...list]
  const [item] = next.splice(idx, 1)
  next.splice(target, 0, item)
  return next
}

export function swapTwoHopRoute(hops: ManagedProxyRouteHop[]): ManagedProxyRouteHop[] {
  if (hops.length !== 2) return hops
  if (hops[0]?.relay || hops[1]?.relay) return hops
  return [{ node_id: hops[1].node_id ?? '' }, { node_id: hops[0].node_id ?? '' }]
}

export function serializeRouteHops(hops: ManagedProxyRouteHop[]): ManagedProxyRouteHop[] {
  const cloned = cloneHops(hops)
  if (cloned.length === 1 && !cloned[0]?.relay) {
    return [{ node_id: cloned[0].node_id ?? '', direct: true }]
  }
  return cloned
}

export function validateRouteHops(
  hops: ManagedProxyRouteHop[],
  options: {
    findNode: (id: string) => { relay_required?: boolean; blocked_reason?: string } | undefined
    sourceCount: (sourceId: string) => number
    isZh: boolean
  },
): string {
  if (hops.length === 0) {
    return options.isZh ? '请至少选择一个最终出口节点' : 'Select an exit node first.'
  }
  if (hops.length > 4) {
    return options.isZh ? '代理链最多支持 4 跳' : 'Proxy chain supports at most 4 hops.'
  }
  const lastIdx = hops.length - 1
  if (hops[lastIdx]?.relay) {
    return options.isZh ? '最终出口必须选择单个具体节点，不能使用自动中转组' : 'The final exit hop must be a single node.'
  }
  for (let i = 0; i < hops.length; i += 1) {
    const hop = hops[i]
    if (hop.relay) {
      if (hop.relay.source_id) {
        if (options.sourceCount(hop.relay.source_id) === 0) {
          return options.isZh ? `第 ${i + 1} 跳所选订阅源没有可用中转节点` : `Hop ${i + 1} source pool has no usable nodes.`
        }
      } else if (!hop.relay.node_ids || hop.relay.node_ids.length === 0) {
        return options.isZh ? `请为第 ${i + 1} 跳自选组勾选至少一个中转节点` : `Select at least one node for hop ${i + 1}.`
      }
      continue
    }
    const id = (hop.node_id ?? '').trim()
    if (!id) {
      return options.isZh ? `请为第 ${i + 1} 跳选择节点` : `Select a node for hop ${i + 1}.`
    }
    const info = options.findNode(id)
    if (!info) {
      return options.isZh ? `第 ${i + 1} 跳所选节点不存在` : `Node selected in hop ${i + 1} no longer exists.`
    }
    if (info.blocked_reason) {
      return info.blocked_reason
    }
    if (i === 0 && info.relay_required && !hop.direct && hops.length > 1) {
      return options.isZh ? '首跳节点带有外部中转依赖，请在前面增加中转跳或改选直连入口节点' : 'Entry hop requires a preceding transit hop.'
    }
  }
  return ''
}

export function isLocalListenerHost(rawHost: string): boolean {
  const host = (rawHost || '').trim().toLowerCase().replace(/^\[|\]$/g, '')
  if (!host) return false
  if (host === 'localhost' || host.endsWith('.localhost')) return true
  if (host === '::1' || host === '::' || host === '0.0.0.0') return true
  if (/^127\./.test(host)) return true
  return false
}

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx += 1
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

export function formatSubscriptionUsage(raw: string | undefined, isZh: boolean): string {
  if (!raw) return ''
  const fields: Record<string, number> = {}
  for (const part of raw.split(';')) {
    const [k, v] = part.split('=').map((s) => s.trim())
    const num = Number(v)
    if (k && Number.isFinite(num)) fields[k.toLowerCase()] = num
  }
  const used = (fields.upload ?? 0) + (fields.download ?? 0)
  const total = fields.total ?? 0
  const expire = fields.expire ?? 0
  const parts: string[] = []
  if (total > 0) {
    parts.push(isZh ? `已用 ${formatBytes(used)} / ${formatBytes(total)}` : `${formatBytes(used)} / ${formatBytes(total)} used`)
  } else if (used > 0) {
    parts.push(isZh ? `已用 ${formatBytes(used)}` : `${formatBytes(used)} used`)
  }
  if (expire > 0) {
    const dt = new Date(expire * 1000)
    if (!Number.isNaN(dt.getTime())) {
      const dateStr = dt.toISOString().slice(0, 10)
      parts.push(isZh ? `到期 ${dateStr}` : `Expires ${dateStr}`)
    }
  }
  return parts.join(' · ')
}
