<script setup>
import { inject, onMounted, ref } from 'vue'
import { api } from '../api.js'
import { copyText, fmtTime } from '../utils.js'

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
    toast('请输入用户名', 'err')
    return
  }
  creating.value = true
  try {
    const res = await api('/api/v1/admin/users', { method: 'POST', body: { name } })
    created.value = res
    userName.value = ''
    toast(`用户 ${res.user.name} 创建成功`, 'ok')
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
    toast('请输入用户名', 'err')
    return
  }
  issuing.value = true
  try {
    const res = await api('/api/v1/admin/runner-keys', { method: 'POST', body: { user } })
    issuedKey.value = res
    toast(`已为 ${user} 签发 runner key`, 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    issuing.value = false
  }
}

async function toggleDisabled(v) {
  const disable = !v.user.isDisabled
  if (disable && !window.confirm(`禁用用户 "${v.user.name}"?其所有 token 将立即失效(数据保留)。`)) return
  try {
    await api(`/api/v1/admin/users/${v.user.id}`, { method: 'PATCH', body: { disabled: disable } })
    toast(disable ? `已禁用 ${v.user.name}` : `已启用 ${v.user.name}`, 'ok')
    loadUsers()
  } catch (e) {
    toast(e.message, 'err')
  }
}

async function removeUser(v) {
  const cascade =
    v.agentCount > 0 ? `其名下 ${v.agentCount} 个 agent 与其全部会话、凭证将被级联删除!` : '其全部凭证将被删除。'
  if (!window.confirm(`删除用户 "${v.user.name}"?${cascade}`)) return
  try {
    await api(`/api/v1/admin/users/${v.user.id}?force=1`, { method: 'DELETE' })
    toast(`已删除 ${v.user.name}`, 'ok')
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
  toast(ok ? '已复制到剪贴板' : '复制失败,请手动选择复制', ok ? 'ok' : 'err')
}

onMounted(loadUsers)
</script>

<template>
  <div class="card">
    <div class="card-hd">用户</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="userName" type="text" placeholder="新用户名,如 alice" @keyup.enter="createUser" />
        <button class="btn primary" :disabled="creating" @click="createUser">
          {{ creating ? '创建中…' : '创建并生成 token' }}
        </button>
        <span class="grow" style="flex: 1"></span>
        <input v-model="keyUser" type="text" placeholder="为用户签发 runner key(输入用户名)" @keyup.enter="issueRunnerKey" />
        <button class="btn" :disabled="issuing" @click="issueRunnerKey">
          {{ issuing ? '签发中…' : '签发 runner key' }}
        </button>
      </div>

      <div v-if="created" class="tokenbox">
        <strong>用户 {{ created.user.name }} 已创建({{ created.user.id }})</strong>
        <div class="tok">{{ created.token }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(created.token)">复制 token</button>
          <span class="hint">token 仅显示这一次,请立即交付用户(用于 agentctl login / MCP)。</span>
        </div>
      </div>
      <div v-if="issuedKey" class="tokenbox">
        <strong>Runner key 已签发</strong>
        <div class="tok">{{ issuedKey.token }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(issuedKey.token)">复制</button>
          <span class="hint">存入 agent 宿主机的 ~/.agent-runner/key(0600),然后在该机运行 agentctl runner。</span>
        </div>
      </div>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="users.length">
      <thead>
        <tr>
          <th>用户</th>
          <th>身份来源</th>
          <th>Agents</th>
          <th>Keys</th>
          <th>创建时间</th>
          <th>状态</th>
          <th style="width: 150px">操作</th>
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
            <button class="btn sm" @click="toggleDisabled(v)">{{ v.user.isDisabled ? '启用' : '禁用' }}</button>
            <button class="btn sm danger" style="margin-left: 6px" @click="removeUser(v)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">暂无用户</div>
  </div>
</template>
