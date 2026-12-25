export type ProjectType = 'software' | 'business'
export type ProjectRole = 'leader' | 'developer' | 'reviewer'

export interface ProjectRepository {
  id: string
  name: string
  remoteUrl: string
  localPath?: string
  defaultBranch: string
  integrationBranch: string
  checks?: Array<{ name: string; binary: string; args?: string[]; timeoutSeconds?: number }>
}

export interface RepoBinding {
  repositoryId: string
  workspaceRoot?: string
  projectSubpath?: string
  worktreePath: string
}

export interface ProjectMember {
  agentId: string
  name: string
  role: ProjectRole
  repositories?: RepoBinding[]
}

export interface ProjectAgentProposal {
  id: string
  role: 'developer' | 'reviewer'
  existingAgentId?: string
  name?: string
  type?: string
  model?: string
  binary?: string
  provider?: string
  thinking?: string
  approvalPolicy?: string
  description?: string
  repositoryId?: string
  projectSubpath?: string
  workspaceRoot?: string
}

export interface ProjectEnvironment {
  id: string
  name: string
  webhookUrl?: string
  verifyUrl?: string
}

export interface ProjectGroup {
  id: string
  ownerUserId: string
  name: string
  description: string
  workspaceRoot?: string
  projectType?: ProjectType
  status: string
  version: number
  activeRequirementId: string
  repositories: ProjectRepository[]
  members: ProjectMember[]
  environments?: ProjectEnvironment[]
  createdAt: string
  updatedAt: string
}

export interface TaskCheckResult {
  name: string
  command: string
  exitCode: number
  passed: boolean
  output?: string
  durationMs: number
  startedAt: string
}

export interface ProjectTask {
  id: string
  kind: 'development' | 'conflict_fix' | string
  title: string
  description: string
  acceptanceCriteria?: string[]
  repositoryId?: string
  assigneeAgentId: string
  worktreePath?: string
  workDir?: string
  outputDir?: string
  deliverablePaths?: string[]
  executionSummary?: string
  solutionVersion?: number
  baseBranch?: string
  branchName?: string
  dependsOn?: string[]
  status: string
  attempt: number
  autoRetries: number
  reworkCount: number
  sessionId?: string
  turnId?: string
  turnActive?: boolean
  commitSha?: string
  diffSummary?: string
  checkResults?: TaskCheckResult[]
  reviewStatus?: string
  leaderDecision?: string
  leaderNotes?: string
  reviewerDecision?: string
  reviewerNotes?: string
  blockedReason?: string
  error?: string
  conflictFiles?: string[]
  progressWarningAt?: string
  waitingApproval?: boolean
  lastProgressAt: string
  createdAt: string
  updatedAt: string
}

export interface ProjectMessage {
  id: string
  fromRole: string
  fromAgentId?: string
  toRole?: string
  toAgentId?: string
  taskId?: string
  content: string
  createdAt: string
  deliveredAt?: string
}

export interface ProjectReview {
  id: string
  taskId?: string
  reviewerAgentId?: string
  reviewerRole: string
  decision: string
  notes?: string
  risk?: string
  createdAt: string
}

export interface ProjectDeployment {
  id: string
  environmentId: string
  environmentName?: string
  repositoryId?: string
  branch: string
  commitSha?: string
  deploymentId?: string
  status: string
  url?: string
  error?: string
  createdAt: string
  updatedAt: string
}

export interface ProjectConflict {
  repositoryId: string
  targetBranch: string
  sourceBranches: string[]
  conflictFiles?: string[]
  originalTaskId?: string
  fixerAgentId?: string
  fixTaskId?: string
  fixBranch?: string
  createdAt: string
}

export interface HumanVerification {
  passed: boolean
  notes?: string
  failedItems?: string[]
  at: string
}

