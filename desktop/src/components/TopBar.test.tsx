import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { TopBar } from './TopBar'

vi.mock('../store/useAppStore', () => ({
  useAppStore: () => ({
    page: 'workspace',
    mode: 'local',
    serviceState: 'ready',
    theme: 'graphite',
    setTheme: vi.fn(),
  }),
}))

describe('TopBar', () => {
  it('renders the page title and introduction in one horizontal title group with a docs entry', () => {
    const html = renderToStaticMarkup(<TopBar onQuickStart={() => undefined} onConnectRemote={() => undefined} />)
    expect(html).toContain('class="topbar-title"')
    expect(html).toContain('<h1>工作区</h1><p>本地 Git Worktree、Diff、合并与真实 PTY 终端</p>')
    expect(html).toContain('class="topbar-doc-link"')
    expect(html).toContain('使用文档')
    expect(html).toContain('查看「工作区」使用文档')
  })
})
