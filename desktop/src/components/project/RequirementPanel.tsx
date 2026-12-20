import { useEffect, useMemo, useState } from 'react'
import type { HubClient } from '../../lib/api'
import { AGENT_PRESETS, defaultQuickAgent, presetFor } from '../../lib/agentPresets'
import { useAgentModels } from '../../lib/agentModels'
import { bindingWorktreePath, defaultProjectSubpath, joinWorkspacePath, normalizeProjectSubpath, normalizeWorkspaceRoot, requirementPhaseLabel, requirementStatusLabel, reviewDecisionLabel, roleLabel, taskStatusLabel, validateExecutionTeam, validateProjectTasks, type ProjectAgentProposal, type ProjectGroup, type ProjectRequirement, type ProjectTask } from '../../lib/projectGroups'
import { useAppStore } from '../../store/useAppStore'
import type { Agent, AgentType, QuickAgentInput } from '../../types'
import { ConfirmDialog } from '../ConfirmDialog'

interface Props {
  client: HubClient
  group: ProjectGroup
  requirement: ProjectRequirement
  onChanged: (requirement: ProjectRequirement) => void
}

function newLocalTask(id: string, repoId: string, assignee: string): ProjectTask {
  return {
    id, kind: 'development', title: '', description: '', repositoryId: repoId, assigneeAgentId: assignee,
    worktreePath: '', baseBranch: '', branchName: '', dependsOn: [], acceptanceCriteria: [], status: 'pending',
    attempt: 0, autoRetries: 0, reworkCount: 0, checkResults: [], lastProgressAt: '', createdAt: '', updatedAt: '',
  }
}

function workerRole(role: string) {
  return role === 'user' ? '人' : role === 'system' ? '系统' : roleLabel(role)
}


function proposalAgentName(group: ProjectGroup, role: 'developer' | 'reviewer', index: number) {
  const slug = group.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32) || 'project'
  return `${slug}-${role === 'developer' ? 'dev' : 'reviewer'}-${index + 1}`
}

function hydrateProposals(proposals: ProjectAgentProposal[], group: ProjectGroup): ProjectAgentProposal[] {
  return proposals.map((proposal, index) => {
    if (proposal.existingAgentId) return { ...proposal, existingAgentId: proposal.existingAgentId.trim() }
    const type = (proposal.type || 'codex') as AgentType
    const preset = presetFor(type)
    return {
      ...proposal,
      id: proposal.id || `agent-${index + 1}`,
      name: proposal.name || proposalAgentName(group, proposal.role, index),
      type,
      binary: proposal.binary || preset.defaultBinary,
      approvalPolicy: proposal.approvalPolicy || (type === 'pi' ? 'never' : 'ask'),
      workspaceRoot: proposal.workspaceRoot || group.workspaceRoot || '',
    }
  })
}

interface ProposalEditorProps {
  proposal: ProjectAgentProposal
  index: number
  group: ProjectGroup
  agents: Agent[]
  runnerAvailable: boolean
  onChange: (patch: Partial<ProjectAgentProposal>) => void
}

