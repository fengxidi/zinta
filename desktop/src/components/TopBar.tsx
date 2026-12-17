import { useAppStore } from '../store/useAppStore'
import { Icon } from './Icon'

const titles: Record<string, { title: string; subtitle: string }> = {
  chat: { title: '对话', subtitle: '与本机或远程 Agent 持续沟通' },
  agents: { title: 'Agents', subtitle: '管理当前可见的 Agent 与本地快捷启动' },
  keys: { title: 'API Keys', subtitle: '管理个人访问凭证和 Runner 凭证' },
  settings: { title: '设置', subtitle: '本地服务、远程连接与运行日志' },
}

interface TopBarProps {
  onQuickStart: () => void
  onConnectRemote: () => void
}

export function TopBar({ onQuickStart, onConnectRemote }: TopBarProps) {
  const { page, mode, serviceState, theme, toggleTheme } = useAppStore()
  const current = titles[page] ?? titles.chat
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
        <button
          className="secondary-button theme-toggle"
          onClick={toggleTheme}
          aria-label={theme === 'dark' ? '切换到日间模式' : '切换到夜间模式'}
          title={theme === 'dark' ? '切换到日间模式' : '切换到夜间模式'}
        >
          <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={15} />
          {theme === 'dark' ? '日间模式' : '夜间模式'}
        </button>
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
