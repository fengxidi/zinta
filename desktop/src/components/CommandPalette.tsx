import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from '../store/useAppStore'
import { translate, type I18nKey } from '../lib/i18n'
import { Icon, type IconName } from './Icon'
import { useDialogA11y } from '../lib/dialogA11y'

interface CommandPaletteProps {
  open: boolean
  onClose: () => void
  onQuickStart: () => void
  onConnectRemote: () => void
}

type CommandGroupId = 'navigation' | 'actions' | 'agents'
type CommandPage = 'chat' | 'groups' | 'projects' | 'compare' | 'workspace' | 'agents' | 'settings'

interface CommandItem {
  id: string
  group: CommandGroupId
  label: string
  detail: string
  icon: IconName
  keywords: string
  run: () => void
}

const pages: ReadonlyArray<{ id: CommandPage; icon: IconName; titleKey: I18nKey; subtitleKey: I18nKey }> = [
  { id: 'chat', icon: 'chat', titleKey: 'page.chat.title', subtitleKey: 'page.chat.subtitle' },
  { id: 'workspace', icon: 'workspace', titleKey: 'page.workspace.title', subtitleKey: 'page.workspace.subtitle' },
  { id: 'projects', icon: 'workspace', titleKey: 'page.projects.title', subtitleKey: 'page.projects.subtitle' },
  { id: 'groups', icon: 'agents', titleKey: 'page.groups.title', subtitleKey: 'page.groups.subtitle' },
  { id: 'compare', icon: 'compare', titleKey: 'page.compare.title', subtitleKey: 'page.compare.subtitle' },
  { id: 'agents', icon: 'agents', titleKey: 'page.agents.title', subtitleKey: 'page.agents.subtitle' },
  { id: 'settings', icon: 'settings', titleKey: 'page.settings.title', subtitleKey: 'page.settings.subtitle' },
]

const groupLabels: Record<CommandGroupId, I18nKey> = {
  navigation: 'command.group.navigation',
  actions: 'command.group.actions',
  agents: 'command.group.agents',
}

