import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { ActivityDetails } from './ActivityDetails'

describe('ActivityDetails', () => {
  it('does not mount expensive thinking and tool content while collapsed', () => {
    const html = renderToStaticMarkup(
      <ActivityDetails className="thinking-block" summary={<span>思考过程</span>}>
        <p>推理内容</p>
      </ActivityDetails>,
    )
    expect(html).toBe('<details class="thinking-block"><summary><span>思考过程</span></summary></details>')
    expect(html).not.toContain('推理内容')
    expect(html).not.toContain(' open=')
  })

  it('does not build lazy tool detail trees until expanded', () => {
    let built = false
    const html = renderToStaticMarkup(
      <ActivityDetails className="tool-group" summary={<span>工具操作</span>}>
        {() => {
          built = true
          return <p>工具详情</p>
        }}
      </ActivityDetails>,
    )
    expect(built).toBe(false)
    expect(html).toBe('<details class="tool-group"><summary><span>工具操作</span></summary></details>')
  })
})
