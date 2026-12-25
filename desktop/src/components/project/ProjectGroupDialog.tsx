import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import type { Agent, AgentType, QuickAgentInput } from '../../types'
import type { HubClient } from '../../lib/api'
import {
  defaultDeveloperWorkspaceRoot,
  defaultProjectSubpath,
  joinWorkspacePath,
  nextAvailableProjectSubpath,
  normalizeProjectSubpath,
  normalizeWorkspaceRoot,
  roleLabel,
  splitWorktreePath,
  validateProjectGroup,
  validateProjectSubpath,
  type ProjectGroup,
  type ProjectGroupConfig,
  type ProjectMember,
  type ProjectRepository,
  type RepoBinding,
} from '../../lib/projectGroups'
import { AGENT_PRESETS, buildNativeConfig, defaultQuickAgent, presetFor, validateQuickAgent } from '../../lib/agentPresets'
import { useAgentModels } from '../../lib/agentModels'
import { supportsThinking, withCurrentThinking } from '../../lib/thinkingModes'
import { useAppStore } from '../../store/useAppStore'
import { Icon } from '../Icon'
import { Modal } from '../Modal'
import { pickDirectory } from '../../lib/tauri'

type RepositorySource = 'remote' | 'local'
type AgentSourceMode = 'existing' | 'create'

interface AgentOption {
  id: string
  name: string
  type?: string
  status?: string
}

interface DeveloperAssignmentDraft {
  key: string
  agentId: string
  agentMode: AgentSourceMode
  agentDraft?: QuickAgentInput
  repositoryId: string
  workspaceRoot: string
  projectSubpath: string
}

interface InlineAgentCreateFieldsProps {
  input: QuickAgentInput
  runnerAvailable: boolean
  onChange: (patch: Partial<QuickAgentInput>) => void
}

export function InlineAgentCreateFields({ input, runnerAvailable, onChange }: InlineAgentCreateFieldsProps) {
  const preset = presetFor(input.type)
  const listID = useId()
  const discoveryConfig = useMemo(
    () => buildNativeConfig({ ...input, model: '' }),
    [input.type, input.binary, input.workdir, input.provider, input.thinking, input.permission, input.approvalPolicy, input.argsText],
  )
  const { models, loading, error, refresh } = useAgentModels(input.type, discoveryConfig, runnerAvailable)
  const supportsAiApproval = input.type === 'codex' || input.type === 'claudecode'
  const thinkingChoices = withCurrentThinking(input.type, input.thinking)

  const changeType = (type: AgentType) => {
    const nextPreset = presetFor(type)
    onChange({
      type,
      binary: nextPreset.defaultBinary,
      model: '',
      approvalPolicy: type === 'pi' ? 'never' : input.approvalPolicy === 'ai' && !(type === 'codex' || type === 'claudecode') ? 'ask' : input.approvalPolicy || 'ask',
    })
  }

  return <div className="project-agent-create-panel">
    <div className="project-form-grid project-form-grid-3">
      <label>名称<input value={input.name} onChange={event => onChange({ name: event.target.value })} placeholder="例如 obs-pdp-dev" /></label>
      <label>类型<select value={input.type} onChange={event => changeType(event.target.value as AgentType)}>{AGENT_PRESETS.map(item => <option key={item.type} value={item.type}>{item.label}</option>)}</select></label>
      <label>审批策略<select value={input.approvalPolicy} onChange={event => onChange({ approvalPolicy: event.target.value as QuickAgentInput['approvalPolicy'] })}>
        <option value="ask" disabled={input.type === 'pi'}>请求批准</option>
        <option value="ai" disabled={!supportsAiApproval}>AI 协助批准</option>
        <option value="never">完全访问</option>
      </select></label>
    </div>
    <div className="project-form-grid project-form-grid-3">
      <label>Binary<input value={input.binary} onChange={event => onChange({ binary: event.target.value })} placeholder={preset.defaultBinary || '/path/to/agent'} /></label>
      <label>模型
        <div className="project-model-picker">
          <input list={listID} value={input.model} onChange={event => onChange({ model: event.target.value })} placeholder={models.length ? '从 Runner 列表选择或手工填写' : 'Runner 列表不可用时手工填写'} />
          <button type="button" className="text-button" onClick={refresh} disabled={loading || !runnerAvailable}>{loading ? '读取中…' : '刷新'}</button>
        </div>
        <datalist id={listID}>{models.map(model => <option key={model.value} value={model.value}>{model.label || model.value}</option>)}</datalist>
        <small>{!runnerAvailable ? 'Runner 未就绪，可手工填写模型。' : error ? `模型列表读取失败：${error}。可直接手工填写。` : models.length ? `已从 Runner 读取 ${models.length} 个模型。` : 'Runner 未返回模型列表，可手工填写。'}</small>
      </label>
      <label>工作目录<input value={input.workdir} onChange={event => onChange({ workdir: event.target.value })} placeholder="/work/projects/agent" /></label>
    </div>
    {supportsThinking(input.type) && <div className={input.type === 'pi' || input.type === 'omp' ? 'project-form-grid project-form-grid-2' : ''}>
      {(input.type === 'pi' || input.type === 'omp') && <label>Provider<input value={input.provider} onChange={event => onChange({ provider: event.target.value })} /></label>}
      <label>思考模式<select value={input.thinking} onChange={event => onChange({ thinking: event.target.value })}>
        {thinkingChoices.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
      </select></label>
    </div>}
    <label>描述<input value={input.description} onChange={event => onChange({ description: event.target.value })} placeholder="这个 Agent 负责什么？" /></label>
  </div>
}

function agentNameSlug(value: string) {
  const slug = value.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32)
  return slug || 'project'
}

