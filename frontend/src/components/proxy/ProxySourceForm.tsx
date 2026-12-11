import { Plus, Upload } from 'lucide-react'
import React, { useRef, useState } from 'react'
import '../../i18n/domains/vm.gen'
import { type I18nKey, t } from '../../i18n'
import type { ManagedProxyStatus } from '../../lib/managedProxyTypes'
import type { Locale } from '../../types'
import { Button } from '../../ui/controls'
import { Segmented, PopupSelect } from '../../ui/settings'
import type { ToastInput } from '../../ui/toast'
import { api } from '../../wails'
import { isLocalListenerHost } from './proxyRoute'

interface Props {
  locale: Locale
  coreAvailable: boolean
  onImported: (status?: ManagedProxyStatus) => void
  onToast: (toast: ToastInput) => void
  onError: (title: string, e: unknown) => void
}

type SourceMode = 'url' | 'text' | 'manual'
type ManualProto = 'socks5' | 'http' | 'ssh'

function quoteYAML(value: string): string {
  return JSON.stringify(value)
}

function indentMultilineYAML(value: string, spaces: number): string {
  const pad = ' '.repeat(spaces)
  return value.replace(/\r\n/g, '\n').split('\n').map((line) => pad + line).join('\n')
}

export const ProxySourceForm: React.FC<Props> = ({
  locale,
  coreAvailable,
  onImported,
  onToast,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<SourceMode>('url')
  const [name, setName] = useState('')
  const [rawURL, setRawURL] = useState('')
  const [intervalHours, setIntervalHours] = useState(24)
  const [hostDownload, setHostDownload] = useState(true)
  const [content, setContent] = useState('')
  const [proto, setProto] = useState<ManualProto>('socks5')
  const [server, setServer] = useState('')
  const [port, setPort] = useState('1080')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [tls, setTLS] = useState(false)
  const [skipCert, setSkipCert] = useState(false)
  const [sshKey, setSSHKey] = useState('')
  const [sshHostKey, setSSHHostKey] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  const handleFilePick = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0]
    e.target.value = ''
    if (!file) return
    if (!name.trim()) {
      setName(file.name.replace(/\.[^.]+$/, ''))
    }
    const reader = new FileReader()
    reader.onload = () => {
      if (typeof reader.result === 'string') setContent(reader.result)
    }
    reader.onerror = () => {
      onError(tr('mpChooseFile'), reader.error || new Error('Failed to read file'))
    }
    reader.readAsText(file)
  }

  const buildManualYAML = (): string => {
    const host = server.trim()
    const portNum = Number(port)
    if (isLocalListenerHost(host)) {
      throw new Error(tr('mpManualLocalError'))
    }
    const lines: string[] = [
      'proxies:',
      `  - name: ${quoteYAML(name.trim() || `${proto} ${host}`)}`,
      `    type: ${proto}`,
      `    server: ${quoteYAML(host)}`,
      `    port: ${Number.isFinite(portNum) ? portNum : 0}`,
    ]
    if (username.trim()) lines.push(`    username: ${quoteYAML(username.trim())}`)
    if (proto === 'ssh') {
      if (password) lines.push(`    private-key-passphrase: ${quoteYAML(password)}`)
      if (sshKey.trim()) {
        lines.push('    private-key: |')
        lines.push(indentMultilineYAML(sshKey.trim(), 6))
      }
      if (sshHostKey.trim()) {
        lines.push('    host-key:')
        lines.push(`      - ${quoteYAML(sshHostKey.trim())}`)
      }
    } else {
      if (password) lines.push(`    password: ${quoteYAML(password)}`)
      if (tls) lines.push('    tls: true')
      if (skipCert) lines.push('    skip-cert-verify: true')
    }
    return lines.join('\n')
  }

  const resetForm = () => {
    setName('')
    setRawURL('')
    setContent('')
    setServer('')
    setUsername('')
    setPassword('')
    setSSHKey('')
    setSSHHostKey('')
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (submitting) return
    setSubmitting(true)
    try {
      let bodyURL = ''
      let bodyContent = ''
      let interval = 0
      let useHost = false
      if (mode === 'url') {
        bodyURL = rawURL.trim()
        interval = intervalHours
        useHost = hostDownload
      } else if (mode === 'text') {
        bodyContent = content
      } else {
        bodyContent = buildManualYAML()
      }
      const res = await api.ImportManagedProxySource({
        name: name.trim(),
        url: bodyURL,
        content: bodyContent,
        interval_hours: interval,
        host_download: useHost,
      })
      onToast({ kind: 'ok', title: res.message || tr('mpSubmitImport') })
      resetForm()
      setOpen(false)
      onImported(res.status)
    } catch (err) {
      onError(tr('mpAddSourceBtn'), err)
    } finally {
      setSubmitting(false)
    }
  }

  if (!open) {
    return (
      <div>
        <Button variant="primary" disabled={!coreAvailable} icon={<Plus size={14} />} onClick={() => setOpen(true)}>
          {tr('mpAddSourceBtn')}
        </Button>
      </div>
    )
  }

  return (
    <form className="mp-panel" onSubmit={(e) => void handleSubmit(e)}>
      <div className="mp-panel-head">
        <div className="mp-panel-title">{tr('mpAddSourceBtn')}</div>
        <Segmented
          label={tr('mpAddSourceBtn')}
          value={mode}
          onChange={(v) => setMode(v)}
          options={[
            { value: 'url', label: tr('mpSourceModeSub') },
            { value: 'text', label: tr('mpSourceModeText') },
            { value: 'manual', label: tr('mpSourceModeManual') },
          ]}
        />
      </div>

      <div className="mp-grid-2">
        <div className="mp-field">
          <label className="mp-field-label">{tr('mpSourceName')}</label>
          <input
            className="mp-input"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={tr('mpSourceNamePlaceholder')}
            required
          />
        </div>
        {mode === 'url' && (
          <div className="mp-field">
            <label className="mp-field-label">{tr('mpSourceInterval')}</label>
            <PopupSelect
              wide
              label={tr('mpSourceInterval')}
              value={String(intervalHours)}
              onChange={(v) => setIntervalHours(Number(v))}
              options={[
                { value: '0', label: tr('mpIntervalManual') },
                { value: '1', label: tr('mpInterval1h') },
                { value: '6', label: tr('mpInterval6h') },
                { value: '24', label: tr('mpInterval24h') },
                { value: '168', label: tr('mpInterval7d') },
              ]}
            />
          </div>
        )}
      </div>

      {mode === 'url' && (
        <>
          <div className="mp-field">
            <label className="mp-field-label">{tr('mpSourceURL')}</label>
            <input
              className="mp-input"
              type="url"
              value={rawURL}
              onChange={(e) => setRawURL(e.target.value)}
              placeholder="https://..."
              required
            />
          </div>
          <label className="mp-check-row">
            <input type="checkbox" checked={hostDownload} onChange={(e) => setHostDownload(e.target.checked)} />
            <span>{tr('mpHostDownload')}</span>
          </label>
        </>
      )}

      {mode === 'text' && (
        <div className="mp-field">
          <div className="mp-panel-head">
            <label className="mp-field-label">{tr('mpPasteLabel')}</label>
            <Button variant="ghost" icon={<Upload size={13} />} onClick={() => fileRef.current?.click()}>
              {tr('mpChooseFile')}
            </Button>
            <input
              ref={fileRef}
              type="file"
              accept=".yaml,.yml,.txt,.conf"
              style={{ display: 'none' }}
              onChange={handleFilePick}
            />
          </div>
          <textarea
            className="mp-textarea"
            value={content}
            onChange={(e) => setContent(e.target.value)}
            required
          />
        </div>
      )}

      {mode === 'manual' && (
        <>
          <div className="mp-grid-2">
            <div className="mp-field">
              <label className="mp-field-label">{tr('mpManualProto')}</label>
              <PopupSelect<ManualProto>
                wide
                label={tr('mpManualProto')}
                value={proto}
                onChange={setProto}
                options={[
                  { value: 'socks5', label: 'SOCKS5' },
                  { value: 'http', label: 'HTTP / HTTPS' },
                  { value: 'ssh', label: 'SSH Tunnel' },
                ]}
              />
            </div>
            <div className="mp-field">
              <label className="mp-field-label">{tr('mpManualHost')}</label>
              <input className="mp-input" value={server} onChange={(e) => setServer(e.target.value)} required />
            </div>
            <div className="mp-field">
              <label className="mp-field-label">{tr('mpManualPort')}</label>
              <input className="mp-input" type="number" min={1} max={65535} value={port} onChange={(e) => setPort(e.target.value)} required />
            </div>
            <div className="mp-field">
              <label className="mp-field-label">{tr('mpManualUser')}</label>
              <input className="mp-input" value={username} onChange={(e) => setUsername(e.target.value)} />
            </div>
            <div className="mp-field">
              <label className="mp-field-label">{tr('mpManualPass')}</label>
              <input className="mp-input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </div>
          </div>
          {proto !== 'ssh' ? (
            <div className="mp-toolbar">
              <label className="mp-check-row">
                <input type="checkbox" checked={tls} onChange={(e) => setTLS(e.target.checked)} />
                <span>{tr('mpManualTLS')}</span>
              </label>
              <label className="mp-check-row">
                <input type="checkbox" checked={skipCert} onChange={(e) => setSkipCert(e.target.checked)} />
                <span>{tr('mpManualSkipVerify')}</span>
              </label>
            </div>
          ) : (
            <div className="mp-grid-2">
              <div className="mp-field">
                <label className="mp-field-label">{tr('mpManualSSHKey')}</label>
                <textarea className="mp-textarea" value={sshKey} onChange={(e) => setSSHKey(e.target.value)} />
              </div>
              <div className="mp-field">
                <label className="mp-field-label">{tr('mpManualSSHHostKey')}</label>
                <input className="mp-input" value={sshHostKey} onChange={(e) => setSSHHostKey(e.target.value)} />
              </div>
            </div>
          )}
        </>
      )}

      <div className="mp-toolbar" style={{ justifyContent: 'flex-end' }}>
        <Button variant="ghost" disabled={submitting} onClick={() => setOpen(false)}>
          {tr('mpCancel')}
        </Button>
        <Button type="submit" variant="primary" busy={submitting} disabled={!coreAvailable}>
          {tr('mpSubmitImport')}
        </Button>
      </div>
    </form>
  )
}
