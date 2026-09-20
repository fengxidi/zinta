<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { fmtTime, truncate } from '../utils.js'

const { t } = useI18n()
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
      <span>{{ t('audit.title') }}</span>
      <span class="grow"></span>
      <select v-model="fAction">
        <option value="">{{ t('audit.allActions') }}</option>
        <option v-for="a in actions" :key="a" :value="a">{{ a }}</option>
      </select>
      <button class="btn sm" :disabled="loading" @click="refresh">{{ t('common.refresh') }}</button>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="filtered.length">
      <thead>
        <tr>
          <th style="width: 170px">{{ t('audit.th.time') }}</th>
          <th>{{ t('audit.th.user') }}</th>
          <th>{{ t('audit.th.action') }}</th>
          <th>{{ t('audit.th.target') }}</th>
          <th>{{ t('audit.th.ip') }}</th>
          <th>{{ t('audit.th.meta') }}</th>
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
    <div v-else-if="!loading && !err" class="empty">{{ t('audit.noRecord') }}</div>

    <div class="pager">
      <span class="muted">{{ t('audit.pagerInfo', { limit: LIMIT }) }}</span>
      <button class="btn sm" :disabled="cursorStack.length <= 1" @click="prevPage">{{ t('common.prevPage') }}</button>
      <button class="btn sm" :disabled="!nextCursor" @click="nextPage">{{ t('common.nextPage') }}</button>
    </div>
  </div>
</template>