export interface ProjectRequirement {
  id: string
  groupId: string
  ownerUserId: string
  title: string
  originalPrompt: string
  spec: string
  acceptanceCriteria?: string[]
  solutionDocument?: string
  solutionVersion?: number
  solutionError?: string
  solutionConfirmedAt?: string
  status: string
  phase: string
  version: number
  planSummary?: string
  planError?: string
  blockReason?: string
  teamProposals?: ProjectAgentProposal[]
  tasks: ProjectTask[]
  messages: ProjectMessage[]
  reviews: ProjectReview[]
  deployments: ProjectDeployment[]
  mergedTaskIds?: string[]
  verifyBranches?: Record<string, string>
  verifyCommits?: Record<string, string>
  conflict?: ProjectConflict
  humanVerification?: HumanVerification
  leaderAgentId: string
  leaderSessionId?: string
  leaderTurnId?: string
  reviewerSessionId?: string
  progressWarningAt?: string
  waitingApproval?: boolean
  lastProgressAt: string
  createdAt: string
  updatedAt: string
}

export function mergeProjectRequirements(
  current: ProjectRequirement[],
  incoming: ProjectRequirement[],
): ProjectRequirement[] {
  const byId = new Map(current.map(item => [item.id, item]))
  let changed = false
  for (const item of incoming) {
    const previous = byId.get(item.id)
    if (!previous || item.version > previous.version) {
      byId.set(item.id, item)
      changed = true
    }
  }
  if (!changed) return current
  const next = [...byId.values()].sort((left, right) => right.createdAt.localeCompare(left.createdAt))
  return next.length === current.length && next.every((item, index) => item === current[index])
    ? current
    : next
}

export interface GroupMemberSummary {
  agentId: string
  name: string
  role: ProjectRole
  repositoryCount: number
}

export function summarizeGroupMembers(members: ProjectMember[]): GroupMemberSummary[] {
  const byAgent = new Map<string, GroupMemberSummary>()
  for (const member of members) {
    const current = byAgent.get(member.agentId)
    if (current) {
      current.repositoryCount += member.repositories?.length || 0
      if (!current.name && member.name) current.name = member.name
      continue
    }
    byAgent.set(member.agentId, {
      agentId: member.agentId,
      name: member.name,
      role: member.role,
      repositoryCount: member.repositories?.length || 0,
    })
  }
  return Array.from(byAgent.values())
}

export type ProjectGroupConfig = Pick<ProjectGroup, 'name' | 'description' | 'repositories' | 'members'> & { workspaceRoot?: string; projectType?: ProjectType; environments?: ProjectEnvironment[] }

export const roleLabel = (role: string) => ({ leader: '负责人', developer: '开发人员', reviewer: '独立审查' }[role] || role)
export const reviewDecisionLabel = (decision: string) => ({ approve: '通过', rework: '返工' }[decision] || decision)
export const blockReasonLabel = (reason: string) => ({
  review_disagreement: '负责人和独立审查意见不一致，等待人工裁决',
  review_failed: '独立审查执行失败',
  review_invalid: '独立审查结果无法解析',
  reviewer_missing: '缺少独立审查 Agent',
  repository_missing: '仓库配置缺失',
  merge_failed: '合并失败',
  merge_conflict: '合并发生冲突',
  verify_branch_failed: '创建验证分支失败',
  deployment_failed: '部署失败',
  leader_stalled: '负责人长时间无进展',
  hub_restarted: 'Hub 重启导致执行中断',
  rework_plan_start_failed: '无法启动返工计划',
  attempt_canceled: '当前尝试已停止',
  auto_retry: '等待自动重试',
  retry_exhausted: '自动重试次数已耗尽',
}[reason] || reason)


export const requirementStatusLabel = (status: string) => ({
  clarifying: '需求讨论',
  spec_pending: '等待确认需求',
  solution_planning: '负责人正在编写整体方案',
  solution_pending: '等待确认整体方案',
  planning: '生成计划中',
  plan_pending: '等待确认计划',
  executing: '执行中',
  integrating: '集成中',
  deploying: '部署中',
  verifying: '等待人工验证',
  accepted: '已验收',
  rework: '返工中',
  conflict: '合并冲突',
  blocked: '已阻塞',
  canceled: '已取消',
}[status] || status)

export const taskStatusLabel = (status: string) => ({
  pending: '待开始',
  ready: '待派发',
  assigned: '已分配',
  running: '执行中',
  retrying: '等待重试',
  checks: '检查/审查',
  leader_review: '负责人审查中',
  reviewer_review: '独立审查中',
  rework: '待返工',
  succeeded: '已完成',
  failed: '失败',
  stalled: '已停滞',
  blocked: '已阻塞',
  canceled: '已取消',
}[status] || status)

