import { Download, ExternalLink, RefreshCw, ShieldCheck, ShieldAlert } from 'lucide-react'
import React, { useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale, Task } from '../../types'
import { Button } from '../../ui/controls'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'

interface Props {
  locale: Locale
  status: ManagedProxyStatus | null
  tasks: Task[]
  onOpenSettings: () => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

export const ProxyCoreBanner: React.FC<Props> = ({
  locale,
  status,
  tasks,
  onOpenSettings,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [startingDownload, setStartingDownload] = useState(false)

  const activeTask = tasks.find((tk) => tk.kind === 'proxy-core' && tk.status === 'running')
  const coreReady = Boolean(status?.core_available)
  const coreVer = status?.core_detected_version || status?.core_version || 'v1.19.33'
  const pct = activeTask ? Math.max(0, Math.min(100, Math.round(activeTask.percent))) : 0

  const handleDownload = async () => {
    if (startingDownload || activeTask) return
    setStartingDownload(true)
    try {
      await api.DownloadManagedProxyCore()
      onToast({ kind: 'ok', title: tr('mpCoreDownloadToast') })
    } catch (e) {
      onError(tr('mpCoreDownloadBtn'), e)
    } finally {
      setStartingDownload(false)
    }
  }

  return (
    <section className={`mp-core-banner${coreReady ? '' : ' is-missing'}`}>
      <div className="mp-core-info">
        <div className="mp-core-icon" aria-hidden="true">
          {coreReady ? <ShieldCheck size={18} /> : <ShieldAlert size={18} />}
        </div>
        <div style={{ minWidth: 0, flex: 1 }}>
          <div className="mp-core-title">
            {activeTask
              ? tr('mpCoreDownloading', { pct })
              : coreReady
                ? tr('mpCoreReadyTitle', { ver: coreVer })
                : tr('mpCoreMissingTitle', { ver: coreVer })}
          </div>
          <div className="mp-core-sub">
            {activeTask
              ? (activeTask.step || status?.core_path || '')
              : coreReady
                ? (status?.core_path || '')
                : (status?.core_error || tr('mpCoreMissingHint'))}
          </div>
          {activeTask && (
            <div className="mp-progress-track" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
              <div className="mp-progress-fill" style={{ width: `${pct}%` }} />
            </div>
          )}
        </div>
      </div>
      <div className="mp-toolbar">
        <Button variant="ghost" icon={<ExternalLink size={13} />} onClick={onOpenSettings}>
          {tr('mpCoreMirrorBtn')}
        </Button>
        <Button
          variant={coreReady ? 'secondary' : 'primary'}
          busy={startingDownload || Boolean(activeTask)}
          icon={coreReady ? <RefreshCw size={13} /> : <Download size={13} />}
          onClick={() => void handleDownload()}
        >
          {coreReady ? tr('mpCoreRedownloadBtn') : tr('mpCoreDownloadBtn')}
        </Button>
      </div>
    </section>
  )
}
