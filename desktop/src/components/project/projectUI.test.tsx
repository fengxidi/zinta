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
    for (const text of ['项目信息', '仓库', '本地路径', '成员与工作目录', '部署环境', '统一工作目录', '工作目录', '项目子路径', '添加开发 Agent', '负责人', '独立审查']) expect(html).toContain(text)
    expect(html).toContain('新建 Agent 时默认使用此目录')
    expect(html).toContain('新建负责人')
    expect(html).toContain('新建独立审查 Agent')
    expect(html).not.toContain('在 repo 的长期 worktree')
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
    expect(html).toContain('确认需求并生成计划')
    expect(html).toContain('发送给负责人')
    expect(html).toContain('需求确认')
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
    expect(renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={disagreement} onChanged={() => {}} />)).toContain('审查分歧')

    const verifying = requirement({ status: 'verifying', phase: 'human_verification', deployments: [{ id: 'd1', environmentId: 'env1', environmentName: 'Preview', repositoryId: 'repo1', branch: 'project/req1/verify', commitSha: 'abc123', status: 'ready', url: 'https://preview.example', createdAt: '', updatedAt: '' }] })
    const verifyHtml = renderToStaticMarkup(<RequirementPanel client={client} group={group} requirement={verifying} onChanged={() => {}} />)
    expect(verifyHtml).toContain('打开验证环境')
    expect(verifyHtml).toContain('验收通过')
    expect(verifyHtml).toContain('驳回返工')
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

  it('renders inline auto-create fields for type, binary, model and workspace directory', () => {
    const input = { ...defaultQuickAgent('codex'), name: 'obs-dev', workdir: '/work/team' }
    const html = renderToStaticMarkup(<InlineAgentCreateFields input={input} runnerAvailable={false} onChange={() => {}} />)
    for (const text of ['名称', '类型', 'Binary', '模型', '工作目录', '审批策略', '描述']) expect(html).toContain(text)
    expect(html).toContain('value="/work/team"')
  })
})
