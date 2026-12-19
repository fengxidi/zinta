import { beforeEach, describe, expect, it, vi } from 'vitest'
import { HubClient } from './api'
import { httpFetch } from './tauri'
import { config, discussion } from './discussion.fixtures'
import type { DiscussionEvent, GroupConversation } from './discussion'
vi.mock('./tauri', () => ({ httpFetch: vi.fn() }))
const fetchMock = vi.mocked(httpFetch)
const client = new HubClient('https://hub', 'private-token')
const group = { ...config, id: 'g/1', version: 7 } as GroupConversation
beforeEach(() => fetchMock.mockReset())

describe('group API contract', () => {
  it('sends full config and version for PATCH, and only version for archive', async () => {
    fetchMock.mockImplementation(async () => new Response(JSON.stringify(group)))
    await client.saveGroup(config, group)
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub/api/v1/groups/g%2F1')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('PATCH')
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string)).toEqual({ ...config, version: 7 })
    await client.archiveGroup(group)
    expect(JSON.parse(fetchMock.mock.calls[1][1]?.body as string)).toEqual({ version: 7 })
  })
  it('deletes a group by encoded id and accepts 204', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))
    await expect(client.deleteGroup('g/1')).resolves.toBeUndefined()
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub/api/v1/groups/g%2F1')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('DELETE')
  })
  it('returns full 202 discussion and reuses the caller idempotency key', async () => {
    fetchMock.mockImplementation(async () => new Response(JSON.stringify(discussion), { status: 202 }))
    const input = { topic: 'topic', context: 'context', expectedOutcome: 'outcome', parentDiscussionId: 'parent', maxRounds: 2, timeoutSeconds: 900, idempotencyKey: 'stable' }
    expect(await client.createDiscussion('g1', input)).toEqual(discussion)
    expect(JSON.parse(fetchMock.mock.calls[0][1]?.body as string)).toEqual(input)
    expect(await client.retryExecution('d1', 'e1')).toEqual(discussion)
    expect(await client.cancelDiscussion('d1')).toEqual(discussion)
  })
  it('resumes missing phases through the discussion endpoint and returns the full 202 snapshot', async () => {
    const resumed = { ...discussion, status: 'pending', canResume: false, version: 2 }
    fetchMock.mockResolvedValue(new Response(JSON.stringify(resumed), { status: 202 }))
    expect(await client.resumeDiscussion('d/1')).toEqual(resumed)
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub/api/v1/discussions/d%2F1/resume')
    expect(fetchMock.mock.calls[0][1]).toMatchObject({ method: 'POST', body: '{}' })
  })
  it('reads capability and pagination envelopes', async () => {
    const page = { items: [], nextCursor: 'next' }
    fetchMock.mockImplementation(async () => new Response(JSON.stringify(page)))
    expect(await client.listGroups('a/b')).toEqual(page)
    expect(fetchMock.mock.calls[0][0]).toContain('cursor=a%2Fb')
    expect(await client.listDiscussions('g/1', 'next')).toEqual(page)
    expect(await client.groupCapabilities()).toEqual(page)
    expect(fetchMock.mock.calls[2][0]).toBe('https://hub/api/v1/groups/capabilities')
  })
  it('decodes fragmented UTF-8 and nested turn events, including an unterminated end frame', async () => {
    const event = { type: 'execution_event', discussionId: 'd1', seq: 3, revision: 1, executionId: 'e1', event: { type: 'text', text: '中文' } }
    const end = { type: 'end', status: 'completed', lastSeq: 3 }
    const bytes = new TextEncoder().encode(JSON.stringify(event) + '\n' + JSON.stringify(end))
    fetchMock.mockResolvedValue(new Response(new ReadableStream({ start(controller) { for (const byte of bytes) controller.enqueue(new Uint8Array([byte])); controller.close() } })))
    const events: DiscussionEvent[] = []
    expect(await client.discussionEvents('d1', 2, event => events.push(event), new AbortController().signal)).toEqual(end)
    expect(events).toEqual([event])
    expect(fetchMock.mock.calls[0][0]).toContain('after=2')
    expect(fetchMock.mock.calls[0][1]?.headers).toMatchObject({ Authorization: 'Bearer private-token' })
  })
  it('aborts subscription without sending a cancel request', async () => {
    const canceled = vi.fn()
    fetchMock.mockResolvedValue(new Response(new ReadableStream({ cancel: canceled })))
    const controller = new AbortController()
    const promise = client.discussionEvents('d1', 0, () => {}, controller.signal)
    await Promise.resolve()
    controller.abort()
    await promise
    expect(canceled).toHaveBeenCalledOnce()
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(fetchMock.mock.calls[0][1]?.method).toBeUndefined()
  })
  it('preserves backend conflict details', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ error: { code: 'version_conflict', message: 'config changed' } }), { status: 409 }))
    await expect(client.saveGroup(config, group)).rejects.toMatchObject({ status: 409, code: 'version_conflict', message: 'config changed' })
  })
})
