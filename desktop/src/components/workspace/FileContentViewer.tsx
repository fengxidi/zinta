import { useMemo, useState, type ReactNode } from 'react'
import type { ProjectFile } from '../../types'
import { Icon } from '../Icon'

interface FileContentViewerProps {
  title: string
  file: ProjectFile | null
  loading?: boolean
  error?: string | null
  headerActions?: ReactNode
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

export function FileContentViewer({
  title,
  file,
  loading = false,
  error,
  headerActions,
}: FileContentViewerProps) {
  const [wrap, setWrap] = useState(true)
  const lines = useMemo(() => {
    const content = file?.content
    if (!content) return []
    return (content.endsWith('\n') ? content.slice(0, -1) : content).split('\n')
  }, [file?.content])
  const visibleLines = lines.length > 5000 ? lines.slice(0, 5000) : lines

  return (
    <section className="workspace-viewer">
      <header className="workspace-viewer-head">
        <div className="workspace-viewer-title">
          <span className="workspace-viewer-icon"><Icon name="file" size={15} /></span>
          <div>
            <strong title={title}>{title}</strong>
            {file && <small>{formatBytes(file.size)}</small>}
          </div>
        </div>
        <div className="workspace-viewer-actions">
          {file && !file.binary && (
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

      {file?.truncated && <div className="workspace-viewer-note">文件超过 1 MiB，仅显示前面部分。</div>}
      {lines.length > 5000 && (
        <div className="workspace-viewer-note">文件较长，界面仅渲染前 5000 行。</div>
      )}

      {loading ? (
        <div className="workspace-viewer-empty">正在读取文件…</div>
      ) : error ? (
        <div className="workspace-viewer-empty error">{error}</div>
      ) : !file ? (
        <div className="workspace-viewer-empty">从项目目录中选择一个文件查看内容。</div>
      ) : file.binary ? (
        <div className="workspace-viewer-empty">
          <Icon name="file" size={24} />
          <strong>二进制文件</strong>
          <span>当前只支持预览文本文件。</span>
        </div>
      ) : visibleLines.length === 0 ? (
        <div className="workspace-viewer-empty">空文件</div>
      ) : (
        <div className={`workspace-file-code${wrap ? ' wrap' : ''}`} role="region" aria-label={`${title} 内容`}>
          {visibleLines.map((line, index) => (
            <div className="workspace-file-line" key={index}>
              <span aria-hidden="true">{index + 1}</span>
              <code>{line || ' '}</code>
            </div>
          ))}
        </div>
      )}
    </section>
  )
}
