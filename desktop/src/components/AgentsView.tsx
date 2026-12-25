import { useMemo, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { selectRunningAgentIds, useAppStore } from '../store/useAppStore'
import type { Agent } from '../types'
import { EditAgentDialog } from './EditAgentDialog'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
import { FeedbackState } from './FeedbackState'
import { translate } from '../lib/i18n'

interface AgentsViewProps {
  onQuickStart: () => void
}

export function AgentsView({ onQuickStart }: AgentsViewProps) {
  const {
    locale = 'zh-CN',
    agents,
    currentUser,
    selectAgent,
    checkAgent,
    deleteAgent,
    refreshAgents,
    runningAgentIds = '',
  } = useAppStore(useShallow((state) => ({
    locale: state.locale,
    agents: state.agents,
    currentUser: state.currentUser,
    selectAgent: state.selectAgent,
    checkAgent: state.checkAgent,
    deleteAgent: state.deleteAgent,
    refreshAgents: state.refreshAgents,
    runningAgentIds: selectRunningAgentIds(state),
  })))
  const runningIds = useMemo(() => new Set(runningAgentIds ? runningAgentIds.split('\n') : []), [runningAgentIds])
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
  const clearFilters = () => {
    setQuery('')
    setType('')
    setStatus('')
  }

  return (
    <div className="page-stack agents-page">
      <section className="panel agents-panel">
        <div className="agents-panel-head">
          <div className="agents-panel-summary">
            <div className="agents-panel-title">
              <h2>{translate(locale, 'agents.title')}</h2>
              <span className="agents-result-count">
                {filtered.length === agents.length ? `${agents.length} 个` : `${filtered.length} / ${agents.length}`}
              </span>
            </div>
            <div className="agents-metrics" aria-label="Agent 概况">
              <span><strong>{agents.length}</strong>可访问</span>
              <span><strong>{onlineCount}</strong>在线</span>
              <span><strong>{ownedCount}</strong>我的</span>
            </div>
          </div>
          <button className="primary-button" onClick={onQuickStart}>
            <Icon name="plus" size={16} />快捷启动 Agent
          </button>
        </div>

        <div className="toolbar-row agents-toolbar">
          <label className="search-field">
            <Icon name="search" size={16} />
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={translate(locale, 'agents.searchPlaceholder')}
            />
          </label>
          <select aria-label="按类型筛选" value={type} onChange={(event) => setType(event.target.value)}>
            <option value="">全部类型</option>
            {types.map((item) => <option key={item} value={item}>{agentTypeLabel(item)}</option>)}
          </select>
          <select aria-label="按状态筛选" value={status} onChange={(event) => setStatus(event.target.value)}>
            <option value="">全部状态</option>
            <option value="online">在线</option>
            <option value="offline">离线</option>
            <option value="disabled">已停用</option>
          </select>
          {(query || type || status) && (
            <button className="text-button" type="button" onClick={clearFilters}>{translate(locale, 'agents.clearFilters')}</button>
          )}
          <button className="secondary-button agents-refresh" onClick={() => refreshAgents()}>
            <Icon name="refresh" size={14} />{translate(locale, 'agents.refresh')}
          </button>
        </div>

        <div className="table-wrap agents-table-wrap">
          <table className="data-table agents-table">
            <thead>
              <tr>
                <th>{translate(locale, 'agents.col.agent')}</th>
                <th>{translate(locale, 'agents.col.type')}</th>
                <th>{translate(locale, 'agents.col.status')}</th>
                <th>{translate(locale, 'agents.col.visibility')}</th>
                <th>{translate(locale, 'agents.col.lastCheck')}</th>
                <th>{translate(locale, 'agents.col.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {filtered.map((agent) => {
                const owned = agent.ownerId === currentUser?.id
                const processing = runningIds.has(agent.id)
                return (
                  <tr key={agent.id}>
                    <td>
                      <div className="agent-cell">
                        <span className={`status-dot ${agent.status === 'online' ? 'online' : agent.status === 'disabled' ? 'disabled' : ''}`} />
                        <div>
                          <div className="agent-name-line">
                            <strong>{agent.owner ? `${agent.owner}/` : ''}{agent.name}</strong>
                            {processing && <span className="agent-processing"><span className="processing-spinner" />处理中</span>}
                          </div>
                          <small>{agent.description || agent.id}</small>
                        </div>
                      </div>
                    </td>
                    <td><span className="tag agent-type-tag">{agentTypeLabel(agent.type)}</span></td>
                    <td><span className={`tag status ${agent.status}`}>{agentStatusLabel(agent.status)}</span></td>
                    <td><span className={`agent-visibility ${agent.visibility}`}>{agent.visibility === 'public' ? translate(locale, 'agents.visibility.public') : translate(locale, 'agents.visibility.private')}</span></td>
                    <td>
                      <div className="agent-check-cell">
                        {agent.lastCheck ? (
                          <>
                            <span className={`agent-check-result ${agent.lastCheck.ok ? 'ok' : 'error'}`}>
                              {agent.lastCheck.ok ? translate(locale, 'agents.check.ok') : translate(locale, 'agents.check.fail')}
                            </span>
                            {agent.lastCheck.detail && (
                              <small title={agent.lastCheck.detail}>{agent.lastCheck.detail}</small>
                            )}
                          </>
                        ) : (
                          <span className="agent-check-none">{translate(locale, 'agents.check.none')}</span>
                        )}
                      </div>
                    </td>
                    <td>
                      <div className="row-actions agent-row-actions">
                        <button className="secondary-button compact agent-chat-action" onClick={() => selectAgent(agent.id)} title={`与 ${agent.name} 对话`} aria-label={`与 ${agent.name} 对话`}>
                          <Icon name="play" size={13} /><span>{translate(locale, 'agents.action.chat')}</span>
                        </button>
                        {owned && (
                          <button className="text-button agent-icon-action" onClick={() => setEditing(agent)} title={`编辑 ${agent.name}`} aria-label={`编辑 ${agent.name}`}>
                            <Icon name="edit" size={14} />
                          </button>
                        )}
                        {owned && (
                          <button className="text-button agent-icon-action" onClick={() => checkAgent(agent.id)} title={`检测 ${agent.name}`} aria-label={`检测 ${agent.name}`}>
                            <Icon name="refresh" size={14} />
                          </button>
                        )}
                        {owned && (
                          <button
                            className="text-button danger agent-icon-action"
                            onClick={() => setDeleting(agent)}
                            title={`删除 ${agent.name}`}
                            aria-label={`删除 ${agent.name}`}
                          >
                            <Icon name="trash" size={14} />
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                )
              })}
              {filtered.length === 0 && (
                <tr>
                  <td colSpan={6} className="table-empty agents-empty-cell">
                    <FeedbackState
                      compact
                      className="agents-feedback-state"
                      icon="agents"
                      title={agents.length === 0 ? translate(locale, 'agents.emptyTitle') : translate(locale, 'agents.emptyFilteredTitle')}
                      description={agents.length === 0 ? translate(locale, 'agents.emptyDesc') : translate(locale, 'agents.emptyFilteredDesc')}
                      action={agents.length === 0 ? (
                        <button className="primary-button compact" onClick={onQuickStart}>
                          <Icon name="plus" size={13} />{translate(locale, 'topbar.quickStart')}
                        </button>
                      ) : (
                        <button className="secondary-button compact" onClick={clearFilters}>{translate(locale, 'agents.clearFilters')}</button>
                      )}
                    />
                  </td>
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
          detail="该 Agent 的相关会话、执行记录和事件会一并删除，此操作不可撤销。"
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

function agentTypeLabel(type: string): string {
  switch (type) {
    case 'claudecode': return 'Claude Code'
    case 'codex': return 'Codex'
    case 'opencode': return 'OpenCode'
    case 'pi': return 'Pi'
    case 'omp': return 'oh-my-pi'
    case 'acp': return 'ACP'
    default: return type
  }
}
