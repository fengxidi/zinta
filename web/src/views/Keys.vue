<script setup>
import { inject, onMounted, ref } from 'vue'
import { api } from '../api.js'
import { copyText, fmtTime } from '../utils.js'

const toast = inject('toast')
const isAdmin = inject('isAdmin')

const keys = ref([])
const loading = ref(false)
const err = ref('')
const newName = ref('')
const creating = ref(false)
const createdToken = ref('')

// admin:全量用户凭证总览(仅元数据,token 永不返回;design: user-sharing-design.md §2.4)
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
  const name = newName.value.trim()
  if (!name) {
    toast('请输入 key 名称(用途备注)', 'err')
    return
  }
  creating.value = true
  try {
    const res = await api('/api/v1/api-keys', { method: 'POST', body: { name } })
    createdToken.value = res.token
    newName.value = ''
    toast('API key 创建成功', 'ok')
    load()
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    creating.value = false
  }
}

async function removeKey(k) {
  if (!window.confirm(`删除 key "${k.name}"(${k.id})?使用该 key 的客户端将立即失效。`)) return
  try {
    await api('/api/v1/api-keys/' + k.id, { method: 'DELETE' })
    toast('已删除 ' + k.id, 'ok')
    load()
  } catch (e) {
    toast(e.message, 'err')
  }
}

async function copy(text) {
  const ok = await copyText(text)
  toast(ok ? '已复制到剪贴板' : '复制失败,请手动选择复制', ok ? 'ok' : 'err')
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
  if (!window.confirm(`吊销 ${v.userName} 的 key "${v.key.name}"(${v.key.id})?使用该 key 的客户端立即失效。`)) return
  try {
    await api('/api/v1/admin/api-keys/' + v.key.id, { method: 'DELETE' })
    toast('已吊销 ' + v.key.id, 'ok')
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
    <div class="card-hd">我的 API Keys</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="newName" type="text" placeholder="key 名称,如 laptop / ci" @keyup.enter="createKey" />
        <button class="btn primary" :disabled="creating" @click="createKey">
          {{ creating ? '创建中…' : '创建 key' }}
        </button>
      </div>

      <div v-if="createdToken" class="tokenbox">
        <strong>新 token 已生成</strong>
        <div class="tok">{{ createdToken }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(createdToken)">复制 token</button>
          <span class="hint">仅显示这一次;用于 agentctl login、MCP 或浏览器登录。</span>
        </div>
      </div>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="keys.length">
      <thead>
        <tr>
          <th>ID</th>
          <th>名称</th>
          <th>Scope</th>
          <th>创建时间</th>
          <th>最近使用</th>
          <th style="width: 80px"></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="k in keys" :key="k.id">
          <td class="mono">{{ k.id }}</td>
          <td>{{ k.name }}</td>
          <td><span class="badge">{{ k.scope }}</span></td>
          <td class="muted">{{ fmtTime(k.createdAt) }}</td>
          <td class="muted">{{ k.lastUsedAt ? fmtTime(k.lastUsedAt) : '从未使用' }}</td>
          <td>
            <button class="btn sm danger" @click="removeKey(k)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">还没有 API key,创建一个用于 CLI/MCP 访问</div>
  </div>

  <!-- admin:全部用户凭证(元数据;token 仅创建时展示一次,此处无法也不应获取) -->
  <div class="card" v-if="isAdmin">
    <div class="card-hd">全部用户凭证(admin)</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="adminUser" type="text" placeholder="按用户名过滤(留空 = 全部)" @keyup.enter="loadAdminKeys" />
        <button class="btn" :disabled="adminBusy" @click="loadAdminKeys">
          {{ adminBusy ? '加载中…' : '查询' }}
        </button>
        <span class="hint">列表仅含 key 元数据(所属用户/名称/scope/时间);token 明文仅在创建时显示一次。</span>
      </div>
    </div>

    <p v-if="adminErr" class="card-bd" style="color: var(--err)">{{ adminErr }}</p>

    <table class="tbl" v-if="adminKeys.length">
      <thead>
        <tr>
          <th>用户</th>
          <th>ID</th>
          <th>名称</th>
          <th>Scope</th>
          <th>创建时间</th>
          <th>最近使用</th>
          <th style="width: 80px"></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="v in adminKeys" :key="v.key.id">
          <td>{{ v.userName }}</td>
          <td class="mono">{{ v.key.id }}</td>
          <td>{{ v.key.name }}</td>
          <td><span class="badge">{{ v.key.scope }}</span></td>
          <td class="muted">{{ fmtTime(v.key.createdAt) }}</td>
          <td class="muted">{{ v.key.lastUsedAt ? fmtTime(v.key.lastUsedAt) : '从未使用' }}</td>
          <td>
            <button class="btn sm danger" @click="removeAnyKey(v)">吊销</button>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!adminBusy && !adminErr" class="empty">没有匹配的凭证</div>
  </div>
</template>
