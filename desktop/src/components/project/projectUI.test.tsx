import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { InlineAgentCreateFields, ProjectGroupDialog } from './ProjectGroupDialog'
import { RequirementPanel } from './RequirementPanel'
import type { HubClient } from '../../lib/api'
import { defaultQuickAgent } from '../../lib/agentPresets'
import type { ProjectGroup, ProjectRequirement } from '../../lib/projectGroups'

const group: ProjectGroup = {
  id: 'pg1', ownerUserId: 'u1', name: 'Project', description: '', workspaceRoot: '/work/team', status: 'active', version: 1, activeRequirementId: '', createdAt: '', updatedAt: '',
  repositories: [{ id: 'repo1', name: 'repo', remoteUrl: 'https://git.example/repo.git', defaultBranch: 'main', integrationBranch: 'main' }],
  members: [
    { agentId: 'leader', name: 'Lead', role: 'leader' },
    { agentId: 'dev', name: 'Dev', role: 'developer', repositories: [{ repositoryId: 'repo1', worktreePath: '/work/dev/repo' }] },
    { agentId: 'dev2', name: 'Dev2', role: 'developer', repositories: [{ repositoryId: 'repo1', worktreePath: '/work/dev2/repo' }] },
    { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
  ],
  environments: [{ id: 'env1', name: 'Preview', verifyUrl: 'https://preview.example' }],
}

function requirement(overrides: Partial<ProjectRequirement> = {}): ProjectRequirement {
  return {
    id: 'req1', groupId: group.id, ownerUserId: 'u1', title: 'Build feature', originalPrompt: 'Build it', spec: '', acceptanceCriteria: [], status: 'clarifying', phase: 'leader_discussion', version: 1,
    tasks: [], messages: [], reviews: [], deployments: [], leaderAgentId: 'leader', lastProgressAt: '', createdAt: '', updatedAt: '', ...overrides,
  }
}

const client = {} as HubClient

describe('project group rendered UI', () => {
  it('renders one-repository developer assignments and unified workspace fields', () => {
    const html = renderToStaticMarkup(<ProjectGroupDialog client={client} onClose={() => {}} onSaved={() => {}} />)
    for (const text of ['项目信息', '仓库', '本地路径', '成员与工作目录', '统一工作目录', '工作目录', '项目子路径', '添加开发 Agent', '负责人', '独立审查']) expect(html).toContain(text)
    expect(html).not.toContain('部署环境')
    expect(html).toContain('新建 Agent 时默认使用此目录')
    expect(html).toContain('新建负责人')
    expect(html).toContain('新建独立审查 Agent')
    expect(html).not.toContain('在 repo 的长期 worktree')
  })
  it('renders explicit project types and hides Git concepts for business projects', () => {
    const defaultHtml = renderToStaticMarkup(<ProjectGroupDialog client={client} onClose={() => {}} onSaved={() => {}} />)
    expect(defaultHtml).toContain('项目类型')
    expect(defaultHtml).toContain('软件开发')
    expect(defaultHtml).toContain('业务任务')

    const business: ProjectGroup = {
      ...group,
      projectType: 'business',
      workspaceRoot: '/data/sales',
      repositories: [],
      environments: [],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' },
        { agentId: 'dev', name: 'Dev', role: 'developer' },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
      ],
    }
    const html = renderToStaticMarkup(<ProjectGroupDialog client={client} group={business} onClose={() => {}} onSaved={() => {}} />)
    expect(html).toContain('业务工作目录')
    expect(html).not.toContain('远程地址')
    expect(html).not.toContain('默认分支')
    expect(html).not.toContain('集成分支')
    expect(html).not.toContain('最终 worktree')
    expect(html).not.toContain('负责仓库')
  })

  it('renders a local-path repository even when the backend omits remoteUrl', () => {
    const localGroup: ProjectGroup = {
      ...group,
      repositories: [{ id: 'repo1', name: 'repo', localPath: '/work/local/repo', remoteUrl: undefined as unknown as string, defaultBranch: 'main', integrationBranch: 'main' }],
    }
    const html = renderToStaticMarkup(<ProjectGroupDialog client={client} group={localGroup} onClose={() => {}} onSaved={() => {}} />)
    expect(html).toContain('value="/work/local/repo"')
  })

  it('expands legacy multi-repository bindings into independent developer assignments', () => {
    const editGroup: ProjectGroup = {
      ...group,
      repositories: [
        { ...group.repositories[0], id: 'repo1', name: 'obs-pdp' },
        { ...group.repositories[0], id: 'repo2', name: 'obs-pdp-sdk' },
      ],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' },
        { agentId: 'dev', name: 'Dev', role: 'developer', repositories: [
          { repositoryId: 'repo1', worktreePath: '/work/ag-dev/obs-pdp' },
          { repositoryId: 'repo2', worktreePath: '/work/ag-dev/obs-pdp-sdk' },
        ] },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
      ],
    }
    const html = renderToStaticMarkup(<ProjectGroupDialog client={client} group={editGroup} onClose={() => {}} onSaved={() => {}} />)
    expect((html.match(/class="project-developer-assignment"/g) || []).length).toBe(2)
    expect((html.match(/<label>工作目录/g) || []).length).toBe(2)
    expect((html.match(/<label>项目子路径/g) || []).length).toBe(2)
    expect(html).toContain('obs-pdp')
    expect(html).toContain('obs-pdp-sdk')
    expect(html).toContain('/work/ag-dev/obs-pdp')
    expect(html).toContain('value="/work/team"')
  })
  it('shows human spec confirmation and leader messaging during clarification', () => {
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={requirement()} onChanged={() => {}} />)
    expect(html).toContain('确认需求并编写整体方案')
    expect(html).toContain('发送给负责人')
    expect(html).toContain('需求确认')
    expect(html).toContain('class="project-stage-jumps"')
    expect(html).toContain('搜索协作消息…')
    expect(html).toContain('id="project-req1-messages"')
  })
  it('collapses completed requirement analysis and execution by default', () => {
    const active = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={requirement()} onChanged={() => {}} />)
    expect(active).toContain('<details id="project-req1-analysis" class="project-panel-section project-collapsible-section" open="">')

    const completed = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={requirement({
      status: 'verifying', phase: 'human_verification', spec: 'Confirmed requirement',
      tasks: [{ id: 'T1', kind: 'development', title: 'Task', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev', status: 'succeeded', attempt: 1, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' }],
    })} onChanged={() => {}} />)
    expect(completed).toContain('class="project-panel-section project-collapsible-section"')
    expect(completed).not.toMatch(/<details[^>]*project-collapsible-section[^>]*open=""/)
  })

  it('renders requirements whose optional collection fields are null', () => {
    const sparse = requirement({ tasks: null as unknown as ProjectRequirement['tasks'], reviews: null as unknown as ProjectRequirement['reviews'], deployments: null as unknown as ProjectRequirement['deployments'], messages: null as unknown as ProjectRequirement['messages'] })
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={sparse} onChanged={() => {}} />)
    expect(html).toContain('需求确认')
    expect(html).toContain('协作消息')
  })

  it('renders the editable overall solution document before plan confirmation and locks it for later stages', () => {
    const pending = requirement({
      status: 'solution_pending',
      phase: 'leader_solution',
      solutionDocument: '# Overall Solution\nKeep the API stable.',
    })
    const pendingHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={pending} onChanged={() => {}} />)
    expect(pendingHtml).toContain('整体方案文档')
    expect(pendingHtml).toContain('确认整体方案并生成计划')
    expect(pendingHtml).toContain('Keep the API stable.')

    const confirmed = requirement({
      status: 'plan_pending',
      phase: 'leader_plan',
      solutionDocument: '# Overall Solution\nKeep the API stable.',
      solutionVersion: 1,
      solutionConfirmedAt: '2026-12-23T00:00:00Z',
    })
    const confirmedHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={confirmed} onChanged={() => {}} />)
    expect(confirmedHtml).toContain('整体方案文档 · v1')
    expect(confirmedHtml).toContain('Keep the API stable.')
  })

  it('renders human conflict assignment, disagreement and verification controls', () => {
    const conflict = requirement({
      status: 'conflict', blockReason: 'merge_conflict',
      conflict: { repositoryId: 'repo1', targetBranch: 'main', sourceBranches: ['project/req1/T1'], conflictFiles: ['README.md'], originalTaskId: 'T1', createdAt: '' },
      tasks: [{ id: 'T1', kind: 'development', title: 'Task', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev', status: 'succeeded', attempt: 1, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' }],
    })
    const conflictHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={conflict} onChanged={() => {}} />)
    expect(conflictHtml).toContain('合并冲突')
    expect(conflictHtml).toContain('指定修复')
    expect(conflictHtml).toContain('Dev2')
    expect(conflictHtml).not.toContain('value="dev"')

    const disagreement = requirement({
      status: 'blocked', blockReason: 'review_disagreement',
      tasks: [{ id: 'T1', kind: 'development', title: 'Task', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev', status: 'blocked', blockedReason: 'review_disagreement', leaderDecision: 'approve', reviewerDecision: 'rework', attempt: 1, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' }],
    })
    const disagreementHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={disagreement} onChanged={() => {}} />)
    expect(disagreementHtml).toContain('审查分歧')
    expect(disagreementHtml).toContain('等待人工裁决')
    expect(disagreementHtml).toContain('前往裁决')
    expect(disagreementHtml).not.toContain('需求阻塞：</strong>review_disagreement')

    const verifying = requirement({ status: 'verifying', phase: 'human_verification', deployments: [{ id: 'd1', environmentId: 'env1', environmentName: 'Preview', repositoryId: 'repo1', branch: 'project/req1/verify', commitSha: 'abc123', status: 'ready', url: 'https://preview.example', createdAt: '', updatedAt: '' }] })
    const verifyHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={verifying} onChanged={() => {}} />)
    expect(verifyHtml).toContain('打开验证环境')
    expect(verifyHtml).toContain('验收通过')
    expect(verifyHtml).toContain('驳回返工')

    const verifyingWithoutDeploy = requirement({ status: 'verifying', phase: 'human_verification', deployments: [], verifyBranches: { repo1: 'project/req1/verify' }, verifyCommits: { repo1: 'abc123' } })
    const noDeployHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={verifyingWithoutDeploy} onChanged={() => {}} />)
    expect(noDeployHtml).toContain('验证分支')
    expect(noDeployHtml).toContain('project/req1/verify')
    expect(noDeployHtml).toContain('验收通过')
    expect(noDeployHtml).toContain('驳回返工')
  })

  it('provides a plan editor entry to add a missing independent reviewer', () => {
    const plan = requirement({
      status: 'plan_pending', phase: 'leader_plan', teamProposals: [],
      tasks: [{ id: 'T1', kind: 'development', title: 'Task', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev', status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' }],
    })
    const noReviewerGroup: ProjectGroup = { ...group, members: group.members.filter(member => member.role !== 'reviewer') }
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={noReviewerGroup} requirement={plan} onChanged={() => {}} />)
    expect(html).toContain('添加独立审查 Agent')
    expect(html).toContain('当前没有独立审查 Agent')
  })

  it('renders business output directories and deliverables without Git or verification branches', () => {
    const businessGroup: ProjectGroup = {
      ...group,
      projectType: 'business',
      workspaceRoot: '/data/sales',
      repositories: [],
      environments: [],
      members: [
        { agentId: 'leader', name: 'Lead', role: 'leader' },
        { agentId: 'dev', name: 'Dev', role: 'developer' },
        { agentId: 'reviewer', name: 'Reviewer', role: 'reviewer' },
      ],
    }
    const businessRequirement = requirement({
      status: 'verifying', phase: 'human_verification', deployments: [], verifyBranches: {},
      tasks: [{
        id: 'T1', kind: 'development', title: 'Create report', description: 'Build report', assigneeAgentId: 'dev',
        workDir: '/data/sales', outputDir: 'outputs/req1/T1', deliverablePaths: ['report.xlsx', 'charts/summary.png'],
        executionSummary: 'Created the report', status: 'succeeded', attempt: 1, autoRetries: 0, reworkCount: 0,
        lastProgressAt: '', createdAt: '', updatedAt: '',
      }],
    })
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={businessGroup} requirement={businessRequirement} onChanged={() => {}} />)
    expect(html).toContain('outputs/req1/T1')
    expect(html).toContain('report.xlsx')
    expect(html).toContain('charts/summary.png')
    expect(html).toContain('交付物')
    expect(html).not.toContain('仓库 T1')
    expect(html).not.toContain('验证分支')
  })

  it('renders editable team proposals and confirms creation with the plan', () => {
    const plan = requirement({
      status: 'plan_pending', phase: 'leader_plan', planSummary: '先创建团队再派发',
      teamProposals: [{ id: 'new-dev', role: 'developer', name: 'obs-dev', type: 'codex', model: 'gpt-5', binary: 'codex', approvalPolicy: 'ask', description: '负责 OBS 后端开发', repositoryId: 'repo1', projectSubpath: 'repo', workspaceRoot: '/work/team' }],
      tasks: [{ id: 'T1', kind: 'development', title: 'Task', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'new-dev', worktreePath: '/work/team/repo', status: 'pending', attempt: 0, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' }],
    })
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={plan} onChanged={() => {}} />)
    expect(html).toContain('团队提案')
    expect(html).toContain('新建 Agent')
    expect(html).toContain('选择已有 Agent')
    expect(html).toContain('确认计划并开始')
    expect(html).toContain('负责 OBS 后端开发')
  })

  it('shows which agent is executing each task and offers a conversation jump', () => {
    const running = requirement({
      status: 'executing', phase: 'task_execution', spec: 'Spec',
      leaderSessionId: 'ps-leader', leaderTurnId: 'tn-leader', reviewerSessionId: 'ps-reviewer',
      tasks: [
        { id: 'T1', kind: 'development', title: 'Core', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev', sessionId: 'ps-dev', status: 'running', turnActive: true, attempt: 1, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' },
        { id: 'T2', kind: 'development', title: 'Review me', description: 'd', repositoryId: 'repo1', assigneeAgentId: 'dev2', sessionId: 'ps-dev2', status: 'reviewer_review', turnActive: true, attempt: 1, autoRetries: 0, reworkCount: 0, lastProgressAt: '', createdAt: '', updatedAt: '' },
      ],
    })
    const html = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={running} onChanged={() => {}} />)
    expect(html).toContain('aria-label="正在执行"')
    expect(html).toContain('负责人执行中')
    expect(html).toContain('Lead')
    expect(html).toContain('独立审查中')
    expect(html).toContain('Reviewer')
    expect(html).toContain('任务执行')
    expect(html).toContain('2 个进行中')
    expect(html).toContain('执行 Agent')
    expect(html).toContain('Dev')
    expect(html).toContain('审查中')
    expect((html.match(/查看对话/g) || []).length).toBeGreaterThanOrEqual(4)
  })

  it('renders inline auto-create fields for type, binary, model and workspace directory', () => {
    const input = { ...defaultQuickAgent('codex'), name: 'obs-dev', workdir: '/work/team' }
    const html = renderToStaticMarkup(<InlineAgentCreateFields input={input} runnerAvailable={false} onChange={() => {}} />)
    for (const text of ['名称', '类型', 'Binary', '模型', '工作目录', '审批策略', '描述']) expect(html).toContain(text)
    expect(html).toContain('value="/work/team"')
  })
})
