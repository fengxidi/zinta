import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { DiscussionActions } from './DiscussionActions'
import { GroupDialog } from './GroupDialog'
import { DiscussionTimeline } from './DiscussionTimeline'
import { TranscriptDialog } from './TranscriptDialog'
import { TopicForm } from './TopicForm'
import { discussion, execution, config } from '../../lib/discussion.fixtures'
import { emptyEvents, type GroupConversation } from '../../lib/discussion'
import { HubClient } from '../../lib/api'

// Browser Markdown sanitization is outside these Node-only UI policy tests.
vi.mock('../Markdown', () => ({ Markdown: ({ content }: { content: string }) => <div>{content}</div> }))

const actions = { onRetry: vi.fn(), onTranscript: vi.fn(), onApproval: vi.fn(), onCancelTurn: vi.fn() }
describe('group rendered UI', () => {
  it('presents discussion mode as two explicit choices in the group editor', () => {
    const html = renderToStaticMarkup(<GroupDialog client={{} as unknown as HubClient} onClose={() => {}} onSaved={() => {}} />)
    for (const text of ['讨论设置', '成员与职责', '纯文本讨论', '允许工具与命令', '搜索名称、类型或 ID']) expect(html).toContain(text)
  })
  it('renders phase resume only when interrupted and backend canResume is true', () => {
    const props = { busy: false, archived: false, onCancel: vi.fn(), onResume: vi.fn() }
    const eligible = { ...discussion, status: 'interrupted', canResume: true }
    expect(renderToStaticMarkup(<DiscussionActions discussion={eligible} {...props} />)).toContain('继续未完成阶段')
    for (const d of [{ ...eligible, canResume: false }, { ...eligible, canResume: undefined }, { ...eligible, status: 'completed' }, { ...eligible, status: 'running' }]) {
      expect(renderToStaticMarkup(<DiscussionActions discussion={d} {...props} />)).not.toContain('继续未完成阶段')
    }
    for (const disabled of [{ busy: true }, { archived: true }]) {
      const html = renderToStaticMarkup(<DiscussionActions discussion={eligible} {...props} {...disabled} />)
      expect(html).toMatch(/<button[^>]*disabled=""[^>]*>继续未完成阶段/)
    }
  })
  it('renders rich output, tools, summary limitations and read-only transcript entry', () => {
    const events = emptyEvents('d1')
    events.messages.e1 = { id: 'e1', role: 'assistant', content: 'member response', statusText: '模型请求失败，正在重试（2/10）', thinking: 'reasoning', toolCalls: [{ id: 'tool', name: 'read', detail: 'file', output: 'evidence', status: 'completed' }] }
    const html = renderToStaticMarkup(<DiscussionTimeline discussion={{ ...discussion, allowTools: true }} events={events} busy={false} {...actions} />)
    for (const text of ['允许工具', 'Alpha', '第 1 轮', '模型请求失败，正在重试（2/10）', 'member response', '工具操作', 'evidence', '思考过程', 'Conclusion', 'missing evidence', '查看完整子会话', '重试此执行']) expect(html).toContain(text)
    expect(html).toContain('<details class="group-thinking">')
    expect(html).toContain('<details class="group-tools">')
    expect(html).toContain('成员独立作答')
    expect(html).toContain('id="discussion-d1-round-1"')
    expect(html).not.toContain('group-revision-inline')
    expect(html).not.toMatch(/<details[^>]*class="group-(?:thinking|tools)"[^>]*open/)
    expect(html).not.toContain('alertdialog')
    expect(html).toContain('class="group-timeline-bar"')
    expect(html).toContain('搜索讨论内容…')
    expect(html).toContain('Ctrl/⌘+F')
  })
  it('renders one moderator conclusion instead of repeating the summary card', () => {
    const member = { ...execution, status: 'succeeded', output: 'member answer' }
    const summary = { ...execution, id: 'summary', kind: 'summary', round: 0, status: 'succeeded', output: 'Conclusion' }
    const html = renderToStaticMarkup(<DiscussionTimeline discussion={{ ...discussion, executions: [member, summary] }} events={emptyEvents('d1')} busy={false} {...actions} />)
    expect(html).toContain('第 1 轮 · 独立分析')
    expect(html).toContain('group-summary-speaker')
    expect(html).toContain('查看总结子会话')
    expect((html.match(/Conclusion/g) || []).length).toBe(1)
  })
  it('renders full replay beyond the terminal snapshot limit', () => {
    const full = 'x'.repeat(70 * 1024) + 'full transcript tail'
    const e = { ...execution, status: 'succeeded', output: full.slice(0, 64 * 1024) + '[truncated]', lastTurnSeq: 12 }
    const events = emptyEvents('d1')
    events.messages.e1 = { id: 'e1', role: 'assistant', content: full }
    events.turnSeqs.e1 = 12
    const html = renderToStaticMarkup(<DiscussionTimeline discussion={{ ...discussion, executions: [e] }} events={events} busy={false} {...actions} />)
    expect(html).toContain('full transcript tail')
    expect(html).not.toContain('[truncated]')
  })
  it('renders earlier successful source links when only the summary was retried', () => {
    const d = { ...discussion, activeRevision: 2, executions: [{ ...execution, status: 'succeeded' }, { ...execution, id: 'summary-2', kind: 'summary', revision: 2 }] }
    const html = renderToStaticMarkup(<DiscussionTimeline discussion={d} events={emptyEvents('d1')} busy={false} {...actions} />)
    expect(html).toContain('href="#execution-e1"')
    for (const text of ['href="#execution-e1"', '>修订 1<', '>第 1 轮<', '>Alpha<', '>t1<', '>查看历史发言<']) expect(html).toContain(text)
    expect(html).toContain('id="execution-e1"')
    expect(html).toContain('沿用修订 1')
  })
  it('labels summary retry and preserves access to partial historical revisions', () => {
    const history = { ...discussion, activeRevision: 2, executions: [{ ...execution, kind: 'summary', revision: 2 }], revisions: [discussion.revisions[0], { ...discussion.revisions[0], revision: 2, summary: '' }] }
    const html = renderToStaticMarkup(<DiscussionTimeline discussion={history} events={emptyEvents('d1')} busy={false} {...actions} />)
    expect(html).toContain('重试总结')
    expect(html).toContain('部分结果')
    expect(html).toContain('（历史）')
    expect(html).toContain('尚无最终总结')
  })
  it('shows the existing approval dialog only in an active matching execution', () => {
    const events = emptyEvents('d1')
    events.messages.e1 = { id: 'e1', role: 'assistant', content: '', approvals: [{ id: 'approval', status: 'pending', command: 'read', kind: 'command' }] }
    const active = { ...discussion, status: 'running', executions: [{ ...execution, status: 'waiting_approval' }] }
    expect(renderToStaticMarkup(<DiscussionTimeline discussion={active} events={events} busy={false} {...actions} />)).toContain('alertdialog')
    expect(renderToStaticMarkup(<DiscussionTimeline discussion={{ ...active, status: 'canceling' }} events={events} busy={false} {...actions} />)).not.toContain('alertdialog')
  })
  it('never adds a chat composer or approval controls to the child transcript overlay', () => {
    const html = renderToStaticMarkup(<TranscriptDialog client={new HubClient('https://hub', '')} execution={execution} onClose={() => {}} />)
    expect(html).toContain('只读')
    expect(html).not.toContain('<textarea')
    expect(html).not.toContain('alertdialog')
  })
  it('keeps next-topic drafts editable while blocking submit during an active discussion', () => {
    const html = renderToStaticMarkup(<TopicForm group={config as GroupConversation} disabled busy={false} onSubmit={async () => true} />)
    expect(html).toContain('可编辑下一次草稿')
    expect(html).toContain('纯文本模式')
    expect(renderToStaticMarkup(<TopicForm group={{ ...config, allowTools: true } as GroupConversation} disabled busy={false} onSubmit={async () => true} />)).toContain('工具模式')
    expect(html).toMatch(/<button[^>]*disabled=""/)
    expect(html).not.toMatch(/<textarea[^>]*disabled/)
  })
})
