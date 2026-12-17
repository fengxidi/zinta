import { describe, expect, it } from 'vitest'
import { applyChatEvent } from './chatEvents'
import type { ChatMessage } from '../types'

const assistant = (): ChatMessage => ({
  id: 'a-1',
  role: 'assistant',
  content: '',
  status: 'streaming',
})

describe('applyChatEvent', () => {
  it('keeps tool calls when a final result replaces the streamed text', () => {
    let message = assistant()
    message = applyChatEvent(message, { type: 'text', text: 'working...' })
    message = applyChatEvent(message, { type: 'tool_call', toolName: 'bash -lc ls', text: '{"command":"ls"}', seq: 2, turnId: 'tn-1' })
    message = applyChatEvent(message, { type: 'result', text: '完成' })
    expect(message.content).toBe('完成')
    expect(message.toolCalls).toEqual([
      { id: 'tool-tn-1-2-0', name: 'bash -lc ls', detail: '{"command":"ls"}' },
    ])
  })

  it('retains multiple calls independently', () => {
    let message = assistant()
    message = applyChatEvent(message, { type: 'tool_call', toolName: 'read', text: '', seq: 1 })
    message = applyChatEvent(message, { type: 'tool_call', toolName: 'edit', text: '', seq: 2 })
    expect(message.toolCalls).toHaveLength(2)
    expect(message.toolCalls?.map((tool) => tool.name)).toEqual(['read', 'edit'])
  })

  it('adds pending approval requests and marks the matching request resolved', () => {
    let message = assistant()
    message = applyChatEvent(message, {
      type: 'approval_request',
      text: '',
      approval: { id: 'ap-1', kind: 'command', title: '运行命令', command: 'rm -rf build' },
    })
    expect(message.approvals?.[0].status).toBe('pending')
    message = applyChatEvent(message, {
      type: 'approval_resolved',
      text: '',
      approval: { id: 'ap-1', decision: 'accept', scope: 'once' },
    })
    expect(message.approvals?.[0]).toMatchObject({ id: 'ap-1', status: 'accepted', decision: 'accept' })
  })

  it('merges tool output into the matching tool operation', () => {
    let message = assistant()
    message = applyChatEvent(message, {
      type: 'tool_call',
      text: '{"command":"ls"}',
      toolCallId: 'call-1',
      toolName: 'shell',
      toolStatus: 'running',
    })
    message = applyChatEvent(message, {
      type: 'tool_result',
      text: 'README.md\npackage.json',
      toolCallId: 'call-1',
      toolName: 'shell',
      toolStatus: 'completed',
    })
    expect(message.toolCalls).toEqual([{
      id: 'call-1',
      name: 'shell',
      detail: '{"command":"ls"}',
      output: 'README.md\npackage.json',
      status: 'completed',
    }])
  })

  it('accumulates thinking without mixing it into the final answer', () => {
    let message = assistant()
    message = applyChatEvent(message, { type: 'thinking', text: '先检查' })
    message = applyChatEvent(message, { type: 'thinking', text: '再修改' })
    message = applyChatEvent(message, { type: 'result', text: '完成' })
    expect(message.thinking).toBe('先检查再修改')
    expect(message.content).toBe('完成')
  })
})
