import { useState } from 'react'
import type { TurnChange } from '../types'
import { Icon } from './Icon'

interface TurnChangeCardProps {
  change: TurnChange
  onOpen?: (path?: string) => void
  onUndo?: (change: TurnChange) => Promise<void> | void
}

export function TurnChangeCard({ change, onOpen, onUndo }: TurnChangeCardProps) {
  const [undoing, setUndoing] = useState(false)
  const added = change.files.reduce((sum, file) => sum + file.additions, 0)
  const removed = change.files.reduce((sum, file) => sum + file.deletions, 0)

  const undo = async () => {
    if (!onUndo || !change.checkpointId || undoing) return
    setUndoing(true)
    try {
      await onUndo(change)
    } finally {
      setUndoing(false)
    }
  }

  return (
    <section className="turn-change-card" aria-label="本轮文件变更">
      <header className="turn-change-head">
        <div className="turn-change-summary">
          <span className="turn-change-dot" />
          <strong>{change.files.length} 个文件变更</strong>
          <span className="turn-change-total"><b>+{added}</b><i>−{removed}</i></span>
        </div>
        <div className="turn-change-actions">
          <button type="button" className="text-button" onClick={() => onOpen?.()}>
            查看变更
          </button>
          {change.checkpointId && onUndo && (
            <button type="button" className="text-button danger" onClick={() => void undo()} disabled={undoing}>
              {undoing ? '撤销中…' : '撤销本轮'}
            </button>
          )}
        </div>
      </header>
      <div className="turn-change-files">
        {change.files.map((file) => (
          <button
            key={`${file.status}-${file.path}`}
            type="button"
            className="turn-change-file"
            onClick={() => onOpen?.(file.path)}
            title={file.path}
          >
            <span className="turn-change-file-path">{file.path}</span>
            <small>{file.binary ? 'BIN' : file.untracked ? 'NEW' : `+${file.additions} −${file.deletions}`}</small>
            <Icon name="chevron-right" size={12} />
          </button>
        ))}
      </div>
    </section>
  )
}
