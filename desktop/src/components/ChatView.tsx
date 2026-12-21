import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { Markdown } from './Markdown'
import { ActivityDetails } from './ActivityDetails'
import { ApprovalDialog } from './ApprovalDialog'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon, type IconName } from './Icon'
import { TurnChangeCard } from './TurnChangeCard'
import { useAgentModels, withCurrentModel } from '../lib/agentModels'
import { withCurrentThinking } from '../lib/thinkingModes'
import { formatDuration, toolSummary } from '../lib/chatTiming'
import { agentMatchesWorkdir } from '../lib/workspace'
import { localFileUrl, pickAttachments } from '../lib/tauri'
import { loadQuickPrompts, saveQuickPrompts } from '../lib/quickPrompts'
import type { ApprovalPolicy, ChatAttachment, GitDiffFile, LocalSessionInfo, Session, TurnChange } from '../types'

interface PermissionOption {
  value: ApprovalPolicy
  label: string
  icon: IconName
}

type ComposerMenu = 'permission' | 'model' | 'thinking'
type SessionDeleteTarget =
  | { kind: 'hub'; session: Session }
  | { kind: 'native'; session: LocalSessionInfo }

const PERMISSION_OPTIONS: PermissionOption[] = [
  { value: 'ask', label: '请求批准', icon: 'shield' },
  { value: 'ai', label: '替我批准', icon: 'check' },
  { value: 'never', label: '完全访问', icon: 'play' },
]

