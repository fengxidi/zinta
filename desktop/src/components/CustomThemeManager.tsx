import { useState, type CSSProperties, type FormEvent } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from '../store/useAppStore'
import {
  CUSTOM_THEME_NAME_MAX_LENGTH,
  DEFAULT_CUSTOM_COLORS,
  customThemeKey,
  customThemeOption,
  deriveCustomThemeTokens,
  normalizeCustomThemeColors,
  normalizeHexColor,
  suggestCustomThemeName,
  type CustomThemeColors,
  type CustomThemeInput,
  type CustomThemePreset,
  type CustomThemeTokens,
} from '../lib/themes'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'
import { Modal } from './Modal'

type EditorState = { preset: CustomThemePreset | null }
type ColorKey = keyof CustomThemeColors

const colorFields: ReadonlyArray<{ key: ColorKey; label: string; hint: string }> = [
  { key: 'background', label: '页面底色', hint: '应用整体背景' },
  { key: 'surface', label: '面板颜色', hint: '卡片、输入框与弹窗' },
  { key: 'text', label: '文字颜色', hint: '标题与正文文字' },
  { key: 'accent', label: '强调色', hint: '按钮、选中态与焦点' },
]

function colorInputs(colors: CustomThemeColors): Record<ColorKey, string> {
  return { ...colors }
}

export function CustomThemePreview({ tokens }: { tokens: CustomThemeTokens }) {
  const style = {
    '--preview-bg': tokens.background,
    '--preview-surface': tokens.surface,
    '--preview-surface-2': tokens.surface2,
    '--preview-surface-3': tokens.surface3,
    '--preview-text': tokens.text,
    '--preview-text-soft': tokens.textSoft,
    '--preview-muted': tokens.muted,
    '--preview-accent': tokens.accent,
    '--preview-accent-fill': tokens.accentFill,
    '--preview-accent-ink': tokens.accentInk,
    '--preview-success': tokens.success,
  } as CSSProperties
  return (
    <div className="custom-theme-preview" style={style} aria-hidden="true">
      <div className="custom-theme-preview-sidebar">
        <div className="custom-theme-preview-brand"><span>Z</span><strong>Zinta</strong></div>
        <div className="custom-theme-preview-nav active">界面主题</div>
        <div className="custom-theme-preview-nav">对话</div>
        <div className="custom-theme-preview-nav">群聊</div>
      </div>
      <div className="custom-theme-preview-main">
        <div className="custom-theme-preview-top">
          <strong>界面主题</strong>
          <span className="custom-theme-preview-primary">新建</span>
        </div>
        <div className="custom-theme-preview-panel">
          <span className="custom-theme-preview-kicker">APPEARANCE</span>
          <strong>示例面板</strong>
          <p>这是一段文字预览，用来检查当前配色是否清晰。</p>
          <div className="custom-theme-preview-actions">
            <span className="custom-theme-preview-primary">应用</span>
            <span className="custom-theme-preview-secondary">取消</span>
            <span className="custom-theme-preview-badge">在线</span>
          </div>
        </div>
      </div>
    </div>
  )
}

