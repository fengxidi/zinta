import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { ModelPicker } from './ModelPicker'
import type { ModelOption } from '../types'

const models: ModelOption[] = [
  { value: 'openwebui/claude-opus-4.7', label: 'openwebui / claude-opus-4.7', provider: 'openwebui' },
  { value: 'openwebui/deepseek-v4.1-flash', label: 'openwebui / deepseek-v4.1-flash', provider: 'openwebui' },
]

function render(open: boolean, overrides: Partial<React.ComponentProps<typeof ModelPicker>> = {}) {
  return renderToStaticMarkup(
    <ModelPicker
      agentType="codex"
      currentModel="openwebui/deepseek-v4.1-flash"
      currentThinking="high"
      models={models}
      modelsLoading={false}
      modelsError=""
      thinkingChoices={[
        { value: '', label: '默认' },
        { value: 'low', label: '低' },
        { value: 'medium', label: '中' },
        { value: 'high', label: '高' },
        { value: 'xhigh', label: '极高' },
      ]}
      disabled={false}
      modelUpdating={false}
      thinkingUpdating={false}
      open={open}
      onOpenChange={vi.fn()}
      onChangeModel={vi.fn()}
      onChangeThinking={vi.fn()}
      onRefreshModels={vi.fn()}
      {...overrides}
    />,
  )
}

describe('ModelPicker', () => {
  it('shows the compact model, provider and reasoning summary on the trigger', () => {
    const html = render(false)
    expect(html).toContain('class="composer-model-trigger')
    expect(html).toContain('DeepSeek V4.1 Flash')
    expect(html).toContain('· openwebui')
    expect(html).toContain('· 高')
    expect(html).not.toContain('model-picker-popover')
  })

  it('renders the searchable popover with providers, selection and reasoning effort', () => {
    const html = render(true)
    expect(html).toContain('model-picker-popover')
    expect(html).toContain('placeholder="搜索模型、连接或来源"')
    expect(html).toContain('class="model-picker-name">Claude Opus 4.7</span>')
    expect(html).toContain('class="model-picker-name">DeepSeek V4.1 Flash</span>')
    expect(html).toContain('class="model-picker-provider">openwebui</span>')
    expect(html).toContain('class="model-picker-row active"')
    expect(html).toContain('model-picker-check')
    expect(html).toContain('aria-label="收藏 DeepSeek V4.1 Flash"')
    expect(html).toContain('class="model-picker-effort-title">推理强度</div>')
    expect(html).toContain('role="radio" aria-checked="true"')
    expect(html).toContain('>高</button>')
  })

  it('shows loading and error states in the list', () => {
    expect(render(true, { modelsLoading: true })).toContain('读取模型…')
    const failed = render(true, { modelsError: '模型读取失败' })
    expect(failed).toContain('模型读取失败')
    expect(failed).toContain('重试')
  })
})
