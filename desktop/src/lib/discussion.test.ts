import { describe, expect, it } from 'vitest'
import { applyDiscussionEvent, discussionRefreshDelay, effectiveStageExecutions, executionMessage, mergeDiscussionHistory, resolveDiscussionSelection, sameDiscussionSnapshot, summarySources, canRetry, canResumeDiscussion, connectionScope, emptyEvents, memberDisabledReason, orderedExecutions, pendingGroupApproval, validateConfig, validateTopic, type Discussion, type DiscussionEvent, type DiscussionExecution, type GroupConfig } from './discussion'
import type { Agent } from '../types'

import { members, config, execution, discussion } from './discussion.fixtures'
const event = (seq: number, text: string, extra: Partial<DiscussionEvent> = {}): DiscussionEvent => ({ discussionId: 'd1', seq, revision: 1, type: 'execution_event', executionId: 'e1', turnSeq: seq, event: { type: 'text', text }, ...extra })

describe('group event reducer', () => {
  it('deduplicates group and child sequences while advancing the reconnect cursor', () => {
    let state = applyDiscussionEvent(emptyEvents('d1'), event(1, 'hello'))
    state = applyDiscussionEvent(state, event(1, 'hello'))
    state = applyDiscussionEvent(state, event(2, 'hello', { turnSeq: 1 }))
    state = applyDiscussionEvent(state, event(3, ' world'))
    expect(state.messages.e1.content).toBe('hello world')
    expect(state.lastSeq).toBe(3)
    expect(applyDiscussionEvent(state, event(4, 'leak', { discussionId: 'other' }))).toBe(state)
  })
  it('isolates executions and retains tools and thinking after final output', () => {
    let state = emptyEvents('d1')
    state = applyDiscussionEvent(state, event(1, '', { event: { type: 'thinking', text: 'reasoning' } }))
    state = applyDiscussionEvent(state, event(2, '', { event: { type: 'tool_call', text: 'input', toolCallId: 'tool', toolName: 'read' } }))
    state = applyDiscussionEvent(state, event(3, '', { event: { type: 'tool_result', text: 'evidence', toolCallId: 'tool', toolStatus: 'completed' } }))
    state = applyDiscussionEvent(state, event(4, '', { event: { type: 'result', text: 'answer' } }))
    state = applyDiscussionEvent(state, event(5, 'another agent', { executionId: 'e2', turnSeq: 1 }))
    expect(state.messages.e1.content).toBe('answer')
    expect(state.messages.e1.thinking).toBe('reasoning')
    expect(state.messages.e1.toolCalls?.[0].output).toBe('evidence')
    expect(state.messages.e2.content).toBe('another agent')
  })
  it('marks execution finished immediately without losing rich output or awaiting a snapshot', () => {
    let state = applyDiscussionEvent(emptyEvents('d1'), event(1, '', { event: { type: 'thinking', text: 'reasoning' } }))
    state = applyDiscussionEvent(state, event(2, '', { event: { type: 'status', text: '模型请求失败，正在重试（1/10）' } }))
    expect(state.messages.e1.statusText).toContain('正在重试')
    state = applyDiscussionEvent(state, event(3, '', { type: 'execution_finished', event: undefined }))
    expect(state.messages.e1.status).toBe('done')
    expect(state.messages.e1.statusText).toBeUndefined()
    expect(state.messages.e1.thinking).toBe('reasoning')
    state = applyDiscussionEvent(state, event(4, 'late final output'))
    expect(state.messages.e1.status).toBe('done')
    expect(state.messages.e1.content).toBe('late final output')
  })
  it('keeps history unchanged when a new revision starts', () => {
    const initial = applyDiscussionEvent(emptyEvents('d1'), event(1, 'old'))
    const next = applyDiscussionEvent(initial, event(2, 'new', { executionId: 'retry', revision: 2, turnSeq: 1 }))
    expect(initial.messages.retry).toBeUndefined()
    expect(next.messages.e1.content).toBe('old')
    expect(next.messages.retry.content).toBe('new')
  })
})

