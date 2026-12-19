import { useMemo, useState, type ReactNode } from 'react'
import { parseDiffLines } from '../../lib/workspace'
import { Icon } from '../Icon'

const MAX_RENDERED_DIFF_LINES = 5000

interface DiffViewerProps {
  title: string
  subtitle?: string
  patch: string
  additions?: number
  deletions?: number
  binary?: boolean
  truncated?: boolean
  loading?: boolean
  emptyMessage?: string
  onPrevious?: () => void
  onNext?: () => void
  canPrevious?: boolean
  canNext?: boolean
  headerActions?: ReactNode
}

export function DiffViewer({
  title,
  subtitle,
  patch,
  additions,
  deletions,
  binary = false,
  truncated = false,
  loading = false,
  emptyMessage = '没有可显示的差异。',
  onPrevious,
  onNext,
  canPrevious = false,
  canNext = false,
  headerActions,
}: DiffViewerProps) {
  const [wrap, setWrap] = useState(false)
  const lines = useMemo(() => parseDiffLines(patch, MAX_RENDERED_DIFF_LINES), [patch])
  const lineLimited = useMemo(() => patch.split('\n', MAX_RENDERED_DIFF_LINES + 1).length > MAX_RENDERED_DIFF_LINES, [patch])

  return (
    <section className="workspace-viewer">
      <header className="workspace-viewer-head">
        <div className="workspace-viewer-title">
          <span className="workspace-viewer-icon"><Icon name="file" size={15} /></span>
          <div>
            <strong title={title}>{title}</strong>
            {subtitle && <small>{subtitle}</small>}
          </div>
        </div>
        <div className="workspace-viewer-actions">
          {typeof additions === 'number' && typeof deletions === 'number' && (
            <span className="workspace-line-stats">
              <b>+{additions}</b>
              <i>−{deletions}</i>
            </span>
          )}
          {(onPrevious || onNext) && (
            <span className="workspace-viewer-nav">
              <button
                className="icon-button compact-icon"
                type="button"
                onClick={onPrevious}
                disabled={!canPrevious}
                aria-label="上一个文件"
                title="上一个文件"
              >
                <Icon name="chevron-right" size={14} className="rotate-180" />
              </button>
              <button
                className="icon-button compact-icon"
                type="button"
                onClick={onNext}
                disabled={!canNext}
                aria-label="下一个文件"
                title="下一个文件"
              >
                <Icon name="chevron-right" size={14} />
              </button>
            </span>
          )}
          {!binary && patch && (
            <button
              className={`workspace-viewer-toggle${wrap ? ' active' : ''}`}
              type="button"
              onClick={() => setWrap((value) => !value)}
              title="切换自动换行"
            >
              自动换行
            </button>
          )}
          {headerActions}
        </div>
      </header>

      {truncated && <div className="workspace-viewer-note">内容超过 2 MiB，仅显示前面部分。</div>}
      {!truncated && lineLimited && <div className="workspace-viewer-note">差异较长，仅渲染前 {MAX_RENDERED_DIFF_LINES} 行以保持界面流畅。</div>}

      {loading ? (
        <div className="workspace-viewer-empty">正在读取文件差异…</div>
      ) : binary ? (
        <div className="workspace-viewer-empty">
          <Icon name="file" size={24} />
          <strong>二进制文件</strong>
          <span>当前不展示二进制内容的差异。</span>
        </div>
      ) : !patch ? (
        <div className="workspace-viewer-empty">{emptyMessage}</div>
      ) : (
        <div className={`workspace-diff-code${wrap ? ' wrap' : ''}`} role="region" aria-label={`${title} 差异`}>
          {lines.map((line, index) => (
            <div className={`workspace-diff-line is-${line.kind}`} key={index}>
              <span className="workspace-diff-number" aria-hidden="true">{line.oldLine ?? ''}</span>
              <span className="workspace-diff-number" aria-hidden="true">{line.newLine ?? ''}</span>
              <code>{line.text || ' '}</code>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
