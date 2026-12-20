import { beforeEach, describe, expect, it, vi } from 'vitest'
import { HubClient } from './api'
import { httpFetch } from './tauri'

vi.mock('./tauri', () => ({ httpFetch: vi.fn() }))
const fetchMock = vi.mocked(httpFetch)
const client = new HubClient('https://hub', 'private-token')

beforeEach(() => fetchMock.mockReset())

describe('session API contract', () => {
  it('deletes a session by encoded id and accepts 204', async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 204 }))
    await expect(client.deleteSession('cs/1')).resolves.toBeUndefined()
    expect(fetchMock.mock.calls[0][0]).toBe('https://hub/api/v1/sessions/cs%2F1')
    expect(fetchMock.mock.calls[0][1]?.method).toBe('DELETE')
  })
})
