import { useState, type ReactNode } from 'react'

interface ActivityDetailsProps {
  className: string
  summary: ReactNode
  children: ReactNode | (() => ReactNode)
}

/** Thinking and tool activity stay collapsed by default; users expand them on demand. */
export function ActivityDetails({ className, summary, children }: ActivityDetailsProps) {
  // Controlled open state prevents streaming updates from resetting a section
  // the user has already expanded (or collapsed).
  const [open, setOpen] = useState(false)
  return (
    <details
      className={className}
      open={open}
      onToggle={(event) => setOpen(event.currentTarget.open)}
    >
      <summary>{summary}</summary>
      {open ? (typeof children === 'function' ? children() : children) : null}
    </details>
  )
}
