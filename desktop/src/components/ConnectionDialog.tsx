import { useState } from 'react'
import { useAppStore } from '../store/useAppStore'
import { Modal } from './Modal'

interface ConnectionDialogProps {
  onClose: () => void
}

export function ConnectionDialog({ onClose }: ConnectionDialogProps) {
  const connectRemote = useAppStore((state) => state.connectRemote)
  const [name, setName] = useState('')
  const [hubUrl, setHubUrl] = useState('')
  const [token, setToken] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async () => {
    setBusy(true)
    setError(null)
    try {
      await connectRemote({ name, hubUrl, token })
      onClose()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal
      title="连接远程 Hub"
      subtitle="使用 Hub 用户 API Token 验证连接。凭据保存在本机 0600 配置文件中。"
      onClose={onClose}
    >
      <div className="form-stack">
        <label className="field">
          <span>连接名称</span>
          <input
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder="例如：团队开发环境"
            autoFocus
          />
        </label>
        <label className="field">
          <span>Hub URL</span>
          <input
            value={hubUrl}
            onChange={(event) => setHubUrl(event.target.value)}
            placeholder="https://hub.example.com"
          />
        </label>
        <label className="field">
          <span>用户 API Token</span>
          <input
            value={token}
            onChange={(event) => setToken(event.target.value)}
            placeholder="agt_..."
            type="password"
            autoComplete="off"
          />
          <small>Token 必须具有普通用户权限。无需提前填写 Runner Key，快捷启动 Agent 时会自动签发或允许手工填写。</small>
        </label>
        {error && <div className="inline-error">{error}</div>}
        <div className="modal-actions">
          <button className="secondary-button" onClick={onClose}>取消</button>
          <button
            className="primary-button"
            onClick={() => void submit()}
            disabled={busy || !hubUrl.trim() || !token.trim()}
          >
            {busy ? '验证并连接…' : '验证并连接'}
          </button>
        </div>
      </div>
    </Modal>
  )
}
