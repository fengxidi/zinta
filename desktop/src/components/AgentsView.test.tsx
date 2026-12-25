import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AgentsView } from './AgentsView'

const store = vi.hoisted(() => ({
  agents: [] as Array<Record<string, unknown>>,
  currentUser: null as { id: string; name: string } | null,
  conversations: {} as Record<string, { streaming: boolean }>,
}))

vi.mock('../store/useAppStore', () => ({
  useAppStore: () => ({
    agents: store.agents,
    currentUser: store.currentUser,
    selectedAgentId: 'ag-1',
    streaming: false,
    conversations: store.conversations,
    selectAgent: vi.fn(),
    checkAgent: vi.fn(),
    deleteAgent: vi.fn(),
    refreshAgents: vi.fn(),
    runningAgentIds: Object.entries(store.conversations)
      .filter(([, conversation]) => conversation.streaming)
      .map(([id]) => id)
      .sort()
      .join('\n'),
  }),
}))

const agent = {
  id: 'ag-1',
  name: 'alpha',
  ownerId: 'u-1',
  owner: 'alice',
  type: 'codex',
  description: '代码助手',
  visibility: 'public',
  conn: { mode: 'ws-connector', native: {} },
  policy: {},
  status: 'online',
  lastCheck: { at: '2026-12-20T10:00:00Z', ok: true, detail: 'codex 0.166' },
  createdAt: '',
  updatedAt: '',
}

describe('AgentsView', () => {
  beforeEach(() => {
    store.agents = []
    store.currentUser = { id: 'u-1', name: 'alice' }
    store.conversations = {}
  })

  it('renders a compact list header and dense row actions', () => {
    store.agents = [agent]
    store.conversations = { 'ag-1': { streaming: true } }
    const html = renderToStaticMarkup(<AgentsView onQuickStart={() => undefined} />)
    expect(html).toContain('class="panel agents-panel"')
    expect(html).not.toContain('Agent 控制台')
    expect(html).toContain('Agent 列表')
    expect(html).toContain('1 个')
    expect(html).toContain('可访问')
    expect(html).toContain('快捷启动 Agent')
    expect(html).toContain('alice/alpha')
    expect(html).toContain('Codex')
    expect(html).toContain('公开')
    expect(html).toContain('通过')
    expect(html).toContain('codex 0.166')
    expect(html).toContain('处理中')
    expect(html).toContain('aria-label="与 alpha 对话"')
    expect(html).toContain('aria-label="编辑 alpha"')
    expect(html).toContain('aria-label="检测 alpha"')
    expect(html).toContain('aria-label="删除 alpha"')
    expect(html).toContain('class="text-button agent-icon-action"')
  })

  it('shows an actionable empty state when no Agent exists', () => {
    const html = renderToStaticMarkup(<AgentsView onQuickStart={() => undefined} />)
    expect(html).toContain('还没有 Agent')
    expect(html).toContain('快捷启动一个本地 Agent')
    expect(html).toContain('<option value="online">在线</option>')
  })
})
