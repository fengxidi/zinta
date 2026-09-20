<script setup>
import { ref, computed, nextTick, onMounted, watch, inject } from 'vue'
import { api, streamMessage } from '../api.js'
import { marked } from 'marked'
import hljs from 'highlight.js'

const toast = inject('toast')

/* ---------- marked 配置 ---------- */
marked.setOptions({
  breaks: true,
  gfm: true,
  highlight(code, lang) {
    if (lang && hljs.getLanguage(lang)) {
      try { return hljs.highlight(code, { language: lang }).value } catch { /* ignore */ }
    }
    return hljs.highlightAuto(code).value
  },
})

/* ---------- 状态 ---------- */
const agentId = ref('')
const agent = ref(null)
const sessions = ref([])
const activeSessionId = ref(null)
const messages = ref([]) // {role: 'user'|'assistant', content: string, status: string}
const prompt = ref('')
const sending = ref(false)
const chatAreaRef = ref(null)

/* ---------- 路由参数解析 ---------- */
function parseAgentId() {
  const hash = location.hash
  const m = hash.match(/[?&]agent=([^&]+)/)
  return m ? decodeURIComponent(m[1]) : ''
}

/* ---------- 加载 Agent 信息 ---------- */
async function loadAgent() {
  if (!agentId.value) return
  try {
    agent.value = await api(`/api/v1/agents/${agentId.value}`)
  } catch (e) {
    toast('加载 Agent 信息失败: ' + e.message, 'err')
  }
}

/* ---------- 加载会话列表 ---------- */
async function loadSessions() {
  if (!agentId.value) return
  try {
    const page = await api(`/api/v1/sessions?agent=${encodeURIComponent(agentId.value)}&limit=50`)
    sessions.value = page.items || []
  } catch {
    sessions.value = []
  }
}

/* ---------- 新建对话 ---------- */
async function newSession() {
  activeSessionId.value = null
  messages.value = []
  prompt.value = ''
}

/* ---------- 切换到已有会话 ---------- */
function switchSession(s) {
  activeSessionId.value = s.id
  messages.value = [
    { role: 'assistant', content: `_(历史会话 ${s.turns} 轮 — 消息内容不保留，继续对话即可)_`, status: 'done' },
  ]
}

/* ---------- 关闭会话 ---------- */
async function closeSession(s) {
  try {
    await api(`/api/v1/sessions/${s.id}`, { method: 'DELETE' })
    sessions.value = sessions.value.filter(x => x.id !== s.id)
    if (activeSessionId.value === s.id) {
      await newSession()
    }
    toast(`已关闭会话`, 'ok')
  } catch (e) {
    toast(e.message, 'err')
  }
}

/* ---------- 发送消息 ---------- */
async function send() {
  const text = prompt.value.trim()
  if (!text || sending.value) return

  // 添加用户消息
  messages.value.push({ role: 'user', content: text, status: 'done' })
  prompt.value = ''
  sending.value = true

  // 添加空的 assistant 消息占位
  const assistantMsg = { role: 'assistant', content: '', status: 'streaming' }
  messages.value.push(assistantMsg)
  await scrollToBottom()

  try {
    const path = activeSessionId.value
      ? `/api/v1/sessions/${activeSessionId.value}/messages`
      : `/api/v1/agents/${agentId.value}/messages`
    const body = { prompt: text }
    if (activeSessionId.value) {
      // sessionId already in path
    } else {
      body.sessionId = activeSessionId.value || undefined
    }

    const endFrame = await streamMessage(path, body, (ev) => {
      switch (ev.type) {
        case 'text':
          assistantMsg.content += ev.text
          scrollToBottom()
          break
        case 'tool_call':
          assistantMsg.content += `\n\n> **调用工具**: \`${ev.toolName || 'tool'}\`\n\n`
          break
        case 'result':
          // result 是完整回复;如果之前有 text 增量,以 result 为准
          if (ev.text) assistantMsg.content = ev.text
          break
        case 'status':
          if (ev.text === 'queued') {
            assistantMsg.content = '_(排队中…)_\n\n'
          }
          break
      }
      // 记录 sessionId(首次回复时返回)
      if (ev.sessionId && !activeSessionId.value) {
        activeSessionId.value = ev.sessionId
      }
    })

    assistantMsg.status = endFrame.status === 'done' ? 'done' : 'error'
    if (endFrame.status !== 'done' && endFrame.error) {
      assistantMsg.content += `\n\n> **错误**: ${endFrame.error}`
    }
    if (endFrame.sessionId && !activeSessionId.value) {
      activeSessionId.value = endFrame.sessionId
    }

    // 刷新会话列表(新会话会出现在列表中)
    await loadSessions()
  } catch (e) {
    assistantMsg.status = 'error'
    assistantMsg.content = `> **发送失败**: ${e.message}`
  } finally {
    sending.value = false
    await scrollToBottom()
  }
}

