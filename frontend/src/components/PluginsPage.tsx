import * as Menu from '@radix-ui/react-dropdown-menu'
import {
  AlertTriangle, Blocks, ChevronRight, ExternalLink, FolderOpen, PackagePlus, Palette,
  RefreshCw, Settings2, ShieldAlert, ShieldCheck, Trash2,
} from 'lucide-react'
import React, { useEffect, useMemo, useRef, useState } from 'react'
import '../i18n/domains/plugins.gen'
import '../i18n/domains/settings.gen'
import { I18nKey, locText, parseAppError, t } from '../i18n'
import {
  ActiveThemePayload, CustomThemeScheme, Locale, PluginInfo, PluginUIContributions, ScanReport, ViewContribution,
} from '../types'
import { Button, IconButton, Tip } from '../ui/controls'
import { Modal } from '../ui/dialog'
import { ActionMenu } from '../ui/menu'
import { PopupSelect, Segmented, Switch } from '../ui/settings'
import { api } from '../wails'
import { PluginDialogs } from './PluginDialogs'
import { PluginMarket } from './PluginMarket'
import { PluginAppIcon, PluginApprovalBody, PluginSearchInput, PluginTrustBadge } from './PluginParts'

// Search only earns its space once the list is long enough to scan.
const SEARCH_THRESHOLD = 12
// A manual refresh spins at least this long so the click visibly lands.
const MIN_SPIN_MS = 500
const PLUGIN_MARKET_SUBMIT_URL = 'https://github.com/reims-go/plugins#如何上架插件'

interface Props {
  locale: Locale
  appearance: 'light' | 'dark'
  safeMode?: boolean
  runtimeCommit?: string
  onRefresh: () => void
  onError: (title: string, e: unknown) => void
  onThemeChanged?: () => void
  /** Switches the app language (used after enabling a language pack). */
  onLocaleSwitch?: (l: Locale) => void
  onOpenView?: (view: ViewContribution, vm?: string) => void
  onNavigate?: (target: { page?: string; vm?: string }) => void
}

// VM-only settings are edited in each VM's settings.
function hasAppSettings(p: PluginInfo): boolean {
  const schema = p.settings
  if (!schema) return false
  return Object.values(schema.properties ?? {}).some((prop) => {
    const scope = prop['x-scope'] || schema['x-scope'] || 'app'
    return scope === 'app' || scope === 'both'
  })
}

