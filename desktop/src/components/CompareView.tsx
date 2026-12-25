import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import type { Agent, ApprovalDecision, ApprovalEntry, ChatEvent } from '../types'
import { compareStatusFromEnd, createCompareRun, type CompareRunState, type CompareRunStatus } from '../lib/compare'
import { applyChatEvents } from '../lib/chatEvents'
import { createEventBatcher } from '../lib/eventBatcher'
import { hubClientForCurrentState, useAppStore } from '../store/useAppStore'
import { translate } from '../lib/i18n'
import { ActivityDetails } from './ActivityDetails'
import { ApprovalDialog } from './ApprovalDialog'
import { Icon } from './Icon'
import { FeedbackState } from './FeedbackState'
import { Markdown } from './Markdown'

const COMPARE_SELECTION_KEY = 'zinta.desktop.compare.selectedAgents'

function initialCompareSelection(): string[] {
  try {
    const raw = window.localStorage.getItem(COMPARE_SELECTION_KEY)
    const parsed: unknown = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === 'string') : []
  } catch {
    return []
  }
}

interface CompareViewProps {
  onQuickStart: () => void
  onOpenSession: (agentId: string, sessionId: string) => void
  onOpenWorkspace: (path: string) => void
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

function statusLabel(status: CompareRunStatus): string {
  switch (status) {
    case 'streaming': return '运行中'
    case 'done': return '已完成'
    case 'canceled': return '已取消'
    case 'timeout': return '已超时'
    default: return '失败'
  }
}

function elapsed(startedAt: number, finishedAt: number | undefined, now: number): string {
  const end = finishedAt ?? now
  const seconds = Math.max(0, Math.floor((end - startedAt) / 1000))
  if (seconds < 60) return `${seconds}s`
  return `${Math.floor(seconds / 60)}m ${seconds % 60}s`
}

function agentWorkdir(agent: Agent): string | null {
  const workdir = agent.conn.native?.workdir
  return typeof workdir === 'string' && workdir.trim() ? workdir : null
}

export function CompareView({ onQuickStart, onOpenSession, onOpenWorkspace }: CompareViewProps) {
  const locale = useAppStore((state) => state.locale) ?? 'zh-CN'
  const agents = useAppStore((state) => state.agents)
  const onlineAgents = useMemo(() => agents.filter((agent) => agent.status === 'online'), [agents])
  const [selectedIds, setSelectedIds] = useState<string[]>(initialCompareSelection)
  const [prompt, setPrompt] = useState('')
  const [runs, setRuns] = useState<CompareRunState[]>([])
  const [error, setError] = useState<string | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const controllers = useRef(new Map<string, AbortController>())
  const initialized = useRef(false)

  useEffect(() => {
    if (initialized.current || onlineAgents.length < 2) return
    initialized.current = true
    setSelectedIds((current) => {
      const valid = current.filter((id) => onlineAgents.some((agent) => agent.id === id))
      return valid.length >= 2 ? valid : onlineAgents.slice(0, 2).map((agent) => agent.id)
    })
  }, [onlineAgents])

  useEffect(() => {
    const onlineIds = new Set(onlineAgents.map((agent) => agent.id))
    setSelectedIds((current) => current.filter((id) => onlineIds.has(id)))
  }, [onlineAgents])

  useEffect(() => {
    try {
      window.localStorage.setItem(COMPARE_SELECTION_KEY, JSON.stringify(selectedIds))
    } catch {
      // Selection persistence is optional.
    }
  }, [selectedIds])

  const running = runs.some((run) => run.status === 'streaming')
  useEffect(() => {
    if (!running) return
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [running])

  useEffect(() => () => {
    for (const controller of controllers.current.values()) controller.abort()
    controllers.current.clear()
  }, [])

  const toggleAgent = (id: string) => {
    if (running) return
    setSelectedIds((current) => current.includes(id)
      ? current.filter((item) => item !== id)
      : [...current, id])
  }

  const updateRun = (id: string, updater: (run: CompareRunState) => CompareRunState) => {
    setRuns((current) => current.map((run) => run.id === id ? updater(run) : run))
  }

  const start = async () => {
    const text = prompt.trim()
    const selectedAgents = agents.filter((agent) => selectedIds.includes(agent.id) && agent.status === 'online')
    if (!text) {
      setError('请输入要发送给多个 Agent 的提示。')
      return
    }
    if (selectedAgents.length < 2) {
      setError('至少选择两个在线 Agent 才能并行对比。')
      return
    }
    const client = hubClientForCurrentState()
    if (!client) {
      setError('当前没有已连接的 Hub。')
      return
    }
    setError(null)
    setNow(Date.now())
    const nextRuns = selectedAgents.map((agent) => createCompareRun(agent, text))
    setRuns(nextRuns)
    controllers.current.clear()

    for (const run of nextRuns) {
      const controller = new AbortController()
      controllers.current.set(run.id, controller)
      void (async () => {
        const batcher = createEventBatcher<ChatEvent>((events) => {
          updateRun(run.id, (current) => ({ ...current, message: applyChatEvents(current.message, events) }))
        }, 50)
        try {
          const result = await client.streamAgentMessage(run.agent.id, text, null, {
            onMeta: (meta) => {
              updateRun(run.id, (current) => ({
                ...current,
                sessionId: meta.sessionId || current.sessionId,
                turnId: meta.turnId || current.turnId,
                message: { ...current.message, turnId: meta.turnId || current.message.turnId },
              }))
            },
            onEvent: (event: ChatEvent) => {
              batcher.push(event)
            },
          }, controller.signal)
          batcher.flush()
          const status = compareStatusFromEnd(result.end.status)
          updateRun(run.id, (current) => ({
            ...current,
            status,
            finishedAt: Date.now(),
            sessionId: result.meta.sessionId || current.sessionId,
            turnId: result.meta.turnId || current.turnId,
            error: result.end.error,
            message: { ...current.message, status: status === 'error' ? 'error' : status, statusText: undefined },
          }))
        } catch (err) {
          batcher.flush()
          const aborted = controller.signal.aborted
            || (err instanceof DOMException && err.name === 'AbortError')
          const status: CompareRunStatus = aborted ? 'canceled' : 'error'
          const detail = aborted ? undefined : errorText(err)
          updateRun(run.id, (current) => ({
            ...current,
            status,
            finishedAt: Date.now(),
            error: detail,
            message: {
              ...current.message,
              status,
              statusText: undefined,
              content: current.message.content || (detail ? `请求失败：${detail}` : ''),
            },
          }))
        } finally {
          batcher.clear()
          controllers.current.delete(run.id)
        }
      })()
    }
  }

  const stopRun = async (run: CompareRunState) => {
    const client = hubClientForCurrentState()
    if (client && run.turnId) {
      await client.cancelTurn(run.turnId).catch(() => undefined)
    }
    controllers.current.get(run.id)?.abort()
  }

  const stopAll = async () => {
    await Promise.all(runs.filter((run) => run.status === 'streaming').map(stopRun))
  }

  const decide = async (
    run: CompareRunState,
    approval: ApprovalEntry,
    decision: ApprovalDecision,
    scope?: 'once' | 'session',
  ) => {
    const client = hubClientForCurrentState()
    if (!client || !run.turnId) return
    const updateApproval = (status: ApprovalEntry['status']) => {
      updateRun(run.id, (current) => ({
        ...current,
        message: {
          ...current.message,
          approvals: current.message.approvals?.map((item) => item.id === approval.id
            ? { ...item, status, decision, scope }
            : item),
        },
      }))
    }
    updateApproval('submitting')
    try {
      await client.decideApproval(run.turnId, approval.id, decision, scope)
      updateApproval(decision === 'accept' ? 'accepted' : decision === 'acceptForSession' ? 'acceptForSession' : decision === 'cancel' ? 'canceled' : 'declined')
    } catch (err) {
      updateApproval('pending')
      updateRun(run.id, (current) => ({ ...current, error: errorText(err) }))
    }
  }

  if (onlineAgents.length < 2) {
    return (
      <FeedbackState
        className="compare-empty"
        icon="compare"
        title={translate(locale, 'compare.needTwoAgents')}
        description={translate(locale, 'compare.needTwoAgentsDesc')}
        action={<button className="primary-button" type="button" onClick={onQuickStart}><Icon name="plus" size={16} />{translate(locale, 'topbar.quickStart')}</button>}
      />
    )
  }

  return (
    <div className="compare-view">
      <section className="compare-setup panel">
        <div className="compare-setup-head">
          <div>
            <span className="chat-toolbar-kicker">PARALLEL RUN</span>
            <h2>参与 Agent</h2>
            <p>选择至少两个在线 Agent，它们会使用各自的新会话处理同一提示。</p>
          </div>
          <span className="tag"><Icon name="compare" size={12} /> {selectedIds.length} / {onlineAgents.length} 已选</span>
        </div>
        <div className="compare-agent-picker">
          {agents.map((agent) => {
            const online = agent.status === 'online'
            const selected = selectedIds.includes(agent.id)
            return (
              <button
                key={agent.id}
                type="button"
                className={`compare-agent-option${selected ? ' active' : ''}`}
                onClick={() => toggleAgent(agent.id)}
                disabled={!online || running}
                aria-pressed={selected}
              >
                <span className={`status-dot ${online ? 'online' : agent.status === 'disabled' ? 'disabled' : ''}`} />
                <span>
                  <strong>{agent.owner ? `${agent.owner}/` : ''}{agent.name}</strong>
                  <small>{agent.type} · {online ? '在线' : '离线'}</small>
                </span>
                <span className="compare-check">{selected && <Icon name="check" size={13} />}</span>
              </button>
            )
          })}
        </div>
        <div className="compare-prompt-row">
          <textarea
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            placeholder="描述要同时交给多个 Agent 的任务，例如：梳理这个仓库的登录流程，提出实现方案并运行相关测试…"
            rows={3}
            disabled={running}
          />
          <div className="compare-prompt-actions">
            {running ? (
              <button className="danger-button" type="button" onClick={() => void stopAll()}>
                <span className="stop-mark" />全部停止
              </button>
            ) : (
              <button
                className="primary-button"
                type="button"
                onClick={() => void start()}
                disabled={!prompt.trim() || selectedIds.length < 2}
              >
                <Icon name="play" size={15} />并行运行
              </button>
            )}
          </div>
        </div>
        {error && <div className="inline-error">{error}</div>}
      </section>

      {runs.length > 0 && (
        <div className="compare-grid" style={{ '--compare-columns': Math.min(Math.max(runs.length, 2), 4) } as CSSProperties}>
          {runs.map((run) => {
            const workdir = agentWorkdir(run.agent)
            const pendingApproval = run.message.status === 'streaming'
              ? run.message.approvals?.find((approval) => approval.status === 'pending' || approval.status === 'submitting')
              : undefined
            return (
              <article className={`compare-card panel ${run.status}`} key={run.id}>
                <header className="compare-card-head">
                  <div className="compare-agent-identity">
                    <span className="compare-agent-mark"><Icon name="agents" size={17} /></span>
                    <div>
                      <strong>{run.agent.owner ? `${run.agent.owner}/` : ''}{run.agent.name}</strong>
                      <small>{run.agent.type} · {elapsed(run.startedAt, run.finishedAt, now)}</small>
                    </div>
                  </div>
                  <span className={`compare-status ${run.status}`}>
                    <span className={`status-dot ${run.status === 'done' ? 'online' : run.status === 'error' ? 'error' : ''}`} />
                    {statusLabel(run.status)}
                  </span>
                </header>

                <div className="compare-prompt-bubble">
                  <span>共同提示</span>
                  <p>{run.prompt}</p>
                </div>

                <div className="compare-answer">
                  {run.message.statusText && <p className="message-progress" role="status">{run.message.statusText}</p>}
                  {run.message.thinking && (
                    <ActivityDetails
                      key="thinking"
                      className="thinking-block"
                      summary={
                        <>
                          <span className="thinking-icon">◇</span>
                          <span>{run.message.status === 'streaming' ? '正在思考…' : '思考过程'}</span>
                          <span className="collapse-toggle" />
                        </>
                      }
                    >
                      <div className="thinking-content">{run.message.thinking}</div>
                    </ActivityDetails>
                  )}
                  {run.message.toolCalls && run.message.toolCalls.length > 0 && (
                    <ActivityDetails
                      key="tools"
                      className="tool-group"
                      summary={
                        <>
                          <span className="tool-group-icon">⌘</span>
                          <span className="tool-group-label">
                            {run.message.toolCalls.some((tool) => tool.status === 'running' || !tool.status)
                              ? '正在执行工具操作'
                              : '工具操作'}
                          </span>
                          <span className="tool-group-count">{run.message.toolCalls.length} 项</span>
                          <span className="collapse-toggle" />
                        </>
                      }
                    >
                      <div className="tool-group-body">
                        {run.message.toolCalls.map((tool, index) => (
                          <section key={tool.id} className={`tool-operation ${tool.status || 'completed'}`}>
                            <header className="tool-operation-head">
                              <span className="tool-operation-index">{index + 1}</span>
                              <code>{tool.name}</code>
                              <span className={`tool-operation-status ${tool.status === 'failed' ? 'failed' : tool.status === 'running' ? 'running' : 'completed'}`}>
                                {tool.status === 'failed' ? '失败' : tool.status === 'running' ? '执行中' : '完成'}
                              </span>
                            </header>
                            {tool.detail && tool.detail !== tool.name && (
                              <div className="tool-operation-row">
                                <span>输入</span>
                                <pre>{tool.detail}</pre>
                              </div>
                            )}
                            {tool.output !== undefined && tool.output !== '' && (
                              <div className="tool-operation-row output">
                                <span>输出</span>
                                <pre>{tool.output}</pre>
                              </div>
                            )}
                          </section>
                        ))}
                      </div>
                    </ActivityDetails>
                  )}
                  <Markdown
                    streaming={run.status === 'streaming'}
                    content={run.message.content || (run.status === 'streaming' && !run.message.statusText ? '正在等待 Agent 响应…' : '')}
                  />
                  {run.error && <div className="inline-error compare-run-error">{run.error}</div>}
                  {pendingApproval && run.turnId && (
                    <ApprovalDialog
                      approval={pendingApproval}
                      onDecision={(decision, scope) => void decide(run, pendingApproval, decision, scope)}
                      onCancelTurn={() => void stopRun(run)}
                    />
                  )}
                </div>

                <footer className="compare-card-actions">
                  {run.status === 'streaming' && (
                    <button className="secondary-button compact" type="button" onClick={() => void stopRun(run)}>
                      <span className="stop-mark" />停止
                    </button>
                  )}
                  <span className="compare-card-spacer" />
                  {workdir && (
                    <button className="secondary-button compact" type="button" onClick={() => onOpenWorkspace(workdir)}>
                      <Icon name="workspace" size={13} />查看 Diff
                    </button>
                  )}
                  <button
                    className="primary-button compact"
                    type="button"
                    disabled={!run.sessionId}
                    onClick={() => run.sessionId && onOpenSession(run.agent.id, run.sessionId)}
                  >
                    <Icon name="chat" size={13} />打开完整会话
                  </button>
                </footer>
              </article>
            )
          })}
        </div>
      )}

      {runs.length === 0 && (
        <FeedbackState
          panel
          className="compare-placeholder"
          icon="compare"
          title={translate(locale, 'compare.waitingTitle')}
          description={translate(locale, 'compare.waitingDesc')}
        />
      )}
    </div>
  )
}
