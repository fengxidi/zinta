import { describe, expect, it } from 'vitest'
import { supportsThinking, thinkingOptions, withCurrentThinking } from './thinkingModes'

describe('thinking modes', () => {
  it('exposes adapter-specific levels', () => {
    expect(supportsThinking('codex')).toBe(true)
    expect(thinkingOptions('codex').map((item) => item.value)).toEqual(['', 'minimal', 'low', 'medium', 'high', 'xhigh'])
    expect(thinkingOptions('claudecode').map((item) => item.value)).toContain('max')
    expect(thinkingOptions('omp').map((item) => item.value)).toContain('xhigh')
    expect(supportsThinking('acp')).toBe(false)
  })

  it('keeps an existing custom value selectable', () => {
    expect(withCurrentThinking('codex', 'custom-level')).toContainEqual({
      value: 'custom-level',
      label: 'custom-level（当前配置）',
    })
    expect(withCurrentThinking('codex', 'high')).toEqual(thinkingOptions('codex'))
  })
})
