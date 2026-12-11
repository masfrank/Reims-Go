import { Copy, Eye, EyeOff, RotateCcw, Shuffle } from 'lucide-react'
import React, { useEffect, useState } from 'react'
import { I18nKey, parseAppError, t } from '../../i18n'
import { Locale, SMBIOSIdentity, VMDetail } from '../../types'
import { Button, IconButton } from '../../ui/controls'
import { Modal } from '../../ui/dialog'
import { SetGroup, SetRow, SetValue, Switch } from '../../ui/settings'
import { api } from '../../wails'

function maskIdentity(v: string | undefined, head = 4, tail = 4): string {
  const s = (v ?? '').trim()
  if (!s) return '—'
  if (s.length <= head + tail) return '•'.repeat(s.length)
  return `${s.slice(0, head)}••••${s.slice(-tail)}`
}

/** The VM's SMBIOS identity and the dialog that replaces it. */
export function useSMBIOS(detail: VMDetail, running: boolean) {
  const [smbios, setSmbios] = useState<SMBIOSIdentity | null>(null)
  const [smbiosErr, setSmbiosErr] = useState('')
  const [smbiosReveal, setSmbiosReveal] = useState(false)
  const [smbiosOpen, setSmbiosOpen] = useState(false)
  const [smbiosDraft, setSmbiosDraft] = useState<SMBIOSIdentity | null>(null)
  const [smbiosBusy, setSmbiosBusy] = useState<'' | 'generate' | 'apply'>('')
  const [smbiosModalErr, setSmbiosModalErr] = useState('')
  const [smbiosApplied, setSmbiosApplied] = useState(false)
  const [rotateMAC, setRotateMAC] = useState(detail.network_mode === 'proxy')
  const [romRotated, setRomRotated] = useState(false)

  useEffect(() => {
    let active = true
    setSmbios(null)
    setSmbiosErr('')
    setSmbiosReveal(false)
    setSmbiosApplied(false)
    setRotateMAC(detail.network_mode === 'proxy')
    setRomRotated(false)
    if (!detail.has_opencore) return () => { active = false }
    api.GetVMSMBIOS(detail.name)
      .then((id) => { if (active) setSmbios(id) })
      .catch((e) => { if (active) setSmbiosErr(parseAppError(e).summary) })
    return () => { active = false }
  }, [detail.name, detail.has_opencore, detail.network_mode])

  const smbiosLocked = running || detail.state === 'suspended' || !!detail.suspend_info

  const handleGenerateSmbios = async (modelOverride?: string) => {
    setSmbiosModalErr('')
    setSmbiosBusy('generate')
    try {
      const generated = await api.GenerateVMSMBIOS(modelOverride ?? smbios?.model ?? '')
      setSmbiosDraft({
        model: smbios?.model || generated.model,
        serial: generated.serial,
        mlb: generated.mlb,
        uuid: generated.uuid,
        rom: smbios?.rom || '',
      })
    } catch (e) {
      setSmbiosModalErr(parseAppError(e).summary)
    } finally {
      setSmbiosBusy('')
    }
  }

  const openSmbiosRotate = () => {
    if (smbiosLocked) return
    setSmbiosModalErr('')
    setSmbiosApplied(false)
    setSmbiosOpen(true)
    void handleGenerateSmbios(smbios?.model ?? '')
  }

  const handleApplySmbios = async () => {
    if (smbiosLocked || smbiosBusy || !smbiosDraft) return
    setSmbiosModalErr('')
    setSmbiosBusy('apply')
    try {
      const updated = await api.ApplyVMSMBIOS(detail.name, {
        model: smbios?.model || smbiosDraft.model || '',
        serial: smbiosDraft.serial,
        mlb: smbiosDraft.mlb,
        uuid: smbiosDraft.uuid,
        rom: rotateMAC ? 'rotate' : '',
      })
      setSmbios(updated)
      setRomRotated(rotateMAC)
      setSmbiosOpen(false)
      setSmbiosApplied(true)
    } catch (e) {
      setSmbiosModalErr(parseAppError(e).summary)
    } finally {
      setSmbiosBusy('')
    }
  }

  const handleQuickRotate = async () => {
    if (smbiosLocked || smbiosBusy) return
    setSmbiosErr('')
    setSmbiosBusy('apply')
    try {
      const updated = await api.RotateVMHardwareIdentity(detail.name, smbios?.model ?? '', true)
      setSmbios(updated)
      setRomRotated(true)
      setSmbiosApplied(true)
    } catch (e) {
      setSmbiosErr(parseAppError(e).summary)
    } finally {
      setSmbiosBusy('')
    }
  }

  return {
    smbios, smbiosErr, smbiosReveal, setSmbiosReveal, smbiosOpen, setSmbiosOpen, smbiosDraft,
    setSmbiosDraft, smbiosBusy, smbiosModalErr, smbiosApplied, romRotated, rotateMAC, setRotateMAC,
    smbiosLocked, openSmbiosRotate, handleGenerateSmbios, handleApplySmbios, handleQuickRotate,
  }
}

