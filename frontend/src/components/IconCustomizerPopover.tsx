import {
  Briefcase,
  Code,
  Cpu,
  FlaskConical,
  Gamepad2,
  Globe,
  Layers,
  Palette,
  Shield,
  Sparkles,
  Terminal,
  Wrench,
} from 'lucide-react'
import React, { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { localeDir, t } from '../i18n'
import {
  swatchGradient,
  VM_ICON_GLYPHS,
  VM_ICON_SWATCHES,
  type VMIconChoice,
  type VMIconGlyphId,
} from '../lib/vmIconPrefs'
import type { Locale } from '../types'
import { Button } from '../ui/controls'

const SWATCH_LABELS: Record<string, { zh: string; en: string }> = {
  tahoe: { zh: '太浩紫', en: 'Tahoe' },
  sequoia: { zh: '红杉青', en: 'Sequoia' },
  sonoma: { zh: '索诺玛粉', en: 'Sonoma' },
  cobalt: { zh: '钴蓝', en: 'Cobalt' },
  amber: { zh: '琥珀', en: 'Amber' },
  rose: { zh: '玫瑰红', en: 'Rose' },
  ubuntu: { zh: '橙紫', en: 'Ubuntu' },
  graphite: { zh: '石墨灰', en: 'Graphite' },
}

const GLYPH_LABELS: Record<VMIconGlyphId, { zh: string; en: string }> = {
  sparkles: { zh: '星光', en: 'Sparkles' },
  code: { zh: '代码', en: 'Code' },
  terminal: { zh: '终端', en: 'Terminal' },
  flask: { zh: '实验', en: 'Lab' },
  palette: { zh: '设计', en: 'Design' },
  briefcase: { zh: '工作', en: 'Work' },
  globe: { zh: '网络', en: 'Web' },
  wrench: { zh: '工具', en: 'Tools' },
  shield: { zh: '安全', en: 'Security' },
  cpu: { zh: '计算', en: 'Compute' },
  layers: { zh: '图层', en: 'Layers' },
  gamepad: { zh: '游戏', en: 'Gaming' },
}

function renderVMIconGlyph(glyph: VMIconGlyphId, size: number): React.ReactNode {
  switch (glyph) {
    case 'sparkles': return <Sparkles size={size} aria-hidden="true" />
    case 'code': return <Code size={size} aria-hidden="true" />
    case 'terminal': return <Terminal size={size} aria-hidden="true" />
    case 'flask': return <FlaskConical size={size} aria-hidden="true" />
    case 'palette': return <Palette size={size} aria-hidden="true" />
    case 'briefcase': return <Briefcase size={size} aria-hidden="true" />
    case 'globe': return <Globe size={size} aria-hidden="true" />
    case 'wrench': return <Wrench size={size} aria-hidden="true" />
    case 'shield': return <Shield size={size} aria-hidden="true" />
    case 'cpu': return <Cpu size={size} aria-hidden="true" />
    case 'layers': return <Layers size={size} aria-hidden="true" />
    case 'gamepad': return <Gamepad2 size={size} aria-hidden="true" />
  }
}

export const CustomVMIconsBadge: React.FC<{
  choice: VMIconChoice
  size?: number
  className?: string
}> = ({ choice, size = 20, className }) => {
  const glyphSize = Math.max(11, Math.round(size * 0.52))
  return (
    <span
      className={`vm-custom-tile${className ? ` ${className}` : ''}`}
      style={{
        width: size,
        height: size,
        borderRadius: Math.max(5, Math.round(size * 0.25)),
        background: swatchGradient(choice.swatch),
      }}
      aria-hidden="true"
    >
      {renderVMIconGlyph(choice.glyph, glyphSize)}
    </span>
  )
}

interface Props {
  open: boolean
  anchorRef: React.RefObject<HTMLElement | null>
  locale: Locale
  vmLabel: string
  value: VMIconChoice | undefined
  defaultArt: React.ReactNode
  onChange: (choice: VMIconChoice | undefined) => void
  onClose: () => void
}

const POPOVER_W = 288
const POPOVER_GAP = 6
const VIEWPORT_PAD = 12

export const IconCustomizerPopover: React.FC<Props> = ({
  open,
  anchorRef,
  locale,
  vmLabel,
  value,
  defaultArt,
  onChange,
  onClose,
}) => {
  const active: VMIconChoice = value ?? { swatch: 'cobalt', glyph: 'code' }
  const isZh = locale.startsWith('zh')
  const popoverRef = useRef<HTMLDivElement>(null)
  const swatchRefs = useRef<(HTMLButtonElement | null)[]>([])
  const glyphRefs = useRef<(HTMLButtonElement | null)[]>([])
  const [pos, setPos] = useState<{ top: number; left: number }>({ top: 72, left: 24 })

  const updatePos = () => {
    const anchor = anchorRef.current
    if (!anchor) return
    const rect = anchor.getBoundingClientRect()
    const popH = popoverRef.current?.offsetHeight ?? 232
    let left = rect.left
    if (left + POPOVER_W > window.innerWidth - VIEWPORT_PAD) {
      left = window.innerWidth - POPOVER_W - VIEWPORT_PAD
    }
    left = Math.max(VIEWPORT_PAD, left)
    let top = rect.bottom + POPOVER_GAP
    if (top + popH > window.innerHeight - VIEWPORT_PAD) {
      top = Math.max(VIEWPORT_PAD, rect.top - popH - POPOVER_GAP)
    }
    setPos({ top: Math.round(top), left: Math.round(left) })
  }

  useLayoutEffect(() => {
    if (!open) return
    updatePos()
    const idx = value ? VM_ICON_SWATCHES.findIndex((s) => s.id === value.swatch) : 0
    requestAnimationFrame(() => swatchRefs.current[Math.max(0, idx)]?.focus({ preventScroll: true }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  useEffect(() => {
    if (!open) return
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null
      if (!target) return
      if (popoverRef.current?.contains(target) || anchorRef.current?.contains(target)) return
      onClose()
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        onClose()
        anchorRef.current?.focus({ preventScroll: true })
      }
    }
    const onRelayout = () => updatePos()
    document.addEventListener('pointerdown', onPointerDown, true)
    window.addEventListener('keydown', onKeyDown, true)
    window.addEventListener('resize', onRelayout)
    window.addEventListener('scroll', onRelayout, true)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      window.removeEventListener('keydown', onKeyDown, true)
      window.removeEventListener('resize', onRelayout)
      window.removeEventListener('scroll', onRelayout, true)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, onClose])

  if (!open || typeof document === 'undefined') return null

  const onSwatchKeyDown = (e: React.KeyboardEvent, index: number) => {
    let delta = 0
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') delta = 1
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') delta = -1
    if (!delta) return
    e.preventDefault()
    const nextIdx = (index + delta + VM_ICON_SWATCHES.length) % VM_ICON_SWATCHES.length
    onChange({ swatch: VM_ICON_SWATCHES[nextIdx].id, glyph: active.glyph })
    swatchRefs.current[nextIdx]?.focus()
  }

  const onGlyphKeyDown = (e: React.KeyboardEvent, index: number) => {
    let delta = 0
    if (e.key === 'ArrowRight') delta = 1
    else if (e.key === 'ArrowLeft') delta = -1
    else if (e.key === 'ArrowDown') delta = 6
    else if (e.key === 'ArrowUp') delta = -6
    if (!delta) return
    e.preventDefault()
    const nextIdx = (index + delta + VM_ICON_GLYPHS.length) % VM_ICON_GLYPHS.length
    onChange({ swatch: active.swatch, glyph: VM_ICON_GLYPHS[nextIdx] })
    glyphRefs.current[nextIdx]?.focus()
  }

  return createPortal(
    <div
      ref={popoverRef}
      role="dialog"
      aria-label={t(locale, 'iconCustomTitle')}
      dir={localeDir(locale)}
      className="icon-custom-popover rg-p-dialog"
      style={{ top: pos.top, left: pos.left, width: POPOVER_W }}
    >
      <div className="icon-custom-body">
        <div className="icon-custom-preview">
          <div className="icon-custom-preview-left">
            <div className="icon-custom-preview-art">
              {value ? <CustomVMIconsBadge choice={value} size={42} /> : defaultArt}
            </div>
            <div className="icon-custom-preview-text">
              <div className="icon-custom-name">{vmLabel}</div>
              <div className="icon-custom-sub">{t(locale, 'iconCustomSub')}</div>
            </div>
          </div>
          {value && (
            <Button variant="ghost" onClick={() => onChange(undefined)}>
              {t(locale, 'iconCustomReset')}
            </Button>
          )}
        </div>

        <div className="icon-custom-swatches" role="radiogroup" aria-label={t(locale, 'iconCustomTitle')}>
          {VM_ICON_SWATCHES.map((s, idx) => {
            const selected = value ? value.swatch === s.id : false
            const lbl = isZh ? (SWATCH_LABELS[s.id]?.zh ?? s.id) : (SWATCH_LABELS[s.id]?.en ?? s.id)
            return (
              <button
                key={s.id}
                ref={(el) => { swatchRefs.current[idx] = el }}
                type="button"
                role="radio"
                aria-checked={selected}
                aria-label={lbl}
                title={lbl}
                tabIndex={selected || (!value && idx === 0) ? 0 : -1}
                className={`icon-swatch-btn${selected ? ' is-selected' : ''}`}
                onClick={() => onChange({ swatch: s.id, glyph: active.glyph })}
                onKeyDown={(e) => onSwatchKeyDown(e, idx)}
              >
                <span className="icon-swatch-dot" style={{ background: s.dot }} aria-hidden="true" />
              </button>
            )
          })}
        </div>

        <div className="icon-custom-glyphs" role="radiogroup" aria-label={t(locale, 'iconCustomTitle')}>
          {VM_ICON_GLYPHS.map((g, idx) => {
            const selected = value ? value.glyph === g : false
            const lbl = isZh ? GLYPH_LABELS[g].zh : GLYPH_LABELS[g].en
            return (
              <button
                key={g}
                ref={(el) => { glyphRefs.current[idx] = el }}
                type="button"
                role="radio"
                aria-checked={selected}
                aria-label={lbl}
                title={lbl}
                tabIndex={selected || (!value && idx === 0) ? 0 : -1}
                className={`icon-glyph-btn${selected ? ' is-selected' : ''}`}
                onClick={() => onChange({ swatch: active.swatch, glyph: g })}
                onKeyDown={(e) => onGlyphKeyDown(e, idx)}
              >
                {renderVMIconGlyph(g, 15)}
              </button>
            )
          })}
        </div>
      </div>
    </div>,
    document.body,
  )
}
