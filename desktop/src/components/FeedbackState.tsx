import type { ReactNode } from 'react'
import { Icon, type IconName } from './Icon'

interface FeedbackStateProps {
  icon?: IconName
  title: string
  description?: string
  note?: string
  action?: ReactNode
  compact?: boolean
  panel?: boolean
  error?: boolean
  className?: string
}

export function FeedbackState({
  icon,
  title,
  description,
  note,
  action,
  compact = false,
  panel = false,
  error = false,
  className = '',
}: FeedbackStateProps) {
  return (
    <div
      className={`feedback-state${compact ? ' is-compact' : ''}${panel ? ' is-panel' : ''}${error ? ' is-error' : ''}${className ? ` ${className}` : ''}`}
      role={error ? 'alert' : undefined}
    >
      {icon && <span className="feedback-state-icon"><Icon name={icon} size={compact ? 19 : 24} /></span>}
      <div className="feedback-state-copy">
        <strong>{title}</strong>
        {description && <p>{description}</p>}
        {note && <small>{note}</small>}
      </div>
      {action && <div className="feedback-state-action">{action}</div>}
    </div>
  )
}

interface LoadingStateProps {
  label: string
  rows?: number
  compact?: boolean
  panel?: boolean
  className?: string
}

export function LoadingState({ label, rows = 3, compact = false, panel = false, className = '' }: LoadingStateProps) {
  return (
    <div
      className={`feedback-state feedback-loading${compact ? ' is-compact' : ''}${panel ? ' is-panel' : ''}${className ? ` ${className}` : ''}`}
      role="status"
      aria-live="polite"
      aria-busy="true"
    >
      <span className="processing-spinner" />
      <div className="feedback-loading-copy">
        <strong>{label}</strong>
        <div className="feedback-skeleton" aria-hidden="true">
          {Array.from({ length: Math.max(1, rows) }, (_, index) => (
            <i key={index} style={{ width: `${[84, 68, 76, 58][index % 4]}%` }} />
          ))}
        </div>
      </div>
    </div>
  )
}

interface InlineErrorProps {
  message: string
  onRetry?: () => void
  retryLabel?: string
  className?: string
}

export function InlineError({ message, onRetry, retryLabel = '重试', className = '' }: InlineErrorProps) {
  return (
    <div className={`feedback-inline-error${className ? ` ${className}` : ''}`} role="alert">
      <span>{message}</span>
      {onRetry && (
        <button type="button" className="text-button" onClick={onRetry}>
          {retryLabel}
        </button>
      )}
    </div>
  )
}