describe('group UI policy', () => {
  it('allows one retry per logical failed execution only after termination', () => {
    expect(canRetry(discussion, execution)).toBe(true)
    for (const status of ['pending', 'running', 'canceling']) expect(canRetry({ ...discussion, status }, execution)).toBe(false)
    expect(canRetry(discussion, { ...execution, status: 'succeeded' })).toBe(false)
    expect(canRetry({ ...discussion, executions: [execution, { ...execution, id: 'retry', revision: 2, attempt: 2 }] }, execution)).toBe(false)
    expect(canRetry({ ...discussion, callCount: 10 }, execution)).toBe(false)
    // Other failed members remain retryable after a different member created a revision.
    expect(canRetry({ ...discussion, activeRevision: 2 }, execution)).toBe(true)
  })
  it('counts summary retries by frozen input hash rather than all regenerated summaries', () => {
    const old = { ...execution, kind: 'summary', inputHash: 'old-input' }
    const oldRetry = { ...old, id: 'old-retry', attempt: 2, revision: 2 }
    const regenerated = { ...old, id: 'regenerated', inputHash: 'new-input', revision: 3, attempt: 3 }
    const d = { ...discussion, executions: [old, oldRetry, regenerated], activeRevision: 3 }
    expect(canRetry(d, regenerated)).toBe(true)
    expect(canRetry(d, old)).toBe(false)
    expect(canRetry({ ...d, executions: [...d.executions, { ...regenerated, id: 'same-input-retry', attempt: 4 }] }, regenerated)).toBe(false)
    expect(canRetry({ ...d, status: 'running' }, regenerated)).toBe(false)
    expect(canRetry({ ...d, callCount: 10 }, regenerated)).toBe(false)
    expect(canRetry(d, { ...regenerated, status: 'succeeded' })).toBe(false)
    expect(canRetry({ ...d, activeRevision: 4 }, regenerated)).toBe(false)
    expect(canRetry({ ...discussion, activeRevision: 2, executions: [old] }, old)).toBe(false)
  })
  it('continues counting member retries across changed input hashes', () => {
    const memberRetry = { ...execution, id: 'retry', revision: 2, inputHash: 'changed-input' }
    expect(canRetry({ ...discussion, executions: [execution, memberRetry] }, memberRetry)).toBe(false)
  })
  it('offers phase resume only for an interrupted discussion explicitly authorized by the backend', () => {
    expect(canResumeDiscussion({ ...discussion, status: 'interrupted', canResume: true })).toBe(true)
    expect(canResumeDiscussion({ ...discussion, status: 'interrupted', canResume: false })).toBe(false)
    expect(canResumeDiscussion({ ...discussion, status: 'interrupted' })).toBe(false)
    for (const status of ['pending', 'running', 'canceling', 'completed', 'partial', 'failed', 'canceled', 'timed_out']) {
      expect(canResumeDiscussion({ ...discussion, status, canResume: true })).toBe(false)
    }
  })
  it('only offers pending approvals for active executions in the active revision', () => {
    const e = { ...execution, status: 'waiting_approval' }
    const m = { id: 'e1', role: 'assistant' as const, content: '', approvals: [{ id: 'approval', status: 'pending' as const }] }
    expect(pendingGroupApproval({ ...discussion, status: 'running' }, e, m)?.id).toBe('approval')
    for (const status of ['partial', 'canceling', 'canceled', 'interrupted']) expect(pendingGroupApproval({ ...discussion, status }, e, m)).toBeUndefined()
    expect(pendingGroupApproval({ ...discussion, status: 'running', activeRevision: 2 }, e, m)).toBeUndefined()
    expect(pendingGroupApproval({ ...discussion, status: 'running' }, execution, m)).toBeUndefined()
  })
  it('orders by round and snapshot member order rather than output arrival', () => {
    const executions = [{ ...execution, id: 'b', agentId: 'b' }, { ...execution, id: 'summary', kind: 'summary', round: 0 }, { ...execution, id: 'r2', round: 2 }, execution]
    expect(orderedExecutions({ ...discussion, executions }, 1).map(e => e.id)).toEqual(['e1', 'b', 'r2', 'summary'])
    expect(orderedExecutions({ ...discussion, executions }, 2)).toEqual([])
  })
  it('treats capability support as authoritative, including configured-type reasons', () => {
    const agent = { id: 'a', type: 'codex', status: 'online' } as Agent
    expect(memberDisabledReason(agent, [])).not.toBe('')
    expect(memberDisabledReason(agent, [{ agentId: 'a', supported: false, reason: 'static MCP cannot be isolated' }])).toContain('static MCP')
    expect(memberDisabledReason(agent, [{ agentId: 'a', supported: true, reason: '' }])).toBe('')
    expect(memberDisabledReason(agent, [{ agentId: 'a', supported: false, reason: 'pure mode disabled', toolsSupported: true }], true)).toBe('')
    expect(memberDisabledReason(agent, [{ agentId: 'a', supported: true, reason: '' }], true)).toContain('升级 Hub')
    expect(memberDisabledReason({ ...agent, status: 'offline' }, [{ agentId: 'a', supported: false, reason: 'pure mode disabled', toolsSupported: true }], true)).toBe('Agent 不在线')
  })
  it('validates distinct membership, moderator, rounds, timeout and UTF-8 limits', () => {
    expect(validateConfig(config)).toBe('')
    expect(validateConfig({ ...config, members: [members[0], members[0]] })).not.toBe('')
    expect(validateConfig({ ...config, moderatorAgentId: 'outsider' })).not.toBe('')
    expect(validateConfig({ ...config, maxRounds: 3 })).not.toBe('')
    expect(validateConfig({ ...config, timeoutSeconds: 1801 })).not.toBe('')
    expect(validateTopic({ ...discussion, idempotencyKey: '', topic: '中'.repeat(10923) })).toContain('32 KiB')
    expect(validateTopic({ ...discussion, idempotencyKey: '', topic: '中'.repeat(10922) })).toBe('')
  })
  it('separates hub, profile, identity and token without exposing credentials in scope', async () => {
    const base = await connectionScope('remote', 'p1', 'https://hub', 'u1', 'secret')
    expect(base).not.toContain('secret')
    expect(await connectionScope('remote', 'p1', 'https://hub', 'u1', 'secret')).toBe(base)
    for (const args of [ ['remote', 'p2', 'https://hub', 'u1', 'secret'], ['remote', 'p1', 'https://other', 'u1', 'secret'], ['remote', 'p1', 'https://hub', 'u2', 'secret'], ['remote', 'p1', 'https://hub', 'u1', 'rotated'] ]) {
      expect(await connectionScope(...args as [string, string, string, string, string])).not.toBe(base)
    }
  })
})


