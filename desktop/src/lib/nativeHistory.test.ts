import { describe, expect, it, vi } from 'vitest'
import { deleteNativeSession, messagesFromNativeHistory } from './nativeHistory'
import { runnerControl } from './tauri'

vi.mock('./tauri', () => ({ runnerControl: vi.fn() }))
const runnerControlMock = vi.mocked(runnerControl)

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

  it('deletes a native session through Runner control', async () => {
    runnerControlMock.mockResolvedValue({ ok: true })
    const agent = {
      id: 'ag-1', name: 'codex', ownerId: 'u-1', type: 'codex', description: '', visibility: 'private' as const,
      conn: { mode: 'ws-connector', native: { workdir: '/workspace', model: 'gpt-5' } },
      policy: {}, status: 'online' as const, createdAt: '', updatedAt: '',
    }
    await deleteNativeSession(agent, 'native-1')
    expect(runnerControlMock).toHaveBeenCalledWith({
      op: 'delete-session',
      type: 'codex',
      config: agent.conn.native,
      sessionId: 'native-1',
    })
  })
})
