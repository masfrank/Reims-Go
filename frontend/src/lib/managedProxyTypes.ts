export interface ManagedProxyNode {
  id: string
  name: string
  type: string
  country: string
  high_risk: boolean
  server?: string
  port?: number
  relay_required?: boolean
  blocked_reason?: string
}

export interface ManagedProxyNodeIssue {
  index: number
  name?: string
  type?: string
  reason: string
}

export interface ManagedProxyRelayGroup {
  strategy: 'fallback' | 'url-test' | string
  source_id?: string
  node_ids?: string[]
}

export interface ManagedProxyRouteHop {
  node_id?: string
  direct?: boolean
  relay?: ManagedProxyRelayGroup
}

export interface ManagedProxyResolvedHop {
  node_id?: string
  direct?: boolean
  relay?: ManagedProxyRelayGroup
  group_name?: string
  candidate_count?: number
  active_node_id?: string
}

export interface ManagedProxyVMState {
  name: string
  state: string
  network_mode: string
  has_override: boolean
  dedicated_node?: string
  uses_managed: boolean
  exit_ip?: string
  exit_country?: string
}

export interface ManagedProxyExitResult {
  ip: string
  country?: string
  region?: string
  city?: string
  timezone?: string
  asn?: string
  org?: string
  source?: string
  observed_at?: number
  endpoint?: string
}

export interface ManagedProxySource {
  id: string
  name: string
  remote: boolean
  host: string
  interval_hours: number
  updated_at: string
  error?: string
  usage?: string
  nodes: ManagedProxyNode[]
  skipped?: ManagedProxyNodeIssue[]
}

export interface ManagedProxyVMRoute {
  selected: string
  chain?: string[]
  route_hops?: ManagedProxyRouteHop[]
}

export interface ManagedProxyStatus {
  core_available: boolean
  core_version: string
  core_detected_version: string
  core_path: string
  core_error: string
  running: boolean
  ready_stage: string
  active: boolean
  manually_stopped: boolean
  proxy_plugin_enabled?: boolean
  port: number
  endpoint?: string
  auto_port: boolean
  bind_physical_interface: boolean
  bound_interface: string
  revision: string
  selected: string
  chain?: string[]
  route?: string[]
  route_hops?: ManagedProxyResolvedHop[]
  route_error?: string
  vm_routes: Record<string, ManagedProxyVMRoute>
  vm_states?: ManagedProxyVMState[]
  sources: ManagedProxySource[]
  bootstrap_dns: string
  last_error: string
}

export interface LocalProxyConfig {
  id: string
  client: string
  name: string
  current: boolean
  nodes: number
  skipped: number
  warning?: string
  error?: string
  refreshable: boolean
  migration_guide?: boolean
}

export interface ImportManagedProxySourceRequest {
  name: string
  url: string
  content: string
  interval_hours: number
  host_download: boolean
}

export interface ApplyManagedProxyRouteRequest {
  node_ids?: string[]
  hops?: ManagedProxyRouteHop[]
  port?: number
  auto_port?: boolean
  bind_physical_interface?: boolean
}

export interface VMManagedProxyRouteRequest {
  node_id?: string
  node_ids?: string[]
  hops?: ManagedProxyRouteHop[]
  clear?: boolean
}

export interface ManagedProxyDelayResult {
  node_id: string
  delay?: number
  target?: string
  error?: string
}

export interface ManagedProxyDelayResponse {
  results: ManagedProxyDelayResult[]
  best: string
}

export interface ManagedProxyConnection {
  id: string
  host: string
  port: string
  network: string
  upload: number
  download: number
}

export interface ManagedProxyConnectionsSnapshot {
  upload_total: number
  download_total: number
  connections: ManagedProxyConnection[]
}

export interface ManagedProxyRuntimeDetails {
  running: boolean
  version: string
  bound_interface: string
  last_error: string
  logs: string[]
  connections: ManagedProxyConnectionsSnapshot
}

export interface ManagedProxyActionResult {
  status?: ManagedProxyStatus
  message?: string
  needs_confirm?: boolean
  confirm_token?: string
}
