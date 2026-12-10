import * as Menu from '@radix-ui/react-dropdown-menu'
import { Check, PanelLeft } from 'lucide-react'
import React, { useRef, useState } from 'react'
import { localeDir, t } from '../i18n'
import { hasVisibleDialog } from '../lib/dialogState'
import { buildTitleMenus, MENU_IDS, runMenuCommand, type MenuId, type MenuRow, type TitleMenuProps } from '../lib/titleMenu'
import { useVMStats } from '../lib/vmStats'
import { Tip } from '../ui/controls'

const HOVER_CLICK_GUARD_MS = 300

export function SidebarToggle({ locale, sidebarOpen, onToggleSidebar, mac, disabled }: Pick<TitleMenuProps, 'locale' | 'sidebarOpen' | 'onToggleSidebar'> & { mac?: boolean; disabled?: boolean }) {
  const label = t(locale, sidebarOpen ? 'hideSidebar' : 'showSidebar')
  return (
    <Tip label={label} shortcut={mac ? '⌘B' : 'Ctrl+B'} disabled={disabled}>
      <button type="button" className="titlebar-icon" aria-label={label} aria-pressed={sidebarOpen} onClick={onToggleSidebar}>
        <PanelLeft size={16} aria-hidden="true" />
      </button>
    </Tip>
  )
}

/**
 * The title bar's left side: a sidebar toggle and a small menu bar (VM / View /
 * Help) that lists every command with its shortcut, so the keyboard paths are
 * discoverable and still reachable with the sidebar hidden. Once one menu is
 * open, hovering the next title switches to it, as in a native menu bar.
 */
