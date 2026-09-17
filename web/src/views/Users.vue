<script setup>
import { inject, ref } from 'vue'
import { api } from '../api.js'
import { copyText } from '../utils.js'

const toast = inject('toast')

// 创建用户
const userName = ref('')
const creating = ref(false)
const created = ref(null) // {user, token}

// 签发 runner key
const keyUser = ref('')
const issuing = ref(false)
const issuedKey = ref(null) // {token}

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

async function copy(text) {
  const ok = await copyText(text)
  toast(ok ? '已复制到剪贴板' : '复制失败,请手动选择复制', ok ? 'ok' : 'err')
}
</script>

<template>
  <div class="card">
    <div class="card-hd">创建用户</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="userName" type="text" placeholder="用户名,如 alice" @keyup.enter="createUser" />
        <button class="btn primary" :disabled="creating" @click="createUser">
          {{ creating ? '创建中…' : '创建并生成 token' }}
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
    </div>
  </div>

  <div class="card">
    <div class="card-hd">签发 Runner Key</div>
    <div class="card-bd">
      <div class="row">
        <input v-model="keyUser" type="text" placeholder="用户名(已存在),如 alice" @keyup.enter="issueRunnerKey" />
        <button class="btn primary" :disabled="issuing" @click="issueRunnerKey">
          {{ issuing ? '签发中…' : '签发 runner key' }}
        </button>
      </div>

      <div v-if="issuedKey" class="tokenbox">
        <strong>Runner key 已签发</strong>
        <div class="tok">{{ issuedKey.token }}</div>
        <div class="row">
          <button class="btn sm" @click="copy(issuedKey.token)">复制</button>
          <span class="hint">
            存入 agent 宿主机的 ~/.agent-runner/key(0600),然后在该机运行 agentctl runner。
          </span>
        </div>
      </div>
    </div>
  </div>
</template>
