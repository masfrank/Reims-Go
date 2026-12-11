import { Copy, ExternalLink, Globe, ShieldCheck, ShieldAlert } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, parseAppError, t } from '../../i18n'
import type { ManagedProxyExitResult, ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import { api, events } from '../../wails'

interface Props {
  locale: Locale
  onOpenProxy?: () => void
}

export const ProxyPluginStatusBanner: React.FC<Props> = ({ locale, onOpenProxy }) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [status, setStatus] = useState<ManagedProxyStatus | null>(null)
  const [probing, setProbing] = useState(false)
  const [exitResult, setExitResult] = useState<ManagedProxyExitResult | null>(null)
  const [probeErr, setProbeErr] = useState('')
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    let live = true
    const pull = () => {
      api.GetManagedProxyStatus()
        .then((next) => {
          if (live) setStatus(next)
        })
        .catch((e) => {
          console.warn('[proxy-plugin-banner] status fetch failed:', e)
        })
    }
    pull()
    const unsub = events.onProxyUpdated(pull)
    return () => {
      live = false
      unsub()
    }
  }, [])

  useEffect(() => {
    setExitResult(null)
    setProbeErr('')
  }, [status?.revision])

  const stateLabel = status?.running
    ? tr('mpStateRunning')
    : status?.active
      ? tr('mpStateStopped')
      : tr('mpStateInactive')

  const endpoint = status?.endpoint || (status?.port ? `127.0.0.1:${status.port}` : '—')

  const handleCopy = async () => {
    if (!endpoint || endpoint === '—') return
    try {
      await navigator.clipboard.writeText(endpoint)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    } catch (e) {
      console.warn('[proxy-plugin-banner] clipboard write failed:', e)
    }
  }

  const handleProbeExit = async () => {
    if (probing || !status?.running) return
    setProbing(true)
    setProbeErr('')
    try {
      const res = await api.ProbeManagedProxyExit('')
      setExitResult(res)
    } catch (e) {
      setExitResult(null)
      setProbeErr(parseAppError(e).summary)
    } finally {
      setProbing(false)
    }
  }

  const exitGeo = [exitResult?.country, exitResult?.region || exitResult?.city].filter(Boolean).join(' / ')
  const exitParts = [exitResult?.ip, exitGeo, exitResult?.org || exitResult?.asn, exitResult?.timezone].filter(Boolean)

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', marginBottom: '6px' }}>
      <div className="mp-core-banner">
        <div className="mp-core-info">
          <div className="mp-core-icon" aria-hidden="true">
            {status?.running ? <ShieldCheck size={18} /> : <ShieldAlert size={18} />}
          </div>
          <div style={{ minWidth: 0, flex: 1 }}>
            <div className="mp-core-title" style={{ display: 'flex', alignItems: 'center', gap: '6px', flexWrap: 'wrap' }}>
              <span>{tr('mpPluginBannerEndpoint')}:</span>
              <span className="mono">{endpoint}</span>
              <span className={`mp-pill${status?.running ? ' is-ok' : ''}`}>{stateLabel}</span>
            </div>
            <div className="mp-core-sub">{tr('mpPluginBannerHint')}</div>
          </div>
        </div>
        <div className="mp-toolbar">
          {endpoint !== '—' && (
            <Button variant="ghost" icon={<Copy size={13} />} onClick={() => void handleCopy()}>
              {copied ? tr('mpEndpointCopied') : 'SOCKS5/HTTP'}
            </Button>
          )}
          <Button
            variant="secondary"
            busy={probing}
            disabled={!status?.running}
            icon={<Globe size={13} />}
            onClick={() => void handleProbeExit()}
          >
            {tr('mpProbeExitBtn')}
          </Button>
          {onOpenProxy && (
            <Button variant="primary" icon={<ExternalLink size={13} />} onClick={onOpenProxy}>
              {tr('mpPluginOpenManagedProxy')}
            </Button>
          )}
        </div>
      </div>

      {exitResult && (
        <div className="notice notice-ok">
          <Globe size={14} className="notice-icon" aria-hidden="true" />
          <div className="notice-text">
            <span className="notice-title">{tr('mpExitResultTitle')}: {exitParts.join(' · ')}</span>
          </div>
        </div>
      )}
      {probeErr && (
        <div className="notice notice-error" role="alert">
          <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
          <div className="notice-text">
            <span className="notice-title">{probeErr}</span>
          </div>
        </div>
      )}
    </div>
  )
}