interface ChatViewProps {
  onQuickStart: () => void
  workspaceMode?: boolean
  workdir?: string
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
    agents,
    selectedAgentId,
    sessions,
    nativeSessions,
    activeSessionId,
    messages,
    streaming,
    activeTurnId,
    selectAgent,
    newSession,
    openSession,
    openNativeSession,
    deleteSession,
    deleteNativeSession,
    sendMessage,
    cancelTurn,
    decideApproval,
    updateAgent,
    updateAgentModel,
    updateAgentThinking,
  } = useAppStore()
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
  const composerActionsRef = useRef<HTMLDivElement>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const followOutputRef = useRef(true)
  const availableAgents = useMemo(
    () => workspaceMode && workdir
      ? agents.filter((agent) => agentMatchesWorkdir(agent, workdir))
      : agents,
    [agents, workspaceMode, workdir],
  )
  const selectedAgent = availableAgents.find((agent) => agent.id === selectedAgentId)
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
    : Boolean(selectedHubSession)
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
  const currentModelLabel = modelChoices.find((model) => model.value === currentModel)?.label
    || currentModel
    || (modelsLoading ? '读取模型…' : '默认模型')
  const currentThinkingLabel = thinkingChoices.find((option) => option.value === currentThinking)?.label || '默认'
  const modelMenuDisabled = !selectedAgent || streaming || modelUpdating || modelsLoading
  const thinkingMenuDisabled = !selectedAgent || streaming || thinkingUpdating

  // Keep the transcript pinned to the latest output without replaying a smooth
  // scroll animation on every streaming token or tool-output update.
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (!el || !followOutputRef.current) return
    el.scrollTop = el.scrollHeight
  }, [messages, streaming])

  useLayoutEffect(() => {
    followOutputRef.current = true
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [activeSessionId])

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
    if (!workspaceMode || !workdir || availableAgents.length === 0) return
    if (selectedAgentId && availableAgents.some((agent) => agent.id === selectedAgentId)) return
    void selectAgent(availableAgents[0].id, { keepPage: true })
  }, [availableAgents, selectedAgentId, selectAgent, workdir, workspaceMode])

  const handleMessageScroll = () => {
    const el = scrollRef.current
    if (!el) return
    followOutputRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
  }

  const addAttachments = async () => {
    if (!selectedAgent || streaming) return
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
    if ((!prompt.trim() && attachments.length === 0) || streaming) return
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
    setOpenMenu(null)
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
    setOpenMenu(null)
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
    else if (selectedHubSession) setDeleteTarget({ kind: 'hub', session: selectedHubSession })
  }

  if (agents.length === 0) {
    return (
      <div className="empty-state">
        <div className="empty-orb">AR</div>
        <h2>还没有可用的 Agent</h2>
        <p>快捷启动一个本机 Agent，桌面端会自动完成注册、Runner reconcile，并打开对话。</p>
        <button className="primary-button" onClick={onQuickStart}><Icon name="plus" size={16} />快捷启动本地 Agent</button>
      </div>
    )
  }

  if (workspaceMode && availableAgents.length === 0) {
    return (
      <div className="empty-state workspace-agent-empty">
        <span className="empty-agent-icon"><Icon name="agents" size={26} /></span>
        <h2>当前工作区还没有 Agent</h2>
        <p>工作区只显示工作目录为 <code>{workdir}</code> 的 Agent。请为这个 Worktree 启动一个 Agent。</p>
        <button className="primary-button" onClick={onQuickStart}><Icon name="plus" size={16} />为当前工作区启动 Agent</button>
      </div>
    )
  }

  return (
    <>
    <div className={workspaceMode ? 'workspace-chat-layout' : 'chat-layout'}>
      <div className={`chat-main panel${workspaceMode ? ' workspace-chat-main' : ''}`}>
        {workspaceMode ? (
          <div className="workspace-chat-toolbar">
            <div className="workspace-chat-agent">
              <span className={`chat-agent-mark ${selectedAgent?.type || 'none'}`}>
                <Icon name="agents" size={17} />
              </span>
              <label className="chat-agent-picker workspace-agent-picker">
                <span className="chat-toolbar-kicker">当前 Agent</span>
                <select
                  className="chat-agent-select"
                  aria-label="切换 Agent"
                  value={selectedAgentId ?? ''}
                  onChange={(event) => {
                    if (event.target.value) void selectAgent(event.target.value, { keepPage: true })
                  }}
                >
                  <option value="">选择 Agent</option>
                  {availableAgents.map((agent) => (
                    <option key={agent.id} value={agent.id}>
                      {agent.owner ? `${agent.owner}/` : ''}{agent.name}
                    </option>
                  ))}
                </select>
              </label>
              {selectedAgent && (
                <span className={`agent-status ${selectedAgent.status}`}>
                  <span className={`status-dot ${selectedAgent.status === 'online' ? 'online' : selectedAgent.status === 'disabled' ? 'disabled' : ''}`} />
                  {agentStatusLabel(selectedAgent.status)}
                </span>
              )}
            </div>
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
            </div>
          </div>
        ) : (
        <div className="chat-toolbar">
          <div className="chat-agent-summary">
            <span className={`chat-agent-mark ${selectedAgent?.type || 'none'}`}>
              <Icon name="agents" size={17} />
            </span>
            <label className="chat-agent-picker">
              <span className="chat-toolbar-kicker">当前 Agent</span>
              <select
                className="chat-agent-select"
                aria-label="切换 Agent"
                value={selectedAgentId ?? ''}
                onChange={(event) => {
                  if (event.target.value) void selectAgent(event.target.value)
                }}
              >
                <option value="">选择 Agent</option>
                {availableAgents.map((agent) => (
                  <option key={agent.id} value={agent.id}>
                    {agent.owner ? `${agent.owner}/` : ''}{agent.name}
                  </option>
                ))}
              </select>
            </label>
            {selectedAgent && (
              <span className={`agent-status ${selectedAgent.status}`}>
                <span className={`status-dot ${selectedAgent.status === 'online' ? 'online' : selectedAgent.status === 'disabled' ? 'disabled' : ''}`} />
                {agentStatusLabel(selectedAgent.status)}
              </span>
            )}
          </div>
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
                  <optgroup label="Agent Registry 会话">
                    {hubSessions.map((session) => (
                      <option key={session.id} value={session.id}>
                        {session.title || session.id} · {session.turns} 轮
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
              <Icon name="plus" size={14} />新会话
            </button>
            <button
              className="secondary-button chat-delete-session"
              type="button"
              onClick={deleteSelectedSession}
              disabled={!selectedSessionDeletable || streaming}
              title="删除当前会话"
              aria-label="删除当前会话"
            >
              <Icon name="trash" size={14} />
            </button>
          </div>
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
          {!selectedAgent && (
            <div className="chat-empty">
              <strong>选择一个 Agent 开始对话</strong>
              <span>也可从左侧 Agent 列表直接进入。</span>
            </div>
          )}
          {selectedAgent && messages.length === 0 && (
            <div className="chat-empty">
              <span className="empty-agent-icon"><Icon name="chat" size={26} /></span>
              <strong>开始对话</strong>
              <span>输入内容，或选择一个快捷开始：</span>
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
                    <button key={`${suggestion}-${index}`} type="button" onClick={() => setPrompt(suggestion)}>
                      {suggestion}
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
                        <div className="thinking-content">{message.thinking}</div>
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
                        <div className="tool-group-body">
                          {message.toolCalls.map((tool, index) => {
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
                                        ? <div className="tool-operation-markdown"><Markdown content={tool.output} baseDir={selectedAgentWorkdir} /></div>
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
                        </div>
                      </ActivityDetails>
                    )}
                    <Markdown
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
                  <Markdown content={message.content} baseDir={selectedAgentWorkdir} />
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
              value={prompt}
              onChange={(event) => setPrompt(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && !event.shiftKey) {
                  event.preventDefault()
                  void submit()
                }
              }}
              placeholder={selectedAgent ? `有问题，尽管问 ${selectedAgent.name}…` : '请先选择 Agent'}
              title="Enter 发送，Shift+Enter 换行"
              disabled={!selectedAgent || streaming}
              rows={2}
            />
            <div className="composer-actions" ref={composerActionsRef}>
              <div className="composer-left">
                <button
                  className="composer-tool-button composer-attach-button"
                  type="button"
                  onClick={() => void addAttachments()}
                  disabled={!selectedAgent || streaming}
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
                <div
                  className="composer-select composer-model-select"
                  title={modelError || modelsError || '选择当前 Agent 使用的模型'}
                >
                  <button
                    className={`composer-select-button${openMenu === 'model' ? ' active' : ''}`}
                    type="button"
                    onClick={() => setOpenMenu((current) => current === 'model' ? null : 'model')}
                    disabled={modelMenuDisabled}
                    aria-haspopup="listbox"
                    aria-expanded={openMenu === 'model'}
                    aria-label="选择模型"
                  >
                    <Icon name="sun" size={15} />
                    <span className="composer-select-kicker">模型</span>
                    <span className="composer-select-value">{currentModelLabel}</span>
                    <Icon name="chevron-down" size={13} />
                  </button>
                  {openMenu === 'model' && (
                    <div className="composer-select-menu" role="listbox" aria-label="模型列表">
                      {modelsLoading ? (
                        <div className="composer-select-empty">读取模型…</div>
                      ) : (
                        <>
                          <button
                            className={!currentModel ? 'active' : ''}
                            type="button"
                            role="option"
                            aria-selected={!currentModel}
                            onClick={() => void changeModel('')}
                          >
                            <span>默认模型</span>
                            {!currentModel && <Icon name="check" size={14} />}
                          </button>
                          {modelChoices.map((model) => (
                            <button
                              key={model.value}
                              className={currentModel === model.value ? 'active' : ''}
                              type="button"
                              role="option"
                              aria-selected={currentModel === model.value}
                              title={model.value}
                              onClick={() => void changeModel(model.value)}
                            >
                              <span>{model.label || model.value}</span>
                              {currentModel === model.value && <Icon name="check" size={14} />}
                            </button>
                          ))}
                        </>
                      )}
                    </div>
                  )}
                </div>
                {thinkingChoices.length > 0 && (
                  <div
                    className="composer-select composer-thinking-select"
                    title={thinkingError || `当前思考模式：${currentThinkingLabel}`}
                  >
                    <button
                      className={`composer-select-button${openMenu === 'thinking' ? ' active' : ''}`}
                      type="button"
                      onClick={() => setOpenMenu((current) => current === 'thinking' ? null : 'thinking')}
                      disabled={thinkingMenuDisabled}
                      aria-haspopup="listbox"
                      aria-expanded={openMenu === 'thinking'}
                      aria-label="选择思考模式"
                    >
                      <span className="composer-select-kicker">思考</span>
                      <span className="composer-select-value">{currentThinkingLabel}</span>
                      <Icon name="chevron-down" size={13} />
                    </button>
                    {openMenu === 'thinking' && (
                      <div className="composer-select-menu" role="listbox" aria-label="思考模式列表">
                        {thinkingChoices.map((option) => (
                          <button
                            key={option.value}
                            className={currentThinking === option.value ? 'active' : ''}
                            type="button"
                            role="option"
                            aria-selected={currentThinking === option.value}
                            onClick={() => void changeThinking(option.value)}
                          >
                            <span>{option.label}</span>
                            {currentThinking === option.value && <Icon name="check" size={14} />}
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
                {streaming ? (
                  <button
                    className="composer-send-button is-stop"
                    type="button"
                    onClick={() => void cancelTurn()}
                    disabled={!activeTurnId}
                    title="停止"
                    aria-label="停止"
                  >
                    <span className="stop-mark" />
                  </button>
                ) : (
                  <button
                    className="composer-send-button"
                    type="button"
                    onClick={() => void submit()}
                    disabled={!selectedAgent || (!prompt.trim() && attachments.length === 0)}
                    title="发送"
                    aria-label="发送"
                  >
                    <Icon name="arrow-up" size={18} />
                  </button>
                )}
              </div>
            </div>
          </div>
          <div className="composer-context">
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
            {thinkingError && <span className="composer-context-error" title={thinkingError}>思考模式保存失败</span>}
            {attachmentError && <span className="composer-context-error" title={attachmentError}>附件添加失败</span>}
          </div>
        </div>
      </div>

      {!workspaceMode && (
        <aside className="chat-side panel">
          <div className="panel-heading">
            <div>
              <h3>最近会话</h3>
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
                      <small>{processing ? '处理中 · ' : ''}{session.turns} 轮 · {sessionStatusLabel(session.status)}</small>
                    </span>
                  </button>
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
              {hubSessions.length === 0 && nativeSessions.length === 0 && (
                <p className="muted">发送第一条消息后会创建会话。</p>
              )}
            </div>
          ) : (
            <p className="muted">选择 Agent 后显示会话记录。</p>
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


function agentStatusLabel(status: string): string {
  if (status === 'online') return '在线'
  if (status === 'disabled') return '已停用'
  return '离线'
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
