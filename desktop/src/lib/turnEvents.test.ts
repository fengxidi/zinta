import { beforeEach, describe, expect, it, vi } from 'vitest'
import { HubClient } from './api'
import { httpFetch } from './tauri'
import type { ChatEvent, EndFrame } from '../types'

vi.mock('./tauri', () => ({ httpFetch: vi.fn() }))
const fetchMock = vi.mocked(httpFetch)
const client = new HubClient('https://hub', 'token')
const end: EndFrame = { type: 'end', turnId: 't1', sessionId: 's1', status: 'done' }
const PAGE_LIMIT = 2000
const events = (count: number) => Array.from({ length: count }, (_, i): ChatEvent => ({ type: 'text', text: String(i + 1), seq: i + 1, turnId: 't1' }))
const response = (frames: Array<ChatEvent | EndFrame>) => new Response(frames.map(frame => JSON.stringify(frame)).join('\n'))
beforeEach(() => { fetchMock.mockReset() })

describe('complete Turn event replay', () => {
  it('replays large turns in small pages and reports end only once', async () => {
    const all = events(PAGE_LIMIT + 51)
    fetchMock.mockImplementation(async input => {
      const url = new URL(String(input))
      expect(url.pathname).toBe('/api/v1/turns/t%2F1/events')
      expect(url.searchParams.get('limit')).toBe(String(PAGE_LIMIT))
      const after = Number(url.searchParams.get('after'))
      const page = all.filter(event => event.seq! > after).slice(0, PAGE_LIMIT)
      return response(page.length < PAGE_LIMIT ? [...page, end] : page)
    })
    const received: ChatEvent[] = []
    const onEnd = vi.fn()
    expect(await client.turnEvents('t/1', { onEvent: event => received.push(event), onEnd })).toEqual(end)
    expect(received).toEqual(all)
    expect(fetchMock.mock.calls.map(([input]) => new URL(String(input)).searchParams.get('after'))).toEqual(['0', String(PAGE_LIMIT)])
    expect(onEnd).toHaveBeenCalledExactlyOnceWith(end)
  })
  it('requests the next page when the total is an exact multiple of the page limit', async () => {
    fetchMock.mockResolvedValueOnce(response(events(PAGE_LIMIT))).mockResolvedValueOnce(response([end]))
    expect(await client.turnEvents('t1')).toEqual(end)
    expect(String(fetchMock.mock.calls[1][0])).toContain(`after=${PAGE_LIMIT}`)
  })
  it('accepts an unlimited live stream with its end in a single request', async () => {
    const all = events(450)
    fetchMock.mockResolvedValue(response([...all, end]))
    const onEvent = vi.fn()
    expect(await client.turnEvents('t1', { onEvent })).toEqual(end)
    expect(onEvent).toHaveBeenCalledTimes(450)
    expect(fetchMock).toHaveBeenCalledOnce()
  })
  it('rejects empty, bodyless or repeated pages without an end instead of looping', async () => {
    for (const stalled of [response([]), new Response(null), response(events(200))]) {
      fetchMock.mockReset()
      fetchMock.mockResolvedValueOnce(response(events(200))).mockResolvedValueOnce(stalled)
      const onEvent = vi.fn()
      const onEnd = vi.fn()
      await expect(client.turnEvents('t1', { onEvent, onEnd })).rejects.toMatchObject({ code: 'turn_events_no_progress' })
      expect(fetchMock).toHaveBeenCalledTimes(2)
      expect(onEvent).toHaveBeenCalledTimes(200)
      expect(onEnd).not.toHaveBeenCalled()
    }
  })
  it('honors an already aborted signal without fetching', async () => {
    const controller = new AbortController()
    controller.abort()
    await expect(client.turnEvents('t1', {}, controller.signal)).rejects.toMatchObject({ name: 'AbortError' })
    expect(fetchMock).not.toHaveBeenCalled()
  })
  it('stops between pages without sending a backend cancellation', async () => {
    fetchMock.mockResolvedValue(response(events(200)))
    const controller = new AbortController()
    const onEnd = vi.fn()
    await expect(client.turnEvents('t1', {
      onEvent: event => { if (event.seq === 200) controller.abort() }, onEnd,
    }, controller.signal)).rejects.toMatchObject({ name: 'AbortError' })
    expect(fetchMock).toHaveBeenCalledOnce()
    expect(onEnd).not.toHaveBeenCalled()
  })
  it('cancels a blocked response reader promptly and releases its lock', async () => {
    const cancel = vi.fn()
    const body = new ReadableStream<Uint8Array>({ cancel })
    fetchMock.mockResolvedValue(new Response(body))
    const controller = new AbortController()
    const replay = client.turnEvents('t1', {}, controller.signal)
    const rejected = expect(replay).rejects.toMatchObject({ name: 'AbortError' })
    await Promise.resolve()
    controller.abort()
    await rejected
    expect(cancel).toHaveBeenCalledOnce()
    expect(body.locked).toBe(false)
    expect(fetchMock).toHaveBeenCalledOnce()
  })
})
