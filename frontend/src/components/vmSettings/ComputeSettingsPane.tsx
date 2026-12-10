import { Cpu } from 'lucide-react'
import React from 'react'
import { I18nKey, t } from '../../i18n'
import {
  MEMORY_MARKS,
  memorySafeLimitGB,
  parseMemoryGB,
  recommendedCPUs,
  recommendedMemoryGB,
} from '../../lib/format'
import { applyKernelIrqchip, kernelIrqchipHint, parseKernelIrqchip } from '../../lib/optimizations'
import type { HostReport, Locale, Optimization, SetOpts, VMAffinityStatus, VMDetail } from '../../types'
import { Button } from '../../ui/controls'
import { RangeField, Segmented, SetGroup, SetRow, Switch } from '../../ui/settings'
import { formatAffinitySummary } from '../AffinityDialog'

type Field = Exclude<keyof SetOpts, 'name' | 'env'>

interface Props {
  locale: Locale
  host: HostReport
  detail: VMDetail
  form: SetOpts
  base: SetOpts
  irqOpt?: Optimization
  affinityStatus: VMAffinityStatus | null
  openingSched: boolean
  onOpenAffinity?: () => void
  onOpenScheduling: () => void
  dirty: (f: Field) => boolean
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

export const ComputeSettingsPane: React.FC<Props> = ({
  locale,
  host,
  detail,
  form,
  base,
  irqOpt,
  affinityStatus,
  openingSched,
  onOpenAffinity,
  onOpenScheduling,
  dirty,
  issueOf,
  rowProps,
  set,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const threads = Math.max(host.logical_cpus || 0, 1)
  const cpuRec = recommendedCPUs(host)
  const memRec = recommendedMemoryGB(host)
  const memSafe = memorySafeLimitGB(host)
  const memMax = Math.max(Math.floor((host.total_ram_gb || 16) * 0.85), memRec, 4)
  const memGB = Math.round(parseMemoryGB(form.memory) ?? memRec)
  const irqMode = parseKernelIrqchip(form.extra_args)
  const cpuOver = (form.cpus ?? 0) > threads - 2 && threads > 2
  const memOver = memGB > memSafe
  const nestedVirtAvailable = host.whpx === 'ready' && host.whpx_caps?.nested_vmx && !host.needs_cold_reboot_workaround

  return (
    <>
      <SetGroup title={tr('factCPU')}>
        <SetRow
          {...rowProps('cpus')}
          title={tr('vcpus')}
          desc={cpuOver ? <span className="warn-text">{tr('cpuOverHint')}</span> : tr('cpuRecHint', { rec: cpuRec, n: threads })}
          block={
            <RangeField
              label={tr('vcpus')}
              value={form.cpus ?? cpuRec}
              min={1}
              max={threads}
              unit={tr('coresUnit')}
              onChange={(cpus) => set({ cpus })}
              recommend={[Math.min(4, cpuRec), cpuRec]}
              warnFrom={threads > 2 ? threads - 1 : undefined}
              marks={[1, 2, 4, 6, 8, 12, 16, 24, 32, 48, 64].concat(threads).map((n) => ({ value: n, label: String(n) }))}
            />
          }
        />
        {onOpenAffinity && (
          <SetRow
            title={tr('affinityTitle')}
            desc={affinityStatus ? `${formatAffinitySummary(locale, affinityStatus)} · ${tr('affinityRowDesc')}` : tr('affinityRowDesc')}
            control={
              <Button variant="secondary" icon={<Cpu size={13} aria-hidden="true" />} onClick={onOpenAffinity}>
                {tr('affinityConfigure')}
              </Button>
            }
          />
        )}
      </SetGroup>
      <SetGroup title={tr('factMemory')}>
        <SetRow
          {...rowProps('memory')}
          title={tr('guestMemory')}
          desc={memOver
            ? <span className="warn-text">{tr('memOverHint')}</span>
            : host.commit_avail_gb > 0
              ? tr('memCommitHint', { avail: host.commit_avail_gb.toFixed(1), rec: memRec })
              : tr('memRecHint', { rec: memRec, n: host.total_ram_gb.toFixed(0) })}
          block={
            <RangeField
              label={tr('guestMemory')}
              value={memGB}
              min={2}
              max={memMax}
              unit="GB"
              onChange={(gb) => set({ memory: `${gb}G` })}
              recommend={[Math.min(4, memRec), memRec]}
              warnFrom={memSafe + 1}
              marks={MEMORY_MARKS.concat(memMax).map((n) => ({ value: n, label: String(n) }))}
            />
          }
        />
      </SetGroup>
      <SetGroup title={tr('groupPerformance')}>
        <SetRow
          {...rowProps('extra_args')}
          dirty={parseKernelIrqchip(form.extra_args) !== parseKernelIrqchip(base.extra_args)}
          onReset={() => set({ extra_args: applyKernelIrqchip(form.extra_args, parseKernelIrqchip(base.extra_args)) })}
          error={undefined}
          field={undefined}
          title={tr('kernelIrqchipLabel')}
          desc={<span className={irqOpt?.detail?.startsWith('0x') ? 'warn-text' : undefined}>{kernelIrqchipHint(locale, irqOpt)}</span>}
          control={
            <Segmented
              label={tr('kernelIrqchipLabel')}
              value={irqMode}
              onChange={(mode) => set({ extra_args: applyKernelIrqchip(form.extra_args, mode) })}
              options={[
                { value: 'auto', label: tr('kernelIrqchipAuto') },
                { value: 'on', label: tr('kernelIrqchipOn'), disabled: !irqOpt?.supported },
                { value: 'off', label: tr('kernelIrqchipOff') },
              ]}
            />
          }
        />
        <SetRow
          {...rowProps('nested_virt')}
          title={tr('nestedVirtLabel')}
          desc={tr(nestedVirtAvailable ? 'nestedVirtDesc' : 'nestedVirtUnavailable')}
          error={detail.nested_virt_invalid && !dirty('nested_virt') ? tr('nestedVirtInvalid') : issueOf('nested_virt')}
          control={
            <Switch
              label={tr('nestedVirtLabel')}
              checked={!!form.nested_virt}
              disabled={!nestedVirtAvailable && !form.nested_virt}
              onChange={(nested_virt) => set({ nested_virt })}
            />
          }
        />
        <SetRow
          title={tr('optSchedTitle')}
          desc={
            host.processor_scheduling === 'background'
              ? tr('optSchedNowBackground')
              : host.processor_scheduling
                ? <span className="warn-text">{tr('optSchedNowPrograms')}</span>
                : tr('optSchedSub')
          }
          control={<Button variant="secondary" busy={openingSched} onClick={onOpenScheduling}>{tr('optSchedOpen')}</Button>}
        />
      </SetGroup>
    </>
  )
}