describe('complete replay and cross-revision summary sources', () => {
  it('keeps the bounded snapshot until replay catches up, then retains the complete result', () => {
    const full = 'x'.repeat(80 * 1024) + ' full-result-tail'
    const e = { ...execution, status: 'succeeded', lastTurnSeq: 10, output: full.slice(0, 64 * 1024) + '[truncated]' }
    const events = emptyEvents('d1')
    events.messages.e1 = { id: 'e1', role: 'assistant', content: 'partial replay', thinking: 'reasoning' }
    events.turnSeqs.e1 = 9
    expect(executionMessage(e, events).content).toBe(e.output)
    events.messages.e1.content = full
    events.turnSeqs.e1 = 10
    expect(executionMessage(e, events).content).toBe(full)
    expect(executionMessage(e, events).thinking).toBe('reasoning')
    events.turnSeqs.e1 = 11
    expect(executionMessage(e, events).content).toBe(full)
    expect(executionMessage(e, emptyEvents('d1')).content).toBe(e.output)
  })
  it('shows live text when no snapshot output is available', () => {
    const events = emptyEvents('d1')
    events.messages.e1 = { id: 'e1', role: 'assistant', content: 'live text' }
    events.turnSeqs.e1 = 1
    expect(executionMessage({ ...execution, status: 'running', lastTurnSeq: 2 }, events).content).toBe('live text')
  })
  it('includes successful earlier members after summary-only retry and respects the selected revision', () => {
    const a = { ...execution, status: 'succeeded' }
    const b = { ...a, id: 'b', agentId: 'b', turnId: 'tb' }
    const summary = { ...a, id: 'summary', kind: 'summary', revision: 2 }
    const later = { ...b, id: 'b-retry', revision: 3, attempt: 2 }
    const d = { ...discussion, executions: [later, summary, b, a] }
    expect(summarySources(d, 2).map(e => e.id)).toEqual(['e1', 'b'])
    expect(summarySources(d, 3).map(e => e.id)).toEqual(['e1', 'b-retry'])
  })
  it('replaces retried member sources without hiding unchanged members or reviving superseded successes', () => {
    const a = { ...execution, status: 'succeeded' }
    const b = { ...a, id: 'b', agentId: 'b' }
    const retry = { ...a, id: 'retry', revision: 2, attempt: 2 }
    expect(summarySources({ ...discussion, executions: [a, b, retry] }, 2).map(e => e.id)).toEqual(['retry', 'b'])
    expect(summarySources({ ...discussion, executions: [a, b, { ...retry, status: 'failed' }] }, 2).map(e => e.id)).toEqual(['b'])
  })
  it('keeps completed earlier stages visible when a later revision retries only one step', () => {
    const roundOne = { ...execution, id: 'r1', agentId: 'a', round: 1, revision: 1, status: 'succeeded' }
    const retry = { ...execution, id: 'r2-retry', agentId: 'b', round: 2, revision: 2, attempt: 2, status: 'succeeded' }
    const summary = { ...execution, id: 'summary', kind: 'summary', round: 0, revision: 2, status: 'succeeded' }
    const stages = effectiveStageExecutions({ ...discussion, activeRevision: 2, executions: [roundOne, retry, summary] }, 2)
    expect(stages.members.map(e => e.id)).toEqual(['r1', 'r2-retry'])
    expect(stages.summary?.id).toBe('summary')
  })
})

