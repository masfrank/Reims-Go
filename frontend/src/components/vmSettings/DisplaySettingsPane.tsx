import React from 'react'
import { I18nKey, t } from '../../i18n'
import {
  aspectLockHintKey,
  buildResolutionOptions,
  deriveSettingsResolutionState,
  resolveCustomResBlur,
  selectSettingsResolution,
  switchSettingsGraphics,
  toggleSettingsBorderless,
} from '../../lib/displayResolution'
import {
  findGPU,
  gpuCompatHint,
  gpuOptionValue,
  hidpiLooksLike,
  hostDisplayAdvice,
  hostDisplayDesc,
  shortGPUName,
} from '../../lib/format'
import type { HostReport, Locale, SetOpts, VMDetail } from '../../types'
import { OptionCards, ScreenArt, Segmented, SetGroup, SetRow, Switch } from '../../ui/settings'
import { TargetDisplayRow, useTargetDisplay } from './targetDisplay'

type Field = Exclude<keyof SetOpts, 'name' | 'env'>

const normPath = (s: string | undefined) => (s ?? '').replace(/\//g, '\\').toLowerCase()

interface Props {
  locale: Locale
  host: HostReport
  detail: VMDetail
  form: SetOpts
  base: SetOpts
  running: boolean
  busy: boolean
  aspectLockSupported: boolean
  display: ReturnType<typeof useTargetDisplay>
  forceCustomRes: boolean
  setCustomRes: (v: boolean) => void
  resState: ReturnType<typeof deriveSettingsResolutionState>
  dirty: (f: Field) => boolean
  reset: (f: Field) => () => void
  issueOf: (f: Field) => string | undefined
  rowProps: (f: Field) => {
    field: Field
    dirty: boolean
    onReset: () => void
    resetLabel: string
    error: string | undefined
  }
  set: (patch: Partial<SetOpts>) => void
}

export const DisplaySettingsPane: React.FC<Props> = ({
  locale,
  host,
  detail,
  form,
  base,
  running,
  busy,
  aspectLockSupported,
  display,
  forceCustomRes,
  setCustomRes,
  resState,
  dirty,
  reset,
  issueOf,
  rowProps,
  set,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const { connectedDisplays, activeTargetDisplay, activeTargetDisplayTitle, displayProfile } = display
  const { presets, fsPresets, activePresets, autoPreset, customRes, resValue, resBad } = resState

  const realGPUs = (host.gpus ?? []).filter((g) => g.kind !== 'virtual')
  const gpuOptions = [
    {
      value: 'auto',
      title: tr('gpuAutoTitle'),
      sub: host.recommended_gpu ? tr('gpuAutoSub', { name: shortGPUName(host.recommended_gpu.name) }) : tr('gpuAutoOption'),
    },
    ...realGPUs.map((g) => ({
      value: gpuOptionValue(g, realGPUs),
      title: shortGPUName(g.name),
      sub: [
        g.kind === 'discrete' ? tr('gpuKindDiscrete') : g.kind === 'integrated' ? tr('gpuKindIntegrated') : '',
        g.compat === 'unsupported' ? tr('gpuCompatUnsupported') : g.compat === 'warn' ? tr('gpuCompatWarn') : '',
      ].filter(Boolean).join(' · ') || undefined,
    })),
  ]
  if (form.gpu && form.gpu !== 'auto' && !gpuOptions.some((o) => normPath(o.value) === normPath(form.gpu))) {
    gpuOptions.push({ value: form.gpu, title: form.gpu.split(/[\\/]/).pop() || form.gpu, sub: tr('gpuCustomIcd') })
  }

  const selectedGPU = findGPU(host, form.gpu)
  const selectedGPUHint = gpuCompatHint(locale, selectedGPU)
  const vgpu = form.graphics !== 'vmware-svga'
  const hidpiAdvice = hostDisplayAdvice(displayProfile, tr, presets)

  const changeGraphics = (graphics: string) => {
    const next = switchSettingsGraphics(graphics)
    if (next.forceCustomRes !== undefined) setCustomRes(next.forceCustomRes)
    set(next.patch)
  }

  const toggleBorderless = (borderless: boolean) => {
    set(toggleSettingsBorderless({
      borderless,
      form,
      displayProfile,
      targetDisplay: activeTargetDisplay,
      presets,
      fsPresets,
      customRes,
    }))
  }

  const resArt = (r: string) => {
    const m = /^(\d+)\s*[x×]\s*(\d+)$/i.exec(r)
    return m ? <ScreenArt w={Number(m[1])} h={Number(m[2])} /> : <ScreenArt w={16} h={10} />
  }

  return (
    <>
      <SetGroup title={tr('groupGraphics')}>
        <SetRow
          {...rowProps('graphics')}
          title={tr('graphicsBackend')}
          desc={vgpu ? tr('graphicsReimsDesc') : tr('graphicsSvgaDesc')}
          disabled={running}
          reason={tr('graphicsRunningReason')}
          control={
            <Segmented
              label={tr('graphicsBackend')}
              value={form.graphics}
              onChange={changeGraphics}
              options={[
                { value: 'reims-vgpu', label: tr('graphicsReimsShort') },
                { value: 'vmware-svga', label: tr('graphicsSvgaShort') },
              ]}
            />
          }
        />
        <SetRow
          {...rowProps('gpu')}
          title={tr('gpuSelect')}
          desc={
            realGPUs.length === 0 ? (
              <span className="warn-text">{tr('gpuUnavailableHint')}</span>
            ) : selectedGPUHint ? (
              <span className="warn-text">
                {selectedGPUHint}
                {!running && vgpu && (
                  <>
                    {' '}
                    <button type="button" className="link-btn" onClick={() => changeGraphics('vmware-svga')}>
                      {tr('gpuSwitchSvga')}
                    </button>
                  </>
                )}
              </span>
            ) : undefined
          }
          disabled={!vgpu}
          reason={tr('gpuSvgaReason')}
          block={
            <OptionCards
              label={tr('gpuSelect')}
              value={gpuOptions.find((o) => normPath(o.value) === normPath(form.gpu))?.value}
              onChange={(gpu) => set({ gpu })}
              options={gpuOptions}
            />
          }
        />
      </SetGroup>
      <SetGroup title={tr('displayGroup')}>
        <TargetDisplayRow locale={locale} running={running} disabled={busy} state={display} />
        <SetRow
          {...rowProps('borderless')}
          title={tr('fullscreenLaunch')}
          desc={form.borderless ? tr('fullscreenDecoupledHint') : tr('fullscreenLaunchHint')}
          control={<Switch label={tr('fullscreenLaunch')} checked={!!form.borderless} onChange={toggleBorderless} />}
        />
        <SetRow
          {...rowProps('lock_aspect_ratio')}
          title={tr('lockAspectRatio')}
          desc={tr(aspectLockHintKey({
            running,
            runtimeSupported: aspectLockSupported,
            nativeActive: detail.native_window_aspect_lock,
          }))}
          disabled={!vgpu}
          reason={tr('gpuSvgaReason')}
          control={
            <Switch
              label={tr('lockAspectRatio')}
              checked={vgpu && !!form.lock_aspect_ratio}
              onChange={(lock_aspect_ratio) => set({ lock_aspect_ratio })}
            />
          }
        />
        <SetRow
          {...rowProps('resolution')}
          dirty={dirty('resolution') || dirty('auto_resolution')}
          onReset={reset('resolution')}
          disabled={!vgpu}
          reason={tr('gpuSvgaReason')}
          error={issueOf('resolution') ?? issueOf('auto_resolution') ?? (resBad ? tr('resInvalid') : undefined)}
          title={tr('resolution')}
          desc={hostDisplayDesc(host, tr, activeTargetDisplay, (d) =>
            tr('targetDisplayHint', {
              name: activeTargetDisplayTitle,
              w: d.width,
              h: d.height,
              scale: d.scale_pct || 100,
            }),
          )}
          block={
            <>
              <OptionCards
                label={tr('resolution')}
                value={resValue}
                onChange={(v) => {
                  const next = selectSettingsResolution({ value: v, form, base, autoPreset })
                  setCustomRes(next.forceCustomRes)
                  set(next.patch)
                }}
                options={buildResolutionOptions({
                  graphics: form.graphics,
                  autoPreset,
                  activePresets,
                  includeCustom: true,
                }).map((item) => {
                  if (item.kind === 'auto') {
                    const p = item.preset!
                    return {
                      value: item.value,
                      title: tr('resAuto'),
                      sub: tr('resAutoSub', { res: p.label }),
                      art: resArt(p.resolution),
                      badges: [p.hidpi ? tr('hidpiPresetBadge') : '', p.scaleBadge ?? '', tr('recommendedBadge')].filter(Boolean),
                    }
                  }
                  if (item.kind === 'custom') {
                    return {
                      value: item.value,
                      title: tr('resCustom'),
                      sub: tr('resCustomSub'),
                      art: <span className="screen-art custom" aria-hidden="true" />,
                    }
                  }
                  const p = item.preset!
                  return {
                    value: item.value,
                    title: p.label,
                    sub: p.hidpi ? hidpiLooksLike(p.resolution, tr) : undefined,
                    art: resArt(p.resolution),
                    badges: [
                      p.hidpi ? tr('hidpiPresetBadge') : '',
                      p.scaleBadge ?? '',
                      p.native ? tr('resNativeBadge') : '',
                      p.scaleToFit ? tr('resScaleToFitWindow') : '',
                      p.recommended ? tr('recommendedBadge') : '',
                    ].filter(Boolean),
                  }
                })}
              />
              {customRes && (
                <input
                  className="input rg-p-input mono res-input"
                  aria-label={tr('resolution')}
                  placeholder={form.borderless ? '5120x2880' : '2560x1600'}
                  autoFocus
                  value={form.resolution ?? ''}
                  onChange={(e) => set({ resolution: e.target.value })}
                  onBlur={() => {
                    const blurred = resolveCustomResBlur({
                      resolution: form.resolution,
                      autoResolution: form.auto_resolution,
                      forceCustomRes,
                      activePresets,
                    })
                    if (blurred.nextResolution !== undefined && blurred.nextResolution !== form.resolution) {
                      set({ resolution: blurred.nextResolution })
                    }
                    if (blurred.exitCustom) setCustomRes(false)
                  }}
                />
              )}
              {!form.borderless && hidpiAdvice && <div className="srow-desc res-advice">{hidpiAdvice}</div>}
            </>
          }
        />
        <SetRow
          {...rowProps('displays')}
          title={tr('displays')}
          desc={connectedDisplays.length > 1 ? tr('multiDisplayHint', { n: connectedDisplays.length }) : undefined}
          control={
            <Segmented
              label={tr('displays')}
              value={form.displays ?? 1}
              onChange={(displays) => set({ displays })}
              options={[1, 2, 3, 4].map((n) => ({ value: n, label: String(n) }))}
            />
          }
        />
      </SetGroup>
    </>
  )
}
