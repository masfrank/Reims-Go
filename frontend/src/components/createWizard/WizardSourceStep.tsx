import React, { Suspense, lazy } from 'react'
import { I18nKey, locText, parseAppError, t } from '../../i18n'
import { STAMBHA_DRIVER_ID } from '../../lib/endpoints'
import { hasRestoreImagePicker } from '../../lib/guestDrivers'
import { ActiveInstallerMatch, taskInstallerPhase } from '../../lib/tasks'
import type { CreateOpts, DriverSummary, HostReport, Locale, Release, Task } from '../../types'
import { Button } from '../../ui/controls'
import { PopupSelect, SetGroup, SetRow } from '../../ui/settings'
import { api } from '../../wails'
import { RestoreImageSource } from '../RestoreImageSource'
import { SOURCES, type WizardDraft, WizardSourceMode } from './wizardDefaults'

const SchemaForm = lazy(() => import('../SchemaForm').then((m) => ({ default: m.SchemaForm })))

interface Props {
  locale: Locale
  host: HostReport
  drivers: DriverSummary[]
  driverID: string
  activeDriver: DriverSummary | undefined
  legacyDriver: boolean
  restoreField: string | undefined
  restorePath: string
  driverOpts: Record<string, unknown>
  driverCreating: boolean
  tasks: Task[]
  draft?: WizardDraft | null
  opts: CreateOpts
  releases: Release[] | null
  releasesErr: string
  needGB: number
  armImageTask?: Task
  isCached: (v: string) => boolean
  activeRelease: (v: string) => ActiveInstallerMatch | null
  onSelectDriver: (id: string) => void
  onDriverOpts: (next: Record<string, unknown>) => void
  onRestorePath: (path: string) => void
  onCancelTask: (id: string) => Promise<void>
  onErr: (msg: string) => void
  onSelectSource: (mode: WizardSourceMode) => void
  onPatchOpts: (patch: Partial<CreateOpts>) => void
  onPickFile: (field: 'installer' | 'disk', pattern: string) => Promise<void>
}

