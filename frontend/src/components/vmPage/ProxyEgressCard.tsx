import { RefreshCw, ShieldAlert, ShieldCheck, ShieldQuestion } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, parseAppError, t } from '../../i18n'
import type { Locale, ProxyEgressCheck, ProxyEgressStatus, ProxyEgressVerdict, ProxyExitSnapshot } from '../../types'
import { Button } from '../../ui/controls'
import type { ToastInput } from '../../ui/toast'
import { api, events } from '../../wails'

interface Props {
  locale: Locale
  vmName: string
  disabled?: boolean
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

const MODE_KEYS: Record<string, I18nKey> = {
  enforce: 'proxyEgressModeEnforce',
  audit: 'proxyEgressModeAudit',
  off: 'proxyEgressModeOff',
}

const CHECK_LABEL_KEYS: Record<string, I18nKey> = {
  proxy_egress: 'proxyEgressCheckProxy',
  policy_country: 'proxyEgressCheckCountry',
  policy_ip_pin: 'proxyEgressCheckPin',
  drift_48h: 'proxyEgressCheckDrift',
  probe_dns: 'proxyEgressCheckDNS',
  killswitch_ipv6: 'proxyEgressCheckIPv6',
  killswitch_stun: 'proxyEgressCheckSTUN',
}

const VERDICT_LABEL_KEYS: Record<ProxyEgressVerdict, I18nKey> = {
  pass: 'proxyEgressVerdictPass',
  fail: 'proxyEgressVerdictFail',
  unknown: 'proxyEgressVerdictUnknown',
}

const VERDICT_STATUS_CLASS: Record<ProxyEgressVerdict, string> = {
  pass: 'conn-status is-ok',
  fail: 'conn-status is-warn',
  unknown: 'conn-status',
}

function formatExitLine(snap: ProxyExitSnapshot | null | undefined, emptyText: string): string {
  if (!snap?.ip) return emptyText
  const parts = [snap.ip]
  const geo = [snap.country, snap.region || snap.city].filter(Boolean).join(' / ')
  if (geo) parts.push(geo)
  if (snap.org || snap.asn) parts.push(snap.org || snap.asn || '')
  if (snap.timezone) parts.push(snap.timezone)
  return parts.filter(Boolean).join(' · ')
}

export const ProxyEgressCard: React.FC<Props> = ({
  locale,
  vmName,
  disabled = false,
  onToast,
  onError,
}) => {
  const tr = (key: I18nKey, vars?: Record<string, string | number>) => t(locale, key, vars)
  const [status, setStatus] = useState<ProxyEgressStatus | null>(null)
  const [busyAction, setBusyAction] = useState<'check' | 'approve' | null>(null)
  const [loadError, setLoadError] = useState('')

  useEffect(() => {
    let live = true
    const pull = () => {
      api.GetVMProxyEgressStatus(vmName)
        .then((next) => {
          if (live) {
            setStatus(next)
            setLoadError('')
          }
        })
        .catch((e) => {
          console.warn('[egress] GetVMProxyEgressStatus failed:', e)
          if (live) setLoadError(parseAppError(e).summary)
        })
    }
    pull()
    const unsub = events.onProxyEgressUpdated((payload) => {
      if (payload?.vm?.trim().toLowerCase() === vmName.trim().toLowerCase()) pull()
    })
    return () => {
      live = false
      unsub()
    }
  }, [vmName])

  const handleCheck = async () => {
    if (disabled || busyAction) return
    setBusyAction('check')
    try {
      const next = await api.CheckVMProxyEgress(vmName)
      setStatus(next)
      setLoadError('')
      onToast({
        kind: next.lease_open ? 'ok' : 'warning',
        title: tr(next.lease_open ? 'proxyEgressToastPassed' : 'proxyEgressToastBlocked'),
      })
    } catch (e) {
      console.warn('[egress] CheckVMProxyEgress failed:', e)
      const msg = parseAppError(e).summary
      setLoadError(msg)
      onError(tr('proxyEgressTitle'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const handleApprove = async () => {
    if (disabled || busyAction) return
    setBusyAction('approve')
    try {
      const next = await api.ApproveVMProxyExit(vmName)
      setStatus(next)
      setLoadError('')
      onToast({ kind: 'ok', title: tr('proxyEgressToastApproved') })
    } catch (e) {
      console.warn('[egress] ApproveVMProxyExit failed:', e)
      const msg = parseAppError(e).summary
      setLoadError(msg)
      onError(tr('proxyEgressApproveExit'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const leaseOpen = status?.lease_open ?? true
  const modeKey = MODE_KEYS[status?.gate_mode ?? 'enforce'] ?? 'proxyEgressModeEnforce'
  const pillClass = !status
    ? 'conn-status'
    : !leaseOpen || status.overall === 'fail'
      ? 'conn-status is-warn'
      : status.overall === 'pass'
        ? 'conn-status is-ok'
        : 'conn-status'
  const pillText = !status
    ? tr('proxyEgressStatusUnknown')
    : !leaseOpen
      ? tr('proxyEgressLeaseBlocked')
      : status.overall === 'unknown'
        ? tr('proxyEgressStatusUnknown')
        : tr('proxyEgressLeaseOpen')

  const checks: ProxyEgressCheck[] = status?.checks ?? []
  const regionsCount = status?.countries_48h?.length ?? 0

  return (
    <div className="insp-field-block has-sep">
      <div className="insp-row">
        <div className="insp-dns-head">
          <span className="insp-field-label">{tr('proxyEgressTitle')}</span>
          <span className={pillClass}>
            <span className="conn-status-dot" aria-hidden="true" />
            {pillText} · {tr(modeKey)}
          </span>
        </div>
        <div className="insp-commit-actions">
          {status?.needs_approval && (
            <Button
              variant="primary"
              busy={busyAction === 'approve'}
              disabled={disabled || busyAction !== null}
              onClick={() => void handleApprove()}
            >
              {tr('proxyEgressApproveExit')}
            </Button>
          )}
          <Button
            variant="ghost"
            busy={busyAction === 'check'}
            disabled={disabled || busyAction !== null}
            icon={<RefreshCw size={12} />}
            onClick={() => void handleCheck()}
          >
            {tr('proxyEgressCheckNow')}
          </Button>
        </div>
      </div>

      <span className="insp-field-hint">
        {tr('proxyEgressExitLabel')}: {formatExitLine(status?.snapshot, tr('proxyEgressExitNone'))}
      </span>
      <span className="insp-field-hint">
        {tr('proxyEgressPinnedLabel')}: {status?.pinned_ip || tr('proxyEgressPinnedNone')} · {tr('proxyEgressHistoryLabel')}:{' '}
        {tr('proxyEgressHistoryValue', { ips: status?.distinct_ips_48h ?? 0, countries: regionsCount })}
      </span>

      {checks.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', marginTop: '4px' }}>
          {checks.map((c) => {
            const labelKey = CHECK_LABEL_KEYS[c.id]
            const Icon = c.verdict === 'pass' ? ShieldCheck : c.verdict === 'fail' ? ShieldAlert : ShieldQuestion
            return (
              <div key={c.id} className="insp-row" style={{ minHeight: '22px' }}>
                <span className="insp-field-hint" style={{ display: 'inline-flex', alignItems: 'center', gap: '6px' }}>
                  <Icon size={12} aria-hidden="true" />
                  <span>{labelKey ? tr(labelKey) : c.id}</span>
                  {c.detail && <span style={{ opacity: 0.78 }}>({c.detail})</span>}
                </span>
                <span className={VERDICT_STATUS_CLASS[c.verdict]}>
                  <span className="conn-status-dot" aria-hidden="true" />
                  {tr(VERDICT_LABEL_KEYS[c.verdict])}
                </span>
              </div>
            )
          })}
        </div>
      )}

      {status && (!status.lease_open || status.overall === 'fail') && (
        <div className="notice notice-error" role="alert">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <div className="notice-text">
              <span className="notice-title">
                {tr('proxyEgressBlockedHint', { reason: status.lease_revoked_reason || status.overall })}
              </span>
              {status.needs_approval && (
                <span className="notice-sub">{tr('proxyEgressApproveHint')}</span>
              )}
            </div>
          </div>
        </div>
      )}

      {loadError && (
        <div className="notice notice-warn" role="status">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <span className="notice-text">{loadError}</span>
          </div>
        </div>
      )}
    </div>
  )
}
