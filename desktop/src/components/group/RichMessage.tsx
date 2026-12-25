import { memo } from 'react'
import type { ChatMessage } from '../../types'
import { ActivityDetails } from '../ActivityDetails'
import { Markdown } from '../Markdown'

export const RichMessage = memo(function RichMessage({ message, active = false }: { message: ChatMessage; active?: boolean }) {
  return <>
    {message.statusText && <p className="group-progress-note">{message.statusText}</p>}
    {message.thinking && (
      <ActivityDetails key="thinking" className="group-thinking" summary={<>思考过程{active ? ' · 进行中' : ''}</>}>
        <pre>{message.thinking}</pre>
      </ActivityDetails>
    )}
    {!!message.toolCalls?.length && (
      <ActivityDetails key="tools" className="group-tools" summary={<>工具操作 · {message.toolCalls.length} 项</>}>
        {message.toolCalls.map(tool => <details key={tool.id}><summary>{tool.name} · {tool.status || (active ? '运行中' : '已记录')}</summary>{tool.detail && <pre>{tool.detail}</pre>}{tool.output && <pre>{tool.output}</pre>}</details>)}
      </ActivityDetails>
    )}
    {!!message.approvals?.length && <details className="group-approval-history"><summary>审批记录 · {message.approvals.length} 项</summary>{message.approvals.map(approval => <div key={approval.id}><strong>{approval.title || approval.kind || '审批'}</strong><span> · {({ pending: '等待审批', submitting: '提交中', accepted: '已允许', acceptForSession: '会话内允许', declined: '已拒绝', canceled: '已取消' }[approval.status])}</span>{approval.command && <pre>{approval.command}</pre>}</div>)}</details>}
    {message.content && <Markdown content={message.content} streaming={active} />}
  </>
})