export const WizardSourceStep: React.FC<Props> = ({
  locale,
  host,
  drivers,
  driverID,
  activeDriver,
  legacyDriver,
  restoreField,
  restorePath,
  driverOpts,
  driverCreating,
  tasks,
  draft,
  opts,
  releases,
  releasesErr,
  needGB,
  armImageTask,
  isCached,
  activeRelease,
  onSelectDriver,
  onDriverOpts,
  onRestorePath,
  onCancelTask,
  onErr,
  onSelectSource,
  onPatchOpts,
  onPickFile,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)

  return (
    <div className="v2-wiz-stack">
      {drivers.length > 1 && (
        <SetGroup title={tr('wizardDriverGroup')}>
          <SetRow
            title={tr('wizardDriverType')}
            disabled={driverCreating}
            control={
              <PopupSelect
                label={tr('wizardDriverType')}
                value={driverID}
                options={drivers.map((d) => ({
                  value: d.id,
                  label: locText(d.name, locale, d.id),
                }))}
                onChange={onSelectDriver}
              />
            }
          />
        </SetGroup>
      )}

      {!activeDriver ? (
        <div className="notice notice-error" role="alert">{tr('wizardNoDriver')}</div>
      ) : !legacyDriver ? (
        <div className="stack-3">
          {restoreField && (
            <RestoreImageSource
              key={activeDriver.id}
              locale={locale}
              host={host}
              tasks={tasks}
              initialImage={draft?.restoreImage}
              disabled={driverCreating}
              selectedPath={restorePath}
              onPathChange={onRestorePath}
              onCancelTask={onCancelTask}
            />
          )}
          <SetGroup title={tr('wizardBasics')}>
            <SetRow
              title={tr('vmName')}
              disabled={driverCreating}
              control={
                <input
                  aria-label={tr('vmName')}
                  className="input rg-p-input"
                  value={opts.name}
                  onChange={(e) => onPatchOpts({ name: e.target.value })}
                />
              }
            />
          </SetGroup>
          {driverID === STAMBHA_DRIVER_ID && (
            <SetGroup title={tr('armRestoreGroup')}>
              <SetRow
                title={tr('armRestoreVersion')}
                desc={tr('armRestoreMediaHint')}
                control={
                  <Button
                    busy={armImageTask?.status === 'running'}
                    onClick={() => {
                      onErr('')
                      void api.DownloadARMImage().catch((e) => onErr(parseAppError(e).summary))
                    }}
                  >
                    {tr('armRestoreDownload')}
                  </Button>
                }
              />
              {armImageTask?.status === 'done' && armImageTask.result && (
                <SetRow
                  title={tr('armRestoreDownloaded')}
                  desc={<span className="mono path-text">{armImageTask.result}</span>}
                />
              )}
            </SetGroup>
          )}
          {activeDriver.create_schema && (
            <Suspense fallback={null}>
              <SchemaForm
                key={activeDriver.id}
                locale={locale}
                schema={activeDriver.create_schema}
                values={driverOpts}
                disabled={driverCreating}
                hideFields={restoreField ? [restoreField] : undefined}
                onChange={onDriverOpts}
                pathFields={driverID === STAMBHA_DRIVER_ID ? {
                  boot_volume: true,
                  raw_disk: '*.qcow2;*.raw;*.img',
                  usb_image: '*.raw;*.img;*.bin',
                } : undefined}
                filePicker={activeDriver.builtin ? {
                  supports: (prop) => hasRestoreImagePicker(activeDriver, prop),
                  pick: (label) => api.PickFile(label, '*.ipsw'),
                } : undefined}
              />
            </Suspense>
          )}
        </div>
      ) : (
        <>
          <div className="source-cards v2-wiz-source-grid" role="radiogroup" aria-label={tr('step1')}>
            {SOURCES.map((s) => {
              const Icon = s.icon
              const on = opts.source_mode === s.mode
              return (
                <label key={s.mode} className="source-card v2-wiz-source-card" data-selected={on || undefined}>
                  <input
                    type="radio"
                    name="source"
                    checked={on}
                    onChange={() => onSelectSource(s.mode)}
                  />
                  <span className={`source-icon source-icon-${s.mode} v2-wiz-source-icon`} aria-hidden="true">
                    <Icon size={20} />
                  </span>
                  <span className="source-title v2-wiz-source-title">
                    {tr(s.title)}
                    {s.mode === 'offline' && (
                      <span className="badge rg-p-badge badge-accent">{tr('recommendedBadge')}</span>
                    )}
                  </span>
                  <span className="source-sub v2-wiz-source-sub">{tr(s.sub)}</span>
                </label>
              )
            })}
          </div>
          <div className="rg-slot-anchor" data-rg-slot="create.source" />

          <div className="v2-wiz-source-detail">
            <SetGroup>
              {opts.source_mode === 'apple' && (
                <SetRow
                  title={tr('macosVersion')}
                  control={
                    <PopupSelect
                      id="vm-macos"
                      label={tr('macosVersion')}
                      value={opts.macos || 'tahoe'}
                      onChange={(macos) => onPatchOpts({ macos })}
                      options={[{ value: 'tahoe', label: 'macOS Tahoe' }]}
                    />
                  }
                />
              )}
              {opts.source_mode === 'offline' && (
                <SetRow
                  title={tr('macosVersion')}
                  desc={releasesErr
                    ? <span className="warn-text">{tr('offlineListFailedDetail', { err: releasesErr })}</span>
                    : needGB > 0 && host.free_disk_gb > 0 && host.free_disk_gb < needGB + 10
                      ? <span className="warn-text">{tr('offlineSpaceWarn', { free: host.free_disk_gb.toFixed(0), need: needGB })}</span>
                      : tr('offlineHint')}
                  control={!releases
                    ? <span className="muted">{releasesErr ? '—' : tr('offlineLoading')}</span>
                    : (
                      <PopupSelect
                        id="vm-release"
                        label={tr('macosVersion')}
                        value={opts.macos}
                        onChange={(macos) => onPatchOpts({ macos })}
                        options={releases.map((r) => {
                          const active = activeRelease(r.version)
                          const statusTag = isCached(r.version)
                            ? tr('offlineCached')
                            : active
                              ? tr(taskInstallerPhase(active.primary) === 'queued' ? 'offlineQueued' : 'offlineDownloading')
                              : ''
                          return {
                            value: r.version,
                            label: `macOS ${r.version}`,
                            detail: `${(r.size / 1e9).toFixed(1)} GB${statusTag ? ` · ${statusTag}` : ''}`,
                          }
                        })}
                      />
                    )}
                />
              )}
              {(opts.source_mode === 'installer' || opts.source_mode === 'disk') && (() => {
                const isInstaller = opts.source_mode === 'installer'
                const file = (isInstaller ? opts.installer : opts.disk) ?? ''
                return (
                  <SetRow
                    title={tr(isInstaller ? 'srcInstallerTitle' : 'srcDiskTitle')}
                    desc={file ? <span className="mono path-text" title={file}>{file}</span> : tr('wizNoFile')}
                    control={
                      <Button onClick={() => (isInstaller
                        ? void onPickFile('installer', '*.img;*.dmg')
                        : void onPickFile('disk', '*.qcow2;*.img;*.vmdk;*.raw'))}
                      >
                        {tr('wizChooseFile')}
                      </Button>
                    }
                  />
                )
              })()}
            </SetGroup>
          </div>
        </>
      )}
    </div>
  )
}