export function CommandPalette({ open, onClose, onQuickStart, onConnectRemote }: CommandPaletteProps) {
  const {
    locale = 'zh-CN',
    agents,
    selectedAgentId,
    mode,
    serviceState,
    setPage,
    setSettingsTab,
    setLocale,
    selectAgent,
    newSession,
    activateLocal,
  } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    agents: state.agents,
    selectedAgentId: state.selectedAgentId,
    mode: state.mode,
    serviceState: state.serviceState,
    setPage: state.setPage,
    setSettingsTab: state.setSettingsTab,
    setLocale: state.setLocale,
    selectAgent: state.selectAgent,
    newSession: state.newSession,
    activateLocal: state.activateLocal,
  })))

  const dialogRef = useRef<HTMLElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  useDialogA11y(dialogRef, onClose, open)

  const closeAndRun = (run: () => void) => {
    onClose()
    run()
  }

  const commands = useMemo<CommandItem[]>(() => {
    const navigation = pages.map((item) => {
      const label = translate(locale, item.titleKey)
      return {
        id: `page:${item.id}`,
        group: 'navigation' as const,
        label,
        detail: translate(locale, item.subtitleKey),
        icon: item.icon,
        keywords: `${item.id} ${label} ${translate(locale, item.subtitleKey)}`,
        run: () => closeAndRun(() => setPage(item.id)),
      }
    })

    const actions: CommandItem[] = [
      {
        id: 'action:quick-start',
        group: 'actions',
        label: translate(locale, 'command.quickStart'),
        detail: 'Agent',
        icon: 'plus',
        keywords: 'quick start new agent 启动 新建',
        run: () => closeAndRun(onQuickStart),
      },
      {
        id: 'action:connect',
        group: 'actions',
        label: translate(locale, 'command.connect'),
        detail: 'Hub · Runner',
        icon: 'globe',
        keywords: 'connection remote hub profile 远程连接 配置',
        run: () => closeAndRun(onConnectRemote),
      },
      {
        id: 'action:api-keys',
        group: 'actions',
        label: translate(locale, 'page.keys.title'),
        detail: translate(locale, 'page.keys.subtitle'),
        icon: 'key',
        keywords: 'api key token keys 凭证 密钥',
        run: () => closeAndRun(() => {
          setSettingsTab('keys')
          setPage('settings')
        }),
      },
      {
        id: 'action:language',
        group: 'actions',
        label: translate(locale, locale === 'zh-CN' ? 'command.switchEnglish' : 'command.switchChinese'),
        detail: locale === 'zh-CN' ? 'Chinese → English' : 'English → Chinese',
        icon: 'globe',
        keywords: 'language locale english chinese 中文 英文 语言',
        run: () => closeAndRun(() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')),
      },
    ]

    if (selectedAgentId) {
      actions.splice(1, 0, {
        id: 'action:new-session',
        group: 'actions',
        label: translate(locale, 'command.newSession'),
        detail: translate(locale, 'chat.newSessionTitle'),
        icon: 'chat',
        keywords: 'new session chat conversation 新建会话',
        run: () => closeAndRun(() => {
          setPage('chat')
          newSession()
        }),
      })
    }

    if (mode === 'local' && serviceState === 'error') {
      actions.push({
        id: 'action:restart-local',
        group: 'actions',
        label: translate(locale, 'command.restartLocal'),
        detail: translate(locale, 'app.serviceError'),
        icon: 'refresh',
        keywords: 'restart local service sidecar 重启服务',
        run: () => closeAndRun(() => void activateLocal().catch(() => undefined)),
      })
    }

    const agentCommands = agents.map((agent) => {
      const status = agent.status === 'online'
        ? translate(locale, 'agents.online')
        : agent.status === 'disabled'
          ? translate(locale, 'agents.disabled')
          : translate(locale, 'agents.offline')
      const name = `${agent.owner ? `${agent.owner}/` : ''}${agent.name}`
      return {
        id: `agent:${agent.id}`,
        group: 'agents' as const,
        label: name,
        detail: `${agent.type} · ${status}`,
        icon: 'agents' as const,
        keywords: `${name} ${agent.type} ${agent.description || ''} ${status}`,
        run: () => closeAndRun(() => void selectAgent(agent.id)),
      }
    })

    return [...navigation, ...actions, ...agentCommands]
  }, [activateLocal, agents, locale, mode, newSession, onClose, onConnectRemote, onQuickStart, selectAgent, selectedAgentId, serviceState, setLocale, setPage, setSettingsTab])

  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return commands
    return commands.filter((command) => `${command.label} ${command.detail} ${command.keywords}`.toLowerCase().includes(needle))
  }, [commands, query])

  useEffect(() => {
    if (!open) return
    setQuery('')
    setActiveIndex(0)
  }, [open])

  useEffect(() => {
    setActiveIndex((index) => Math.min(index, Math.max(0, filtered.length - 1)))
  }, [filtered.length])

  useEffect(() => {
    const item = listRef.current?.querySelector<HTMLElement>(`[data-command-index="${activeIndex}"]`)
    item?.scrollIntoView({ block: 'nearest' })
  }, [activeIndex])

  if (!open) return null

  const runCommand = (command: CommandItem | undefined) => {
    if (!command) return
    command.run()
  }

  const handleKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault()
      setActiveIndex((index) => filtered.length ? (index + 1) % filtered.length : 0)
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      setActiveIndex((index) => filtered.length ? (index - 1 + filtered.length) % filtered.length : 0)
    } else if (event.key === 'Home') {
      event.preventDefault()
      setActiveIndex(0)
    } else if (event.key === 'End') {
      event.preventDefault()
      setActiveIndex(Math.max(0, filtered.length - 1))
    } else if (event.key === 'Enter') {
      event.preventDefault()
      runCommand(filtered[activeIndex])
    }
  }

  const grouped = (['navigation', 'actions', 'agents'] as const).map((group) => ({
    group,
    items: filtered.filter((item) => item.group === group),
  }))

  return (
    <div className="command-backdrop" onMouseDown={(event) => { if (event.target === event.currentTarget) onClose() }}>
      <section ref={dialogRef} tabIndex={-1} className="command-palette" role="dialog" aria-modal="true" aria-labelledby="command-palette-title">
        <h2 id="command-palette-title" className="sr-only">{translate(locale, 'command.title')}</h2>
        <header className="command-search">
          <Icon name="search" size={17} />
          <input
            ref={inputRef}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={handleKeyDown}
            placeholder={translate(locale, 'command.placeholder')}
            aria-label={translate(locale, 'command.placeholder')}
            aria-controls="command-results"
            aria-activedescendant={filtered[activeIndex] ? `command-item-${filtered[activeIndex].id}` : undefined}
            role="combobox"
            aria-expanded="true"
            autoFocus
          />
          <kbd>Esc</kbd>
        </header>
        <div className="sr-only" role="status" aria-live="polite">{translate(locale, 'command.results', { count: filtered.length })}</div>
        <div ref={listRef} className="command-results" id="command-results" role="listbox" aria-label={translate(locale, 'command.title')}>
          {filtered.length === 0 ? (
            <div className="command-empty">{translate(locale, 'command.empty')}</div>
          ) : grouped.map(({ group, items }) => items.length === 0 ? null : (
            <section className="command-group" key={group}>
              <div className="command-group-label">{translate(locale, groupLabels[group])}</div>
              {items.map((item) => {
                const index = filtered.indexOf(item)
                const active = index === activeIndex
                return (
                  <button
                    key={item.id}
                    id={`command-item-${item.id}`}
                    data-command-index={index}
                    type="button"
                    role="option"
                    aria-selected={active}
                    className={`command-item${active ? ' active' : ''}`}
                    onMouseEnter={() => setActiveIndex(index)}
                    onClick={() => runCommand(item)}
                  >
                    <span className="command-item-icon"><Icon name={item.icon} size={16} /></span>
                    <span className="command-item-copy">
                      <strong>{item.label}</strong>
                      <small>{item.detail}</small>
                    </span>
                    {active && <Icon name="chevron-right" size={14} className="command-item-arrow" />}
                  </button>
                )
              })}
            </section>
          ))}
        </div>
        <footer className="command-footer">
          <span><kbd>↑</kbd><kbd>↓</kbd>{translate(locale, 'command.hint.navigate')}</span>
          <span><kbd>Enter</kbd>{translate(locale, 'command.hint.open')}</span>
          <span><kbd>Esc</kbd>{translate(locale, 'command.hint.close')}</span>
        </footer>
      </section>
    </div>
  )
}
