import { useMemo, useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import type { Agent } from '../types'
import { EditAgentDialog } from './EditAgentDialog'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'

interface AgentsViewProps {
  onQuickStart: () => void
}

export function AgentsView({ onQuickStart }: AgentsViewProps) {
  const {
    agents,
    currentUser,
    mode,
    selectAgent,
    checkAgent,
    deleteAgent,
    refreshAgents,
  } = useAppStore()
  const [query, setQuery] = useState('')
  const [type, setType] = useState('')
  const [status, setStatus] = useState('')
  const [editing, setEditing] = useState<Agent | null>(null)
  const [deleting, setDeleting] = useState<Agent | null>(null)

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return agents.filter((agent) => {
      if (type && agent.type !== type) return false
      if (status && agent.status !== status) return false
      if (q && !`${agent.owner || ''}/${agent.name}/${agent.description}`.toLowerCase().includes(q)) return false
      return true
    })
  }, [agents, query, type, status])

  const types = useMemo(() => [...new Set(agents.map((agent) => agent.type))].sort(), [agents])
  const onlineCount = agents.filter((agent) => agent.status === 'online').length
  const ownedCount = agents.filter((agent) => agent.ownerId === currentUser?.id).length

  return (
    <div className="page-stack">
      <section className="panel intro-panel agents-hero">
        <div className="hero-copy">
          <span className="eyebrow">{mode === 'local' ? 'LOCAL HUB' : 'REMOTE HUB'}</span>
          <h2>Agent 控制台</h2>
          <p>检测本机运行时、启动 Agent，并在同一个工作台中管理连接与执行策略。</p>
        </div>
        <div className="hero-metrics" aria-label="Agent 概况">
          <div><strong>{agents.length}</strong><span>可访问</span></div>
          <div><strong>{onlineCount}</strong><span>在线</span></div>
          <div><strong>{ownedCount}</strong><span>我的</span></div>
        </div>
        <button className="primary-button large" onClick={onQuickStart}>
          <Icon name="plus" size={17} />快捷启动 Agent
        </button>
      </section>

      <section className="panel">
        <div className="toolbar-row">
          <label className="search-field">
            <Icon name="search" size={16} />
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="搜索名称、所有者或描述"
            />
          </label>
          <select value={type} onChange={(event) => setType(event.target.value)}>
            <option value="">全部类型</option>
            {types.map((item) => <option key={item} value={item}>{item}</option>)}
          </select>
          <select value={status} onChange={(event) => setStatus(event.target.value)}>
            <option value="">全部状态</option>
            <option value="online">online</option>
            <option value="offline">offline</option>
            <option value="disabled">disabled</option>
          </select>
          <button className="secondary-button" onClick={() => refreshAgents()}>
            <Icon name="refresh" size={14} />刷新
          </button>
        </div>

        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>Agent</th>
                <th>类型</th>
                <th>状态</th>
                <th>可见性</th>
                <th>最近检测</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((agent) => {
                const owned = agent.ownerId === currentUser?.id
                return (
                  <tr key={agent.id}>
                    <td>
                      <div className="agent-cell">
                        <span className={`status-dot ${agent.status === 'online' ? 'online' : agent.status === 'disabled' ? 'disabled' : ''}`} />
                        <div>
                          <strong>{agent.owner ? `${agent.owner}/` : ''}{agent.name}</strong>
                          <small>{agent.description || agent.id}</small>
                        </div>
                      </div>
                    </td>
                    <td><span className="tag">{agent.type}</span></td>
                    <td><span className={`tag status ${agent.status}`}>{agentStatusLabel(agent.status)}</span></td>
                    <td>{agent.visibility === 'public' ? '公开' : '私密'}</td>
                    <td>
                      {agent.lastCheck
                        ? `${agent.lastCheck.ok ? '通过' : '失败'} · ${agent.lastCheck.detail || ''}`
                        : '—'}
                    </td>
                    <td>
                      <div className="row-actions">
                        <button className="text-button row-action-primary" onClick={() => selectAgent(agent.id)} title={`与 ${agent.name} 对话`} aria-label={`与 ${agent.name} 对话`}>
                          <Icon name="play" size={13} /><span>对话</span>
                        </button>
                        {owned && (
                          <button className="text-button" onClick={() => setEditing(agent)} title={`编辑 ${agent.name}`} aria-label={`编辑 ${agent.name}`}>
                            <Icon name="edit" size={13} /><span>编辑</span>
                          </button>
                        )}
                        {owned && (
                          <button className="text-button" onClick={() => checkAgent(agent.id)} title={`检测 ${agent.name}`} aria-label={`检测 ${agent.name}`}>
                            <Icon name="refresh" size={13} /><span>检测</span>
                          </button>
                        )}
                        {owned && (
                          <button
                            className="text-button danger"
                            onClick={() => setDeleting(agent)}
                            title={`删除 ${agent.name}`}
                            aria-label={`删除 ${agent.name}`}
                          >
                            <Icon name="trash" size={13} /><span>删除</span>
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })}
              {filtered.length === 0 && (
                <tr>
                  <td colSpan={6} className="table-empty">没有符合条件的 Agent。</td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      {editing && <EditAgentDialog agent={editing} onClose={() => setEditing(null)} />}
      {deleting && (
        <ConfirmDialog
          title="删除 Agent"
          message={`确认删除 ${deleting.owner ? `${deleting.owner}/` : ''}${deleting.name}？`}
          detail="该 Agent 的相关会话、Turn 和事件会一并删除，此操作不可撤销。"
          confirmLabel="删除 Agent"
          onConfirm={() => deleteAgent(deleting.id)}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  )
}


function agentStatusLabel(status: string): string {
  if (status === 'online') return '在线'
  if (status === 'disabled') return '已停用'
  return '离线'
}
