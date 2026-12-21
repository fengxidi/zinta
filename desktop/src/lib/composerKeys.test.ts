import { describe, expect, it } from 'vitest'
import { isImeComposing, shouldSubmitOnComposerKey } from './composerKeys'

describe('composer key handling', () => {
  it('submits on plain Enter and allows Shift+Enter for a newline', () => {
    expect(shouldSubmitOnComposerKey({ key: 'Enter' }, false)).toBe(true)
    expect(shouldSubmitOnComposerKey({ key: 'Enter', shiftKey: true }, false)).toBe(false)
    expect(shouldSubmitOnComposerKey({ key: 'a' }, false)).toBe(false)
  })

  it('does not submit while an IME is composing a candidate', () => {
    expect(isImeComposing({ key: 'Enter', isComposing: true }, false)).toBe(true)
    expect(isImeComposing({ key: 'Enter', keyCode: 229 }, false)).toBe(true)
    expect(isImeComposing({ key: 'Enter' }, true)).toBe(true)
    expect(shouldSubmitOnComposerKey({ key: 'Enter', isComposing: true }, false)).toBe(false)
    expect(shouldSubmitOnComposerKey({ key: 'Enter', keyCode: 229 }, false)).toBe(false)
    expect(shouldSubmitOnComposerKey({ key: 'Enter' }, true)).toBe(false)
  })
})
