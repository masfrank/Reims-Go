import type { AppState } from '../types'
import { isAppleSilicon } from './guestDrivers'

interface HostAdviceFlags {
  virtualization: boolean
  processorScheduling: boolean
  defenderExclusion: boolean
  dataRootPath: string
}

/** Shared predicate for actionable host recommendations (HostView list + Sidebar/CommandPalette badge). */
export function getHostAdviceFlags(state: AppState | null | undefined, hostReady: boolean): HostAdviceFlags {
  if (!state) {
    return { virtualization: false, processorScheduling: false, defenderExclusion: false, dataRootPath: '' }
  }
  const { host, config } = state
  const nativeHost = isAppleSilicon(host)
  const virtIssue = nativeHost
    ? !hostReady
    : host.pending_hypervisor_boot === 'auto' || host.pending_hypervisor_boot === 'off' || host.whpx !== 'ready'
  const opts = state.optimizations ?? []
  const defenderOpt = opts.find((o) => o.id === 'defender_exclusion')
    ?? opts.find((o) => o.id === 'defender')
  const defenderExcluded = defenderOpt
    ? (defenderOpt.status === 'auto' || defenderOpt.status === 'unavailable' || !defenderOpt.supported)
    : false
  const dataRootPath = config?.data_root || host.data_root || ''
  return {
    virtualization: virtIssue,
    processorScheduling: !nativeHost && host.os === 'windows' && !!host.processor_scheduling && host.processor_scheduling !== 'background',
    defenderExclusion: !nativeHost && host.os === 'windows' && !!host.defender_realtime_active && !defenderExcluded && !!dataRootPath,
    dataRootPath,
  }
}

/** Counts actionable host health recommendations shown in HostView and the sidebar badge. */
export function countHostAdvice(state: AppState | null | undefined, hostReady: boolean): number {
  const f = getHostAdviceFlags(state, hostReady)
  return Number(f.virtualization) + Number(f.processorScheduling) + Number(f.defenderExclusion)
}
