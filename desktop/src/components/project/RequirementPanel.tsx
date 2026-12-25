import { useEffect, useMemo, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import type { HubClient } from '../../lib/api'
import { AGENT_PRESETS, defaultQuickAgent, presetFor } from '../../lib/agentPresets'
import { useAgentModels } from '../../lib/agentModels'
import { bindingWorktreePath, blockReasonLabel, defaultProjectSubpath, joinWorkspacePath, normalizeProjectSubpath, normalizeWorkspaceRoot, requirementPhaseLabel, requirementStatusLabel, reviewDecisionLabel, roleLabel, taskStatusLabel, validateExecutionTeam, validateProjectTasks, type ProjectAgentProposal, type ProjectGroup, type ProjectRequirement, type ProjectTask } from '../../lib/projectGroups'
import { useAppStore } from '../../store/useAppStore'
import type { Agent, AgentType, QuickAgentInput } from '../../types'
import { ConfirmDialog } from '../ConfirmDialog'
import { Icon } from '../Icon'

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
    {proposal.role === 'developer' && group.projectType !== 'business' && <div className="project-proposal-grid project-proposal-grid-3">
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
  const { agents, quickStart, mode, runnerService, openAgentSession } = useAppStore(useShallow((state) => ({
    agents: state.agents,
    quickStart: state.quickStart,
    mode: state.mode,
    runnerService: state.runnerService,
    openAgentSession: state.openAgentSession,
  })))
  const business = group.projectType === 'business'
  const runnerAvailable = mode === 'local' || Boolean(runnerService)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [messageSearch, setMessageSearch] = useState('')
  const [spec, setSpec] = useState(req.spec)
  const [criteria, setCriteria] = useState((req.acceptanceCriteria || []).join('\n'))
  const [planSummary, setPlanSummary] = useState(req.planSummary || '')
  const [solutionDocument, setSolutionDocument] = useState(req.solutionDocument || '')
  const [draftTasks, setDraftTasks] = useState<ProjectTask[]>(req.tasks || [])
  const [draftProposals, setDraftProposals] = useState<ProjectAgentProposal[]>(() => hydrateProposals(req.teamProposals || [], group))
  const [disagreementNotes, setDisagreementNotes] = useState('')
  const [fixer, setFixer] = useState('')
  const [verifyNotes, setVerifyNotes] = useState('')
  const [failedItems, setFailedItems] = useState('')
  const [confirmCancel, setConfirmCancel] = useState(false)
  const criteriaText = (req.acceptanceCriteria || []).join('\n')
  const tasks = req.tasks || []
  const analysisComplete = Boolean(req.spec && !['clarifying', 'spec_pending'].includes(req.status))
  const processComplete = tasks.length > 0 && tasks.every(task => ['succeeded', 'canceled'].includes(task.status))
  const [analysisOpen, setAnalysisOpen] = useState(() => !analysisComplete)
  const [processOpen, setProcessOpen] = useState(() => !processComplete)
  const messages = req.messages || []
  const filteredMessages = useMemo(() => {
    const query = messageSearch.trim().toLowerCase()
    if (!query) return messages
    return messages.filter((item) => {
      const sender = workerRole(item.fromRole)
      const target = item.toAgentId || (item.toRole ? workerRole(item.toRole) : '')
      return `${sender} ${item.fromAgentId || ''} ${target} ${item.content}`.toLowerCase().includes(query)
    })
  }, [messageSearch, messages])
  const deployments = req.deployments || []
  const specDirtyRef = useRef(false)
  const latestLeaderReply = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      const item = messages[i]
      if (item.fromRole === 'leader' && item.content?.trim()) return item.content.trim()
    }
    return ''
  }, [messages])

  useEffect(() => { specDirtyRef.current = false }, [req.id])
  useEffect(() => { setAnalysisOpen(!analysisComplete) }, [req.id, req.status, req.spec, analysisComplete])
  useEffect(() => { setProcessOpen(!processComplete) }, [req.id, req.status, processComplete])
  useEffect(() => {
    if (req.spec) {
      setSpec(req.spec)
      return
    }
    if (!specDirtyRef.current) {
      setSpec(latestLeaderReply || req.originalPrompt || '')
    }
  }, [req.id, req.spec, req.originalPrompt, latestLeaderReply])
  useEffect(() => { setCriteria(criteriaText) }, [req.id, criteriaText])
  useEffect(() => { if (req.status === 'solution_pending' || req.status === 'solution_planning') setSolutionDocument(req.solutionDocument || '') }, [req.id, req.status, req.version, req.solutionDocument])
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
  const sendProjectMessage = async () => {
    const content = message.trim()
    if (!content || busy) return
    setBusy(true); setError('')
    try {
      const saved = await client.sendProjectRequirementMessage(req.id, content)
      setMessage('')
      onChanged(saved)
    } catch (e) {
      setError(String(e))
    } finally {
      setBusy(false)
    }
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
    if (business) {
      for (const member of group.members.filter(item => item.role === 'developer')) options.set(member.agentId, member.name)
    } else {
      for (const member of developersByRepository.get(repositoryId) || []) options.set(member.agentId, member.name)
    }
    for (const proposal of draftProposals.filter(item => item.role === 'developer' && (business || item.repositoryId === repositoryId))) {
      const value = proposal.existingAgentId || proposal.id
      options.set(value, `${proposal.name || '新 Agent'}${proposal.existingAgentId ? '' : '（提案）'}`)
    }
    return Array.from(options, ([value, label]) => ({ value, label }))
  }
  const updateProposal = (index: number, patch: Partial<ProjectAgentProposal>) => {
    setDraftProposals(current => current.map((proposal, i) => i === index ? { ...proposal, ...patch } : proposal))
  }
  const addProposal = (role: 'developer' | 'reviewer') => {
    setDraftProposals(current => {
      const used = new Set([...group.members.map(member => member.agentId), ...current.map(proposal => proposal.id)])
      const base = role === 'reviewer' ? 'reviewer-proposal' : 'developer-proposal'
      let id = base
      let suffix = 2
      while (used.has(id)) id = `${base}-${suffix++}`
      const type = 'codex' as AgentType
      const preset = presetFor(type)
      const repo = group.repositories[0]
      return [...current, {
        id,
        role,
        name: proposalAgentName(group, role, current.filter(proposal => proposal.role === role).length + 1),
        type,
        binary: preset.defaultBinary,
        approvalPolicy: 'ask',
        description: role === 'reviewer' ? '独立审查 Agent' : '执行 Agent',
        workspaceRoot: group.workspaceRoot || '',
        ...(role === 'developer' && !business && repo ? {
          repositoryId: repo.id,
          projectSubpath: defaultProjectSubpath(repo.name, repo.id),
        } : {}),
      }]
    })
  }
  const hasExistingReviewer = group.members.some(member => member.role === 'reviewer')
  const hasReviewerProposal = draftProposals.some(proposal => proposal.role === 'reviewer')
  const missingReviewer = !hasExistingReviewer && !hasReviewerProposal
  const persistedTasks = () => draftTasks.map(task => {
    const candidates = developerOptionsFor(task.repositoryId || '')
    const assigneeAgentId = candidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : candidates[0]?.value || task.assigneeAgentId
    if (business) {
      const proposal = draftProposals.find(item => item.id === assigneeAgentId || item.existingAgentId === assigneeAgentId)
      return {
        ...task,
        assigneeAgentId: proposal?.existingAgentId || assigneeAgentId,
        repositoryId: '',
        workDir: normalizeWorkspaceRoot(group.workspaceRoot || ''),
        worktreePath: '',
        baseBranch: '',
        branchName: '',
        dependsOn: (task.dependsOn || []).map(value => value.trim()).filter(Boolean),
      }
    }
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

  const activeConflictTask = req.conflict ? tasks.find(task => task.id === req.conflict?.originalTaskId) : undefined
  const conflictFixers = req.conflict ? (developersByRepository.get(req.conflict.repositoryId) || []).filter(member => member.agentId !== activeConflictTask?.assigneeAgentId) : []
  const disagreementTask = tasks.find(task => task.blockedReason === 'review_disagreement')
  const nonTerminal = !['accepted', 'canceled'].includes(req.status)
  const reviewerMember = group.members.find(member => member.role === 'reviewer')
  const reviewerActive = tasks.some(task => task.status === 'reviewer_review' && task.turnActive)
  const agentLabel = (agentId?: string) => {
    if (!agentId) return ''
    return agents.find(agent => agent.id === agentId)?.name
      || group.members.find(member => member.agentId === agentId)?.name
      || agentId
  }
  const openConversation = (agentId?: string, sessionId?: string) => {
    if (!agentId || !sessionId) return
    void openAgentSession(agentId, sessionId).catch(() => undefined)
  }
  const taskExecutionInfo = (task: ProjectTask) => {
    if (task.status === 'leader_review') {
      return {
        agentId: req.leaderAgentId,
        sessionId: req.leaderSessionId,
        roleLabel: '负责人',
        activeLabel: '审查中',
        active: Boolean(task.turnActive),
      }
    }
    if (task.status === 'reviewer_review') {
      return {
        agentId: reviewerMember?.agentId,
        sessionId: req.reviewerSessionId,
        roleLabel: '独立审查 Agent',
        activeLabel: '审查中',
        active: Boolean(task.turnActive),
      }
    }
    return {
      agentId: task.assigneeAgentId,
      sessionId: task.sessionId,
      roleLabel: '执行 Agent',
      activeLabel: '执行中',
      active: Boolean(task.turnActive) && task.status === 'running',
    }
  }
  const activeExecutions = tasks
    .filter(task => task.turnActive)
    .map(task => ({ task, exec: taskExecutionInfo(task) }))
  const jumpToStage = (stage: string) => {
    document.getElementById(`project-${req.id}-${stage}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  }

  return <section className="project-requirement-panel">
    <header className="project-requirement-header">
      <div>
        <div className="project-requirement-kicker"><span>REQUIREMENT</span><code>{req.id}</code></div>
        <h2>{req.title || req.originalPrompt.slice(0, 60)}</h2>
        <div className="project-requirement-meta">
          <span className={`project-status-pill status-${req.status}`}>{requirementStatusLabel(req.status)}</span>
          <span>{requirementPhaseLabel(req.phase)}</span>
          {req.leaderAgentId && <span className="project-active-agent">
            <span className={`project-agent-state ${req.leaderTurnId ? 'running' : 'idle'}`}>{req.leaderTurnId ? '负责人执行中' : '负责人'}</span>
            <span className="project-agent-name">{agentLabel(req.leaderAgentId)}</span>
            {req.leaderSessionId && <button type="button" className="text-button project-open-conversation" onClick={() => openConversation(req.leaderAgentId, req.leaderSessionId)}><Icon name="chat" size={12} />查看对话</button>}
          </span>}
          {reviewerMember && (req.phase === 'review' || tasks.some(task => task.status === 'reviewer_review')) && <span className="project-active-agent">
            <span className={`project-agent-state ${reviewerActive ? 'running' : 'idle'}`}>{reviewerActive ? '独立审查中' : '独立审查 Agent'}</span>
            <span className="project-agent-name">{agentLabel(reviewerMember.agentId)}</span>
            {req.reviewerSessionId && <button type="button" className="text-button project-open-conversation" onClick={() => openConversation(reviewerMember.agentId, req.reviewerSessionId)}><Icon name="chat" size={12} />查看对话</button>}
          </span>}
          {req.waitingApproval && <span className="project-warning">等待审批</span>}
        </div>
      </div>
      {nonTerminal && <button className="danger-button compact" disabled={busy} onClick={() => setConfirmCancel(true)}>取消需求</button>}
    </header>

    <nav className="project-stage-jumps" aria-label="需求阶段导航">
      <button type="button" onClick={() => jumpToStage('analysis')}>需求确认</button>
      {(solutionDocument || ['solution_planning', 'solution_pending'].includes(req.status)) && <button type="button" onClick={() => jumpToStage('solution')}>整体方案</button>}
      {req.status === 'plan_pending' && <button type="button" onClick={() => jumpToStage('plan')}>任务计划</button>}
      {tasks.length > 0 && req.status !== 'plan_pending' && <button type="button" onClick={() => jumpToStage('tasks')}>任务执行</button>}
      {req.conflict && <button type="button" onClick={() => jumpToStage('decisions')}>冲突处理</button>}
      {disagreementTask && <button type="button" onClick={() => jumpToStage('disagreement')}>审查分歧</button>}
      {(deployments.length > 0 || req.status === 'verifying') && <button type="button" onClick={() => jumpToStage('verify')}>{req.status === 'verifying' ? '人工验证' : '部署记录'}</button>}
      <button type="button" onClick={() => jumpToStage('messages')}>协作消息</button>
    </nav>

    {!!activeExecutions.length && <div className="project-active-executions" aria-label="正在执行">
      <span className="project-active-executions-title">正在执行</span>
      {activeExecutions.map(({ task, exec }) => <span className="project-active-execution" key={task.id}>
        <span className="project-agent-state running">{exec.activeLabel}</span>
        <span className="project-agent-name">{agentLabel(exec.agentId)}</span>
        <span className="project-active-task">{task.id} · {task.title}</span>
        {exec.sessionId && exec.agentId && <button type="button" className="text-button project-open-conversation" onClick={() => openConversation(exec.agentId, exec.sessionId)}><Icon name="chat" size={12} />查看对话</button>}
      </span>)}
    </div>}

    {error && <p role="alert" className="group-form-error">{error}</p>}
    {req.blockReason && <div className="project-banner warning">{req.blockReason === 'review_disagreement' && disagreementTask ? <><strong>等待人工裁决：</strong>负责人选择了「{reviewDecisionLabel(disagreementTask.leaderDecision || '未完成')}」，独立审查选择了「{reviewDecisionLabel(disagreementTask.reviewerDecision || '未完成')}」。请在下方「审查分歧」中裁决。<button type="button" className="text-button" onClick={() => jumpToStage('disagreement')}>前往裁决</button></> : <><strong>需求阻塞：</strong>{blockReasonLabel(req.blockReason)}</>}</div>}
    {req.planError && req.status !== 'plan_pending' && <div className="project-banner warning">{req.planError}</div>}

    <details id={`project-${req.id}-analysis`} className="project-panel-section project-collapsible-section" open={analysisOpen} onToggle={event => setAnalysisOpen(event.currentTarget.open)}>
      <summary>
        <div className="project-section-label"><span>需求确认</span><small>{req.spec ? '已确认需求' : '原始需求'}</small></div>
        <Icon name="chevron-down" size={15} className="project-collapsible-chevron" />
      </summary>
      <div className="project-collapsible-body">
        <p className="project-prompt-copy">{req.originalPrompt}</p>
        {req.spec && <div className="project-confirmed-box"><strong>已确认需求</strong><p>{req.spec}</p>{!!req.acceptanceCriteria?.length && <ul>{req.acceptanceCriteria.map((item, i) => <li key={i}>{item}</li>)}</ul>}</div>}
        {['clarifying', 'spec_pending'].includes(req.status) && <div className="project-spec-editor">
          <label>最终需求说明<textarea rows={4} value={spec} onChange={event => { specDirtyRef.current = true; setSpec(event.target.value) }} placeholder="留空将使用负责人最新回复或原始需求。" /></label>
          <label>验收标准（每行一条，可选）<textarea rows={3} value={criteria} onChange={event => setCriteria(event.target.value)} placeholder="功能可正常运行&#10;关键路径有测试覆盖" /></label>
          <div className="project-action-row"><button className="primary-button compact" disabled={busy || !!req.leaderTurnId} onClick={() => void run(() => client.confirmProjectSpec(req.id, spec.trim(), criteria.split('\n').map(item => item.trim()).filter(Boolean)))}>确认需求并编写整体方案</button></div>
        </div>}
      </div>
    </details>

    {['solution_planning', 'solution_pending'].includes(req.status) && <section id={`project-${req.id}-solution`} className="project-panel-section project-solution-editor">
      <div className="project-section-label"><span>整体方案文档</span><small>{req.leaderTurnId ? '负责人正在编写整体方案' : '人确认后才生成团队和任务计划'}</small></div>
      {req.solutionError && <div className="project-banner warning">{req.solutionError}</div>}
      <label>方案正文<textarea rows={12} value={solutionDocument} disabled={busy || !!req.leaderTurnId} onChange={event => setSolutionDocument(event.target.value)} placeholder="负责人将在这里给出整体方案；确认前可以修改。" /></label>
      <p className="project-muted">该文档会作为后续负责人规划、执行 Agent 和审查 Agent 的共同依据。</p>
      <div className="project-action-row"><button className="primary-button compact" disabled={busy || !!req.leaderTurnId || !solutionDocument.trim()} onClick={() => void run(() => client.confirmProjectSolution(req.id, solutionDocument.trim()))}>{req.leaderTurnId ? '负责人编写中…' : '确认整体方案并生成计划'}</button></div>
    </section>}

    {req.solutionDocument && !['solution_planning', 'solution_pending'].includes(req.status) && <section id={`project-${req.id}-solution`} className="project-panel-section project-solution-readonly">
      <div className="project-section-label"><span>整体方案文档 · v{req.solutionVersion || 0}</span><small>已确认，供后续 Agent 共同遵循</small></div>
      <div className="project-solution-document">{req.solutionDocument}</div>
    </section>}

    {req.status === 'plan_pending' && <section id={`project-${req.id}-plan`} className="project-panel-section">
      <div className="project-section-label"><span>团队与任务计划</span><small>负责人提案，确认后创建新 Agent 并开始执行</small></div>
      {req.planError && <div className="project-banner warning">计划解析失败：{req.planError}。可以手工编辑后确认，或重新解析负责人回复。<button className="secondary-button compact" type="button" disabled={busy} onClick={() => void run(() => client.retryProjectPlan(req.id))}>{busy ? '处理中…' : '重新解析计划'}</button></div>}
      <label>计划说明<textarea rows={2} value={planSummary} onChange={event => setPlanSummary(event.target.value)} placeholder="负责人对拆分方式的简要说明" /></label>
      <div className="project-team-proposal-section">
        <div className="project-team-proposal-header">
          <div className="project-section-label"><span>团队提案</span><small>确认计划后创建新 Agent</small></div>
          <div className="project-action-row">
            <button type="button" className="secondary-button compact" disabled={busy} onClick={() => addProposal('developer')}>添加开发 Agent</button>
            {missingReviewer && <button type="button" className="secondary-button compact" disabled={busy} onClick={() => addProposal('reviewer')}>添加独立审查 Agent</button>}
          </div>
        </div>
        {missingReviewer && <p className="project-warning">当前没有独立审查 Agent，负责人规划未补齐时需要在这里添加一个。</p>}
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
        </div> : <p className="project-muted">没有新增 Agent 提议，确认后将使用当前团队；缺少成员时可点击上方按钮补加。</p>}
      </div>
      <div className="project-plan-task-list">
        {draftTasks.map((task, index) => {
          const candidates = developerOptionsFor(task.repositoryId || '')
          const assigneeValue = candidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : candidates[0]?.value || ''
          return <article className="project-plan-task" key={task.id || index}>
          <div className="project-plan-task-head"><strong>{task.id || `T${index + 1}`}</strong>{!business && <select value={task.repositoryId} onChange={event => {
            const repositoryId = event.target.value
            const nextCandidates = developerOptionsFor(repositoryId)
            const assigneeAgentId = nextCandidates.some(item => item.value === task.assigneeAgentId) ? task.assigneeAgentId : nextCandidates[0]?.value || ''
            updateTask(index, { repositoryId, assigneeAgentId, worktreePath: '' })
          }}>{group.repositories.map(repo => <option key={repo.id} value={repo.id}>{repo.name || repo.id}</option>)}</select>}<select value={assigneeValue} onChange={event => updateTask(index, { assigneeAgentId: event.target.value, worktreePath: '' })} disabled={!candidates.length}>{candidates.length ? candidates.map(item => <option key={item.value} value={item.value}>{item.label}</option>) : <option value="">{business ? '暂无开发 Agent 或提案' : '该仓库暂无开发 Agent 或提案'}</option>}</select><button type="button" className="text-button danger" onClick={() => setDraftTasks(current => current.filter((_, i) => i !== index))}>移除</button></div>
          <input value={task.title} onChange={event => updateTask(index, { title: event.target.value })} placeholder="任务标题" />
          <textarea rows={2} value={task.description} onChange={event => updateTask(index, { description: event.target.value })} placeholder="实现内容和边界" />
          <input value={(task.dependsOn || []).join(', ')} onChange={event => updateTask(index, { dependsOn: event.target.value.split(',').map(item => item.trim()).filter(Boolean) })} placeholder="依赖任务 ID，逗号分隔" />
        </article>})}
      </div>
      <div className="project-action-row"><button className="secondary-button compact" type="button" onClick={() => {
        const repository = group.repositories.find(repo => developerOptionsFor(repo.id).length > 0) || group.repositories[0]
        const repositoryId = business ? '' : repository?.id || ''
        const assigneeAgentId = developerOptionsFor(repositoryId)[0]?.value || ''
        setDraftTasks(current => [...current, { ...newLocalTask(`T${current.length + 1}`, repositoryId, assigneeAgentId), workDir: business ? normalizeWorkspaceRoot(group.workspaceRoot || '') : '' }])
      }}>新增任务</button><button className="secondary-button compact" disabled={busy} onClick={() => void savePlan()}>保存计划</button><button className="primary-button compact" disabled={busy || !draftTasks.length} onClick={() => void confirmPlan()}>确认计划并开始</button></div>
    </section>}

    {!!tasks.length && req.status !== 'plan_pending' && <details id={`project-${req.id}-tasks`} className="project-panel-section project-collapsible-section" open={processOpen} onToggle={event => setProcessOpen(event.currentTarget.open)}>
      <summary>
        <div className="project-section-label"><span>任务执行</span><small>{tasks.filter(task => task.status === 'succeeded').length}/{tasks.length} 已完成{tasks.some(task => task.turnActive) ? ` · ${tasks.filter(task => task.turnActive).length} 个进行中` : ''}</small></div>
        <Icon name="chevron-down" size={15} className="project-collapsible-chevron" />
      </summary>
      <div className="project-collapsible-body">
      <div className="project-task-list">
        {tasks.map(task => {
          const exec = taskExecutionInfo(task)
          const execName = agentLabel(exec.agentId)
          return <article className={`project-task-card status-${task.status}`} key={task.id}>
          <header><div><strong>{task.id} · {task.title}</strong><div className="project-task-agent-line"><span className="project-agent-role">{exec.roleLabel}</span><span className="project-agent-name">{execName || '未分配'}</span>{exec.active && <span className="project-agent-state running">{exec.activeLabel}</span>}{exec.sessionId && exec.agentId && <button type="button" className="text-button project-open-conversation" onClick={() => openConversation(exec.agentId, exec.sessionId)}><Icon name="chat" size={12} />查看对话</button>}</div></div><span className={`project-status-pill status-${task.status}`}>{taskStatusLabel(task.status)}</span></header>
          <p>{task.description}</p>
          <div className="project-task-facts">{task.solutionVersion ? <span>方案 v{task.solutionVersion}</span> : null}{business ? <>{task.workDir && <span>工作目录 <code>{task.workDir}</code></span>}{task.outputDir && <span>输出目录 <code>{task.outputDir}</code></span>}<span>交付物 {task.deliverablePaths?.length ? task.deliverablePaths.join('、') : '未发现'}</span></> : <><span>仓库 {task.repositoryId}</span>{task.branchName && <code>{task.branchName}</code>}{task.worktreePath && <code>{task.worktreePath}</code>}{task.commitSha && <code>{task.commitSha.slice(0, 12)}</code>}</>}{task.autoRetries > 0 && <span>自动重试 {task.autoRetries}</span>}{task.reworkCount > 0 && <span>返工 {task.reworkCount}</span>}</div>
          {task.error && <p className="group-warning">{task.error}</p>}
          {task.blockedReason && <p className="project-muted">阻塞原因：{blockReasonLabel(task.blockedReason)}</p>}
          {!!task.checkResults?.length && <div className="project-checks">{task.checkResults.map((check, i) => <span key={i} className={check.passed ? 'passed' : 'failed'}>{check.name}：{check.passed ? '通过' : '失败'}</span>)}</div>}
          <footer><span>{task.leaderDecision && `负责人：${reviewDecisionLabel(task.leaderDecision)}`}{task.reviewerDecision && ` · 审查：${reviewDecisionLabel(task.reviewerDecision)}`}</span><div>{task.turnActive && <><button className="text-button" disabled={busy} onClick={() => void run(() => client.cancelProjectAttempt(req.id, task.id))}>停止尝试</button><button className="text-button danger" disabled={busy} onClick={() => void run(() => client.cancelProjectTask(req.id, task.id))}>取消任务</button></>}{['blocked', 'failed', 'stalled', 'canceled', 'retrying'].includes(task.status) && task.blockedReason !== 'review_disagreement' && !task.turnActive && <button className="text-button" disabled={busy} onClick={() => void run(() => client.retryProjectTask(req.id, task.id))}>重试任务</button>}</div></footer>
        </article>
        })}
      </div>
      </div>
    </details>}

    {req.conflict && <section id={`project-${req.id}-decisions`} className="project-panel-section project-conflict-panel">
      <div className="project-section-label"><span>合并冲突</span><small>请选择其他 Agent 修复</small></div>
      <p>仓库 <code>{req.conflict.repositoryId}</code> 合并 <code>{req.conflict.sourceBranches.join(', ')}</code> 到 <code>{req.conflict.targetBranch}</code> 时冲突。</p>
      {!!req.conflict.conflictFiles?.length && <p className="group-warning">冲突文件：{req.conflict.conflictFiles.join('、')}</p>}
      {req.conflict.fixTaskId ? <p>已指定修复任务：<code>{req.conflict.fixTaskId}</code></p> : <div className="project-action-row"><select value={fixer} onChange={event => setFixer(event.target.value)}><option value="">选择其他开发 Agent</option>{conflictFixers.map(member => <option key={member.agentId} value={member.agentId}>{member.name}</option>)}</select><button className="primary-button compact" disabled={busy || !fixer} onClick={() => void run(() => client.assignProjectConflictFixer(req.id, fixer))}>指定修复</button></div>}
    </section>}

    {disagreementTask && <section id={`project-${req.id}-disagreement`} className="project-panel-section project-conflict-panel">
      <div className="project-section-label"><span>审查分歧</span><small>负责人和独立审查意见不一致时由你裁决</small></div>
      <p>任务 <strong>{disagreementTask.id}</strong>：负责人 {reviewDecisionLabel(disagreementTask.leaderDecision || '未完成')}，独立审查 {reviewDecisionLabel(disagreementTask.reviewerDecision || '未完成')}。</p>
      {disagreementTask.leaderNotes && <blockquote>负责人：{disagreementTask.leaderNotes}</blockquote>}
      {disagreementTask.reviewerNotes && <blockquote>独立审查：{disagreementTask.reviewerNotes}</blockquote>}
      <input value={disagreementNotes} onChange={event => setDisagreementNotes(event.target.value)} placeholder="裁决说明（可选）" />
      <div className="project-action-row"><button className="primary-button compact" disabled={busy} onClick={() => void run(() => client.resolveProjectDisagreement(req.id, disagreementTask.id, 'approve', disagreementNotes))}>通过</button><button className="secondary-button compact" disabled={busy} onClick={() => void run(() => client.resolveProjectDisagreement(req.id, disagreementTask.id, 'rework', disagreementNotes))}>要求返工</button></div>
    </section>}

    {(!!deployments.length || req.status === 'verifying') && <section id={`project-${req.id}-verify`} className="project-panel-section">
      <div className="project-section-label"><span>{req.status === 'verifying' && !deployments.length ? '人工验证' : '部署记录'}</span><small>{req.status === 'verifying' ? (business ? '请通过 Runner 查看任务输出目录中的交付物' : '请进行人工功能验证') : ''}</small></div>
      {!business && !!deployments.length && <div className="project-deployment-list">{deployments.map(deploy => <div key={deploy.id}><span className={`project-status-pill status-${deploy.status}`}>{deploy.status}</span><strong>{deploy.environmentName || deploy.environmentId}</strong><code>{deploy.repositoryId} · {deploy.branch} · {(deploy.commitSha || '').slice(0, 12)}</code>{deploy.url ? <a href={deploy.url} target="_blank" rel="noreferrer">打开验证环境</a> : <span>{deploy.error}</span>}</div>)}</div>}
      {business && req.status === 'verifying' && <div className="project-deployment-list">{tasks.map(task => <div key={task.id}><span className="project-status-pill status-ready">交付物</span><strong>{task.id}</strong><code>{task.outputDir || '未分配输出目录'}</code><span>{task.deliverablePaths?.length ? task.deliverablePaths.join('、') : '未发现输出文件'}</span></div>)}</div>}
      {!business && req.status === 'verifying' && !deployments.length && <div className="project-deployment-list">{Object.entries(req.verifyBranches || {}).map(([repoId, branch]) => <div key={repoId}><span className="project-status-pill status-ready">验证分支</span><strong>{repoId}</strong><code>{branch} · {(req.verifyCommits?.[repoId] || '').slice(0, 12)}</code></div>)}</div>}
      {req.status === 'verifying' && <div className="project-verify-box"><label>验证说明<textarea rows={2} value={verifyNotes} onChange={event => setVerifyNotes(event.target.value)} placeholder="记录实际功能验证结果" /></label><label>失败项（每行一条，驳回时填写）<textarea rows={2} value={failedItems} onChange={event => setFailedItems(event.target.value)} /></label><div className="project-action-row"><button className="primary-button compact" disabled={busy} onClick={() => void run(() => client.verifyProjectRequirement(req.id, true, verifyNotes, []))}>验收通过</button><button className="secondary-button compact" disabled={busy} onClick={() => void run(() => client.verifyProjectRequirement(req.id, false, verifyNotes, failedItems.split('\n').map(item => item.trim()).filter(Boolean)))}>驳回返工</button></div></div>}
    </section>}

    <section id={`project-${req.id}-messages`} className="project-panel-section">
      <div className="project-message-head">
        <div className="project-section-label"><span>协作消息</span><small>全部消息持久化并归属当前需求</small></div>
        <label className="project-message-search">
          <Icon name="search" size={13} />
          <input
            value={messageSearch}
            onChange={event => setMessageSearch(event.target.value)}
            onKeyDown={event => { if (event.key === 'Escape') setMessageSearch('') }}
            placeholder="搜索协作消息…"
            aria-label="搜索协作消息"
          />
          {messageSearch && <button type="button" onClick={() => setMessageSearch('')} aria-label="清除消息搜索" title="清除消息搜索"><Icon name="close" size={12} /></button>}
        </label>
      </div>
      <div className="project-message-list">
        {filteredMessages.map(item => <article className={`project-message from-${item.fromRole}`} key={item.id}><header><strong>{workerRole(item.fromRole)}{item.fromAgentId ? ` · ${agentLabel(item.fromAgentId)}` : ''}</strong><span>{item.toAgentId ? `→ ${agentLabel(item.toAgentId)}` : item.toRole ? `→ ${workerRole(item.toRole)}` : ''}</span><time>{item.createdAt ? new Date(item.createdAt).toLocaleTimeString('zh-CN') : ''}</time></header><p>{item.content}</p></article>)}
        {!filteredMessages.length && <p className="project-muted">{messageSearch ? '没有匹配的协作消息。' : '还没有消息。'}</p>}
      </div>
      {['clarifying', 'spec_pending'].includes(req.status) && <div className="project-message-composer"><textarea rows={2} value={message} onChange={event => setMessage(event.target.value)} onKeyDown={event => {
        if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return
        event.preventDefault()
        void sendProjectMessage()
      }} placeholder="向负责人补充需求、约束或回答问题…" /><button className="primary-button compact" disabled={busy || !message.trim()} onClick={() => void sendProjectMessage()}>发送给负责人</button></div>}
    </section>

    {confirmCancel && <ConfirmDialog title="取消需求" message={`确认取消需求「${req.title}」？`} detail={business ? '将停止负责人、执行 Agent 和后续审查。已写入任务输出目录的文件会保留。' : '将停止负责人、开发 Agent、后续审查/合并/部署。已推送分支会保留用于审计。'} confirmLabel="取消需求" onClose={() => setConfirmCancel(false)} onConfirm={async () => { onChanged(await client.cancelProjectRequirement(req.id)) }} />}
  </section>
}
