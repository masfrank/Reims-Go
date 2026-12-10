import { CircleAlert, Keyboard, RotateCcw } from 'lucide-react'
import React, { useCallback, useEffect, useRef, useState } from 'react'
import '../../i18n/domains/settings.gen'
import { I18nKey, parseAppError, t } from '../../i18n'
import {
  captureFullscreenHotkeyEvent,
  DEFAULT_FULLSCREEN_HOTKEY,
  resolveFullscreenHotkey,
  splitFullscreenHotkey,
} from '../../lib/fullscreenHotkey'
import type { Config, Locale } from '../../types'
import { Button } from '../../ui/controls'
import { Switch } from '../../ui/settings'
import { api } from '../../wails'

interface Props {
  config: Config
  locale: Locale
  onBusyChange?: (busy: boolean) => void
  onRefresh: () => void
  onError: (title: string, e: unknown) => void
}

export const HotkeySettingRow: React.FC<Props> = ({
  config,
  locale,
  onBusyChange,
  onRefresh,
  onError,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [hotkeyStatus, setHotkeyStatus] = useState<{
    enabled: boolean
    hotkey: string
    default_hotkey: string
    hook_active: boolean
  }>(() => ({
    enabled: !!config.fullscreen_hotkey_enabled,
    hotkey: resolveFullscreenHotkey(config.fullscreen_hotkey),
    default_hotkey: DEFAULT_FULLSCREEN_HOTKEY,
    hook_active: false,
  }))
  const [hotkeyBusy, setHotkeyBusy] = useState(false)
  const [hotkeyLoading, setHotkeyLoading] = useState(true)
  const [recordingHotkey, setRecordingHotkey] = useState(false)
  const [hotkeyError, setHotkeyError] = useState('')

  const hotkeyRowRef = useRef<HTMLDivElement | null>(null)
  const suppressedCodeRef = useRef<string | null>(null)
  const hotkeyReqSeqRef = useRef(0)
  const hotkeyMountedRef = useRef(true)
  const hotkeyStatusRef = useRef(hotkeyStatus)
  hotkeyStatusRef.current = hotkeyStatus
  const hotkeyBusyRef = useRef(hotkeyBusy)
  hotkeyBusyRef.current = hotkeyBusy
  const hotkeyLoadingRef = useRef(hotkeyLoading)
  hotkeyLoadingRef.current = hotkeyLoading
  const localeRef = useRef(locale)
  localeRef.current = locale

  useEffect(() => {
    onBusyChange?.(hotkeyBusy)
  }, [hotkeyBusy, onBusyChange])

  useEffect(() => {
    hotkeyMountedRef.current = true
    return () => { hotkeyMountedRef.current = false }
  }, [])

  useEffect(() => {
    const seq = ++hotkeyReqSeqRef.current
    setHotkeyLoading(true)
    setRecordingHotkey(false)
    setHotkeyError('')
    api.GetFullscreenHotkey()
      .then((status) => {
        if (!hotkeyMountedRef.current || hotkeyReqSeqRef.current !== seq) return
        if (!status) return
        const def = status.default_hotkey || DEFAULT_FULLSCREEN_HOTKEY
        setHotkeyStatus({
          enabled: !!status.enabled,
          hotkey: resolveFullscreenHotkey(status.hotkey, def),
          default_hotkey: def,
          hook_active: !!status.hook_active,
        })
      })
      .catch((e) => {
        console.warn('[settings] GetFullscreenHotkey failed:', e)
      })
      .finally(() => {
        if (hotkeyMountedRef.current && hotkeyReqSeqRef.current === seq) {
          setHotkeyLoading(false)
        }
      })
  }, [config.data_root])

  const saveFullscreenHotkey = useCallback(async (nextEnabled: boolean, nextHotkey: string) => {
    if (hotkeyBusyRef.current || hotkeyLoadingRef.current) return
    const seq = ++hotkeyReqSeqRef.current
    setHotkeyBusy(true)
    setHotkeyError('')
    try {
      const status = await api.SetFullscreenHotkey({ enabled: nextEnabled, hotkey: nextHotkey })
      if (!hotkeyMountedRef.current || hotkeyReqSeqRef.current !== seq) return
      const def = status.default_hotkey || DEFAULT_FULLSCREEN_HOTKEY
      setHotkeyStatus({
        enabled: !!status.enabled,
        hotkey: resolveFullscreenHotkey(status.hotkey, def),
        default_hotkey: def,
        hook_active: !!status.hook_active,
      })
      setRecordingHotkey(false)
      onRefresh()
    } catch (e) {
      if (!hotkeyMountedRef.current || hotkeyReqSeqRef.current !== seq) return
      setRecordingHotkey(false)
      const summary = parseAppError(e).summary
      setHotkeyError(summary || t(localeRef.current, 'fullscreenHotkeySaveFailed'))
      onError(t(localeRef.current, 'fullscreenHotkeySaveFailed'), e)
    } finally {
      if (hotkeyMountedRef.current && hotkeyReqSeqRef.current === seq) {
        setHotkeyBusy(false)
      }
    }
  }, [onError, onRefresh])

  const saveHotkeyRef = useRef(saveFullscreenHotkey)
  saveHotkeyRef.current = saveFullscreenHotkey

  useEffect(() => {
    const onSuppressedKeyDown = (e: KeyboardEvent) => {
      const code = suppressedCodeRef.current
      if (!code) return
      if ((e.code || e.key) === code) {
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
      }
    }
    const onSuppressedKeyUp = (e: KeyboardEvent) => {
      const code = suppressedCodeRef.current
      if (!code) return
      if ((e.code || e.key) === code) {
        suppressedCodeRef.current = null
        e.preventDefault()
        e.stopPropagation()
        e.stopImmediatePropagation()
      }
    }
    const onSuppressedBlur = () => {
      suppressedCodeRef.current = null
    }
    window.addEventListener('keydown', onSuppressedKeyDown, true)
    window.addEventListener('keyup', onSuppressedKeyUp, true)
    window.addEventListener('blur', onSuppressedBlur)
    return () => {
      suppressedCodeRef.current = null
      window.removeEventListener('keydown', onSuppressedKeyDown, true)
      window.removeEventListener('keyup', onSuppressedKeyUp, true)
      window.removeEventListener('blur', onSuppressedBlur)
    }
  }, [])

  useEffect(() => {
    if (!recordingHotkey) return
    const onKeyDown = (e: KeyboardEvent) => {
      if (hotkeyBusyRef.current || hotkeyLoadingRef.current) return
      e.preventDefault()
      e.stopPropagation()
      e.stopImmediatePropagation()
      const res = captureFullscreenHotkeyEvent(e)
      if (res.kind === 'ignore') return
      if (res.kind === 'cancel') {
        suppressedCodeRef.current = e.code || e.key || null
        setRecordingHotkey(false)
        setHotkeyError('')
        return
      }
      if (res.kind === 'error') {
        const loc = localeRef.current
        if (res.reason === 'needs_modifier') {
          setHotkeyError(t(loc, 'fullscreenHotkeyErrNeedsModifier'))
        } else if (res.reason === 'reserved') {
          setHotkeyError(t(loc, 'fullscreenHotkeyErrReserved', { hotkey: res.hotkey ?? '' }))
        } else {
          setHotkeyError(t(loc, 'fullscreenHotkeyErrUnsupported'))
        }
        return
      }
      suppressedCodeRef.current = e.code || e.key || null
      setRecordingHotkey(false)
      setHotkeyError('')
      void saveHotkeyRef.current(hotkeyStatusRef.current.enabled, res.hotkey)
    }
    const onBlur = () => { setRecordingHotkey(false) }
    const onOutsidePointer = (e: PointerEvent) => {
      const row = hotkeyRowRef.current
      if (row && e.target instanceof Node && !row.contains(e.target)) setRecordingHotkey(false)
    }
    const onFocusIn = (e: FocusEvent) => {
      const row = hotkeyRowRef.current
      if (row && e.target instanceof Node && !row.contains(e.target)) setRecordingHotkey(false)
    }
    window.addEventListener('keydown', onKeyDown, true)
    window.addEventListener('blur', onBlur)
    document.addEventListener('pointerdown', onOutsidePointer, true)
    document.addEventListener('focusin', onFocusIn, true)
    return () => {
      window.removeEventListener('keydown', onKeyDown, true)
      window.removeEventListener('blur', onBlur)
      document.removeEventListener('pointerdown', onOutsidePointer, true)
      document.removeEventListener('focusin', onFocusIn, true)
    }
  }, [recordingHotkey])

  const hotkeyDisabled = hotkeyBusy || hotkeyLoading
  const hotkeyParts = splitFullscreenHotkey(hotkeyStatus.hotkey)
  const isDefaultHotkey = hotkeyStatus.hotkey === hotkeyStatus.default_hotkey
  const showControls = hotkeyStatus.enabled || recordingHotkey

  return (
    <div ref={hotkeyRowRef} className={`row${showControls ? ' hotkey-row' : ''}`}>
      <div className="hotkey-head">
        <div className="row-main">
          <div className="row-title">{tr('fullscreenHotkeyTitle')}</div>
          <div className="row-sub">{tr('fullscreenHotkeySub')}</div>
        </div>
        <div className="row-right">
          <Switch
            label={tr('fullscreenHotkeyTitle')}
            disabled={hotkeyDisabled}
            checked={hotkeyStatus.enabled}
            onChange={(checked) => {
              setRecordingHotkey(false)
              setHotkeyError('')
              void saveFullscreenHotkey(checked, hotkeyStatus.hotkey)
            }}
          />
        </div>
      </div>
      {showControls && (
        <>
          <div className="hotkey-controls">
            <div
              className="hotkey-keys"
              dir="ltr"
              data-inactive={!hotkeyStatus.enabled ? 'true' : undefined}
              aria-label={tr('fullscreenHotkeyCurrentAria', { hotkey: hotkeyStatus.hotkey })}
            >
              {hotkeyParts.map((part, idx) => (
                <React.Fragment key={`${part}-${idx}`}>
                  {idx > 0 && <span className="hotkey-plus" aria-hidden="true">+</span>}
                  <kbd className="hotkey-cap">{part}</kbd>
                </React.Fragment>
              ))}
            </div>
            <div className="hotkey-actions">
              <Button
                className={`hotkey-record-btn${recordingHotkey ? ' is-recording' : ''}`}
                icon={<Keyboard size={13} aria-hidden="true" />}
                busy={hotkeyBusy}
                disabled={hotkeyLoading}
                aria-pressed={recordingHotkey}
                onClick={() => {
                  setHotkeyError('')
                  setRecordingHotkey((prev) => !prev)
                }}
              >
                {tr(recordingHotkey ? 'fullscreenHotkeyListening' : 'fullscreenHotkeyRecord')}
              </Button>
              {recordingHotkey ? (
                <Button
                  variant="ghost"
                  disabled={hotkeyDisabled}
                  onClick={() => {
                    setRecordingHotkey(false)
                    setHotkeyError('')
                  }}
                >
                  {tr('cancel')}
                </Button>
              ) : (
                <Button
                  variant="ghost"
                  icon={<RotateCcw size={13} aria-hidden="true" />}
                  disabled={hotkeyDisabled || isDefaultHotkey}
                  onClick={() => {
                    setRecordingHotkey(false)
                    void saveFullscreenHotkey(hotkeyStatus.enabled, hotkeyStatus.default_hotkey)
                  }}
                >
                  {tr('fullscreenHotkeyReset')}
                </Button>
              )}
            </div>
          </div>
          {recordingHotkey && (
            <div className="hotkey-hint" aria-live="polite">{tr('fullscreenHotkeyRecordHint')}</div>
          )}
          {hotkeyError && (
            <div className="hotkey-error" role="alert">
              <CircleAlert size={13} aria-hidden="true" />
              <span>{hotkeyError}</span>
            </div>
          )}
        </>
      )}
    </div>
  )
}