interface Props {
  locale: Locale
  state: ReturnType<typeof useSMBIOS>
  onCopy?: (text: string) => void
}

export const SMBIOSSection: React.FC<Props> = ({ locale, state, onCopy }) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const { smbios, smbiosErr, smbiosReveal, setSmbiosReveal, smbiosApplied, romRotated, smbiosLocked, smbiosBusy, openSmbiosRotate, handleQuickRotate } = state
  return (
    <SetGroup title={tr('smbiosTitle')} note={tr('smbiosCheckHint')}>
      <SetRow
        title={tr('smbiosTitle')}
        desc={tr('smbiosDesc')}
        disabled={smbiosLocked}
        reason={tr('smbiosStopRequired')}
        control={
          <span className="hstack">
            <IconButton
              small
              label={tr('smbiosRotateWithMAC')}
              icon={<RotateCcw size={13} />}
              disabled={smbiosLocked || !smbios || !!smbiosBusy}
              onClick={() => void handleQuickRotate()}
            />
            <Button
              variant="secondary"
              icon={<Shuffle size={13} aria-hidden="true" />}
              disabled={smbiosLocked || !smbios || !!smbiosBusy}
              onClick={openSmbiosRotate}
            >
              {tr('smbiosRotateBtn')}
            </Button>
          </span>
        }
      />
      {smbiosErr && <div className="notice notice-error" role="alert">{tr('smbiosLoadFailed')}: {smbiosErr}</div>}
      {smbiosApplied && <div className="notice" role="status">{tr(romRotated ? 'smbiosROMRotatedHint' : 'smbiosApplied')}</div>}
      {smbios && (
        <>
          <SetValue title={tr('smbiosModel')} value={smbios.model || '—'} mono />
          <SetValue
            title={tr('smbiosSerial')}
            mono
            value={
              <span className="hstack">
                <span>{smbiosReveal ? smbios.serial : maskIdentity(smbios.serial, 4, 4)}</span>
                <IconButton
                  small
                  label={smbiosReveal ? tr('smbiosHide') : tr('smbiosShow')}
                  icon={smbiosReveal ? <EyeOff size={13} /> : <Eye size={13} />}
                  onClick={() => setSmbiosReveal((v) => !v)}
                />
                {onCopy && (
                  <IconButton
                    small
                    label={tr('smbiosCopySerial')}
                    icon={<Copy size={13} />}
                    onClick={() => onCopy(smbios.serial)}
                  />
                )}
              </span>
            }
          />
          <SetValue title={tr('smbiosMLB')} value={smbiosReveal ? smbios.mlb : maskIdentity(smbios.mlb, 4, 4)} mono />
          <SetValue title={tr('smbiosUUID')} value={smbiosReveal ? smbios.uuid : maskIdentity(smbios.uuid, 4, 4)} mono />
          {smbios.rom && <SetValue title={tr('smbiosROM')} value={smbiosReveal ? smbios.rom : maskIdentity(smbios.rom, 5, 5)} mono />}
        </>
      )}
    </SetGroup>
  )
}

