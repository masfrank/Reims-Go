import { Check } from 'lucide-react'
import React from 'react'
import '../i18n/domains/vm.gen'
import { I18nKey, t } from '../i18n'
import { taskDetail, taskInstallerPhase } from '../lib/tasks'
import { Locale, Task } from '../types'
import { Button } from '../ui/controls'

interface Props {
  locale: Locale
  name: string
  task?: Task
  onCancel?: (taskId: string) => void
  onContinueBackground?: () => void
  onViewLogs: () => void
}

const RADIUS = 82
const CIRCUMFERENCE = 2 * Math.PI * RADIUS

const VERIFY_STEP_RE = /\b(verif|check|valid|hash|sha|integrity|final|finish|mount|attach|bridge|boot|start)\w*/i
const PREP_STEP_RE = /\b(prepar|init|queue|wait|resolv|check\s*space)\w*/i

function resolvePhaseIndex(task: Task | undefined, stepText: string, pct: number | null): number {
  if (!task) return 0
  if (task.status === 'done') return 4
  if (taskInstallerPhase(task) === 'queued') return 0
  if (VERIFY_STEP_RE.test(stepText)) return 2
  if (PREP_STEP_RE.test(stepText) && (pct === null || pct < 5)) return 0
  if (pct !== null && pct >= 96 && taskInstallerPhase(task) !== 'downloading') return 2
  if (stepText || pct !== null || taskInstallerPhase(task) === 'downloading') return 1
  return 0
}

export const CreatingVMView: React.FC<Props> = ({
  locale,
  name,
  task,
  onCancel,
  onContinueBackground,
  onViewLogs,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const isDone = task?.status === 'done'
  const hasPct = !isDone && !!task && typeof task.percent === 'number' && task.percent >= 0
  const pct = isDone
    ? 100
    : hasPct
      ? Math.min(99, Math.max(0, Math.round(task!.percent)))
      : null

  const detail = task ? taskDetail(task) : ''
  const stepText = task?.step?.trim() || ''
  const queued = !!task && taskInstallerPhase(task) === 'queued'
  const ringPct = pct ?? 14
  const dashOffset = CIRCUMFERENCE * (1 - ringPct / 100)
  const phaseIdx = resolvePhaseIndex(task, stepText, pct)

  const phases = [
    {
      key: 'prep',
      label: tr('ritualPhasePrepare'),
      sub: queued ? tr('installersQueuedDesc') : (!task ? tr('creatingPreparing') : undefined),
    },
    {
      key: 'create',
      label: stepText || tr('ritualPhaseCreate'),
      sub: detail || undefined,
    },
    {
      key: 'verify',
      label: phaseIdx === 2 && stepText ? stepText : tr('ritualPhaseVerify'),
      sub: phaseIdx === 2 && detail ? detail : undefined,
    },
    {
      key: 'ready',
      label: tr('ritualPhaseReady'),
      sub: undefined,
    },
  ]

  return (
    <div className="ritual-stage v2-ritual-stage">
      <div className="ritual-inner">
        <header className="ritual-header">
          <h1>{isDone ? tr('toastCreated', { name }) : tr('ritualTitle', { name })}</h1>
          <p>{isDone ? tr('ritualPhaseReady') : tr('ritualWhisper')}</p>
        </header>

        <div className="ritual-split">
          <div
            className={`ritual-halo v2-ritual-halo${isDone ? ' is-done' : ''}`}
            role="progressbar"
            aria-valuenow={pct ?? undefined}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-label={isDone ? tr('ritualPhaseReady') : tr('creatingProgressTitle')}
          >
            <div className={`ritual-halo-aura${isDone ? ' v2-ritual-aura-done' : ''}`} aria-hidden="true" />
            <svg className="ritual-ring-svg" viewBox="0 0 184 184" aria-hidden="true">
              <circle className="ritual-ring-track" cx="92" cy="92" r={RADIUS} />
              <circle
                className={`ritual-ring-arc v2-ritual-ring-arc${isDone ? ' is-done' : ''}${pct === null ? ' is-pending' : ''}`}
                cx="92"
                cy="92"
                r={RADIUS}
                strokeDasharray={CIRCUMFERENCE}
                strokeDashoffset={dashOffset}
              />
            </svg>
            <div className="ritual-pct">
              {isDone ? (
                <span className="v2-ritual-done-check" aria-hidden="true">
                  <Check size={40} strokeWidth={2.5} />
                </span>
              ) : pct !== null ? (
                <>
                  <span className="ritual-pct-digit mono tnum">{pct}</span>
                  <span className="ritual-pct-sym">%</span>
                </>
              ) : (
                <span className="ritual-pct-digit v2-ritual-pending-dots" aria-hidden="true">…</span>
              )}
            </div>
          </div>

          <div className="ritual-phases">
            {phases.map((ph, idx) => {
              const state = isDone || idx < phaseIdx ? 'done' : idx === phaseIdx ? 'now' : 'wait'
              return (
                <div key={ph.key} className={`ritual-phase-row is-${state}`}>
                  <span className={`ritual-phase-mark is-${state}`} aria-hidden="true">
                    {state === 'done' ? <Check size={12} /> : <span className="ritual-phase-dot" />}
                  </span>
                  <div className="ritual-phase-copy">
                    <div className="ritual-phase-label">{ph.label}</div>
                    {state === 'now' && ph.sub && <div className="ritual-phase-sub">{ph.sub}</div>}
                  </div>
                </div>
              )
            })}
          </div>
        </div>

        <div className="ritual-actions">
          {!isDone && onContinueBackground && (
            <Button variant="secondary" onClick={onContinueBackground}>{tr('ritualBackground')}</Button>
          )}
          <Button variant="ghost" onClick={onViewLogs}>{tr('viewLogs')}</Button>
          {!isDone && task?.cancelable && onCancel && (
            <Button variant="ghost" onClick={() => onCancel(task.id)}>{tr('cancel')}</Button>
          )}
        </div>
      </div>
    </div>
  )
}
