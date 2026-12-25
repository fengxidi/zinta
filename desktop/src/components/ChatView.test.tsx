import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ChatView } from './ChatView'

const store = vi.hoisted(() => ({
  sessions: [] as Array<Record<string, unknown>>,
  nativeSessions: [] as Array<Record<string, unknown>>,
  nativeSessionsLoading: false,
  activeSessionId: null as string | null,
  messages: null as Array<Record<string, unknown>> | null,
  conversations: {} as Record<string, Record<string, unknown>>,
  loadOlderMessages: vi.fn(),
  native: {} as Record<string, unknown>,
  agents: [] as Array<Record<string, unknown>>,
  selectedAgentId: 'ag-1' as string | null,
  agentStatus: 'online',
  agentType: 'codex',
  agentLastCheck: undefined as { at: string; ok: boolean; detail?: string } | undefined,
  streaming: true,
  activeTurnId: 'tn-1' as string | null,
}))

vi.mock('../store/useAppStore', () => {
  const defaultAgent = () => ({
    id: 'ag-1',
    name: 'alpha',
    owner: 'alice',
    type: store.agentType,
    description: '',
    visibility: 'public',
    conn: { mode: 'ws-connector', native: store.native },
    policy: {},
    status: store.agentStatus,
    lastCheck: store.agentLastCheck,
    createdAt: '',
    updatedAt: '',
  })
  return {
    useAppStore: () => {
      const agents = store.agents.length > 0 ? store.agents : [defaultAgent()]
      return {
        agents,
        selectedAgentId: store.selectedAgentId,
        sessions: store.sessions,
        nativeSessions: store.nativeSessions,
        nativeSessionsLoading: store.nativeSessionsLoading,
        activeSessionId: store.activeSessionId,
        messages: store.messages ?? [{
          id: 'm-1',
          role: 'assistant',
          content: '',
          status: 'streaming',
          turnId: 'tn-1',
          thinking: 'reasoning in progress',
          toolCalls: [{ id: 'tool-1', name: 'read', detail: 'file.ts', status: 'running' }],
        }],
        streaming: store.streaming,
        activeTurnId: store.activeTurnId,
        conversations: store.conversations,
        selectAgent: vi.fn(),
        newSession: vi.fn(),
        openSession: vi.fn(),
        loadOlderMessages: store.loadOlderMessages,
        openNativeSession: vi.fn(),
        deleteSession: vi.fn(),
        deleteNativeSession: vi.fn(),
        sendMessage: vi.fn(),
        cancelTurn: vi.fn(),
        decideApproval: vi.fn(),
        updateAgent: vi.fn(),
        updateAgentModel: vi.fn(),
        updateAgentThinking: vi.fn(),
      }
    },
  }
})

vi.mock('../lib/agentModels', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../lib/agentModels')>()
  return {
    ...actual,
    useAgentModels: () => ({ models: [], loading: false, error: '', refresh: vi.fn() }),
    withCurrentModel: () => [],
  }
})

vi.mock('./Markdown', () => ({ Markdown: ({ content }: { content: string }) => <div>{content}</div> }))