describe('group refresh policy', () => {
  it('uses a slower fallback poll after a discussion settles', () => {
    expect(discussionRefreshDelay('running')).toBe(5000)
    expect(discussionRefreshDelay('canceling')).toBe(5000)
    expect(discussionRefreshDelay('completed')).toBe(15000)
    expect(discussionRefreshDelay(undefined)).toBe(15000)
  })
  it('merges first-page updates without dropping older history or regressing versions', () => {
    const older = { ...discussion, id: 'older', createdAt: '2026-12-18T10:00:00Z', version: 3 }
    const newer = { ...discussion, id: 'newer', createdAt: '2026-12-18T11:00:00Z', version: 2 }
    const stale = { ...newer, version: 1, status: 'running' }
    const updated = { ...newer, version: 4, status: 'completed' }
    const created = { ...discussion, id: 'created', createdAt: '2026-12-18T12:00:00Z', version: 1 }
    const merged = mergeDiscussionHistory([older, newer], [stale, updated, created])
    expect(merged.map(item => item.id)).toEqual(['created', 'newer', 'older'])
    expect(merged.find(item => item.id === 'newer')).toEqual(updated)
  })
  it('keeps the current history reference when a poll returns unchanged versions', () => {
    const current = [
      { ...discussion, id: 'newer', createdAt: '2026-12-18T11:00:00Z', version: 4 },
      { ...discussion, id: 'older', createdAt: '2026-12-18T10:00:00Z', version: 3 },
    ]
    const incoming = current.map(item => ({ ...item }))
    const merged = mergeDiscussionHistory(current, incoming)
    expect(merged).toBe(current)
    expect(merged[0]).toBe(current[0])
  })
  it('compares discussion snapshots without serializing the full payload', () => {
    const base = { ...discussion, executions: [{ ...execution, output: 'complete output' }] }
    expect(sameDiscussionSnapshot(base, { ...base })).toBe(true)
    expect(sameDiscussionSnapshot(base, { ...base, lastSeq: base.lastSeq + 1 })).toBe(false)
    expect(sameDiscussionSnapshot(base, {
      ...base,
      executions: [{ ...base.executions[0], status: 'succeeded' }],
    })).toBe(false)
  })
  it('recovers from a stale restored discussion id without overriding a valid selection', () => {
    const items = [{ ...discussion, id: 'd1' }, { ...discussion, id: 'd2' }]
    expect(resolveDiscussionSelection('d1', items, 'd2')).toBe('d1')
    expect(resolveDiscussionSelection('stale', items, 'd2')).toBe('d2')
    expect(resolveDiscussionSelection('stale', items, '')).toBe('d1')
    expect(resolveDiscussionSelection('', [], '')).toBe('')
  })
})
