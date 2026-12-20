import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { ChatView } from './ChatView'

vi.mock('../store/useAppStore', () => {
  const agent = {
    id: 'ag-1',
    name: 'alpha',
    owner: 'alice',
    type: 'codex',
    description: '',
    visibility: 'public',
    conn: { mode: 'ws-connector', native: {} },
    policy: {},
    status: 'online',
    createdAt: '',
    updatedAt: '',
  }
  return {
    useAppStore: () => ({
      agents: [agent],
      selectedAgentId: agent.id,
      sessions: [],
      nativeSessions: [],
      activeSessionId: null,
      messages: [{
        id: 'm-1',
        role: 'assistant',
        content: '',
        status: 'streaming',
        turnId: 'tn-1',
        thinking: 'reasoning in progress',
        toolCalls: [{ id: 'tool-1', name: 'read', detail: 'file.ts', status: 'running' }],
      }],
      streaming: true,
      activeTurnId: 'tn-1',
      selectAgent: vi.fn(),
      newSession: vi.fn(),
      openSession: vi.fn(),
      openNativeSession: vi.fn(),
      sendMessage: vi.fn(),
      cancelTurn: vi.fn(),
      decideApproval: vi.fn(),
      updateAgentModel: vi.fn(),
    }),
  }
})

vi.mock('../lib/agentModels', () => ({
  useAgentModels: () => ({ models: [], loading: false, error: '', refresh: vi.fn() }),
  withCurrentModel: () => [],
}))

vi.mock('./Markdown', () => ({ Markdown: ({ content }: { content: string }) => <div>{content}</div> }))

describe('ChatView', () => {
  it('keeps streaming thinking and tool execution collapsed by default', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="thinking-block"')
    expect(html).toContain('class="tool-group"')
    expect(html).toContain('进行中')
    expect(html).toContain('工具操作')
    expect(html).toContain('执行中')
    expect(html).toContain('class="tool-operation tool-operation-details running"')
    expect(html).not.toMatch(/<details[^>]*class="tool-operation[^"]*"[^>]*open/)
    expect(html).not.toMatch(/<details[^>]*class="(?:thinking-block|tool-group)"[^>]*open/)
  })

  it('shows duration metadata without changing the collapsed tool structure', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('工具操作')
    expect(html).toContain('1 项')
    expect(html).toContain('执行中')
  })

  it('keeps history in the right rail and only uses a session selector as narrow fallback', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="chat-side panel"')
    expect(html).toContain('最近会话')
    expect(html).toContain('class="chat-session-fallback"')
    expect(html).not.toContain('class="chat-toolbar-controls"')
    expect(html.match(/aria-label="切换会话"/g)).toHaveLength(1)
  })

  it('renders per-file and bulk review actions for workspace changes', () => {
    const html = renderToStaticMarkup(
      <ChatView
        onQuickStart={() => undefined}
        workspaceMode
        changedFiles={[{ path: 'src/a.ts', status: 'M', indexStatus: ' ', worktreeStatus: 'M', additions: 3, deletions: 1, binary: false, untracked: false, conflicted: false }]}
        onApplyFile={() => undefined}
        onRejectFile={() => undefined}
        onApplyAll={() => undefined}
        onRejectAll={() => undefined}
      />,
    )
    expect(html).toContain('应用全部')
    expect(html).toContain('拒绝全部')
    expect(html).toContain('>应用<')
    expect(html).toContain('>拒绝<')
  })
})