describe('ChatView', () => {
  beforeEach(() => {
    store.sessions = []
    store.nativeSessions = []
    store.nativeSessionsLoading = false
    store.activeSessionId = null
    store.messages = null
    store.conversations = {}
    store.agents = []
    store.selectedAgentId = 'ag-1'
    store.agentStatus = 'online'
    store.agentType = 'codex'
    store.agentLastCheck = undefined
    store.streaming = true
    store.activeTurnId = 'tn-1'
    for (const key of Object.keys(store.native)) delete store.native[key]
  })

  it('keeps streaming thinking and tool execution collapsed by default', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="thinking-block"')
    expect(html).toContain('class="tool-group"')
    expect(html).toContain('进行中')
    expect(html).toContain('工具操作')
    expect(html).toContain('执行中')
    expect(html).not.toContain('reasoning in progress')
    expect(html).not.toContain('class="tool-operation tool-operation-details')
    expect(html).not.toMatch(/<details[^>]*class="(?:thinking-block|tool-group)"[^>]*open/)
  })

  it('shows the load-older control only while the session has older history', () => {
    store.activeSessionId = 'cs-1'
    store.conversations = {
      'ag-1': {
        activeSessionId: 'cs-1',
        messages: [],
        streaming: false,
        activeTurnId: null,
        olderTurnsCursor: 'cursor-1',
        hasOlderMessages: true,
        loadingOlderMessages: false,
      },
    }
    const ready = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(ready).toContain('加载更早消息')
    expect(ready).not.toContain('加载更早消息…')

    store.conversations['ag-1'].loadingOlderMessages = true
    const loading = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(loading).toContain('加载更早消息…')
    expect(loading).toMatch(/<button[^>]*disabled=""[^>]*>加载更早消息…/)
  })

  it('collapses very long prompts so opening a session does not mount huge markdown', () => {
    const tail = 'TAIL_SHOULD_NOT_RENDER_ON_OPEN'
    const longPrompt = `[PROJECT_STAGE:leader-review]\n${'很长的提示词内容。'.repeat(3000)}${tail}`
    store.messages = [
      { id: 'u-long', role: 'user', content: longPrompt, status: 'done' },
      { id: 'a-long', role: 'assistant', content: 'ok', status: 'done' },
    ]
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('项目指令 · leader-review')
    expect(html).toContain('展开完整内容')
    expect(html).toContain('字')
    expect(html).not.toContain(tail)
  })

  it('marks project sessions as read-only and hides their delete action', () => {
    store.activeSessionId = 'ps-1'
    store.sessions = [{
      id: 'ps-1', agentId: 'ag-1', userId: 'u-1', status: 'active',
      title: '项目开发 · Core', turns: 2, readOnly: true, createdAt: '', updatedAt: '',
    }]
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('项目会话 · 项目开发 · Core')
    expect(html).toContain('项目会话请在项目组中管理')
    expect(html).not.toContain('aria-label="删除会话 项目开发 · Core"')
  })

  it('shows duration metadata without changing the collapsed tool structure', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('工具操作')
    expect(html).toContain('1 项')
    expect(html).toContain('执行中')
  })

  it('keeps history in the right rail and only uses a session selector as narrow fallback', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="chat-side panel"')
    expect(html).toContain('最近会话')
    expect(html).toContain('class="chat-session-fallback"')
    expect(html).not.toContain('class="chat-toolbar-controls"')
    expect(html.match(/aria-label="切换会话"/g)).toHaveLength(1)
    expect(html).toContain('aria-label="添加图片或文件"')
    expect(html).toContain('class="composer-card"')
    expect(html).toContain('aria-label="权限模式：请求批准"')
    expect(html).toContain('aria-label="选择模型和推理强度"')
    expect(html).toContain('aria-label="删除当前会话"')
    expect(html).toContain('class="composer-model-picker"')
    expect(html).toContain('class="composer-model-trigger')
    expect(html).toContain('class="composer-send-button')
  })

  it('shows the configured model, provider and thinking level in one composer trigger', () => {
    store.native.model = 'openwebui/deepseek-v4.1-flash'
    store.native.thinking = 'high'
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('aria-label="选择模型和推理强度"')
    expect(html).toContain('class="composer-model-trigger-name">DeepSeek V4.1 Flash</span>')
    expect(html).toContain('class="composer-model-trigger-meta">· openwebui</span>')
    expect(html).toContain('class="composer-model-trigger-meta composer-model-trigger-thinking">· 高</span>')
    expect(html).toContain('title="模型：DeepSeek V4.1 Flash · openwebui · 推理强度：高"')
  })

  it('shows only the binary short name in the selected Agent trigger', () => {
    store.native.binary = '/usr/local/bin/codex'
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('<code class="agent-binary-name">codex</code>')
    expect(html).not.toContain('/usr/local/bin/codex')
    expect(html).not.toContain('agent-readiness')

    delete store.native.binary
    const fallback = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(fallback).toContain('<span class="agent-binary-fallback">默认 binary</span>')
  })

  it('shows a visible Agent chooser and keeps disabled Agents unselectable', () => {
    store.selectedAgentId = null
    store.agents = [
      {
        id: 'ag-online', name: 'alpha', owner: 'alice', type: 'codex', description: '',
        visibility: 'public', conn: { mode: 'ws-connector', native: { binary: '/opt/tools/codex' } },
        policy: {}, status: 'online', createdAt: '', updatedAt: '',
      },
      {
        id: 'ag-disabled', name: 'retired', owner: 'alice', type: 'opencode', description: '',
        visibility: 'public', conn: { mode: 'ws-connector', native: { binary: 'C:\\tools\\opencode.exe' } },
        policy: {}, status: 'disabled', createdAt: '', updatedAt: '',
      },
    ]
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="agent-chooser"')
    expect(html).toContain('<code class="agent-binary-name">codex</code>')
    expect(html).toContain('<code class="agent-binary-name">opencode.exe</code>')
    expect(html).not.toContain('/opt/tools/codex')
    expect(html).toContain('aria-disabled="true"')
    expect(html).toContain('>已停用</span>')
  })

  it('blocks sending for an offline Agent and explains why', () => {
    store.streaming = false
    store.activeTurnId = null
    store.agentStatus = 'offline'
    store.native.binary = '/usr/local/bin/codex'
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="composer-unavailable-note offline"')
    expect(html).toContain('alpha 当前离线，暂时无法发送消息。')
    expect(html).toContain('placeholder="当前 Agent 不可用"')
    expect(html).toContain('aria-label="alpha 当前离线，暂时无法发送消息。"')
    expect(html).toMatch(/<textarea[^>]*disabled=""/)
    expect(html).toMatch(/<button class="composer-tool-button composer-attach-button"[^>]*disabled=""/)
  })

  it('shows the start-conversation state with editable quick prompts and no load-session button', () => {
    store.messages = []
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('<strong>开始对话</strong>')
    expect(html).toContain('梳理当前项目结构')
    expect(html).toContain('aria-label="自定义快捷"')
    expect(html).not.toContain('加载最近本地对话')
  })

  it('deduplicates persisted native-history sessions against the native session list', () => {
    store.sessions = [
      { id: 'hub-native', nativeHistory: true, nativeSessionId: 'native-1', title: '旧记录', turns: 0, status: 'active' },
      { id: 'hub-1', title: '普通会话', turns: 2, status: 'active' },
    ]
    store.nativeSessions = [{ id: 'native-1', title: '真实本地会话' }]
    store.activeSessionId = 'hub-native'
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('2 个会话')
    expect(html).toContain('普通会话')
    expect(html).toContain('真实本地会话')
    expect(html).not.toContain('旧记录')
    expect(html).toContain('aria-label="删除会话 普通会话"')
    expect(html).toContain('aria-label="删除会话 真实本地会话"')
    expect(html).toContain('处理中')
    expect(html).toMatch(/<button class="session-open active(?: processing)?" type="button"[^>]*>.*真实本地会话/s)
  })

  it('shows local session loading state without hiding cached sessions', () => {
    store.nativeSessions = [{ id: 'native-1', title: '缓存会话' }]
    store.nativeSessionsLoading = true
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('正在加载本地会话')
    expect(html).toContain('缓存会话')
  })

  it('keeps only the workspace menu and side-panel toggle at the top right', () => {
    store.native.workdir = '/workspace/project'
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('class="chat-head-actions"')
    expect(html).toContain('aria-label="工作区菜单"')
    expect(html).toContain('title="工作区菜单：文件目录、文件变更、终端"')
    expect(html).toContain('aria-label="隐藏侧边栏"')
    expect(html).not.toContain('aria-label="会话菜单"')
    expect(html).not.toContain('chat-terminal-toggle')
    expect(html).not.toContain('chat-terminal-drawer')
    expect(html).toContain('class="chat-side-tabs"')
    expect(html).toContain('aria-label="侧边栏"')
  })

  it('disables the side-panel controls when the window cannot fit them', () => {
    store.native.workdir = '/workspace/project'
    const html = renderToStaticMarkup(
      <ChatView
        workspaceMode
        workdir="/workspace/project"
        workspacePanelOpen={false}
        workspacePanelAvailable={false}
        onWorkspacePanelOpenChange={() => undefined}
        onWorkspacePanelTabChange={() => undefined}
        onQuickStart={() => undefined}
      />,
    )
    expect(html).toContain('aria-label="窗口宽度不足，侧边栏不可用"')
    expect(html).toContain('title="窗口宽度不足，无法展开侧边栏"')
  })

  it('disables the workspace menu when the Agent has no workdir', () => {
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('title="当前 Agent 未配置工作目录，无法打开文件与终端"')
    expect(html).toContain('aria-label="工作区菜单"')
  })

  it('uses the same top-right actions and sidebar toggle in workspace mode', () => {
    store.native.workdir = '/workspace/project'
    const html = renderToStaticMarkup(
      <ChatView
        workspaceMode
        workdir="/workspace/project"
        workspacePanelOpen
        onWorkspacePanelOpenChange={() => undefined}
        onWorkspacePanelTabChange={() => undefined}
        onQuickStart={() => undefined}
      />,
    )
    expect(html).toContain('aria-label="工作区菜单"')
    expect(html).toContain('aria-label="隐藏侧边栏"')
    expect(html).not.toContain('class="workspace-terminal-pane"')
  })

  it('hides deletion for native sessions whose adapter cannot delete them', () => {
    store.nativeSessions = [{ id: 'native-1', title: '只读本地会话', deletable: false }]
    const html = renderToStaticMarkup(<ChatView onQuickStart={() => undefined} />)
    expect(html).toContain('只读本地会话')
    expect(html).not.toContain('aria-label="删除会话 只读本地会话"')
  })

  it('renders per-file and bulk review actions for workspace changes', () => {
    const html = renderToStaticMarkup(
      <ChatView
        onQuickStart={() => undefined}
        workspaceMode
        changedFiles={[{ path: 'src/a.ts', status: 'M', indexStatus: ' ', worktreeStatus: 'M', additions: 3, deletions: 1, binary: false, untracked: false, conflicted: false }]}
        onApplyFile={() => undefined}
        onRejectFile={() => undefined}
        onApplyAll={() => undefined}
        onRejectAll={() => undefined}
      />,
    )
    expect(html).toContain('应用全部')
    expect(html).toContain('拒绝全部')
    expect(html).not.toContain('aria-label="切换会话"')
    expect(html.match(/aria-label="切换 Agent"/g)).toHaveLength(1)
    expect(html).toContain('>应用<')
    expect(html).toContain('>拒绝<')
  })
})
