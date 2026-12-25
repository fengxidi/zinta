import { useState } from 'react'
import { useShallow } from 'zustand/react/shallow'
import { useAppStore } from '../store/useAppStore'
import type { ApiKey } from '../types'
import { ConfirmDialog } from './ConfirmDialog'
import { Icon } from './Icon'

export function KeysView({ embedded = false }: { embedded?: boolean }) {
  const { keys, createKey, deleteKey, refreshKeys } = useAppStore(useShallow((state) => ({
    keys: state.keys,
    createKey: state.createKey,
    deleteKey: state.deleteKey,
    refreshKeys: state.refreshKeys,
  })))
  const [name, setName] = useState('desktop')
  const [scope, setScope] = useState<'user' | 'runner'>('user')
  const [createdToken, setCreatedToken] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<ApiKey | null>(null)

  const submit = async () => {
    if (!name.trim()) return
    setBusy(true)
    setError(null)
    try {
      const token = await createKey(name.trim(), scope)
      setCreatedToken(token)
      setName('desktop')
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className={embedded ? 'settings-keys' : 'page-stack'}>
      <section className="panel">
        <div className="panel-heading">
          <div>
            <span className="eyebrow">PERSONAL CREDENTIALS</span>
            <h2>创建 API Key</h2>
          </div>
          <button className="secondary-button" onClick={() => refreshKeys()}><Icon name="refresh" size={14} />刷新</button>
        </div>
        <div className="form-grid cols-3 key-form">
          <label className="field">
            <span>名称</span>
            <input value={name} onChange={(event) => setName(event.target.value)} maxLength={64} />
          </label>
          <label className="field">
            <span>用途</span>
            <select value={scope} onChange={(event) => setScope(event.target.value as 'user' | 'runner')}>
              <option value="user">用户 API Key</option>
              <option value="runner">Runner Key</option>
            </select>
          </label>
          <div className="field align-end">
            <button className="primary-button" onClick={() => void submit()} disabled={busy || !name.trim()}>
              <Icon name="plus" size={15} />{busy ? '创建中…' : '创建 Key'}
            </button>
          </div>
        </div>
        {error && <div className="inline-error">{error}</div>}
        {createdToken && (
          <div className="secret-reveal">
            <div>
              <strong>请立即保存，此 Token 只显示一次</strong>
              <code>{createdToken}</code>
            </div>
            <button className="secondary-button" onClick={() => setCreatedToken(null)}>我已保存</button>
          </div>
        )}
      </section>

      <section className="panel">
        <div className="panel-heading">
          <h2>我的 Keys</h2>
          <span className="muted">{keys.length} 个</span>
        </div>
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>Scope</th>
                <th>创建时间</th>
                <th>最后使用</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {keys.map((key) => (
                <tr key={key.id}>
                  <td><strong>{key.name}</strong><small className="block">{key.id}</small></td>
                  <td><span className="tag">{key.scope}</span></td>
                  <td>{formatTime(key.createdAt)}</td>
                  <td>{key.lastUsedAt ? formatTime(key.lastUsedAt) : '从未使用'}</td>
                  <td>
                    <button
                      className="text-button danger"
                      onClick={() => setDeleting(key)}
                    >
                      <Icon name="trash" size={13} />删除
                    </button>
                  </td>
                </tr>
              ))}
              {keys.length === 0 && (
                <tr><td colSpan={5} className="table-empty">还没有 API Key。</td></tr>
              )}
            </tbody>
          </table>
        </div>
      </section>
      {deleting && (
        <ConfirmDialog
          title="删除 API Key"
          message={`确认删除 ${deleting.name}？`}
          detail="使用该 Key 的客户端将立即无法继续访问，此操作不可撤销。"
          confirmLabel="删除 Key"
          onConfirm={() => deleteKey(deleting.id)}
          onClose={() => setDeleting(null)}
        />
      )}
    </div>
  )
}

function formatTime(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}
