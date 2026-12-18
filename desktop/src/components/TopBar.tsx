import { useAppStore } from '../store/useAppStore'
import { Icon } from './Icon'
import { THEME_OPTIONS, themeOption } from '../lib/themes'

const titles: Record<string, { title: string; subtitle: string }> = {
  chat: { title: '对话', subtitle: '与本机或远程 Agent 持续沟通' },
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
  const { page, mode, serviceState, theme, setTheme } = useAppStore()
  const current = titles[page] ?? titles.chat
  const activeTheme = themeOption(theme)
  const darkThemes = THEME_OPTIONS.filter((item) => item.mode === 'dark')
  const lightThemes = THEME_OPTIONS.filter((item) => item.mode === 'light')
  return (
    <header className="topbar">
      <div>
        <h1>{current.title}</h1>
        <p>{current.subtitle}</p>
      </div>
      <div className="topbar-actions">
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
          </select>
        </label>
        {mode === 'remote' && (
          <button className="secondary-button" onClick={onConnectRemote}>
            <Icon name="globe" size={15} />连接配置
          </button>
        )}
        {page !== 'agents' && (
          <button className="primary-button" onClick={onQuickStart}>
            <Icon name="plus" size={15} />快捷启动 Agent
          </button>
        )}
      </div>
    </header>
  )
}
