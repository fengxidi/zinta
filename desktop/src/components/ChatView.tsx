import { lazy, memo, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from '../store/useAppStore'
import { ActivityDetails } from './ActivityDetails'
import { ApprovalDialog } from './ApprovalDialog'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon, type IconName } from './Icon'
import { translate, type Locale } from '../lib/i18n'
import { ModelPicker } from './ModelPicker'
import { FeedbackState } from './FeedbackState'
import { TurnChangeCard } from './TurnChangeCard'
import { useAgentModels, withCurrentModel } from '../lib/agentModels'
import { withCurrentThinking } from '../lib/thinkingModes'
import { shouldSubmitOnComposerKey } from '../lib/composerKeys'
import { formatDuration, toolSummary } from '../lib/chatTiming'
import { agentMatchesWorkdir } from '../lib/workspace'
import { agentBinaryShortName, agentReadiness, type AgentReadiness } from '../lib/agentReadiness'
import { localFileUrl, pickAttachments } from '../lib/tauri'
import { loadQuickPrompts, localizeQuickPrompt, saveQuickPrompts } from '../lib/quickPrompts'
import { canShowChatSidePanel, clampChatSidePanelWidth, shouldShowChatSidePanel, useViewportHeight, useViewportWidth } from '../lib/layout'
import type { Agent, ApprovalPolicy, ChatAttachment, GitDiffFile, LocalSessionInfo, Session, TurnChange } from '../types'

const Markdown = lazy(() => import('./Markdown').then((module) => ({ default: module.Markdown })))
const TerminalPane = lazy(() => import('./TerminalPane').then((module) => ({ default: module.TerminalPane })))
const ChatWorkPanel = lazy(() => import('./ChatWorkPanel').then((module) => ({ default: module.ChatWorkPanel })))

function ChatMarkdown(props: { content: string; baseDir?: string; streaming?: boolean }) {
  return (
    <Suspense fallback={<pre className="markdown markdown-fallback">{props.content.slice(0, 4000)}</pre>}>
      <Markdown {...props} />
    </Suspense>
  )
}

interface PermissionOption {
  value: ApprovalPolicy
  label: string
  icon: IconName
}

type ComposerMenu = 'permission' | 'model'
type SessionDeleteTarget =
  | { kind: 'hub'; session: Session }
  | { kind: 'native'; session: LocalSessionInfo }

const PERMISSION_OPTIONS: PermissionOption[] = [
  { value: 'ask', label: '请求批准', icon: 'shield' },
  { value: 'ai', label: '替我批准', icon: 'check' },
  { value: 'never', label: '完全访问', icon: 'play' },
]

const CHAT_TERMINAL_HEIGHT_KEY = 'zinta.desktop.chat.terminalHeight'
const MIN_CHAT_TERMINAL_HEIGHT = 140
const DEFAULT_CHAT_TERMINAL_HEIGHT = 280

function clampChatTerminalHeight(value: number, viewportHeight: number): number {
  const max = Math.max(200, viewportHeight - 220)
  return Math.min(max, Math.max(MIN_CHAT_TERMINAL_HEIGHT, value))
}

function initialChatTerminalHeight(): number {
  if (typeof window === 'undefined') return DEFAULT_CHAT_TERMINAL_HEIGHT
  try {
    const saved = Number(window.localStorage.getItem(CHAT_TERMINAL_HEIGHT_KEY))
    if (Number.isFinite(saved) && saved > 0) return clampChatTerminalHeight(saved, window.innerHeight)
  } catch {
    // Fall back to the default height when localStorage is unavailable.
  }
  return DEFAULT_CHAT_TERMINAL_HEIGHT
}

const CHAT_SIDE_PANEL_KEY = 'zinta.desktop.chat.sidePanelOpen'
const CHAT_SIDE_TAB_KEY = 'zinta.desktop.chat.sideTab'
type ChatSideTab = 'sessions' | 'files' | 'changes'

function initialChatSideTab(): ChatSideTab {
  if (typeof window === 'undefined') return 'sessions'
  const saved = window.localStorage.getItem(CHAT_SIDE_TAB_KEY)
  return saved === 'files' || saved === 'changes' ? saved : 'sessions'
}

function initialSidePanelOpen(): boolean {
  if (typeof window === 'undefined') return true
  return window.localStorage.getItem(CHAT_SIDE_PANEL_KEY) !== '0'
}

const CHAT_SIDE_WIDTH_KEY = 'zinta.desktop.chat.sideWidth'

function initialChatSideWidth(): number {
  const viewport = typeof window === 'undefined' ? 1440 : window.innerWidth
  try {
    const saved = typeof window === 'undefined' ? 0 : Number(window.localStorage.getItem(CHAT_SIDE_WIDTH_KEY))
    return clampChatSidePanelWidth(viewport, Number.isFinite(saved) && saved > 0 ? saved : 320)
  } catch {
    // Fall back to the default width when localStorage is unavailable.
  }
  return clampChatSidePanelWidth(viewport, 320)
}

const LONG_MESSAGE_COLLAPSE_THRESHOLD = 8000
const LONG_MESSAGE_PLAIN_THRESHOLD = 20000
const LONG_MESSAGE_PREVIEW_CHARS = 600

function longMessageLabel(content: string): string {
  const match = content.match(/^\[PROJECT_STAGE:([^\]]+)\]/)
  return match ? `项目指令 · ${match[1]}` : '长消息'
}

const UserMessageContent = memo(function UserMessageContent({ content, baseDir }: { content: string; baseDir: string }) {
  const [expanded, setExpanded] = useState(false)
  if (content.length <= LONG_MESSAGE_COLLAPSE_THRESHOLD) {
    return <ChatMarkdown content={content} baseDir={baseDir} />
  }
  const preview = content.slice(0, LONG_MESSAGE_PREVIEW_CHARS)
  return (
    <div className="message-long-prompt">
      <div className="message-long-prompt-head">
        <span className="message-long-prompt-badge">{longMessageLabel(content)}</span>
        <span className="message-long-prompt-meta">{content.length.toLocaleString('zh-CN')} 字</span>
        <button
          type="button"
          className="text-button message-long-prompt-toggle"
          onClick={() => setExpanded((value) => !value)}
          aria-expanded={expanded}
        >
          {expanded ? '收起' : '展开完整内容'}
        </button>
      </div>
      {expanded ? (
        content.length >= LONG_MESSAGE_PLAIN_THRESHOLD
          ? <pre className="message-long-prompt-full">{content}</pre>
          : <ChatMarkdown content={content} baseDir={baseDir} />
      ) : (
        <p className="message-long-prompt-preview">{preview}{content.length > preview.length ? '…' : ''}</p>
      )}
    </div>
  )
})

function AgentBinaryName({ agent, locale }: { agent: Agent; locale: Locale }) {
  const name = agentBinaryShortName(agent)
  return name
    ? <code className="agent-binary-name">{name}</code>
    : <span className="agent-binary-fallback">{translate(locale, 'chat.defaultBinary')}</span>
}

function agentReadinessLabel(readiness: AgentReadiness, locale: Locale): string {
  switch (readiness) {
    case 'offline': return translate(locale, 'chat.agentOffline')
    case 'disabled': return translate(locale, 'chat.agentDisabled')
    case 'binary-missing': return translate(locale, 'chat.agentBinaryMissing')
    default: return ''
  }
}

function agentUnavailableMessage(readiness: AgentReadiness, name: string, locale: Locale): string {
  if (readiness === 'disabled') return translate(locale, 'chat.disabledCannotSend', { name })
  if (readiness === 'binary-missing') return translate(locale, 'chat.binaryMissingCannotSend', { name })
  return translate(locale, 'chat.offlineCannotSend', { name })
}

