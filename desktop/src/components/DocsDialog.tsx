import { useEffect, useMemo, useState } from 'react'
import { featureDocs, getFeatureDoc, type FeatureDocId } from '../lib/featureDocs'
import { Icon, type IconName } from './Icon'
import { Markdown } from './Markdown'

const DOC_ICONS: Record<FeatureDocId, IconName> = {
  chat: 'chat',
  groups: 'agents',
  projects: 'workspace',
  compare: 'compare',
  workspace: 'workspace',
  agents: 'terminal',
  settings: 'settings',
}

interface DocsDialogProps {
  page: string
  onClose: () => void
}

export function DocsDialog({ page, onClose }: DocsDialogProps) {
  const [activeId, setActiveId] = useState<FeatureDocId>(() => getFeatureDoc(page).id)
  const active = useMemo(() => featureDocs.find((doc) => doc.id === activeId) ?? featureDocs[0], [activeId])
  const activeIndex = featureDocs.findIndex((doc) => doc.id === active.id)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [onClose])

  return (
    <div className="modal-backdrop docs-backdrop" role="presentation" onMouseDown={onClose}>
      <section
        className="docs-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="docs-dialog-title"
        onMouseDown={(event) => event.stopPropagation()}
      >
        <header className="docs-dialog-header">
          <div className="docs-dialog-brand">
            <span className="docs-dialog-icon"><Icon name="book" size={18} /></span>
            <div>
              <span className="eyebrow">DESKTOP GUIDE</span>
              <h2 id="docs-dialog-title">使用文档</h2>
            </div>
          </div>
          <button className="icon-button" type="button" onClick={onClose} aria-label="关闭使用文档">
            <Icon name="close" size={17} />
          </button>
        </header>

        <div className="docs-dialog-body">
          <nav className="docs-nav" aria-label="功能文档目录">
            {featureDocs.map((doc) => (
              <button
                key={doc.id}
                type="button"
                className={`docs-nav-item${doc.id === active.id ? ' active' : ''}`}
                aria-current={doc.id === active.id ? 'page' : undefined}
                onClick={() => setActiveId(doc.id)}
              >
                <span className="docs-nav-icon"><Icon name={DOC_ICONS[doc.id]} size={15} /></span>
                <span>
                  <strong>{doc.title}</strong>
                  <small>{doc.summary}</small>
                </span>
              </button>
            ))}
          </nav>

          <article className="docs-article" aria-live="polite">
            <header className="docs-article-head">
              <div>
                <span className="eyebrow">FEATURE GUIDE</span>
                <h3>{active.title}</h3>
                <p>{active.summary}</p>
              </div>
              <span className="docs-article-count">{activeIndex + 1} / {featureDocs.length}</span>
            </header>
            <div className="docs-article-content">
              <Markdown content={active.content} />
            </div>
          </article>
        </div>
      </section>
    </div>
  )
}
