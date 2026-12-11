import { Activity, PauseCircle, Play, Power, RefreshCw } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type {
  ManagedProxyConnection,
  ManagedProxyConnectionsSnapshot,
  ManagedProxyRuntimeDetails,
  ManagedProxyStatus,
} from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import { Switch } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'

interface Props {
  locale: Locale
  status: ManagedProxyStatus | null
  onUpdated: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

function fmtTraffic(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let val = bytes
  let idx = 0
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx += 1
  }
  return `${val >= 10 || idx === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[idx]}`
}

export const ProxyDiagnosticsTab: React.FC<Props> = ({
  locale,
  status,
  onUpdated,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [details, setDetails] = useState<ManagedProxyRuntimeDetails | null>(null)
  const [loading, setLoading] = useState(false)
  const [stopping, setStopping] = useState<'stop' | 'deactivate' | null>(null)
  const [starting, setStarting] = useState(false)
  const [autoPort, setAutoPort] = useState(status?.auto_port ?? true)
  const [portInput, setPortInput] = useState(String(status?.port || 17896))
  const [bindIface, setBindIface] = useState(status?.bind_physical_interface ?? false)
  const [savingNet, setSavingNet] = useState(false)

  useEffect(() => {
    setAutoPort(status?.auto_port ?? true)
    if (status?.port) setPortInput(String(status.port))
    setBindIface(status?.bind_physical_interface ?? false)
  }, [status?.auto_port, status?.port, status?.bind_physical_interface])

  const loadDetails = async () => {
    setLoading(true)
    try {
      const next = await api.GetManagedProxyRuntimeDetails()
      setDetails(next)
    } catch (e) {
      onError(tr('mpDiagRefreshBtn'), e)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void loadDetails()
  }, [status?.revision, status?.running])

  const handleStop = async (deactivate: boolean) => {
    if (stopping) return
    setStopping(deactivate ? 'deactivate' : 'stop')
    try {
      const res = await api.StopManagedProxyCore(deactivate)
      onToast({ kind: 'ok', title: tr(deactivate ? 'mpDiagDeactivatedToast' : 'mpDiagCoreStoppedToast') })
      onUpdated(res.status)
    } catch (e) {
      onError(tr(deactivate ? 'mpDiagDeactivate' : 'mpDiagStopCore'), e)
    } finally {
      setStopping(null)
    }
  }

  const handleStartCore = async () => {
    if (starting) return
    setStarting(true)
    try {
      const parsedPort = autoPort ? undefined : Number(portInput)
      if (status?.selected) {
        const hops = status.route_hops?.length
          ? status.route_hops.map((h) => (h.relay ? { relay: h.relay } : { node_id: h.node_id, direct: h.direct }))
          : undefined
        const res = await api.ApplyManagedProxyRoute({
          hops,
          node_ids: hops ? undefined : status.chain?.length ? status.chain : [status.selected],
          auto_port: autoPort,
          port: parsedPort,
          bind_physical_interface: bindIface,
        })
        onToast({ kind: 'ok', title: tr('mpDiagCoreStartedToast') })
        onUpdated(res.status)
      } else {
        const vmEntry = Object.entries(status?.vm_routes ?? {})[0]
        if (vmEntry) {
          const [vmName, vr] = vmEntry
          const res = await api.SetVMManagedProxyRoute(vmName, {
            hops: vr.route_hops,
            node_ids: vr.route_hops?.length ? undefined : vr.chain?.length ? vr.chain : vr.selected ? [vr.selected] : undefined,
          })
          onToast({ kind: 'ok', title: tr('mpDiagCoreStartedToast') })
          onUpdated(res.status)
        }
      }
    } catch (e) {
      onError(tr('mpDiagStartCore'), e)
    } finally {
      setStarting(false)
    }
  }

  const handleApplyListener = async () => {
    if (!status?.selected || savingNet) return
    setSavingNet(true)
    try {
      const parsedPort = autoPort ? undefined : Number(portInput)
      const hops = status.route_hops?.length
        ? status.route_hops.map((h) => (h.relay ? { relay: h.relay } : { node_id: h.node_id, direct: h.direct }))
        : undefined
      const res = await api.ApplyManagedProxyRoute({
        hops,
        node_ids: hops ? undefined : status.chain?.length ? status.chain : [status.selected],
        auto_port: autoPort,
        port: parsedPort,
        bind_physical_interface: bindIface,
      })
      onToast({ kind: 'ok', title: tr('mpRouteAppliedToast') })
      onUpdated(res.status)
    } catch (e) {
      onError(tr('mpApplyRoute'), e)
    } finally {
      setSavingNet(false)
    }
  }

  const canStartCore = !status?.running && Boolean(status?.core_available) && (Boolean(status?.selected) || Object.keys(status?.vm_routes ?? {}).length > 0)

  const snap: ManagedProxyConnectionsSnapshot = details?.connections ?? {
    upload_total: 0,
    download_total: 0,
    connections: [],
  }
  const conns: ManagedProxyConnection[] = snap.connections ?? []
  const logs = details?.logs ?? []

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
      <section className="mp-panel">
        <div className="mp-panel-head">
          <div className="mp-panel-title">
            <Activity size={15} aria-hidden="true" />
            <span>{tr('mpDiagPortTitle')}</span>
          </div>
          <div className="mp-toolbar">
            {canStartCore && (
              <Button
                variant="primary"
                busy={starting}
                disabled={stopping !== null}
                icon={<Play size={13} />}
                onClick={() => void handleStartCore()}
              >
                {tr('mpDiagStartCore')}
              </Button>
            )}
            <Button
              variant="secondary"
              busy={stopping === 'stop'}
              disabled={stopping !== null || !status?.running}
              icon={<PauseCircle size={13} />}
              onClick={() => void handleStop(false)}
            >
              {tr('mpDiagStopCore')}
            </Button>
            <Button
              variant="danger-outline"
              busy={stopping === 'deactivate'}
              disabled={stopping !== null || !status?.active}
              icon={<Power size={13} />}
              onClick={() => void handleStop(true)}
            >
              {tr('mpDiagDeactivate')}
            </Button>
          </div>
        </div>

        <div className="mp-toolbar">
          <label className="mp-check-row">
            <input type="checkbox" checked={autoPort} onChange={(e) => setAutoPort(e.target.checked)} />
            <span>{tr('mpDiagAutoPort')}</span>
          </label>
          {!autoPort && (
            <label className="mp-check-row">
              <span>{tr('mpDiagFixedPort')}</span>
              <input
                className="mp-input mp-port-input"
                type="number"
                min={1024}
                max={65535}
                value={portInput}
                onChange={(e) => setPortInput(e.target.value)}
              />
            </label>
          )}
        </div>

        <div className="mp-panel-head">
          <Switch checked={bindIface} onChange={setBindIface} label={tr('mpDiagBindIface')} />
          <span className="mp-field-label" style={{ flex: 1 }}>
            {tr('mpDiagBindIface')}
            {details?.bound_interface ? ` (${details.bound_interface})` : ''}
          </span>
          <Button
            variant="primary"
            busy={savingNet}
            disabled={!status?.selected}
            onClick={() => void handleApplyListener()}
          >
            {tr('mpSave')}
          </Button>
        </div>
      </section>

      <section className="mp-panel">
        <div className="mp-panel-head">
          <div className="mp-panel-title">
            <span>{tr('mpDiagTrafficTitle')}</span>
            <span className="mp-pill">↑ {fmtTraffic(snap.upload_total)}</span>
            <span className="mp-pill">↓ {fmtTraffic(snap.download_total)}</span>
          </div>
          <Button variant="ghost" busy={loading} icon={<RefreshCw size={13} />} onClick={() => void loadDetails()}>
            {tr('mpDiagRefreshBtn')}
          </Button>
        </div>

        {conns.length === 0 ? (
          <div className="mp-muted">{tr('mpDiagConnsEmpty')}</div>
        ) : (
          <div style={{ overflowX: 'auto' }}>
            <table className="mp-table">
              <thead>
                <tr>
                  <th>Host</th>
                  <th>Network</th>
                  <th>↑</th>
                  <th>↓</th>
                </tr>
              </thead>
              <tbody>
                {conns.slice(0, 30).map((c) => (
                  <tr key={c.id}>
                    <td>{c.host}:{c.port}</td>
                    <td>{c.network}</td>
                    <td>{fmtTraffic(c.upload)}</td>
                    <td>{fmtTraffic(c.download)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="mp-panel">
        <div className="mp-panel-title">{tr('mpDiagLogsTitle')}</div>
        {details?.last_error && <div className="notice notice-error">{details.last_error}</div>}
        {logs.length === 0 ? (
          <div className="mp-muted">{tr('mpDiagLogsEmpty')}</div>
        ) : (
          <pre className="mp-log-box">{logs.join('\n')}</pre>
        )}
      </section>
    </div>
  )
}
