<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { fetchSharedSession, replaySharedTurnEvents } from '../api.js'
import { renderMarkdown } from '../markdown.js'
import { fmtTime } from '../utils.js'

const { t } = useI18n()

const token = new URLSearchParams((location.hash.split('?')[1] || '')).get('token') || ''
const loading = ref(true)
const err = ref('')
const data = ref(null)
const messages = ref([]) // {turn, prompt, content, status}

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

function note(msg, text) {
  if (msg.content && !msg.content.endsWith('\n\n')) msg.content += '\n\n'
  msg.content += `> _${text}_`
}

function statusBadgeClass(status) {
  if (status === 'done') return 'ok'
  if (status === 'error' || status === 'timeout') return 'err'
  return 'muted'
}

onMounted(async () => {
  if (!token) {
    loading.value = false
    err.value = t('shared.invalid')
    return
  }
  try {
    const view = await fetchSharedSession(token)
    data.value = view
    const turns = [...(view.turns || [])].sort((a, b) => a.seq - b.seq)
    messages.value = turns.map((turn) => ({
      turn,
      prompt: turn.prompt || '',
      content: '',
      status: turn.status,
    }))
    // 回放每轮事件;运行中的 turn 仅显示已持久化部分
    await Promise.all(
      turns.map(async (turn, i) => {
        let endFrame = null
        try {
          endFrame = await replaySharedTurnEvents(token, turn.id, (ev) => {
            const msg = messages.value[i]
            if (msg) applyEvent(msg, ev)
          })
        } catch {
          // 回放失败时保留已有内容并展示 turn 状态
        }
        const msg = messages.value[i]
        if (!msg) return
        if (endFrame && endFrame.status !== 'done') {
          msg.status = endFrame.status
          if (endFrame.status === 'canceled') note(msg, t('chat.canceled'))
          else if (endFrame.status === 'timeout') note(msg, t('chat.timeout') + (endFrame.error ? ': ' + endFrame.error : ''))
          else note(msg, `${t('chat.sendFailed')}: ${endFrame.error || ''}`)
        } else if (!endFrame && turn.status === 'error') {
          note(msg, `${t('chat.sendFailed')}: ${turn.error || t('chat.unfinished')}`)
        } else if (!endFrame && turn.status === 'canceled') {
          note(msg, t('chat.canceled'))
        } else if (!endFrame && turn.status === 'timeout') {
          note(msg, t('chat.timeout') + (turn.error ? ': ' + turn.error : ''))
        }
      }),
    )
    loading.value = false
  } catch (e) {
    err.value = e.code === 'not_found' ? t('shared.notFound') : e.message
    loading.value = false
  }
})
</script>

<template>
  <div class="shared-page">
    <header class="shared-topbar">
      <strong>{{ t('shared.title') }}</strong>
      <template v-if="data">
        <span class="badge">{{ data.agent.type }}</span>
        <span class="muted">{{ data.agent.name }}</span>
      </template>
      <span class="grow"></span>
      <a class="btn sm" href="/ui/">{{ t('shared.openConsole') }}</a>
    </header>

    <div v-if="loading" class="shared-body">
      <div class="empty">{{ t('shared.loading') }}</div>
    </div>
    <div v-else-if="err" class="shared-body">
      <div class="empty" style="color: var(--err)">{{ err }}</div>
    </div>
    <div v-else-if="data" class="shared-body">
      <div class="shared-meta">
        <div>
          <strong>{{ data.session.title || t('chat.chatTitle', { id: data.session.id.slice(-6) }) }}</strong>
          <span class="badge" :class="statusBadgeClass(data.session.status)">{{ data.session.status }}</span>
        </div>
        <div class="muted" style="font-size: 12px; margin-top: 4px">
          {{ t('chat.turns', { n: data.session.turns }) }} · {{ t('shared.createdAt', { at: fmtTime(data.session.createdAt) }) }}
        </div>
      </div>

      <div v-for="(m, i) in messages" :key="m.turn.id" class="shared-turn">
        <div class="chat-msg user">
          <div class="chat-msg-bubble">
            <pre class="chat-msg-text">{{ m.prompt }}</pre>
          </div>
        </div>
        <div class="chat-msg assistant">
          <div class="chat-msg-bubble">
            <div class="chat-msg-md" v-html="renderMarkdown(m.content)"></div>
            <span v-if="m.status === 'streaming' || m.status === 'queued'" class="chat-typing">●</span>
            <span v-if="m.status !== 'done'" class="badge" :class="statusBadgeClass(m.status)" style="margin-left: 6px">
              {{ m.status }}
            </span>
          </div>
        </div>
      </div>

      <div v-if="!messages.length" class="empty">{{ t('shared.empty') }}</div>
    </div>

    <footer class="shared-footer muted" style="font-size: 12px; text-align: center; padding: 10px">
      {{ t('shared.readonly') }}
    </footer>
  </div>
</template>