export const requirementPhaseLabel = (phase: string) => ({
  leader_discussion: '负责人需求讨论',
  leader_solution: '负责人整体方案',
  leader_plan: '负责人任务规划',
  task_execution: '开发任务执行',
  review: '双层审查',
  integration: '代码集成',
  deployment: '验证环境部署',
  human_verification: '人工功能验证',
  done: '已结束',
}[phase] || phase)

export function normalizeWorkspaceRoot(workspaceRoot: string) {
  const root = workspaceRoot.trim()
  if (!root || /^[/\\]$/.test(root) || /^[A-Za-z]:[/\\]$/.test(root)) return root
  return root.replace(/[/\\]+$/, '')
}

export function defaultDeveloperWorkspaceRoot(groupWorkspaceRoot: string, agentId: string) {
  const root = normalizeWorkspaceRoot(groupWorkspaceRoot)
  if (root) return root
  return agentId ? `/work/${agentId}` : ''
}

export function joinWorkspacePath(workspaceRoot: string, projectSubpath: string) {
  const root = normalizeWorkspaceRoot(workspaceRoot)
  const subpath = projectSubpath.trim()
  if (!root) return subpath
  if (!subpath || subpath === '.') return root
  const separator = root.includes('\\') && !root.includes('/') ? '\\' : '/'
  const relative = subpath.replace(/^[/\\]+/, '').replace(/[/\\]+/g, separator)
  return root.endsWith(separator) ? root + relative : `${root}${separator}${relative}`
}

export function validateProjectSubpath(raw: string) {
  const value = raw.trim()
  if (!value) return '请填写项目子路径'
  if (value.includes('\0')) return '项目子路径不能包含空字符'
  const normalized = value.replace(/\\/g, '/')
  if (normalized.startsWith('/') || /^[A-Za-z]:/.test(normalized)) return '项目子路径必须是相对路径'
  if (normalized.replace(/\/+$/, '') === '.') return ''
  const parts = normalized.replace(/\/+$/, '').split('/')
  if (parts.some(part => part === '')) return '项目子路径不能包含空路径段'
  if (parts.some(part => part === '.' || part === '..')) return '项目子路径不能包含 . 或 .. 路径段'
  return ''
}

export function normalizeProjectSubpath(raw: string) {
  return raw.trim().replace(/\\/g, '/').replace(/\/+$/, '')
}

export function defaultProjectSubpath(name: string, fallback: string) {
  const slug = name.trim().replace(/[\\/]+/g, '-').replace(/\s+/g, '-').replace(/^\.+|\.+$/g, '').replace(/-+/g, '-')
  return slug || fallback
}

export function nextAvailableProjectSubpath(base: string, used: string[]) {
	const normalizedBase = normalizeProjectSubpath(base)
	if (!normalizedBase) return ''
	const taken = new Set(used.map(value => normalizeProjectSubpath(value)).filter(Boolean))
	if (!taken.has(normalizedBase)) return normalizedBase
	for (let i = 2; i < 100; i += 1) {
		const candidate = `${normalizedBase}-${i}`
		if (!taken.has(candidate)) return candidate
	}
	return `${normalizedBase}-${Date.now().toString(36)}`
}

export function splitWorktreePath(worktreePath: string) {
  const value = worktreePath.trim().replace(/[/\\]+$/, '')
  if (!value) return { workspaceRoot: '', projectSubpath: '' }
  if (/^[A-Za-z]:[/\\]/.test(value)) {
    const rest = value.slice(3)
    const index = Math.max(rest.lastIndexOf('/'), rest.lastIndexOf('\\'))
    if (index < 0) return { workspaceRoot: value.slice(0, 3), projectSubpath: rest }
    return { workspaceRoot: value.slice(0, 3) + rest.slice(0, index), projectSubpath: rest.slice(index + 1) }
  }
  const index = Math.max(value.lastIndexOf('/'), value.lastIndexOf('\\'))
  if (index < 0) return { workspaceRoot: '', projectSubpath: value }
  if (index === 0) return { workspaceRoot: value[0], projectSubpath: value.slice(1) }
  return { workspaceRoot: value.slice(0, index), projectSubpath: value.slice(index + 1) }
}

