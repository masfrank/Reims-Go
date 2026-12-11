import { AlertTriangle, Shield } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyStatus, ManagedProxyVMRoute, ManagedProxyVMState } from '../../lib/managedProxyTypes'
import type { Locale, VMListItem } from '../../types'
import { Button } from '../../ui/controls'
import { PopupSelect } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'
import type { NodeWithSource } from './proxyRegion'
import { nodeHop } from './proxyRoute'

interface Props {
  locale: Locale
  vms: VMListItem[]
  displayNames: Record<string, string>
  status: ManagedProxyStatus | null
  allNodes: NodeWithSource[]
  onUpdated: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const ProxyVMsTab: React.FC<Props> = ({
  locale,
  vms,
  displayNames,
  status,
  allNodes,
  onUpdated,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [busyVM, setBusyVM] = useState('')
  const [switchingVM, setSwitchingVM] = useState('')

  const vmStateMap = new Map<string, ManagedProxyVMState>(
    (status?.vm_states ?? []).map((item) => [item.name.trim().toLowerCase(), item]),
  )

  const handleAssign = async (vmName: string, nodeId: string) => {
    if (busyVM) return
    setBusyVM(vmName)
    try {
      const res = await api.SetVMManagedProxyRoute(
        vmName,
        nodeId ? { hops: [nodeHop(nodeId, true)] } : { clear: true },
      )
      onToast({ kind: 'ok', title: tr('mpVMRouteSaved', { name: vmName }) })
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpTabVMs'), e)
    } finally {
      setBusyVM('')
    }
  }

  const handleSwitchToProxy = async (vmName: string) => {
    if (switchingVM) return
    setSwitchingVM(vmName)
    try {
      await api.ApplyVMNetwork(vmName, 'proxy', '')
      onToast({ kind: 'ok', title: tr('mpVMSwitchedProxyToast', { name: vmName }) })
      onUpdated()
    } catch (e) {
      onError(tr('mpVMSwitchProxyBtn'), e)
    } finally {
      setSwitchingVM('')
    }
  }

  const renderModeLabel = (mode: string | undefined): string => {
    if (mode === 'proxy') return tr('mpVMModeProxy')
    if (mode === 'nat') return tr('mpVMModeNAT')
    if (mode === 'bridge') return tr('mpVMModeBridge')
    return tr('mpVMModeOther', { mode: mode || 'unknown' })
  }

  return (
    <section className="mp-panel">
      <div className="mp-panel-title">
        <Shield size={15} aria-hidden="true" />
        <span>{tr('mpTabVMs')}</span>
      </div>
      <div className="mp-muted">{tr('mpVMTabDesc')}</div>

      {status && status.proxy_plugin_enabled === false && (
        <div className="notice notice-warn">
          <AlertTriangle size={15} className="notice-icon" aria-hidden="true" />
          <div className="notice-text">
            <span className="notice-title">{tr('mpPluginDisabledNotice')}</span>
          </div>
        </div>
      )}

      {vms.length === 0 ? (
        <div className="mp-muted">{tr('mpVMNoVMs')}</div>
      ) : (
        <div>
          {vms.map((vm) => {
            const vmKey = vm.name.trim().toLowerCase()
            const route: ManagedProxyVMRoute | undefined = status?.vm_routes?.[vmKey]
            const vmState = vmStateMap.get(vmKey)
            const networkMode = vmState?.network_mode
            const currentId = route?.selected ?? ''
            const label = (vm.driver_id ? displayNames[`${vm.driver_id}:${vm.name}`] : '') || vm.name

            return (
              <div key={`${vm.driver_id}:${vm.name}`} className="mp-vm-row">
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
                  <span className="mp-node-name">{label}</span>
                  <span className={`mp-pill${currentId ? ' is-accent' : ''}`}>
                    {currentId ? tr('mpVMDedicated') : tr('mpVMFollowGlobal')}
                  </span>
                  {networkMode && (
                    <span className={`mp-pill${networkMode === 'proxy' ? ' is-ok' : ' is-warn'}`}>
                      {renderModeLabel(networkMode)}
                    </span>
                  )}
                  {vmState?.exit_ip && (
                    <span className="mp-pill">
                      {vmState.exit_ip}{vmState.exit_country ? ` · ${vmState.exit_country}` : ''}
                    </span>
                  )}
                </div>
                <div className="mp-toolbar">
                  {networkMode && networkMode !== 'proxy' && (
                    <Button
                      variant="secondary"
                      busy={switchingVM === vm.name}
                      disabled={status?.proxy_plugin_enabled === false || Boolean(switchingVM)}
                      onClick={() => void handleSwitchToProxy(vm.name)}
                    >
                      {tr('mpVMSwitchProxyBtn')}
                    </Button>
                  )}
                  <PopupSelect
                    label={label}
                    value={currentId}
                    disabled={!status?.core_available || busyVM === vm.name}
                    onChange={(v) => void handleAssign(vm.name, v)}
                    options={[
                      { value: '', label: tr('mpVMFollowGlobal') },
                      ...allNodes.map((item) => ({
                        value: item.node.id,
                        label: `${item.sourceName} · ${item.node.name}`,
                        detail: item.node.type,
                        disabled: Boolean(item.node.blocked_reason),
                      })),
                    ]}
                  />
                </div>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}
