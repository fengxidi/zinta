import { useId } from 'react'
import type { ApprovalDecision, ApprovalEntry } from '../types'
import { Icon } from './Icon'

interface ApprovalDialogProps {
  approval: ApprovalEntry
  onDecision: (decision: ApprovalDecision, scope?: 'once' | 'session') => void
  onCancelTurn: () => void
}

const KIND_LABELS: Record<string, string> = {
  command: '命令执行',
  file_change: '文件修改',
  permission: '额外权限',
  tool: '工具调用',
}

function decisionLabel(decision?: ApprovalDecision): string {
  switch (decision) {
    case 'accept': return '已允许一次'
    case 'acceptForSession': return '已允许本会话'
    case 'decline': return '已拒绝'
    case 'cancel': return '已取消'
    default: return '等待审批'
  }
}

export function ApprovalDialog({ approval, onDecision, onCancelTurn }: ApprovalDialogProps) {
  const titleId = useId()
  const descriptionId = useId()
  const busy = approval.status === 'submitting'
  const supportsNativeSession = approval.options?.some((option) => {
    const kind = option.kind?.toLowerCase() ?? ''
    return option.id === 'acceptForSession' || kind.includes('always')
  }) ?? false
  // Command approvals get a session rule even when an adapter only exposes
  // allow-once; Runner applies the same or a closely related command family.
  const supportsSession = approval.kind === 'command' || supportsNativeSession
  const sessionLabel = approval.kind === 'command' ? '允许相似命令' : '本会话允许'

  return (
    <div className="message-approval" role="presentation">
      <section className="approval-card" role="alertdialog" aria-labelledby={titleId} aria-describedby={descriptionId}>
        <header className="approval-header">
          <div className="approval-icon"><Icon name="shield" size={19} /></div>
          <div>
            <span className="approval-kicker">Agent 正在等待你的决定</span>
            <h2 id={titleId}>{approval.title || '请求执行敏感操作'}</h2>
            <p id={descriptionId}>{approval.reason || 'Agent 已暂停执行，审批后才会继续当前操作。'}</p>
          </div>
          <span className="approval-kind">{KIND_LABELS[approval.kind ?? ''] || '权限请求'}</span>
        </header>

        <div className="approval-body">
          {approval.command && (
            <div className="approval-detail">
              <span>{approval.kind === 'command' ? '命令' : '操作详情'}</span>
              <pre>{approval.command}</pre>
            </div>
          )}
          {approval.cwd && (
            <div className="approval-detail compact">
              <span>工作目录</span>
              <code>{approval.cwd}</code>
            </div>
          )}
          {approval.toolName && (
            <div className="approval-detail compact">
              <span>工具</span>
              <code>{approval.toolName}</code>
            </div>
          )}
          <p className="approval-status-copy">
            {busy ? '正在把审批结果发送给 Agent…' : decisionLabel(approval.decision)}
          </p>
        </div>

        <footer className="approval-actions">
          <button className="text-button danger" type="button" onClick={onCancelTurn} disabled={busy}>
            停止当前任务
          </button>
          <div className="approval-button-group">
            <button className="danger-button" type="button" onClick={() => onDecision('decline')} disabled={busy}>
              拒绝
            </button>
            <button className="primary-button" type="button" onClick={() => onDecision('accept')} disabled={busy}>
              <Icon name="check" size={15} />允许一次
            </button>
            {supportsSession && (
              <button
                className="secondary-button"
                type="button"
                onClick={() => onDecision('acceptForSession', 'session')}
                disabled={busy}
                title="本会话内自动允许相同或类似命令"
              >
                {sessionLabel}
              </button>
            )}
          </div>
        </footer>
      </section>
    </div>
  )
}
