<script setup>
import { ref, computed, nextTick, onMounted, watch, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  api,
  streamMessage,
  replayTurnEvents,
  listSessionTurns,
  cancelTurn,
  pauseSession,
  deleteSession,
  shareSession,
  unshareSession,
} from '../api.js'
import { renderMarkdown } from '../markdown.js'
import { copyText, fmtTime } from '../utils.js'

const { t } = useI18n()
const toast = inject('toast')

/* ---------- 状态 ---------- */
const agentId = ref('')
const agent = ref(null)
const sessions = ref([])
const activeSessionId = ref(null)
const messages = ref([]) // {role: 'user'|'assistant', content: string, status: string, turnId?}
const prompt = ref('')
const sending = ref(false)
const loadingHistory = ref(false)
const activeTurnId = ref('')
const canceling = ref(false)
const chatAreaRef = ref(null)
const showClosed = ref(false)

const closedCount = computed(() => sessions.value.filter((s) => s.status === 'closed').length)
const visibleSessions = computed(() =>
  showClosed.value ? sessions.value : sessions.value.filter((s) => s.status !== 'closed'),
)
const activeSessionClosed = computed(
  () => !!sessions.value.find((s) => s.id === activeSessionId.value && s.status === 'closed'),
)

// 切换会话/新建时递增:异步回放与流回调据此丢弃过期结果
let viewToken = 0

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
    toast(t('chat.loadFailed') + ': ' + e.message, 'err')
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
  viewToken++
  activeSessionId.value = null
  messages.value = []
  prompt.value = ''
  sending.value = false
  canceling.value = false
  activeTurnId.value = ''
  loadingHistory.value = false
}

/* ---------- 切换到已有会话 ---------- */
async function switchSession(s) {
  if (sending.value || activeSessionId.value === s.id) {
    if (activeSessionId.value === s.id) return
  }
  viewToken++
  const token = viewToken
  activeSessionId.value = s.id
  messages.value = []
  sending.value = false
  canceling.value = false
  activeTurnId.value = ''
  await loadHistory(s.id, token)
}

/* ---------- 历史回放 ---------- */
function isRunningStatus(status) {
  return status === 'queued' || status === 'streaming'
}

async function fetchAllTurns(sessionId) {
  const turns = []
  let cursor = ''
  for (let i = 0; i < 20; i++) {
    const page = await listSessionTurns(sessionId, { limit: 100, cursor })
    turns.push(...(page.items || []))
    cursor = page.nextCursor || ''
    if (!cursor) break
  }
  return turns
}

function initialStatus(turn) {
  if (turn.status === 'done') return 'done'
  if (isRunningStatus(turn.status)) return 'streaming'
  return 'error'
}

async function loadHistory(sessionId, token) {
  loadingHistory.value = true
  try {
    const turns = await fetchAllTurns(sessionId)
    if (token !== viewToken) return
    turns.sort((a, b) => a.seq - b.seq)
    const entries = []
    for (const turn of turns) {
      messages.value.push({ role: 'user', content: turn.prompt || turn.promptDigest || '', status: 'done' })
      const assistant = { role: 'assistant', content: '', status: initialStatus(turn), turnId: turn.id }
      messages.value.push(assistant)
      entries.push({ turn, idx: messages.value.length - 1 })
    }
    await scrollToBottom()
    await Promise.all(entries.map((e) => replayHistoryTurn(e.turn, e.idx, token)))
  } catch (e) {
    if (token === viewToken) toast(t('chat.loadHistoryFailed') + ': ' + e.message, 'err')
  } finally {
    if (token === viewToken) loadingHistory.value = false
  }
}

async function replayHistoryTurn(turn, idx, token) {
  const running = isRunningStatus(turn.status)
  if (running) {
    sending.value = true
    activeTurnId.value = turn.id
    canceling.value = false
  }
  try {
    const endFrame = await replayTurnEvents(turn.id, (ev) => {
      if (token !== viewToken) return
      const msg = messages.value[idx]
      if (!msg) return
      applyEvent(msg, ev)
      scrollToBottom()
    })
    if (token !== viewToken) return
    const msg = messages.value[idx]
    if (!msg) return
    if (endFrame) {
      applyEnd(msg, endFrame)
    } else if (!running) {
      msg.status = 'error'
    } else {
      // 运行中的 turn 被中断/无结束帧:按已持久化状态收尾
      applyTurnStatus(msg, turn)
    }
  } catch (e) {
    if (token !== viewToken) return
    const msg = messages.value[idx]
    if (msg) {
      msg.status = 'error'
      if (running) applyTurnStatus(msg, turn)
      else msg.content += (msg.content ? '\n\n' : '') + `> **${t('chat.sendFailed')}**: ${e.message}`
    }
  } finally {
    if (token === viewToken && running) {
      sending.value = false
      activeTurnId.value = ''
      canceling.value = false
      await scrollToBottom()
    }
  }
}

