import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { Sidebar } from './Sidebar'

const state = vi.hoisted(() => ({
  locale: 'zh-CN',
  mode: 'local',
  serviceState: 'ready',
  page: 'chat',
  agents: [],
  profiles: [],
  activeProfileId: null as string | null,
  error: '',
}))

vi.mock('../store/useAppStore', () => ({
  useAppStore: (selector?: (value: unknown) => unknown) => {
    const store = {
      ...state,
      setPage: vi.fn(),
      activateLocal: vi.fn(() => Promise.resolve()),
      activateRemote: vi.fn(() => Promise.resolve()),
    }
    return selector ? selector(store) : store
  },
}))

describe('Sidebar', () => {
  it('keeps workspace workbench navigation in the requested order', () => {
    const html = renderToStaticMarkup(
      <Sidebar collapsed={false} onToggleCollapsed={() => undefined} onConnectRemote={() => undefined} />,
    )
    const labels = ['对话', '工作区', '项目组', '群聊', '并行对比', 'Agents']
    const positions = labels.map((label) => html.indexOf(`>${label}<`))
    expect(positions.every((position) => position >= 0)).toBe(true)
    expect([...positions].sort((left, right) => left - right)).toEqual(positions)
  })
})
