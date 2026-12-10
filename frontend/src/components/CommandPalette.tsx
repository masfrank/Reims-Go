import * as Dialog from '@radix-ui/react-dialog'
import {
  AppWindow,
  Disc,
  FileSearch,
  Info,
  LayoutGrid,
  Monitor,
  Moon,
  Play,
  Plus,
  Puzzle,
  Search,
  Settings,
  Sun,
  Terminal,
  Wrench,
} from 'lucide-react'
import React, { useEffect, useId, useMemo, useRef, useState } from 'react'
import { I18nKey, localeDir, t } from '../i18n'
import { isMacOSDriver } from '../lib/endpoints'
import { vmRefKey } from '../lib/vmRef'
import type { Locale, VMListItem } from '../types'

interface CommandPaletteItem {
  id: string
  group: 'vm' | 'switch' | 'nav'
  groupLabel: string
  label: string
  hint?: string
  shortcut?: string
  icon: React.ReactNode
  art?: React.ReactNode
  keywords?: string
  run: () => void
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  locale: Locale
  theme: 'light' | 'dark'
  canToggleTheme: boolean
  vms: VMListItem[]
  transitions: Record<string, string>
  displayNames: Record<string, string>
  selectedVM?: VMListItem
  hostAdviceCount: number
  renderVMIcon: (vm: VMListItem, size: number) => React.ReactNode
  onSelectOverview: () => void
  onSelectVM: (refKey: string) => void
  onPrimaryVM: (refKey: string) => void
  onOpenVMSettings: () => void
  onNewVM: () => void
  onOpenImages: () => void
  onOpenPlugins: () => void
  onOpenHost: () => void
  onOpenTroubleshoot: () => void
  onOpenPreferences: () => void
  onOpenAbout: () => void
  onOpenLogs: () => void
  onToggleTheme: () => void
}

