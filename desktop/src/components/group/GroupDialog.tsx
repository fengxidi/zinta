import { useEffect, useMemo, useState } from 'react'
import type { Agent } from '../../types'
import type { HubClient } from '../../lib/api'
import { memberDisabledReason, validateConfig, type GroupCapability, type GroupConfig, type GroupConversation } from '../../lib/discussion'
import { Icon } from '../Icon'
import { Modal } from '../Modal'

const ROLE_PRESETS = ['方案提出者', '审查者', '实施评估者', '证据核查者']

export function GroupDialog({ client, group, onClose, onSaved }: { client: HubClient; group?: GroupConversation; onClose: () => void; onSaved: (g: GroupConversation) => void }) {
  const [config, setConfig] = useState<GroupConfig>(() => group
    ? { name: group.name, members: group.members, moderatorAgentId: group.moderatorAgentId, maxRounds: group.maxRounds, timeoutSeconds: group.timeoutSeconds, allowTools: !!group.allowTools }
    : { name: '', members: [], moderatorAgentId: '', maxRounds: 2, timeoutSeconds: 900, allowTools: false })
  const [agents, setAgents] = useState<Agent[]>([])
  const [capabilities, setCapabilities] = useState<GroupCapability[]>([])
  const [search, setSearch] = useState('')
  const [ready, setReady] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    void (async () => {
      try {
        const [caps, all] = await Promise.all([
          client.groupCapabilities(),
          (async () => {
            const agents: Agent[] = []
            const seen = new Set<string>()
            let cursor = ''
            do {
              seen.add(cursor)
              const page = await client.listAgents({ limit: 200, cursor })
              agents.push(...(page.items || []))
              cursor = page.nextCursor || ''
            } while (cursor && !seen.has(cursor))
            return agents
          })(),
        ])
        if (active) {
          setAgents(all)
          setCapabilities(caps.items || [])
          setReady(true)
        }
      } catch (e) {
        if (active) setError(e instanceof Error ? e.message : String(e))
      }
    })()
    return () => { active = false }
  }, [client])

  const rows = useMemo(() => {
    const needle = search.trim().toLowerCase()
    return agents
      .map((agent) => {
        const selected = config.members.some((member) => member.agentId === agent.id)
        const reason = memberDisabledReason(agent, capabilities, config.allowTools)
        return { agent, selected, reason }
      })
      .filter(({ agent }) => !needle || `${agent.name} ${agent.type} ${agent.id} ${agent.description}`.toLowerCase().includes(needle))
      .sort((a, b) => Number(!!a.reason) - Number(!!b.reason) || a.agent.name.localeCompare(b.agent.name))
  }, [agents, capabilities, config.allowTools, config.members, search])

  const selectable = rows.filter(({ selected, reason }) => selected || !reason)
  const unavailable = rows.filter(({ selected, reason }) => !selected && !!reason)

  const setMember = (agent: Agent, selected: boolean) => {
    setConfig((current) => {
      if (!selected) {
        const members = current.members.filter((member) => member.agentId !== agent.id)
        return {
          ...current,
          members,
          moderatorAgentId: members.some((member) => member.agentId === current.moderatorAgentId) ? current.moderatorAgentId : members[0]?.agentId || '',
        }
      }
      if (current.members.length >= 4 || current.members.some((member) => member.agentId === agent.id)) return current
      const members = [...current.members, { agentId: agent.id, name: agent.name, role: ROLE_PRESETS[current.members.length] || '参与者' }]
      return { ...current, members, moderatorAgentId: current.moderatorAgentId || agent.id }
    })
  }

  const removeMember = (agentId: string) => {
    setConfig((current) => {
      const members = current.members.filter((member) => member.agentId !== agentId)
      return {
        ...current,
        members,
        moderatorAgentId: members.some((member) => member.agentId === current.moderatorAgentId) ? current.moderatorAgentId : members[0]?.agentId || '',
      }
    })
  }

  const save = async () => {
    const invalid = validateConfig(config) || config.members.map((member) => {
      const agent = agents.find((item) => item.id === member.agentId)
      return agent ? memberDisabledReason(agent, capabilities, config.allowTools) : '成员已不可见，请移除后重试'
    }).find(Boolean)
    if (invalid) { setError(invalid); return }
    setBusy(true); setError('')
    try { onSaved(await client.saveGroup(config, group)) } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }

  return <Modal title={group ? '编辑群聊' : '创建群聊'} subtitle="选择讨论方式和 2–4 位成员，再为每位成员设置职责与主持人。" onClose={() => { if (!busy) onClose() }} wide>
    <form className="group-form group-editor" onSubmit={(event) => { event.preventDefault(); void save() }}>
      <div className="group-editor-grid">
        <section className="group-editor-panel group-editor-setup">
          <div className="group-editor-heading"><span>01</span><div><h3>讨论设置</h3><p>决定群聊如何执行。</p></div></div>
          <label>群聊名称<input value={config.name} maxLength={256} onChange={(event) => setConfig({ ...config, name: event.target.value })} placeholder="例如：架构评审小组" required /></label>

          <fieldset className="group-mode-picker">
            <legend>讨论方式</legend>
            <div className="group-mode-options">
              <button type="button" aria-pressed={!config.allowTools} className={`group-mode-option ${!config.allowTools ? 'active' : ''}`} onClick={() => setConfig({ ...config, allowTools: false })}>
                <span className="group-mode-icon"><Icon name="shield" size={18} /></span>
                <span><strong>纯文本讨论</strong><small>推荐。禁止工具、MCP 与文件修改，成员只分析公共资料。</small></span>
              </button>
              <button type="button" aria-pressed={config.allowTools} className={`group-mode-option ${config.allowTools ? 'active' : ''}`} onClick={() => setConfig({ ...config, allowTools: true })}>
                <span className="group-mode-icon"><Icon name="terminal" size={18} /></span>
                <span><strong>允许工具与命令</strong><small>成员可读取工作目录、执行命令并调用 MCP。</small></span>
              </button>
            </div>
          </fieldset>

          {config.allowTools && <p className="group-mode-warning"><strong>工具模式不是沙箱。</strong> 不会自动回滚文件，也可能并发修改同一目录；审批行为沿用各 Agent 的启动策略。</p>}

          <div className="group-form-row group-budget-fields">
            <label>默认轮数<select value={config.maxRounds} onChange={(event) => setConfig({ ...config, maxRounds: +event.target.value })}><option value={1}>1 轮 · 快速收敛</option><option value={2}>2 轮 · 独立分析 + 互评</option></select></label>
            <label>总超时（分钟）<input type="number" min={1} max={30} value={config.timeoutSeconds / 60} onChange={(event) => setConfig({ ...config, timeoutSeconds: +event.target.value * 60 })} /></label>
          </div>
          <p className="group-editor-note">排队、审批和主持人总结都计入总超时。</p>
        </section>

        <section className="group-editor-panel group-editor-members">
          <div className="group-editor-heading group-editor-members-heading">
            <span>02</span>
            <div><h3>成员与职责</h3><p>已选择 {config.members.length}/4 位成员。</p></div>
          </div>
          <div className="group-member-toolbar">
            <label className="group-member-search">
              <Icon name="search" size={15} />
              <input value={search} onChange={(event) => setSearch(event.target.value)} placeholder="搜索名称、类型或 ID" aria-label="搜索 Agent" />
            </label>
            <span className="group-member-count">当前可选 {selectable.filter(({ reason }) => !reason).length}</span>
          </div>

          <div className="group-agent-picker" role="group" aria-label="选择群聊成员">
            {!ready && <p className="group-picker-empty">正在核验 Agent 能力…</p>}
            {ready && !selectable.length && <p className="group-picker-empty">没有符合当前模式的 Agent。可以切换为“允许工具与命令”，或检查 Agent 是否在线。</p>}
            {selectable.map(({ agent, selected, reason }) => <label key={agent.id} className={`group-agent-option ${selected ? 'selected' : ''} ${reason ? 'unavailable' : ''}`}>
              <input type="checkbox" checked={selected} disabled={busy || !ready || (!selected && (!!reason || config.members.length >= 4))} onChange={() => setMember(agent, !selected)} />
              <span className="group-agent-check" aria-hidden="true"><Icon name="check" size={13} /></span>
              <span className="group-agent-copy">
                <span className="group-agent-title"><strong>{agent.name}</strong><em>{agent.type}</em></span>
                <small>{agent.description || agent.id}</small>
                {reason && <small className="group-warning">{reason}</small>}
              </span>
            </label>)}
          </div>

          {!!unavailable.length && <details className="group-unavailable">
            <summary>当前模式暂不可用 · {unavailable.length}</summary>
            <div className="group-unavailable-list">
              {unavailable.map(({ agent, reason }) => <div key={agent.id} className="group-agent-option unavailable">
                <span className="group-agent-check" aria-hidden="true" />
                <span className="group-agent-copy"><span className="group-agent-title"><strong>{agent.name}</strong><em>{agent.type}</em></span><small>{reason}</small></span>
              </div>)}
            </div>
          </details>}

          <div className="group-selected-title"><strong>已加入成员</strong><span>{config.members.length ? '填写职责并指定主持人' : '从上方选择成员'}</span></div>
          <div className="group-selected-list">
            {config.members.map((member) => {
              const agent = agents.find((item) => item.id === member.agentId)
              const reason = !ready ? '' : agent ? memberDisabledReason(agent, capabilities, config.allowTools) : '成员已不可见，请移除后重试'
              return <article className="group-selected-member" key={member.agentId}>
                <div className="group-selected-head">
                  <span className="group-avatar">{member.name.slice(0, 1).toUpperCase()}</span>
                  <div><strong>{member.name}</strong><small>{agent?.type || 'Agent'} · {member.agentId}</small></div>
                  <button className="icon-button group-remove-member" type="button" aria-label={`移除 ${member.name}`} onClick={() => removeMember(member.agentId)}><Icon name="close" size={14} /></button>
                </div>
                {reason && <small className="group-warning">{reason}</small>}
                <div className="group-selected-fields">
                  <label>职责<input required maxLength={240} value={member.role} onChange={(event) => setConfig({ ...config, members: config.members.map((item) => item.agentId === member.agentId ? { ...item, role: event.target.value } : item) })} /></label>
                  <label className={`group-moderator-choice ${config.moderatorAgentId === member.agentId ? 'selected' : ''}`}>
                    <input type="radio" name="moderator" checked={config.moderatorAgentId === member.agentId} onChange={() => setConfig({ ...config, moderatorAgentId: member.agentId })} />
                    <span><strong>主持人</strong><small>负责整理最终结论</small></span>
                  </label>
                </div>
              </article>
            })}
            {!config.members.length && <div className="group-selected-empty">尚未选择成员。请选择 2–4 位 Agent。</div>}
          </div>
        </section>
      </div>

      {error && <p role="alert" className="group-form-error">{error}</p>}
      <footer className="group-editor-footer">
        <span>{config.allowTools ? '允许工具模式：成员将按各自的审批策略执行。' : '纯文本模式：只允许已验证隔离的 Agent。'}</span>
        <div>
          <button className="secondary-button" type="button" onClick={onClose} disabled={busy}>取消</button>
          <button className="primary-button" disabled={busy || !ready}>{busy ? '保存中…' : '保存群聊'}</button>
        </div>
      </footer>
    </form>
  </Modal>
}
