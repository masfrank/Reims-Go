import { useCallback, useEffect, useState } from 'react'
import { locText } from '../i18n'
import { buildSafePluginAssetURL } from './pluginAssets'
import {
  closePluginDialog,
  closePluginView,
  emptyPluginViewState,
  matchViewCondition,
  openPluginView,
  pluginViewKey,
  prunePluginViews,
  type PluginViewRoute,
  type PluginViewState,
} from './pluginViewRouter'
import { vmRefKey } from './vmRef'
import type {
  ActiveThemePayload,
  AppState,
  AutoInstallerProviderView,
  Locale,
  PluginUIContributions,
  VMListItem,
  ViewContribution,
} from '../types'
import { api } from '../wails'

export type PluginViewMeta = {
  title?: string
  badge?: { text: string; tone: string }
}

export function usePluginViews(opts: {
  state: AppState | null
  vms: VMListItem[]
  selected: string
  selectedVM: VMListItem | undefined
  theme: 'light' | 'dark'
  locale: Locale
  pageIDs: readonly string[]
  settingsPageID: string
  setSelectedPage: (id: string) => void
  findVM: (ref: string | null | undefined) => VMListItem | undefined
  onOpenError: (error: unknown) => void
}) {
  const {
    state, vms, selected, selectedVM, theme, locale,
    pageIDs, settingsPageID, setSelectedPage, findVM, onOpenError,
  } = opts

  const [pluginUI, setPluginUI] = useState<PluginUIContributions | null>(null)
  const [pluginViewState, setPluginViewState] = useState<PluginViewState>(emptyPluginViewState)
  const [pluginViewMeta, setPluginViewMeta] = useState<Record<string, PluginViewMeta>>({})
  const [activeThemePayload, setActiveThemePayload] = useState<ActiveThemePayload | null>(null)
  const [themeRevision, setThemeRevision] = useState(0)
  const [autoInstallers, setAutoInstallers] = useState<AutoInstallerProviderView[]>([])

  const bumpThemeRevision = useCallback(() => setThemeRevision((r) => r + 1), [])
  const resetViews = useCallback(() => setPluginViewState(emptyPluginViewState), [])

  useEffect(() => {
    let live = true
    api.GetActiveTheme().then((payload) => {
      if (live) setActiveThemePayload(payload)
    }).catch((e) => console.warn('[app] GetActiveTheme failed:', e))
    api.GetPluginUIContributions().then((contributions) => {
      if (live) setPluginUI(contributions)
    }).catch((e) => {
      console.warn('[app] GetPluginUIContributions failed:', e)
      if (live) setPluginUI((previous) => previous ?? {} as PluginUIContributions)
    })
    api.ListAutoInstallers('').then((list) => {
      if (live) setAutoInstallers(list ?? [])
    }).catch((e) => {
      console.warn('[app] ListAutoInstallers failed:', e)
      if (live) setAutoInstallers([])
    })
    return () => { live = false }
  }, [themeRevision, state?.safe_mode, locale])

  const pluginViews = pluginUI?.views ?? []

  const viewAvailable = (view: ViewContribution, vmRef?: string) => {
    const vm = vmRef ? findVM(vmRef) : undefined
    return matchViewCondition(view.when, { vmState: vm ? state?.transitions[vmRefKey(vm)] ?? vm.state : '', theme })
  }

  const findRouteView = (route: PluginViewRoute) =>
    pluginViews.find((view) => (view.pluginId ?? '') === route.pluginId && view.id === route.viewId && view.location === route.location)

  useEffect(() => {
    const valid = new Set(pluginViews.map((view) => pluginViewKey({ pluginId: view.pluginId ?? '', viewId: view.id })))
    setPluginViewState((current) => prunePluginViews(
      current,
      valid,
      (vm) => !!vm && vms.some((item) => vmRefKey(item) === vm),
      (route) => {
        const view = findRouteView(route)
        return !!view && viewAvailable(view, route.vm)
      },
    ))
    setPluginViewMeta((current) => Object.fromEntries(Object.entries(current).filter(([key]) => valid.has(key))))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pluginUI?.views, state?.vms, state?.transitions, selected, theme])

  const openView = (view: ViewContribution, targetVM?: string) => {
    const route: PluginViewRoute = {
      pluginId: view.pluginId ?? '',
      viewId: view.id,
      location: view.location as PluginViewRoute['location'],
      vm: targetVM,
      from: selected,
    }
    if (view.location === 'vm.tab') {
      const target = findVM(targetVM || (selectedVM ? vmRefKey(selectedVM) : ''))
      if (!target) throw new Error('A valid VM is required for this view')
      route.vm = vmRefKey(target)
    }
    if (!route.vm && view.when?.split('==')[0].trim() === 'vmState' && selectedVM) {
      route.vm = vmRefKey(selectedVM)
    }
    if (!viewAvailable(view, route.vm)) throw new Error('This view is not available in the current state')
    if (view.location === 'vm.tab') setSelectedPage(route.vm!)
    else if (view.location === 'settings') setSelectedPage(settingsPageID)
    setPluginViewState((current) => openPluginView(current, route))
  }

  const openViewFromClick = (view: ViewContribution, targetVM?: string) => {
    try {
      openView(view, targetVM)
    } catch (error) {
      onOpenError(error)
    }
  }

  const closeView = () => {
    const result = closePluginView(pluginViewState)
    setPluginViewState(result.state)
    if (result.page && (pageIDs.includes(result.page) || findVM(result.page))) {
      setSelectedPage(result.page)
    }
    return { closed: result.closed }
  }

  const closeDialog = (route: PluginViewRoute) => {
    setPluginViewState((current) => closePluginDialog(current, route))
    return { closed: true }
  }

  const updateViewMetadata = (view: ViewContribution, metadata: PluginViewMeta) => {
    const key = pluginViewKey({ pluginId: view.pluginId ?? '', viewId: view.id })
    setPluginViewMeta((current) => ({ ...current, [key]: { ...current[key], ...metadata } }))
  }

  const routedView = pluginViewState.route ? findRouteView(pluginViewState.route) : undefined
  const activePluginView = routedView && viewAvailable(routedView, pluginViewState.route?.vm) ? routedView : undefined
  const activePluginRoute = activePluginView ? pluginViewState.route : null

  const activeVMRef = selectedVM ? vmRefKey(selectedVM) : undefined
  const settingsPluginViews = pluginViews
    .filter((view) => view.location === 'settings' && viewAvailable(view, activeVMRef))
    .map((view) => {
      const key = pluginViewKey({ pluginId: view.pluginId ?? '', viewId: view.id })
      return {
        id: key,
        title: locText(view.title, locale, view.id),
        badge: pluginViewMeta[key]?.badge?.text,
        onOpen: () => openViewFromClick(view),
      }
    })

  const sidebarPluginViews = pluginViews
    .filter((view) => view.location === 'sidebar' && viewAvailable(view, activeVMRef))
    .map((view) => {
      const key = pluginViewKey({ pluginId: view.pluginId ?? '', viewId: view.id })
      const icon = view.icon ? buildSafePluginAssetURL(pluginUI?.asset_token ?? '', view.pluginId, view.icon) ?? undefined : undefined
      return {
        id: `__plugin_view__:${key}`,
        view,
        title: locText(view.title, locale, view.id),
        badge: pluginViewMeta[key]?.badge?.text,
        icon,
      }
    })

  const vmTabViews = selectedVM
    ? pluginViews.filter((view) => view.location === 'vm.tab' && viewAvailable(view, vmRefKey(selectedVM)))
    : []

  return {
    pluginUI,
    pluginViewState,
    pluginViewMeta,
    activeThemePayload,
    autoInstallers,
    bumpThemeRevision,
    resetViews,
    openView,
    openViewFromClick,
    closeView,
    closeDialog,
    updateViewMetadata,
    findRouteView,
    activePluginView,
    activePluginRoute,
    settingsPluginViews,
    sidebarPluginViews,
    vmTabViews,
  }
}
