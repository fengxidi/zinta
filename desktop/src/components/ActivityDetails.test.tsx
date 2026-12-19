import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { ActivityDetails } from './ActivityDetails'

describe('ActivityDetails', () => {
  it('renders thinking and tool activity collapsed by default', () => {
    const html = renderToStaticMarkup(
      <ActivityDetails className="thinking-block" summary={<span>思考过程</span>}>
        <p>推理内容</p>
      </ActivityDetails>,
    )
    expect(html).toBe('<details class="thinking-block"><summary><span>思考过程</span></summary><p>推理内容</p></details>')
    expect(html).not.toContain(' open=')
  })
})
