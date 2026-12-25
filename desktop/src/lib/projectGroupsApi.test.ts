import { beforeEach, describe, expect, it, vi } from 'vitest'
import { HubClient } from './api'
import { httpFetch } from './tauri'
import type { ProjectGroup, ProjectRequirement } from './projectGroups'

vi.mock('./tauri', () => ({ httpFetch: vi.fn() }))
const fetchMock = vi.mocked(httpFetch)
const client = new HubClient('https://hub.example', 'secret-token')
const group = { id: 'pg/1', version: 3, name: 'P', description: '', repositories: [], members: [], environments: [], ownerUserId: 'u1', status: 'active', activeRequirementId: '', createdAt: '', updatedAt: '' } as ProjectGroup
const requirement = { id: 'req/1', groupId: 'pg/1', version: 2, title: 'R', tasks: [], messages: [], reviews: [], deployments: [] } as unknown as ProjectRequirement

beforeEach(() => fetchMock.mockReset())

describe('project group API contract', () => {
  it('creates and updates a group with optimistic version and encoded ids', async () => {
    fetchMock.mockImplementation(async () => new Response(JSON.stringify(group)))
    const members = [{ agentId: 'dev', name: 'Dev', role: 'developer' as const, repositories: [{ repositoryId: 'repo1', workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp', worktreePath: '/work/ag-dev/obs-pdp' }] }]
    await client.createProjectGroup({ name: 'P', description: '', workspaceRoot: '/work/team', repositories: [], members })
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string)).toMatchObject({ workspaceRoot: '/work/team' })
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string).members[0].repositories[0]).toMatchObject({ workspaceRoot: '/work/ag-dev', projectSubpath: 'obs-pdp', worktreePath: '/work/ag-dev/obs-pdp' })
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub.example/api/v1/project-groups')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('POST')
    await client.updateProjectGroup(group, { name: 'P2', description: '', repositories: [], members: [] })
    expect(fetchMock.mock.calls[1][0]).toBe('https://hub.example/api/v1/project-groups/pg%2F1')
    expect(JSON.parse(fetchMock.mock.calls[1][1]?.body as string)).toMatchObject({ name: 'P2', version: 3 })
  })
  it('covers requirement discussion, plan confirmation, cancel and verification routes', async () => {
    fetchMock.mockImplementation(async () => new Response(JSON.stringify(requirement), { status: 202 }))
    await client.createProjectRequirement('pg/1', 'Build it', 'idem-1')
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub.example/api/v1/project-groups/pg%2F1/requirements')
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string)).toEqual({ prompt: 'Build it', idempotencyKey: 'idem-1' })
    await client.confirmProjectSpec('req/1', 'scope', ['a'])
    await client.confirmProjectSolution('req/1', '# Overall plan')
    await client.updateProjectPlan('req/1', 'plan', [], [{ id: 'new-dev', role: 'developer', name: 'obs-dev', type: 'codex', description: '负责开发', repositoryId: 'repo1', projectSubpath: 'repo' }])
    await client.confirmProjectPlan('req/1')
    await client.cancelProjectTask('req/1', 'T1')
    await client.cancelProjectAttempt('req/1', 'T2')
    await client.cancelProjectRequirement('req/1')
    await client.verifyProjectRequirement('req/1', true, 'ok', [])
    expect(fetchMock.mock.calls.map(call => call[0])).toEqual([
      'https://hub.example/api/v1/project-groups/pg%2F1/requirements',
      'https://hub.example/api/v1/project-requirements/req%2F1/confirm-spec',
      'https://hub.example/api/v1/project-requirements/req%2F1/confirm-solution',
      'https://hub.example/api/v1/project-requirements/req%2F1/plan',
      'https://hub.example/api/v1/project-requirements/req%2F1/confirm-plan',
      'https://hub.example/api/v1/project-requirements/req%2F1/tasks/T1/cancel',
      'https://hub.example/api/v1/project-requirements/req%2F1/tasks/T2/cancel-attempt',
      'https://hub.example/api/v1/project-requirements/req%2F1/cancel',
      'https://hub.example/api/v1/project-requirements/req%2F1/verify',
    ])
    expect(fetchMock.mock.calls[3][1]?.method).toBe('PUT')
    expect(JSON.parse(fetchMock.mock.calls[3][1]?.body as string).agents[0]).toMatchObject({ id: 'new-dev', type: 'codex', repositoryId: 'repo1' })
  })
})
