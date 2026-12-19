export interface TerminalKeyEventLike {
  key: string
  code?: string
  ctrlKey?: boolean
  altKey?: boolean
  shiftKey?: boolean
  metaKey?: boolean
  isComposing?: boolean
}

const KEY_ALIASES: Record<string, string> = {
  Left: 'ArrowLeft',
  Right: 'ArrowRight',
  Up: 'ArrowUp',
  Down: 'ArrowDown',
  Esc: 'Escape',
  Del: 'Delete',
}

const ARROW_FINALS: Record<string, string> = {
  ArrowUp: 'A',
  ArrowDown: 'B',
  ArrowRight: 'C',
  ArrowLeft: 'D',
}

const FUNCTION_CODES: Record<string, number> = {
  F5: 15,
  F6: 17,
  F7: 18,
  F8: 19,
  F9: 20,
  F10: 21,
  F11: 23,
  F12: 24,
}

const FUNCTION_SS3: Record<string, string> = {
  F1: 'P',
  F2: 'Q',
  F3: 'R',
  F4: 'S',
}

function modifierBits(event: TerminalKeyEventLike): number {
  return (event.shiftKey ? 1 : 0)
    | (event.altKey ? 2 : 0)
    | (event.ctrlKey ? 4 : 0)
}

/**
 * Produce an xterm input sequence for keys that some WebKitGTK builds report
 * without the legacy keyCode that xterm.js relies on. Returning null means
 * xterm's own key handling should continue.
 */
export function terminalKeySequence(
  event: TerminalKeyEventLike,
  applicationCursorKeys: boolean,
): string | null {
  if (event.isComposing || event.metaKey) return null

  const key = KEY_ALIASES[event.key] ?? event.key
  const bits = modifierBits(event)
  const modifier = bits + 1
  const modified = bits > 0

  if (ARROW_FINALS[key]) {
    if (modified) return `\x1b[1;${modifier}${ARROW_FINALS[key]}`
    return `${applicationCursorKeys ? '\x1bO' : '\x1b['}${ARROW_FINALS[key]}`
  }

  if (key === 'Home' || key === 'End') {
    const final = key === 'Home' ? 'H' : 'F'
    if (modified) return `\x1b[1;${modifier}${final}`
    return `${applicationCursorKeys ? '\x1bO' : '\x1b['}${final}`
  }

  if (key === 'Insert') {
    return modified ? null : '\x1b[2~'
  }

  if (key === 'Delete') {
    return modified ? `\x1b[3;${modifier}~` : '\x1b[3~'
  }

  if (key === 'PageUp' || key === 'PageDown') {
    if (event.shiftKey) return null
    const code = key === 'PageUp' ? 5 : 6
    return event.ctrlKey ? `\x1b[${code};${modifier}~` : `\x1b[${code}~`
  }

  if (FUNCTION_SS3[key]) {
    return modified
      ? `\x1b[1;${modifier}${FUNCTION_SS3[key]}`
      : `\x1bO${FUNCTION_SS3[key]}`
  }

  if (FUNCTION_CODES[key]) {
    return modified
      ? `\x1b[${FUNCTION_CODES[key]};${modifier}~`
      : `\x1b[${FUNCTION_CODES[key]}~`
  }

  if (key === 'Escape') return event.altKey ? '\x1b\x1b' : '\x1b'
  if (key === 'Enter') return event.altKey ? '\x1b\r' : '\r'
  if (key === 'Backspace') {
    const base = event.ctrlKey ? '\b' : '\x7f'
    return event.altKey ? `\x1b${base}` : base
  }
  if (key === 'Tab') {
    if (event.altKey) return null
    return event.shiftKey ? '\x1b[Z' : '\t'
  }

  if (event.ctrlKey && !event.altKey && !event.shiftKey && key.length === 1) {
    const lower = key.toLowerCase()
    if (lower >= 'a' && lower <= 'z') {
      return String.fromCharCode(lower.charCodeAt(0) - 96)
    }
    if (key === ' ' || key === '@') return '\x00'
    if (key === '[') return '\x1b'
    if (key === '\\') return '\x1c'
    if (key === ']') return '\x1d'
    if (key === '^') return '\x1e'
    if (key === '_') return '\x1f'
  }

  return null
}
