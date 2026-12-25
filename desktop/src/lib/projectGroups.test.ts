import { describe, expect, it } from 'vitest'
import { bindingWorktreePath, defaultDeveloperWorkspaceRoot, joinWorkspacePath, nextAvailableProjectSubpath, normalizeWorkspaceRoot, requirementStatusLabel, roleLabel, splitWorktreePath, summarizeGroupMembers, taskStatusLabel, validateExecutionTeam, validateProjectGroup, validateProjectSubpath, validateProjectTasks, validateProjectTeamProposals, type ProjectAgentProposal, type ProjectGroup, type ProjectTask } from './projectGroups'

const group: ProjectGroup = {
  id: 'pg1', ownerUserId: 'u1', name: 'Project One', description: '', workspaceRoot: '/work/team', status: 'active', version: 1, activeRequirementId: '', createdAt: '', updatedAt: '',
  repositories: [{ id: 'repo1', name: 'repo', remoteUrl: 'https://git.example/repo.git', defaultBranch: 'main', integrationBranch: 'main' }],
  members: [
    { agentId: 'leader', name: 'Lead', role: 'leader' },
    { agentId: 'dev', name: 'Dev', role: 'developer', repositories: [{ repositoryId: 'repo1', worktreePath: '/work/dev/repo' }] },
    { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
  ],
  environments: [{ id: 'preview', name: 'Preview', verifyUrl: 'https://preview.example' }],
}

describe('project group policy helpers', () => {
  it('uses explicit Chinese labels for roles and lifecycle states', () => {
    expect(roleLabel('leader')).toBe('负责人')
    expect(roleLabel('developer')).toBe('开发人员')
    expect(roleLabel('reviewer')).toBe('独立审查')
    expect(requirementStatusLabel('clarifying')).toBe('需求讨论')
    expect(requirementStatusLabel('solution_pending')).toBe('等待确认整体方案')
    expect(requirementStatusLabel('plan_pending')).toBe('等待确认计划')
    expect(requirementStatusLabel('verifying')).toBe('等待人工验证')
    expect(taskStatusLabel('review_disagreement' as never)).toBe('review_disagreement')
    expect(taskStatusLabel('blocked')).toBe('已阻塞')
  })
  it('allows leader-only groups and validates role and worktree bindings', () => {
    expect(validateProjectGroup(group)).toBe('')
    expect(validateProjectGroup({ ...group, environments: [] })).toBe('')
    expect(validateProjectGroup({
      ...group,
      repositories: [{ ...group.repositories[0], remoteUrl: undefined as unknown as string, localPath: '/data/repos/local' }],
    })).toBe('')
    const localGroup = { ...group, repositories: [{ ...group.repositories[0], remoteUrl: '', localPath: '/data/repos/local' }] }
    expect(validateProjectGroup(localGroup)).toBe('')
    expect(validateProjectGroup({ ...group, repositories: [{ ...group.repositories[0], remoteUrl: '', localPath: '' }] })).toContain('远程地址或选择本地路径')
    expect(validateProjectGroup({ ...group, members: group.members.filter(m => m.role !== 'reviewer') })).toBe('')
    expect(validateProjectGroup({ ...group, members: group.members.filter(m => m.role === 'leader') })).toBe('')
    expect(validateProjectGroup({ ...group, members: [...group.members, { agentId: 'reviewer2', name: 'Reviewer 2', role: 'reviewer' }] })).toContain('最多')
    expect(validateProjectGroup({ ...group, members: group.members.map(m => m.role === 'developer' ? { ...m, repositories: [] } : m) })).toContain('一个仓库')
    expect(validateProjectGroup({ ...group, repositories: [] })).toContain('仓库')
  })
  it('validates plan assignees, repositories and dependency cycles', () => {
    expect(validateProjectTasks([{ id: 'T1', kind: 'development', title: 'A', description: 'Do', repositoryId: 'repo1', assigneeAgentId: 'dev', worktreePath: '/work/dev/repo', baseBranch: 'main', branchName: '', dependsOn: [], acceptanceCriteria: [], status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0, sessionId: '', turnId: '', commitSha: '', diffSummary: '', checkResults: [], reviewStatus: '', leaderDecision: '', leaderNotes: '', reviewerDecision: '', reviewerNotes: '', blockedReason: '', error: '', conflictFiles: [], lastProgressAt: '', createdAt: '', updatedAt: '' }], group)).toBe('')
    const cyclic = [
      { id: 'T1', kind: 'development', title: 'A', description: 'Do', repositoryId: 'repo1', assigneeAgentId: 'dev', worktreePath: '', baseBranch: 'main', branchName: '', dependsOn: ['T2'], acceptanceCriteria: [], status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0, sessionId: '', turnId: '', commitSha: '', diffSummary: '', checkResults: [], reviewStatus: '', leaderDecision: '', leaderNotes: '', reviewerDecision: '', reviewerNotes: '', blockedReason: '', error: '', conflictFiles: [], lastProgressAt: '', createdAt: '', updatedAt: '' },
      { id: 'T2', kind: 'development', title: 'B', description: 'Do', repositoryId: 'repo1', assigneeAgentId: 'dev', worktreePath: '', baseBranch: 'main', branchName: '', dependsOn: ['T1'], acceptanceCriteria: [], status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0, sessionId: '', turnId: '', commitSha: '', diffSummary: '', checkResults: [], reviewStatus: '', leaderDecision: '', leaderNotes: '', reviewerDecision: '', reviewerNotes: '', blockedReason: '', error: '', conflictFiles: [], lastProgressAt: '', createdAt: '', updatedAt: '' },
    ]
    expect(validateProjectTasks(cyclic, group)).toContain('循环')
    expect(validateProjectTasks([{ ...cyclic[0], dependsOn: [] }], group)).toContain('worktree')
  })

  it('models one repository per developer assignment and one shared workspace root per agent', () => {
    const multi = {
      ...group,
      repositories: [
        { ...group.repositories[0], id: 'repo1', name: 'obs-pdp' },
        { ...group.repositories[0], id: 'repo2', name: 'obs-pdp-sdk' },
      ],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' as const },
        { agentId: 'dev', name: 'Dev', role: 'developer' as const, repositories: [{ repositoryId: 'repo1', workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp', worktreePath: '/work/ag-dev/obs-pdp' }] },
        { agentId: 'dev', name: 'Dev', role: 'developer' as const, repositories: [{ repositoryId: 'repo2', workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp-sdk', worktreePath: '/work/ag-dev/obs-pdp-sdk' }] },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' as const },
      ],
    }
    expect(validateProjectGroup(multi)).toBe('')
    expect(summarizeGroupMembers(multi.members)).toContainEqual({ agentId: 'dev', name: 'Dev', role: 'developer', repositoryCount: 2 })
    expect(summarizeGroupMembers(multi.members)).toHaveLength(3)
    expect(validateProjectGroup({
      ...multi,
      members: multi.members.map(member => member.role === 'developer'
        ? { ...member, repositories: [{ ...member.repositories![0], projectSubpath: 'obs-pdp-sdk' }] }
        : member),
    })).toContain('已被')
    expect(validateProjectGroup({
      ...multi,
      members: multi.members.map(member => member.role === 'developer' && member.repositories?.[0].repositoryId === 'repo2'
        ? { ...member, repositories: [{ ...member.repositories[0], workspaceRoot: '/work/other' }] }
        : member),
    })).toContain('同一个工作目录')
    expect(validateProjectGroup({
      ...multi,
      members: multi.members.map(member => member.role === 'developer' && member.repositories?.[0].repositoryId === 'repo1'
        ? { ...member, repositories: [{ ...member.repositories[0], repositoryId: 'repo2', projectSubpath: 'other' }] }
        : member),
    })).toContain('不能重复负责同一个仓库')
    expect(validateProjectGroup({
      ...multi,
      members: multi.members.map(member => member.role === 'developer' && member.repositories?.[0].repositoryId === 'repo1'
        ? { ...member, repositories: [...member.repositories!, { repositoryId: 'repo2', workspaceRoot: '/work/ag-dev', projectSubpath: 'two', worktreePath: '/work/ag-dev/two' }] }
        : member),
    })).toContain('一个仓库')
  })
  it('generates unique project subpaths when multiple developers share a repository', () => {
    expect(nextAvailableProjectSubpath('repo', [])).toBe('repo')
    expect(nextAvailableProjectSubpath('repo', ['repo'])).toBe('repo-2')
    expect(nextAvailableProjectSubpath('repo', ['repo', 'repo-2'])).toBe('repo-3')
  })

  it('builds and validates workspace root plus project subpath', () => {
    expect(normalizeWorkspaceRoot('/work/ag-dev/')).toBe('/work/ag-dev')
    expect(defaultDeveloperWorkspaceRoot('/work/team/', 'dev')).toBe('/work/team')
    expect(defaultDeveloperWorkspaceRoot('', 'dev')).toBe('/work/dev')
    expect(joinWorkspacePath('/work/ag-dev/', 'obs-pdp')).toBe('/work/ag-dev/obs-pdp')
    expect(joinWorkspacePath('C:\\work\\ag-dev', 'obs-pdp')).toBe('C:\\work\\ag-dev\\obs-pdp')
    expect(splitWorktreePath('/work/ag-dev/obs-pdp')).toEqual({ workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp' })
    expect(bindingWorktreePath({ repositoryId: 'repo1', workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp', worktreePath: '' })).toBe('/work/ag-dev/obs-pdp')
    expect(validateProjectSubpath('component/obs-pdp')).toBe('')
    expect(validateProjectSubpath('.')).toBe('')
    expect(joinWorkspacePath('/work/ag-dev', '.')).toBe('/work/ag-dev')
    for (const subpath of ['../escape', '/absolute', 'C:\\absolute', 'C:relative', 'nested/../escape', 'nested//empty', '']) {
      expect(validateProjectSubpath(subpath)).not.toBe('')
    }
  })
  it('validates plan worktree paths against the matching agent and repository assignment', () => {
    const multi: ProjectGroup = {
      ...group,
      repositories: [
        { ...group.repositories[0], id: 'repo1', name: 'one' },
        { ...group.repositories[0], id: 'repo2', name: 'two' },
      ],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' },
        { agentId: 'dev', name: 'Dev', role: 'developer', repositories: [{ repositoryId: 'repo1', workspaceRoot: '/work/ag-dev', projectSubpath: 'one', worktreePath: '/work/ag-dev/one' }] },
        { agentId: 'dev', name: 'Dev', role: 'developer', repositories: [{ repositoryId: 'repo2', workspaceRoot: '/work/ag-dev', projectSubpath: 'two', worktreePath: '/work/ag-dev/two' }] },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
      ],
    }
    const task = (overrides: Partial<ProjectTask> = {}): ProjectTask => ({
      id: 'T1', kind: 'development', title: 'A', description: 'Do', repositoryId: 'repo2', assigneeAgentId: 'dev', worktreePath: '/work/ag-dev/two',
      baseBranch: 'main', branchName: '', dependsOn: [], acceptanceCriteria: [], status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0,
      lastProgressAt: '', createdAt: '', updatedAt: '', ...overrides,
    })
    expect(validateProjectTasks([task()], multi)).toBe('')
    expect(validateProjectTasks([task({ worktreePath: '/work/ag-dev/one' })], multi)).toContain('不一致')
    expect(validateProjectTasks([task({ repositoryId: 'repo1', worktreePath: '/work/ag-dev/one' })], multi)).toBe('')
  })

  it('validates business task plans without repository bindings', () => {
    const business: ProjectGroup = {
      ...group,
      projectType: 'business',
      workspaceRoot: '/data/business',
      repositories: [],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' },
        { agentId: 'dev', name: 'Dev', role: 'developer' },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
      ],
    }
    const task: ProjectTask = {
      id: 'T1', kind: 'development', title: 'Report', description: 'Build report', assigneeAgentId: 'dev',
      workDir: '/data/business', outputDir: 'outputs/req1/T1', deliverablePaths: [], status: 'pending',
      attempt: 0, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '',
    }
    expect(validateProjectTasks([task], business)).toBe('')
    expect(validateProjectTasks([{ ...task, id: '../escape' }], business)).toContain('安全')
  })

  it('validates proposed team agents before human confirmation', () => {
    const leaderOnly: ProjectGroup = { ...group, members: group.members.filter(member => member.role === 'leader') }
    const proposals: ProjectAgentProposal[] = [
      { id: 'new-dev', role: 'developer', name: 'obs-dev', type: 'codex', model: 'gpt-5', description: '负责 OBS 开发', repositoryId: 'repo1', projectSubpath: 'repo' },
      { id: 'new-reviewer', role: 'reviewer', name: 'obs-reviewer', type: 'omp', description: '负责独立审查' },
    ]
    expect(validateProjectTeamProposals(proposals, leaderOnly)).toBe('')
    expect(validateExecutionTeam(proposals, leaderOnly)).toBe('')
    expect(validateExecutionTeam([proposals[0]], leaderOnly)).toContain('独立审查')
    const task: ProjectTask = {
      id: 'T1', kind: 'development', title: 'A', description: 'Do', repositoryId: 'repo1', assigneeAgentId: 'new-dev', worktreePath: '/work/team/repo',
      baseBranch: 'main', branchName: '', dependsOn: [], acceptanceCriteria: [], status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0,
      lastProgressAt: '', createdAt: '', updatedAt: '',
    }
    expect(validateProjectTasks([task], leaderOnly, proposals)).toBe('')
    expect(validateProjectTeamProposals([{ ...proposals[0], type: '' }], leaderOnly)).toContain('需要类型')
    expect(validateProjectTeamProposals([proposals[1], { ...proposals[1], id: 'second-reviewer' }], leaderOnly)).toContain('最多')
  })
})

describe('project requirement refresh merging', () => {
  it('updates newer versions without replacing unchanged rows or re-rendering identical polls', async () => {
    const { mergeProjectRequirements } = await import('./projectGroups')
    const requirement = (id: string, version: number, createdAt: string) => ({
      id,
      groupId: 'pg1',
      ownerUserId: 'u1',
      title: id,
      originalPrompt: '',
      spec: '',
      status: 'clarifying',
      phase: '',
      version,
      tasks: [],
      messages: [],
      reviews: [],
      deployments: [],
      leaderAgentId: 'leader',
      lastProgressAt: '',
      createdAt,
      updatedAt: '',
    } as import('./projectGroups').ProjectRequirement)
    const older = requirement('older', 3, '2026-12-18T10:00:00Z')
    const newer = requirement('newer', 2, '2026-12-18T11:00:00Z')
    const updated = { ...newer, version: 4, status: 'running' }
    const created = requirement('created', 1, '2026-12-18T12:00:00Z')

    const merged = mergeProjectRequirements([older, newer], [{ ...older }, updated, created])
    expect(merged.map(item => item.id)).toEqual(['created', 'newer', 'older'])
    expect(merged.find(item => item.id === 'older')).toBe(older)
    expect(merged.find(item => item.id === 'newer')).toEqual(updated)

    const unchanged = mergeProjectRequirements(merged, merged.map(item => ({ ...item })))
    expect(unchanged).toBe(merged)
  })
})