function AgentPicker({
  agents,
  selectedAgentId,
  locale,
  onSelect,
}: {
  agents: Agent[]
  selectedAgentId: string | null
  locale: Locale
  onSelect: (id: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const selected = agents.find((agent) => agent.id === selectedAgentId)
  const selectedReadiness = selected ? agentReadiness(selected) : null
  const pickerLabel = translate(locale, selected ? 'chat.switchAgent' : 'chat.selectAgent')
  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return agents
    return agents.filter((agent) => {
      const configuredBinary = agent.conn?.native?.binary
      const rawBinary = typeof configuredBinary === 'string' ? configuredBinary : ''
      return `${agent.owner || ''}/${agent.name} ${agent.type} ${agent.description || ''} ${agentBinaryShortName(agent)} ${rawBinary}`
        .toLowerCase()
        .includes(needle)
    })
  }, [agents, query])

  useEffect(() => {
    if (!open) return
    const close = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', closeOnEscape)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', closeOnEscape)
    }
  }, [open])

  const choose = (id: string) => {
    setOpen(false)
    setQuery('')
    onSelect(id)
  }

  return (
    <div className="agent-picker" ref={rootRef}>
      <button
        type="button"
        className={`agent-picker-trigger${open ? ' open' : ''}`}
        onClick={() => { setOpen((value) => !value); setQuery('') }}
        aria-label={pickerLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        title={pickerLabel}
      >
        <span className="agent-picker-mark"><Icon name="agents" size={15} /></span>
        <span className="agent-picker-current">
          <strong>{selected ? `${selected.owner ? `${selected.owner}/` : ''}${selected.name}` : translate(locale, 'chat.selectAgent')}</strong>
          {selected && selectedReadiness && (
            <small className="agent-picker-meta">
              <AgentBinaryName agent={selected} locale={locale} />
              {selectedReadiness !== 'ready' && (
                <span className={`agent-readiness ${selectedReadiness}`}>{agentReadinessLabel(selectedReadiness, locale)}</span>
              )}
            </small>
          )}
        </span>
        <Icon name="chevron-down" size={14} className="agent-picker-chevron" />
      </button>
      {open && (
        <div className="agent-picker-popover" role="listbox" aria-label={pickerLabel}>
          {agents.length > 5 && (
            <label className="agent-picker-search">
              <Icon name="search" size={13} />
              <input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder={translate(locale, 'chat.searchAgents')}
                aria-label={translate(locale, 'chat.searchAgents')}
                autoFocus
              />
            </label>
          )}
          <div className="agent-picker-list">
            {filtered.map((agent) => {
              const active = agent.id === selectedAgentId
              const name = `${agent.owner ? `${agent.owner}/` : ''}${agent.name}`
              const readiness = agentReadiness(agent)
              const disabled = readiness === 'disabled'
              return (
                <button
                  key={agent.id}
                  type="button"
                  role="option"
                  aria-selected={active}
                  aria-disabled={disabled || undefined}
                  disabled={disabled}
                  className={`agent-picker-option${active ? ' active' : ''}`}
                  onClick={() => choose(agent.id)}
                >
                  <span className="agent-picker-option-copy">
                    <strong>{name}</strong>
                    <small className="agent-picker-meta">
                      <AgentBinaryName agent={agent} locale={locale} />
                      {readiness !== 'ready' && (
                        <span className={`agent-readiness ${readiness}`}>{agentReadinessLabel(readiness, locale)}</span>
                      )}
                    </small>
                  </span>
                  {active && <Icon name="check" size={14} />}
                </button>
              )
            })}
            {!filtered.length && <div className="agent-picker-empty">{translate(locale, 'chat.noMatchingAgents')}</div>}
          </div>
        </div>
      )}
    </div>
  )
}

function AgentChooser({
  agents,
  locale,
  onSelect,
}: {
  agents: Agent[]
  locale: Locale
  onSelect: (id: string) => void
}) {
  return (
    <section className="agent-chooser" aria-label={translate(locale, 'chat.selectAgent')}>
      <header className="agent-chooser-head">
        <span className="agent-chooser-mark"><Icon name="agents" size={20} /></span>
        <div>
          <strong>{translate(locale, 'chat.selectAgent')}</strong>
          <p>{translate(locale, 'chat.chooserDesc')}</p>
        </div>
      </header>
      <div className="agent-chooser-grid">
        {agents.map((agent) => {
          const name = `${agent.owner ? `${agent.owner}/` : ''}${agent.name}`
          const readiness = agentReadiness(agent)
          const disabled = readiness === 'disabled'
          return (
            <button
              key={agent.id}
              type="button"
              aria-disabled={disabled || undefined}
              disabled={disabled}
              className="agent-chooser-item"
              onClick={() => onSelect(agent.id)}
            >
              <span className="agent-chooser-copy">
                <strong>{name}</strong>
                <small className="agent-picker-meta">
                  <AgentBinaryName agent={agent} locale={locale} />
                  {readiness !== 'ready' && (
                    <span className={`agent-readiness ${readiness}`}>{agentReadinessLabel(readiness, locale)}</span>
                  )}
                </small>
              </span>
              <Icon name="chevron-right" size={15} />
            </button>
          )
        })}
      </div>
    </section>
  )
}

interface ChatViewProps {
  onQuickStart: () => void
  workspaceMode?: boolean
  workdir?: string
  workspacePanelOpen?: boolean
  workspacePanelAvailable?: boolean
  onWorkspacePanelOpenChange?: (open: boolean) => void
  onWorkspacePanelTabChange?: (tab: 'files' | 'changes') => void
  openFileRequest?: { path: string | null; token: number } | null
  changedFiles?: GitDiffFile[]
  onBeforeSend?: () => Promise<void> | void
  onAfterSend?: () => Promise<void> | void
  onOpenChanges?: (filePath?: string) => void
  turnChanges?: Record<string, TurnChange>
  onUndoTurnChange?: (change: TurnChange) => Promise<void> | void
  onApplyFile?: (path: string) => void
  onRejectFile?: (path: string) => void
  onApplyAll?: () => void
  onRejectAll?: () => void
  reviewBusy?: boolean
}

