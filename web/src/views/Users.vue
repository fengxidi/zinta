<script setup>
import { inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../api.js'
import { copyText, fmtTime } from '../utils.js'

const { t } = useI18n()
const toast = inject('toast')

// 创建用户
const userName = ref('')
const creating = ref(false)
const created = ref(null) // {user, token}

// 签发 runner key
const keyUser = ref('')
const issuing = ref(false)
const issuedKey = ref(null) // {token}

// 用户列表
const users = ref([])
const loading = ref(false)
const err = ref('')

async function loadUsers() {
  loading.value = true
  err.value = ''
  try {
    const page = await api('/api/v1/admin/users?limit=100')
    users.value = page.items || []
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

async function createUser() {
  const name = userName.value.trim()
  if (!name) {
    toast(t('users.inputRequired'), 'err')
    return
  }
  creating.value = true
  try {
    const res = await api('/api/v1/admin/users', { method: 'POST', body: { name } })
    created.value = res
    userName.value = ''
    toast(t('users.created', { name: res.user.name }), 'ok')
    loadUsers()
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    creating.value = false
  }
}

async function issueRunnerKey() {
  const user = keyUser.value.trim()
  if (!user) {
    toast(t('users.inputRequired'), 'err')
    return
  }
  issuing.value = true
  try {
    const res = await api('/api/v1/admin/runner-keys', { method: 'POST', body: { user } })
    issuedKey.value = res
    toast(t('users.issued', { user }), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    issuing.value = false
  }
}

async function toggleDisabled(v) {
  const disable = !v.user.isDisabled
  if (disable && !window.confirm(t('users.confirmDisable', { name: v.user.name }))) return
  try {
    await api(`/api/v1/admin/users/${v.user.id}`, { method: 'PATCH', body: { disabled: disable } })
    toast(disable ? t('users.disabled', { name: v.user.name }) : t('users.enabled', { name: v.user.name }), 'ok')
    loadUsers()
  } catch (e) {
    toast(e.message, 'err')
  }
}

async function removeUser(v) {
  const cascade =
    v.agentCount > 0
      ? t('users.confirmDeleteCascade', { count: v.agentCount })
      : t('users.confirmDeleteSimple')
  if (!window.confirm(t('users.confirmDelete', { name: v.user.name, cascade }))) return
  try {
    await api(`/api/v1/admin/users/${v.user.id}?force=1`, { method: 'DELETE' })
    toast(t('users.deleted', { name: v.user.name }), 'ok')
    loadUsers()
  } catch (e) {
    toast(e.message, 'err')
  }
}

function identityLabel(v) {
  const u = v.user
  if (u.githubLogin) return 'github:' + u.githubLogin
  if (u.oidcSubject) return 'oidc'
  return 'token'
}

async function copy(text) {
  const ok = await copyText(text)
  toast(ok ? t('common.copied') : t('common.copyFailed'), ok ? 'ok' : 'err')
}

onMounted(loadUsers)
</script>

<template>
  <div class="card">
    <div class="card-hd">{{ t('users.title') }}</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="userName" type="text" :placeholder="t('users.createPlaceholder')" @keyup.enter="createUser" />
        <button class="btn primary" :disabled="creating" @click="createUser">
          {{ creating ? t('users.creating') : t('users.createBtn') }}
        </button>
        <span class="grow" style="flex: 1"></span>
        <input v-model="keyUser" type="text" :placeholder="t('users.runnerKeyPlaceholder')" @keyup.enter="issueRunnerKey" />
        <button class="btn" :disabled="issuing" @click="issueRunnerKey">
          {{ issuing ? t('users.issuing') : t('users.issueBtn') }}
        </button>
      </div>

      <div v-if="created" class="tokenbox">
        <strong>{{ t('users.createdTitle', { name: created.user.name, id: created.user.id }) }}</strong>
        <div class="tok">{{ created.token }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(created.token)">{{ t('users.copyToken') }}</button>
          <span class="hint">{{ t('users.tokenHint') }}</span>
        </div>
      </div>
      <div v-if="issuedKey" class="tokenbox">
        <strong>{{ t('users.issuedTitle') }}</strong>
        <div class="tok">{{ issuedKey.token }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(issuedKey.token)">{{ t('common.copy') }}</button>
          <span class="hint">{{ t('users.issuedHint') }}</span>
        </div>
      </div>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="users.length">
      <thead>
        <tr>
          <th>{{ t('users.th.user') }}</th>
          <th>{{ t('users.th.source') }}</th>
          <th>{{ t('users.th.agents') }}</th>
          <th>{{ t('users.th.keys') }}</th>
          <th>{{ t('users.th.createdAt') }}</th>
          <th>{{ t('users.th.status') }}</th>
          <th style="width: 150px">{{ t('users.th.actions') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="v in users" :key="v.user.id">
          <td>
            {{ v.user.name }}
            <span class="muted mono" style="font-size: 11px">{{ v.user.id }}</span>
          </td>
          <td><span class="badge">{{ identityLabel(v) }}</span></td>
          <td>{{ v.agentCount }}</td>
          <td>{{ v.keyCount }}</td>
          <td class="muted">{{ fmtTime(v.user.createdAt) }}</td>
          <td>
            <span class="dot" :class="v.user.isDisabled ? 'err' : 'ok'"></span>
            {{ v.user.isDisabled ? 'disabled' : 'active' }}
          </td>
          <td>
            <button class="btn sm" @click="toggleDisabled(v)">{{ v.user.isDisabled ? t('users.enable') : t('users.disable') }}</button>
            <button class="btn sm danger" style="margin-left: 6px" @click="removeUser(v)">{{ t('common.delete') }}</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">{{ t('users.noUser') }}</div>
  </div>
</template>