export const TitleMenus: React.FC<TitleMenuProps & { brand?: React.ReactNode }> = (props) => {
  const { locale, vm, themeMode } = props
  const [menuState, setMenuState] = useState<{ id: MenuId | null; switched: boolean }>({ id: null, switched: false })
  const openRef = useRef<MenuId | null>(null)
  const navRef = useRef<HTMLElement>(null)
  const hoverOpenedRef = useRef<{ id: MenuId; at: number } | null>(null)
  const openedByPointerRef = useRef(false)
  const pointerClosedRef = useRef(false)

  const setActiveMenu = (next: MenuId | null, switched: boolean) => {
    openRef.current = next
    setMenuState({ id: next, switched })
  }

  const running = vm?.state === 'running'
  const stats = useVMStats(vm?.driver_id ?? '', running && vm.features.fullscreen && vm.graphics !== 'vmware-svga' ? vm.name : null, running)
  const menus = buildTitleMenus(props, stats?.running ? stats.window_fullscreen : undefined)

  const renderRow = (row: MenuRow, index: number) => {
    if (row.kind === 'separator') return <Menu.Separator key={index} className="menu-sep" />
    if (row.kind === 'label') return <Menu.Label key={index} className="menu-group-label">{row.label}</Menu.Label>
    const onSelect = () => runMenuCommand(props, row.command)
    const label = <span className="menu-label">{row.label}</span>
    const shortcut = row.shortcut && <kbd className="menu-shortcut">{row.shortcut}</kbd>
    const indicator = <Menu.ItemIndicator className="menu-check"><Check size={13} /></Menu.ItemIndicator>
    if (row.kind === 'radio') return (
      <Menu.RadioItem key={row.command} className="menu-item rg-p-menu-item menu-item-check" value={row.command} disabled={row.disabled}>
        {indicator}{label}
      </Menu.RadioItem>
    )
    if (row.kind === 'check') return (
      <Menu.CheckboxItem key={row.command} className="menu-item rg-p-menu-item menu-item-check" checked={row.checked} disabled={row.disabled} onSelect={onSelect}>
        {indicator}{label}{shortcut}
      </Menu.CheckboxItem>
    )
    return (
      <Menu.Item key={row.command} className={`menu-item rg-p-menu-item${row.danger ? ' danger' : ''}`} disabled={row.disabled} onSelect={onSelect}>
        {label}{shortcut}
      </Menu.Item>
    )
  }

  const renderRows = (rows: MenuRow[]) => {
    const firstRadio = rows.findIndex((row) => row.kind === 'radio')
    if (firstRadio === -1) return rows.map(renderRow)
    const radioRows = rows.filter((row) => row.kind === 'radio')
    return (
      <>
        {rows.slice(0, firstRadio).map(renderRow)}
        <Menu.RadioGroup value={`theme:${themeMode}`} onValueChange={(value) => {
          const row = radioRows.find((entry) => entry.kind === 'radio' && entry.command === value)
          if (row?.kind === 'radio') runMenuCommand(props, row.command)
        }}>
          {radioRows.map(renderRow)}
        </Menu.RadioGroup>
        {rows.slice(firstRadio + radioRows.length).map((row, i) => renderRow(row, firstRadio + radioRows.length + i))}
      </>
    )
  }

  // `indented`: the menu has check marks, so every row shares their indent.
  const menu = (id: MenuId, label: string, content: React.ReactNode, indented = false) => (
    <Menu.Root
      key={id}
      dir={localeDir(locale)}
      modal={false}
      open={menuState.id === id}
      onOpenChange={(o) => {
        if (o) {
          hoverOpenedRef.current = null
          pointerClosedRef.current = false
          setActiveMenu(id, openRef.current !== null && openRef.current !== id)
        } else if (openRef.current === id) {
          hoverOpenedRef.current = null
          setActiveMenu(null, false)
        }
      }}
    >
      <Menu.Trigger asChild>
        <button
          type="button"
          className="titlebar-menu"
          onPointerEnter={(e) => {
            if (e.pointerType !== 'mouse') return
            if (openRef.current && openRef.current !== id) {
              openedByPointerRef.current = true
              pointerClosedRef.current = false
              hoverOpenedRef.current = { id, at: performance.now() }
              setActiveMenu(id, true)
            }
          }}
          onPointerDown={(e) => {
            if (e.button === 0 && !e.ctrlKey) {
              openedByPointerRef.current = true
            }
            const h = hoverOpenedRef.current
            if (
              e.pointerType === 'mouse'
              && e.button === 0
              && !e.ctrlKey
              && openRef.current === id
              && h
              && h.id === id
              && performance.now() - h.at < HOVER_CLICK_GUARD_MS
            ) {
              hoverOpenedRef.current = null
              e.preventDefault()
            }
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ' || e.key === 'ArrowDown') {
              openedByPointerRef.current = false
            }
          }}
        >
          {label}
        </button>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content
          className={`menu rg-p-menu titlebar-menu-content${indented ? ' menu-indented' : ''}`}
          data-menubar-switch={menuState.switched ? 'true' : undefined}
          align="start"
          sideOffset={4}
          collisionPadding={8}
          onPointerDownCapture={(e) => {
            if (!(e.target as HTMLElement | null)?.closest('[data-disabled]')) {
              pointerClosedRef.current = true
            }
          }}
          onKeyDownCapture={() => {
            pointerClosedRef.current = false
          }}
          onPointerDownOutside={(e) => {
            const orig = e.detail.originalEvent
            const target = e.target instanceof Element ? e.target : (e.target as Node | null)?.parentElement ?? null
            const trigger = target?.closest('button.titlebar-menu') ?? null
            if (orig.button === 0 && !orig.ctrlKey && trigger && navRef.current?.contains(trigger)) {
              e.preventDefault()
              return
            }
            pointerClosedRef.current = true
          }}
          onCloseAutoFocus={(e) => {
            // Prevent Radix's deferred setTimeout(0) focus restoration from pulling focus
            // back to the old trigger when switching to a sibling menu (which triggers
            // onFocusOutside on the newly opened menu), when closed via pointer, or when
            // an item opens a modal dialog.
            if (
              openRef.current !== null
              || openedByPointerRef.current
              || pointerClosedRef.current
              || hasVisibleDialog()
            ) {
              e.preventDefault()
            }
          }}
          onKeyDown={(e) => {
            if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
            e.preventDefault()
            const isRTL = navRef.current ? getComputedStyle(navRef.current).direction === 'rtl' : false
            const delta = (e.key === 'ArrowRight') !== isRTL ? 1 : -1
            const idx = MENU_IDS.indexOf(id)
            const nextId = MENU_IDS[(idx + delta + MENU_IDS.length) % MENU_IDS.length]
            hoverOpenedRef.current = null
            openedByPointerRef.current = false
            pointerClosedRef.current = false
            setActiveMenu(nextId, true)
          }}
        >
          {content}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )

  return (
    <div className="titlebar-left" onDoubleClick={(e) => e.stopPropagation()}>
      <SidebarToggle {...props} disabled={menuState.id !== null} />
      {props.brand && (
        <>
          {props.brand}
          <span className="titlebar-sep" aria-hidden="true" />
        </>
      )}
      <nav ref={navRef} className="titlebar-menus" aria-label={t(locale, 'menuBar')}>
        {MENU_IDS.map((id) => menu(id, menus[id].label, renderRows(menus[id].rows), id === 'view'))}
      </nav>
    </div>
  )
}