/* ---------- 事件应用 ---------- */
function applyEvent(msg, ev) {
  switch (ev.type) {
    case 'text':
      if (ev.text) msg.content += ev.text
      break
    case 'tool_call':
      msg.content += `\n\n> **${t('chat.toolCall')}**: \`${ev.toolName || 'tool'}\`\n\n`
      break
    case 'result':
      if (ev.text) msg.content = ev.text
      break
    case 'status':
      if (ev.text === 'queued' && !msg.content) msg.content = t('chat.queued') + '\n\n'
      break
    case 'error':
      if (ev.text) {
        if (msg.content && !msg.content.endsWith('\n\n')) msg.content += '\n\n'
        msg.content += `> **${t('chat.sendFailed')}**: ${ev.text}`
      }
      break
  }
}

function appendNote(msg, note) {
  if (msg.content && !msg.content.endsWith('\n\n')) msg.content += '\n\n'
  msg.content += `> _${note}_`
}

function applyEnd(msg, endFrame) {
  if (!endFrame) return
  if (endFrame.status === 'done') {
    msg.status = 'done'
    return
  }
  msg.status = endFrame.status || 'error'
  if (endFrame.status === 'canceled') {
    appendNote(msg, t('chat.canceled'))
  } else if (endFrame.status === 'timeout') {
    appendNote(msg, t('chat.timeout') + (endFrame.error ? ': ' + endFrame.error : ''))
  } else {
    appendNote(msg, `${t('chat.sendFailed')}: ${endFrame.error || ''}`)
  }
}

function applyTurnStatus(msg, turn) {
  if (turn.status === 'done') {
    msg.status = 'done'
  } else if (turn.status === 'canceled') {
    msg.status = 'canceled'
    appendNote(msg, t('chat.canceled'))
  } else if (turn.status === 'timeout') {
    msg.status = 'timeout'
    appendNote(msg, t('chat.timeout') + (turn.error ? ': ' + turn.error : ''))
  } else {
    msg.status = 'error'
    appendNote(msg, `${t('chat.sendFailed')}: ${turn.error || t('chat.unfinished')}`)
  }
}

