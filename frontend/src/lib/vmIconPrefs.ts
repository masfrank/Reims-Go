// Client-side curated VM icon customization (v2.5: 8 swatches + 12 glyphs).
// Stored purely in localStorage so it never mutates underlying VM configs.

export type VMIconsMap = Record<string, VMIconChoice>

export interface VMIconChoice {
  swatch: VMIconSwatchId
  glyph: VMIconGlyphId
}

type VMIconSwatchId =
  | 'tahoe'
  | 'sequoia'
  | 'sonoma'
  | 'cobalt'
  | 'amber'
  | 'rose'
  | 'ubuntu'
  | 'graphite'

export type VMIconGlyphId =
  | 'sparkles'
  | 'code'
  | 'terminal'
  | 'flask'
  | 'palette'
  | 'briefcase'
  | 'globe'
  | 'wrench'
  | 'shield'
  | 'cpu'
  | 'layers'
  | 'gamepad'

export const VM_ICON_SWATCHES: readonly {
  id: VMIconSwatchId
  dot: string
  gradient: string
}[] = [
  { id: 'tahoe', dot: '#7b6ce6', gradient: 'linear-gradient(135deg, #f4dec3 0%, #d89ec9 36%, #6e5ce6 72%, #352a8a 100%)' },
  { id: 'sequoia', dot: '#3d8e9b', gradient: 'linear-gradient(135deg, #ccf0df 0%, #68b9a8 36%, #2b6f85 72%, #162f4a 100%)' },
  { id: 'sonoma', dot: '#da6d85', gradient: 'linear-gradient(135deg, #ffe4cc 0%, #f29c7e 36%, #ca5d8a 72%, #5b3278 100%)' },
  { id: 'cobalt', dot: '#2563eb', gradient: 'linear-gradient(135deg, #93c5fd 0%, #3b82f6 36%, #1d4ed8 72%, #172554 100%)' },
  { id: 'amber', dot: '#ea8c00', gradient: 'linear-gradient(135deg, #fde68a 0%, #f59e0b 40%, #d97706 76%, #78350f 100%)' },
  { id: 'rose', dot: '#e11d48', gradient: 'linear-gradient(135deg, #fecdd3 0%, #fb7185 38%, #e11d48 74%, #881337 100%)' },
  { id: 'ubuntu', dot: '#ea580c', gradient: 'linear-gradient(135deg, #ff8852 0%, #d94158 36%, #7e2457 72%, #3a1334 100%)' },
  { id: 'graphite', dot: '#475569', gradient: 'linear-gradient(135deg, #cbd5e1 0%, #64748b 40%, #334155 76%, #0f172a 100%)' },
]

export const VM_ICON_GLYPHS: readonly VMIconGlyphId[] = [
  'sparkles',
  'code',
  'terminal',
  'flask',
  'palette',
  'briefcase',
  'globe',
  'wrench',
  'shield',
  'cpu',
  'layers',
  'gamepad',
]

const STORAGE_KEY = 'reims-go-vm-icons-v1'
const SWATCH_SET = new Set<string>(VM_ICON_SWATCHES.map((s) => s.id))
const GLYPH_SET = new Set<string>(VM_ICON_GLYPHS)

export function readVMIconPrefs(): VMIconsMap {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object') return {}
    const clean: VMIconsMap = {}
    for (const [key, value] of Object.entries(parsed)) {
      if (!value || typeof value !== 'object') continue
      const swatch = (value as { swatch?: string }).swatch
      const glyph = (value as { glyph?: string }).glyph
      if (swatch && glyph && SWATCH_SET.has(swatch) && GLYPH_SET.has(glyph)) {
        clean[key] = { swatch: swatch as VMIconSwatchId, glyph: glyph as VMIconGlyphId }
      }
    }
    return clean
  } catch (e) {
    console.warn('[vmIconPrefs] read failed:', e)
    return {}
  }
}

export function writeVMIconPrefs(map: VMIconsMap): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(map))
  } catch (e) {
    console.warn('[vmIconPrefs] write failed:', e)
  }
}

export function swatchGradient(id: VMIconSwatchId): string {
  return VM_ICON_SWATCHES.find((s) => s.id === id)?.gradient ?? VM_ICON_SWATCHES[0].gradient
}
