import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { TopBar } from './TopBar'

const state = vi.hoisted(() => ({
  page: 'workspace',
  conversations: {} as Record<string, { streaming: boolean }>,
  selectedAgentId: null as string | null,
  streaming: false,
}))

vi.mock('../store/useAppStore', () => ({
  useAppStore: () => ({
    page: state.page,
    mode: 'local',
    serviceState: 'ready',
    theme: 'graphite',
    conversations: state.conversations,
    selectedAgentId: state.selectedAgentId,
    streaming: state.streaming,
    customThemes: [{
      id: 'night-blue',
      name: '夜航蓝',
      colors: { background: '#101827', surface: '#1b2a42', text: '#edf4ff', accent: '#3b82f6' },
      createdAt: '2026-12-20T00:00:00.000Z',
      updatedAt: '2026-12-20T00:00:00.000Z',
    }],
    setTheme: vi.fn(),
    runningAgentCount: (() => {
      const ids = new Set(Object.entries(state.conversations)
      .filter(([, conversation]) => conversation.streaming)
      .map(([id]) => id))
      if (state.selectedAgentId && state.streaming) ids.add(state.selectedAgentId)
      return ids.size
    })(),
  }),
}))

describe('TopBar', () => {
  it('renders the page title and introduction in one horizontal title group with a docs entry', () => {
    state.page = 'workspace'
    const html = renderToStaticMarkup(<TopBar onQuickStart={() => undefined} onConnectRemote={() => undefined} />)
    expect(html).toContain('class="topbar-title"')
    expect(html).toContain('<h1>工作区</h1><p>本地 Git Worktree、Diff、合并与真实 PTY 终端</p>')
    expect(html).toContain('class="topbar-doc-link"')
    expect(html).toContain('使用文档')
    expect(html).toContain('查看「工作区」使用文档')
    expect(html).toContain('<optgroup label="自定义配色"><option value="custom:night-blue">夜航蓝</option></optgroup>')
    expect(html).not.toContain('快捷启动 Agent')
  })

  it('shows quick start only on pages that need the global entry', () => {
    for (const page of ['chat', 'groups', 'projects']) {
      state.page = page
      const html = renderToStaticMarkup(<TopBar onQuickStart={() => undefined} onConnectRemote={() => undefined} />)
      expect(html).toContain('快捷启动 Agent')
    }
    for (const page of ['compare', 'workspace', 'agents', 'settings', 'keys']) {
      state.page = page
      const html = renderToStaticMarkup(<TopBar onQuickStart={() => undefined} onConnectRemote={() => undefined} />)
      expect(html).not.toContain('快捷启动 Agent')
    }
  })

  it('shows a global running indicator for background tasks', () => {
    state.page = 'agents'
    state.conversations = { 'ag-1': { streaming: true } }
    const html = renderToStaticMarkup(<TopBar onQuickStart={() => undefined} onConnectRemote={() => undefined} />)
    expect(html).toContain('1 个任务处理中')
    expect(html).toContain('class="processing-spinner"')
    state.conversations = {}
  })
})
