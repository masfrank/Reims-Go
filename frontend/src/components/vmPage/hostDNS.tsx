import { Copy, Keyboard } from 'lucide-react'
import React, { useEffect, useRef, useState } from 'react'
import { I18nKey, parseAppError, t } from '../../i18n'
import { Locale, VMBusyAction, VMDetail } from '../../types'
import { api } from '../../wails'
import { IconButton } from '../../ui/controls'
import { Switch } from '../../ui/settings'

const HOST_DNS_APPLY_CMD = 'sh /Volumes/REIMSTOOLS/Apply-Host-DNS.command'
const HOST_DNS_DISABLE_CMD = 'sh /Volumes/REIMSTOOLS/Disable-Host-DNS.command'

interface Options {
  locale: Locale
  driverID: string
  name: string
  state: string
  detail: VMDetail | null
  /** Whether the VM can use the host's DNS at all. */
  available: boolean
  /** Guest Tools settings cannot change in the VM's current state. */
  locked: boolean
  onToast: (title: string) => void
  onError: (title: string, e: unknown) => void
}

/** Per-VM host DNS proxy state (host_dns_flow.go). */
export function useHostDNS({ locale, driverID, name, state, detail, available, locked, onToast, onError }: Options) {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const running = state === 'running'
  const [hostDNS, setHostDNS] = useState<{
    host_dns_enabled: boolean
    host_dns_active: boolean
    host_dns_config_stale: boolean
    host_dns_reported: boolean
  } | null>(null)
  const [hostDNSLoadErr, setHostDNSLoadErr] = useState('')
  const [hostDNSBusy, setHostDNSBusy] = useState(false)
  const hostDNSWriteSeq = useRef(0)
  useEffect(() => {
    hostDNSWriteSeq.current += 1
    setHostDNS(null)
    setHostDNSLoadErr('')
    setHostDNSBusy(false)
  }, [driverID, name])
  useEffect(() => {
    if (!available) {
      setHostDNS(null)
      setHostDNSLoadErr('')
      return
    }
    let live = true
    const pull = (force = false) => {
      if (!force && document.hidden) return
      const seq = hostDNSWriteSeq.current
      api.GetGuestToolsHostDNS(name)
        .then((s) => {
          if (live && seq === hostDNSWriteSeq.current) {
            setHostDNS(s)
            setHostDNSLoadErr('')
          }
        })
        .catch((e) => {
          console.warn('[vm] GetGuestToolsHostDNS failed:', e)
          if (live && seq === hostDNSWriteSeq.current) {
            setHostDNSLoadErr(parseAppError(e).summary)
          }
        })
    }
    pull(true)
    const onVisible = () => {
      if (!document.hidden) pull(true)
    }
    document.addEventListener('visibilitychange', onVisible)
    const timer = running ? window.setInterval(() => pull(false), 5000) : undefined
    return () => {
      live = false
      document.removeEventListener('visibilitychange', onVisible)
      if (timer) window.clearInterval(timer)
    }
  }, [driverID, name, available, running, state, detail?.guest_tools_connected, detail?.guest_tools_attached])

  const handleToggleHostDNS = async (enabled: boolean) => {
    if (hostDNSBusy || locked || !available || hostDNS === null) return
    const writeSeq = ++hostDNSWriteSeq.current
    setHostDNSBusy(true)
    try {
      await api.SetGuestToolsHostDNS(name, enabled)
      onToast(tr(enabled ? 'toastHostDNSOn' : 'toastHostDNSOff'))
      try {
        const next = await api.GetGuestToolsHostDNS(name)
        if (writeSeq === hostDNSWriteSeq.current) {
          setHostDNS(next)
          setHostDNSLoadErr('')
        }
      } catch (e) {
        console.warn('[vm] GetGuestToolsHostDNS after toggle failed:', e)
        if (writeSeq === hostDNSWriteSeq.current) {
          setHostDNS((prev) => ({
            host_dns_enabled: enabled,
            host_dns_active: prev?.host_dns_active ?? false,
            host_dns_config_stale: prev?.host_dns_config_stale ?? false,
            host_dns_reported: prev?.host_dns_reported ?? false,
          }))
        }
      }
    } catch (e) {
      onError(tr('failGuestTools'), e)
    } finally {
      if (writeSeq === hostDNSWriteSeq.current) setHostDNSBusy(false)
    }
  }

  return { hostDNS, hostDNSLoadErr, hostDNSBusy, handleToggleHostDNS, locked }
}

interface RowsProps {
  locale: Locale
  detail: VMDetail
  running: boolean
  busyAction?: VMBusyAction
  state: ReturnType<typeof useHostDNS>
  proxyIsolated?: boolean
  onCopy: (text: string) => void
  onTypeText: (text: string) => void
}