export const CommandPalette: React.FC<Props> = ({
  open,
  onOpenChange,
  locale,
  theme,
  canToggleTheme,
  vms,
  transitions,
  displayNames,
  selectedVM,
  hostAdviceCount,
  renderVMIcon,
  onSelectOverview,
  onSelectVM,
  onPrimaryVM,
  onOpenVMSettings,
  onNewVM,
  onOpenImages,
  onOpenPlugins,
  onOpenHost,
  onOpenTroubleshoot,
  onOpenPreferences,
  onOpenAbout,
  onOpenLogs,
  onToggleTheme,
}) => {
  const tr = (k: I18nKey, v?: Record<string, string | number>) => t(locale, k, v)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const keyboardNavRef = useRef(false)
  const listboxId = useId()

  useEffect(() => {
    if (open) {
      setQuery('')
      setActiveIndex(0)
      keyboardNavRef.current = false
      requestAnimationFrame(() => inputRef.current?.focus())
    }
  }, [open])

  const items = useMemo<CommandPaletteItem[]>(() => {
    const out: CommandPaletteItem[] = []
    const selKey = selectedVM ? vmRefKey(selectedVM) : ''
    const selState = selectedVM ? (transitions[selKey] ?? selectedVM.state) : ''
    const selName = selectedVM ? (displayNames[selKey] || selectedVM.name) : ''

    if (selectedVM) {
      out.push({
        id: 'vm-primary',
        group: 'vm',
        groupLabel: selName,
        label: selState === 'running' ? tr('showWindow') : selState === 'suspended' ? tr('resume') : tr('start'),
        shortcut: '↵',
        icon: selState === 'running' ? <AppWindow size={13} aria-hidden="true" /> : <Play size={13} aria-hidden="true" />,
        keywords: `${selName} start resume focus window`,
        run: () => onPrimaryVM(selKey),
      })
      if (isMacOSDriver(selectedVM.driver_id) && selState !== 'suspended' && selState !== 'suspending' && selState !== 'resuming') {
        out.push({
          id: 'vm-settings',
          group: 'vm',
          groupLabel: selName,
          label: tr('settings'),
          icon: <Settings size={13} aria-hidden="true" />,
          keywords: `${selName} config settings`,
          run: onOpenVMSettings,
        })
      }
      out.push({
        id: 'vm-logs',
        group: 'vm',
        groupLabel: selName,
        label: tr('viewLogs'),
        icon: <FileSearch size={13} aria-hidden="true" />,
        keywords: `${selName} logs serial qemu`,
        run: onOpenLogs,
      })
    }

    for (const vm of vms) {
      const key = vmRefKey(vm)
      if (key === selKey) continue
      const label = displayNames[key] || vm.name
      const st = transitions[key] ?? vm.state
      out.push({
        id: `switch-${key}`,
        group: 'switch',
        groupLabel: tr('cmdGroupSwitchVM'),
        label,
        hint: tr(`state_${st}` as I18nKey),
        icon: <Monitor size={13} aria-hidden="true" />,
        art: renderVMIcon(vm, 24),
        keywords: `${label} ${vm.name} ${st}`,
        run: () => onSelectVM(key),
      })
    }

    out.push(
      {
        id: 'nav-overview',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('sidebarVMs'),
        icon: <LayoutGrid size={13} aria-hidden="true" />,
        keywords: 'overview vm list',
        run: onSelectOverview,
      },
      {
        id: 'nav-new-vm',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('newVM'),
        shortcut: 'Ctrl N',
        icon: <Plus size={13} aria-hidden="true" />,
        keywords: 'create new vm wizard',
        run: onNewVM,
      },
      {
        id: 'nav-host',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('cmdOpenHostHealth'),
        hint: hostAdviceCount > 0 ? tr('cmdOpenHostHealthHint', { n: hostAdviceCount }) : undefined,
        icon: <Monitor size={13} aria-hidden="true" />,
        keywords: 'host health engine runtime whpx',
        run: onOpenHost,
      },
      {
        id: 'nav-troubleshoot',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('troubleshootTitle'),
        icon: <Wrench size={13} aria-hidden="true" />,
        keywords: 'troubleshoot diagnostics safe mode aslr force quit',
        run: onOpenTroubleshoot,
      },
      {
        id: 'nav-images',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('sidebarInstallers'),
        icon: <Disc size={13} aria-hidden="true" />,
        keywords: 'images installers ipsw recovery',
        run: onOpenImages,
      },
      {
        id: 'nav-plugins',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('sidebarPlugins'),
        icon: <Puzzle size={13} aria-hidden="true" />,
        keywords: 'plugins extensions themes market',
        run: onOpenPlugins,
      },
      {
        id: 'nav-prefs',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('sidebarSettings'),
        shortcut: 'Ctrl ,',
        icon: <Settings size={13} aria-hidden="true" />,
        keywords: 'preferences settings locale data root',
        run: onOpenPreferences,
      },
      {
        id: 'nav-about',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('helpAbout'),
        icon: <Info size={13} aria-hidden="true" />,
        keywords: 'about version update channel license',
        run: onOpenAbout,
      },
      {
        id: 'nav-logs',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr('logButton'),
        shortcut: 'Ctrl L',
        icon: <Terminal size={13} aria-hidden="true" />,
        keywords: 'logs console terminal',
        run: onOpenLogs,
      },
    )

    if (canToggleTheme) {
      out.push({
        id: 'nav-theme',
        group: 'nav',
        groupLabel: tr('cmdGroupNav'),
        label: tr(theme === 'light' ? 'cmdSwitchDark' : 'cmdSwitchLight'),
        icon: theme === 'light' ? <Moon size={13} aria-hidden="true" /> : <Sun size={13} aria-hidden="true" />,
        keywords: 'theme appearance dark light',
        run: onToggleTheme,
      })
    }

    return out
  }, [
    selectedVM, vms, transitions, displayNames, hostAdviceCount, theme, canToggleTheme, locale,
    renderVMIcon, onPrimaryVM, onOpenVMSettings, onOpenLogs, onSelectVM, onSelectOverview,
    onNewVM, onOpenHost, onOpenTroubleshoot, onOpenImages, onOpenPlugins, onOpenPreferences, onToggleTheme,
  ])

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return items
    return items.filter((it) =>
      `${it.label} ${it.hint ?? ''} ${it.groupLabel} ${it.keywords ?? ''}`.toLowerCase().includes(q),
    )
  }, [items, query])

  useEffect(() => {
    setActiveIndex(0)
  }, [query])

  const activeItem = filtered[activeIndex]
  const activeOptionId = activeItem ? `cmdk-opt-${activeItem.id}` : undefined

  useEffect(() => {
    if (!open || !keyboardNavRef.current || !activeOptionId) return
    keyboardNavRef.current = false
    const el = listRef.current?.querySelector<HTMLElement>(`#${CSS.escape(activeOptionId)}`)
    el?.scrollIntoView({ block: 'nearest' })
  }, [open, activeIndex, activeOptionId])

  const runItem = (item: CommandPaletteItem) => {
    onOpenChange(false)
    item.run()
  }

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      keyboardNavRef.current = true
      setActiveIndex((i) => (filtered.length === 0 ? 0 : (i + 1) % filtered.length))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      keyboardNavRef.current = true
      setActiveIndex((i) => (filtered.length === 0 ? 0 : (i - 1 + filtered.length) % filtered.length))
    } else if (e.key === 'Enter' && activeItem) {
      e.preventDefault()
      runItem(activeItem)
    }
  }

  const grouped = useMemo(() => {
    const groups: { label: string; rows: { item: CommandPaletteItem; index: number }[] }[] = []
    filtered.forEach((item, index) => {
      const last = groups[groups.length - 1]
      if (!last || last.label !== item.groupLabel) {
        groups.push({ label: item.groupLabel, rows: [{ item, index }] })
      } else {
        last.rows.push({ item, index })
      }
    })
    return groups
  }, [filtered])

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="cmdk-overlay" />
        <Dialog.Content
          className="cmdk-dialog rg-p-dialog"
          dir={localeDir(locale)}
          aria-label={tr('searchShort')}
          onKeyDown={onKeyDown}
        >
          <Dialog.Title className="sr-only">{tr('searchShort')}</Dialog.Title>
          <div className="cmdk-search-bar">
            <Search size={16} className="cmdk-search-ic" aria-hidden="true" />
            <input
              ref={inputRef}
              type="text"
              role="combobox"
              aria-expanded={open}
              aria-controls={listboxId}
              aria-autocomplete="list"
              aria-activedescendant={activeOptionId}
              className="cmdk-input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={tr('cmdPalettePlaceholder')}
              aria-label={tr('cmdPalettePlaceholder')}
            />
            <kbd className="cmdk-kbd">ESC</kbd>
          </div>

          <div ref={listRef} id={listboxId} className="cmdk-list" role="listbox">
            {grouped.length === 0 ? (
              <div className="cmdk-empty">{tr('cmdEmpty')}</div>
            ) : (
              grouped.map((g, gIdx) => (
                <div key={g.label} className={`cmdk-group${gIdx > 0 ? ' has-sep' : ''}`}>
                  <div className="cmdk-group-title">{g.label}</div>
                  {g.rows.map(({ item, index }) => {
                    const active = index === activeIndex
                    return (
                      <button
                        key={item.id}
                        id={`cmdk-opt-${item.id}`}
                        type="button"
                        role="option"
                        aria-selected={active}
                        className={`cmdk-row${active ? ' is-active' : ''}`}
                        onMouseEnter={() => { keyboardNavRef.current = false; setActiveIndex(index) }}
                        onClick={() => runItem(item)}
                      >
                        <span className="cmdk-row-left">
                          {item.art ? (
                            <span className="cmdk-art">{item.art}</span>
                          ) : (
                            <span className={`cmdk-ic-box${active ? ' is-active' : ''}`}>{item.icon}</span>
                          )}
                          <span className="cmdk-row-label">{item.label}</span>
                          {item.hint && <span className="cmdk-row-hint">{item.hint}</span>}
                        </span>
                        {item.shortcut && <kbd className="cmdk-kbd">{item.shortcut}</kbd>}
                      </button>
                    )
                  })}
                </div>
              ))
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
