import { useState } from 'react'
import { Modal } from './Modal'
import { Icon, type IconName } from './Icon'

interface ConfirmDialogProps {
  title: string
  message: string
  detail?: string
  confirmLabel?: string
  tone?: 'danger' | 'primary'
  icon?: IconName
  onConfirm: () => Promise<void>
  onClose: () => void
}

export function ConfirmDialog({
  title,
  message,
  detail,
  confirmLabel = '确认删除',
  tone = 'danger',
  icon = 'trash',
  onConfirm,
  onClose,
}: ConfirmDialogProps) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const confirm = async () => {
    setBusy(true)
    setError(null)
    try {
      await onConfirm()
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal title={title} onClose={() => { if (!busy) onClose() }}>
      <div className="confirm-dialog">
        <div className={`confirm-symbol ${tone}`}><Icon name={icon} size={20} /></div>
        <div className="confirm-copy">
          <p>{message}</p>
          {detail && <small>{detail}</small>}
        </div>
      </div>
      {error && <div className="inline-error">{error}</div>}
      <div className="modal-actions">
        <button className="secondary-button" type="button" onClick={onClose} disabled={busy}>取消</button>
        <button className={tone === 'primary' ? 'primary-button' : 'danger-button'} type="button" onClick={() => void confirm()} disabled={busy}>
          {busy ? '处理中…' : confirmLabel}
        </button>
      </div>
    </Modal>
  )
}