export const HostDNSRows: React.FC<RowsProps> = ({ locale, detail, running, busyAction, state, proxyIsolated = false, onCopy, onTypeText }) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const { hostDNS, hostDNSLoadErr, hostDNSBusy, handleToggleHostDNS, locked } = state
  const busy = busyAction !== undefined
  const dnsEnabled = hostDNS?.host_dns_enabled ?? false
  const dnsActive = hostDNS?.host_dns_active ?? false
  const dnsStale = hostDNS?.host_dns_config_stale ?? false
  const dnsReported = hostDNS?.host_dns_reported ?? false
  const toolsAttached = !!detail.guest_tools_attached
  const disableCmd = toolsAttached
    ? HOST_DNS_DISABLE_CMD
    : 'sh /private/etc/reims-host-dns/Disable-Host-DNS.command'
  const showApplySub = dnsEnabled && (dnsStale || !dnsActive)
  const showDisableSub = dnsActive || dnsStale || (dnsEnabled && running && !dnsReported)

  let dnsStatus: React.ReactNode
  if (proxyIsolated && !dnsEnabled) {
    dnsStatus = (
      <span className="conn-meta" title={tr('networkProxyHostDNSDisabled')}>
        {tr('networkProxyHostDNSDisabled')}
      </span>
    )
  } else if (hostDNSLoadErr && hostDNS === null) {
    dnsStatus = <span className="conn-meta danger-text">{hostDNSLoadErr}</span>
  } else if (dnsEnabled && dnsReported && dnsStale) {
    dnsStatus = (
      <span className="conn-status is-warn">
        <span className="conn-status-dot" aria-hidden="true" />
        {tr('hostDNSStatusStale')}
      </span>
    )
  } else if (dnsEnabled && dnsReported && dnsActive) {
    dnsStatus = (
      <span className="conn-status is-ok">
        <span className="conn-status-dot" aria-hidden="true" />
        {tr('hostDNSStatusActive')}
      </span>
    )
  } else if (dnsEnabled) {
    dnsStatus = (
      <span className="conn-status">
        <span className="conn-status-dot" aria-hidden="true" />
        {tr('hostDNSStatusPending')}
      </span>
    )
  } else if (dnsReported && (dnsActive || dnsStale)) {
    dnsStatus = (
      <span className="conn-status is-warn">
        <span className="conn-status-dot" aria-hidden="true" />
        {tr('hostDNSStatusStillActive')}
      </span>
    )
  } else {
    dnsStatus = (
      <span className="conn-meta" title={tr('hostDNSOffHint')}>
        {tr('hostDNSOffHint')}
      </span>
    )
  }

  return (
    <>
      <div className="insp-row has-sep">
        <div className="insp-dns-head">
          <span className="insp-field-label">{tr('guestToolsHostDNS')}</span>
          {dnsStatus}
        </div>
        <Switch
          label={tr('guestToolsHostDNS')}
          checked={dnsEnabled}
          disabled={proxyIsolated || busy || locked || hostDNSBusy || hostDNS === null || (dnsEnabled && (dnsActive || dnsStale))}
          onChange={(checked) => void handleToggleHostDNS(checked)}
        />
      </div>
      {showApplySub && (
        <div className="insp-field-block has-sep insp-dns-sub">
          <span className="insp-field-hint">
            {tr(!toolsAttached ? 'hostDNSAttachHint' : dnsStale ? 'hostDNSStaleHint' : 'hostDNSApplyHint')}
          </span>
          {toolsAttached && (
            <div className="ssh-pill">
              <code title={HOST_DNS_APPLY_CMD}>{HOST_DNS_APPLY_CMD}</code>
              <IconButton small label={tr('copy')} icon={<Copy size={13} />} onClick={() => onCopy(HOST_DNS_APPLY_CMD)} />
              {running && (
                <IconButton small label={tr('typeIntoVM')} icon={<Keyboard size={13} />} busy={busyAction === 'type'} disabled={busy} onClick={() => onTypeText(HOST_DNS_APPLY_CMD)} />
              )}
            </div>
          )}
        </div>
      )}
      {showDisableSub && (
        <div className="insp-field-block has-sep insp-dns-sub">
          <span className="insp-field-hint">{tr('hostDNSDisableCmdHint')}</span>
          <div className="ssh-pill">
            <code title={disableCmd}>{disableCmd}</code>
            <IconButton small label={tr('copy')} icon={<Copy size={13} />} onClick={() => onCopy(disableCmd)} />
            {running && (
              <IconButton small label={tr('typeIntoVM')} icon={<Keyboard size={13} />} busy={busyAction === 'type'} disabled={busy} onClick={() => onTypeText(disableCmd)} />
            )}
          </div>
        </div>
      )}
    </>
  )
}