/* ---------- 键盘处理 ---------- */
function onKeydown(e) {
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    send()
  }
}

/* ---------- 滚动到底部 ---------- */
async function scrollToBottom() {
  await nextTick()
  if (chatAreaRef.value) {
    chatAreaRef.value.scrollTop = chatAreaRef.value.scrollHeight
  }
}

/* ---------- Markdown 渲染 ---------- */
function renderMarkdown(text) {
  if (!text) return ''
  return marked.parse(text)
}

/* ---------- 时间格式化 ---------- */
function fmtTime(t) {
  if (!t) return ''
  const d = new Date(t)
  const now = new Date()
  const isToday = d.toDateString() === now.toDateString()
  if (isToday) return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
  return d.toLocaleDateString('zh-CN', { month: 'short', day: 'numeric' }) + ' ' + d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
}

/* ---------- 返回 Agents 页 ---------- */
function goBack() {
  location.hash = '#/agents'
}

/* ---------- 生命周期 ---------- */
onMounted(async () => {
  agentId.value = parseAgentId()
  if (!agentId.value) {
    toast('缺少 Agent 参数', 'err')
    goBack()
    return
  }
  await loadAgent()
  await loadSessions()
})

// 监听 hash 变化(从其他页面跳回来时)
watch(() => location.hash, () => {
  const newId = parseAgentId()
  if (newId && newId !== agentId.value) {
    agentId.value = newId
    activeSessionId.value = null
    messages.value = []
    loadAgent()
    loadSessions()
  }
})
</script>

<template>
  <div class="chat-layout">
    <!-- 左侧:会话列表 -->
    <aside class="chat-sidebar">
      <div class="chat-sidebar-hd">
        <button class="btn sm" @click="goBack">← 返回</button>
        <span v-if="agent" class="chat-agent-name" :title="agent.name">{{ agent.name }}</span>
      </div>
      <button class="btn primary chat-new-btn" @click="newSession">+ 新对话</button>
      <div class="chat-session-list">
        <div
          v-for="s in sessions"
          :key="s.id"
          class="chat-session-item"
          :class="{ active: activeSessionId === s.id }"
          @click="switchSession(s)"
        >
          <div class="chat-session-title">
            {{ s.title || '对话 #' + s.id.slice(-6) }}
          </div>
          <div class="chat-session-meta">
            <span>{{ s.turns }} 轮</span>
            <span>{{ fmtTime(s.updatedAt || s.createdAt) }}</span>
            <button class="btn-icon" title="关闭" @click.stop="closeSession(s)">×</button>
          </div>
        </div>
        <div v-if="!sessions.length" class="empty">暂无会话</div>
      </div>
    </aside>

    <!-- 右侧:对话区 -->
    <div class="chat-main">
      <!-- Agent 状态栏 -->
      <div class="chat-topbar" v-if="agent">
        <span class="dot" :class="agent.status === 'online' ? 'ok' : 'err'"></span>
        <strong>{{ agent.name }}</strong>
        <span class="muted">{{ agent.type }}</span>
        <span v-if="agent.status !== 'online'" class="muted" style="margin-left: 8px">
          ({{ agent.status === 'offline' ? '离线 — 消息将在 runner 上线后送达' : agent.status }})
        </span>
      </div>

      <!-- 消息区 -->
      <div class="chat-area" ref="chatAreaRef">
        <div v-if="!messages.length" class="chat-empty">
          <p>向 <strong>{{ agent ? agent.name : 'Agent' }}</strong> 发送消息开始对话</p>
          <p class="muted">支持多轮对话，按 Enter 发送，Shift+Enter 换行</p>
        </div>
        <div
          v-for="(msg, i) in messages"
          :key="i"
          class="chat-msg"
          :class="msg.role"
        >
          <div class="chat-msg-bubble">
            <div v-if="msg.role === 'assistant'" class="chat-msg-md" v-html="renderMarkdown(msg.content)"></div>
            <pre v-else class="chat-msg-text">{{ msg.content }}</pre>
            <span v-if="msg.status === 'streaming'" class="chat-typing">●</span>
          </div>
        </div>
      </div>

      <!-- 输入区 -->
      <div class="chat-input-area">
        <textarea
          v-model="prompt"
          class="chat-input"
          placeholder="输入消息… (Enter 发送, Shift+Enter 换行)"
          rows="2"
          :disabled="sending"
          @keydown="onKeydown"
        ></textarea>
        <button class="btn primary chat-send-btn" :disabled="sending || !prompt.trim()" @click="send">
          {{ sending ? '发送中…' : '发送' }}
        </button>
      </div>
    </div>
  </div>
</template>
