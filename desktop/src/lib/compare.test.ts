import { describe, expect, it } from 'vitest'
import type { Agent } from '../types'
import { applyCompareEvent, compareStatusFromEnd, createCompareRun } from './compare'

const agent = (id: string, name: string): Agent => ({
  id,
  name,
  ownerId: 'u-1',
  type: 'codex',
  description: '',
  visibility: 'private',
  conn: { mode: 'ws-connector', native: { workdir: '/tmp/repo' } },
  policy: {},
  status: 'online',
  createdAt: '',
  updatedAt: '',
})

describe('parallel compare helpers', () => {
  it('creates independent runs for each agent', () => {
    const first = createCompareRun(agent('a-1', 'codex-a'), 'fix tests', 100)
    const second = createCompareRun(agent('a-2', 'codex-b'), 'fix tests', 100)
    expect(first.id).not.toBe(second.id)
    expect(first.message.status).toBe('streaming')
    expect(second.agent.id).toBe('a-2')
  })

  it('folds events into only the targeted run', () => {
    const run = createCompareRun(agent('a-1', 'codex-a'), 'fix tests', 100)
    const next = applyCompareEvent(run, { type: 'text', text: 'hello' })
    expect(next.message.content).toBe('hello')
    expect(run.message.content).toBe('')
    expect(compareStatusFromEnd('canceled')).toBe('canceled')
  })
})
