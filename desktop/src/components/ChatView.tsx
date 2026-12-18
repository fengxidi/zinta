import { useLayoutEffect, useRef, useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { Markdown } from './Markdown'
import { ApprovalDialog } from './ApprovalDialog'
import { Icon } from './Icon'

interface ChatViewProps {
  onQuickStart: () => void
}

export function ChatView({ onQuickStart }: ChatViewProps) {
  const {
    agents,
    selectedAgentId,
    sessions,
    activeSessionId,
    messages,
    streaming,
    activeTurnId,
    selectAgent,
    newSession,
    openSession,
    sendMessage,
    cancelTurn,
    decideApproval,
    setPage,
  } = useAppStore()
  const [prompt, setPrompt] = useState('')
  const scrollRef = useRef<HTMLDivElement>(null)
  const followOutputRef = useRef(true)
  const selectedAgent = agents.find((agent) => agent.id === selectedAgentId)
  const suggestions = ['梳理当前项目结构', '检查最近的改动', '运行测试并修复失败']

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
    await sendMessage(current)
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

  return (
    <>
    <div className="chat-layout">
      <div className="chat-main panel">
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
                  if (event.target.value) selectAgent(event.target.value)
                }}
              >
                <option value="">选择 Agent</option>
                {agents.map((agent) => (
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
                onChange={(event) => {
                  if (event.target.value) openSession(event.target.value)
                  else newSession()
                }}
                disabled={!selectedAgentId}
              >
                <option value="">新会话</option>
                {sessions.map((session) => (
                  <option key={session.id} value={session.id}>
                    {session.title || session.id} · {session.turns} 轮
                  </option>
                ))}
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

        <div className="message-list" ref={scrollRef} onScroll={handleMessageScroll}>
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
              <span>输入内容后，Turn 会流式显示并持久化。也可以从下面的建议开始：</span>
              <div className="prompt-suggestions">
                {suggestions.map((suggestion) => (
                  <button key={suggestion} type="button" onClick={() => setPrompt(suggestion)}>
                    {suggestion}
                  </button>
                ))}
              </div>
            </div>
          )}
          {messages.map((message) => {
            const pendingApproval = message.status === 'streaming'
              ? message.approvals?.find((approval) => approval.status === 'pending' || approval.status === 'submitting')
              : undefined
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
                  </div>
                )}
                {message.role === 'assistant' ? (
                  <>
                    {message.thinking && (
                      <details
                        key={`thinking-${message.status === 'streaming' ? 'live' : 'done'}`}
                        className="thinking-block"
                        open={message.status === 'streaming' ? true : undefined}
                      >
                        <summary>
                          <span className="thinking-icon">◇</span>
                          <span>{message.status === 'streaming' ? '正在思考…' : '思考过程'}</span>
                          <span className="collapse-toggle" />
                        </summary>
                        <div className="thinking-content">{message.thinking}</div>
                      </details>
                    )}
                    {message.toolCalls && message.toolCalls.length > 0 && (
                      <details
                        key={`tools-${message.status === 'streaming' ? 'live' : 'done'}`}
                        className="tool-group"
                        open={message.status === 'streaming' ? true : undefined}
                      >
                        <summary>
                          <span className="tool-group-icon">⌘</span>
                          <span className="tool-group-label">
                            {message.toolCalls.some((tool) => tool.status === 'running' || !tool.status)
                              ? `正在执行 ${message.toolCalls.filter((tool) => tool.status === 'running' || !tool.status).length} 个工具操作`
                              : '工具操作'}
                          </span>
                          <span className="tool-group-count">{message.toolCalls.length} 项</span>
                          <span className="collapse-toggle" />
                        </summary>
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
                            return (
                              <section key={tool.id} className={`tool-operation ${status}`}>
                                <header className="tool-operation-head">
                                  <span className="tool-operation-index">{index + 1}</span>
                                  <code>{tool.name}</code>
                                  <span className={`tool-operation-status ${status}`}>{statusLabel}</span>
                                </header>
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
                              </section>
                            )
                          })}
                        </div>
                      </details>
                    )}
                    <Markdown
                      content={message.content || (message.status === 'streaming' && !message.thinking && !message.toolCalls?.length ? '正在思考…' : '')}
                    />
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

      <aside className="chat-side panel">
        <div className="panel-heading">
          <div>
            <h3>最近会话</h3>
            <p>{sessions.length} 个会话</p>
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
            {sessions.length === 0 && <p className="muted">发送第一条消息后会创建会话。</p>}
          </div>
        ) : (
          <p className="muted">选择 Agent 后显示会话记录。</p>
        )}
      </aside>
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
