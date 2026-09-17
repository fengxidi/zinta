<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api } from '../api.js'
import { fmtTime, truncate } from '../utils.js'

const toast = inject('toast')

const entries = ref([])
const loading = ref(false)
const err = ref('')
const cursorStack = ref([''])
const nextCursor = ref('')
const fAction = ref('')

const actions = computed(() => [...new Set(entries.value.map((e) => e.action))].sort())
const filtered = computed(() =>
  entries.value.filter((e) => !fAction.value || e.action === fAction.value),
)

const LIMIT = 50

async function load(cursor = '') {
  loading.value = true
  err.value = ''
  try {
    const q = new URLSearchParams({ limit: String(LIMIT) })
    if (cursor) q.set('cursor', cursor)
    const page = await api('/api/v1/admin/audit?' + q.toString())
    entries.value = page.items || []
    nextCursor.value = page.nextCursor || ''
  } catch (e) {
    err.value = e.message
    toast(e.message, 'err')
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

function actionClass(action) {
  if (action === 'turn_error' || action === 'auth_fail') return 'err'
  if (action === 'register' || action === 'key_created') return 'admin'
  return ''
}

function fmtMeta(meta) {
  if (!meta || !Object.keys(meta).length) return '-'
  return truncate(JSON.stringify(meta), 70)
}

onMounted(() => load(''))
</script>

<template>
  <div class="card">
    <div class="card-hd">
      <span>审计流水</span>
      <span class="grow"></span>
      <select v-model="fAction">
        <option value="">全部动作</option>
        <option v-for="a in actions" :key="a" :value="a">{{ a }}</option>
      </select>
      <button class="btn sm" :disabled="loading" @click="refresh">刷新</button>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="filtered.length">
      <thead>
        <tr>
          <th style="width: 170px">时间</th>
          <th>用户</th>
          <th>动作</th>
          <th>目标</th>
          <th>IP</th>
          <th>Meta</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="e in filtered" :key="e.id">
          <td class="muted">{{ fmtTime(e.at) }}</td>
          <td>{{ e.userId || '-' }}</td>
          <td><span class="badge" :class="actionClass(e.action)">{{ e.action }}</span></td>
          <td><span class="mono">{{ e.target || '-' }}</span></td>
          <td class="muted mono">{{ e.ip || '-' }}</td>
          <td class="muted" :title="e.meta ? JSON.stringify(e.meta) : ''">{{ fmtMeta(e.meta) }}</td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">暂无审计记录</div>

    <div class="pager">
      <span class="muted">每页 {{ LIMIT }} 条 · 最新在前</span>
      <button class="btn sm" :disabled="cursorStack.length <= 1" @click="prevPage">上一页</button>
      <button class="btn sm" :disabled="!nextCursor" @click="nextPage">下一页</button>
    </div>
  </div>
</template>
