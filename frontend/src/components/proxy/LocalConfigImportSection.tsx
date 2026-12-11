import { FolderSearch, Import, RefreshCw } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { LocalProxyConfig, ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'

interface Props {
  locale: Locale
  coreAvailable: boolean
  onImported: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const LocalConfigImportSection: React.FC<Props> = ({
  locale,
  coreAvailable,
  onImported,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [scanning, setScanning] = useState(false)
  const [scanned, setScanned] = useState(false)
  const [configs, setConfigs] = useState<LocalProxyConfig[]>([])
  const [importingId, setImportingId] = useState('')

  const handleScan = async () => {
    if (scanning) return
    setScanning(true)
    try {
      const list = await api.DiscoverLocalProxyConfigs()
      setConfigs(list ?? [])
      setScanned(true)
    } catch (e) {
      onError(tr('mpLocalScan'), e)
    } finally {
      setScanning(false)
    }
  }

  const handleImport = async (cfg: LocalProxyConfig) => {
    if (importingId) return
    setImportingId(cfg.id)
    try {
      const res = await api.ImportLocalProxyConfig(cfg.id)
      onToast({ kind: 'ok', title: tr('mpLocalImportedToast', { name: `${cfg.client} · ${cfg.name}` }) })
      onImported(res.status)
    } catch (e) {
      onError(tr('mpLocalImportBtn'), e)
    } finally {
      setImportingId('')
    }
  }

  return (
    <section className="mp-panel">
      <div className="mp-panel-head">
        <div>
          <div className="mp-panel-title">
            <FolderSearch size={15} aria-hidden="true" />
            <span>{tr('mpLocalTitle')}</span>
          </div>
          <div className="mp-muted">{tr('mpLocalDesc')}</div>
        </div>
        <Button
          variant="secondary"
          busy={scanning}
          icon={<RefreshCw size={13} />}
          onClick={() => void handleScan()}
        >
          {tr('mpLocalScan')}
        </Button>
      </div>

      {scanned && configs.length === 0 && (
        <div className="mp-muted">{tr('mpLocalEmpty')}</div>
      )}

      {configs.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
          {configs.map((cfg) => (
            <div key={cfg.id} className="mp-source-card">
              <div className="mp-panel-head">
                <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', minWidth: 0 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
                    <span className="mp-node-name">{cfg.client} · {cfg.name}</span>
                    {cfg.current && <span className="mp-pill is-accent">{tr('mpLocalCurrent')}</span>}
                    {cfg.nodes > 0 && <span className="mp-pill is-ok">{tr('mpLocalNodes', { n: cfg.nodes })}</span>}
                    {cfg.skipped > 0 && <span className="mp-pill is-warn">{tr('mpLocalSkipped', { n: cfg.skipped })}</span>}
                  </div>
                  {cfg.warning && <div className="mp-muted">{cfg.warning}</div>}
                  {cfg.error && <div className="mp-pill is-err">{cfg.error}</div>}
                </div>
                <Button
                  variant="primary"
                  disabled={!coreAvailable || Boolean(cfg.error) || importingId !== ''}
                  busy={importingId === cfg.id}
                  icon={<Import size={13} />}
                  onClick={() => void handleImport(cfg)}
                >
                  {tr('mpLocalImportBtn')}
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
