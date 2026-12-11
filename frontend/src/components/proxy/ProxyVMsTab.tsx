import { Shield } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyStatus, ManagedProxyVMRoute } from '../../lib/managedProxyTypes'
import type { Locale, VMListItem } from '../../types'
import { PopupSelect } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'
import type { NodeWithSource } from './proxyRegion'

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

  const handleAssign = async (vmName: string, nodeId: string) => {
    if (busyVM) return
    setBusyVM(vmName)
    try {
      const res = await api.SetVMManagedProxyRoute(vmName, nodeId ? { node_id: nodeId } : { clear: true })
      onToast({ kind: 'ok', title: tr('mpVMRouteSaved', { name: vmName }) })
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpTabVMs'), e)
    } finally {
      setBusyVM('')
    }
  }

  return (
    <section className="mp-panel">
      <div className="mp-panel-title">
        <Shield size={15} aria-hidden="true" />
        <span>{tr('mpTabVMs')}</span>
      </div>
      <div className="mp-muted">{tr('mpVMTabDesc')}</div>

      {vms.length === 0 ? (
        <div className="mp-muted">{tr('mpVMNoVMs')}</div>
      ) : (
        <div>
          {vms.map((vm) => {
            const vmKey = vm.name.trim().toLowerCase()
            const route: ManagedProxyVMRoute | undefined = status?.vm_routes?.[vmKey]
            const currentId = route?.selected ?? ''
            const label = (vm.driver_id ? displayNames[`${vm.driver_id}:${vm.name}`] : '') || vm.name

            return (
              <div key={`${vm.driver_id}:${vm.name}`} className="mp-vm-row">
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <span className="mp-node-name">{label}</span>
                  <span className={`mp-pill${currentId ? ' is-accent' : ''}`}>
                    {currentId ? tr('mpVMDedicated') : tr('mpVMFollowGlobal')}
                  </span>
                </div>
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
            )
          })}
        </div>
      )}
    </section>
  )
}