export function bindingWorktreePath(binding: RepoBinding) {
  const root = (binding.workspaceRoot || '').trim()
  const subpath = (binding.projectSubpath || '').trim()
  if (root && subpath) return joinWorkspacePath(root, subpath)
  return (binding.worktreePath || '').trim()
}

export function validateProjectGroup(group: ProjectGroupConfig) {
  const projectType = group.projectType || 'software'
  if (!group.name.trim()) return '请填写项目组名称'
  if ((group.workspaceRoot || '').includes('\0')) return '统一工作目录不能包含空字符'
  if (projectType === 'business' && !(group.workspaceRoot || '').trim()) return '业务项目必须填写工作目录'
  const repoIds = new Set<string>()
  if (projectType !== 'business') {
    if (!group.repositories.length) return '至少需要一个仓库'
    for (const repo of group.repositories) {
      if (!repo.id.trim() || !repo.name.trim()) return '仓库 ID 和名称不能为空'
      const remoteUrl = (repo.remoteUrl || '').trim()
      const localPath = (repo.localPath || '').trim()
      if ((remoteUrl === '') === (localPath === '')) return '每个仓库必须填写远程地址或选择本地路径（二选一）'
      if (repoIds.has(repo.id)) return `仓库 ID ${repo.id} 重复`
      repoIds.add(repo.id)
      if (!repo.defaultBranch.trim() || !repo.integrationBranch.trim()) return '每个仓库必须填写默认分支和集成分支'
    }
  }
  const agentRoles = new Map<string, ProjectRole>()
  const developerBindings = new Set<string>()
  const developerRoots = new Map<string, string>()
  const worktreeOwners = new Map<string, string>()
  const leaders = group.members.filter(m => m.role === 'leader')
  const reviewers = group.members.filter(m => m.role === 'reviewer')
  const developers = group.members.filter(m => m.role === 'developer')
  for (const member of group.members) {
    if (!member.agentId) return '成员必须选择 Agent'
    const previousRole = agentRoles.get(member.agentId)
    if (previousRole && (previousRole !== member.role || member.role !== 'developer')) {
      return '一个 Agent 不能同时承担多个角色，或被重复添加为负责人/独立审查'
    }
    agentRoles.set(member.agentId, member.role)
    if (member.role === 'developer') {
      if (projectType === 'business') continue
      if (member.repositories?.length !== 1) return `开发人员 ${member.name || member.agentId} 的每个成员条目只能负责一个仓库`
      const binding = member.repositories[0]
      if (!binding.repositoryId) return `开发人员 ${member.name || member.agentId} 必须选择负责仓库`
      if (!repoIds.has(binding.repositoryId)) return `开发人员绑定了不存在的仓库 ${binding.repositoryId}`
      const workspaceRoot = normalizeWorkspaceRoot(binding.workspaceRoot || '')
      const projectSubpath = (binding.projectSubpath || '').trim()
      let worktreePath = (binding.worktreePath || '').trim()
      if (workspaceRoot || projectSubpath) {
        if (!workspaceRoot) return `开发人员 ${member.name || member.agentId} 必须填写工作目录`
        const subpathError = validateProjectSubpath(projectSubpath)
        if (subpathError) return `开发人员 ${member.name || member.agentId}：${subpathError}`
        const normalizedSubpath = normalizeProjectSubpath(projectSubpath)
        const previousRoot = developerRoots.get(member.agentId)
        if (previousRoot && previousRoot !== workspaceRoot) {
          return `同一 Agent 的多个仓库必须使用同一个工作目录`
        }
        developerRoots.set(member.agentId, workspaceRoot)
        worktreePath = joinWorkspacePath(workspaceRoot, normalizedSubpath)
      }
      if (!worktreePath) return `开发人员 ${member.name || member.agentId} 的 worktree 路径不能为空`
      const owner = worktreeOwners.get(worktreePath)
      if (owner) return `worktree 路径 ${worktreePath} 已被 ${owner} 使用，每个开发负责项必须使用独立目录`
      worktreeOwners.set(worktreePath, member.name || member.agentId)
      const key = `${member.agentId}:${binding.repositoryId}`
      if (developerBindings.has(key)) return `开发人员 ${member.name || member.agentId} 不能重复负责同一个仓库，需要负责多个仓库时请添加多个成员条目`
      developerBindings.add(key)
    }
  }
  if (leaders.length !== 1) return '项目组必须且只能有一个负责人'
  if (reviewers.length > 1) return '项目组最多只能有一个独立审查 Agent'
  void developers
  return ''
}

