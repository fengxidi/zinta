import { describe, expect, it } from 'vitest'
import { terminalKeySequence } from './terminalKeys'

describe('terminal key sequences', () => {
  it('maps arrows in normal and application cursor modes', () => {
    expect(terminalKeySequence({ key: 'ArrowLeft' }, false)).toBe('\x1b[D')
    expect(terminalKeySequence({ key: 'ArrowRight' }, true)).toBe('\x1bOC')
    expect(terminalKeySequence({ key: 'ArrowUp', ctrlKey: true }, true)).toBe('\x1b[1;5A')
  })

  it('maps navigation and editing keys', () => {
    expect(terminalKeySequence({ key: 'Escape' }, false)).toBe('\x1b')
    expect(terminalKeySequence({ key: 'Tab', shiftKey: true }, false)).toBe('\x1b[Z')
    expect(terminalKeySequence({ key: 'Delete' }, false)).toBe('\x1b[3~')
    expect(terminalKeySequence({ key: 'PageDown' }, false)).toBe('\x1b[6~')
  })

  it('maps control combinations without relying on keyCode', () => {
    expect(terminalKeySequence({ key: 'c', ctrlKey: true }, false)).toBe('\x03')
    expect(terminalKeySequence({ key: 'z', ctrlKey: true }, false)).toBe('\x1a')
    expect(terminalKeySequence({ key: ' ', ctrlKey: true }, false)).toBe('\x00')
  })

  it('leaves text and IME composition to xterm', () => {
    expect(terminalKeySequence({ key: 'a' }, false)).toBeNull()
    expect(terminalKeySequence({ key: 'ArrowLeft', isComposing: true }, false)).toBeNull()
  })
})
