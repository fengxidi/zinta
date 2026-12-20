import { useAppStore } from '../store/useAppStore'
import { Icon, type IconName } from './Icon'

interface SidebarProps {
  collapsed: boolean
  onToggleCollapsed: () => void
  onConnectRemote: () => void
}

const navItems = [
  { id: 'chat', label: '对话', icon: 'chat' },
  { id: 'groups', label: '群聊', icon: 'agents' },
  { id: 'projects', label: '项目组', icon: 'workspace' },
  { id: 'compare', label: '并行对比', icon: 'compare' },
  { id: 'workspace', label: '工作区', icon: 'workspace' },
  { id: 'agents', label: 'Agents', icon: 'agents' },
] as const satisfies ReadonlyArray<{ id: string; label: string; icon: IconName }>

export function Sidebar({ collapsed, onToggleCollapsed, onConnectRemote }: SidebarProps) {
  const {
    mode,
    serviceState,
    page,
    agents,
    profiles,
    activeProfileId,
    error,
    setPage,
    activateLocal,
    activateRemote,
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
            onClick={() => {
              if (mode === 'remote') {
                onConnectRemote()
                return
              }
              if (profiles.length === 0) {
                onConnectRemote()
                return
              }
              const savedProfileId = window.localStorage.getItem('agent-registry.desktop.profile')
              const profile = profiles.find((item) => item.id === savedProfileId)
                ?? profiles.find((item) => item.id === activeProfileId)
                ?? profiles[0]
              void activateRemote(profile).catch(() => undefined)
            }}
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
            title={item.label}
          >
            <span className="nav-icon"><Icon name={item.icon} size={17} /></span>
            {item.label}
            {item.id === 'agents' && agents.length > 0 && <span className="nav-count">{agents.length}</span>}
          </button>
        ))}
      </nav>

      <div className="sidebar-utility">
        <button
          className={page === 'settings' ? 'active' : ''}
          type="button"
          onClick={() => setPage('settings')}
          title="设置"
        >
          <span className="nav-icon"><Icon name="settings" size={17} /></span>
          <span>设置</span>
        </button>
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
      <button
        className="sidebar-collapse-toggle"
        type="button"
        onClick={onToggleCollapsed}
        title={collapsed ? '展开左侧功能栏' : '收起左侧功能栏'}
        aria-label={collapsed ? '展开左侧功能栏' : '收起左侧功能栏'}
      >
        <Icon name="chevron-right" size={15} className={collapsed ? '' : 'rotate-180'} />
        <span>{collapsed ? '展开功能栏' : '收起功能栏'}</span>
      </button>
    </aside>
  )
}
