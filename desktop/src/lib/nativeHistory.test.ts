import { describe, expect, it } from 'vitest'
import { messagesFromNativeHistory } from './nativeHistory'

describe('messagesFromNativeHistory', () => {
  it('groups replayed ACP chunks into user and assistant messages', () => {
    const messages = messagesFromNativeHistory([
      { type: 'user_message', text: 'please ', messageId: 'u1', at: '2026-12-19T10:00:00Z' },
      { type: 'user_message', text: 'fix it', messageId: 'u1', at: '2026-12-19T10:00:00.100Z' },
      { type: 'thinking', text: 'checking', messageId: 'a1', at: '2026-12-19T10:00:01Z' },
      { type: 'text', text: 'fixed', messageId: 'a1', at: '2026-12-19T10:00:03Z' },
      { type: 'tool_call', text: '{"command":"npm test"}', toolCallId: 't1', toolName: 'bash', toolStatus: 'running', at: '2026-12-19T10:00:01.500Z' },
      { type: 'tool_result', text: 'ok', toolCallId: 't1', toolName: 'bash', toolStatus: 'completed', at: '2026-12-19T10:00:02.500Z' },
    ])
    expect(messages).toHaveLength(2)
    expect(messages[0]).toMatchObject({ role: 'user', content: 'please fix it' })
    expect(messages[1]).toMatchObject({
      role: 'assistant',
      content: 'fixed',
      thinking: 'checking',
      status: 'done',
      durationMs: 2000,
    })
    expect(messages[1].toolCalls?.[0]).toMatchObject({ status: 'completed', durationMs: 1000 })
  })
})