function ProposalEditor({ proposal, index, group, agents, runnerAvailable, onChange }: ProposalEditorProps) {
  const existingMode = Boolean(proposal.existingAgentId)
  const agentType = (proposal.type || 'codex') as AgentType
  const preset = presetFor(agentType)
  const discoveryConfig = useMemo(() => {
    const config: Record<string, unknown> = {}
    const binary = proposal.binary?.trim() || preset.defaultBinary
    if (binary) config.binary = binary
    if (proposal.provider?.trim()) config.provider = proposal.provider.trim()
    if (proposal.thinking?.trim()) config.thinking = proposal.thinking.trim()
    if (proposal.approvalPolicy?.trim()) config.approvalPolicy = proposal.approvalPolicy.trim()
    return config
  }, [proposal.binary, proposal.provider, proposal.thinking, proposal.approvalPolicy, preset.defaultBinary])
  const { models, loading, error, refresh } = useAgentModels(agentType, discoveryConfig, runnerAvailable && !existingMode)
  const listID = `proposal-models-${proposal.id || index}`
  const selectedAgent = agents.find(agent => agent.id === proposal.existingAgentId)
  const supportsAiApproval = agentType === 'codex' || agentType === 'claudecode'

  const switchMode = (mode: 'existing' | 'new') => {
    if (mode === 'existing') {
      const first = proposal.existingAgentId || agents[0]?.id || ''
      const agent = agents.find(item => item.id === first)
      onChange({ existingAgentId: first, name: agent?.name || proposal.name, type: agent?.type || proposal.type, description: agent?.description || proposal.description })
      return
    }
    const nextType = (proposal.type || 'codex') as AgentType
    const nextPreset = presetFor(nextType)
    onChange({
      existingAgentId: '',
      name: proposal.name || proposalAgentName(group, proposal.role, index),
      type: nextType,
      binary: proposal.binary || nextPreset.defaultBinary,
      approvalPolicy: proposal.approvalPolicy || (nextType === 'pi' ? 'never' : 'ask'),
      workspaceRoot: proposal.workspaceRoot || group.workspaceRoot || '',
    })
  }

  const changeType = (type: AgentType) => {
    const nextPreset = presetFor(type)
    onChange({
      type,
      binary: nextPreset.defaultBinary,
      model: '',
      approvalPolicy: type === 'pi' ? 'never' : proposal.approvalPolicy === 'ai' && !(type === 'codex' || type === 'claudecode') ? 'ask' : proposal.approvalPolicy || 'ask',
    })
  }

  return <article className="project-proposal-card">
    <div className="project-proposal-head">
      <div><strong>团队提案 {String(index + 1).padStart(2, '0')}</strong><small>{proposal.role === 'reviewer' ? '独立审查 Agent' : '开发 Agent'}</small></div>
      <select aria-label={`团队提案 ${index + 1} 的创建方式`} value={existingMode ? 'existing' : 'new'} onChange={event => switchMode(event.target.value as 'existing' | 'new')}>
        <option value="new">新建 Agent</option>
        <option value="existing">选择已有 Agent</option>
      </select>
    </div>
    {existingMode ? <div className="project-proposal-grid project-proposal-grid-2">
      <label>已有 Agent
        <select value={proposal.existingAgentId || ''} onChange={event => {
          const agent = agents.find(item => item.id === event.target.value)
          onChange({ existingAgentId: event.target.value, name: agent?.name || proposal.name, type: agent?.type || proposal.type, description: agent?.description || proposal.description })
        }}>
          <option value="">选择已有 Agent</option>
          {agents.filter(agent => agent.status !== 'disabled').map(agent => <option key={agent.id} value={agent.id}>{agent.name} · {agent.type}{agent.status === 'online' ? ' · 在线' : ' · 离线'}</option>)}
        </select>
      </label>
      <label>描述<input value={proposal.description || selectedAgent?.description || ''} onChange={event => onChange({ description: event.target.value })} placeholder="这个 Agent 在团队中的职责" /></label>
    </div> : <>
      <div className="project-proposal-grid project-proposal-grid-3">
        <label>名称<input value={proposal.name || ''} onChange={event => onChange({ name: event.target.value })} placeholder="例如 obs-pdp-dev" /></label>
        <label>类型<select value={agentType} onChange={event => changeType(event.target.value as AgentType)}>{AGENT_PRESETS.map(item => <option key={item.type} value={item.type}>{item.label}</option>)}</select></label>
        <label>审批策略<select value={proposal.approvalPolicy || 'ask'} onChange={event => onChange({ approvalPolicy: event.target.value })}>
          <option value="ask" disabled={agentType === 'pi'}>请求批准</option>
          <option value="ai" disabled={!supportsAiApproval}>AI 协助批准</option>
          <option value="never">完全访问</option>
        </select></label>
      </div>
      <div className="project-proposal-grid project-proposal-grid-3">
        <label>Binary<input value={proposal.binary || ''} onChange={event => onChange({ binary: event.target.value })} placeholder={preset.defaultBinary || '/path/to/agent'} /></label>
        <label>模型
          <div className="project-proposal-model">
            <input list={listID} value={proposal.model || ''} onChange={event => onChange({ model: event.target.value })} placeholder={models.length ? '从 Runner 列表选择' : 'Runner 不可用时手工填写'} />
            <button type="button" className="text-button" onClick={refresh} disabled={loading || !runnerAvailable}>{loading ? '读取中…' : '刷新'}</button>
          </div>
          <datalist id={listID}>{models.map(model => <option key={model.value} value={model.value}>{model.label || model.value}</option>)}</datalist>
        </label>
        <label>描述<input value={proposal.description || ''} onChange={event => onChange({ description: event.target.value })} placeholder="例如：负责 OBS PDP 后端实现" /></label>
      </div>
      {error && <p className="project-muted">模型列表读取失败：{error}。可直接手工填写模型。</p>}
    </>}
    {proposal.role === 'developer' && <div className="project-proposal-grid project-proposal-grid-3">
      <label>负责仓库<select value={proposal.repositoryId || ''} onChange={event => {
        const repository = group.repositories.find(repo => repo.id === event.target.value)
        onChange({ repositoryId: event.target.value, projectSubpath: !proposal.projectSubpath || proposal.projectSubpath === defaultProjectSubpath(repository?.name || '', repository?.id || '') ? defaultProjectSubpath(repository?.name || '', repository?.id || '') : proposal.projectSubpath })
      }}><option value="">选择仓库</option>{group.repositories.map(repo => <option key={repo.id} value={repo.id}>{repo.name || repo.id}</option>)}</select></label>
      <label>项目子路径<input value={proposal.projectSubpath || ''} onChange={event => onChange({ projectSubpath: event.target.value })} placeholder="例如 obs-pdp" /></label>
      <label>工作目录<input value={proposal.workspaceRoot || ''} onChange={event => onChange({ workspaceRoot: event.target.value })} placeholder={group.workspaceRoot || '/work/agents'} /></label>
    </div>}
  </article>
}

