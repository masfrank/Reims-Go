import type { ManagedProxyNode, ManagedProxySource } from '../../lib/managedProxyTypes'

const REGION_PATTERNS: ReadonlyArray<[string, RegExp]> = [
  ['HK', /(?:^|[^a-z])hk(?:[^a-z]|$)|hong\s*kong|香港/i],
  ['TW', /(?:^|[^a-z])tw(?:[^a-z]|$)|taiwan|台北|台湾|台灣/i],
  ['MO', /(?:^|[^a-z])mo(?:[^a-z]|$)|macau|macao|澳门/i],
  ['CN', /(?:^|[^a-z])cn(?:[^a-z]|$)|china|回国|国内|北京|上海|广州|深圳/i],
  ['JP', /(?:^|[^a-z])jp(?:[^a-z]|$)|japan|tokyo|osaka|日本|东京|大阪/i],
  ['SG', /(?:^|[^a-z])sg(?:[^a-z]|$)|singapore|新加坡|狮城/i],
  ['US', /(?:^|[^a-z])us(?:[^a-z]|$)|united\s*states|america|los\s*angeles|san\s*jose|silicon|seattle|new\s*york|dallas|chicago|ashburn|美国|洛杉矶|圣何塞|硅谷|西雅图|纽约|达拉斯/i],
  ['GB', /(?:^|[^a-z])(?:uk|gb)(?:[^a-z]|$)|britain|london|england|英国|伦敦/i],
  ['DE', /(?:^|[^a-z])de(?:[^a-z]|$)|germany|frankfurt|德国|法兰克福/i],
  ['NL', /(?:^|[^a-z])nl(?:[^a-z]|$)|netherlands|amsterdam|荷兰|阿姆斯特丹/i],
  ['FR', /(?:^|[^a-z])fr(?:[^a-z]|$)|france|paris|法国|巴黎/i],
  ['CA', /(?:^|[^a-z])ca(?:[^a-z]|$)|canada|toronto|vancouver|montreal|加拿大|多伦多|温哥华/i],
  ['AU', /(?:^|[^a-z])au(?:[^a-z]|$)|australia|sydney|melbourne|澳大利亚|澳洲|悉尼/i],
  ['KR', /(?:^|[^a-z])kr(?:[^a-z]|$)|korea|seoul|韩国|首尔/i],
  ['IN', /(?:^|[^a-z])in(?:[^a-z]|$)|india|mumbai|印度|孟买/i],
  ['RU', /(?:^|[^a-z])ru(?:[^a-z]|$)|russia|moscow|俄罗斯|莫斯科/i],
]

const HIGH_RISK_REGIONS = new Set(['CN', 'HK', 'MO', 'RU', 'BY', 'IR', 'KP', 'SY', 'CU'])

const REGION_LABELS_ZH: Record<string, string> = {
  US: '美国',
  JP: '日本',
  SG: '新加坡',
  GB: '英国',
  DE: '德国',
  NL: '荷兰',
  FR: '法国',
  CA: '加拿大',
  AU: '澳大利亚',
  KR: '韩国',
  TW: '台湾',
  IN: '印度',
  HK: '香港',
  MO: '澳门',
  CN: '中国大陆',
  RU: '俄罗斯',
  OTHER: '其他地区',
}

const REGION_LABELS_EN: Record<string, string> = {
  US: 'United States',
  JP: 'Japan',
  SG: 'Singapore',
  GB: 'United Kingdom',
  DE: 'Germany',
  NL: 'Netherlands',
  FR: 'France',
  CA: 'Canada',
  AU: 'Australia',
  KR: 'South Korea',
  TW: 'Taiwan',
  IN: 'India',
  HK: 'Hong Kong',
  MO: 'Macau',
  CN: 'Mainland China',
  RU: 'Russia',
  OTHER: 'Other Regions',
}

const PREFERRED_REGION_ORDER = [
  'US', 'JP', 'SG', 'TW', 'GB', 'DE', 'NL', 'FR', 'CA', 'AU', 'KR', 'IN', 'OTHER', 'HK', 'MO', 'CN', 'RU',
]

export interface NodeWithSource {
  sourceId: string
  sourceName: string
  remote: boolean
  node: ManagedProxyNode
  country: string
  highRisk: boolean
}

interface RegionGroup {
  region: string
  label: string
  highRisk: boolean
  items: NodeWithSource[]
}

export function detectNodeRegion(name: string, explicitCountry?: string): { country: string; highRisk: boolean } {
  const cleanExplicit = (explicitCountry || '').trim().toUpperCase()
  if (cleanExplicit) {
    return { country: cleanExplicit, highRisk: HIGH_RISK_REGIONS.has(cleanExplicit) }
  }
  const text = (name || '').trim()
  for (const [code, re] of REGION_PATTERNS) {
    if (re.test(text)) {
      return { country: code, highRisk: HIGH_RISK_REGIONS.has(code) }
    }
  }
  return { country: '', highRisk: false }
}

export function regionLabel(code: string, locale: string): string {
  const key = (code || 'OTHER').toUpperCase()
  const isZh = locale.toLowerCase().startsWith('zh')
  const map = isZh ? REGION_LABELS_ZH : REGION_LABELS_EN
  return map[key] || key
}

export function flattenNodes(sources: ManagedProxySource[]): NodeWithSource[] {
  const out: NodeWithSource[] = []
  for (const src of sources) {
    for (const node of src.nodes ?? []) {
      const detected = detectNodeRegion(node.name, node.country)
      out.push({
        sourceId: src.id,
        sourceName: src.name,
        remote: src.remote,
        node,
        country: detected.country,
        highRisk: node.high_risk || detected.highRisk,
      })
    }
  }
  return out
}

export function groupNodesByRegion(items: NodeWithSource[], locale: string): RegionGroup[] {
  const buckets = new Map<string, NodeWithSource[]>()
  for (const item of items) {
    const key = item.country || 'OTHER'
    const list = buckets.get(key)
    if (list) list.push(item)
    else buckets.set(key, [item])
  }
  const rank = (code: string) => {
    const idx = PREFERRED_REGION_ORDER.indexOf(code)
    return idx >= 0 ? idx : PREFERRED_REGION_ORDER.length
  }
  return [...buckets.entries()]
    .sort(([a], [b]) => {
      const ra = rank(a)
      const rb = rank(b)
      return ra !== rb ? ra - rb : a.localeCompare(b)
    })
    .map(([region, entries]) => ({
      region,
      label: regionLabel(region, locale),
      highRisk: HIGH_RISK_REGIONS.has(region),
      items: entries,
    }))
}
