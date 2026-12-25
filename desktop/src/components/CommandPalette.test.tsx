import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { CommandPalette } from './CommandPalette'

const state = vi.hoisted(() => ({
  locale: 'zh-CN',
  agents: [{
    id: 'a1',
    name: 'Alpha',
    owner: 'chen',
    type: 'codex',
    description: 'Review changes',
    status: 'online',
  }],
  selectedAgentId: 'a1',
  mode: 'local',
  serviceState: 'ready',
}))

vi.mock('../store/useAppStore', () => ({
  useAppStore: (selector?: (value: unknown) => unknown) => {
    const store = {
      ...state,
      setPage: vi.fn(),
      setSettingsTab: vi.fn(),
      setLocale: vi.fn(),
      selectAgent: vi.fn(() => Promise.resolve()),
      newSession: vi.fn(),
      activateLocal: vi.fn(() => Promise.resolve()),
    }
    return selector ? selector(store) : store
  },
}))

describe('CommandPalette', () => {
  it('renders navigation, actions, and Agents in one searchable command surface', () => {
    const html = renderToStaticMarkup(
      <CommandPalette
        open
        onClose={() => undefined}
        onQuickStart={() => undefined}
        onConnectRemote={() => undefined}
      />,
    )
    expect(html).toContain('class="command-palette"')
    expect(html).toContain('搜索页面、Agent 或操作…')
    expect(html).toContain('页面')
    expect(html).toContain('操作')
    expect(html).toContain('快捷启动 Agent')
    expect(html).toContain('新建会话')
    expect(html).toContain('chen/Alpha')
    expect(html).toContain('codex · 在线')
    expect(html).toContain('<kbd>Enter</kbd>')
    expect(html.indexOf('>工作区<')).toBeLessThan(html.indexOf('>项目组<'))
    expect(html.indexOf('>项目组<')).toBeLessThan(html.indexOf('>群聊<'))
    expect(html.indexOf('>群聊<')).toBeLessThan(html.indexOf('>并行对比<'))
  })
})
