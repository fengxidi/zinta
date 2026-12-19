import { afterEach, describe, expect, it, vi } from 'vitest'
import { subscribeDiscussion } from './discussionSubscription'
import { discussion } from './discussion.fixtures'
import type { HubClient } from './api'

const handlers = () => ({ onEvent: vi.fn(), onRefresh: vi.fn(), onError: vi.fn() })
afterEach(() => vi.useRealTimers())
describe('discussion subscription lifecycle', () => {
  it('leaves completed streams closed across polling until new history exists', async () => {
    vi.useFakeTimers()
    const discussionEvents = vi.fn<HubClient['discussionEvents']>().mockImplementation(async (_id, _after, onEvent) => {
      onEvent({ discussionId: 'd1', seq: 4, revision: 1, type: 'discussion_finished' })
      return { type: 'end', status: 'completed', lastSeq: 4 }
    })
    const subscription = subscribeDiscussion({ discussionEvents }, 'd1', handlers())
    await Promise.resolve()
    for (let i = 0; i < 12; i++) {
      subscription.updateSnapshot({ ...discussion, status: 'completed', lastSeq: 4 })
      await vi.advanceTimersByTimeAsync(2500)
    }
    expect(discussionEvents).toHaveBeenCalledTimes(1)
    subscription.updateSnapshot({ ...discussion, status: 'completed', lastSeq: 5 })
    expect(discussionEvents).toHaveBeenCalledTimes(2)
    expect(discussionEvents.mock.calls[1][1]).toBe(4)
    subscription.stop()
  })
  it('restarts for an active revision even if its first event is not yet persisted', async () => {
    const discussionEvents = vi.fn<HubClient['discussionEvents']>().mockResolvedValue({ type: 'end', status: 'partial', lastSeq: 0 })
    const subscription = subscribeDiscussion({ discussionEvents }, 'd1', handlers())
    await Promise.resolve()
    subscription.updateSnapshot({ ...discussion, status: 'pending', activeRevision: 2, lastSeq: 0 })
    expect(discussionEvents).toHaveBeenCalledTimes(2)
    subscription.stop()
  })
  it('never skips history by advancing to a snapshot or end cursor', async () => {
    const discussionEvents = vi.fn<HubClient['discussionEvents']>().mockImplementation(async (_id, _after, onEvent) => {
      onEvent({ discussionId: 'd1', seq: 2, revision: 1, type: 'execution_event' })
      return { type: 'end', status: 'completed', lastSeq: 10 }
    })
    const subscription = subscribeDiscussion({ discussionEvents }, 'd1', handlers())
    await Promise.resolve()
    subscription.updateSnapshot({ ...discussion, lastSeq: 10 })
    expect(discussionEvents.mock.calls[1][1]).toBe(2)
    subscription.stop()
  })
  it('reconnects interrupted streams, serializes subscriptions, and stops on navigation', async () => {
    vi.useFakeTimers()
    const discussionEvents = vi.fn<HubClient['discussionEvents']>().mockResolvedValue(null)
    const subscription = subscribeDiscussion({ discussionEvents }, 'd1', handlers())
    subscription.updateSnapshot({ ...discussion, status: 'running', lastSeq: 4 })
    expect(discussionEvents).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1500)
    expect(discussionEvents).toHaveBeenCalledTimes(2)
    subscription.stop()
    expect(discussionEvents.mock.calls[1][3].aborted).toBe(true)
    subscription.updateSnapshot({ ...discussion, status: 'running', lastSeq: 5 })
    await vi.advanceTimersByTimeAsync(30000)
    expect(discussionEvents).toHaveBeenCalledTimes(2)
  })
})
