import { afterEach, describe, expect, it, vi } from 'vitest'
import { createEventBatcher } from './eventBatcher'

describe('createEventBatcher', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  it('delivers many events once in order after the batch window', () => {
    vi.useFakeTimers()
    const delivered: number[][] = []
    const batcher = createEventBatcher<number>((events) => delivered.push(events), 50)

    batcher.push(1)
    batcher.push(2)
    batcher.push(3)
    expect(delivered).toEqual([])

    vi.advanceTimersByTime(50)
    expect(delivered).toEqual([[1, 2, 3]])
  })

  it('flushes immediately before a terminal update and can be cleared on unmount', () => {
    vi.useFakeTimers()
    const delivered: string[][] = []
    const batcher = createEventBatcher<string>((events) => delivered.push(events), 50)

    batcher.push('partial')
    batcher.flush()
    expect(delivered).toEqual([['partial']])

    batcher.push('discarded')
    batcher.clear()
    vi.advanceTimersByTime(50)
    expect(delivered).toEqual([['partial']])
  })
})
