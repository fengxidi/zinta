import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from './store/useAppStore'
import { isDesktopRuntime, onServiceExit, onServiceLog } from './lib/tauri'
import { applyThemeToDocument } from './lib/themes'
import { applyLocaleToDocument, translate } from './lib/i18n'
import { Sidebar } from './components/Sidebar'
import { TopBar } from './components/TopBar'
import { LoadingState } from './components/FeedbackState'

const ChatView = lazy(() => import('./components/ChatView').then((module) => ({ default: module.ChatView })))
const AgentsView = lazy(() => import('./components/AgentsView').then((module) => ({ default: module.AgentsView })))
const SettingsView = lazy(() => import('./components/SettingsView').then((module) => ({ default: module.SettingsView })))
const WorkspaceView = lazy(() => import('./components/WorkspaceView').then((module) => ({ default: module.WorkspaceView })))
const GroupChatView = lazy(() => import('./components/GroupChatView').then((module) => ({ default: module.GroupChatView })))
const ProjectGroupsView = lazy(() => import('./components/ProjectGroupsView').then((module) => ({ default: module.ProjectGroupsView })))
const CompareView = lazy(() => import('./components/CompareView').then((module) => ({ default: module.CompareView })))
const QuickStartDialog = lazy(() => import('./components/QuickStartDialog').then((module) => ({ default: module.QuickStartDialog })))
const ConnectionDialog = lazy(() => import('./components/ConnectionDialog').then((module) => ({ default: module.ConnectionDialog })))
const CommandPalette = lazy(() => import('./components/CommandPalette').then((module) => ({ default: module.CommandPalette })))

const SIDEBAR_COLLAPSED_KEY = 'zinta.desktop.sidebar.collapsed'