/* ---------- 暂停会话(保留记录,拒绝新消息) ---------- */
async function pauseSessionOf(s) {
  try {
    await pauseSession(s.id)
    const item = sessions.value.find((x) => x.id === s.id)
    if (item) item.status = 'closed'
    toast(t('chat.sessionPaused'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  }
}

/* ---------- 删除会话(连同记录,不可恢复) ---------- */
async function removeSession(s) {
  if (!window.confirm(t('chat.deleteConfirm', { title: s.title || s.id }))) return
  try {
    await deleteSession(s.id)
    sessions.value = sessions.value.filter((x) => x.id !== s.id)
    if (activeSessionId.value === s.id) {
      await newSession()
    }
    toast(t('chat.sessionDeleted'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  }
}

/* ---------- 发送消息 ---------- */
function newIdempotencyKey() {
  if (crypto.randomUUID) return crypto.randomUUID()
  return 'k-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 12)
}

async function send() {
  const text = prompt.value.trim()
  if (!text || sending.value || activeSessionClosed.value) return

  const token = viewToken
  messages.value.push({ role: 'user', content: text, status: 'done' })
  const assistantMsg = { role: 'assistant', content: '', status: 'streaming' }
  messages.value.push(assistantMsg)
  const idx = messages.value.length - 1
  prompt.value = ''
  sending.value = true
  canceling.value = false
  activeTurnId.value = ''
  await scrollToBottom()

  try {
    const path = activeSessionId.value
      ? `/api/v1/sessions/${activeSessionId.value}/messages`
      : `/api/v1/agents/${agentId.value}/messages`
    const body = { prompt: text }
    if (activeSessionId.value) body.sessionId = activeSessionId.value

    const endFrame = await streamMessage(
      path,
      body,
      (ev) => {
        if (token !== viewToken) return
        if (ev.turnId) activeTurnId.value = ev.turnId
        applyEvent(messages.value[idx], ev)
        scrollToBottom()
      },
      {
        idempotencyKey: newIdempotencyKey(),
        onStart: ({ turnId }) => {
          if (token === viewToken && turnId) activeTurnId.value = turnId
        },
      },
    )

    if (token === viewToken) {
      applyEnd(messages.value[idx], endFrame)
      if (endFrame.sessionId && !activeSessionId.value) {
        activeSessionId.value = endFrame.sessionId
      }
    }

    await loadSessions()
  } catch (e) {
    if (token === viewToken) {
      const msg = messages.value[idx]
      msg.status = 'error'
      appendNote(msg, `${t('chat.sendFailed')}: ${e.message}`)
    }
  } finally {
    if (token === viewToken) {
      sending.value = false
      canceling.value = false
      activeTurnId.value = ''
      await scrollToBottom()
    }
  }
}

/* ---------- 取消运行中的 turn ---------- */
async function stopTurn() {
  if (!activeTurnId.value || canceling.value) return
  canceling.value = true
  try {
    await cancelTurn(activeTurnId.value)
    toast(t('chat.cancelRequested'), 'ok')
  } catch (e) {
    canceling.value = false
    toast(e.message, 'err')
  }
}

/* ---------- 会话分享 ---------- */
const shareModal = ref(false)
const shareTtl = ref(86400)
const shareBusy = ref(false)
const shareToken = ref('')
const shareExpiresAt = ref('')

const activeSession = computed(() => sessions.value.find((s) => s.id === activeSessionId.value) || null)

function openShare() {
  if (!activeSessionId.value) return
  shareToken.value = activeSession.value?.shareToken || ''
  shareExpiresAt.value = activeSession.value?.shareExpiresAt || ''
  shareTtl.value = 86400
  shareModal.value = true
}

function shareUrl() {
  return shareToken.value ? `${location.origin}/ui/#/shared?token=${shareToken.value}` : ''
}

function patchSession(fields) {
  const s = sessions.value.find((x) => x.id === activeSessionId.value)
  if (s) Object.assign(s, fields)
}

async function genShare() {
  if (!activeSessionId.value) return
  shareBusy.value = true
  try {
    const res = await shareSession(activeSessionId.value, Number(shareTtl.value))
    shareToken.value = res.token
    shareExpiresAt.value = res.expiresAt
    patchSession({ shareToken: res.token, shareExpiresAt: res.expiresAt })
    toast(t('chat.shareCreated'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    shareBusy.value = false
  }
}

async function revokeShare() {
  if (!activeSessionId.value) return
  shareBusy.value = true
  try {
    await unshareSession(activeSessionId.value)
    shareToken.value = ''
    shareExpiresAt.value = ''
    patchSession({ shareToken: '', shareExpiresAt: null })
    toast(t('chat.shareRevoked'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    shareBusy.value = false
  }
}

async function copyShareUrl() {
  const ok = await copyText(shareUrl())
  toast(ok ? t('common.copied') : t('common.copyFailed'), ok ? 'ok' : 'err')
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

/* ---------- 返回 Agents 页 ---------- */
function goBack() {
  location.hash = '#/agents'
}

/* ---------- 生命周期 ---------- */
onMounted(async () => {
  agentId.value = parseAgentId()
  if (!agentId.value) {
    toast(t('chat.missingAgent'), 'err')
    goBack()
    return
  }
  await loadAgent()
  await loadSessions()
})

watch(
  () => location.hash,
  () => {
    const newId = parseAgentId()
    if (newId && newId !== agentId.value) {
      agentId.value = newId
      newSession()
      loadAgent()
      loadSessions()
    }
  },
)
</script>

<template>
  <div class="chat-layout">
    <!-- 左侧:会话列表 -->
    <aside class="chat-sidebar">
      <div class="chat-sidebar-hd">
        <button class="btn sm" @click="goBack">{{ t('chat.back') }}</button>
        <span v-if="agent" class="chat-agent-name" :title="agent.name">{{ agent.name }}</span>
      </div>
      <button class="btn primary chat-new-btn" @click="newSession">{{ t('chat.newChat') }}</button>
      <div class="chat-session-list">
        <div
          v-for="s in visibleSessions"
          :key="s.id"
          class="chat-session-item"
          :class="{ active: activeSessionId === s.id, closed: s.status === 'closed' }"
          @click="switchSession(s)"
        >
          <div class="chat-session-title">
            {{ s.title || t('chat.chatTitle', { id: s.id.slice(-6) }) }}
          </div>
          <div class="chat-session-meta">
            <span>{{ t('chat.turns', { n: s.turns }) }}</span>
            <span v-if="s.status === 'closed'" class="chat-badge">{{ t('chat.paused') }}</span>
            <span v-if="s.shareToken" class="chat-badge" :title="t('chat.shared')">{{ t('chat.shared') }}</span>
            <span>{{ fmtTime(s.updatedAt || s.createdAt) }}</span>
            <button
              v-if="s.status !== 'closed'"
              class="btn-icon"
              :title="t('chat.pause')"
              @click.stop="pauseSessionOf(s)"
            >
              ⏸
            </button>
            <button class="btn-icon" :title="t('chat.delete')" @click.stop="removeSession(s)">×</button>
          </div>
        </div>
        <div v-if="!visibleSessions.length" class="empty">{{ t('chat.noSession') }}</div>
      </div>
      <label v-if="closedCount" class="chat-show-closed">
        <input type="checkbox" v-model="showClosed" />
        {{ t('chat.showPaused', { n: closedCount }) }}
      </label>
    </aside>

    <!-- 右侧:对话区 -->
    <div class="chat-main">
      <!-- Agent 状态栏 -->
      <div class="chat-topbar" v-if="agent">
        <span class="dot" :class="agent.status === 'online' ? 'ok' : 'err'"></span>
        <strong>{{ agent.name }}</strong>
        <span class="muted">{{ agent.type }}</span>
        <span v-if="agent.status !== 'online'" class="muted" style="margin-left: 8px">
          ({{ agent.status === 'offline' ? t('chat.offlineHint') : agent.status }})
        </span>
        <span v-if="activeSessionClosed" class="chat-badge" style="margin-left: 8px">
          {{ t('chat.paused') }}
        </span>
        <span class="grow"></span>
        <button v-if="activeSessionId" class="btn sm" :title="t('chat.share')" @click="openShare">
          {{ t('chat.share') }}
        </button>
      </div>

      <!-- 消息区 -->
      <div class="chat-area" ref="chatAreaRef">
        <div v-if="loadingHistory && !messages.length" class="chat-empty">
          <p class="muted">{{ t('chat.loadingHistory') }}</p>
        </div>
        <div v-else-if="!messages.length" class="chat-empty">
          <p>{{ t('chat.empty1', { name: agent ? agent.name : 'Agent' }) }}</p>
          <p class="muted">{{ t('chat.empty2') }}</p>
        </div>
        <div v-for="(msg, i) in messages" :key="i" class="chat-msg" :class="msg.role">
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
          :placeholder="activeSessionClosed ? t('chat.pausedInputHint') : t('chat.inputPlaceholder')"
          rows="2"
          :disabled="sending || activeSessionClosed"
          @keydown="onKeydown"
        ></textarea>
        <button
          v-if="sending"
          class="btn chat-stop-btn"
          :disabled="!activeTurnId || canceling"
          :title="t('chat.stop')"
          @click="stopTurn"
        >
          {{ canceling ? t('chat.canceling') : t('chat.stop') }}
        </button>
        <button
          class="btn primary chat-send-btn"
          :disabled="sending || !prompt.trim() || activeSessionClosed"
          @click="send"
        >
          {{ sending ? t('chat.sending') : t('chat.send') }}
        </button>
      </div>
    </div>
  </div>

  <!-- 会话分享弹窗 -->
  <div v-if="shareModal" class="modal-mask" @click.self="shareModal = false">
    <div class="modal">
      <div class="modal-hd">{{ t('chat.shareTitle') }}</div>
      <p class="muted" style="font-size: 12.5px; margin: 4px 0 10px">
        {{ t('chat.shareDesc') }}
      </p>
      <div v-if="shareToken">
        <div class="row" style="gap: 6px">
          <input :value="shareUrl()" readonly style="flex: 1; font-size: 12px" @click="$event.target.select()" />
          <button class="btn sm" @click="copyShareUrl">{{ t('common.copy') }}</button>
        </div>
        <p v-if="shareExpiresAt" class="muted" style="font-size: 12px; margin-top: 6px">
          {{ t('chat.shareExpires', { at: fmtTime(shareExpiresAt) }) }}
        </p>
        <div class="row" style="justify-content: flex-end; margin-top: 12px">
          <button class="btn sm danger" :disabled="shareBusy" @click="revokeShare">{{ t('chat.shareRevoke') }}</button>
          <button class="btn" @click="shareModal = false">{{ t('common.close') }}</button>
        </div>
      </div>
      <div v-else>
        <label class="muted" style="font-size: 12.5px">{{ t('chat.shareTtl') }}</label>
        <div class="row" style="margin-top: 6px">
          <select v-model="shareTtl">
            <option :value="3600">{{ t('chat.ttl1h') }}</option>
            <option :value="86400">{{ t('chat.ttl1d') }}</option>
            <option :value="604800">{{ t('chat.ttl7d') }}</option>
            <option :value="2592000">{{ t('chat.ttl30d') }}</option>
          </select>
          <span class="grow"></span>
          <button class="btn" @click="shareModal = false">{{ t('common.cancel') }}</button>
          <button class="btn primary" :disabled="shareBusy" @click="genShare">
            {{ shareBusy ? t('common.loading') : t('chat.shareGenerate') }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
