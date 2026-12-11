import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyStatus, ManagedProxyVMRoute } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { PopupSelect } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api, events } from '../../wails'
import { nodeHop } from '../proxy/proxyRoute'

interface Props {
  locale: Locale
  vmName: string
  disabled?: boolean
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const VMManagedProxyRow: React.FC<Props> = ({
  locale,
  vmName,
  disabled = false,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [status, setStatus] = useState<ManagedProxyStatus | null>(null)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    let live = true
    const pull = () => {
      api.GetManagedProxyStatus()
        .then((next) => {
          if (live) setStatus(next)
        })
        .catch((e) => {
          console.warn('[proxy] GetManagedProxyStatus failed:', e)
        })
    }
    pull()
    const unsub = events.onProxyUpdated(pull)
    return () => {
      live = false
      unsub()
    }
  }, [vmName])

  const allNodes = (status?.sources ?? []).flatMap((src) =>
    (src.nodes ?? []).map((n) => ({ id: n.id, label: `${n.name} (${n.type})`, blocked: Boolean(n.blocked_reason) })),
  )
  const nodeNameByID = new Map(allNodes.map((n) => [n.id, n.label]))

  const vmKey = vmName.trim().toLowerCase()
  const vmRoute: ManagedProxyVMRoute | undefined = status?.vm_routes?.[vmKey]
  const currentValue = vmRoute?.selected ?? ''

  const options = [
    { value: '', label: tr('mpVMFollowGlobal') },
    ...allNodes.filter((n) => !n.blocked).map((n) => ({ value: n.id, label: n.label })),
  ]
  if (currentValue && !options.some((o) => o.value === currentValue)) {
    options.push({ value: currentValue, label: nodeNameByID.get(currentValue) || currentValue })
  }

  const handleChange = async (nextID: string) => {
    if (disabled || saving) return
    setSaving(true)
    try {
      const res = await api.SetVMManagedProxyRoute(vmName, nextID ? { hops: [nodeHop(nextID, true)] } : { clear: true })
      if (res.status) setStatus(res.status)
      onToast({ kind: 'ok', title: tr('mpVMRouteSaved', { name: vmName }) })
    } catch (e) {
      onError(tr('mpRowLabel'), e)
    } finally {
      setSaving(false)
    }
  }

  const globalTarget = (status?.selected && nodeNameByID.get(status.selected)) || status?.selected || '—'
  const vmTarget = (currentValue && nodeNameByID.get(currentValue)) || currentValue

  return (
    <div className="insp-field-block has-sep">
      <div className="insp-row">
        <span className="insp-field-label">{tr('mpRowLabel')}</span>
        <PopupSelect
          label={tr('mpRowLabel')}
          value={currentValue}
          options={options}
          disabled={disabled || saving || !status?.core_available || allNodes.length === 0}
          onChange={(v) => void handleChange(v)}
        />
      </div>
      <div className="insp-field-hint">
        {!status?.active && !vmTarget
          ? tr('mpRowCoreStopped')
          : vmTarget
            ? tr('mpRowDedicatedActive', { target: vmTarget })
            : tr('mpRowFollowing', { target: globalTarget })}
        {status?.running && status.endpoint ? tr('mpRowEndpointHint', { endpoint: status.endpoint }) : ''}
      </div>
    </div>
  )
}