export function validateProjectTeamProposals(proposals: ProjectAgentProposal[], group: Pick<ProjectGroup, 'repositories' | 'members' | 'workspaceRoot' | 'projectType'>) {
  const projectType = group.projectType || 'software'
  const ids = new Set<string>()
  const repos = new Set(group.repositories.map(repo => repo.id))
  const existingReviewer = group.members.find(member => member.role === 'reviewer')
  let reviewerProposals = 0
  for (const proposal of proposals) {
    if (!proposal.id.trim()) return '团队提案 ID 不能为空'
    if (ids.has(proposal.id.trim())) return `团队提案 ID ${proposal.id} 重复`
    ids.add(proposal.id.trim())
    if (proposal.role !== 'developer' && proposal.role !== 'reviewer') return `团队提案 ${proposal.id} 的角色无效`
    if (!proposal.existingAgentId?.trim()) {
      if (!proposal.name?.trim()) return `团队提案 ${proposal.id} 需要名称`
      if (!proposal.type?.trim()) return `团队提案 ${proposal.id} 需要类型`
    }
    if (proposal.role === 'reviewer') {
      reviewerProposals += 1
      if (reviewerProposals > 1) return '项目组最多只能有一个独立审查 Agent 提案'
      if (existingReviewer && proposal.existingAgentId && proposal.existingAgentId !== existingReviewer.agentId) {
        return '项目组已经有独立审查 Agent，请复用或先调整现有成员'
      }
      if (existingReviewer && !proposal.existingAgentId) {
        return '项目组已经有独立审查 Agent，请复用现有 Agent'
      }
      continue
    }
    if (projectType === 'business') continue
    if (!proposal.repositoryId || !repos.has(proposal.repositoryId)) return `开发提案 ${proposal.id} 需要选择有效仓库`
    if (!proposal.projectSubpath?.trim()) return `开发提案 ${proposal.id} 需要项目子路径`
    const subpathError = validateProjectSubpath(proposal.projectSubpath)
    if (subpathError) return `开发提案 ${proposal.id}：${subpathError}`
    if (!normalizeWorkspaceRoot(proposal.workspaceRoot || '') && !normalizeWorkspaceRoot(group.workspaceRoot || '')) {
      return `开发提案 ${proposal.id} 需要工作目录或项目统一工作目录`
    }
  }
  return ''
}

export function validateExecutionTeam(proposals: ProjectAgentProposal[], group: Pick<ProjectGroup, 'members'>) {
  const existingReviewer = group.members.find(member => member.role === 'reviewer')
  const proposedReviewer = existingReviewer
    ? proposals.find(proposal => proposal.role === 'reviewer' && proposal.existingAgentId !== existingReviewer.agentId)
    : proposals.find(proposal => proposal.role === 'reviewer')
  const reviewerCount = (existingReviewer ? 1 : 0) + (proposedReviewer ? 1 : 0)
  if (reviewerCount === 0) return '执行前必须配置一个独立审查 Agent，请点击「添加独立审查 Agent」'
  if (reviewerCount > 1) return '项目组最多只能配置一个独立审查 Agent'
  const developers = new Set(group.members.filter(member => member.role === 'developer').map(member => member.agentId))
  for (const proposal of proposals.filter(item => item.role === 'developer')) {
    developers.add(proposal.existingAgentId || proposal.id)
  }
  if (developers.size < 1) return '执行前至少需要一个开发 Agent'
  return ''
}