let assignmentSequence = 0
let repositorySequence = 0

function nextAssignmentKey() {
  assignmentSequence += 1
  return `developer-assignment-${assignmentSequence}`
}

function nextRepositoryID() {
  repositorySequence += 1
  return `repo-${Date.now()}-${repositorySequence}`
}

function newDeveloperAssignment(overrides: Partial<DeveloperAssignmentDraft> = {}): DeveloperAssignmentDraft {
  return {
    key: nextAssignmentKey(),
    agentId: '',
    agentMode: 'existing',
    repositoryId: '',
    workspaceRoot: '',
    projectSubpath: '',
    ...overrides,
  }
}

function defaultGroupConfig(): ProjectGroupConfig {
  return {
    name: '',
    description: '',
    projectType: 'software',
    repositories: [{ id: 'repo-1', name: '', remoteUrl: '', localPath: '', defaultBranch: 'main', integrationBranch: 'main' }],
    members: [],
  }
}

function loadDeveloperAssignments(group?: ProjectGroup) {
  if (!group) return []
  const assignments: DeveloperAssignmentDraft[] = []
  for (const member of group.members.filter(item => item.role === 'developer')) {
    const bindings = member.repositories?.length
      ? member.repositories
      : [{ repositoryId: '', worktreePath: '' }]
    for (const binding of bindings) {
      const legacyPath = splitWorktreePath(binding.worktreePath || '')
      assignments.push(newDeveloperAssignment({
        agentId: member.agentId,
        repositoryId: binding.repositoryId || '',
        workspaceRoot: normalizeWorkspaceRoot(binding.workspaceRoot || '') || legacyPath.workspaceRoot,
        projectSubpath: (binding.projectSubpath || '').trim() || legacyPath.projectSubpath,
      }))
    }
  }
  return assignments
}

