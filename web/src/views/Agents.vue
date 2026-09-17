<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api } from '../api.js'
import { fmtSince, fmtTime, statusClass, truncate } from '../utils.js'

const toast = inject('toast')

const agents = ref([])
const loading = ref(false)
const err = ref('')
const cursorStack = ref(['']) // 游标栈:当前页起点
const nextCursor = ref('')
const fStatus = ref('')
const fType = ref('')

const types = computed(() => [...new Set(agents.value.map((a) => a.type))].sort())

const filtered = computed(() =>
  agents.value.filter(
    (a) => (!fStatus.value || a.status === fStatus.value) && (!fType.value || a.type === fType.value),
  ),
)

async function load(cursor = '') {
  loading.value = true
  err.value = ''
  try {
    const q = new URLSearchParams({ limit: '50' })
    if (cursor) q.set('cursor', cursor)
    const page = await api('/api/v1/agents?' + q.toString())
    agents.value = page.items || []
    nextCursor.value = page.nextCursor || ''
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

function nextPage() {
  if (!nextCursor.value) return
  cursorStack.value.push(nextCursor.value)
  load(nextCursor.value)
}

function prevPage() {
  if (cursorStack.value.length <= 1) return
  cursorStack.value.pop()
  load(cursorStack.value[cursorStack.value.length - 1] || '')
}

function refresh() {
  cursorStack.value = ['']
  load('')
}

async function checkAgent(a) {
  try {
    const res = await api(`/api/v1/agents/${a.id}/check`, { method: 'POST' })
    toast(`检查 ${a.name}: ${res.ok ? '正常' : '异常'} — ${res.detail || ''}`, res.ok ? 'ok' : 'err')
    refresh()
  } catch (e) {
    toast(friendly(e), 'err')
  }
}

async function removeAgent(a) {
  if (!window.confirm(`删除 agent "${a.name}"?将级联关闭其会话(force)。`)) return
  try {
    await api(`/api/v1/agents/${a.id}?force=1`, { method: 'DELETE' })
    toast(`已删除 ${a.name}`, 'ok')
    refresh()
  } catch (e) {
    toast(friendly(e), 'err')
  }
}

function friendly(e) {
  if (e.code === 'forbidden') return '无权限:该操作仅 agent 的 owner 可执行'
  if (e.code === 'agent_offline') return 'agent 离线,无法检查'
  return e.message
}

onMounted(() => load(''))
</script>

<template>
  <div class="card">
    <div class="card-hd">
      <span>Agents</span>
      <span class="grow"></span>
      <select v-model="fStatus">
        <option value="">全部状态</option>
        <option value="online">online</option>
        <option value="offline">offline</option>
        <option value="disabled">disabled</option>
      </select>
      <select v-model="fType">
        <option value="">全部类型</option>
        <option v-for="t in types" :key="t" :value="t">{{ t }}</option>
      </select>
      <button class="btn sm" :disabled="loading" @click="refresh">刷新</button>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="filtered.length">
      <thead>
        <tr>
          <th>Agent</th>
          <th>类型</th>
          <th>状态</th>
          <th>可见性</th>
          <th>最近检查</th>
          <th>描述</th>
          <th style="width: 130px">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="a in filtered" :key="a.id">
          <td>
            <span class="mono">{{ a.owner }}/{{ a.name }}</span>
          </td>
          <td><span class="badge">{{ a.type }}</span></td>
          <td>
            <span class="dot" :class="statusClass(a.status)"></span>{{ a.status }}
          </td>
          <td>{{ a.visibility }}</td>
          <td>
            <template v-if="a.lastCheck">
              <span class="dot" :class="a.lastCheck.ok ? 'ok' : 'err'"></span>
              <span class="muted" :title="fmtTime(a.lastCheck.at)">{{ fmtSince(a.lastCheck.at) }}前</span>
            </template>
            <span v-else class="muted">-</span>
          </td>
          <td class="muted">{{ truncate(a.description, 40) || '-' }}</td>
          <td>
            <button class="btn sm" @click="checkAgent(a)">检查</button>
            <button class="btn sm danger" style="margin-left: 6px" @click="removeAgent(a)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">没有可见的 agent</div>

    <div class="pager">
      <button class="btn sm" :disabled="cursorStack.length <= 1" @click="prevPage">上一页</button>
      <button class="btn sm" :disabled="!nextCursor" @click="nextPage">下一页</button>
    </div>
  </div>
</template>
