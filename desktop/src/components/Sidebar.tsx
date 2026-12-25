import { useAppStore } from '../store/useAppStore'
import { useShallow } from 'zustand/react/shallow'
import { Icon, type IconName } from './Icon'
import { translate, type I18nKey } from '../lib/i18n'

interface SidebarProps {
  collapsed: boolean
  onToggleCollapsed: () => void
  onConnectRemote: () => void
}

const navGroups = [
  {
    id: 'work',
    labelKey: 'sidebar.group.work',
    items: [
      { id: 'chat', labelKey: 'sidebar.nav.chat', icon: 'chat' },
      { id: 'workspace', labelKey: 'sidebar.nav.workspace', icon: 'workspace' },
      { id: 'projects', labelKey: 'sidebar.nav.projects', icon: 'workspace' },
      { id: 'groups', labelKey: 'sidebar.nav.groups', icon: 'agents' },
      { id: 'compare', labelKey: 'sidebar.nav.compare', icon: 'compare' },
    ],
  },
  {
    id: 'environment',
    labelKey: 'sidebar.group.environment',
    items: [
      { id: 'agents', labelKey: 'sidebar.nav.agents', icon: 'agents' },
    ],
  },
] as const satisfies ReadonlyArray<{
  id: string
  labelKey: I18nKey
  items: ReadonlyArray<{ id: string; labelKey: I18nKey; icon: IconName }>
}>

export function Sidebar({ collapsed, onToggleCollapsed, onConnectRemote }: SidebarProps) {
  const {
    locale = 'zh-CN',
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
  } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    mode: state.mode,
    serviceState: state.serviceState,
    page: state.page,
    agents: state.agents,
    profiles: state.profiles,
    activeProfileId: state.activeProfileId,
    error: state.error,
    setPage: state.setPage,
    activateLocal: state.activateLocal,
    activateRemote: state.activateRemote,
  })))

  const statusText = serviceState === 'ready'
    ? mode === 'local' ? translate(locale, 'sidebar.status.localOnline') : translate(locale, 'sidebar.status.remoteOnline')
    : serviceState === 'starting' ? translate(locale, 'sidebar.status.connecting') : translate(locale, 'sidebar.status.offline')

  return (
    <aside className="sidebar">
      <div className="brand">
        <div className="brand-mark"><span>Z</span></div>
        <div>
          <strong>Zinta</strong>
          <span>{translate(locale, 'brand.subtitle')}</span>
        </div>
      </div>

      <div className="mode-card">
        <div className="mode-card-head">
          <span>{translate(locale, 'sidebar.env')}</span>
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
            {translate(locale, 'sidebar.mode.local')}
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
              const savedProfileId = window.localStorage.getItem('zinta.desktop.profile')
              const profile = profiles.find((item) => item.id === savedProfileId)
                ?? profiles.find((item) => item.id === activeProfileId)
                ?? profiles[0]
              void activateRemote(profile).catch(() => undefined)
            }}
          >
            {translate(locale, 'sidebar.mode.remote')}
          </button>
        </div>
      </div>

      <div className="nav-groups">
        {navGroups.map((group) => (
          <section className="nav-group" key={group.id} aria-label={translate(locale, group.labelKey)}>
            <span className="nav-group-label">{translate(locale, group.labelKey)}</span>
            <nav className="nav-list">
              {group.items.map((item) => {
                const label = translate(locale, item.labelKey)
                return (
                  <button
                    key={item.id}
                    className={page === item.id ? 'active' : ''}
                    onClick={() => setPage(item.id)}
                    title={label}
                    aria-current={page === item.id ? 'page' : undefined}
                  >
                    <span className="nav-icon"><Icon name={item.icon} size={17} /></span>
                    {label}
                    {item.id === 'agents' && agents.length > 0 && <span className="nav-count">{agents.length}</span>}
                  </button>
                )
              })}
            </nav>
          </section>
        ))}
      </div>

      <div className="sidebar-utility">
        <button
          className={page === 'settings' ? 'active' : ''}
          type="button"
          onClick={() => setPage('settings')}
          title={translate(locale, 'sidebar.nav.settings')}
          aria-current={page === 'settings' ? 'page' : undefined}
        >
          <span className="nav-icon"><Icon name="settings" size={17} /></span>
          <span>{translate(locale, 'sidebar.nav.settings')}</span>
        </button>
      </div>

      {(error || serviceState === 'error') && (
        <div className="sidebar-error" title={error || undefined}>
          {error || translate(locale, 'sidebar.errorFallback')}
        </div>
      )}
      <div className="sidebar-footer">
        <span className={`status-dot ${serviceState === 'ready' ? 'online' : serviceState === 'error' ? 'error' : ''}`} />
        <span>{mode === 'local' ? translate(locale, 'sidebar.footer.local') : translate(locale, 'sidebar.footer.remote')}</span>
        <code>v0.1</code>
      </div>
      <button
        className="sidebar-collapse-toggle"
        type="button"
        onClick={onToggleCollapsed}
        title={collapsed ? translate(locale, 'sidebar.expandTitle') : translate(locale, 'sidebar.collapseTitle')}
        aria-label={collapsed ? translate(locale, 'sidebar.expandTitle') : translate(locale, 'sidebar.collapseTitle')}
        aria-keyshortcuts="Control+B Meta+B"
      >
        <Icon name="chevron-right" size={15} className={collapsed ? '' : 'rotate-180'} />
        <span>{collapsed ? translate(locale, 'sidebar.expand') : translate(locale, 'sidebar.collapse')}</span>
      </button>
    </aside>
  )
}
