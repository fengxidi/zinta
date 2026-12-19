import { describe, expect, it, vi } from 'vitest'
import { readGroupNavigation, writeGroupNavigation } from './groupNavigation'

describe('group navigation isolation', () => {
  it('restores per-group selection only for the same connection scope', () => {
    const setItem = vi.fn()
    vi.stubGlobal('localStorage', { getItem: () => null, setItem })
    const navigation = { groupId: 'g1', discussions: { g1: 'd1', g2: 'd2' } }
    writeGroupNavigation('digest-a', navigation)
    writeGroupNavigation('digest-b', { groupId: 'other', discussions: { other: 'd3' } })
    expect(readGroupNavigation('digest-a')).toEqual(navigation)
    expect(readGroupNavigation('digest-b').groupId).toBe('other')
    expect(readGroupNavigation('digest-c')).toEqual({ groupId: '', discussions: {} })
    expect(JSON.parse(setItem.mock.calls[0][1])).toEqual(navigation)
    vi.unstubAllGlobals()
  })
  it('survives storage restrictions without persisting transcripts or credentials', () => {
    vi.stubGlobal('localStorage', { getItem: () => { throw new Error('disabled') }, setItem: () => { throw new Error('disabled') } })
    expect(() => writeGroupNavigation('restricted', { groupId: 'g', discussions: { g: 'd' } })).not.toThrow()
    expect(readGroupNavigation('restricted').discussions.g).toBe('d')
    vi.unstubAllGlobals()
  })
})