export function ChatView({
  onQuickStart,
  workspaceMode = false,
  workdir = '',
  workspacePanelOpen,
  workspacePanelAvailable = true,
  onWorkspacePanelOpenChange,
  onWorkspacePanelTabChange,
  openFileRequest,
  changedFiles = [],
  onBeforeSend,
  onAfterSend,
  onOpenChanges,
  turnChanges = {},
  onUndoTurnChange,
  onApplyFile,
  onRejectFile,
  onApplyAll,
  onRejectAll,
  reviewBusy = false,
}: ChatViewProps) {
  const {
    locale = 'zh-CN',
    agents,
    selectedAgentId,
    sessions,
    nativeSessions,
    nativeSessionsLoading,
    activeSessionId,
    messages,
    streaming,
    activeTurnId,
    conversations = {},
    selectAgent,
    newSession,
    openSession,
    loadOlderMessages,
    openNativeSession,
    deleteSession,
    deleteNativeSession,
    sendMessage,
    cancelTurn,
    decideApproval,
    updateAgent,
    updateAgentModel,
    updateAgentThinking,
  } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    agents: state.agents,
    selectedAgentId: state.selectedAgentId,
    sessions: state.sessions,
    nativeSessions: state.nativeSessions,
    nativeSessionsLoading: state.nativeSessionsLoading,
    activeSessionId: state.activeSessionId,
    messages: state.messages,
    streaming: state.streaming,
    activeTurnId: state.activeTurnId,
    conversations: state.conversations,
    selectAgent: state.selectAgent,
    newSession: state.newSession,
    openSession: state.openSession,
    loadOlderMessages: state.loadOlderMessages,
    openNativeSession: state.openNativeSession,
    deleteSession: state.deleteSession,
    deleteNativeSession: state.deleteNativeSession,
    sendMessage: state.sendMessage,
    cancelTurn: state.cancelTurn,
    decideApproval: state.decideApproval,
    updateAgent: state.updateAgent,
    updateAgentModel: state.updateAgentModel,
    updateAgentThinking: state.updateAgentThinking,
  })))
  const [prompt, setPrompt] = useState('')
  const [attachments, setAttachments] = useState<ChatAttachment[]>([])
  const [attachmentError, setAttachmentError] = useState('')
  const [modelUpdating, setModelUpdating] = useState(false)
  const [modelError, setModelError] = useState('')
  const [thinkingUpdating, setThinkingUpdating] = useState(false)
  const [thinkingError, setThinkingError] = useState('')
  const [openMenu, setOpenMenu] = useState<ComposerMenu | null>(null)
  const [permissionUpdating, setPermissionUpdating] = useState(false)
  const [permissionError, setPermissionError] = useState('')
  const [quickPrompts, setQuickPrompts] = useState<string[]>(() => loadQuickPrompts(typeof window === 'undefined' ? undefined : window.localStorage))
  const [editingQuickPrompts, setEditingQuickPrompts] = useState(false)
  const [quickPromptDraft, setQuickPromptDraft] = useState<string[]>(['', '', ''])
  const [deleteTarget, setDeleteTarget] = useState<SessionDeleteTarget | null>(null)
  const [terminalOpen, setTerminalOpen] = useState(false)
  const [terminalMounted, setTerminalMounted] = useState(false)
  const [terminalHeight, setTerminalHeight] = useState(initialChatTerminalHeight)
  const [headerMenu, setHeaderMenu] = useState<'workspace' | null>(null)
  const [sidePanelOpen, setSidePanelOpen] = useState(initialSidePanelOpen)
  const [sidePanelWidth, setSidePanelWidth] = useState(initialChatSideWidth)
  const [sideTab, setSideTab] = useState<ChatSideTab>(initialChatSideTab)
  const viewportWidth = useViewportWidth()
  const viewportHeight = useViewportHeight()
  const effectiveSidePanelWidth = clampChatSidePanelWidth(viewportWidth, sidePanelWidth)
  const effectiveTerminalHeight = clampChatTerminalHeight(terminalHeight, viewportHeight)
  const headerActionsRef = useRef<HTMLDivElement>(null)
  const composerActionsRef = useRef<HTMLDivElement>(null)
  const composerRef = useRef<HTMLTextAreaElement>(null)
  const composingRef = useRef(false)
  const scrollRef = useRef<HTMLDivElement>(null)
  const followOutputRef = useRef(true)
  const historyAnchorRef = useRef<{ scrollHeight: number; scrollTop: number; firstMessageId: string | null } | null>(null)
  const loadingOlderRef = useRef(false)
  const olderRequestRef = useRef(false)
  const scrollToTopAfterOlderRef = useRef(false)
  const availableAgents = useMemo(
    () => workspaceMode && workdir
      ? agents.filter((agent) => agentMatchesWorkdir(agent, workdir))
      : agents,
    [agents, workspaceMode, workdir],
  )
  const selectedAgent = availableAgents.find((agent) => agent.id === selectedAgentId)
  const selectedAgentReadiness = selectedAgent ? agentReadiness(selectedAgent) : null
  const selectedAgentCanSend = selectedAgentReadiness === 'ready'
  const selectedAgentUnavailableMessage = selectedAgent && selectedAgentReadiness && selectedAgentReadiness !== 'ready'
    ? agentUnavailableMessage(selectedAgentReadiness, selectedAgent.name, locale)
    : ''
  const hubSessions = useMemo(() => sessions.filter((session) => !session.nativeHistory), [sessions])
  const activeNativeSessionId = useMemo(
    () => sessions.find((session) => session.id === activeSessionId && session.nativeHistory)?.nativeSessionId,
    [activeSessionId, sessions],
  )
  const sessionSelectValue = activeNativeSessionId ? `native:${activeNativeSessionId}` : (activeSessionId ?? '')
  const selectedNativeSession = sessionSelectValue.startsWith('native:')
    ? nativeSessions.find((session) => session.id === sessionSelectValue.slice('native:'.length))
    : undefined
  const selectedHubSession = !sessionSelectValue.startsWith('native:')
    ? hubSessions.find((session) => session.id === sessionSelectValue)
    : undefined
  const selectedSessionDeletable = selectedNativeSession
    ? selectedNativeSession.deletable !== false
    : Boolean(selectedHubSession && !selectedHubSession.readOnly)
  const activeConversation = selectedAgentId ? conversations[selectedAgentId] : undefined
  const activeConversationReady = Boolean(activeConversation && activeConversation.activeSessionId === activeSessionId)
  const hasOlderMessages = activeConversationReady && Boolean(activeConversation?.hasOlderMessages)
  const loadingOlderMessages = activeConversationReady && Boolean(activeConversation?.loadingOlderMessages)
  const selectedAgentWorkdir = workdir || (selectedAgent ? String(selectedAgent.conn.native?.workdir ?? '') : '')
  const workspaceLabel = selectedAgentWorkdir.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || ''
  const currentPermission = (selectedAgent?.conn.native?.approvalPolicy as ApprovalPolicy | undefined)
    ?? (selectedAgent?.type === 'pi' ? 'never' : 'ask')
  const activePermission = PERMISSION_OPTIONS.find((option) => option.value === currentPermission) ?? PERMISSION_OPTIONS[0]
  const currentModel = selectedAgent ? String(selectedAgent.conn.native?.model ?? '') : ''
  const {
    models,
    loading: modelsLoading,
    error: modelsError,
    refresh: refreshModels,
  } = useAgentModels(
    selectedAgent?.type ?? '',
    selectedAgent?.conn.native ?? {},
    Boolean(selectedAgent),
  )
  const modelChoices = withCurrentModel(models, currentModel)
  const currentThinking = selectedAgent ? String(selectedAgent.conn.native?.thinking ?? '') : ''
  const thinkingChoices = withCurrentThinking(selectedAgent?.type ?? '', currentThinking)
  const modelPickerDisabled = !selectedAgent || streaming
  const hasComposerContext = Boolean(
    selectedAgent || workspaceLabel || modelsError || permissionError || modelError || thinkingError || attachmentError,
  )

  // Restore the viewport after prepending older messages so the content the
  // user was reading does not jump down. Appending new messages keeps the
  // anchor message at index 0 and therefore leaves the anchor untouched.
  useLayoutEffect(() => {
    const anchor = historyAnchorRef.current
    const el = scrollRef.current
    if (!anchor || !el || !anchor.firstMessageId) return
    const anchorIndex = messages.findIndex((message) => message.id === anchor.firstMessageId)
    if (anchorIndex <= 0) return
    historyAnchorRef.current = null
    if (scrollToTopAfterOlderRef.current) {
      scrollToTopAfterOlderRef.current = false
      followOutputRef.current = false
      el.scrollTop = 0
      return
    }
    el.scrollTop = anchor.scrollTop + (el.scrollHeight - anchor.scrollHeight)
  }, [messages])

  // Keep the transcript pinned to the latest output without replaying a smooth
  // scroll animation on every streaming token or tool-output update.
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (!el || !followOutputRef.current) return
    el.scrollTop = el.scrollHeight
  }, [messages, streaming])

  useLayoutEffect(() => {
    followOutputRef.current = true
    historyAnchorRef.current = null
    loadingOlderRef.current = false
    olderRequestRef.current = false
    scrollToTopAfterOlderRef.current = false
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [activeSessionId])

  // Drop a stale scroll anchor when an older-page request ends without
  // prepending rows (for example after a network error).
  useLayoutEffect(() => {
    if (loadingOlderMessages) {
      loadingOlderRef.current = true
      return
    }
    if (!loadingOlderRef.current) return
    loadingOlderRef.current = false
    historyAnchorRef.current = null
    scrollToTopAfterOlderRef.current = false
  }, [loadingOlderMessages])

  // Refresh the pending anchor after any append/streaming commit so the
  // prepend restores the viewport from the latest layout.
  useLayoutEffect(() => {
    if (!olderRequestRef.current || !historyAnchorRef.current) return
    const el = scrollRef.current
    if (!el) return
    historyAnchorRef.current = {
      scrollHeight: el.scrollHeight,
      scrollTop: el.scrollTop,
      firstMessageId: messages[0]?.id ?? null,
    }
  }, [messages, streaming])

  useLayoutEffect(() => {
    const el = composerRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(Math.max(el.scrollHeight, 32), 160)}px`
  }, [prompt])

  useEffect(() => {
    if (!openMenu) return
    const close = (event: PointerEvent) => {
      if (!composerActionsRef.current?.contains(event.target as Node)) setOpenMenu(null)
    }
    const key = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpenMenu(null)
    }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', key)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', key)
    }
  }, [openMenu])

  useEffect(() => {
    if (!headerMenu) return
    const close = (event: PointerEvent) => {
      if (!headerActionsRef.current?.contains(event.target as Node)) setHeaderMenu(null)
    }
    const key = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setHeaderMenu(null)
    }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', key)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', key)
    }
  }, [headerMenu])

  useEffect(() => {
    if (!workspaceMode || !workdir || availableAgents.length === 0) return
    if (selectedAgentId && availableAgents.some((agent) => agent.id === selectedAgentId)) return
    void selectAgent(availableAgents[0].id, { keepPage: true })
  }, [availableAgents, selectedAgentId, selectAgent, workdir, workspaceMode])

  useEffect(() => {
    if (!selectedAgentWorkdir && terminalOpen) setTerminalOpen(false)
  }, [selectedAgentWorkdir, terminalOpen])

  useEffect(() => {
    if (!openFileRequest) return
    if (workspaceMode) {
      onWorkspacePanelTabChange?.('changes')
      onWorkspacePanelOpenChange?.(true)
    } else {
      setSideTab('changes')
      setSidePanelOpen(true)
      if (typeof window !== 'undefined') {
        try {
          window.localStorage.setItem(CHAT_SIDE_PANEL_KEY, '1')
        } catch {
          // Side-panel persistence is optional.
        }
      }
    }
  }, [openFileRequest?.token])

  useEffect(() => {
    const onTerminalShortcut = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.repeat || deleteTarget) return
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.shiftKey) return
      if (event.key.toLowerCase() !== 'j') return
      if (!selectedAgentWorkdir) return
      event.preventDefault()
      event.stopImmediatePropagation()
      setTerminalOpen((open) => {
        if (!open) setTerminalMounted(true)
        return !open
      })
    }
    window.addEventListener('keydown', onTerminalShortcut, true)
    return () => window.removeEventListener('keydown', onTerminalShortcut, true)
  }, [deleteTarget, selectedAgentWorkdir])

  useEffect(() => {
    try {
      window.localStorage.setItem(CHAT_SIDE_TAB_KEY, sideTab)
    } catch {
      // Side-tab persistence is optional.
    }
  }, [sideTab])

  const resizeTerminalWithKeyboard = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return
    event.preventDefault()
    const delta = event.key === 'ArrowUp' ? 32 : -32
    setTerminalHeight((current) => clampChatTerminalHeight(current + delta, viewportHeight))
  }

  const requestOlderMessages = (source: 'scroll' | 'button' = 'scroll') => {
    if (!hasOlderMessages || loadingOlderMessages || olderRequestRef.current) return
    const el = scrollRef.current
    if (el) {
      historyAnchorRef.current = {
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
        firstMessageId: messages[0]?.id ?? null,
      }
    }
    scrollToTopAfterOlderRef.current = source === 'button'
    olderRequestRef.current = true
    const pending = loadOlderMessages()
    if (pending) {
      void pending.finally(() => { olderRequestRef.current = false })
    } else {
      olderRequestRef.current = false
    }
  }

  const handleMessageScroll = () => {
    const el = scrollRef.current
    if (!el) return
    followOutputRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
    const anchor = historyAnchorRef.current
    if (anchor) {
      historyAnchorRef.current = {
        ...anchor,
        scrollHeight: el.scrollHeight,
        scrollTop: el.scrollTop,
      }
    }
    if (el.scrollTop <= 64 && el.scrollHeight > el.clientHeight + 64) {
      requestOlderMessages()
    }
  }

  const setTerminalVisibility = (open: boolean) => {
    if (open && !selectedAgentWorkdir) return
    if (open) setTerminalMounted(true)
    setTerminalOpen(open)
  }

  const toggleTerminal = () => {
    setTerminalVisibility(!terminalOpen)
  }

  const persistSidePanelOpen = (open: boolean) => {
    if (typeof window === 'undefined') return
    try {
      window.localStorage.setItem(CHAT_SIDE_PANEL_KEY, open ? '1' : '0')
    } catch {
      // Side-panel persistence is optional.
    }
  }

  const updateSidePanelOpen = (open: boolean) => {
    setSidePanelOpen(open)
    persistSidePanelOpen(open)
  }

  const toggleSidePanel = () => {
    updateSidePanelOpen(!sidePanelOpen)
  }

  const openSidePanelTab = (tab: 'files' | 'changes') => {
    setSideTab(tab)
    updateSidePanelOpen(true)
  }

  const startSidePanelResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return
    event.preventDefault()
    const startX = event.clientX
    const startWidth = effectiveSidePanelWidth
    const move = (moveEvent: PointerEvent) => {
      setSidePanelWidth(clampChatSidePanelWidth(viewportWidth, startWidth + (startX - moveEvent.clientX)))
    }
    const stop = (upEvent: PointerEvent) => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
      const next = clampChatSidePanelWidth(viewportWidth, startWidth + (startX - upEvent.clientX))
      setSidePanelWidth(next)
      try {
        window.localStorage.setItem(CHAT_SIDE_WIDTH_KEY, String(Math.round(next)))
      } catch {
        // Width persistence is optional.
      }
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop, { once: true })
  }

  const resizeSidePanelWithKeyboard = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowLeft') {
      event.preventDefault()
      setSidePanelWidth((width) => {
        const next = clampChatSidePanelWidth(viewportWidth, width + 20)
        try {
          window.localStorage.setItem(CHAT_SIDE_WIDTH_KEY, String(Math.round(next)))
        } catch {
          // Width persistence is optional.
        }
        return next
      })
    } else if (event.key === 'ArrowRight') {
      event.preventDefault()
      setSidePanelWidth((width) => {
        const next = clampChatSidePanelWidth(viewportWidth, width - 20)
        try {
          window.localStorage.setItem(CHAT_SIDE_WIDTH_KEY, String(Math.round(next)))
        } catch {
          // Width persistence is optional.
        }
        return next
      })
    }
  }

  const sidePanelVisible = sidePanelOpen && shouldShowChatSidePanel(viewportWidth, effectiveSidePanelWidth)
  const panelAvailable = workspaceMode ? workspacePanelAvailable : canShowChatSidePanel(viewportWidth)
  const activeWorkspacePanelOpen = workspaceMode ? Boolean(workspacePanelOpen) : sidePanelVisible
  const openWorkspacePanelTab = (tab: 'files' | 'changes') => {
    if (!panelAvailable) return
    if (workspaceMode) {
      onWorkspacePanelTabChange?.(tab)
      onWorkspacePanelOpenChange?.(true)
    } else {
      openSidePanelTab(tab)
    }
  }
  const toggleWorkspacePanel = () => {
    if (!panelAvailable) return
    if (workspaceMode) onWorkspacePanelOpenChange?.(!workspacePanelOpen)
    else toggleSidePanel()
  }

  const startTerminalResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    event.preventDefault()
    const startY = event.clientY
    const startHeight = event.currentTarget.parentElement?.getBoundingClientRect().height ?? terminalHeight
    const move = (moveEvent: PointerEvent) => {
      setTerminalHeight(clampChatTerminalHeight(startHeight + startY - moveEvent.clientY, viewportHeight))
    }
    const finish = (upEvent: PointerEvent) => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', finish)
      const next = clampChatTerminalHeight(startHeight + startY - upEvent.clientY, viewportHeight)
      setTerminalHeight(next)
      try {
        window.localStorage.setItem(CHAT_TERMINAL_HEIGHT_KEY, String(Math.round(next)))
      } catch {
        // Height persistence is optional.
      }
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', finish)
  }

  const addAttachments = async () => {
    if (!selectedAgent || !selectedAgentCanSend || streaming) return
    setAttachmentError('')
    try {
      const picked = await pickAttachments()
      setAttachments((current) => {
        const existing = new Set(current.map((attachment) => attachment.path))
        return [...current, ...picked.filter((attachment) => !existing.has(attachment.path))]
      })
    } catch (error) {
      setAttachmentError(error instanceof Error ? error.message : String(error))
    }
  }

  const removeAttachment = (path: string) => {
    setAttachments((current) => current.filter((attachment) => attachment.path !== path))
  }

  const submit = async () => {
    if (!selectedAgentCanSend || (!prompt.trim() && attachments.length === 0) || streaming) return
    const current = prompt
    const currentAttachments = attachments
    followOutputRef.current = true
    setPrompt('')
    setAttachments([])
    setAttachmentError('')
    try {
      await onBeforeSend?.()
    } catch {
      // A failed baseline refresh should not prevent sending the message.
    }
    try {
      await sendMessage(current, currentAttachments)
    } finally {
      try {
        await onAfterSend?.()
      } catch {
        // The turn result is already rendered; refresh failures are non-fatal.
      }
    }
  }

  const changeModel = async (value: string) => {
    if (!selectedAgent || streaming || modelUpdating || value === currentModel) return
    setModelUpdating(true)
    setModelError('')
    try {
      await updateAgentModel(selectedAgent.id, value)
    } catch (error) {
      setModelError(error instanceof Error ? error.message : String(error))
    } finally {
      setModelUpdating(false)
    }
  }

  const changeThinking = async (value: string) => {
    if (!selectedAgent || streaming || thinkingUpdating || value === currentThinking) return
    setThinkingUpdating(true)
    setThinkingError('')
    try {
      await updateAgentThinking(selectedAgent.id, value)
    } catch (error) {
      setThinkingError(error instanceof Error ? error.message : String(error))
    } finally {
      setThinkingUpdating(false)
    }
  }

  const permissionOptionDisabled = (value: ApprovalPolicy) => {
    if (!selectedAgent || streaming || permissionUpdating) return true
    if (selectedAgent.type === 'pi') return value !== 'never'
    if (value === 'ai' && selectedAgent.type !== 'codex' && selectedAgent.type !== 'claudecode') return true
    return false
  }

  const changePermission = async (value: ApprovalPolicy) => {
    setOpenMenu(null)
    if (!selectedAgent || streaming || permissionUpdating || value === currentPermission) {
      return
    }
    setPermissionUpdating(true)
    setPermissionError('')
    try {
      const native = { ...selectedAgent.conn.native, approvalPolicy: value }
      await updateAgent(selectedAgent.id, {
        conn: {
          mode: selectedAgent.conn.mode,
          endpoint: selectedAgent.conn.endpoint,
          native,
        },
      })
    } catch (error) {
      setPermissionError(error instanceof Error ? error.message : String(error))
    } finally {
      setPermissionUpdating(false)
    }
  }

  const openQuickPromptEditor = () => {
    setQuickPromptDraft([0, 1, 2].map((index) => quickPrompts[index] ?? ''))
    setEditingQuickPrompts(true)
  }

  const updateQuickPromptDraft = (index: number, value: string) => {
    setQuickPromptDraft((current) => current.map((item, itemIndex) => itemIndex === index ? value : item))
  }

  const commitQuickPrompts = () => {
    const next = saveQuickPrompts(typeof window === 'undefined' ? undefined : window.localStorage, quickPromptDraft)
    setQuickPrompts(next)
    setEditingQuickPrompts(false)
  }

  const selectSessionValue = (value: string) => {
    if (!value) {
      newSession()
      return
    }
    if (value.startsWith('native:')) {
      const nativeId = value.slice('native:'.length)
      const nativeSession = nativeSessions.find((item) => item.id === nativeId)
      if (nativeSession) void openNativeSession(nativeSession)
      return
    }
    void openSession(value)
  }

  const deleteSelectedSession = () => {
    if (selectedNativeSession) setDeleteTarget({ kind: 'native', session: selectedNativeSession })
    else if (selectedHubSession && !selectedHubSession.readOnly) setDeleteTarget({ kind: 'hub', session: selectedHubSession })
  }

  if (!workspaceMode && agents.length === 0) {
    return (
      <FeedbackState
        className="chat-feedback-empty"
        icon="agents"
        title={translate(locale, 'chat.noAvailableTitle')}
        description={translate(locale, 'chat.noAvailableDesc')}
        action={<button className="primary-button" onClick={onQuickStart}><Icon name="plus" size={16} />{translate(locale, 'chat.noAvailableCta')}</button>}
      />
    )
  }

  const headerActions = (
          <div className="chat-head-actions" ref={headerActionsRef}>
            <button
              className={`icon-button chat-head-action${headerMenu === 'workspace' ? ' active' : ''}`}
              type="button"
              onClick={() => setHeaderMenu((menu) => menu === 'workspace' ? null : 'workspace')}
              disabled={!selectedAgentWorkdir}
              aria-haspopup="menu"
              aria-expanded={headerMenu === 'workspace'}
              aria-label="工作区菜单"
              title={!selectedAgentWorkdir
                ? '当前 Agent 未配置工作目录，无法打开文件与终端'
                : '工作区菜单：文件目录、文件变更、终端'}
            >
              <Icon name="overview" size={18} />
            </button>
            <button
              className={`icon-button chat-head-action${activeWorkspacePanelOpen ? ' active' : ''}`}
              type="button"
              onClick={toggleWorkspacePanel}
              disabled={!panelAvailable}
              aria-pressed={activeWorkspacePanelOpen}
              aria-label={!panelAvailable ? '窗口宽度不足，侧边栏不可用' : activeWorkspacePanelOpen ? '隐藏侧边栏' : '显示侧边栏'}
              title={!panelAvailable
                ? '窗口宽度不足，无法展开侧边栏'
                : activeWorkspacePanelOpen ? '隐藏侧边栏' : '显示侧边栏'}
            >
              <Icon name="panel" size={18} />
            </button>
            {headerMenu === 'workspace' && (
              <div className="chat-head-menu" role="menu" aria-label="工作区菜单">
                <button
                  type="button"
                  role="menuitem"
                  disabled={!panelAvailable}
                  title={!panelAvailable ? '窗口宽度不足，无法展开侧边栏' : undefined}
                  onClick={() => {
                    setHeaderMenu(null)
                    openWorkspacePanelTab('files')
                  }}
                >
                  <Icon name="folder" size={15} />
                  <span>打开文件目录</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  disabled={!panelAvailable}
                  title={!panelAvailable ? '窗口宽度不足，无法展开侧边栏' : undefined}
                  onClick={() => {
                    setHeaderMenu(null)
                    openWorkspacePanelTab('changes')
                  }}
                >
                  <Icon name="workspace" size={15} />
                  <span>文件变更</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  aria-keyshortcuts="Control+J Meta+J"
                  onClick={() => {
                    setHeaderMenu(null)
                    toggleTerminal()
                  }}
                >
                  <Icon name="terminal" size={15} />
                  <span>{terminalOpen ? '隐藏终端' : '终端'}</span>
                  <kbd>Ctrl/⌘+J</kbd>
                </button>
              </div>
            )}
          </div>
  )

  return (
    <>
    <div
      className={workspaceMode
        ? 'workspace-chat-layout'
        : `chat-layout${sidePanelVisible ? '' : ' side-hidden'}${sideTab === 'sessions' ? '' : ' work-panel'}`}
      style={!workspaceMode ? { '--chat-side-width': `${effectiveSidePanelWidth}px` } as CSSProperties : undefined}
    >
      <div className={`chat-main panel${workspaceMode ? ' workspace-chat-main' : ''}`}>
        {workspaceMode ? (
          <div className="workspace-chat-toolbar">
            <AgentPicker
              agents={availableAgents}
              selectedAgentId={selectedAgentId}
              locale={locale}
              onSelect={(id) => void selectAgent(id, { keepPage: true })}
            />
            <div className="workspace-chat-controls">
              {changedFiles.length > 0 && (
                <button
                  className="workspace-chat-change-badge"
                  type="button"
                  onClick={() => onOpenChanges?.()}
                  title="打开工作区变更"
                >
                  <span className="workspace-change-dot" />
                  {changedFiles.length} 个变更
                </button>
              )}
              {headerActions}
            </div>
          </div>
        ) : (
        <div className="chat-toolbar">
          <AgentPicker
            agents={availableAgents}
            selectedAgentId={selectedAgentId}
            locale={locale}
            onSelect={(id) => void selectAgent(id)}
          />
          <div className="chat-session-fallback">
            <label className="field-inline">
              <span>会话</span>
              <select
                aria-label="切换会话"
                value={sessionSelectValue}
                onChange={(event) => selectSessionValue(event.target.value)}
                disabled={!selectedAgentId}
              >
                <option value="">新会话</option>
                {hubSessions.length > 0 && (
                  <optgroup label="Zinta 会话">
                    {hubSessions.map((session) => (
                      <option key={session.id} value={session.id}>
                        {session.readOnly ? '项目会话 · ' : ''}{session.title || session.id} · {session.turns} 轮
                      </option>
                    ))}
                  </optgroup>
                )}
                {nativeSessions.length > 0 && (
                  <optgroup label="Agent 本地对话">
                    {nativeSessions.map((session) => (
                      <option key={`native-${session.id}`} value={`native:${session.id}`}>
                        {session.title || session.id}
                      </option>
                    ))}
                  </optgroup>
                )}
              </select>
            </label>
            <button className="secondary-button chat-new-session" type="button" onClick={newSession} disabled={!selectedAgentId}>
              <Icon name="plus" size={14} />{translate(locale, 'chat.newSession')}
            </button>
            <button
              className="secondary-button chat-delete-session"
              type="button"
              onClick={deleteSelectedSession}
              disabled={!selectedSessionDeletable || streaming}
              title={selectedHubSession?.readOnly ? '项目会话请在项目组中管理' : '删除当前会话'}
              aria-label="删除当前会话"
            >
              <Icon name="trash" size={14} />
            </button>
          </div>
          {headerActions}
        </div>
        )}

        <div
          className="message-list"
          ref={scrollRef}
          onScroll={handleMessageScroll}
          onClick={(event) => {
            const target = event.target
            if (target instanceof Element && target.closest('summary')) followOutputRef.current = false
          }}
        >
          {!selectedAgent && availableAgents.length > 0 && (
            <AgentChooser
              agents={availableAgents}
              locale={locale}
              onSelect={(id) => void selectAgent(id, { keepPage: workspaceMode })}
            />
          )}
          {!selectedAgent && availableAgents.length === 0 && (
            <div className="chat-empty">
              <span className="empty-agent-icon"><Icon name="agents" size={26} /></span>
              <strong>{translate(locale, 'chat.workspaceNoAgentTitle')}</strong>
              <span>工作区只显示工作目录为 <code>{workdir}</code> 的 Agent。请为这个 Worktree 启动一个 Agent。</span>
              <button className="primary-button" type="button" onClick={onQuickStart}>
                <Icon name="plus" size={16} />为当前工作区启动 Agent
              </button>
            </div>
          )}
          {selectedAgent && messages.length === 0 && (
            <div className="chat-empty">
              <span className="empty-agent-icon"><Icon name="chat" size={26} /></span>
              <strong>{translate(locale, 'chat.startTitle')}</strong>
              <span>{translate(locale, 'chat.startDesc')}</span>
              {editingQuickPrompts ? (
                <div className="quick-prompt-editor">
                  <div className="quick-prompt-editor-head">
                    <strong>自定义快捷</strong>
                    <span>最多 3 个</span>
                  </div>
                  {quickPromptDraft.map((value, index) => (
                    <input
                      key={index}
                      value={value}
                      maxLength={80}
                      placeholder={`快捷 ${index + 1}`}
                      aria-label={`快捷 ${index + 1}`}
                      onChange={(event) => updateQuickPromptDraft(index, event.target.value)}
                    />
                  ))}
                  <div className="quick-prompt-editor-actions">
                    <button className="text-button" type="button" onClick={() => setEditingQuickPrompts(false)}>
                      取消
                    </button>
                    <button className="secondary-button compact" type="button" onClick={commitQuickPrompts}>
                      保存
                    </button>
                  </div>
                </div>
              ) : (
                <div className="prompt-suggestions">
                  {quickPrompts.map((suggestion, index) => (
                    <button key={`${suggestion}-${index}`} type="button" onClick={() => setPrompt(localizeQuickPrompt(locale, suggestion))}>
                      {localizeQuickPrompt(locale, suggestion)}
                    </button>
                  ))}
                  <button
                    className="prompt-suggestions-edit"
                    type="button"
                    onClick={openQuickPromptEditor}
                    title="自定义快捷"
                    aria-label="自定义快捷"
                  >
                    <Icon name="edit" size={14} />
                  </button>
                </div>
              )}
            </div>
          )}
          {messages.length > 0 && (hasOlderMessages || loadingOlderMessages) && (
            <div className="message-history-loader">
              <button
                className="text-button message-history-button"
                type="button"
                onClick={() => requestOlderMessages('button')}
                disabled={loadingOlderMessages}
              >
                {loadingOlderMessages ? '加载更早消息…' : '加载更早消息'}
              </button>
            </div>
          )}
          {messages.map((message) => {
            const pendingApproval = message.status === 'streaming'
              ? message.approvals?.find((approval) => approval.status === 'pending' || approval.status === 'submitting')
              : undefined
            const hasRunningTools = Boolean(message.toolCalls?.some((tool) => tool.status === 'running' || !tool.status))
            const toolGroupState = hasRunningTools
              ? message.status === 'streaming' ? 'running' : 'incomplete'
              : 'completed'
            const toolGroupStateLabel = toolGroupState === 'running'
              ? '执行中'
              : toolGroupState === 'incomplete' ? '未完成' : '已完成'
            return (
            <article key={message.id} className={`message ${message.role}`}>
              <div className="message-avatar">{message.role === 'user' ? '你' : 'AI'}</div>
              <div className="message-body">
                {message.role === 'assistant' && (
                  <div className="message-meta">
                    {selectedAgent?.name || 'Agent'}
                    {message.status && message.status !== 'done' && (
                      <span className={`message-status ${message.status}`}>{messageStatusLabel(message.status)}</span>
                    )}
                    {message.durationMs !== undefined && (
                      <span className="message-duration" title="本轮对话耗时">
                        耗时 {formatDuration(message.durationMs)}
                      </span>
                    )}
                  </div>
                )}
                {message.role === 'assistant' ? (
                  <>
                    {message.statusText && <p className="message-progress" role="status">{message.statusText}</p>}
                    {message.thinking && (
                      <ActivityDetails
                        key="thinking"
                        className="thinking-block"
                        summary={
                          <>
                            <span className="thinking-icon">◇</span>
                            <span className="activity-summary-label">思考过程</span>
                            <span className={`activity-summary-state ${message.status === 'streaming' ? 'running' : 'completed'}`}>
                              {message.status === 'streaming' ? '进行中' : '已完成'}
                            </span>
                            <span className="collapse-toggle" />
                          </>
                        }
                      >
                        {() => <div className="thinking-content">{message.thinking}</div>}
                      </ActivityDetails>
                    )}
                    {message.toolCalls && message.toolCalls.length > 0 && (
                      <ActivityDetails
                        key="tools"
                        className="tool-group"
                        summary={
                          <>
                            <span className="tool-group-icon">⌘</span>
                            <span className="tool-group-label">工具操作</span>
                            <span className="tool-group-count">{message.toolCalls.length} 项</span>
                            <span className={`tool-group-state ${toolGroupState}`}>
                              {toolGroupStateLabel}
                            </span>
                            <span className="collapse-toggle" />
                          </>
                        }
                      >
                        {() => <div className="tool-group-body">
                          {message.toolCalls?.map((tool, index) => {
                            const status = tool.status === 'failed'
                              ? 'failed'
                              : tool.status === 'completed'
                                ? 'completed'
                                : tool.status === 'running'
                                  ? message.status === 'streaming' ? 'running' : 'incomplete'
                                  : message.status === 'streaming' ? 'running' : 'completed'
                            const statusLabel = status === 'failed'
                              ? '失败'
                              : status === 'completed'
                                ? '完成'
                                : status === 'running'
                                  ? '执行中'
                                  : '未完成'
                            const duration = formatDuration(tool.durationMs)
                            const summary = toolSummary(tool)
                            return (
                              <details key={tool.id} className={`tool-operation tool-operation-details ${status}`}>
                                <summary className="tool-operation-head" title={summary}>
                                  <span className="tool-operation-index">{index + 1}</span>
                                  <code>{summary}</code>
                                  <span className="tool-operation-duration">{duration || '—'}</span>
                                  <span className={`tool-operation-status ${status}`}>{statusLabel}</span>
                                </summary>
                                <div className="tool-operation-body">
                                  {tool.detail && tool.detail !== tool.name && (
                                    <div className="tool-operation-row">
                                      <span>输入</span>
                                      <pre>{tool.detail}</pre>
                                    </div>
                                  )}
                                  {tool.output !== undefined && tool.output !== '' ? (
                                    <div className="tool-operation-row output">
                                      <span>输出</span>
                                      {containsImageMarkdown(tool.output)
                                        ? <div className="tool-operation-markdown"><ChatMarkdown content={tool.output} baseDir={selectedAgentWorkdir} streaming={message.status === 'streaming'} /></div>
                                        : <pre>{tool.output}</pre>}
                                    </div>
                                  ) : status === 'running' ? (
                                    <div className="tool-operation-empty">等待工具输出…</div>
                                  ) : (
                                    <div className="tool-operation-empty">该操作没有返回输出。</div>
                                  )}
                                </div>
                              </details>
                            )
                          })}
                        </div>}
                      </ActivityDetails>
                    )}
                    <ChatMarkdown
                      streaming={message.status === 'streaming'}
                      content={message.content || (message.status === 'streaming' && !message.statusText && !message.thinking && !message.toolCalls?.length ? '正在思考…' : '')}
                      baseDir={selectedAgentWorkdir}
                    />
                    {message.turnId && turnChanges[message.turnId] && (
                      <TurnChangeCard
                        change={turnChanges[message.turnId]}
                        onOpen={onOpenChanges}
                        onUndo={onUndoTurnChange}
                      />
                    )}
                    {pendingApproval && message.turnId && (
                      <ApprovalDialog
                        approval={pendingApproval}
                        onDecision={(decision, scope) => {
                          void decideApproval(message.turnId!, pendingApproval.id, decision, scope)
                        }}
                        onCancelTurn={() => void cancelTurn()}
                      />
                    )}
                  </>
                ) : (
                  <UserMessageContent content={message.content} baseDir={selectedAgentWorkdir} />
                )}
              </div>
            </article>
            )
          })}
        </div>

        {workspaceMode && changedFiles.length > 0 && (
          <section className="workspace-chat-changes" aria-label="当前工作区变更">
            <header className="workspace-chat-changes-head">
              <button
                className="workspace-changes-title"
                type="button"
                onClick={() => onOpenChanges?.()}
                title="打开工作区变更"
              >
                <span className="workspace-change-dot" />
                <strong>工作区变更</strong>
                <span className="workspace-change-count">{changedFiles.length}</span>
                <span className="workspace-change-total">
                  <b>+{changedFiles.reduce((sum, file) => sum + file.additions, 0)}</b>
                  <i>−{changedFiles.reduce((sum, file) => sum + file.deletions, 0)}</i>
                </span>
              </button>
              <div className="workspace-change-actions">
                {onApplyAll && (
                  <button className="text-button" type="button" onClick={onApplyAll} disabled={reviewBusy}>
                    应用全部
                  </button>
                )}
                {onRejectAll && (
                  <button className="text-button danger" type="button" onClick={onRejectAll} disabled={reviewBusy}>
                    {reviewBusy ? '处理中…' : '拒绝全部'}
                  </button>
                )}
              </div>
            </header>
            <div className="workspace-chat-change-list">
              {changedFiles.map((file) => (
                <div
                  key={`${file.status}-${file.path}`}
                  className="workspace-chat-change-file"
                >
                  <button
                    className="workspace-chat-change-open"
                    type="button"
                    onClick={() => onOpenChanges?.(file.path)}
                    title={file.path}
                  >
                    <span className={`workspace-tree-status status-${changeStatusCode(file)}`}>{changeStatusGlyph(file)}</span>
                    <span>{file.path}</span>
                    <small>{file.binary ? 'BIN' : file.untracked ? 'NEW' : `+${file.additions} −${file.deletions}`}</small>
                  </button>
                  <div className="workspace-change-file-actions">
                    {onApplyFile && (
                      <button type="button" className="text-button" onClick={() => onApplyFile(file.path)} disabled={reviewBusy}>
                        应用
                      </button>
                    )}
                    {onRejectFile && (
                      <button type="button" className="text-button danger" onClick={() => onRejectFile(file.path)} disabled={reviewBusy}>
                        拒绝
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </section>
        )}

        <div className="composer">
          <div className="composer-card">
            {selectedAgent && selectedAgentUnavailableMessage && (
              <div className={`composer-unavailable-note ${selectedAgentReadiness ?? ''}`} role="status">
                {selectedAgentUnavailableMessage}
              </div>
            )}
            {attachments.length > 0 && (
              <div className="composer-attachments">
                {attachments.map((attachment) => (
                  <div key={attachment.path} className={`composer-attachment ${attachment.kind}`} title={attachment.path}>
                    {attachment.kind === 'image'
                      ? <img src={localFileUrl(attachment.path)} alt="" />
                      : <span className="composer-attachment-icon"><Icon name="file" size={14} /></span>}
                    <span className="composer-attachment-name">{attachment.name}</span>
                    <button
                      type="button"
                      onClick={() => removeAttachment(attachment.path)}
                      disabled={streaming}
                      aria-label={`移除 ${attachment.name}`}
                      title={`移除 ${attachment.name}`}
                    >
                      <Icon name="close" size={12} />
                    </button>
                  </div>
                ))}
              </div>
            )}
            <textarea
              ref={composerRef}
              value={prompt}
              onChange={(event) => setPrompt(event.target.value)}
              onCompositionStart={() => { composingRef.current = true }}
              onCompositionEnd={() => { composingRef.current = false }}
              onKeyDown={(event) => {
                if (!shouldSubmitOnComposerKey({
                  key: event.key,
                  shiftKey: event.shiftKey,
                  isComposing: event.nativeEvent.isComposing,
                  keyCode: event.nativeEvent.keyCode,
                }, composingRef.current)) return
                event.preventDefault()
                void submit()
              }}
              placeholder={!selectedAgent
                ? translate(locale, 'chat.placeholderEmpty')
                : !selectedAgentCanSend
                  ? translate(locale, 'chat.placeholderUnavailable')
                  : translate(locale, 'chat.placeholderSelected', { name: selectedAgent.name })}
              title={!selectedAgentCanSend
                ? (selectedAgentUnavailableMessage || translate(locale, 'chat.placeholderEmpty'))
                : translate(locale, 'chat.composerHint')}
              disabled={!selectedAgentCanSend || streaming}
              rows={1}
            />
            <div className="composer-actions" ref={composerActionsRef}>
              <div className="composer-left">
                <button
                  className="composer-tool-button composer-attach-button"
                  type="button"
                  onClick={() => void addAttachments()}
                  disabled={!selectedAgentCanSend || streaming}
                  title="添加图片或文件"
                  aria-label="添加图片或文件"
                >
                  <Icon name="plus" size={18} />
                </button>
                <div className="composer-permission">
                  <button
                    className={`composer-tool-button composer-permission-button${openMenu === 'permission' ? ' active' : ''}`}
                    type="button"
                    onClick={() => setOpenMenu((current) => current === 'permission' ? null : 'permission')}
                    disabled={!selectedAgent || streaming || permissionUpdating}
                    aria-haspopup="menu"
                    aria-expanded={openMenu === 'permission'}
                    aria-label={`权限模式：${activePermission.label}`}
                    title={permissionUpdating ? '正在保存权限模式…' : `权限模式：${activePermission.label}`}
                  >
                    <Icon name="shield" size={16} />
                  </button>
                  {openMenu === 'permission' && (
                    <div className="composer-permission-menu" role="menu" aria-label="权限模式">
                      <div className="composer-permission-menu-title">权限模式</div>
                      {PERMISSION_OPTIONS.map((option) => {
                        const selected = option.value === currentPermission
                        const disabled = permissionOptionDisabled(option.value)
                        return (
                          <button
                            key={option.value}
                            className={selected ? 'active' : ''}
                            type="button"
                            role="menuitemradio"
                            aria-checked={selected}
                            disabled={disabled}
                            title={disabled && !selected ? '当前 Agent 不支持该模式' : option.label}
                            onClick={() => void changePermission(option.value)}
                          >
                            <span className={`composer-permission-dot${selected ? ' active' : ''}`} />
                            <Icon name={option.icon} size={15} />
                            <span>{option.label}</span>
                          </button>
                        )
                      })}
                    </div>
                  )}
                </div>
              </div>
              <div className="composer-right">
                <ModelPicker
                  locale={locale}
                  agentType={selectedAgent?.type ?? ''}
                  currentModel={currentModel}
                  currentThinking={currentThinking}
                  models={modelChoices}
                  modelsLoading={modelsLoading}
                  modelsError={modelsError || modelError}
                  thinkingChoices={thinkingChoices}
                  disabled={modelPickerDisabled}
                  modelUpdating={modelUpdating}
                  thinkingUpdating={thinkingUpdating}
                  open={openMenu === 'model'}
                  onOpenChange={(nextOpen) => setOpenMenu(nextOpen ? 'model' : null)}
                  onChangeModel={(value) => void changeModel(value)}
                  onChangeThinking={(value) => void changeThinking(value)}
                  onRefreshModels={refreshModels}
                />
                {streaming ? (
                  <button
                    className="composer-send-button is-stop"
                    type="button"
                    onClick={() => void cancelTurn()}
                    disabled={!activeTurnId}
                    title={translate(locale, 'chat.stop')}
                    aria-label={translate(locale, 'chat.stop')}
                  >
                    <span className="stop-mark" />
                  </button>
                ) : (
                  <button
                    className="composer-send-button"
                    type="button"
                    onClick={() => void submit()}
                    disabled={!selectedAgentCanSend || (!prompt.trim() && attachments.length === 0)}
                    title={selectedAgentUnavailableMessage || translate(locale, 'chat.send')}
                    aria-label={selectedAgentUnavailableMessage || translate(locale, 'chat.send')}
                  >
                    <Icon name="arrow-up" size={18} />
                  </button>
                )}
              </div>
            </div>
          </div>
          {hasComposerContext && <div className="composer-context">
            {selectedAgent && <span><Icon name="agents" size={12} />{selectedAgent.name}</span>}
            {workspaceLabel && <span><Icon name="folder" size={12} />{workspaceLabel}</span>}
            <span className="composer-context-spacer" />
            {modelsError && (
              <button className="text-button composer-model-retry" type="button" onClick={refreshModels}>
                重试模型
              </button>
            )}
            {permissionError && <span className="composer-context-error" title={permissionError}>权限更新失败</span>}
            {modelError && <span className="composer-context-error" title={modelError}>模型保存失败</span>}
            {thinkingError && <span className="composer-context-error" title={thinkingError}>推理强度保存失败</span>}
            {attachmentError && <span className="composer-context-error" title={attachmentError}>附件添加失败</span>}
          </div>}
        </div>

        {terminalMounted && selectedAgentWorkdir && (
          <section
            className={`chat-terminal-drawer${terminalOpen ? '' : ' is-hidden'}`}
            style={{ height: effectiveTerminalHeight }}
            aria-label="终端抽屉"
            aria-hidden={!terminalOpen}
          >
            <div
              className="chat-terminal-grip"
              role="separator"
              tabIndex={0}
              aria-orientation="horizontal"
              aria-label="调整终端高度"
              aria-valuemin={MIN_CHAT_TERMINAL_HEIGHT}
              aria-valuemax={Math.max(200, viewportHeight - 220)}
              aria-valuenow={effectiveTerminalHeight}
              onPointerDown={startTerminalResize}
              onKeyDown={resizeTerminalWithKeyboard}
            />
            <Suspense fallback={<div className="chat-work-empty">正在加载终端…</div>}>
              <TerminalPane
                cwd={selectedAgentWorkdir}
                active={terminalOpen}
                onClose={() => setTerminalVisibility(false)}
              />
            </Suspense>
          </section>
        )}
      </div>

      {!workspaceMode && (
        <aside className="chat-side panel">
          <div
            className="chat-side-resize"
            role="separator"
            tabIndex={0}
            aria-orientation="vertical"
            aria-label="调整侧边栏宽度"
            title="拖动调整宽度，双击收起"
            onPointerDown={startSidePanelResize}
            onKeyDown={resizeSidePanelWithKeyboard}
            onDoubleClick={() => updateSidePanelOpen(false)}
          />
          <div className="chat-side-tabs" role="tablist" aria-label="侧边栏">
            <button
              className={sideTab === 'sessions' ? 'active' : ''}
              type="button"
              role="tab"
              aria-selected={sideTab === 'sessions'}
              onClick={() => setSideTab('sessions')}
            >
              会话
            </button>
            <button
              className={sideTab === 'files' ? 'active' : ''}
              type="button"
              role="tab"
              aria-selected={sideTab === 'files'}
              onClick={() => openSidePanelTab('files')}
            >
              文件
            </button>
            <button
              className={sideTab === 'changes' ? 'active' : ''}
              type="button"
              role="tab"
              aria-selected={sideTab === 'changes'}
              onClick={() => openSidePanelTab('changes')}
            >
              变更
            </button>
            <button
              className="chat-side-collapse"
              type="button"
              onClick={() => updateSidePanelOpen(false)}
              aria-label="收起侧边栏"
              title="收起侧边栏"
            >
              <Icon name="chevron-right" size={14} />
            </button>
          </div>
          {sideTab === 'sessions' ? (
            <>
              <div className="panel-heading">
                <div>
                  <h3>{translate(locale, 'chat.recentSessions')}</h3>
                  <p>{hubSessions.length + nativeSessions.length} 个会话</p>
                </div>
              </div>
              {selectedAgent ? (
                <div className="session-list">
                  <button
                    className={`new-session-button${!activeSessionId ? ' active' : ''}`}
                    type="button"
                    onClick={newSession}
                  >
                    <Icon name="plus" size={15} /><span>新建会话</span>
                  </button>
                  {nativeSessionsLoading && (
                    <div className="session-loading" role="status" aria-live="polite">
                      <span className="processing-spinner" />
                      <span>正在加载本地会话…</span>
                    </div>
                  )}
                  {hubSessions.map((session) => {
                    const processing = streaming && activeSessionId === session.id
                    return (
                    <div key={session.id} className="session-row">
                      <button
                        className={`session-open${activeSessionId === session.id ? ' active' : ''}${processing ? ' processing' : ''}`}
                        type="button"
                        onClick={() => void openSession(session.id)}
                      >
                        <span className={`session-state ${session.status}`} />
                        <span className="session-copy">
                          <strong>{session.title || '未命名会话'}</strong>
                          <small>{session.readOnly ? '项目会话 · ' : ''}{processing ? '处理中 · ' : ''}{session.turns} 轮 · {sessionStatusLabel(session.status)}</small>
                        </span>
                      </button>
                      {!session.readOnly && (
                        <button
                          className="session-delete-button"
                          type="button"
                          onClick={() => setDeleteTarget({ kind: 'hub', session })}
                          disabled={processing}
                          title={processing ? '请先停止当前回复' : '删除会话'}
                          aria-label={`删除会话 ${session.title || '未命名会话'}`}
                        >
                          <Icon name="trash" size={14} />
                        </button>
                      )}
                    </div>
                    )
                  })}
                  {nativeSessions.map((session) => {
                    const processing = streaming && activeNativeSessionId === session.id
                    return (
                    <div key={`native-${session.id}`} className="session-row">
                      <button
                        className={`session-open${activeNativeSessionId === session.id ? ' active' : ''}${processing ? ' processing' : ''}`}
                        type="button"
                        onClick={() => void openNativeSession(session)}
                      >
                        <span className="session-state active" />
                        <span className="session-copy">
                          <strong>{session.title || session.id}</strong>
                          <small>{processing ? '处理中 · ' : ''}Agent 本地对话</small>
                        </span>
                      </button>
                      {session.deletable !== false && (
                        <button
                          className="session-delete-button"
                          type="button"
                          onClick={() => setDeleteTarget({ kind: 'native', session })}
                          disabled={processing}
                          title={processing ? '请先停止当前回复' : '删除本地会话'}
                          aria-label={`删除会话 ${session.title || session.id}`}
                        >
                          <Icon name="trash" size={14} />
                        </button>
                      )}
                    </div>
                    )
                  })}
                  {!nativeSessionsLoading && hubSessions.length === 0 && nativeSessions.length === 0 && (
                    <p className="muted">发送第一条消息后会创建会话。</p>
                  )}
                </div>
              ) : (
                <p className="muted">{translate(locale, 'chat.selectAgentForSessions')}</p>
              )}
            </>
          ) : (
            <Suspense fallback={<div className="chat-work-empty">正在加载文件与变更…</div>}>
              <ChatWorkPanel
                workdir={selectedAgentWorkdir}
                tab={sideTab}
                openFileRequest={openFileRequest}
                onClosePanel={() => updateSidePanelOpen(false)}
              />
            </Suspense>
          )}
        </aside>
      )}
    </div>
    {deleteTarget && (
      <ConfirmDialog
        title={deleteTarget.kind === 'native' ? '删除本地会话' : '删除会话'}
        message={`确定删除${deleteTarget.kind === 'native' ? '本地会话' : ''}“${deleteTarget.session.title || '未命名会话'}”吗？`}
        detail={deleteTarget.kind === 'native'
          ? '该 Agent 的本地会话文件将被永久删除，无法恢复。'
          : '会话内容和执行记录将被永久删除，无法恢复。'}
        confirmLabel="删除会话"
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => deleteTarget.kind === 'native'
          ? deleteNativeSession(deleteTarget.session)
          : deleteSession(deleteTarget.session.id)}
      />
    )}
    </>
  )
}


function sessionStatusLabel(status: string): string {
  return status === 'active' ? '活跃' : status === 'closed' ? '已关闭' : status
}

function messageStatusLabel(status: string): string {
  switch (status) {
    case 'streaming': return '生成中'
    case 'error': return '失败'
    case 'canceled': return '已取消'
    case 'timeout': return '超时'
    case 'done': return '已完成'
    default: return status
  }
}

function containsImageMarkdown(value: string): boolean {
  return /!\[[^\]]*\]\([^)]+\)|<img\b/i.test(value)
}

function changeStatusCode(file: GitDiffFile): string {
  if (file.conflicted) return 'U'
  if (file.untracked) return '?'
  return file.status.replace(/\s/g, '') || 'M'
}

function changeStatusGlyph(file: GitDiffFile): string {
  if (file.conflicted) return '!'
  if (file.untracked) return '?'
  return file.status.replace(/\s/g, '') || 'M'
}