export const SMBIOSDialog: React.FC<Props> = ({ locale, state, onCopy }) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const { smbios, setSmbiosOpen, smbiosDraft, setSmbiosDraft, smbiosBusy, smbiosModalErr, rotateMAC, setRotateMAC, smbiosLocked, handleGenerateSmbios, handleApplySmbios } = state
  return (
    <Modal
      title={tr('smbiosDialogTitle')}
      subtitle={tr('smbiosDialogSub')}
      closeLabel={tr('close')}
      dismissable={smbiosBusy !== 'apply'}
      onClose={() => setSmbiosOpen(false)}
    >
      <div className="dialog-body">
        <div className="notice">
          <span className="warn-text">{tr('smbiosWarning')}</span>
        </div>
        <div className="hstack">
          <Button
            variant="secondary"
            icon={<Shuffle size={13} aria-hidden="true" />}
            busy={smbiosBusy === 'generate'}
            disabled={smbiosBusy === 'apply'}
            onClick={() => void handleGenerateSmbios(smbios?.model ?? '')}
          >
            {tr('smbiosGenerate')}
          </Button>
          {onCopy && smbiosDraft?.serial && (
            <Button
              variant="ghost"
              icon={<Copy size={13} aria-hidden="true" />}
              disabled={!!smbiosBusy}
              onClick={() => onCopy(smbiosDraft.serial)}
            >
              {tr('smbiosCopySerial')}
            </Button>
          )}
        </div>
        <label className="field">
          <span className="field-label">{tr('smbiosSerial')}</span>
          <input
            className="input rg-p-input mono"
            spellCheck={false}
            autoComplete="off"
            maxLength={12}
            disabled={!!smbiosBusy}
            value={smbiosDraft?.serial ?? ''}
            onChange={(e) => setSmbiosDraft((prev) => ({
              model: prev?.model ?? smbios?.model ?? '',
              serial: e.target.value.toUpperCase(),
              mlb: prev?.mlb ?? '',
              uuid: prev?.uuid ?? '',
              rom: prev?.rom ?? smbios?.rom ?? '',
            }))}
          />
        </label>
        <label className="field">
          <span className="field-label">{tr('smbiosMLB')}</span>
          <input
            className="input rg-p-input mono"
            spellCheck={false}
            autoComplete="off"
            maxLength={17}
            disabled={!!smbiosBusy}
            value={smbiosDraft?.mlb ?? ''}
            onChange={(e) => setSmbiosDraft((prev) => ({
              model: prev?.model ?? smbios?.model ?? '',
              serial: prev?.serial ?? '',
              mlb: e.target.value.toUpperCase(),
              uuid: prev?.uuid ?? '',
              rom: prev?.rom ?? smbios?.rom ?? '',
            }))}
          />
        </label>
        <label className="field">
          <span className="field-label">{tr('smbiosUUID')}</span>
          <input
            className="input rg-p-input mono"
            spellCheck={false}
            autoComplete="off"
            maxLength={36}
            disabled={!!smbiosBusy}
            value={smbiosDraft?.uuid ?? ''}
            onChange={(e) => setSmbiosDraft((prev) => ({
              model: prev?.model ?? smbios?.model ?? '',
              serial: prev?.serial ?? '',
              mlb: prev?.mlb ?? '',
              uuid: e.target.value.toUpperCase(),
              rom: prev?.rom ?? smbios?.rom ?? '',
            }))}
          />
        </label>
        {smbios?.rom && (
          <div className="srow-desc">
            {tr('smbiosROM')}: <code className="inline-code">{smbios.rom}</code>
          </div>
        )}
        <div className="hstack" style={{ justifyContent: 'space-between' }}>
          <span className="field-label">{tr('smbiosRotateWithMAC')}</span>
          <Switch label={tr('smbiosRotateWithMAC')} checked={rotateMAC} disabled={!!smbiosBusy} onChange={setRotateMAC} />
        </div>
        <div className="srow-desc">{tr('smbiosRotateWithMACHint')}</div>
        <div className="srow-desc">{tr('smbiosCheckHint')}</div>
        {smbiosModalErr && <div className="notice notice-error" role="alert">{smbiosModalErr}</div>}
      </div>
      <div className="dialog-foot">
        <span />
        <span className="hstack">
          <Button variant="ghost" disabled={smbiosBusy === 'apply'} onClick={() => setSmbiosOpen(false)}>
            {tr('cancel')}
          </Button>
          <Button
            variant="primary"
            busy={smbiosBusy === 'apply'}
            disabled={smbiosLocked || smbiosBusy === 'generate' || !smbiosDraft?.serial.trim() || !smbiosDraft?.mlb.trim() || !smbiosDraft?.uuid.trim()}
            onClick={() => void handleApplySmbios()}
          >
            {tr('smbiosApply')}
          </Button>
        </span>
      </div>
    </Modal>
  )
}
