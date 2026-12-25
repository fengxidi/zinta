import { useEffect, useState } from 'react'
import type { HubClient } from '../../lib/api'
import type { Discussion, DiscussionExecution } from '../../lib/discussion'
import { applyChatEvent } from '../../lib/chatEvents'
import type { ChatMessage, Turn } from '../../types'
import { Modal } from '../Modal'
import { RichMessage } from './RichMessage'

export function TranscriptDialog({ client, execution, discussion, onClose }: { client: HubClient; execution: DiscussionExecution; discussion?: Discussion; onClose: () => void }) {
  const [messages, setMessages] = useState<ChatMessage[]>([])
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  useEffect(() => {
    const controller = new AbortController()
    void (async () => {
      const inputs = new Map<string, string>([[execution.turnId, execution.input]])
      let source = discussion
      const parents = new Set<string>()
      while (source && !parents.has(source.id)) {
        parents.add(source.id)
        for (const item of source.executions || []) if (item.sessionId === execution.sessionId) inputs.set(item.turnId, item.input)
        if (!source.parentDiscussionId) break
        source = await client.getDiscussion(source.parentDiscussionId)
        if (controller.signal.aborted) return
      }
      let cursor = ''
      const turns: Turn[] = []
      const cursors = new Set<string>()
      do {
        cursors.add(cursor)
        const page = await client.listTurns(execution.sessionId, 100, cursor)
        if (controller.signal.aborted) return
        turns.push(...(page.items || []))
        cursor = page.nextCursor || ''
      } while (cursor && !cursors.has(cursor))
      turns.sort((a, b) => a.seq - b.seq)
      setMessages(turns.flatMap(turn => [
        { id: turn.id + '-input', role: 'user' as const, content: inputs.get(turn.id) || turn.prompt || turn.promptDigest },
        { id: turn.id, role: 'assistant' as const, content: '', turnId: turn.id },
      ]))
      await Promise.all(turns.map(async turn => {
        let message: ChatMessage = { id: turn.id, role: 'assistant', content: '', turnId: turn.id }
        const seen = new Set<number>()
        await client.turnEvents(turn.id, { onEvent: event => {
          if (controller.signal.aborted || (event.seq && seen.has(event.seq))) return
          if (event.seq) seen.add(event.seq)
          message = applyChatEvent(message, event)
          setMessages(old => old.map(m => m.id === turn.id ? message : m))
        } }, controller.signal)
      }))
    })().catch(e => { if (!controller.signal.aborted) setError(String(e)) }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [client, execution.sessionId, execution.turnId, execution.input])
  return <Modal title={`${execution.agentName} · 完整子会话（只读）`} subtitle={`会话 ${execution.sessionId} · 执行 ${execution.turnId} · 审批请返回群聊处理；历史输入从讨论快照恢复，缺失时展示服务端摘要。`} onClose={onClose} wide>
    <div className="group-transcript">{messages.map(message => <article className="group-transcript-message" key={message.id}><small>{message.role === 'user' ? '输入' : 'Agent'} · {message.turnId || message.id}</small><RichMessage message={message} /></article>)}</div>
    {loading && <p role="status">正在读取／订阅完整记录…</p>}{error && <p role="alert">{error}</p>}
  </Modal>
}