export function CustomThemeEditorDialog({
  preset,
  existingThemes,
  initialColors = DEFAULT_CUSTOM_COLORS,
  initialName,
  onSave,
  onClose,
}: {
  preset: CustomThemePreset | null
  existingThemes: CustomThemePreset[]
  initialColors?: CustomThemeColors
  initialName?: string
  onSave: (input: CustomThemeInput) => void
  onClose: () => void
}) {
  const startingColors = normalizeCustomThemeColors(preset?.colors ?? initialColors) ?? DEFAULT_CUSTOM_COLORS
  const [name, setName] = useState(initialName ?? preset?.name ?? suggestCustomThemeName(existingThemes))
  const [colors, setColors] = useState<CustomThemeColors>(startingColors)
  const [hexValues, setHexValues] = useState<Record<ColorKey, string>>(() => colorInputs(startingColors))
  const [formError, setFormError] = useState<string | null>(null)
  const tokens = deriveCustomThemeTokens(colors)
  const invalidKeys = colorFields.filter((field) => normalizeHexColor(hexValues[field.key]) === null).map((field) => field.key)
  const contrastGood = tokens.contrast.textOnBackground >= 4.5 && tokens.contrast.textOnSurface >= 4.5

  const setColor = (key: ColorKey, value: string) => {
    const normalized = normalizeHexColor(value)
    if (!normalized) return
    setColors((current) => ({ ...current, [key]: normalized }))
    setHexValues((current) => ({ ...current, [key]: normalized }))
  }

  const setHex = (key: ColorKey, value: string) => {
    setHexValues((current) => ({ ...current, [key]: value }))
    const normalized = normalizeHexColor(value)
    if (normalized) setColors((current) => ({ ...current, [key]: normalized }))
  }

  const normalizeField = (key: ColorKey) => {
    const normalized = normalizeHexColor(hexValues[key])
    if (!normalized) return
    setHexValues((current) => ({ ...current, [key]: normalized }))
    setColors((current) => ({ ...current, [key]: normalized }))
  }

  const resetColors = () => {
    const next = { ...DEFAULT_CUSTOM_COLORS }
    setColors(next)
    setHexValues(colorInputs(next))
    setFormError(null)
  }

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const trimmedName = name.trim()
    if (!trimmedName) {
      setFormError('请输入配色名称。')
      return
    }
    if (existingThemes.some((item) => item.id !== preset?.id && item.name.toLocaleLowerCase() === trimmedName.toLocaleLowerCase())) {
      setFormError('已有同名配色，请换一个名称。')
      return
    }
    if (invalidKeys.length > 0) {
      setFormError('请填写完整的颜色值，例如 #2F7DE1。')
      return
    }
    try {
      onSave({ name: trimmedName, colors })
      onClose()
    } catch (error) {
      setFormError(error instanceof Error ? error.message : String(error))
    }
  }

  return (
    <Modal
      title={preset ? '编辑自定义配色' : '新建自定义配色'}
      subtitle="配置页面底色、面板、文字和强调色，其余界面颜色会自动适配。"
      onClose={onClose}
    >
      <form className="custom-theme-editor" onSubmit={submit}>
        <label className="field custom-theme-name-field">
          <span>配色名称</span>
          <input
            value={name}
            maxLength={CUSTOM_THEME_NAME_MAX_LENGTH}
            placeholder="例如：我的夜航蓝"
            autoFocus
            onChange={(event) => { setName(event.target.value); setFormError(null) }}
          />
        </label>

        <div className="custom-theme-editor-grid">
          {colorFields.map((field) => {
            const invalid = invalidKeys.includes(field.key)
            return (
              <div className="custom-color-field" key={field.key} role="group" aria-label={field.label}>
                <span className="custom-color-field-head">
                  <strong>{field.label}</strong>
                  <small className={invalid ? 'invalid' : undefined}>{invalid ? '格式应为 #RRGGBB' : field.hint}</small>
                </span>
                <span className={`custom-color-input${invalid ? ' invalid' : ''}`}>
                  <input
                    type="color"
                    value={colors[field.key]}
                    aria-label={`${field.label}颜色选择器`}
                    onChange={(event) => setColor(field.key, event.target.value)}
                  />
                  <input
                    type="text"
                    value={hexValues[field.key]}
                    maxLength={7}
                    placeholder="#RRGGBB"
                    spellCheck={false}
                    aria-label={`${field.label}十六进制值`}
                    aria-invalid={invalid}
                    onChange={(event) => setHex(field.key, event.target.value)}
                    onBlur={() => normalizeField(field.key)}
                  />
                </span>
              </div>
            )
          })}
        </div>

        <div className="custom-theme-preview-block">
          <div className="custom-theme-preview-head">
            <strong>实时预览</strong>
            <span>{tokens.mode === 'light' ? '按底色亮度判断为日间模式' : '按底色亮度判断为夜间模式'}</span>
          </div>
          <CustomThemePreview tokens={tokens} />
        </div>

        <div className="custom-contrast-summary">
          <span className={`custom-contrast-pill${tokens.contrast.textOnBackground >= 4.5 ? ' ok' : ' warn'}`}>
            文字 / 页面 {tokens.contrast.textOnBackground.toFixed(2)}:1
          </span>
          <span className={`custom-contrast-pill${tokens.contrast.textOnSurface >= 4.5 ? ' ok' : ' warn'}`}>
            文字 / 面板 {tokens.contrast.textOnSurface.toFixed(2)}:1
          </span>
          <span className={`custom-contrast-pill${tokens.contrast.accentInkOnFill >= 4.5 ? ' ok' : ' warn'}`}>
            按钮文字 {tokens.contrast.accentInkOnFill.toFixed(2)}:1
          </span>
        </div>

        {!contrastGood && (
          <div className="custom-contrast-warning">
            文字与背景对比度偏低，可能影响阅读。建议文字与页面、面板的对比度均达到 4.5:1 以上。
          </div>
        )}
        {formError && <div className="form-error">{formError}</div>}

        <div className="modal-actions custom-theme-editor-actions">
          <button type="button" className="text-button" onClick={resetColors}>恢复默认颜色</button>
          <button type="button" className="secondary-button" onClick={onClose}>取消</button>
          <button type="submit" className="primary-button" disabled={invalidKeys.length > 0}>
            {preset ? '保存并应用' : '创建并应用'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export function CustomThemeManager() {
  const {
    customThemes,
    theme,
    setTheme,
    createCustomTheme,
    updateCustomTheme,
    deleteCustomTheme,
  } = useAppStore(useShallow((state) => ({
    customThemes: state.customThemes,
    theme: state.theme,
    setTheme: state.setTheme,
    createCustomTheme: state.createCustomTheme,
    updateCustomTheme: state.updateCustomTheme,
    deleteCustomTheme: state.deleteCustomTheme,
  })))
  const [editor, setEditor] = useState<EditorState | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<CustomThemePreset | null>(null)

  return (
    <>
      <section className="theme-group custom-theme-manager">
        <div className="custom-theme-heading">
          <div>
            <strong>自由配色</strong>
            <p>配置页面底色、面板色、文字色和强调色，可以保存多套并自行命名。</p>
          </div>
          <button className="secondary-button compact" type="button" onClick={() => setEditor({ preset: null })}>
            <Icon name="plus" size={14} />新建配色
          </button>
        </div>

        {customThemes.length === 0 ? (
          <div className="custom-theme-empty">
            <strong>还没有自定义配色</strong>
            <p>创建一套自己的主题，会自动适配日间或夜间模式，并出现在顶栏快速切换中。</p>
            <button className="primary-button compact" type="button" onClick={() => setEditor({ preset: null })}>
              <Icon name="plus" size={14} />创建第一套配色
            </button>
          </div>
        ) : (
          <div className="custom-theme-grid">
            {customThemes.map((preset) => {
              const option = customThemeOption(preset)
              const tokens = deriveCustomThemeTokens(preset.colors)
              const active = theme === customThemeKey(preset.id)
              const contrastGood = tokens.contrast.textOnBackground >= 4.5 && tokens.contrast.textOnSurface >= 4.5
              return (
                <article className={`custom-theme-card${active ? ' active' : ''}`} key={preset.id}>
                  <div className="custom-theme-card-top">
                    <span className="theme-swatch" style={{ background: option.preview.background }}>
                      <i style={{ background: option.preview.sidebar }} />
                      <i style={{ background: option.preview.accent }} />
                      <i style={{ background: option.preview.surface }} />
                    </span>
                    <div className="custom-theme-card-copy">
                      <strong><Icon name={option.icon} size={14} /><span>{preset.name}</span></strong>
                      <span className={`custom-theme-meta${contrastGood ? '' : ' warn'}`}>
                        {tokens.mode === 'light' ? '自动日间' : '自动夜间'} · {contrastGood ? '对比度良好' : '文字对比度偏低'}
                      </span>
                      <span className="theme-palette" aria-hidden="true">
                        {option.palette.map((color, index) => <i key={`${preset.id}-${index}`} style={{ background: color }} />)}
                      </span>
                    </div>
                    {active && <span className="theme-card-check"><Icon name="check" size={12} /></span>}
                  </div>
                  <div className="custom-theme-actions">
                    <button
                      className="secondary-button compact"
                      type="button"
                      disabled={active}
                      onClick={() => setTheme(customThemeKey(preset.id))}
                    >
                      {active ? '使用中' : '应用'}
                    </button>
                    <button className="text-button" type="button" onClick={() => setEditor({ preset })}>
                      <Icon name="edit" size={13} />编辑
                    </button>
                    <button className="text-button danger" type="button" onClick={() => setDeleteTarget(preset)}>
                      <Icon name="trash" size={13} />删除
                    </button>
                  </div>
                </article>
              )
            })}
          </div>
        )}
      </section>

      {editor && (
        <CustomThemeEditorDialog
          preset={editor.preset}
          existingThemes={customThemes}
          onSave={(input) => {
            if (editor.preset) updateCustomTheme(editor.preset.id, input)
            else createCustomTheme(input)
          }}
          onClose={() => setEditor(null)}
        />
      )}

      {deleteTarget && (
        <ConfirmDialog
          title="删除自定义配色"
          message={`确认删除自定义配色「${deleteTarget.name}」？`}
          detail="删除后无法恢复；如果当前正在使用，将切回暖石墨主题。"
          confirmLabel="删除配色"
          onClose={() => setDeleteTarget(null)}
          onConfirm={async () => {
            deleteCustomTheme(deleteTarget.id)
            setDeleteTarget(null)
          }}
        />
      )}
    </>
  )
}
