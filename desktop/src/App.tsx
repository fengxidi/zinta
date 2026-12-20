import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useAppStore } from './store/useAppStore'
import { isDesktopRuntime, onServiceExit, onServiceLog } from './lib/tauri'
import { applyThemeToDocument } from './lib/themes'
import { Sidebar } from './components/Sidebar'
import { TopBar } from './components/TopBar'
import { ChatView } from './components/ChatView'
import { AgentsView } from './components/AgentsView'
import { SettingsView } from './components/SettingsView'
import { QuickStartDialog } from './components/QuickStartDialog'
import { ConnectionDialog } from './components/ConnectionDialog'
import { WorkspaceView } from './components/WorkspaceView'
import { GroupChatView } from './components/GroupChatView'
import { ProjectGroupsView } from './components/ProjectGroupsView'
import { CompareView } from './components/CompareView'

const SIDEBAR_COLLAPSED_KEY = 'agent-registry.desktop.sidebar.collapsed'

export function App() {
  const {
    booted,
    page,
    serviceState,
    error,
    notice,
    theme,
    customThemes,
    clearNotice,
    appendServiceLog,
    handleServiceExit,
    boot,
    activateLocal,
  } = useAppStore()
  const [quickOpen, setQuickOpen] = useState(false)
  const [quickWorkdir, setQuickWorkdir] = useState<string | null>(null)
  const [quickKeepPage, setQuickKeepPage] = useState(false)
  const [workspaceRequest, setWorkspaceRequest] = useState<{ path: string; token: number } | null>(null)
  const [connectOpen, setConnectOpen] = useState(false)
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

  useEffect(() => {
    window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, sidebarCollapsed ? '1' : '0')
  }, [sidebarCollapsed])

  useEffect(() => {
    if (bootStarted.current) return
    bootStarted.current = true
    void boot()
  }, [boot])

  useEffect(() => {
    if (page === 'workspace') setWorkspaceMounted(true)
  }, [page])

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
        <div className="brand-mark large">AR</div>
        <h1>Agent Registry Desktop</h1>
        <p>正在读取连接配置并准备本地服务…</p>
      </div>
    )
  }

  if (!isDesktopRuntime()) {
    return (
      <div className="splash-screen">
        <div className="brand-mark large">AR</div>
        <h1>请使用 Tauri 启动桌面端</h1>
        <p>{error || '当前页面运行在普通浏览器中，无法启动本地 Sidecar。'}</p>
        <code>cd desktop && npm install && npm run tauri dev</code>
      </div>
    )
  }

  return (
    <div className={`app-shell${sidebarCollapsed ? ' sidebar-collapsed' : ''}`}>
      <Sidebar
        collapsed={sidebarCollapsed}
        onToggleCollapsed={() => setSidebarCollapsed((value) => !value)}
        onConnectRemote={() => setConnectOpen(true)}
      />
      <div className="main-shell">
        <TopBar
          onQuickStart={() => openQuickStart()}
          onConnectRemote={() => setConnectOpen(true)}
        />
        {(error || serviceState === 'error') && (
          <div className="error-banner">
            <span>{error || '服务连接异常'}</span>
            {useAppStore.getState().mode === 'local' && (
              <button className="secondary-button compact" onClick={() => void activateLocal().catch(() => undefined)}>
                重启本地服务
              </button>
            )}
          </div>
        )}
        <main className="page-content">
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
                setWorkspaceRequest({ path, token: Date.now() })
                useAppStore.getState().setPage('workspace')
              }}
            />
          )}
          {workspaceMounted && (
            <div
              className={`workspace-page-keepalive${page === 'workspace' ? '' : ' is-hidden'}`}
              aria-hidden={page !== 'workspace'}
            >
              <WorkspaceView
                onQuickStart={(workdir) => openQuickStart(workdir, { keepPage: true })}
                requestPath={workspaceRequest?.path}
                requestToken={workspaceRequest?.token}
              />
            </div>
          )}
          {page === 'agents' && <AgentsView onQuickStart={() => openQuickStart()} />}
          {page === 'settings' && <SettingsView onConnectRemote={() => setConnectOpen(true)} />}
        </main>
      </div>

      {quickOpen && (
        <QuickStartDialog
          initialWorkdir={quickWorkdir ?? undefined}
          keepPage={quickKeepPage}
          onClose={() => { setQuickOpen(false); setQuickWorkdir(null); setQuickKeepPage(false) }}
        />
      )}
      {connectOpen && <ConnectionDialog onClose={() => setConnectOpen(false)} />}

      {notice && (
        <div className={`toast ${notice.kind}`} role="status" aria-live="polite">
          <span className="toast-mark" />
          <span>{notice.text}</span>
          <button type="button" aria-label="关闭通知" onClick={clearNotice}>×</button>
        </div>
      )}
    </div>
  )
}
