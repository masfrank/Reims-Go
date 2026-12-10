import { Check, CircleAlert } from 'lucide-react'
import React, { useEffect, useRef, useState } from 'react'
import '../../i18n/domains/settings.gen'
import { I18nKey, parseAppError, t } from '../../i18n'
import {
  CUSTOM_GITHUB_MIRROR_VALUE,
  GITHUB_MIRROR_PRESETS,
  isPresetGitHubMirrorURL,
  isValidGitHubMirrorURL,
  normalizeGitHubMirrorURL,
} from '../../lib/githubMirror'
import type { Config, Locale } from '../../types'
import { Button } from '../../ui/controls'
import { PopupSelect, Switch } from '../../ui/settings'
import { api } from '../../wails'

type HostDNSMode = 'system' | 'doh'

const DEFAULT_DOH_URL = 'https://dns.alidns.com/dns-query'
const CUSTOM_DOH_VALUE = '__custom__'

const DOH_PRESETS: ReadonlyArray<{ url: string; labelKey: I18nKey; host: string }> = [
  { url: 'https://dns.alidns.com/dns-query', labelKey: 'hostDNSPresetAliDNS', host: 'dns.alidns.com' },
  { url: 'https://doh.pub/dns-query', labelKey: 'hostDNSPresetDNSPod', host: 'doh.pub' },
  { url: 'https://cloudflare-dns.com/dns-query', labelKey: 'hostDNSPresetCloudflare', host: 'cloudflare-dns.com' },
  { url: 'https://dns.google/dns-query', labelKey: 'hostDNSPresetGoogle', host: 'dns.google' },
]

function normalizeHostDNSMode(mode?: string): HostDNSMode {
  return mode === 'doh' ? 'doh' : 'system'
}

function normalizeDoHURL(url?: string): string {
  const trimmed = url?.trim() ?? ''
  return trimmed || DEFAULT_DOH_URL
}

function isPresetDoHURL(url: string): boolean {
  return DOH_PRESETS.some((p) => p.url === url)
}

function isValidDoHURL(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed.startsWith('https://')) return false
  try {
    const parsed = new URL(trimmed)
    return parsed.protocol === 'https:' && Boolean(parsed.hostname) && !parsed.username && !parsed.password && !parsed.hash
  } catch {
    return false
  }
}

interface Props {
  config: Config
  locale: Locale
  onRefresh: () => void
  onError: (title: string, e: unknown) => void
}

