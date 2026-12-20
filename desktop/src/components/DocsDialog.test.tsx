import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { DocsDialog } from './DocsDialog'

vi.mock('./Markdown', () => ({ Markdown: ({ content }: { content: string }) => <div>{content}</div> }))

describe('DocsDialog', () => {
  it('opens directly on the current feature and lists all feature guides', () => {
    const html = renderToStaticMarkup(<DocsDialog page="workspace" onClose={() => undefined} />)
    expect(html).toContain('aria-label="功能文档目录"')
    for (const title of ['对话', '群聊', '项目组', '并行对比', '工作区', 'Agents', '设置与 API Keys']) {
      expect(html).toContain(title)
    }
    expect(html).toContain('aria-current="page"')
    expect(html).toContain('Worktree')
    expect(html).toContain('5 / 7')
  })
})