/** Top-level Plugins & Themes management page. */
export const PluginsPage: React.FC<Props> = ({
  locale, appearance, safeMode, runtimeCommit, onRefresh, onError, onThemeChanged, onLocaleSwitch, onOpenView, onNavigate,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [activeTab, setActiveTab] = useState<'installed' | 'market'>('installed')
  const [query, setQuery] = useState('')
  const [plugins, setPlugins] = useState<PluginInfo[]>([])
  const [contribs, setContribs] = useState<PluginUIContributions | null>(null)
  const [activeTheme, setActiveTheme] = useState<ActiveThemePayload | null>(null)
  const [loading, setLoading] = useState(true)
  const [busyID, setBusyID] = useState('')
  const [approveTarget, setApproveTarget] = useState<PluginInfo | null>(null)
  const [approveReport, setApproveReport] = useState<ScanReport | null>(null)
  const [approveChecked, setApproveChecked] = useState(false)
  const approveTargetIDRef = useRef('')
  const [settingsTarget, setSettingsTarget] = useState<PluginInfo | null>(null)
  const settingsRuntimeWarning = plugins.find((p) => p.id === settingsTarget?.id)?.runtime_warning
  const [settingsValues, setSettingsValues] = useState<Record<string, unknown>>({})
  const settingsSaveQueuesRef = useRef(new Map<string, Promise<void>>())
  const [removeTarget, setRemoveTarget] = useState<PluginInfo | null>(null)
  const [disableTarget, setDisableTarget] = useState<PluginInfo | null>(null)
  const [deleteSchemeTarget, setDeleteSchemeTarget] = useState<CustomThemeScheme | null>(null)

  // Static risk scan of a .zip, shown before it is installed
  const [scanModal, setScanModal] = useState<{ archivePath: string; report: ScanReport } | null>(null)
  // Permissions & capabilities inspection modal for an installed plugin
  const [permTarget, setPermTarget] = useState<PluginInfo | null>(null)
  const [permReport, setPermReport] = useState<ScanReport | null>(null)
  const [permLoading, setPermLoading] = useState(false)
  const [permError, setPermError] = useState('')
  const permTargetIDRef = useRef('')
  const [scanBusy, setScanBusy] = useState(false)

  // Mount the market (and touch the network) only after its tab is opened.
  const [marketOpened, setMarketOpened] = useState(false)
  const [marketRefresh, setMarketRefresh] = useState(0)
  const [marketBusy, setMarketBusy] = useState(false)
  const [reloading, setReloading] = useState(false)

  const [schemeEditorOpen, setSchemeEditorOpen] = useState(false)
  const [schemeName, setSchemeName] = useState('')
  const [seedAccent, setSeedAccent] = useState('#007aff')
  const [seedSurface, setSeedSurface] = useState('')
  const [builtinExpanded, setBuiltinExpanded] = useState(false)

  const reload = async () => {
    try {
      const [list, ui, th] = await Promise.all([api.ListPlugins(), api.GetPluginUIContributions(), api.GetActiveTheme()])
      setPlugins(list ?? [])
      setContribs(ui)
      setActiveTheme(th)
      return { ui, th }
    } catch (e) {
      onError(tr('pluginFailLoad'), e)
      return null
    } finally {
      setLoading(false)
    }
  }

  const manualReload = async () => {
    setReloading(true)
    const started = Date.now()
    await reload()
    const wait = MIN_SPIN_MS - (Date.now() - started)
    if (wait > 0) await new Promise((r) => window.setTimeout(r, wait))
    setReloading(false)
  }

  // Enabling a language pack means the user wants that language: switch to
  // its first locale unless the current one is already among them.
  const adoptPluginLocale = (p: PluginInfo) => {
    const tags = p.locales ?? []
    if (tags.length > 0 && !tags.includes(locale)) onLocaleSwitch?.(tags[0])
  }

  // Enabling a theme plugin from the market switches to its first theme only
  // while the user is still on the built-in default theme.
  const adoptPluginTheme = async (
    p: PluginInfo,
    ui: PluginUIContributions | null | undefined,
    currentTheme: ActiveThemePayload | null | undefined,
  ) => {
    if (safeMode) return
    const curID = currentTheme?.theme_id ?? ''
    if (curID && curID !== 'builtin.theme.default') return
    const matched = (ui?.themes ?? []).find((th) => th.pluginId === p.id)
    if (!matched) return
    try {
      await api.SetActiveTheme(matched.id, '')
      setActiveTheme(await api.GetActiveTheme())
    } catch (e) {
      onError(tr('pluginFailSwitchTheme'), e)
    }
  }

  const onMarketChanged = async ({ enabled }: { enabled?: PluginInfo }) => {
    const latest = await reload()
    if (enabled) {
      await adoptPluginTheme(enabled, latest?.ui, latest?.th)
      adoptPluginLocale(enabled)
    }
    onRefresh()
    onThemeChanged?.()
  }

  useEffect(() => { void reload() }, [safeMode, runtimeCommit, locale])

  useEffect(() => { if (activeTab === 'market') setMarketOpened(true) }, [activeTab])

  const togglePlugin = async (p: PluginInfo, enable: boolean, confirmed = false) => {
    // Disabling a plugin that still owns VMs leaves them "driver unavailable": say so first.
    if (!enable && p.in_use && !confirmed) {
      setDisableTarget(p)
      return
    }
    if (enable && p.needs_approval) {
      approveTargetIDRef.current = p.id
      setApproveChecked(false)
      setApproveReport(null)
      setApproveTarget(p)
      void api.ScanInstalledPlugin(p.id)
        .then((rep) => {
          if (approveTargetIDRef.current === p.id) setApproveReport(rep)
        })
        .catch((e) => console.warn('[plugins] ScanInstalledPlugin failed:', p.id, e))
      return
    }
    setBusyID(p.id)
    try {
      if (enable) await api.EnablePlugin(p.id, false)
      else await api.DisablePlugin(p.id)
      await reload()
      onRefresh()
      onThemeChanged?.()
      if (enable) adoptPluginLocale(p)
    } catch (e) {
      onError(tr('pluginFailToggle'), e)
    } finally {
      setBusyID('')
    }
  }

  const closeApprove = () => {
    approveTargetIDRef.current = ''
    setApproveTarget(null)
    setApproveReport(null)
  }

  const confirmApprove = async () => {
    if (!approveTarget || !approveChecked) return
    const target = approveTarget
    closeApprove()
    setBusyID(target.id)
    try {
      await api.EnablePlugin(target.id, true)
      await reload()
      onRefresh()
      onThemeChanged?.()
      adoptPluginLocale(target)
    } catch (e) {
      onError(tr('pluginFailEnable'), e)
    } finally {
      setBusyID('')
    }
  }

  const importLocalZip = async () => {
    try {
      const path = await api.PickFile(tr('pluginImportTitle'), '*.zip')
      if (!path) return
      setScanBusy(true)
      const report = await api.InspectPluginArchive(path)
      setScanModal({ archivePath: path, report })
    } catch (e) {
      onError(tr('pluginFailScan'), e)
    } finally {
      setScanBusy(false)
    }
  }

  const confirmInstallScannedArchive = async () => {
    if (!scanModal || scanModal.report.hard_blocked) return
    const archivePath = scanModal.archivePath
    setScanBusy(true)
    try {
      await api.InstallPluginArchive(archivePath)
      setScanModal(null)
      await reload()
      onRefresh()
    } catch (e) {
      onError(tr('pluginFailImport'), e)
    } finally {
      setScanBusy(false)
    }
  }

  const openPermDialog = (p: PluginInfo) => {
    permTargetIDRef.current = p.id
    setPermTarget(p)
    setPermReport(null)
    setPermError('')
    setPermLoading(true)
    void api.ScanInstalledPlugin(p.id)
      .then((rep) => { if (permTargetIDRef.current === p.id) setPermReport(rep) })
      .catch((e) => {
        console.warn('[plugins] ScanInstalledPlugin failed:', p.id, e)
        if (permTargetIDRef.current === p.id) setPermError(parseAppError(e).summary || tr('pluginFailScan'))
      })
      .finally(() => { if (permTargetIDRef.current === p.id) setPermLoading(false) })
  }

  const closePermDialog = () => {
    permTargetIDRef.current = ''
    setPermTarget(null)
    setPermReport(null)
    setPermError('')
    setPermLoading(false)
  }

  const linkDevDir = async () => {
    try {
      const dir = await api.PickDirectory(tr('pluginLinkDevTitle'))
      if (!dir) return
      await api.LinkPluginDev(dir)
      await reload()
      onRefresh()
    } catch (e) {
      onError(tr('pluginFailLinkDev'), e)
    }
  }

  const removePlugin = async (p: PluginInfo) => {
    setBusyID(p.id)
    try {
      await api.RemovePlugin(p.id, false)
      await reload()
      onRefresh()
      onThemeChanged?.()
    } catch (e) {
      onError(tr('pluginFailRemove'), e)
    } finally {
      setBusyID('')
    }
  }

  const openPluginSettings = async (p: PluginInfo) => {
    try {
      const vals = hasAppSettings(p) ? await api.GetPluginSettings(p.id, '') : null
      setSettingsValues((vals ?? {}) as Record<string, unknown>)
      setSettingsTarget(p)
    } catch (e) {
      onError(tr('pluginFailLoadSettings'), e)
    }
  }

  const savePluginSettings = async (patch: Record<string, unknown>) => {
    setSettingsValues((current) => ({ ...current, ...patch }))
    const target = settingsTarget
    if (!target) return
    const previous = settingsSaveQueuesRef.current.get(target.id) ?? Promise.resolve()
    const save = previous.catch((error) => {
      console.warn('[plugins] previous settings save failed:', error)
    }).then(() => api.SetPluginSettings(target.id, '', patch))
    settingsSaveQueuesRef.current.set(target.id, save)
    try {
      await save
      onRefresh()
    } catch (e) {
      onError(tr('pluginFailSaveSettings'), e)
    } finally {
      if (settingsSaveQueuesRef.current.get(target.id) === save) {
        settingsSaveQueuesRef.current.delete(target.id)
      }
    }
  }

  const selectTheme = async (themeID: string, schemeID = '') => {
    try {
      await api.SetActiveTheme(themeID, schemeID)
      await reload()
      onThemeChanged?.()
    } catch (e) {
      onError(tr('pluginFailSwitchTheme'), e)
    }
  }

  const saveScheme = async () => {
    if (!activeTheme || !schemeName.trim()) return
    const id = `custom-${Date.now()}`
    const scheme: CustomThemeScheme = {
      id,
      theme_id: activeTheme.theme_id,
      name: schemeName.trim(),
      appearance,
      seeds: {
        accent: seedAccent,
        ...(seedSurface.trim() ? { surface: seedSurface.trim() } : {}),
      },
    }
    try {
      await api.SaveCustomThemeScheme(scheme)
      await api.SetActiveTheme(activeTheme.theme_id, id)
      setSchemeEditorOpen(false)
      setSchemeName('')
      setSeedSurface('')
      await reload()
      onThemeChanged?.()
    } catch (e) {
      onError(tr('pluginFailSaveScheme'), e)
    }
  }

  const deleteScheme = async (schemeID: string) => {
    try {
      await api.DeleteCustomThemeScheme(schemeID)
      await reload()
      onThemeChanged?.()
    } catch (e) {
      onError(tr('pluginFailDeleteScheme'), e)
    }
  }

  const q = query.trim().toLowerCase()
  const matchesFilter = (p: PluginInfo) => {
    if (!q) return true
    const name = locText(p.name, locale, p.id).toLowerCase()
    const desc = locText(p.description, locale, '').toLowerCase()
    return name.includes(q) || desc.includes(q) || p.id.toLowerCase().includes(q)
  }

  // System plugins are part of the host and never listed; builtins keep backend order.
  const builtins = useMemo(() => plugins.filter((p) => p.source === 'builtin'), [plugins])
  const external = useMemo(() => plugins.filter((p) => p.source !== 'builtin'), [plugins])
  const filteredBuiltins = useMemo(() => builtins.filter(matchesFilter), [builtins, q, locale])
  const filteredExternal = useMemo(() => external.filter(matchesFilter), [external, q, locale])
  const themes = contribs?.themes ?? []
  const settingsPanelsOf = (id: string) => contribs?.asset_token
    ? (contribs.panels ?? []).filter((panel) => panel.slot === 'settings.plugin' && panel.pluginId === id)
    : []
  const presetSchemes = activeTheme?.theme?.schemes ?? []
  const customSchemes = (activeTheme?.custom_schemes ?? []).filter((s) => s.theme_id === activeTheme?.theme_id)

  // The switch already says on/off, so only surface states that need attention.
  const stateBadge = (p: PluginInfo) => {
    if (p.state === 'degraded') return <span className="badge rg-p-badge badge-warn">{tr('pluginStateDegraded')}</span>
    if (p.state === 'failed') return <span className="badge rg-p-badge badge-warn">{tr('pluginStateFailed')}</span>
    if (p.state === 'pending' && p.enabled) return <span className="badge rg-p-badge">{tr('pluginStatePending')}</span>
    return null
  }

  const renderRow = (p: PluginInfo) => {
    const isBuiltin = p.source === 'builtin'
    const perms = p.permissions ?? []
    const highPerms = perms.filter((x) => x.level === 'high')
    const desc = locText(p.description, locale, '')
    const fault = p.error || p.degraded_reason
    const alert = fault || (p.needs_approval && highPerms.length > 0 ? tr('pluginHighRiskNotice') : '')

    const canConfigure = hasAppSettings(p) || settingsPanelsOf(p.id).length > 0
    const hasSecondaryActions = canConfigure || p.removable

    const title = locText(p.name, locale, p.id)
    const rawHref = (p.homepage || '').trim()
    const href = /^https:\/\//i.test(rawHref) ? rawHref : ''

    return (
      <div className={`row plugin-row${p.enabled ? ' is-enabled' : ''}`} key={p.id}>
        <PluginAppIcon plugin={p} size="md" />
        <div className="row-main">
          <div className="row-title">
            {href ? (
              <a
                className="plugin-row-name plugin-title-link"
                href={href}
                title={href}
                onClick={(ev) => {
                  ev.preventDefault()
                  void api.OpenURL(href).catch((err) => onError(tr('failGeneric'), err))
                }}
              >
                {title}
              </a>
            ) : (
              <span className="plugin-row-name">{title}</span>
            )}
            {stateBadge(p)}
          </div>
          {desc && <div className="row-sub plugin-row-desc" title={desc}>{desc}</div>}
          {!isBuiltin && (
            <div className="row-sub plugin-row-meta">
              <PluginTrustBadge locale={locale} trust={p.trust} publisher={p.publisher} />
              <span className="plugin-meta-sep" aria-hidden="true">·</span>
              <span className="mono">v{p.version}</span>
              <span className="plugin-meta-sep" aria-hidden="true">·</span>
              <button
                type="button"
                className={`plugin-perm-btn${highPerms.length > 0 ? ' is-high' : ''}`}
                onClick={() => openPermDialog(p)}
              >
                {highPerms.length > 0
                  ? <ShieldAlert size={12} aria-hidden="true" />
                  : <ShieldCheck size={12} aria-hidden="true" />}
                <span>{tr('pluginPermCount', { count: perms.length })}</span>
              </button>
            </div>
          )}
          {alert && (
            <div className="row-sub plugin-row-alert">
              {fault ? <AlertTriangle size={12} aria-hidden="true" /> : <ShieldAlert size={12} aria-hidden="true" />}
              <span>{alert}</span>
            </div>
          )}
          {p.runtime_warning && (
            <div className="row-sub plugin-row-alert">
              <AlertTriangle size={12} aria-hidden="true" />
              <span>{p.runtime_warning}</span>
            </div>
          )}
        </div>
        <div className="row-right">
          {hasSecondaryActions && (
            <ActionMenu locale={locale} label={tr('more')} small>
              {canConfigure && (
                <Menu.Item className="menu-item rg-p-menu-item" onSelect={() => void openPluginSettings(p)}>
                  <Settings2 size={14} aria-hidden="true" />
                  <span>{tr('pluginSettings')}</span>
                </Menu.Item>
              )}
              {p.removable && (
                <Menu.Item
                  className="menu-item rg-p-menu-item danger"
                  disabled={p.in_use || busyID === p.id}
                  onSelect={() => setRemoveTarget(p)}
                >
                  <Trash2 size={14} aria-hidden="true" />
                  <span>{p.in_use ? tr('pluginInUse') : tr('pluginRemove')}</span>
                </Menu.Item>
              )}
            </ActionMenu>
          )}
          {p.system ? (
            // Locked on: a disabled switch keeps the column aligned; the
            // wrapper lets the tooltip work on a disabled control.
            <Tip label={tr('pluginAlwaysOn')}>
              <span className="plugin-row-locked" tabIndex={0}>
                <Switch label={locText(p.name, locale, p.id)} checked disabled onChange={() => {}} />
              </span>
            </Tip>
          ) : (
            <Switch
              label={locText(p.name, locale, p.id)}
              disabled={busyID === p.id || (!!safeMode && !isBuiltin)}
              checked={p.enabled}
              onChange={(checked) => void togglePlugin(p, checked)}
            />
          )}
        </div>
      </div>
    )
  }

  const showThemeHero = themes.length > 0 && !q
  const showSearch = plugins.length > SEARCH_THRESHOLD
  const noMatches = !loading && !!q && filteredBuiltins.length === 0 && filteredExternal.length === 0

  return (
    <div className="page plugins-page">
      <header className="page-head">
        <div className="page-title plugins-page-title">
          <h1>{tr('sidebarPlugins')}</h1>
        </div>
        <div className="actions">
          {activeTab === 'installed' && showSearch && (
            <PluginSearchInput
              value={query}
              onChange={setQuery}
              placeholder={tr('pluginSearchPlaceholder')}
            />
          )}
          <Segmented
            label={tr('sidebarPlugins')}
            value={activeTab}
            onChange={setActiveTab}
            options={[
              { value: 'installed', label: tr('pluginTabInstalled') },
              { value: 'market', label: tr('pluginTabMarket') },
            ]}
          />
          <Button variant="secondary" disabled={scanBusy} icon={<PackagePlus size={14} aria-hidden="true" />} onClick={importLocalZip}>
            {tr('pluginImportBtn')}
          </Button>
          <IconButton
            label={activeTab === 'market' ? tr('pluginMarketRefresh') : tr('refresh')}
            icon={<RefreshCw size={15} className={(activeTab === 'market' ? marketBusy : reloading) ? 'spin' : undefined} />}
            disabled={activeTab === 'market' ? marketBusy : reloading}
            onClick={() => activeTab === 'market' ? setMarketRefresh((n) => n + 1) : void manualReload()}
          />
          <ActionMenu locale={locale} label={tr('more')}>
            <Menu.Item className="menu-item rg-p-menu-item" onSelect={() => void linkDevDir()}>
              <FolderOpen size={14} aria-hidden="true" />
              <span>{tr('pluginLinkDevBtn')}</span>
            </Menu.Item>
            <Menu.Item
              className="menu-item rg-p-menu-item"
              onSelect={() => void api.OpenURL(PLUGIN_MARKET_SUBMIT_URL).catch((e) => onError(tr('failGeneric'), e))}
            >
              <ExternalLink size={14} aria-hidden="true" />
              <span>{tr('pluginSubmitBtn')}</span>
            </Menu.Item>
          </ActionMenu>
        </div>
      </header>

      {marketOpened && (
        <div hidden={activeTab !== 'market'}>
          <PluginMarket
            locale={locale} safeMode={safeMode} installed={plugins} refreshSignal={marketRefresh}
            onBusyChange={setMarketBusy} onChanged={onMarketChanged} onError={onError}
          />
        </div>
      )}

      {activeTab === 'installed' && (
        <>
          {showThemeHero && (
            <div className="plugin-theme-row-card">
              <div className="plugin-theme-row-top">
                <div className="plugin-theme-row-left">
                  <span className="tile-badge tile-badge-lg is-violet" aria-hidden="true"><Palette size={17} /></span>
                  <div className="plugin-theme-row-title">{tr('pluginThemeSection')}</div>
                </div>
                <div className="hstack">
                  <PopupSelect
                    label={tr('pluginThemePackLabel')}
                    value={activeTheme?.theme_id || 'builtin.theme.default'}
                    options={themes.map((th) => ({
                      value: th.id,
                      label: locText(th.name, locale, th.id),
                      disabled: !!safeMode && th.id !== 'builtin.theme.default',
                    }))}
                    onChange={(id) => { if (!safeMode) void selectTheme(id) }}
                  />
                  {activeTheme && activeTheme.theme_id !== 'builtin.theme.default' && (
                    <Button variant="secondary" icon={<Palette size={13} aria-hidden="true" />} onClick={() => setSchemeEditorOpen(true)}>
                      {tr('pluginNewScheme')}
                    </Button>
                  )}
                </div>
              </div>

              {activeTheme && activeTheme.theme_id !== 'builtin.theme.default' && (
                <div className="theme-scheme-strip">
                  <span className="muted" style={{ fontSize: 'var(--fs-12)' }}>{tr('pluginColorSchemes')}</span>
                  <div className="theme-scheme-chips" role="radiogroup" aria-label={tr('pluginColorSchemes')}>
                    <button
                      type="button" role="radio" aria-checked={!activeTheme.active_scheme}
                      className={`plugin-pill${!activeTheme.active_scheme ? ' is-active' : ''}`}
                      onClick={() => void selectTheme(activeTheme.theme_id, '')}
                    >{tr('pluginSchemeDefault')}</button>
                    {presetSchemes.map((s) => (
                      <button
                        key={s.id} type="button" role="radio" aria-checked={activeTheme.active_scheme === s.id}
                        className={`plugin-pill${activeTheme.active_scheme === s.id ? ' is-active' : ''}`}
                        onClick={() => void selectTheme(activeTheme.theme_id, s.id)}
                      >
                        {s.seeds?.accent && <span className="plugins-scheme-dot" style={{ background: s.seeds.accent }} aria-hidden="true" />}
                        {locText(s.name, locale, s.id)}
                      </button>
                    ))}
                    {customSchemes.map((s) => (
                      <span className="hstack" style={{ gap: 2 }} key={s.id}>
                        <button
                          type="button" role="radio" aria-checked={activeTheme.active_scheme === s.id}
                          className={`plugin-pill${activeTheme.active_scheme === s.id ? ' is-active' : ''}`}
                          onClick={() => void selectTheme(activeTheme.theme_id, s.id)}
                        >
                          {s.seeds?.accent && <span className="plugins-scheme-dot" style={{ background: s.seeds.accent }} aria-hidden="true" />}
                          {s.name}
                        </button>
                        <IconButton small label={tr('pluginDeleteScheme')} icon={<Trash2 size={12} />} onClick={() => setDeleteSchemeTarget(s)} />
                      </span>
                    ))}
                  </div>
                </div>
              )}
            </div>
          )}

          {noMatches && <div className="plugins-empty">{tr('pluginSearchEmpty')}</div>}

          {filteredExternal.length > 0 && (
            <section className="section">
              <div className="section-title"><span>{tr('pluginExternalSection')}</span></div>
              <div className="list">{filteredExternal.map(renderRow)}</div>
            </section>
          )}

          {(loading || filteredBuiltins.length > 0) && (() => {
            const showBuiltins = builtinExpanded || q.length > 0
            return (
              <div className="plugin-builtin-fold">
                <button type="button" className="plugin-builtin-fold-head" aria-expanded={showBuiltins} onClick={() => setBuiltinExpanded((v) => !v)}>
                  <span className="plugin-theme-row-left">
                    <span className="tile-badge tile-badge-lg is-slate" aria-hidden="true"><Blocks size={17} /></span>
                    <span className="plugin-theme-row-title">{tr('pluginBuiltinSection')}</span>
                    {!loading && <span className="row-sub">{filteredBuiltins.length}</span>}
                  </span>
                  <ChevronRight size={14} className={`muted health-chev${showBuiltins ? ' is-open' : ''}`} aria-hidden="true" />
                </button>
                {showBuiltins && (
                  <div className="plugin-builtin-fold-body">
                    {loading ? (
                      <div className="skeleton-list" role="status" aria-label={tr('sidebarPlugins')}>
                        {[0, 1, 2].map((i) => (
                          <div className="skeleton-row" key={i} aria-hidden="true">
                            <div className="skeleton-stack"><div className="skeleton-bar w-title" /><div className="skeleton-bar w-sub" /></div>
                            <div className="skeleton-bar w-btn" />
                          </div>
                        ))}
                      </div>
                    ) : (
                      <div className="list plugin-builtin-inner-list">{filteredBuiltins.map(renderRow)}</div>
                    )}
                  </div>
                )}
              </div>
            )
          })()}

          <div className="rg-slot-anchor" data-rg-slot="settings.plugin" />
        </>
      )}

      <PluginDialogs
        locale={locale} appearance={appearance} assetToken={contribs?.asset_token ?? ''}
        scanModal={scanModal} scanBusy={scanBusy}
        onCloseScan={() => setScanModal(null)} onConfirmScanInstall={() => void confirmInstallScannedArchive()}
        approveTarget={approveTarget} approveReport={approveReport} approveChecked={approveChecked}
        onApproveChecked={setApproveChecked} onCloseApprove={closeApprove} onConfirmApprove={() => void confirmApprove()}
        settingsTarget={settingsTarget} settingsRuntimeWarning={settingsRuntimeWarning}
        hasAppSettings={hasAppSettings} settingsValues={settingsValues}
        settingsPanels={settingsTarget ? settingsPanelsOf(settingsTarget.id) : []}
        onSaveSettings={(patch) => void savePluginSettings(patch)} onCloseSettings={() => setSettingsTarget(null)}
        onOpenView={onOpenView} onNavigate={onNavigate}
        disableTarget={disableTarget} onCloseDisable={() => setDisableTarget(null)}
        onConfirmDisable={(target) => { setDisableTarget(null); void togglePlugin(target, false, true) }}
        removeTarget={removeTarget} onCloseRemove={() => setRemoveTarget(null)}
        onConfirmRemove={(target) => { setRemoveTarget(null); void removePlugin(target) }}
        deleteSchemeTarget={deleteSchemeTarget} onCloseDeleteScheme={() => setDeleteSchemeTarget(null)}
        onConfirmDeleteScheme={(target) => { setDeleteSchemeTarget(null); void deleteScheme(target.id) }}
        schemeEditorOpen={schemeEditorOpen} schemeName={schemeName} seedAccent={seedAccent} seedSurface={seedSurface}
        onSchemeName={setSchemeName} onSeedAccent={setSeedAccent} onSeedSurface={setSeedSurface}
        onCloseSchemeEditor={() => setSchemeEditorOpen(false)} onSaveScheme={() => void saveScheme()}
      />

      {permTarget && (
        <Modal
          title={tr('pluginScanCapabilitiesSection')}
          subtitle={`${locText(permTarget.name, locale, permTarget.id)} · v${permTarget.version}`}
          closeLabel={tr('close')}
          onClose={closePermDialog}
        >
          <div className="dialog-body">
            {permError && (
              <div className="notice notice-error" role="alert">
                <span className="notice-main">
                  <ShieldAlert size={15} className="notice-icon" aria-hidden="true" />
                  <span className="notice-text">
                    <span className="notice-title">{tr('pluginFailScan')}</span>
                    {permError !== tr('pluginFailScan') && <span className="notice-sub">{permError}</span>}
                  </span>
                </span>
                <Button variant="ghost" onClick={() => openPermDialog(permTarget)}>{tr('refresh')}</Button>
              </div>
            )}
            {permReport?.headline && (
              <div className={`notice ${permReport.hard_blocked ? 'notice-error' : permReport.needs_approval ? 'notice-warn' : 'notice-ok'}`}>
                <span className="notice-main">
                  <span>{locText(permReport.headline, locale, '')}</span>
                </span>
              </div>
            )}
            <PluginApprovalBody locale={locale} plugin={permTarget} report={permReport} />
            {permLoading && <div className="row-sub muted">…</div>}
          </div>
          <div className="dialog-foot">
            <span className="muted mono" style={{ fontSize: 'var(--fs-11)' }}>{permTarget.id}</span>
            <Button variant="primary" onClick={closePermDialog}>{tr('pluginDone')}</Button>
          </div>
        </Modal>
      )}
    </div>
  )
}
