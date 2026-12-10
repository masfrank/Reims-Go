import { Minus, Moon, Search, Square, Sun, X } from 'lucide-react'
import React from 'react'
import { I18nKey, t } from '../i18n'
import type { TitleMenuProps } from '../lib/titleMenu'
import type { Locale } from '../types'
import { Tip } from '../ui/controls'
import { BrandMark } from '../ui/themeVisuals'
import { SidebarToggle, TitleMenus } from './TitleMenus'

interface Props {
  locale: Locale
  workspaceReady: boolean
  nativeTitlebar: boolean
  nativeMenuReady: boolean
  titleMenuProps: TitleMenuProps
  theme: 'light' | 'dark'
  canLight: boolean
  canDark: boolean
  onThemeToggle: () => void
  onOpenCommandPalette: () => void
  onMinimize: () => void
  onToggleMaximize: () => void
  onClose: () => void
}

export const Titlebar: React.FC<Props> = ({
  locale,
  workspaceReady,
  nativeTitlebar,
  nativeMenuReady,
  titleMenuProps,
  theme,
  canLight,
  canDark,
  onThemeToggle,
  onOpenCommandPalette,
  onMinimize,
  onToggleMaximize,
  onClose,
}) => {
  const tr = (k: I18nKey) => t(locale, k)

  return (
    <header
      className="titlebar rg-p-titlebar"
      data-native-titlebar={nativeTitlebar || undefined}
      onDoubleClick={nativeTitlebar ? undefined : onToggleMaximize}
    >
      <div className="titlebar-left-zone" onDoubleClick={(e) => e.stopPropagation()}>
        {!workspaceReady ? (
          <div className="brand rg-p-brand">
            <BrandMark className="brand-mark" />
            <span>Reims-Go</span>
          </div>
        ) : nativeTitlebar && nativeMenuReady ? (
          <div className="titlebar-left">
            <SidebarToggle {...titleMenuProps} mac />
            <div className="brand rg-p-brand">
              <BrandMark className="brand-mark" />
              <span>Reims-Go</span>
            </div>
          </div>
        ) : (
          <div className="titlebar-left-wrap">
            <TitleMenus
              {...titleMenuProps}
              brand={(
                <span className="brand rg-p-brand titlebar-brand-inline" aria-hidden="true">
                  <BrandMark className="brand-mark" />
                </span>
              )}
            />
          </div>
        )}
      </div>

      <div className="titlebar-center-zone" onDoubleClick={(e) => e.stopPropagation()}>
        {workspaceReady && (
          <button
            type="button"
            className="cmd-trigger"
            onClick={onOpenCommandPalette}
            aria-label={`${tr('searchShort')} (Ctrl+K)`}
          >
            <span className="cmd-trigger-left">
              <Search size={13} aria-hidden="true" />
              <span>{tr('searchShort')}</span>
            </span>
            <kbd className="cmd-trigger-kbd">Ctrl K</kbd>
          </button>
        )}
        <div className="rg-slot-anchor titlebar-center" data-rg-slot="titlebar.center" />
      </div>

      <div className="titlebar-right" onDoubleClick={(e) => e.stopPropagation()}>
        {workspaceReady && (
          <Tip label={tr('searchShort')} shortcut="Ctrl+K">
            <button
              type="button"
              className="theme-toggle cmd-trigger-compact"
              aria-label={tr('searchShort')}
              onClick={onOpenCommandPalette}
            >
              <Search size={14} aria-hidden="true" />
            </button>
          </Tip>
        )}
        {canLight && canDark && (
          <Tip label={tr(theme === 'light' ? 'themeSwitchDark' : 'themeSwitchLight')}>
            <button
              type="button"
              className="theme-toggle"
              aria-label={tr(theme === 'light' ? 'themeSwitchDark' : 'themeSwitchLight')}
              onClick={onThemeToggle}
            >
              {theme === 'light' ? <Moon size={14} aria-hidden="true" /> : <Sun size={14} aria-hidden="true" />}
            </button>
          </Tip>
        )}
        {!nativeTitlebar && (
          <div className="win-controls">
            <button type="button" className="win-btn" aria-label={tr('minimize')} onClick={onMinimize}>
              <Minus size={14} aria-hidden="true" />
            </button>
            <button type="button" className="win-btn" aria-label={tr('maximize')} onClick={onToggleMaximize}>
              <Square size={12} aria-hidden="true" />
            </button>
            <button type="button" className="win-btn close" aria-label={tr('closeWindow')} onClick={onClose}>
              <X size={15} aria-hidden="true" />
            </button>
          </div>
        )}
      </div>
    </header>
  )
}
