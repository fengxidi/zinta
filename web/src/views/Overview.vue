<script setup>
import { inject, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api.js'

const isAdmin = inject('isAdmin')

const metrics = ref(null)
const stats = ref(null)
const err = ref('')
let timer = null

async function load() {
  err.value = ''
  try {
    const page = await api('/api/v1/agents?limit=200')
    const items = page.items || []
    stats.value = {
      total: items.length,
      online: items.filter((a) => a.status === 'online').length,
      offline: items.filter((a) => a.status === 'offline').length,
      disabled: items.filter((a) => a.status === 'disabled').length,
    }
    if (isAdmin.value) {
      metrics.value = await api('/api/v1/admin/metrics')
    }
  } catch (e) {
    err.value = e.message
  }
}

function fmtUptime(sec) {
  if (!sec && sec !== 0) return '-'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return d + 'd' + h + 'h'
  if (h > 0) return h + 'h' + m + 'm'
  return m + 'm'
}

onMounted(() => {
  load()
  timer = setInterval(load, 10000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <div class="row" style="justify-content: flex-end; margin-bottom: 12px">
    <span class="muted" style="font-size: 12px">每 10 秒自动刷新</span>
    <button class="btn sm" @click="load">刷新</button>
  </div>
  <p v-if="err" style="color: var(--err)">{{ err }}</p>

  <div v-if="metrics" class="stat-grid">
    <div class="stat"><div class="v">{{ metrics.runnersOnline }}</div><div class="k">在线 Runners</div></div>
    <div class="stat"><div class="v ok">{{ metrics.agentsOnline }}</div><div class="k">在线 Agents</div></div>
    <div class="stat"><div class="v">{{ metrics.turnsTotal }}</div><div class="k">Turn 总数</div></div>
    <div class="stat">
      <div class="v" :class="{ err: metrics.turnsFailed > 0 }">{{ metrics.turnsFailed }}</div>
      <div class="k">失败 Turns</div>
    </div>
    <div class="stat"><div class="v">{{ metrics.turnsActive }}</div><div class="k">进行中</div></div>
    <div class="stat"><div class="v muted">{{ fmtUptime(metrics.uptimeSeconds) }}</div><div class="k">Hub 运行时长</div></div>
  </div>

  <div v-if="stats" class="stat-grid">
    <div class="stat"><div class="v">{{ stats.total }}</div><div class="k">可见 Agents</div></div>
    <div class="stat"><div class="v ok">{{ stats.online }}</div><div class="k">online</div></div>
    <div class="stat"><div class="v muted">{{ stats.offline }}</div><div class="k">offline</div></div>
    <div v-if="stats.disabled" class="stat">
      <div class="v err">{{ stats.disabled }}</div><div class="k">disabled</div>
    </div>
  </div>

  <p v-if="!isAdmin" class="muted" style="font-size: 12.5px">
    当前为普通用户 token:仅统计你的可见范围;Hub 级指标(runners/turns)需 admin token 登录。
  </p>
</template>
