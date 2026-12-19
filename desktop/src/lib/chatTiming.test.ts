import { describe, expect, it } from 'vitest'
import { formatDuration, toolSummary } from './chatTiming'

describe('chatTiming', () => {
  it('shows shell commands and compact edit targets in folded tool rows', () => {
    expect(toolSummary({ name: 'bash', detail: '{"command":"npm test && npm run build"}' })).toBe('npm test && npm run build')
    expect(toolSummary({ name: 'edit', detail: '{"input":"@@:open src/core/collision.js\\n@@:find\\nold"}' })).toBe('edit src/core/collision.js')
    expect(toolSummary({ name: 'read', detail: '{"file_path":"README.md"}' })).toBe('read README.md')
  })

  it('formats short and long durations', () => {
    expect(formatDuration(420)).toBe('420ms')
    expect(formatDuration(2300)).toBe('2.3s')
    expect(formatDuration(65000)).toBe('1m 5s')
  })
})
