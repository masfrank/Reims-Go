import { Copy, RefreshCw, ShieldAlert, ShieldCheck, ShieldQuestion, SlidersHorizontal } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, parseAppError, t } from '../../i18n'
import type {
  GuestEnvAuditCheck,
  GuestEnvAuditReport,
  GuestEnvRegionProfile,
  GuestEnvTelemetry,
  GuestEnvVerdict,
  Locale,
} from '../../types'
import { Button, IconButton } from '../../ui/controls'
import type { ToastInput } from '../../ui/toast'
import { api, events } from '../../wails'

interface Props {
  locale: Locale
  vmName: string
  disabled?: boolean
  onCopy: (text: string) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

const INSTALL_CMD = 'sh /Volumes/REIMSTOOLS/Install-Reims-Tools.command'

const CHECK_LABEL_KEYS: Record<string, I18nKey> = {
  env_host_tz_isolation: 'guestEnvCheckHostTZIsolation',
  env_timezone: 'guestEnvCheckTimezone',
  env_locale_language: 'guestEnvCheckLocale',
  env_clock_skew: 'guestEnvCheckClockSkew',
  env_fonts_input: 'guestEnvCheckFontsInput',
  env_tool_conflicts: 'guestEnvCheckTools',
  env_var_pollution: 'guestEnvCheckEnvVars',
  env_hostname: 'guestEnvCheckHostname',
}

const VERDICT_LABEL_KEYS: Record<GuestEnvVerdict, I18nKey> = {
  pass: 'guestEnvVerdictPass',
  warn: 'guestEnvVerdictWarn',
  fail: 'guestEnvVerdictFail',
  unknown: 'guestEnvVerdictUnknown',
}

const VERDICT_PILL_CLASS: Record<GuestEnvVerdict, string> = {
  pass: 'conn-status is-ok',
  warn: 'conn-status is-warn',
  fail: 'conn-status is-warn',
  unknown: 'conn-status',
}

function formatTargetProfile(p: GuestEnvRegionProfile | null | undefined, emptyText: string): string {
  if (!p) return emptyText
  const parts = [p.country, p.timezone, p.locale, p.languages?.[0]].filter(Boolean)
  return parts.length > 0 ? parts.join(' · ') : emptyText
}

function formatTelemetrySummary(tel: GuestEnvTelemetry | null | undefined, offlineText: string): string {
  if (!tel) return offlineText
  const parts = [tel.timezone, tel.locale, tel.languages?.[0]].filter(Boolean)
  if (tel.clock_skew_sec !== undefined) parts.push(`${tel.clock_skew_sec >= 0 ? '+' : ''}${tel.clock_skew_sec}s`)
  return parts.length > 0 ? parts.join(' · ') : offlineText
}

export const GuestEnvAuditCard: React.FC<Props> = ({
  locale,
  vmName,
  disabled = false,
  onCopy,
  onToast,
  onError,
}) => {
  const tr = (key: I18nKey, vars?: Record<string, string | number>) => t(locale, key, vars)
  const [report, setReport] = useState<GuestEnvAuditReport | null>(null)
  const [busyAction, setBusyAction] = useState<'audit' | 'sync' | null>(null)
  const [loadError, setLoadError] = useState('')

  useEffect(() => {
    let live = true
    const pull = () => {
      api.GetVMGuestEnvAudit(vmName)
        .then((next) => {
          if (live) {
            setReport(next)
            setLoadError('')
          }
        })
        .catch((e) => {
          console.warn('[guest-env] GetVMGuestEnvAudit failed:', e)
          if (live) setLoadError(parseAppError(e).summary)
        })
    }
    pull()
    const unsub = events.onGuestEnvUpdated((payload) => {
      if (payload?.vm?.trim().toLowerCase() === vmName.trim().toLowerCase()) pull()
    })
    return () => {
      live = false
      unsub()
    }
  }, [vmName])

  const handleRunAudit = async () => {
    if (disabled || busyAction) return
    setBusyAction('audit')
    try {
      const next = await api.RunVMGuestEnvAudit(vmName)
      setReport(next)
      setLoadError('')
      onToast({ kind: next.overall === 'fail' ? 'warning' : 'ok', title: tr('guestEnvToastAuditDone') })
    } catch (e) {
      console.warn('[guest-env] RunVMGuestEnvAudit failed:', e)
      setLoadError(parseAppError(e).summary)
      onError(tr('guestEnvTitle'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const handleSyncEnv = async () => {
    if (disabled || busyAction) return
    setBusyAction('sync')
    try {
      const next = await api.SyncVMGuestEnv(vmName)
      setReport(next)
      setLoadError('')
      onToast({ kind: 'ok', title: tr('guestEnvToastSynced') })
    } catch (e) {
      console.warn('[guest-env] SyncVMGuestEnv failed:', e)
      setLoadError(parseAppError(e).summary)
      onError(tr('guestEnvSyncNow'), e)
    } finally {
      setBusyAction(null)
    }
  }

  const overall: GuestEnvVerdict = report?.overall ?? 'unknown'
  const checks: GuestEnvAuditCheck[] = report?.checks ?? []
  const needsUpgrade = Boolean(
    report?.guest_connected &&
    report.required_agent_version > 0 &&
    report.guest_agent_version < report.required_agent_version,
  )

  return (
    <div className="insp-field-block has-sep">
      <div className="insp-row">
        <div className="insp-dns-head">
          <span className="insp-field-label">{tr('guestEnvTitle')}</span>
          <span className={VERDICT_PILL_CLASS[overall]}>
            <span className="conn-status-dot" aria-hidden="true" />
            {tr(VERDICT_LABEL_KEYS[overall])}
            {report?.drift_detected ? ` · ${tr('guestEnvDriftBadge')}` : ''}
          </span>
        </div>
        <div className="insp-commit-actions">
          <Button
            variant="ghost"
            busy={busyAction === 'sync'}
            disabled={disabled || busyAction !== null}
            icon={<SlidersHorizontal size={12} />}
            onClick={() => void handleSyncEnv()}
          >
            {tr('guestEnvSyncNow')}
          </Button>
          <Button
            variant="ghost"
            busy={busyAction === 'audit'}
            disabled={disabled || busyAction !== null}
            icon={<RefreshCw size={12} />}
            onClick={() => void handleRunAudit()}
          >
            {tr('guestEnvRunAudit')}
          </Button>
        </div>
      </div>

      <span className="insp-field-hint">
        {tr('guestEnvTargetLabel')}: {formatTargetProfile(report?.target_profile, tr('guestEnvTargetNone'))}
      </span>
      <span className="insp-field-hint">
        {tr('guestEnvGuestLabel')}: {formatTelemetrySummary(report?.telemetry, tr('guestEnvGuestOffline'))}
      </span>
      <span className="insp-field-hint">{tr('guestEnvPrivacyNote')}</span>

      {needsUpgrade && report && (
        <div className="notice notice-warn" role="status">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <div className="notice-text">
              <span className="notice-title">
                {tr('guestEnvAgentUpgradeHint', { version: report.required_agent_version })}
              </span>
              <div className="ssh-pill">
                <code title={INSTALL_CMD}>{INSTALL_CMD}</code>
                <IconButton small label={tr('copy')} icon={<Copy size={13} />} onClick={() => onCopy(INSTALL_CMD)} />
              </div>
            </div>
          </div>
        </div>
      )}

      {checks.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', marginTop: '4px' }}>
          {checks.map((c) => {
            const labelKey = CHECK_LABEL_KEYS[c.id]
            const Icon = c.verdict === 'pass' ? ShieldCheck : c.verdict === 'unknown' ? ShieldQuestion : ShieldAlert
            return (
              <div key={c.id} className="insp-row" style={{ minHeight: '22px' }}>
                <span className="insp-field-hint" style={{ display: 'inline-flex', alignItems: 'center', gap: '6px' }}>
                  <Icon size={12} aria-hidden="true" />
                  <span>{labelKey ? tr(labelKey) : c.id}</span>
                  {c.detail && <span style={{ opacity: 0.78 }}>({c.detail})</span>}
                </span>
                <span className={VERDICT_PILL_CLASS[c.verdict]}>
                  <span className="conn-status-dot" aria-hidden="true" />
                  {tr(VERDICT_LABEL_KEYS[c.verdict])}
                </span>
              </div>
            )
          })}
        </div>
      )}

      {loadError && (
        <div className="notice notice-error" role="alert">
          <div className="notice-main">
            <ShieldAlert size={14} className="notice-icon" aria-hidden="true" />
            <span className="notice-text">{loadError}</span>
          </div>
        </div>
      )}
    </div>
  )
}
