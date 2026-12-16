<script setup>
import { inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { copyText, fmtTime } from '../utils.js'

const { t } = useI18n()
const toast = inject('toast')
const isAdmin = inject('isAdmin')

const keys = ref([])
const loading = ref(false)
const err = ref('')
const newName = ref('')
const creating = ref(false)
const createdToken = ref('')
const newScopes = ref([])
const SCOPE_OPTIONS = ['mcp:read', 'mcp:chat']

// admin:全量用户凭证总览
const adminKeys = ref([])
const adminErr = ref('')
const adminUser = ref('')
const adminBusy = ref(false)

async function load() {
  loading.value = true
  err.value = ''
  try {
    const page = await api('/api/v1/api-keys')
    keys.value = page.items || []
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

async function createKey() {
  await doCreateKey('')
}

async function createRunnerKey() {
  await doCreateKey('runner')
}

async function doCreateKey(scope) {
  const name = newName.value.trim()
  if (!name) {
    toast(t('keys.inputRequired'), 'err')
    return
  }
  creating.value = true
  try {
    const body = { name }
    if (scope) body.scope = scope
    if (scope !== 'runner' && newScopes.value.length) body.scopes = [...newScopes.value]
    const res = await api('/api/v1/api-keys', { method: 'POST', body })
    createdToken.value = res.token
    newName.value = ''
    newScopes.value = []
    toast(t('keys.created'), 'ok')
    load()
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    creating.value = false
  }
}

async function removeKey(k) {
  if (!window.confirm(t('keys.confirmDelete', { name: k.name, id: k.id }))) return
  try {
    await api('/api/v1/api-keys/' + k.id, { method: 'DELETE' })
    toast(t('keys.deleted', { id: k.id }), 'ok')
    load()
  } catch (e) {
    toast(e.message, 'err')
  }
}

async function copy(text) {
  const ok = await copyText(text)
  toast(ok ? t('common.copied') : t('common.copyFailed'), ok ? 'ok' : 'err')
}

async function loadAdminKeys() {
  if (!isAdmin.value) return
  adminBusy.value = true
  adminErr.value = ''
  try {
    const q = new URLSearchParams()
    q.set('limit', '100')
    if (adminUser.value.trim()) q.set('user', adminUser.value.trim())
    const page = await api('/api/v1/admin/api-keys?' + q.toString())
    adminKeys.value = page.items || []
  } catch (e) {
    adminErr.value = e.message
  } finally {
    adminBusy.value = false
  }
}

async function removeAnyKey(v) {
  if (!window.confirm(t('keys.confirmRevoke', { user: v.userName, name: v.key.name, id: v.key.id }))) return
  try {
    await api('/api/v1/admin/api-keys/' + v.key.id, { method: 'DELETE' })
    toast(t('keys.revoked', { id: v.key.id }), 'ok')
    loadAdminKeys()
  } catch (e) {
    toast(e.message, 'err')
  }
}

onMounted(() => {
  load()
  loadAdminKeys()
})
</script>

<template>
  <div class="card">
    <div class="card-hd">{{ t('keys.myTitle') }}</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="newName" type="text" :placeholder="t('keys.namePlaceholder')" @keyup.enter="createKey" />
        <button class="btn primary" :disabled="creating" @click="createKey">
          {{ creating ? t('keys.creating') : t('keys.createBtn') }}
        </button>
        <button class="btn" :disabled="creating" @click="createRunnerKey" title="Runner-scoped key for agent host">
          {{ t('keys.createRunnerBtn') }}
        </button>
      </div>
      <div class="row" style="margin-top: 8px; gap: 10px">
        <span class="muted" style="font-size: 12px">{{ t('keys.scopesLabel') }}</span>
        <label v-for="sc in SCOPE_OPTIONS" :key="sc" style="font-size: 12px; display: flex; align-items: center; gap: 4px">
          <input v-model="newScopes" type="checkbox" :value="sc" />
          {{ sc }}
        </label>
        <span class="hint">{{ t('keys.scopesHint') }}</span>
      </div>

      <div v-if="createdToken" class="tokenbox">
        <strong>{{ t('keys.generatedTitle') }}</strong>
        <div class="tok">{{ createdToken }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(createdToken)">{{ t('keys.copyToken') }}</button>
          <span class="hint">{{ t('keys.generatedHint') }}</span>
        </div>
      </div>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="keys.length">
      <thead>
        <tr>
          <th>{{ t('keys.th.id') }}</th>
          <th>{{ t('keys.th.name') }}</th>
          <th>{{ t('keys.th.scope') }}</th>
          <th>{{ t('keys.th.createdAt') }}</th>
          <th>{{ t('keys.th.lastUsed') }}</th>
          <th style="width: 80px"></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="k in keys" :key="k.id">
          <td class="mono">{{ k.id }}</td>
          <td>{{ k.name }}</td>
          <td>
            <span class="badge">{{ k.scope }}</span>
            <span v-for="sc in (k.scopes || [])" :key="sc" class="badge" style="margin-left: 4px">{{ sc }}</span>
            <span v-if="k.scope === 'user' && !(k.scopes && k.scopes.length)" class="muted" style="font-size: 11px; margin-left: 4px">{{ t('keys.scopeFull') }}</span>
          </td>
          <td class="muted">{{ fmtTime(k.createdAt) }}</td>
          <td class="muted">{{ k.lastUsedAt ? fmtTime(k.lastUsedAt) : t('keys.neverUsed') }}</td>
          <td>
            <button class="btn sm danger" @click="removeKey(k)">{{ t('common.delete') }}</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">{{ t('keys.noKey') }}</div>
  </div>

  <!-- admin:全部用户凭证 -->
  <div class="card" v-if="isAdmin">
    <div class="card-hd">{{ t('keys.adminTitle') }}</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="adminUser" type="text" :placeholder="t('keys.adminPlaceholder')" @keyup.enter="loadAdminKeys" />
        <button class="btn" :disabled="adminBusy" @click="loadAdminKeys">
          {{ adminBusy ? t('keys.adminQuerying') : t('keys.adminQueryBtn') }}
        </button>
        <span class="hint">{{ t('keys.adminHint') }}</span>
      </div>
    </div>

    <p v-if="adminErr" class="card-bd" style="color: var(--err)">{{ adminErr }}</p>

    <table class="tbl" v-if="adminKeys.length">
      <thead>
        <tr>
          <th>{{ t('keys.th.user') }}</th>
          <th>{{ t('keys.th.id') }}</th>
          <th>{{ t('keys.th.name') }}</th>
          <th>{{ t('keys.th.scope') }}</th>
          <th>{{ t('keys.th.createdAt') }}</th>
          <th>{{ t('keys.th.lastUsed') }}</th>
          <th style="width: 80px"></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="v in adminKeys" :key="v.key.id">
          <td>{{ v.userName }}</td>
          <td class="mono">{{ v.key.id }}</td>
          <td>{{ v.key.name }}</td>
          <td>
            <span class="badge">{{ v.key.scope }}</span>
            <span v-for="sc in (v.key.scopes || [])" :key="sc" class="badge" style="margin-left: 4px">{{ sc }}</span>
            <span v-if="v.key.scope === 'user' && !(v.key.scopes && v.key.scopes.length)" class="muted" style="font-size: 11px; margin-left: 4px">{{ t('keys.scopeFull') }}</span>
          </td>
          <td class="muted">{{ fmtTime(v.key.createdAt) }}</td>
          <td class="muted">{{ v.key.lastUsedAt ? fmtTime(v.key.lastUsedAt) : t('keys.neverUsed') }}</td>
          <td>
            <button class="btn sm danger" @click="removeAnyKey(v)">{{ t('common.remove') }}</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!adminBusy && !adminErr" class="empty">{{ t('keys.noAdminKey') }}</div>
  </div>
</template>