export function validateProjectTasks(tasks: ProjectTask[], group: Pick<ProjectGroup, 'repositories' | 'members' | 'workspaceRoot' | 'projectType'>, proposals: ProjectAgentProposal[] = []) {
  const projectType = group.projectType || 'software'
  if (!tasks.length) return '计划至少需要一个任务'
  const ids = new Set<string>()
  for (const task of tasks) {
    if (!task.id.trim() || ids.has(task.id.trim())) return '任务 ID 不能为空或重复'
    if (projectType === 'business' && (task.id.trim() === '.' || task.id.trim() === '..' || /[\\/\0]/.test(task.id.trim()))) return '业务任务 ID 必须是安全的单一路径名称'
    ids.add(task.id.trim())
    if (!task.title.trim() || !task.description.trim()) return `任务 ${task.id} 需要标题和说明`
  }
  const teamError = validateProjectTeamProposals(proposals, group)
  if (teamError) return teamError
  if (projectType === 'business') {
    const developers = new Set<string>()
    for (const member of group.members.filter(item => item.role === 'developer')) developers.add(member.agentId)
    for (const proposal of proposals.filter(item => item.role === 'developer')) developers.add(proposal.existingAgentId || proposal.id)
    for (const task of tasks) {
      if (!developers.has(task.assigneeAgentId)) return `任务 ${task.id} 的执行人不是项目开发者`
      for (const dep of task.dependsOn || []) {
        if (!ids.has(dep)) return `任务 ${task.id} 依赖不存在的任务 ${dep}`
      }
    }
    const state = new Map<string, number>()
    const visit = (id: string): string | null => {
      const current = state.get(id)
      if (current === 1) return `任务依赖存在循环：${id}`
      if (current === 2) return null
      state.set(id, 1)
      const task = tasks.find(item => item.id === id)!
      for (const dep of task.dependsOn || []) {
        const cycle = visit(dep)
        if (cycle) return cycle
      }
      state.set(id, 2)
      return null
    }
    for (const task of tasks) {
      const cycle = visit(task.id)
      if (cycle) return cycle
    }
    return ''
  }
  const repos = new Map(group.repositories.map(repo => [repo.id, repo]))
  const worktrees = new Map<string, string>()
  for (const member of group.members.filter(item => item.role === 'developer')) {
    for (const binding of member.repositories || []) {
      worktrees.set(`${member.agentId}\0${binding.repositoryId}`, bindingWorktreePath(binding))
    }
  }
  for (const proposal of proposals.filter(item => item.role === 'developer')) {
    const root = normalizeWorkspaceRoot(proposal.workspaceRoot || '') || normalizeWorkspaceRoot(group.workspaceRoot || '')
    const worktree = joinWorkspacePath(root, normalizeProjectSubpath(proposal.projectSubpath || ''))
    worktrees.set(`${proposal.id}\0${proposal.repositoryId}`, worktree)
    if (proposal.existingAgentId) worktrees.set(`${proposal.existingAgentId}\0${proposal.repositoryId}`, worktree)
  }
  for (const task of tasks) {
    if (!repos.has(task.repositoryId || '')) return `任务 ${task.id} 引用了不存在的仓库`
    const expectedWorktree = worktrees.get(`${task.assigneeAgentId}\0${task.repositoryId}`)
    if (!expectedWorktree) return `任务 ${task.id} 的执行人未负责仓库 ${task.repositoryId}`
    if (task.worktreePath !== undefined && task.worktreePath !== '' && task.worktreePath !== expectedWorktree) {
      return `任务 ${task.id} 的 worktree 与成员绑定不一致`
    }
    for (const dep of task.dependsOn || []) {
      if (!ids.has(dep)) return `任务 ${task.id} 依赖不存在的任务 ${dep}`
    }
  }
  const state = new Map<string, number>()
  const visit = (id: string): string | null => {
    const current = state.get(id)
    if (current === 1) return `任务依赖存在循环：${id}`
    if (current === 2) return null
    state.set(id, 1)
    const task = tasks.find(item => item.id === id)!
    for (const dep of task.dependsOn || []) {
      const cycle = visit(dep)
      if (cycle) return cycle
    }
    state.set(id, 2)
    return null
  }
  for (const task of tasks) {
    const cycle = visit(task.id)
    if (cycle) return cycle
  }
  for (const task of tasks) {
    if (!task.worktreePath?.trim()) return `任务 ${task.id} 缺少 worktree 路径`
  }
  return ''
}

export function groupConfig(group: ProjectGroup): ProjectGroupConfig {
  return {
    name: group.name,
    description: group.description,
    workspaceRoot: group.workspaceRoot || '',
    projectType: group.projectType || 'software',
    repositories: group.repositories,
    members: group.members,
  }
}
