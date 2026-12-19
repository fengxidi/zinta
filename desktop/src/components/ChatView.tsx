import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { Markdown } from './Markdown'
import { ActivityDetails } from './ActivityDetails'
import { ApprovalDialog } from './ApprovalDialog'
import { Icon } from './Icon'
import { TurnChangeCard } from './TurnChangeCard'
import { useAgentModels, withCurrentModel } from '../lib/agentModels'
import { formatDuration, toolSummary } from '../lib/chatTiming'
import { agentMatchesWorkdir } from '../lib/workspace'
import type { GitDiffFile, TurnChange } from '../types'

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
    sendMessage,
    cancelTurn,
    decideApproval,
    updateAgentModel,
    setPage,
  } = useAppStore()
  const [prompt, setPrompt] = useState('')
  const [modelUpdating, setModelUpdating] = useState(false)
  const [modelError, setModelError] = useState('')
  const scrollRef = useRef<HTMLDivElement>(null)
  const followOutputRef = useRef(true)
  const availableAgents = useMemo(
    () => workspaceMode && workdir
      ? agents.filter((agent) => agentMatchesWorkdir(agent, workdir))
      : agents,
    [agents, workspaceMode, workdir],
  )
  const selectedAgent = availableAgents.find((agent) => agent.id === selectedAgentId)
  const suggestions = ['梳理当前项目结构', '检查最近的改动', '运行测试并修复失败']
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
    if (!workspaceMode || !workdir || availableAgents.length === 0) return
    if (selectedAgentId && availableAgents.some((agent) => agent.id === selectedAgentId)) return
    void selectAgent(availableAgents[0].id, { keepPage: true })
  }, [availableAgents, selectedAgentId, selectAgent, workdir, workspaceMode])

  const handleMessageScroll = () => {
    const el = scrollRef.current
    if (!el) return
    followOutputRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48
  }

  const submit = async () => {
    if (!prompt.trim() || streaming) return
    const current = prompt
    followOutputRef.current = true
    setPrompt('')
    try {
      await onBeforeSend?.()
    } catch {
      // A failed baseline refresh should not prevent sending the message.
    }
    try {
      await sendMessage(current)
    } finally {
      try {
        await onAfterSend?.()
      } catch {
        // The turn result is already rendered; refresh failures are non-fatal.
      }
    }
  }

  const changeModel = async (value: string) => {
    if (!selectedAgent || streaming || modelUpdating) return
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
              <div className="chat-agent-copy">
                <span className="chat-toolbar-kicker">当前 Agent</span>
                <strong>{selectedAgent ? `${selectedAgent.owner ? `${selectedAgent.owner}/` : ''}${selectedAgent.name}` : '选择一个 Agent'}</strong>
                <small>{selectedAgent ? selectedAgent.type : '从右侧选择器切换对话对象'}</small>
              </div>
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
              <label className="workspace-chat-select">
                <span>当前工作区 Agent</span>
                <select
                  aria-label="切换 Agent"
                  value={selectedAgent?.id ?? ''}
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
              <label className="workspace-chat-select">
                <span>会话</span>
                <select
                  aria-label="切换会话"
                  value={activeSessionId ?? ''}
                  onChange={(event) => selectSessionValue(event.target.value)}
                  disabled={!selectedAgentId}
                >
                  <option value="">新会话</option>
                  {sessions.length > 0 && (
                    <optgroup label="Agent Registry 会话">
                      {sessions.map((session) => (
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
              <button className="icon-button workspace-chat-new" type="button" onClick={newSession} disabled={!selectedAgentId} title="新建会话" aria-label="新建会话">
                <Icon name="plus" size={14} />
              </button>
            </div>
          </div>
        ) : (
        <div className="chat-toolbar">
          <div className="chat-agent-summary">
            <span className={`chat-agent-mark ${selectedAgent?.type || 'none'}`}>
              <Icon name="agents" size={18} />
            </span>
            <div className="chat-agent-copy">
              <span className="chat-toolbar-kicker">当前 Agent</span>
              <strong>{selectedAgent ? `${selectedAgent.owner ? `${selectedAgent.owner}/` : ''}${selectedAgent.name}` : '选择一个 Agent'}</strong>
              <small>{selectedAgent ? `${selectedAgent.type} · ${selectedAgent.description || '尚未填写描述'}` : '从右侧选择器切换当前对话对象'}</small>
            </div>
            {selectedAgent && (
              <span className={`agent-status ${selectedAgent.status}`}>
                <span className={`status-dot ${selectedAgent.status === 'online' ? 'online' : selectedAgent.status === 'disabled' ? 'disabled' : ''}`} />
                {agentStatusLabel(selectedAgent.status)}
              </span>
            )}
          </div>
          <div className="chat-toolbar-controls">
            <label className="field-inline">
              <span>切换 Agent</span>
              <select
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
            <label className="field-inline">
              <span>当前会话</span>
              <select
                aria-label="切换会话"
                value={activeSessionId ?? ''}
                onChange={(event) => selectSessionValue(event.target.value)}
                disabled={!selectedAgentId}
              >
                <option value="">新会话</option>
                {sessions.length > 0 && (
                  <optgroup label="Agent Registry 会话">
                    {sessions.map((session) => (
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
            <button className="secondary-button chat-new-session" onClick={newSession} disabled={!selectedAgentId}>
              <Icon name="plus" size={14} />新会话
            </button>
            <button className="secondary-button chat-compare-button" onClick={() => setPage('compare')} title="用同一提示并行运行多个 Agent">
              <Icon name="compare" size={14} />并行对比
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
              <strong>开始与 {selectedAgent.name} 对话</strong>
              <span>输入内容后，回复会实时显示并自动保存。也可以从下面的建议开始：</span>
              <div className="prompt-suggestions">
                {suggestions.map((suggestion) => (
                  <button key={suggestion} type="button" onClick={() => setPrompt(suggestion)}>
                    {suggestion}
                  </button>
                ))}
              </div>
              {nativeSessions.length > 0 && (
                <button
                  className="secondary-button"
                  type="button"
                  onClick={() => void openNativeSession(nativeSessions[0])}
                >
                  加载最近本地对话 · {nativeSessions[0].title || nativeSessions[0].id}
                </button>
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
                                      <pre>{tool.output}</pre>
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
                  <div className="plain-message">{message.content}</div>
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
          <textarea
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                void submit()
              }
            }}
            placeholder={selectedAgent ? `向 ${selectedAgent.name} 发送消息…` : '请先选择 Agent'}
            disabled={!selectedAgent || streaming}
            rows={3}
          />
          <div className="composer-actions">
            <label
              className="composer-model-select"
              title={modelError || modelsError || '选择当前 Agent 使用的模型'}
            >
              <span>模型</span>
              <select
                aria-label="选择模型"
                value={currentModel}
                onChange={(event) => void changeModel(event.target.value)}
                disabled={!selectedAgent || streaming || modelUpdating || modelsLoading}
              >
                {!currentModel && (
                  <option value="">{modelsLoading ? '读取模型…' : '默认模型'}</option>
                )}
                {modelChoices.map((model) => (
                  <option key={model.value} value={model.value}>
                    {model.label || model.value}
                  </option>
                ))}
              </select>
            </label>
            {modelsError && (
              <button className="text-button composer-model-retry" type="button" onClick={refreshModels}>
                重试
              </button>
            )}
            {modelError && <span className="composer-model-error" title={modelError} role="status">模型保存失败</span>}
            <span className="composer-spacer" />
            <span className="composer-hint">Enter 发送 · Shift+Enter 换行</span>
            {streaming && (
              <button className="danger-button" onClick={() => cancelTurn()} disabled={!activeTurnId}>
                <span className="stop-mark" />停止
              </button>
            )}
            <button className="primary-button" onClick={() => void submit()} disabled={!selectedAgent || !prompt.trim() || streaming}>
              {streaming ? '生成中…' : <><Icon name="send" size={15} />发送</>}
            </button>
          </div>
        </div>
      </div>

      {!workspaceMode && (
      <aside className="chat-side panel">
        <div className="panel-heading">
          <div>
            <h3>最近会话</h3>
            <p>{sessions.length + nativeSessions.length} 个会话</p>
          </div>
          <button className="text-button" onClick={() => setPage('agents')}>管理 Agents</button>
        </div>
        {selectedAgent ? (
          <div className="session-list">
            <button className={`new-session-button${!activeSessionId ? ' active' : ''}`} onClick={newSession}>
              <Icon name="plus" size={15} /><span>新建会话</span>
            </button>
            {sessions.map((session) => (
              <button
                key={session.id}
                className={activeSessionId === session.id ? 'active' : ''}
                onClick={() => openSession(session.id)}
              >
                <span className={`session-state ${session.status}`} />
                <span className="session-copy">
                  <strong>{session.title || '未命名会话'}</strong>
                  <small>{session.turns} 轮 · {sessionStatusLabel(session.status)}</small>
                </span>
              </button>
            ))}
            {nativeSessions.map((session) => (
              <button
                key={`native-${session.id}`}
                onClick={() => void openNativeSession(session)}
              >
                <span className="session-state active" />
                <span className="session-copy">
                  <strong>{session.title || session.id}</strong>
                  <small>Agent 本地对话</small>
                </span>
              </button>
            ))}
            {sessions.length === 0 && nativeSessions.length === 0 && <p className="muted">发送第一条消息后会创建会话。</p>}
          </div>
        ) : (
          <p className="muted">选择 Agent 后显示会话记录。</p>
        )}
      </aside>
      )}
    </div>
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
