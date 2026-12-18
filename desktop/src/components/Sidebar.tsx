import { useAppStore } from '../store/useAppStore'
import { Icon, type IconName } from './Icon'

interface SidebarProps {
  onQuickStart: () => void
  onConnectRemote: () => void
}

const navItems = [
  { id: 'chat', label: '对话', icon: 'chat' },
  { id: 'compare', label: '并行对比', icon: 'compare' },
  { id: 'workspace', label: '工作区', icon: 'workspace' },
  { id: 'agents', label: 'Agents', icon: 'agents' },
  { id: 'keys', label: 'API Keys', icon: 'key' },
  { id: 'settings', label: '设置', icon: 'settings' },
] as const satisfies ReadonlyArray<{ id: string; label: string; icon: IconName }>

export function Sidebar({ onQuickStart, onConnectRemote }: SidebarProps) {
  const {
    mode,
    serviceState,
    page,
    agents,
    selectedAgentId,
    error,
    setPage,
    selectAgent,
    activateLocal,
  } = useAppStore()

  const statusText = serviceState === 'ready'
    ? mode === 'local' ? '本地服务在线' : '远程 Hub 已连接'
    : serviceState === 'starting' ? '正在连接…' : '未连接'

  return (
    <aside className="sidebar">
      <div className="brand">
        <div className="brand-mark"><span>AR</span></div>
        <div>
          <strong>Agent Registry</strong>
          <span>CONTROL PLANE</span>
        </div>
      </div>

      <div className="mode-card">
        <div className="mode-card-head">
          <span>WORKSPACE</span>
          <span className={`mode-led ${serviceState}`} />
        </div>
        <div className="mode-row">
          <span className={`status-dot ${serviceState === 'ready' ? 'online' : serviceState === 'error' ? 'error' : ''}`} />
          <strong>{statusText}</strong>
        </div>
        <div className="mode-switch">
          <button
            className={mode === 'local' ? 'active' : ''}
            onClick={() => activateLocal().catch(() => undefined)}
            disabled={serviceState === 'starting'}
          >
            本地模式
          </button>
          <button
            className={mode === 'remote' ? 'active' : ''}
            onClick={onConnectRemote}
          >
            远程模式
          </button>
        </div>
      </div>

      <nav className="nav-list">
        {navItems.map((item) => (
          <button
            key={item.id}
            className={page === item.id ? 'active' : ''}
            onClick={() => setPage(item.id)}
          >
            <span className="nav-icon"><Icon name={item.icon} size={17} /></span>
            {item.label}
            {item.id === 'agents' && agents.length > 0 && <span className="nav-count">{agents.length}</span>}
          </button>
        ))}
      </nav>

      <div className="sidebar-section-head">
        <span>Agent Fleet</span>
        <button className="mini-button" onClick={onQuickStart}><Icon name="plus" size={13} /> 启动</button>
      </div>
      <div className="sidebar-agents">
        {agents.length === 0 && (
          <div className="sidebar-empty">暂无 Agent</div>
        )}
        {agents.map((agent) => (
          <button
            key={agent.id}
            className={`sidebar-agent${selectedAgentId === agent.id ? ' active' : ''}`}
            onClick={() => selectAgent(agent.id)}
            title={agent.description || agent.name}
          >
            <span className={`status-dot ${agent.status === 'online' ? 'online' : agent.status === 'disabled' ? 'disabled' : ''}`} />
            <span className="agent-name">
              <strong>{agent.name}</strong>
              <small>{agent.type}</small>
            </span>
          </button>
        ))}
      </div>

      {(error || serviceState === 'error') && (
        <div className="sidebar-error" title={error || undefined}>
          {error || '服务连接失败'}
        </div>
      )}
      <div className="sidebar-footer">
        <span className={`status-dot ${serviceState === 'ready' ? 'online' : serviceState === 'error' ? 'error' : ''}`} />
        <span>{mode === 'local' ? 'Loopback · 127.0.0.1' : 'Remote · Bearer auth'}</span>
        <code>v0.1</code>
      </div>
    </aside>
  )
}
