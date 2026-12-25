import { lazy, Suspense, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { selectRunningAgentCount, useAppStore } from '../store/useAppStore'
import { Icon } from './Icon'
import { THEME_OPTIONS, customThemeKey, themeOption } from '../lib/themes'
import { LOCALE_OPTIONS, localeOptionLabel, translate, type I18nKey, type Locale } from '../lib/i18n'

const QUICK_START_PAGES = new Set(['chat', 'groups', 'projects'])
const DocsDialog = lazy(() => import('./DocsDialog').then((module) => ({ default: module.DocsDialog })))

const titleKeys: Record<string, { title: I18nKey; subtitle: I18nKey }> = {
  chat: { title: 'page.chat.title', subtitle: 'page.chat.subtitle' },
  groups: { title: 'page.groups.title', subtitle: 'page.groups.subtitle' },
  projects: { title: 'page.projects.title', subtitle: 'page.projects.subtitle' },
  compare: { title: 'page.compare.title', subtitle: 'page.compare.subtitle' },
  workspace: { title: 'page.workspace.title', subtitle: 'page.workspace.subtitle' },
  agents: { title: 'page.agents.title', subtitle: 'page.agents.subtitle' },
  keys: { title: 'page.keys.title', subtitle: 'page.keys.subtitle' },
  settings: { title: 'page.settings.title', subtitle: 'page.settings.subtitle' },
}

interface TopBarProps {
  onQuickStart: () => void
  onConnectRemote: () => void
  onOpenCommand?: () => void
}

export function TopBar({ onQuickStart, onConnectRemote, onOpenCommand }: TopBarProps) {
  const {
    page,
    mode,
    serviceState,
    locale = 'zh-CN',
    setLocale,
    theme,
    customThemes = [],
    setTheme,
    runningAgentCount = 0,
  } = useAppStore(useShallow((state) => ({
    page: state.page,
    mode: state.mode,
    serviceState: state.serviceState,
    locale: state.locale,
    setLocale: state.setLocale,
    theme: state.theme,
    customThemes: state.customThemes,
    setTheme: state.setTheme,
    runningAgentCount: selectRunningAgentCount(state),
  })))
  const [docsOpen, setDocsOpen] = useState(false)
  const currentKeys = titleKeys[page] ?? titleKeys.chat
  const current = {
    title: translate(locale, currentKeys.title),
    subtitle: translate(locale, currentKeys.subtitle),
  }
  const activeTheme = themeOption(theme, customThemes)
  const darkThemes = THEME_OPTIONS.filter((item) => item.mode === 'dark')
  const lightThemes = THEME_OPTIONS.filter((item) => item.mode === 'light')
  const runningCount = runningAgentCount
  const commandShortcut = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘K' : 'Ctrl K'
  return (
    <>
      <header className={`topbar${page === 'workspace' ? ' is-workspace' : ''}`}>
        <div className="topbar-title">
          <h1>{current.title}</h1>
          <p>{current.subtitle}</p>
          <button
            className="topbar-doc-link"
            type="button"
            onClick={() => setDocsOpen(true)}
            title={translate(locale, 'topbar.docsTitle', { title: current.title })}
          >
            <Icon name="book" size={14} />
            <span>{translate(locale, 'topbar.docs')}</span>
          </button>
        </div>
        <div className="topbar-actions">
          {onOpenCommand && (
            <button type="button" className="command-trigger" onClick={onOpenCommand} title={translate(locale, 'topbar.command')} aria-keyshortcuts="Control+K Meta+K Control+Shift+P Meta+Shift+P">
              <Icon name="search" size={14} />
              <span>{translate(locale, 'topbar.command')}</span>
              <kbd>{commandShortcut}</kbd>
            </button>
          )}
          {runningCount > 0 && (
            <span className="topbar-running" title={translate(locale, 'topbar.running', { count: runningCount })}>
              <span className="processing-spinner" />{translate(locale, 'topbar.running', { count: runningCount })}
            </span>
          )}
          <span className={`connection-badge ${serviceState}`}>
            <span className={`status-dot ${serviceState === 'ready' ? 'online' : serviceState === 'error' ? 'error' : ''}`} />
            {mode === 'local' ? 'LOCAL' : 'REMOTE'} · {serviceState}
          </span>
          <label className="theme-quick-switch" title={translate(locale, 'topbar.languageTitle')}>
            <Icon name="globe" size={15} />
            <select
              aria-label={translate(locale, 'topbar.languageLabel')}
              value={locale}
              onChange={(event) => setLocale?.(event.target.value as Locale)}
            >
              {LOCALE_OPTIONS.map((option) => (
                <option key={option.id} value={option.id}>{localeOptionLabel(option.id, locale)}</option>
              ))}
            </select>
          </label>
          <label className="theme-quick-switch" title={translate(locale, 'topbar.themeTitle', { name: activeTheme.name })}>
            <Icon name={activeTheme.icon} size={15} />
            <select
              aria-label={translate(locale, 'topbar.themeLabel')}
              value={theme}
              onChange={(event) => setTheme(event.target.value as typeof theme)}
            >
              <optgroup label={translate(locale, 'topbar.themeDark')}>
                {darkThemes.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
              </optgroup>
              <optgroup label={translate(locale, 'topbar.themeLight')}>
                {lightThemes.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
              </optgroup>
              {customThemes.length > 0 && (
                <optgroup label={translate(locale, 'topbar.themeCustom')}>
                  {customThemes.map((preset) => (
                    <option key={preset.id} value={customThemeKey(preset.id)}>{preset.name}</option>
                  ))}
                </optgroup>
              )}
            </select>
          </label>
          {mode === 'remote' && (
            <button className="secondary-button" onClick={onConnectRemote}>
              <Icon name="globe" size={15} />{translate(locale, 'topbar.connectConfig')}
            </button>
          )}
          {QUICK_START_PAGES.has(page) && (
            <button className="primary-button" onClick={onQuickStart}>
              <Icon name="plus" size={15} />{translate(locale, 'topbar.quickStart')}
            </button>
          )}
        </div>
      </header>
      {docsOpen && (
        <Suspense fallback={null}>
          <DocsDialog page={page} onClose={() => setDocsOpen(false)} />
        </Suspense>
      )}
    </>
  )
}