export function RequirementPanel({ client, group, requirement: req, onChanged }: Props) {
  const { agents, quickStart, mode, runnerService } = useAppStore()
  const runnerAvailable = mode === 'local' || Boolean(runnerService)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [spec, setSpec] = useState(req.spec)
  const [criteria, setCriteria] = useState((req.acceptanceCriteria || []).join('\n'))
  const [planSummary, setPlanSummary] = useState(req.planSummary || '')
  const [draftTasks, setDraftTasks] = useState<ProjectTask[]>(req.tasks || [])
  const [draftProposals, setDraftProposals] = useState<ProjectAgentProposal[]>(() => hydrateProposals(req.teamProposals || [], group))
  const [disagreementNotes, setDisagreementNotes] = useState('')
  const [fixer, setFixer] = useState('')
  const [verifyNotes, setVerifyNotes] = useState('')
  const [failedItems, setFailedItems] = useState('')
  const [confirmCancel, setConfirmCancel] = useState(false)
  const criteriaText = (req.acceptanceCriteria || []).join('\n')

  useEffect(() => { setSpec(req.spec || ''); setCriteria(criteriaText) }, [req.id, req.spec, criteriaText])
  useEffect(() => { if (req.status === 'plan_pending') setPlanSummary(req.planSummary || '') }, [req.id, req.status, req.planSummary])
  useEffect(() => { if (req.status === 'plan_pending') setDraftTasks(req.tasks || []) }, [req.id, req.status, req.version])
  useEffect(() => { if (req.status === 'plan_pending') setDraftProposals(hydrateProposals(req.teamProposals || [], group)) }, [req.id, req.status, req.version, group.workspaceRoot])
  useEffect(() => { if (req.conflict) setFixer('') }, [req.id, req.conflict?.fixTaskId])

  const developersByRepository = useMemo(() => {
    const byRepository = new Map<string, typeof group.members>()
    for (const member of group.members.filter(item => item.role === 'developer')) {
      for (const binding of member.repositories || []) {
        const current = byRepository.get(binding.repositoryId) || []
        if (!current.some(item => item.agentId === member.agentId)) current.push(member)
        byRepository.set(binding.repositoryId, current)
      }
    }
    return byRepository
  }, [group.members])
  const run = async (operation: () => Promise<ProjectRequirement>) => {
    if (busy) return
    setBusy(true); setError('')
    try { onChanged(await operation()) } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }
  const updateTask = (index: number, patch: Partial<ProjectTask>) => {
    setDraftTasks(current => current.map((task, i) => i === index ? { ...task, ...patch } : task))
  }
  const proposalAgents = useMemo(() => {
    const byId = new Map<string, Agent>()
    for (const agent of agents) byId.set(agent.id, agent)
    for (const member of group.members) {
      if (!byId.has(member.agentId)) byId.set(member.agentId, { id: member.agentId, name: member.name, type: '', description: '', status: 'offline' } as Agent)
    }
    return Array.from(byId.values())
  }, [agents, group.members])
  const developerOptionsFor = (repositoryId: string) => {
    const options = new Map<string, string>()
    for (const member of developersByRepository.get(repositoryId) || []) options.set(member.agentId, member.name)
    for (const proposal of draftProposals.filter(item => item.role === 'developer' && item.repositoryId === repositoryId)) {
      const value = proposal.existingAgentId || proposal.id
      options.set(value, `${proposal.name || '新 Agent'}${proposal.existingAgentId ? '' : '（提案）'}`)
    }
    return Array.from(options, ([value, label]) => ({ value, label }))
  }
  const updateProposal = (index: number, patch: Partial<ProjectAgentProposal>) => {
    setDraftProposals(current => current.map((proposal, i) => i === index ? { ...proposal, ...patch } : proposal))
  }
  const persistedTasks = () => draftTasks.map(task => {
    const candidates = developerOptionsFor(task.repositoryId)
    const assigneeAgentId = candidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : candidates[0]?.value || task.assigneeAgentId
    const binding = group.members
      .filter(member => member.role === 'developer' && member.agentId === assigneeAgentId)
      .flatMap(member => member.repositories || [])
      .find(item => item.repositoryId === task.repositoryId)
    const proposal = draftProposals.find(item => item.id === assigneeAgentId || item.existingAgentId === assigneeAgentId)
    let worktreePath = binding ? bindingWorktreePath(binding) : ''
    if (!worktreePath && proposal?.role === 'developer') {
      const root = normalizeWorkspaceRoot(proposal.workspaceRoot || '') || normalizeWorkspaceRoot(group.workspaceRoot || '')
      worktreePath = joinWorkspacePath(root, normalizeProjectSubpath(proposal.projectSubpath || ''))
    }
    return {
      ...task,
      assigneeAgentId: proposal?.existingAgentId || assigneeAgentId,
      worktreePath: worktreePath || task.worktreePath || '',
      dependsOn: (task.dependsOn || []).map(value => value.trim()).filter(Boolean),
    }
  })
  const savePlan = async () => {
    const tasks = persistedTasks()
    const invalid = validateProjectTasks(tasks, group, draftProposals)
    if (invalid) { setError(invalid); return false }
    await run(() => client.updateProjectPlan(req.id, planSummary.trim(), tasks, draftProposals))
    return true
  }
  const confirmPlan = async () => {
    const tasks = persistedTasks()
    const invalid = validateProjectTasks(tasks, group, draftProposals) || validateExecutionTeam(draftProposals, group)
    if (invalid) { setError(invalid); return }
    if (busy) return
    setBusy(true); setError('')
    try {
      let proposals = hydrateProposals(draftProposals, group)
      let currentTasks = tasks
      const knownAgents = [...proposalAgents]
      for (let index = 0; index < proposals.length; index += 1) {
        const proposal = proposals[index]
        if (proposal.existingAgentId) continue
        if (proposal.role !== 'developer' && proposal.role !== 'reviewer') throw new Error(`团队提案 ${proposal.id} 的角色无效`)
        const type = (proposal.type || 'codex') as AgentType
        const preset = presetFor(type)
        const workdir = (proposal.workspaceRoot || group.workspaceRoot || '').trim()
        if (!workdir) throw new Error('请先填写统一工作目录或该 Agent 的工作目录。')
        const input: QuickAgentInput = {
          ...defaultQuickAgent(type),
          name: proposal.name?.trim() || proposalAgentName(group, proposal.role, index),
          description: proposal.description || '',
          visibility: 'private',
          workdir,
          binary: proposal.binary?.trim() || preset.defaultBinary,
          model: proposal.model?.trim() || '',
          provider: proposal.provider?.trim() || '',
          thinking: proposal.thinking?.trim() || '',
          permission: 'allow',
          approvalPolicy: (proposal.approvalPolicy as QuickAgentInput['approvalPolicy']) || (type === 'pi' ? 'never' : 'ask'),
          argsText: '',
          runnerKeyMode: 'auto',
          runnerKey: '',
          rememberRunnerKey: true,
        }
        const created = knownAgents.find(agent => agent.name === input.name && agent.type === input.type) || await quickStart(input, { keepPage: true })
        if (!knownAgents.some(agent => agent.id === created.id)) knownAgents.push(created)
        proposals = proposals.map((item, itemIndex) => itemIndex === index
          ? { ...item, existingAgentId: created.id, name: created.name, description: created.description }
          : item)
        currentTasks = currentTasks.map(task => task.assigneeAgentId === proposal.id ? { ...task, assigneeAgentId: created.id } : task)
        const saved = await client.updateProjectPlan(req.id, planSummary.trim(), currentTasks, proposals)
        setDraftProposals(proposals)
        setDraftTasks(currentTasks)
        onChanged(saved)
      }
      const savedPlan = await client.updateProjectPlan(req.id, planSummary.trim(), currentTasks, proposals)
      setDraftProposals(proposals)
      setDraftTasks(currentTasks)
      onChanged(savedPlan)
      onChanged(await client.confirmProjectPlan(req.id))
    } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }

  const activeConflictTask = req.conflict ? req.tasks.find(task => task.id === req.conflict?.originalTaskId) : undefined
  const conflictFixers = req.conflict ? (developersByRepository.get(req.conflict.repositoryId) || []).filter(member => member.agentId !== activeConflictTask?.assigneeAgentId) : []
  const disagreementTask = req.tasks.find(task => task.blockedReason === 'review_disagreement')
  const nonTerminal = !['accepted', 'canceled'].includes(req.status)

  return <section className="project-requirement-panel">
    <header className="project-requirement-header">
      <div>
        <div className="project-requirement-kicker"><span>REQUIREMENT</span><code>{req.id}</code></div>
        <h2>{req.title || req.originalPrompt.slice(0, 60)}</h2>
        <div className="project-requirement-meta"><span className={`project-status-pill status-${req.status}`}>{requirementStatusLabel(req.status)}</span><span>{requirementPhaseLabel(req.phase)}</span>{req.leaderTurnId && <span>负责人执行中</span>}{req.waitingApproval && <span className="project-warning">等待审批</span>}</div>
      </div>
      {nonTerminal && <button className="danger-button compact" disabled={busy} onClick={() => setConfirmCancel(true)}>取消需求</button>}
    </header>

    {req.blockReason && <div className="project-banner warning"><strong>需求阻塞：</strong>{req.blockReason}</div>}
    {req.planError && req.status !== 'plan_pending' && <div className="project-banner warning">{req.planError}</div>}

    <section className="project-panel-section">
      <div className="project-section-label"><span>需求确认</span><small>原始需求</small></div>
      <p className="project-prompt-copy">{req.originalPrompt}</p>
      {req.spec && <div className="project-confirmed-box"><strong>已确认需求</strong><p>{req.spec}</p>{!!req.acceptanceCriteria?.length && <ul>{req.acceptanceCriteria.map((item, i) => <li key={i}>{item}</li>)}</ul>}</div>}
      {['clarifying', 'spec_pending'].includes(req.status) && <div className="project-spec-editor">
        <label>最终需求说明<textarea rows={4} value={spec} onChange={event => setSpec(event.target.value)} placeholder="与负责人讨论后，在这里写清最终目标、范围与限制。" /></label>
        <label>验收标准（每行一条）<textarea rows={3} value={criteria} onChange={event => setCriteria(event.target.value)} placeholder="功能可正常运行&#10;关键路径有测试覆盖" /></label>
        <div className="project-action-row"><button className="primary-button compact" disabled={busy || !!req.leaderTurnId} onClick={() => void run(() => client.confirmProjectSpec(req.id, spec.trim(), criteria.split('\n').map(item => item.trim()).filter(Boolean)))}>确认需求并生成计划</button></div>
      </div>}
    </section>

    {req.status === 'plan_pending' && <section className="project-panel-section">
      <div className="project-section-label"><span>团队与任务计划</span><small>负责人提案，确认后创建新 Agent 并开始执行</small></div>
      {req.planError && <div className="project-banner warning">计划解析失败：{req.planError}。可以手工编辑后确认。</div>}
      <label>计划说明<textarea rows={2} value={planSummary} onChange={event => setPlanSummary(event.target.value)} placeholder="负责人对拆分方式的简要说明" /></label>
      <div className="project-team-proposal-section">
        <div className="project-section-label"><span>团队提案</span><small>确认计划后创建新 Agent</small></div>
        {draftProposals.length ? <div className="project-team-proposal-list">
          {draftProposals.map((proposal, index) => <ProposalEditor
            key={proposal.id || index}
            proposal={proposal}
            index={index}
            group={group}
            agents={proposalAgents}
            runnerAvailable={runnerAvailable}
            onChange={patch => updateProposal(index, patch)}
          />)}
        </div> : <p className="project-muted">没有新增 Agent 提议，确认后将使用当前团队。</p>}
      </div>
      <div className="project-plan-task-list">
        {draftTasks.map((task, index) => {
          const candidates = developerOptionsFor(task.repositoryId)
          const assigneeValue = candidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : candidates[0]?.value || ''
          return <article className="project-plan-task" key={task.id || index}>
          <div className="project-plan-task-head"><strong>{task.id || `T${index + 1}`}</strong><select value={task.repositoryId} onChange={event => {
            const repositoryId = event.target.value
            const nextCandidates = developerOptionsFor(repositoryId)
            const assigneeAgentId = nextCandidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : nextCandidates[0]?.value || ''
            updateTask(index, { repositoryId, assigneeAgentId, worktreePath: '' })
          }}>{group.repositories.map(repo => <option key={repo.id} value={repo.id}>{repo.name || repo.id}</option>)}</select><select value={assigneeValue} onChange={event => updateTask(index, { assigneeAgentId: event.target.value, worktreePath: '' })} disabled={!candidates.length}>{candidates.length ? candidates.map(item => <option key={item.value} value={item.value}>{item.label}</option>) : <option value="">该仓库暂无开发 Agent 或提案</option>}</select><button type="button" className="text-button danger" onClick={() => setDraftTasks(current => current.filter((_, i) => i !== index))}>移除</button></div>
          <input value={task.title} onChange={event => updateTask(index, { title: event.target.value })} placeholder="任务标题" />
          <textarea rows={2} value={task.description} onChange={event => updateTask(index, { description: event.target.value })} placeholder="实现内容和边界" />
          <input value={(task.dependsOn || []).join(', ')} onChange={event => updateTask(index, { dependsOn: event.target.value.split(',').map(item => item.trim()).filter(Boolean) })} placeholder="依赖任务 ID，逗号分隔" />
        </article>})}
      </div>
      <div className="project-action-row"><button className="secondary-button compact" type="button" onClick={() => {
        const repository = group.repositories.find(repo => developerOptionsFor(repo.id).length > 0) || group.repositories[0]
        const repositoryId = repository?.id || ''
        const assigneeAgentId = developerOptionsFor(repositoryId)[0]?.value || ''
        setDraftTasks(current => [...current, newLocalTask(`T${current.length + 1}`, repositoryId, assigneeAgentId)])
      }}>新增任务</button><button className="secondary-button compact" disabled={busy} onClick={() => void savePlan()}>保存计划</button><button className="primary-button compact" disabled={busy || !draftTasks.length} onClick={() => void confirmPlan()}>确认计划并开始</button></div>
    </section>}

    {!!req.tasks.length && req.status !== 'plan_pending' && <section className="project-panel-section">
      <div className="project-section-label"><span>任务执行</span><small>{req.tasks.filter(task => task.status === 'succeeded').length}/{req.tasks.length} 已完成</small></div>
      <div className="project-task-list">
        {req.tasks.map(task => <article className={`project-task-card status-${task.status}`} key={task.id}>
          <header><div><strong>{task.id} · {task.title}</strong><small>{group.members.find(member => member.agentId === task.assigneeAgentId)?.name || task.assigneeAgentId}</small></div><span className={`project-status-pill status-${task.status}`}>{taskStatusLabel(task.status)}</span></header>
          <p>{task.description}</p>
          <div className="project-task-facts"><span>仓库 {task.repositoryId}</span>{task.branchName && <code>{task.branchName}</code>}{task.worktreePath && <code>{task.worktreePath}</code>}{task.commitSha && <code>{task.commitSha.slice(0, 12)}</code>}{task.autoRetries > 0 && <span>自动重试 {task.autoRetries}</span>}{task.reworkCount > 0 && <span>返工 {task.reworkCount}</span>}</div>
          {task.error && <p className="group-warning">{task.error}</p>}
          {task.blockedReason && <p className="project-muted">阻塞原因：{task.blockedReason}</p>}
          {!!task.checkResults?.length && <div className="project-checks">{task.checkResults.map((check, i) => <span key={i} className={check.passed ? 'passed' : 'failed'}>{check.name}：{check.passed ? '通过' : '失败'}</span>)}</div>}
          <footer><span>{task.leaderDecision && `负责人：${reviewDecisionLabel(task.leaderDecision)}`}{task.reviewerDecision && ` · 审查：${reviewDecisionLabel(task.reviewerDecision)}`}</span><div>{task.turnActive && <><button className="text-button" disabled={busy} onClick={() => void run(() => client.cancelProjectAttempt(req.id, task.id))}>停止尝试</button><button className="text-button danger" disabled={busy} onClick={() => void run(() => client.cancelProjectTask(req.id, task.id))}>取消任务</button></>}{['blocked', 'failed', 'stalled', 'canceled', 'retrying'].includes(task.status) && task.blockedReason !== 'review_disagreement' && !task.turnActive && <button className="text-button" disabled={busy} onClick={() => void run(() => client.retryProjectTask(req.id, task.id))}>重试任务</button>}</div></footer>
        </article>)}
      </div>
    </section>}

    {req.conflict && <section className="project-panel-section project-conflict-panel">
      <div className="project-section-label"><span>合并冲突</span><small>请选择其他 Agent 修复</small></div>
      <p>仓库 <code>{req.conflict.repositoryId}</code> 合并 <code>{req.conflict.sourceBranches.join(', ')}</code> 到 <code>{req.conflict.targetBranch}</code> 时冲突。</p>
      {!!req.conflict.conflictFiles?.length && <p className="group-warning">冲突文件：{req.conflict.conflictFiles.join('、')}</p>}
      {req.conflict.fixTaskId ? <p>已指定修复任务：<code>{req.conflict.fixTaskId}</code></p> : <div className="project-action-row"><select value={fixer} onChange={event => setFixer(event.target.value)}><option value="">选择其他开发 Agent</option>{conflictFixers.map(member => <option key={member.agentId} value={member.agentId}>{member.name}</option>)}</select><button className="primary-button compact" disabled={busy || !fixer} onClick={() => void run(() => client.assignProjectConflictFixer(req.id, fixer))}>指定修复</button></div>}
    </section>}

    {disagreementTask && <section className="project-panel-section project-conflict-panel">
      <div className="project-section-label"><span>审查分歧</span><small>负责人和独立审查意见不一致时由你裁决</small></div>
      <p>任务 <strong>{disagreementTask.id}</strong>：负责人 {reviewDecisionLabel(disagreementTask.leaderDecision || '未完成')}，独立审查 {reviewDecisionLabel(disagreementTask.reviewerDecision || '未完成')}。</p>
      {disagreementTask.leaderNotes && <blockquote>负责人：{disagreementTask.leaderNotes}</blockquote>}
      {disagreementTask.reviewerNotes && <blockquote>独立审查：{disagreementTask.reviewerNotes}</blockquote>}
      <input value={disagreementNotes} onChange={event => setDisagreementNotes(event.target.value)} placeholder="裁决说明（可选）" />
      <div className="project-action-row"><button className="primary-button compact" disabled={busy} onClick={() => void run(() => client.resolveProjectDisagreement(req.id, disagreementTask.id, 'approve', disagreementNotes))}>通过</button><button className="secondary-button compact" disabled={busy} onClick={() => void run(() => client.resolveProjectDisagreement(req.id, disagreementTask.id, 'rework', disagreementNotes))}>要求返工</button></div>
    </section>}

    {!!req.deployments.length && <section className="project-panel-section">
      <div className="project-section-label"><span>部署记录</span><small>{req.status === 'verifying' ? '请进行人工功能验证' : ''}</small></div>
      <div className="project-deployment-list">{req.deployments.map(deploy => <div key={deploy.id}><span className={`project-status-pill status-${deploy.status}`}>{deploy.status}</span><strong>{deploy.environmentName || deploy.environmentId}</strong><code>{deploy.repositoryId} · {deploy.branch} · {(deploy.commitSha || '').slice(0, 12)}</code>{deploy.url ? <a href={deploy.url} target="_blank" rel="noreferrer">打开验证环境</a> : <span>{deploy.error}</span>}</div>)}</div>
      {req.status === 'verifying' && <div className="project-verify-box"><label>验证说明<textarea rows={2} value={verifyNotes} onChange={event => setVerifyNotes(event.target.value)} placeholder="记录实际功能验证结果" /></label><label>失败项（每行一条，驳回时填写）<textarea rows={2} value={failedItems} onChange={event => setFailedItems(event.target.value)} /></label><div className="project-action-row"><button className="primary-button compact" disabled={busy} onClick={() => void run(() => client.verifyProjectRequirement(req.id, true, verifyNotes, []))}>验收通过</button><button className="secondary-button compact" disabled={busy} onClick={() => void run(() => client.verifyProjectRequirement(req.id, false, verifyNotes, failedItems.split('\n').map(item => item.trim()).filter(Boolean)))}>驳回返工</button></div></div>}
    </section>}

    <section className="project-panel-section">
      <div className="project-section-label"><span>协作消息</span><small>全部消息持久化并归属当前需求</small></div>
      <div className="project-message-list">
        {req.messages.map(item => <article className={`project-message from-${item.fromRole}`} key={item.id}><header><strong>{workerRole(item.fromRole)}{item.fromAgentId ? ` · ${item.fromAgentId}` : ''}</strong><span>{item.toAgentId ? `→ ${item.toAgentId}` : item.toRole ? `→ ${workerRole(item.toRole)}` : ''}</span><time>{item.createdAt ? new Date(item.createdAt).toLocaleTimeString('zh-CN') : ''}</time></header><p>{item.content}</p></article>)}
        {!req.messages.length && <p className="project-muted">还没有消息。</p>}
      </div>
      {['clarifying', 'spec_pending'].includes(req.status) && <div className="project-message-composer"><textarea rows={2} value={message} onChange={event => setMessage(event.target.value)} placeholder="向负责人补充需求、约束或回答问题…" /><button className="primary-button compact" disabled={busy || !!req.leaderTurnId || !message.trim()} onClick={() => { const content = message.trim(); setMessage(''); void run(() => client.sendProjectRequirementMessage(req.id, content)) }}>发送给负责人</button></div>}
    </section>

    {error && <p role="alert" className="group-form-error">{error}</p>}
    {confirmCancel && <ConfirmDialog title="取消需求" message={`确认取消需求「${req.title}」？`} detail="将停止负责人、开发 Agent、后续审查/合并/部署。已推送分支会保留用于审计。" confirmLabel="取消需求" onClose={() => setConfirmCancel(false)} onConfirm={async () => { onChanged(await client.cancelProjectRequirement(req.id)) }} />}
  </section>
}
