import { useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { DocsDialog } from './DocsDialog'
import { Icon } from './Icon'
import { THEME_OPTIONS, customThemeKey, themeOption } from '../lib/themes'

const QUICK_START_PAGES = new Set(['chat', 'groups', 'projects'])

const titles: Record<string, { title: string; subtitle: string }> = {
  chat: { title: '对话', subtitle: '与本机或远程 Agent 持续沟通' },
  groups: { title: '群聊', subtitle: '成员独立分析、分轮评议与主持人总结' },
  projects: { title: '项目组', subtitle: '负责人拆解需求、多 Agent 实施、独立审查与人工验证' },
  compare: { title: '并行对比', subtitle: '让多个 Agent 同时处理同一提示并比较结果' },
  workspace: { title: '工作区', subtitle: '本地 Git Worktree、Diff、合并与真实 PTY 终端' },
  agents: { title: 'Agents', subtitle: '管理当前可见的 Agent 与本地快捷启动' },
  keys: { title: 'API Keys', subtitle: '管理个人访问凭证和 Runner 凭证' },
  settings: { title: '设置', subtitle: '本地服务、远程连接与运行日志' },
}

interface TopBarProps {
  onQuickStart: () => void
  onConnectRemote: () => void
}

export function TopBar({ onQuickStart, onConnectRemote }: TopBarProps) {
  const {
    page,
    mode,
    serviceState,
    theme,
    customThemes = [],
    setTheme,
    conversations = {},
    selectedAgentId = null,
    streaming = false,
  } = useAppStore()
  const [docsOpen, setDocsOpen] = useState(false)
  const current = titles[page] ?? titles.chat
  const activeTheme = themeOption(theme, customThemes)
  const darkThemes = THEME_OPTIONS.filter((item) => item.mode === 'dark')
  const lightThemes = THEME_OPTIONS.filter((item) => item.mode === 'light')
  const runningIds = new Set(Object.entries(conversations).filter(([, conversation]) => conversation.streaming).map(([id]) => id))
  if (selectedAgentId && streaming) runningIds.add(selectedAgentId)
  const runningCount = runningIds.size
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
            title={`查看「${current.title}」使用文档`}
          >
            <Icon name="book" size={14} />
            <span>使用文档</span>
          </button>
        </div>
        <div className="topbar-actions">
          {runningCount > 0 && (
            <span className="topbar-running" title={`${runningCount} 个任务正在处理`}>
              <span className="processing-spinner" />{runningCount} 个任务处理中
            </span>
          )}
          <span className={`connection-badge ${serviceState}`}>
            <span className={`status-dot ${serviceState === 'ready' ? 'online' : serviceState === 'error' ? 'error' : ''}`} />
            {mode === 'local' ? 'LOCAL' : 'REMOTE'} · {serviceState}
          </span>
          <label className="theme-quick-switch" title={`当前配色：${activeTheme.name}`}>
            <Icon name={activeTheme.icon} size={15} />
            <select
              aria-label="切换配色方案"
              value={theme}
              onChange={(event) => setTheme(event.target.value as typeof theme)}
            >
              <optgroup label="夜间配色">
                {darkThemes.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
              </optgroup>
              <optgroup label="日间配色">
                {lightThemes.map((option) => <option key={option.id} value={option.id}>{option.name}</option>)}
              </optgroup>
              {customThemes.length > 0 && (
                <optgroup label="自定义配色">
                  {customThemes.map((preset) => (
                    <option key={preset.id} value={customThemeKey(preset.id)}>{preset.name}</option>
                  ))}
                </optgroup>
              )}
            </select>
          </label>
          {mode === 'remote' && (
            <button className="secondary-button" onClick={onConnectRemote}>
              <Icon name="globe" size={15} />连接配置
            </button>
          )}
          {QUICK_START_PAGES.has(page) && (
            <button className="primary-button" onClick={onQuickStart}>
              <Icon name="plus" size={15} />快捷启动 Agent
            </button>
          )}
        </div>
      </header>
      {docsOpen && <DocsDialog page={page} onClose={() => setDocsOpen(false)} />}
    </>
  )
}
