import { useRef, useState } from 'react'
import { validateTopic, type DiscussionInput, type GroupConversation } from '../../lib/discussion'
import { Icon } from '../Icon'

export function TopicForm({ group, parentId, disabled, busy, onSubmit, onCancel }: { group: GroupConversation; parentId?: string; disabled: boolean; busy: boolean; onSubmit: (input: DiscussionInput) => Promise<boolean>; onCancel?: () => void }) {
  const [topic, setTopic] = useState('')
  const [context, setContext] = useState('')
  const [expectedOutcome, setExpectedOutcome] = useState('')
  const [maxRounds, setRounds] = useState(group.maxRounds)
  const [minutes, setMinutes] = useState(group.timeoutSeconds / 60)
  const [error, setError] = useState('')
  const request = useRef<{ signature: string; key: string } | null>(null)
  const submit = async () => {
    const fields = { topic, context, expectedOutcome, maxRounds, timeoutSeconds: minutes * 60, ...(parentId ? { parentDiscussionId: parentId } : {}) }
    const signature = JSON.stringify(fields)
    if (request.current?.signature !== signature) request.current = { signature, key: crypto.randomUUID() }
    const input = { ...fields, idempotencyKey: request.current.key }
    const invalid = validateTopic(input)
    setError(invalid)
    if (!invalid && await onSubmit(input)) { setTopic(''); setContext(''); setExpectedOutcome(''); request.current = null; setError('') }
  }
  return <form className="group-form group-composer" onSubmit={(event) => { event.preventDefault(); void submit() }}>
    <header className="group-composer-head">
      <div>
        <span className="group-composer-kicker">{parentId ? 'FOLLOW-UP' : 'NEW TOPIC'}</span>
        <strong>{parentId ? '基于当前结论继续追问' : '发起一个新话题'}</strong>
        <small>{disabled ? '当前讨论运行中 · 可编辑下一次草稿' : '写清目标与材料，成员会按当前模式执行。'}</small>
      </div>
      <div className="group-composer-head-actions">
        <span className={`group-mode-badge ${group.allowTools ? 'tools' : ''}`}>{group.allowTools ? '允许工具' : '纯文本'}</span>
        {onCancel && <button className="icon-button" type="button" aria-label="收起话题编辑" onClick={onCancel}><Icon name="close" size={14} /></button>}
      </div>
    </header>
    <label className="group-topic-field">话题<textarea rows={3} required value={topic} onChange={(event) => setTopic(event.target.value)} placeholder="希望成员共同分析什么？例如：评估当前认证改造方案的风险与迁移步骤。" /></label>
    <details className="group-composer-extra"><summary>补充资料、约束与预期产出（可选）</summary>
      <div className="group-composer-extra-grid">
        <label>资料与约束<textarea rows={3} value={context} onChange={(event) => setContext(event.target.value)} placeholder="粘贴公共资料、已知限制或不能触碰的范围…" /></label>
        <label>预期产出<textarea rows={3} value={expectedOutcome} onChange={(event) => setExpectedOutcome(event.target.value)} placeholder="例如：结论、依据、风险、待验证项和下一步…" /></label>
      </div>
    </details>
    <div className="group-composer-footer">
      <div className="group-composer-budget">
        <label>轮数<select value={maxRounds} onChange={(event) => setRounds(+event.target.value)}><option value={1}>1 轮</option><option value={2}>2 轮 + 互评</option></select></label>
        <label>总超时<input type="number" min={1} max={30} step={1} value={minutes} onChange={(event) => setMinutes(+event.target.value)} aria-label="总超时（分钟）" /><span>分钟</span></label>
      </div>
      <button className="primary-button group-submit-topic" disabled={disabled || busy}><Icon name="play" size={14} />{disabled ? '等待当前讨论结束' : busy ? '提交中…' : parentId ? '开始追问' : '开始讨论'}</button>
    </div>
    <small>{group.allowTools ? '工具模式：成员可使用各自配置的工作目录、工具和 MCP，可能执行命令或修改文件；审批行为取决于 Agent 配置。共享资料仍只包含提交的文本。' : '纯文本模式：成员共享可见回答摘要，不执行工具、不调用 MCP，也不会分享私聊或自动上传本机文件。'} 排队、审批和总结均计入超时。</small>
    {error && <p role="alert" className="group-form-error">{error}</p>}
  </form>
}