export function App() {
  const {
    booted,
    page,
    workspaceRequest,
    serviceState,
    error,
    notice,
    locale,
    theme,
    customThemes,
    clearNotice,
    appendServiceLog,
    handleServiceExit,
    boot,
    activateLocal,
    openWorkspace,
  } = useAppStore(useShallow((state) => ({
    booted: state.booted,
    page: state.page,
    workspaceRequest: state.workspaceRequest,
    serviceState: state.serviceState,
    error: state.error,
    notice: state.notice,
    locale: state.locale,
    theme: state.theme,
    customThemes: state.customThemes,
    clearNotice: state.clearNotice,
    appendServiceLog: state.appendServiceLog,
    handleServiceExit: state.handleServiceExit,
    boot: state.boot,
    activateLocal: state.activateLocal,
    openWorkspace: state.openWorkspace,
  })))
  const [quickOpen, setQuickOpen] = useState(false)
  const [quickWorkdir, setQuickWorkdir] = useState<string | null>(null)
  const [quickKeepPage, setQuickKeepPage] = useState(false)
  const [connectOpen, setConnectOpen] = useState(false)
  const [commandOpen, setCommandOpen] = useState(false)
  const [workspaceMounted, setWorkspaceMounted] = useState(page === 'workspace')
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === '1')
  const bootStarted = useRef(false)

  const openQuickStart = (workdir?: string, options?: { keepPage?: boolean }) => {
    setQuickWorkdir(workdir ?? null)
    setQuickKeepPage(Boolean(options?.keepPage))
    setQuickOpen(true)
  }

  useLayoutEffect(() => {
    applyThemeToDocument(theme, customThemes)
  }, [theme, customThemes])

  useLayoutEffect(() => {
    applyLocaleToDocument(locale)
    let active = true
    void import('./lib/domI18n').then(({ applyDomTranslations }) => {
      if (active) applyDomTranslations(locale)
    })
    return () => { active = false }
  }, [locale])

  useEffect(() => {
    window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, sidebarCollapsed ? '1' : '0')
  }, [sidebarCollapsed])

  useEffect(() => {
    if (booted || bootStarted.current) return
    bootStarted.current = true
    void boot().finally(() => {
      bootStarted.current = false
    })
  }, [boot, booted])

  useEffect(() => {
    if (page === 'workspace') setWorkspaceMounted(true)
  }, [page])

  useEffect(() => {
    if (!booted) return
    const onGlobalShortcut = (event: KeyboardEvent) => {
      const modifier = event.metaKey || event.ctrlKey
      const key = event.key.toLowerCase()
      const target = event.target as HTMLElement | null
      const editable = target instanceof HTMLElement && (
        target.matches('input, textarea, select, [contenteditable="true"]')
        || Boolean(target.closest('.terminal-host'))
      )
      if (modifier && !event.altKey && key === 'k') {
        event.preventDefault()
        setCommandOpen((open) => !open)
        return
      }
      if (modifier && event.shiftKey && !event.altKey && key === 'p') {
        event.preventDefault()
        setCommandOpen((open) => !open)
        return
      }
      if (modifier && !event.altKey && key === ',') {
        event.preventDefault()
        useAppStore.getState().setPage('settings')
        return
      }
      if (modifier && !event.altKey && !event.shiftKey && key === 'b' && !editable) {
        event.preventDefault()
        setSidebarCollapsed((collapsed) => !collapsed)
      }
    }
    window.addEventListener('keydown', onGlobalShortcut)
    return () => window.removeEventListener('keydown', onGlobalShortcut)
  }, [booted])

  useEffect(() => {
    if (!isDesktopRuntime()) return
    let active = true
    const cleanups: Array<() => void> = []
    void Promise.all([
      onServiceLog((line) => {
        if (active) appendServiceLog(line)
      }),
      onServiceExit(() => {
        if (active) handleServiceExit()
      }),
    ]).then((unlisteners) => {
      if (active) cleanups.push(...unlisteners)
      else unlisteners.forEach((cleanup) => cleanup())
    })
    return () => {
      active = false
      cleanups.forEach((cleanup) => cleanup())
    }
  }, [appendServiceLog, handleServiceExit])

  if (!booted) {
    return (
      <div className="splash-screen">
        <div className="brand-mark large">Z</div>
        <h1>Zinta Desktop</h1>
        <p>{translate(locale, 'app.loading')}</p>
      </div>
    )
  }

  if (!isDesktopRuntime()) {
    return (
      <div className="splash-screen">
        <div className="brand-mark large">Z</div>
        <h1>{translate(locale, 'app.tauriTitle')}</h1>
        <p>{error || translate(locale, 'app.browserError')}</p>
        <code>cd desktop && npm install && npm run tauri dev</code>
      </div>
    )
  }

  const workbenchPage = page === 'chat'
    || page === 'groups'
    || page === 'projects'
    || page === 'workspace'
    || page === 'settings'

  return (
    <div className={`app-shell${sidebarCollapsed ? ' sidebar-collapsed' : ''}`}>
      <a className="skip-link" href="#main-content">{translate(locale, 'app.skipToContent')}</a>
      <Sidebar
        collapsed={sidebarCollapsed}
        onToggleCollapsed={() => setSidebarCollapsed((value) => !value)}
        onConnectRemote={() => setConnectOpen(true)}
      />
      <div className="main-shell">
        <TopBar
          onQuickStart={() => openQuickStart()}
          onConnectRemote={() => setConnectOpen(true)}
          onOpenCommand={() => setCommandOpen(true)}
        />
        {(error || serviceState === 'error') && (
          <div className="error-banner">
            <span>{error || translate(locale, 'app.serviceError')}</span>
            {useAppStore.getState().mode === 'local' && (
              <button className="secondary-button compact" onClick={() => void activateLocal().catch(() => undefined)}>
                {translate(locale, 'app.restartLocal')}
              </button>
            )}
          </div>
        )}
        <main id="main-content" className={`page-content${workbenchPage ? ' is-workbench' : ''}`}>
          <Suspense fallback={<LoadingState label={translate(locale, 'app.loading')} rows={3} />}>
            {page === 'chat' && <ChatView onQuickStart={() => openQuickStart()} />}
            {page === 'groups' && <GroupChatView />}
            {page === 'projects' && <ProjectGroupsView />}
            {page === 'compare' && (
              <CompareView
                onQuickStart={() => openQuickStart()}
                onOpenSession={(agentId, sessionId) => {
                  void useAppStore.getState().openAgentSession(agentId, sessionId).catch(() => undefined)
                }}
                onOpenWorkspace={(path) => {
                  openWorkspace(path)
                }}
              />
            )}
            {page === 'agents' && <AgentsView onQuickStart={() => openQuickStart()} />}
            {page === 'settings' && <SettingsView onConnectRemote={() => setConnectOpen(true)} />}
          </Suspense>
          {workspaceMounted && (
            <div
              className={`workspace-page-keepalive${page === 'workspace' ? '' : ' is-hidden'}`}
              aria-hidden={page !== 'workspace'}
            >
              <Suspense fallback={page === 'workspace' ? <LoadingState label={translate(locale, 'app.loading')} rows={3} /> : null}>
                <WorkspaceView
                  visible={page === 'workspace'}
                  onQuickStart={(workdir) => openQuickStart(workdir, { keepPage: true })}
                  requestPath={workspaceRequest?.path}
                  requestWorktreePath={workspaceRequest?.worktreePath}
                  requestToken={workspaceRequest?.token}
                />
              </Suspense>
            </div>
          )}
        </main>
      </div>

      {quickOpen && (
        <Suspense fallback={null}>
          <QuickStartDialog
            initialWorkdir={quickWorkdir ?? undefined}
            keepPage={quickKeepPage}
            onClose={() => { setQuickOpen(false); setQuickWorkdir(null); setQuickKeepPage(false) }}
          />
        </Suspense>
      )}
      {connectOpen && (
        <Suspense fallback={null}>
          <ConnectionDialog onClose={() => setConnectOpen(false)} />
        </Suspense>
      )}
      {commandOpen && (
        <Suspense fallback={null}>
          <CommandPalette
            open={commandOpen}
            onClose={() => setCommandOpen(false)}
            onQuickStart={() => openQuickStart()}
            onConnectRemote={() => setConnectOpen(true)}
          />
        </Suspense>
      )}

      {notice && (
        <div className={`toast ${notice.kind}`} role="status" aria-live="polite">
          <span className="toast-mark" />
          <span>{notice.text}</span>
          <button type="button" aria-label={translate(locale, 'app.closeNotice')} onClick={clearNotice}>×</button>
        </div>
      )}
    </div>
  )
}