export const NetworkSettingsSection: React.FC<Props> = ({
  config,
  locale,
  onRefresh,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  const [savedDnsMode, setSavedDnsMode] = useState<HostDNSMode>(() => normalizeHostDNSMode(config.host_dns_mode))
  const [savedDohUrl, setSavedDohUrl] = useState<string>(() => normalizeDoHURL(config.host_dns_doh_url))
  const [dnsMode, setDnsMode] = useState<HostDNSMode>(() => normalizeHostDNSMode(config.host_dns_mode))
  const [dohUrl, setDohUrl] = useState<string>(() => normalizeDoHURL(config.host_dns_doh_url))
  const [dohCustom, setDohCustom] = useState<boolean>(() => !isPresetDoHURL(normalizeDoHURL(config.host_dns_doh_url)))
  const [dohDraft, setDohDraft] = useState<string>(() => normalizeDoHURL(config.host_dns_doh_url))
  const [dnsSaving, setDnsSaving] = useState(false)
  const [dnsSavedHint, setDnsSavedHint] = useState(false)
  const [dnsValidationErr, setDnsValidationErr] = useState('')
  const [dnsTesting, setDnsTesting] = useState(false)
  const [dnsTestResult, setDnsTestResult] = useState<
    | { ok: true; domain: string; addresses: string[]; elapsedMs: number }
    | { ok: false; reason: string }
    | null
  >(null)
  const dnsEditSeq = useRef(0)
  const dnsTestSeq = useRef(0)

  useEffect(() => {
    let live = true
    const seq = ++dnsEditSeq.current
    dnsTestSeq.current += 1
    setDnsValidationErr('')
    setDnsSavedHint(false)
    setDnsTestResult(null)
    setDnsTesting(false)
    setDnsSaving(false)
    api.GetHostDNSConfig()
      .then((cfg) => {
        if (!live || !cfg || dnsEditSeq.current !== seq) return
        const mode = normalizeHostDNSMode(cfg.mode)
        const url = normalizeDoHURL(cfg.doh_url)
        setSavedDnsMode(mode)
        setSavedDohUrl(url)
        setDnsMode(mode)
        setDohUrl(url)
        setDohDraft(url)
        setDohCustom(!isPresetDoHURL(url))
      })
      .catch((e) => console.warn('[settings] GetHostDNSConfig failed:', e))
    return () => { live = false }
  }, [config.data_root])

  const resetDNSTest = () => {
    dnsTestSeq.current += 1
    setDnsTesting(false)
    setDnsTestResult(null)
  }

  const saveHostDNS = async (nextMode: HostDNSMode, nextUrl: string, nextCustom: boolean) => {
    const seq = ++dnsEditSeq.current
    resetDNSTest()
    setDnsSaving(true)
    setDnsValidationErr('')
    setDnsSavedHint(false)
    try {
      await api.SetHostDNSConfig({ mode: nextMode, doh_url: nextUrl })
      if (dnsEditSeq.current !== seq) return
      setSavedDnsMode(nextMode)
      setSavedDohUrl(nextUrl)
      setDnsMode(nextMode)
      setDohUrl(nextUrl)
      setDohDraft(nextUrl)
      setDohCustom(nextCustom)
      setDnsSavedHint(true)
      onRefresh()
    } catch (e) {
      if (dnsEditSeq.current === seq) onError(tr('failGeneric'), e)
    } finally {
      if (dnsEditSeq.current === seq) setDnsSaving(false)
    }
  }

  const handleDNSModeChange = (nextMode: HostDNSMode) => {
    if (nextMode === dnsMode || dnsSaving) return
    void saveHostDNS(nextMode, savedDohUrl, dohCustom)
  }

  const handleDoHPresetChange = (val: string) => {
    if (dnsSaving) return
    resetDNSTest()
    setDnsSavedHint(false)
    if (val === CUSTOM_DOH_VALUE) {
      dnsEditSeq.current += 1
      setDohCustom(true)
      setDohDraft(dohUrl)
      setDnsValidationErr('')
      return
    }
    if (val !== savedDohUrl || dnsMode !== savedDnsMode) {
      void saveHostDNS(dnsMode, val, false)
    } else {
      dnsEditSeq.current += 1
      setDohCustom(false)
      setDohDraft(val)
      setDnsValidationErr('')
    }
  }

  const commitCustomDoH = (forceSave: boolean) => {
    if (dnsSaving) return
    const nextUrl = dohDraft.trim()
    if (!isValidDoHURL(nextUrl)) {
      setDnsValidationErr(tr('hostDNSInvalidURL'))
      setDnsSavedHint(false)
      return
    }
    setDnsValidationErr('')
    if (!forceSave && nextUrl === savedDohUrl && dnsMode === savedDnsMode) return
    setDnsTestResult(null)
    void saveHostDNS(dnsMode, nextUrl, true)
  }

  const handleTestHostDNS = async () => {
    if (dnsTesting || dnsSaving) return
    const targetUrl = dohCustom ? dohDraft.trim() : dohUrl
    if (!isValidDoHURL(targetUrl)) {
      setDnsValidationErr(tr('hostDNSInvalidURL'))
      setDnsTestResult(null)
      return
    }
    const testSeq = ++dnsTestSeq.current
    setDnsValidationErr('')
    setDnsSavedHint(false)
    setDnsTesting(true)
    setDnsTestResult(null)
    try {
      const res = await api.TestHostDNS({ mode: dnsMode, doh_url: targetUrl })
      if (dnsTestSeq.current !== testSeq) return
      setDnsTestResult({
        ok: true,
        domain: res.domain || 'example.com',
        addresses: res.addresses ?? [],
        elapsedMs: res.elapsed_ms ?? 0,
      })
    } catch (e) {
      if (dnsTestSeq.current !== testSeq) return
      const parsed = parseAppError(e)
      setDnsTestResult({ ok: false, reason: parsed.summary || String(e) })
    } finally {
      if (dnsTestSeq.current === testSeq) setDnsTesting(false)
    }
  }

  const dohSelectValue = dohCustom ? CUSTOM_DOH_VALUE : (isPresetDoHURL(dohUrl) ? dohUrl : CUSTOM_DOH_VALUE)
  const showDoHExtra = dohCustom || Boolean(dnsValidationErr) || dnsSavedHint || dnsTestResult !== null

  const [savedMirrorEnabled, setSavedMirrorEnabled] = useState<boolean>(() => Boolean(config.github_mirror_enabled))
  const [savedMirrorUrl, setSavedMirrorUrl] = useState<string>(() => normalizeGitHubMirrorURL(config.github_mirror_url))
  const [mirrorEnabled, setMirrorEnabled] = useState<boolean>(() => Boolean(config.github_mirror_enabled))
  const [mirrorUrl, setMirrorUrl] = useState<string>(() => normalizeGitHubMirrorURL(config.github_mirror_url))
  const [mirrorCustom, setMirrorCustom] = useState<boolean>(() => !isPresetGitHubMirrorURL(normalizeGitHubMirrorURL(config.github_mirror_url)))
  const [mirrorDraft, setMirrorDraft] = useState<string>(() => normalizeGitHubMirrorURL(config.github_mirror_url))
  const [mirrorSaving, setMirrorSaving] = useState(false)
  const [mirrorSavedHint, setMirrorSavedHint] = useState(false)
  const [mirrorValidationErr, setMirrorValidationErr] = useState('')
  const [mirrorTesting, setMirrorTesting] = useState(false)
  const [mirrorTestResult, setMirrorTestResult] = useState<
    | { ok: true; host: string; status: number; elapsedMs: number }
    | { ok: false; reason: string }
    | null
  >(null)
  const mirrorEditSeq = useRef(0)
  const mirrorTestSeq = useRef(0)

  useEffect(() => {
    let live = true
    const seq = ++mirrorEditSeq.current
    mirrorTestSeq.current += 1
    setMirrorValidationErr('')
    setMirrorSavedHint(false)
    setMirrorTestResult(null)
    setMirrorTesting(false)
    setMirrorSaving(false)
    api.GetGitHubMirrorConfig()
      .then((cfg) => {
        if (!live || !cfg || mirrorEditSeq.current !== seq) return
        const enabled = Boolean(cfg.enabled)
        const url = normalizeGitHubMirrorURL(cfg.url)
        setSavedMirrorEnabled(enabled)
        setSavedMirrorUrl(url)
        setMirrorEnabled(enabled)
        setMirrorUrl(url)
        setMirrorDraft(url)
        setMirrorCustom(!isPresetGitHubMirrorURL(url))
      })
      .catch((e) => console.warn('[settings] GetGitHubMirrorConfig failed:', e))
    return () => { live = false }
  }, [config.data_root])

  const resetMirrorTest = () => {
    mirrorTestSeq.current += 1
    setMirrorTesting(false)
    setMirrorTestResult(null)
  }

  const saveGitHubMirror = async (nextEnabled: boolean, nextUrl: string, nextCustom: boolean) => {
    const seq = ++mirrorEditSeq.current
    resetMirrorTest()
    setMirrorSaving(true)
    setMirrorValidationErr('')
    setMirrorSavedHint(false)
    try {
      await api.SetGitHubMirrorConfig({ enabled: nextEnabled, url: nextUrl })
      if (mirrorEditSeq.current !== seq) return
      setSavedMirrorEnabled(nextEnabled)
      setSavedMirrorUrl(nextUrl)
      setMirrorEnabled(nextEnabled)
      setMirrorUrl(nextUrl)
      setMirrorDraft(nextUrl)
      setMirrorCustom(nextCustom)
      setMirrorSavedHint(true)
      onRefresh()
    } catch (e) {
      if (mirrorEditSeq.current === seq) onError(tr('failGeneric'), e)
    } finally {
      if (mirrorEditSeq.current === seq) setMirrorSaving(false)
    }
  }

  const handleMirrorEnabledChange = (checked: boolean) => {
    if (checked === mirrorEnabled || mirrorSaving) return
    void saveGitHubMirror(checked, savedMirrorUrl, !isPresetGitHubMirrorURL(savedMirrorUrl))
  }

  const handleMirrorPresetChange = (val: string) => {
    if (mirrorSaving) return
    resetMirrorTest()
    setMirrorSavedHint(false)
    if (val === CUSTOM_GITHUB_MIRROR_VALUE) {
      mirrorEditSeq.current += 1
      setMirrorCustom(true)
      setMirrorDraft(mirrorUrl)
      setMirrorValidationErr('')
      return
    }
    if (val !== savedMirrorUrl || mirrorEnabled !== savedMirrorEnabled) {
      void saveGitHubMirror(mirrorEnabled, val, false)
    } else {
      mirrorEditSeq.current += 1
      setMirrorCustom(false)
      setMirrorDraft(val)
      setMirrorValidationErr('')
    }
  }

  const commitCustomMirror = (forceSave: boolean) => {
    if (mirrorSaving) return
    const raw = mirrorDraft.trim()
    if (!isValidGitHubMirrorURL(raw)) {
      setMirrorValidationErr(tr('githubMirrorInvalidURL'))
      setMirrorSavedHint(false)
      return
    }
    const nextUrl = normalizeGitHubMirrorURL(raw)
    setMirrorValidationErr('')
    if (!forceSave && nextUrl === savedMirrorUrl && mirrorEnabled === savedMirrorEnabled) return
    setMirrorTestResult(null)
    void saveGitHubMirror(mirrorEnabled, nextUrl, !isPresetGitHubMirrorURL(nextUrl))
  }

  const handleTestGitHubMirror = async () => {
    if (mirrorTesting || mirrorSaving) return
    const raw = mirrorCustom ? mirrorDraft.trim() : mirrorUrl
    if (!isValidGitHubMirrorURL(raw)) {
      setMirrorValidationErr(tr('githubMirrorInvalidURL'))
      setMirrorTestResult(null)
      return
    }
    const targetUrl = normalizeGitHubMirrorURL(raw)
    const testSeq = ++mirrorTestSeq.current
    setMirrorValidationErr('')
    setMirrorSavedHint(false)
    setMirrorTesting(true)
    setMirrorTestResult(null)
    try {
      const res = await api.TestGitHubMirror({ enabled: true, url: targetUrl })
      if (mirrorTestSeq.current !== testSeq) return
      setMirrorTestResult({
        ok: true,
        host: res.host || targetUrl,
        status: res.status_code ?? 200,
        elapsedMs: res.elapsed_ms ?? 0,
      })
    } catch (e) {
      if (mirrorTestSeq.current !== testSeq) return
      const parsed = parseAppError(e)
      setMirrorTestResult({ ok: false, reason: parsed.summary || String(e) })
    } finally {
      if (mirrorTestSeq.current === testSeq) setMirrorTesting(false)
    }
  }

  const mirrorSelectValue = mirrorCustom
    ? CUSTOM_GITHUB_MIRROR_VALUE
    : (isPresetGitHubMirrorURL(mirrorUrl) ? mirrorUrl : CUSTOM_GITHUB_MIRROR_VALUE)
  const showMirrorExtra = mirrorCustom || Boolean(mirrorValidationErr) || mirrorSavedHint || mirrorTestResult !== null

  return (
    <section className="section">
      <div className="section-title">{tr('catNetwork')}</div>
      <div className="list">
        <div className="row">
          <div className="row-main">
            <div className="row-title">{tr('hostDNSModeTitle')}</div>
            <div className="row-sub">
              {tr(dnsMode === 'doh' ? 'hostDNSModeDoHSub' : 'hostDNSModeSystemSub')}
            </div>
          </div>
          <div className="row-right">
            <PopupSelect<HostDNSMode>
              label={tr('hostDNSModeTitle')}
              value={dnsMode}
              onChange={handleDNSModeChange}
              options={[
                { value: 'system', label: tr('hostDNSModeSystem') },
                { value: 'doh', label: tr('hostDNSModeDoH') },
              ]}
            />
          </div>
        </div>
        {dnsMode === 'doh' && (
          <div className="row row-stack">
            <div className="row-head">
              <div className="row-main">
                <div className="row-title">{tr('hostDNSDoHTitle')}</div>
                <div className="row-sub">{tr('hostDNSDoHSub')}</div>
              </div>
              <div className="row-right">
                <PopupSelect
                  label={tr('hostDNSDoHTitle')}
                  value={dohSelectValue}
                  onChange={handleDoHPresetChange}
                  options={[
                    ...DOH_PRESETS.map((p) => ({
                      value: p.url,
                      label: tr(p.labelKey),
                      detail: p.host,
                    })),
                    { value: CUSTOM_DOH_VALUE, label: tr('hostDNSPresetCustom') },
                  ]}
                />
                <Button busy={dnsTesting} disabled={dnsSaving} onClick={() => void handleTestHostDNS()}>
                  {tr(dnsTesting ? 'hostDNSTesting' : 'hostDNSTest')}
                </Button>
              </div>
            </div>
            {showDoHExtra && (
              <div className="host-dns-extra">
                {dohCustom && (
                  <div className="host-dns-custom">
                    <input
                      className="input rg-p-input mono"
                      type="url"
                      value={dohDraft}
                      spellCheck={false}
                      autoComplete="off"
                      placeholder={tr('hostDNSCustomPlaceholder')}
                      aria-label={tr('hostDNSDoHTitle')}
                      aria-invalid={dnsValidationErr ? true : undefined}
                      onChange={(e) => {
                        setDohDraft(e.target.value)
                        setDnsValidationErr('')
                        setDnsSavedHint(false)
                        resetDNSTest()
                      }}
                      onBlur={() => commitCustomDoH(false)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault()
                          commitCustomDoH(true)
                        }
                      }}
                    />
                    <Button
                      busy={dnsSaving}
                      disabled={dnsSaving || !dohDraft.trim()}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => commitCustomDoH(true)}
                    >
                      {tr('save')}
                    </Button>
                  </div>
                )}
                {dnsValidationErr && (
                  <div className="host-dns-feedback danger-text" role="alert">
                    <CircleAlert size={13} aria-hidden="true" />
                    <span>{dnsValidationErr}</span>
                  </div>
                )}
                {!dnsValidationErr && dnsSavedHint && (
                  <div className="host-dns-feedback ok-text" role="status">
                    <Check size={13} aria-hidden="true" />
                    <span>{tr('hostDNSSaved')}</span>
                  </div>
                )}
                {dnsTestResult && (
                  <div
                    className={`host-dns-feedback ${dnsTestResult.ok ? 'ok-text' : 'danger-text'}`}
                    role={dnsTestResult.ok ? 'status' : 'alert'}
                  >
                    {dnsTestResult.ok ? <Check size={13} aria-hidden="true" /> : <CircleAlert size={13} aria-hidden="true" />}
                    <span className={dnsTestResult.ok ? 'mono' : undefined}>
                      {dnsTestResult.ok
                        ? tr('hostDNSTestOK', {
                            domain: dnsTestResult.domain,
                            ips: dnsTestResult.addresses.slice(0, 2).join(', '),
                            ms: dnsTestResult.elapsedMs,
                          })
                        : tr('hostDNSTestFailed', { reason: dnsTestResult.reason })}
                    </span>
                  </div>
                )}
              </div>
            )}
          </div>
        )}
        <div className="row">
          <div className="row-main">
            <div className="row-title">{tr('githubMirrorTitle')}</div>
            <div className="row-sub">
              {tr(mirrorEnabled ? 'githubMirrorOnSub' : 'githubMirrorOffSub')}
            </div>
          </div>
          <div className="row-right">
            <Switch
              label={tr('githubMirrorTitle')}
              disabled={mirrorSaving}
              checked={mirrorEnabled}
              onChange={handleMirrorEnabledChange}
            />
          </div>
        </div>
        {mirrorEnabled && (
          <div className="row row-stack">
            <div className="row-head">
              <div className="row-main">
                <div className="row-title">{tr('githubMirrorEndpointTitle')}</div>
                <div className="row-sub">{tr('githubMirrorEndpointSub')}</div>
              </div>
              <div className="row-right">
                <PopupSelect
                  label={tr('githubMirrorEndpointTitle')}
                  value={mirrorSelectValue}
                  onChange={handleMirrorPresetChange}
                  options={[
                    ...GITHUB_MIRROR_PRESETS.map((p) => ({
                      value: p.url,
                      label: tr(p.labelKey),
                      detail: p.host,
                    })),
                    { value: CUSTOM_GITHUB_MIRROR_VALUE, label: tr('githubMirrorPresetCustom') },
                  ]}
                />
                <Button
                  busy={mirrorTesting}
                  disabled={mirrorSaving}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => void handleTestGitHubMirror()}
                >
                  {tr(mirrorTesting ? 'githubMirrorTesting' : 'githubMirrorTest')}
                </Button>
              </div>
            </div>
            {showMirrorExtra && (
              <div className="host-dns-extra">
                {mirrorCustom && (
                  <div className="host-dns-custom">
                    <input
                      className="input rg-p-input mono"
                      type="url"
                      value={mirrorDraft}
                      spellCheck={false}
                      autoComplete="off"
                      placeholder={tr('githubMirrorCustomPlaceholder')}
                      aria-label={tr('githubMirrorEndpointTitle')}
                      aria-invalid={mirrorValidationErr ? true : undefined}
                      onChange={(e) => {
                        setMirrorDraft(e.target.value)
                        setMirrorValidationErr('')
                        setMirrorSavedHint(false)
                        resetMirrorTest()
                      }}
                      onBlur={() => commitCustomMirror(false)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault()
                          commitCustomMirror(true)
                        }
                      }}
                    />
                    <Button
                      busy={mirrorSaving}
                      disabled={mirrorSaving || !mirrorDraft.trim()}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => commitCustomMirror(true)}
                    >
                      {tr('save')}
                    </Button>
                  </div>
                )}
                {mirrorValidationErr && (
                  <div className="host-dns-feedback danger-text" role="alert">
                    <CircleAlert size={13} aria-hidden="true" />
                    <span>{mirrorValidationErr}</span>
                  </div>
                )}
                {!mirrorValidationErr && mirrorSavedHint && (
                  <div className="host-dns-feedback ok-text" role="status">
                    <Check size={13} aria-hidden="true" />
                    <span>{tr('githubMirrorSaved')}</span>
                  </div>
                )}
                {mirrorTestResult && (
                  <div
                    className={`host-dns-feedback ${mirrorTestResult.ok ? 'ok-text' : 'danger-text'}`}
                    role={mirrorTestResult.ok ? 'status' : 'alert'}
                  >
                    {mirrorTestResult.ok ? <Check size={13} aria-hidden="true" /> : <CircleAlert size={13} aria-hidden="true" />}
                    <span className={mirrorTestResult.ok ? 'mono' : undefined}>
                      {mirrorTestResult.ok
                        ? tr('githubMirrorTestOK', {
                            host: mirrorTestResult.host,
                            status: mirrorTestResult.status,
                            ms: mirrorTestResult.elapsedMs,
                          })
                        : tr('githubMirrorTestFailed', { reason: mirrorTestResult.reason })}
                    </span>
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  )
}
