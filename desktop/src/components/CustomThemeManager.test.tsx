import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { CustomThemeEditorDialog } from './CustomThemeManager'

describe('custom theme editor', () => {
  it('renders naming, four color controls, preview, and contrast indicators', () => {
    const html = renderToStaticMarkup(
      <CustomThemeEditorDialog
        preset={null}
        existingThemes={[]}
        initialName="我的夜航蓝"
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    )
    expect(html).toContain('新建自定义配色')
    expect(html).toContain('value="我的夜航蓝"')
    for (const label of ['页面底色', '面板颜色', '文字颜色', '强调色']) {
      expect(html).toContain(`${label}颜色选择器`)
      expect(html).toContain(`${label}十六进制值`)
    }
    expect(html).toContain('实时预览')
    expect(html).toContain('按钮文字')
    expect(html).toContain('创建并应用')
  })

  it('warns when text contrast is too low', () => {
    const html = renderToStaticMarkup(
      <CustomThemeEditorDialog
        preset={null}
        existingThemes={[]}
        initialColors={{ background: '#ffffff', surface: '#f5f5f5', text: '#cccccc', accent: '#2563eb' }}
        onSave={() => undefined}
        onClose={() => undefined}
      />,
    )
    expect(html).toContain('文字与背景对比度偏低')
  })
})
