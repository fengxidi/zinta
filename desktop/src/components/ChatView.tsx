import { useEffect, useRef, useState } from 'react'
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
  const selectedAgent = agents.find((agent) => agent.id === selectedAgentId)
  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: 'smooth' })
  }, [messages, streaming])

  const submit = async () => {
    if (!prompt.trim() || streaming) return
    const current = prompt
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
          <div className="field-inline">
            <label>Agent</label>
            <select
              value={selectedAgentId ?? ''}
              onChange={(event) => {
                if (event.target.value) selectAgent(event.target.value)
              }}
            >
              <option value="">选择 Agent</option>
              {agents.map((agent) => (
                <option key={agent.id} value={agent.id}>
                  {agent.owner ? `${agent.owner}/` : ''}{agent.name} · {agent.status}
                </option>
              ))}
            </select>
          </div>
          <div className="field-inline">
            <label>会话</label>
            <select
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
                  {session.title || session.id} · {session.turns} turns
                </option>
              ))}
            </select>
          </div>
          <button className="secondary-button" onClick={newSession} disabled={!selectedAgentId}><Icon name="plus" size={14} />新会话</button>
          {selectedAgent && (
            <span className={`agent-status ${selectedAgent.status}`}>{selectedAgent.status}</span>
          )}
        </div>

        <div className="message-list" ref={scrollRef}>
          {!selectedAgent && (
            <div className="chat-empty">
              <strong>选择一个 Agent 开始对话</strong>
              <span>也可从左侧 Agent 列表直接进入。</span>
            </div>
          )}
          {selectedAgent && messages.length === 0 && (
            <div className="chat-empty">
              <span className="empty-agent-icon">◉</span>
              <strong>开始与 {selectedAgent.name} 对话</strong>
              <span>输入内容后，Turn 会流式显示并持久化。</span>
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
                      <span className={`message-status ${message.status}`}>{message.status}</span>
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
          <h3>最近会话</h3>
          <button className="text-button" onClick={() => setPage('agents')}>管理 Agents</button>
        </div>
        {selectedAgent ? (
          <div className="session-list">
            <button className={!activeSessionId ? 'active' : ''} onClick={newSession}>
              <span>＋ 新会话</span>
            </button>
            {sessions.map((session) => (
              <button
                key={session.id}
                className={activeSessionId === session.id ? 'active' : ''}
                onClick={() => openSession(session.id)}
              >
                <strong>{session.title || '未命名会话'}</strong>
                <small>{session.turns} turns · {session.status}</small>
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