export function ProjectGroupDialog({ client, group, onClose, onSaved }: { client: HubClient; group?: ProjectGroup; onClose: () => void; onSaved: (group: ProjectGroup) => void }) {
  const { mode, runnerService, quickStart } = useAppStore(useShallow((state) => ({
    mode: state.mode,
    runnerService: state.runnerService,
    quickStart: state.quickStart,
  })))
  const runnerAvailable = mode === 'local' || Boolean(runnerService)
  const [workspaceRoot, setWorkspaceRoot] = useState(() => normalizeWorkspaceRoot(group?.workspaceRoot || ''))
  const lastGroupWorkspaceRootRef = useRef(normalizeWorkspaceRoot(group?.workspaceRoot || ''))
  const [config, setConfig] = useState<ProjectGroupConfig>(() => group ? {
    name: group.name,
    description: group.description,
    projectType: group.projectType || 'software',
    repositories: group.repositories.map(repo => ({
      ...repo,
      remoteUrl: repo.remoteUrl || '',
      localPath: repo.localPath || '',
    })),
    members: group.members,
  } : defaultGroupConfig())
  const business = config.projectType === 'business'
  const [leaderAgentId, setLeaderAgentId] = useState(() => group?.members.find(member => member.role === 'leader')?.agentId || '')
  const [leaderMode, setLeaderMode] = useState<AgentSourceMode>('existing')
  const [leaderDraft, setLeaderDraft] = useState<QuickAgentInput | null>(null)
  const [reviewerAgentId, setReviewerAgentId] = useState(() => group?.members.find(member => member.role === 'reviewer')?.agentId || '')
  const [reviewerMode, setReviewerMode] = useState<AgentSourceMode>('existing')
  const [reviewerDraft, setReviewerDraft] = useState<QuickAgentInput | null>(null)
  const [developerAssignments, setDeveloperAssignments] = useState<DeveloperAssignmentDraft[]>(() => loadDeveloperAssignments(group))
  const [agents, setAgents] = useState<Agent[]>([])
  const [repositoryModes, setRepositoryModes] = useState<Record<string, RepositorySource>>(() => Object.fromEntries((group?.repositories || []).map(repo => [repo.id, repo.localPath && !repo.remoteUrl ? 'local' : 'remote'])))
  const [ready, setReady] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    void client.listAgents({ limit: 200 }).then(page => {
      if (active) { setAgents(page.items || []); setReady(true) }
    }).catch(e => { if (active) setError(String(e)) })
    return () => { active = false }
  }, [client])

  const agentOptions = useMemo(() => {
    const byId = new Map<string, AgentOption>()
    for (const agent of agents) {
      byId.set(agent.id, { id: agent.id, name: agent.name, type: agent.type, status: agent.status })
    }
    for (const member of group?.members || []) {
      if (!byId.has(member.agentId)) byId.set(member.agentId, { id: member.agentId, name: member.name })
    }
    return Array.from(byId.values())
  }, [agents, group])

  const agentName = (agentId: string) => agentOptions.find(agent => agent.id === agentId)?.name || agentId
  const repositoryByID = useMemo(() => new Map(config.repositories.map(repo => [repo.id, repo])), [config.repositories])

  const nextAgentName = (role: 'leader' | 'reviewer' | 'developer') => {
    const base = `${agentNameSlug(config.name || group?.name || 'project')}-${role === 'developer' ? 'dev' : role}`
    const names = new Set([
      ...agentOptions.map(agent => agent.name),
      leaderDraft?.name || '',
      reviewerDraft?.name || '',
      ...developerAssignments.map(item => item.agentDraft?.name || ''),
    ].filter(Boolean))
    if (!names.has(base)) return base
    for (let i = 2; i < 100; i += 1) {
      const candidate = `${base}-${i}`
      if (!names.has(candidate)) return candidate
    }
    return `${base}-${Date.now().toString(36)}`
  }

  const makeAgentDraft = (role: 'leader' | 'reviewer' | 'developer', workdir = ''): QuickAgentInput => ({
    ...defaultQuickAgent('codex'),
    name: nextAgentName(role),
    description: role === 'leader'
      ? '负责需求澄清、任务拆解、派发、审查和汇总。'
      : role === 'reviewer'
        ? '独立审查，只与负责人沟通，可以要求返工。'
        : business ? '负责业务任务执行，并将交付文件写入任务输出目录。' : '负责指定仓库的开发任务。',
    workdir: workdir || workspaceRoot,
  })

  const updateDraftWorkdir = (draft: QuickAgentInput | null, value: string, previousDefault: string) => {
    if (!draft) return draft
    const draftRoot = normalizeWorkspaceRoot(draft.workdir)
    return draftRoot === '' || draftRoot === previousDefault ? { ...draft, workdir: value } : draft
  }

  const setLeaderSourceMode = (next: AgentSourceMode) => {
    setLeaderMode(next)
    if (next === 'create' && !leaderDraft) setLeaderDraft(makeAgentDraft('leader'))
  }

  const setReviewerSourceMode = (next: AgentSourceMode) => {
    setReviewerMode(next)
    if (next === 'create' && !reviewerDraft) setReviewerDraft(makeAgentDraft('reviewer'))
  }

  const setAssignmentSourceMode = (key: string, next: AgentSourceMode) => {
    setDeveloperAssignments(current => current.map(item => item.key === key
      ? { ...item, agentMode: next, agentDraft: next === 'create' ? item.agentDraft || makeAgentDraft('developer', item.workspaceRoot) : item.agentDraft }
      : item))
  }

  const updateAssignmentDraft = (key: string, patch: Partial<QuickAgentInput>) => {
    setDeveloperAssignments(current => current.map(item => item.key === key && item.agentDraft
      ? { ...item, agentDraft: { ...item.agentDraft, ...patch } }
      : item))
  }

  const updateRepository = (index: number, patch: Partial<ProjectRepository>) => {
    const current = config.repositories[index]
    const next = { ...current, ...patch }
    const oldDefault = defaultProjectSubpath(current.name, current.id)
    const nextDefault = defaultProjectSubpath(next.name, next.id)
    setConfig(state => ({ ...state, repositories: state.repositories.map((repo, i) => i === index ? { ...repo, ...patch } : repo) }))
    if (patch.name !== undefined && oldDefault !== nextDefault) {
      setDeveloperAssignments(items => items.map(item => item.repositoryId === current.id && (!item.projectSubpath.trim() || item.projectSubpath === oldDefault)
        ? { ...item, projectSubpath: nextDefault }
        : item))
    }
  }

  const addRepository = () => {
    const id = nextRepositoryID()
    setConfig(current => ({
      ...current,
      repositories: [...current.repositories, { id, name: '', remoteUrl: '', localPath: '', defaultBranch: 'main', integrationBranch: 'main' }],
    }))
    setRepositoryModes(current => ({ ...current, [id]: 'remote' }))
  }

  const removeRepository = (index: number) => {
    const removed = config.repositories[index]
    if (!removed) return
    setConfig(current => ({ ...current, repositories: current.repositories.filter((_, i) => i !== index) }))
    setDeveloperAssignments(current => current.filter(item => item.repositoryId !== removed.id))
    setRepositoryModes(current => Object.fromEntries(Object.entries(current).filter(([key]) => key !== removed.id)))
  }

  const setRepositoryMode = (index: number, mode: RepositorySource) => {
    const repo = config.repositories[index]
    setRepositoryModes(current => ({ ...current, [repo.id]: mode }))
    updateRepository(index, mode === 'local'
      ? { localPath: repo.localPath || '', remoteUrl: '' }
      : { remoteUrl: repo.remoteUrl || '', localPath: '' })
  }

  const chooseRepositoryPath = async (index: number) => {
    try {
      const picked = await pickDirectory()
      if (picked) updateRepository(index, { localPath: picked, name: config.repositories[index].name || picked.split(/[\\/]/).filter(Boolean).pop() || '' })
    } catch (e) { setError(String(e)) }
  }

  const updateGroupWorkspaceRoot = (value: string) => {
    const previousDefault = lastGroupWorkspaceRootRef.current
    const nextDefault = normalizeWorkspaceRoot(value)
    setWorkspaceRoot(value)
    if (!nextDefault) return
    lastGroupWorkspaceRootRef.current = nextDefault
    setLeaderDraft(current => updateDraftWorkdir(current, value, previousDefault))
    setReviewerDraft(current => updateDraftWorkdir(current, value, previousDefault))
    setDeveloperAssignments(current => current.map(item => {
      const itemRoot = normalizeWorkspaceRoot(item.workspaceRoot)
      return {
        ...item,
        workspaceRoot: itemRoot === '' || itemRoot === previousDefault ? value : item.workspaceRoot,
        agentDraft: updateDraftWorkdir(item.agentDraft || null, value, previousDefault) || undefined,
      }
    }))
  }

  const chooseGroupWorkspaceRoot = async () => {
    try {
      const picked = await pickDirectory()
      if (picked) updateGroupWorkspaceRoot(picked)
    } catch (e) { setError(String(e)) }
  }

  const updateWorkspaceRoot = (key: string, value: string) => {
    setDeveloperAssignments(current => {
      const target = current.find(item => item.key === key)
      if (!target) return current
      return current.map(item => item.key === key || (target.agentId !== '' && item.agentId === target.agentId)
        ? { ...item, workspaceRoot: value }
        : item)
    })
  }

  const chooseWorkspaceRoot = async (key: string) => {
    try {
      const picked = await pickDirectory()
      if (picked) updateWorkspaceRoot(key, picked)
    } catch (e) { setError(String(e)) }
  }

  const setAssignmentAgent = (key: string, agentId: string) => {
    setDeveloperAssignments(current => {
      const existingRoot = current.find(item => item.key !== key && item.agentId === agentId && item.workspaceRoot.trim())?.workspaceRoot
      const nextRoot = existingRoot || defaultDeveloperWorkspaceRoot(lastGroupWorkspaceRootRef.current, agentId)
      return current.map(item => item.key === key ? { ...item, agentId, workspaceRoot: nextRoot } : item)
    })
  }

  const setAssignmentRepository = (key: string, repositoryId: string) => {
    setDeveloperAssignments(current => {
      const target = current.find(item => item.key === key)
      const oldRepository = target ? repositoryByID.get(target.repositoryId) : undefined
      const nextRepository = repositoryByID.get(repositoryId)
      const oldDefault = oldRepository ? defaultProjectSubpath(oldRepository.name, oldRepository.id) : ''
      const nextDefault = nextRepository ? defaultProjectSubpath(nextRepository.name, nextRepository.id) : ''
      const used = current.filter(item => item.key !== key && item.repositoryId === repositoryId).map(item => normalizeProjectSubpath(item.projectSubpath)).filter(Boolean)
      const uniqueDefault = nextAvailableProjectSubpath(nextDefault, used)
      return current.map(item => item.key === key
        ? {
            ...item,
            repositoryId,
            projectSubpath: !item.projectSubpath.trim() || item.projectSubpath === oldDefault ? uniqueDefault : item.projectSubpath,
          }
        : item)
    })
  }

  const setAssignmentSubpath = (key: string, projectSubpath: string) => {
    setDeveloperAssignments(current => current.map(item => item.key === key ? { ...item, projectSubpath } : item))
  }

  const addDeveloperAssignment = (sameAgentKey?: string) => {
    setDeveloperAssignments(current => {
      const source = sameAgentKey ? current.find(item => item.key === sameAgentKey) : undefined
      const agentId = source?.agentId || ''
      const usedRepositories = new Set(current.filter(item => item.agentId === agentId && agentId !== '').map(item => item.repositoryId))
      const repository = config.repositories.find(repo => !usedRepositories.has(repo.id)) || config.repositories[0]
      const groupDefault = normalizeWorkspaceRoot(lastGroupWorkspaceRootRef.current)
      const workspaceRoot = agentId
        ? current.find(item => item.agentId === agentId && item.workspaceRoot.trim())?.workspaceRoot || defaultDeveloperWorkspaceRoot(groupDefault, agentId)
        : groupDefault
      const usedSubpaths = current.filter(item => item.repositoryId === (repository?.id || '')).map(item => normalizeProjectSubpath(item.projectSubpath)).filter(Boolean)
      const defaultSubpath = repository ? defaultProjectSubpath(repository.name, repository.id) : ''
      return [...current, newDeveloperAssignment({
        agentId,
        repositoryId: repository?.id || '',
        workspaceRoot,
        projectSubpath: nextAvailableProjectSubpath(defaultSubpath, usedSubpaths),
      })]
    })
  }

  const removeDeveloperAssignment = (key: string) => {
    setDeveloperAssignments(current => current.filter(item => item.key !== key))
  }

  const buildBinding = (assignment: DeveloperAssignmentDraft, workspaceRootOverride = ''): RepoBinding => {
    const workspaceRoot = normalizeWorkspaceRoot(workspaceRootOverride || assignment.workspaceRoot)
    const projectSubpath = normalizeProjectSubpath(assignment.projectSubpath)
    return {
      repositoryId: assignment.repositoryId,
      workspaceRoot,
      projectSubpath,
      worktreePath: joinWorkspacePath(workspaceRoot, projectSubpath),
    }
  }

  const save = async () => {
    if ((leaderMode === 'create' && !leaderDraft) || (reviewerMode === 'create' && !reviewerDraft) || developerAssignments.some(item => item.agentMode === 'create' && !item.agentDraft)) {
      setError('请补全新建 Agent 的配置。')
      return
    }
    const createDrafts = [
      leaderMode === 'create' ? leaderDraft : null,
      reviewerMode === 'create' ? reviewerDraft : null,
      ...developerAssignments.filter(item => item.agentMode === 'create').map(item => item.agentDraft || null),
    ].filter((draft): draft is QuickAgentInput => draft !== null)
    if ((leaderMode === 'create' || reviewerMode === 'create' || developerAssignments.some(item => item.agentMode === 'create')) && !workspaceRoot.trim()) {
      setError('请先填写项目统一工作目录。')
      return
    }
    for (const draft of createDrafts) {
      const invalid = validateQuickAgent(draft)
      if (invalid) { setError(invalid); return }
    }

    const placeholderMembers: ProjectMember[] = []
    if (leaderMode === 'create' || leaderAgentId) {
      placeholderMembers.push({ agentId: leaderMode === 'create' ? 'pending-leader' : leaderAgentId, name: leaderMode === 'create' ? leaderDraft?.name || 'leader' : agentName(leaderAgentId), role: 'leader' })
    }
    for (const assignment of developerAssignments) {
      const empty = business
        ? assignment.agentMode === 'existing' && !assignment.agentId
        : assignment.agentMode === 'existing' && !assignment.agentId && !assignment.repositoryId && !assignment.workspaceRoot.trim() && !assignment.projectSubpath.trim()
      if (empty) continue
      const root = assignment.agentMode === 'create' ? assignment.agentDraft?.workdir || assignment.workspaceRoot : assignment.workspaceRoot
      placeholderMembers.push({
        agentId: assignment.agentMode === 'create' ? `pending-${assignment.key}` : assignment.agentId,
        name: assignment.agentMode === 'create' ? assignment.agentDraft?.name || 'developer' : agentName(assignment.agentId),
        role: 'developer',
        repositories: business ? undefined : [buildBinding(assignment, root)],
      })
    }
    if (reviewerMode === 'create' || reviewerAgentId) {
      placeholderMembers.push({ agentId: reviewerMode === 'create' ? 'pending-reviewer' : reviewerAgentId, name: reviewerMode === 'create' ? reviewerDraft?.name || 'reviewer' : agentName(reviewerAgentId), role: 'reviewer' })
    }
    const draftPayload: ProjectGroupConfig = {
      ...config,
      workspaceRoot: normalizeWorkspaceRoot(workspaceRoot),
      repositories: business ? [] : config.repositories,
      members: placeholderMembers,
      environments: [],
      name: config.name.trim(),
      description: config.description.trim(),
    }
    const draftInvalid = validateProjectGroup(draftPayload)
    if (draftInvalid) { setError(draftInvalid); return }

    setBusy(true); setError('')
    try {
      const createAgent = async (draft: QuickAgentInput) => {
        const created = await quickStart(draft, { keepPage: true })
        setAgents(current => current.some(item => item.id === created.id) ? current.map(item => item.id === created.id ? created : item) : [...current, created])
        return created
      }

      let finalLeaderId = leaderAgentId
      let finalLeaderName = agentName(leaderAgentId)
      if (leaderMode === 'create') {
        const created = await createAgent(leaderDraft!)
        finalLeaderId = created.id
        finalLeaderName = created.name
        setLeaderAgentId(created.id)
        setLeaderMode('existing')
      }

      let finalReviewerId = reviewerAgentId
      let finalReviewerName = agentName(reviewerAgentId)
      if (reviewerMode === 'create') {
        const created = await createAgent(reviewerDraft!)
        finalReviewerId = created.id
        finalReviewerName = created.name
        setReviewerAgentId(created.id)
        setReviewerMode('existing')
      }

      const members: ProjectMember[] = []
      if (finalLeaderId) members.push({ agentId: finalLeaderId, name: finalLeaderName, role: 'leader' })
      for (const assignment of developerAssignments) {
        const empty = assignment.agentMode === 'existing' && !assignment.agentId && !assignment.repositoryId && !assignment.workspaceRoot.trim() && !assignment.projectSubpath.trim()
        if (empty) continue
        let agentId = assignment.agentId
        let name = agentName(agentId)
        let root = assignment.workspaceRoot
        if (assignment.agentMode === 'create') {
          const created = await createAgent(assignment.agentDraft!)
          agentId = created.id
          name = created.name
          const nativeWorkdir = typeof created.conn?.native?.workdir === 'string' ? created.conn.native.workdir : ''
          root = nativeWorkdir || assignment.agentDraft?.workdir || assignment.workspaceRoot
          setDeveloperAssignments(current => current.map(item => item.key === assignment.key
            ? { ...item, agentId: created.id, agentMode: 'existing', workspaceRoot: root }
            : item))
        }
        if (!agentId) { setError('开发成员必须选择已有 Agent 或新建开发 Agent。'); return }
        members.push({ agentId, name, role: 'developer', repositories: [buildBinding(assignment, root)] })
      }
      if (finalReviewerId) members.push({ agentId: finalReviewerId, name: finalReviewerName, role: 'reviewer' })

      const payload: ProjectGroupConfig = {
        ...config,
        workspaceRoot: normalizeWorkspaceRoot(workspaceRoot),
        repositories: business ? [] : config.repositories,
        members,
        environments: [],
        name: config.name.trim(),
        description: config.description.trim(),
      }
      const invalid = validateProjectGroup(payload)
      if (invalid) { setError(invalid); return }
      const saved = group ? await client.updateProjectGroup(group, payload) : await client.createProjectGroup(payload)
      onSaved(saved)
    } catch (e) { setError(String(e)) } finally { setBusy(false) }
  }

  const renderAgentOptions = () => agentOptions.map(agent => (
    <option key={agent.id} value={agent.id}>
      {agent.name}{agent.type ? ` · ${agent.type}` : ''}{agent.status ? ` · ${agent.status === 'online' ? '在线' : '离线'}` : ''}
    </option>
  ))

  return <>
    <Modal title={group ? '编辑项目组' : '创建项目组'} subtitle={business ? '配置业务工作目录、团队成员和任务输出方式。' : '配置项目使用的仓库、团队成员和工作目录。'} onClose={() => { if (!busy) onClose() }} wide>
    <form className="project-dialog-form" onSubmit={event => { event.preventDefault(); void save() }}>
      <section className="project-dialog-section">
        <div className="project-section-heading"><span>01</span><div><h3>项目信息</h3><p>填写项目组名称和用途说明。</p></div></div>
        <div className="project-form-grid project-form-grid-2">
          <label>项目类型
            <select aria-label="项目类型" value={config.projectType || 'software'} onChange={event => setConfig({ ...config, projectType: event.target.value as 'software' | 'business' })}>
              <option value="software">软件开发</option>
              <option value="business">业务任务</option>
            </select>
          </label>
          <label>项目组名称<input required value={config.name} onChange={event => setConfig({ ...config, name: event.target.value })} placeholder="例如：认证平台项目组" /></label>
          <label>说明<input value={config.description} onChange={event => setConfig({ ...config, description: event.target.value })} placeholder="项目目标与协作范围" /></label>
        </div>
      </section>

      {!business && (
        <section className="project-dialog-section">
          <div className="project-section-heading project-section-with-action"><span>02</span><div><h3>仓库</h3><p>添加项目使用的 Git 仓库，支持远程地址或本地路径。</p></div><button type="button" className="secondary-button compact" onClick={addRepository}><Icon name="plus" size={13} />新增仓库</button></div>
          <div className="project-repository-editor-list">
            {config.repositories.map((repo, index) => {
              const source = repositoryModes[repo.id] || (repo.localPath && !repo.remoteUrl ? 'local' : 'remote')
              return <div className="project-repository-editor" key={repo.id}>
              <div className="project-source-toggle" role="group" aria-label={`${repo.name || '仓库'}来源`}>
                <button type="button" className={source === 'remote' ? 'active' : ''} aria-pressed={source === 'remote'} onClick={() => setRepositoryMode(index, 'remote')}>远程地址</button>
                <button type="button" className={source === 'local' ? 'active' : ''} aria-pressed={source === 'local'} onClick={() => setRepositoryMode(index, 'local')}>本地路径</button>
              </div>
              <div className="project-form-grid project-form-grid-4">
                <label>仓库名称<input required value={repo.name} onChange={event => updateRepository(index, { name: event.target.value })} placeholder="backend" /></label>
                {source === 'remote'
                  ? <label className="project-field-wide">远程地址<input required value={repo.remoteUrl || ''} onChange={event => updateRepository(index, { remoteUrl: event.target.value })} placeholder="git@github.com:org/repo.git" /></label>
                  : <div className="project-field-wide project-path-picker"><label>本地路径<input required value={repo.localPath || ''} onChange={event => updateRepository(index, { localPath: event.target.value })} placeholder="/path/to/local/repo" /></label><button type="button" className="secondary-button compact" onClick={() => void chooseRepositoryPath(index)}><Icon name="folder" size={13} />选择目录</button></div>}
                <label>默认分支<input value={repo.defaultBranch} onChange={event => updateRepository(index, { defaultBranch: event.target.value })} /></label>
                <label>集成分支<input value={repo.integrationBranch} onChange={event => updateRepository(index, { integrationBranch: event.target.value })} /></label>
              </div>
              {config.repositories.length > 1 && <button type="button" className="text-button danger" onClick={() => removeRepository(index)}>移除仓库</button>}
            </div>})}
          </div>
        </section>
      )}

      <section className="project-dialog-section">
        <div className="project-section-heading project-section-with-action">
          <span>{business ? '02' : '03'}</span>
          <div><h3>{business ? '成员' : '成员与工作目录'}</h3><p>{business ? '业务任务侧选择一个或多个执行 Agent；同一 Agent 的任务串行执行。' : '每个开发 Agent 只负责一个仓库；需要负责多个仓库时，可添加多个成员条目。'}</p></div>
          <button type="button" className="secondary-button compact" onClick={() => addDeveloperAssignment()}><Icon name="plus" size={13} />添加开发 Agent</button>
        </div>
        {!ready && <p className="project-muted">正在读取可用 Agent…</p>}

        <div className="project-workspace-default">
          <div className="project-workspace-default-copy">
            <strong>{business ? '业务工作目录' : '统一工作目录'}</strong>
            <small>{business ? 'Runner 可访问；作为只读输入资料，任务输出写入各自输出目录。' : '新建 Agent 时默认使用此目录，仍可按 Agent 单独修改。'}</small>
          </div>
          <div className="project-path-picker">
            <input aria-label={business ? '业务工作目录' : '项目统一工作目录'} value={workspaceRoot} onChange={event => updateGroupWorkspaceRoot(event.target.value)} placeholder={business ? '/data/business' : '/work/projects'} />
            <button type="button" className="icon-button" aria-label={business ? '选择业务工作目录' : '选择项目统一工作目录'} onClick={() => void chooseGroupWorkspaceRoot()}><Icon name="folder" size={14} /></button>
          </div>
        </div>

        <div className={`project-role-grid ${leaderMode === 'create' || reviewerMode === 'create' ? 'has-create' : ''}`}>
          <div className="project-role-card">
            <div className="project-role-card-head"><strong>{roleLabel('leader')}</strong><span>1 位</span></div>
            <label>负责人
              <select aria-label="负责人创建方式" value={leaderMode} onChange={event => setLeaderSourceMode(event.target.value as AgentSourceMode)}>
                <option value="existing">选择已有 Agent</option>
                <option value="create">新建负责人</option>
              </select>
            </label>
            {leaderMode === 'existing'
              ? <select aria-label="项目负责人" value={leaderAgentId} onChange={event => setLeaderAgentId(event.target.value)}>
                  <option value="">选择负责人 Agent</option>
                  {renderAgentOptions()}
                </select>
              : leaderDraft && <InlineAgentCreateFields input={leaderDraft} runnerAvailable={runnerAvailable} onChange={patch => setLeaderDraft(current => current ? { ...current, ...patch } : current)} />}
            <small>负责需求澄清、任务拆解、派发和审查，不写代码。</small>
          </div>
          <div className="project-role-card">
            <div className="project-role-card-head"><strong>{roleLabel('reviewer')}</strong><span>1 位</span></div>
            <label>已有或新建
              <select aria-label="独立审查 Agent 创建方式" value={reviewerMode} onChange={event => setReviewerSourceMode(event.target.value as AgentSourceMode)}>
                <option value="existing">选择已有 Agent</option>
                <option value="create">新建独立审查 Agent</option>
              </select>
            </label>
            {reviewerMode === 'existing'
              ? <select aria-label="独立审查 Agent" value={reviewerAgentId} onChange={event => setReviewerAgentId(event.target.value)}>
                  <option value="">暂不指定（需求规划时补齐）</option>
                  {renderAgentOptions()}
                </select>
              : reviewerDraft && <InlineAgentCreateFields input={reviewerDraft} runnerAvailable={runnerAvailable} onChange={patch => setReviewerDraft(current => current ? { ...current, ...patch } : current)} />}
            <small>独立审查，只与负责人沟通，可以要求返工。</small>
          </div>
        </div>
        <p className="project-muted">可以先只添加负责人，其他成员在需求规划阶段补充。</p>

        <div className="project-developer-assignment-list">
          {developerAssignments.map((assignment, index) => {
            const repository = repositoryByID.get(assignment.repositoryId)
            const effectiveRoot = assignment.agentMode === 'create' ? assignment.agentDraft?.workdir || assignment.workspaceRoot : assignment.workspaceRoot
            const preview = effectiveRoot.trim() && assignment.projectSubpath.trim()
              ? joinWorkspacePath(effectiveRoot, normalizeProjectSubpath(assignment.projectSubpath))
              : ''
            const subpathError = assignment.projectSubpath ? validateProjectSubpath(assignment.projectSubpath) : ''
            const sameAgentCount = assignment.agentId
              ? developerAssignments.filter(item => item.agentId === assignment.agentId).length
              : 0
            const availableRepositories = config.repositories.filter(repo => !developerAssignments.some(item => item.agentId === assignment.agentId && item.repositoryId === repo.id))
            const lastSameAgentIndex = assignment.agentId
              ? developerAssignments.reduce((last, item, itemIndex) => item.agentId === assignment.agentId ? itemIndex : last, -1)
              : -1
            return <article className="project-developer-assignment" key={assignment.key}>
              <div className="project-developer-assignment-head">
                <div className="project-developer-assignment-title">
                  <span className="project-assignment-index">{String(index + 1).padStart(2, '0')}</span>
                  <div>
                    <strong>{assignment.agentMode === 'create' ? assignment.agentDraft?.name || '新建开发 Agent' : assignment.agentId ? agentName(assignment.agentId) : '未选择开发 Agent'}</strong>
                    <small>{business ? '业务执行 Agent' : `${repository ? `${repository.name || repository.id} · 单仓库` : '尚未选择仓库'}${sameAgentCount > 1 ? ' · 同一 Agent 共用工作目录' : ''}`}</small>
                  </div>
                </div>
                <div className="project-developer-assignment-actions">
                  {!business && assignment.agentId && index === lastSameAgentIndex && availableRepositories.length > 0 && <button type="button" className="text-button" onClick={() => addDeveloperAssignment(assignment.key)}>再添加仓库</button>}
                  <button type="button" className="text-button danger" onClick={() => removeDeveloperAssignment(assignment.key)}>移除</button>
                </div>
              </div>
              <div className="project-form-grid project-developer-assignment-fields">
                <label>已有或新建
                  <select aria-label={`开发成员 ${index + 1} 的创建方式`} value={assignment.agentMode} onChange={event => setAssignmentSourceMode(assignment.key, event.target.value as AgentSourceMode)}>
                    <option value="existing">选择已有 Agent</option>
                    <option value="create">新建开发 Agent</option>
                  </select>
                </label>
                {!business && <label>负责仓库
                  <select aria-label={`开发成员 ${index + 1} 的仓库`} value={assignment.repositoryId} onChange={event => setAssignmentRepository(assignment.key, event.target.value)} disabled={!config.repositories.length}>
                    <option value="">选择负责仓库</option>
                    {config.repositories.map(repo => <option key={repo.id} value={repo.id}>{repo.name || repo.id}</option>)}
                  </select>
                </label>}
              </div>
              {assignment.agentMode === 'existing'
                ? <div className="project-form-grid project-developer-assignment-fields">
                    <label>开发 Agent
                      <select aria-label={`开发成员 ${index + 1} 的 Agent`} value={assignment.agentId} onChange={event => setAssignmentAgent(assignment.key, event.target.value)}>
                        <option value="">选择已有 Agent</option>
                        {renderAgentOptions()}
                      </select>
                    </label>
                  </div>
                : assignment.agentDraft && <InlineAgentCreateFields input={assignment.agentDraft} runnerAvailable={runnerAvailable} onChange={patch => updateAssignmentDraft(assignment.key, patch)} />}
              {!business && <div className="project-workspace-grid">
                {assignment.agentMode === 'existing' && <label>工作目录
                  <div className="project-path-picker">
                    <input value={assignment.workspaceRoot} onChange={event => updateWorkspaceRoot(assignment.key, event.target.value)} placeholder={workspaceRoot || '/work/agent-id'} />
                    <button type="button" className="icon-button" aria-label={`选择 ${assignment.agentId ? agentName(assignment.agentId) : '开发 Agent'} 的工作目录`} onClick={() => void chooseWorkspaceRoot(assignment.key)}><Icon name="folder" size={14} /></button>
                  </div>
                </label>}
                <label>项目子路径
                  <input value={assignment.projectSubpath} onChange={event => setAssignmentSubpath(assignment.key, event.target.value)} placeholder={repository ? defaultProjectSubpath(repository.name, repository.id) : '例如 obs-pdp'} />
                </label>
                <div className="project-worktree-preview">
                  <span>最终 worktree</span>
                  <code>{preview || '填写工作目录和项目子路径后自动生成'}</code>
                </div>
              </div>}
              {!business && subpathError && assignment.projectSubpath && <p className="project-warning">{subpathError}</p>}
              {!business && !config.repositories.length && <p className="project-warning">请先添加仓库。</p>}
            </article>
          })}
        </div>
        {!developerAssignments.length && <div className="project-empty-inline"><span>尚未添加开发 Agent。</span><button type="button" className="secondary-button compact" onClick={() => addDeveloperAssignment()}><Icon name="plus" size={13} />添加开发 Agent</button></div>}
      </section>

      {error && <p role="alert" className="group-form-error">{error}</p>}
      <footer className="project-dialog-footer"><span>{business ? '业务任务不使用 Git 分支；执行 Agent 按任务写入独立输出目录，负责人和独立审查 Agent 只依据任务材料和交付物清单审查。' : '负责人和独立审查 Agent 负责需求、规划与审查，遵循各自 Agent 的工具和审批配置；开发 Agent 使用独立工作目录和项目子路径，任务分支由 Hub 管理。'}</span><div><button type="button" className="secondary-button" onClick={onClose} disabled={busy}>取消</button><button className="primary-button" disabled={busy || !ready}>{busy ? '保存中…' : '保存项目组'}</button></div></footer>
    </form>
    </Modal>
  </>
}
