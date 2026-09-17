<script setup>
import { onMounted, ref } from 'vue'
import { setToken, verifyToken } from '../api.js'

const emit = defineEmits(['success'])
const token = ref('')
const busy = ref(false)
const err = ref('')
const ghEnabled = ref(false)

// OAuth 回调失败时跳回 #/login?error=xxx,映射成中文提示。
const ERR_MAP = {
  bad_request: 'OAuth 请求参数缺失,请重试',
  invalid_state: '登录状态已过期,请重新发起 GitHub 登录',
  exchange_failed: 'GitHub 授权失败(code 交换被拒绝)',
  user_fetch_failed: '获取 GitHub 用户信息失败,请重试',
  name_conflict: 'GitHub 用户名已被占用,请联系管理员处理',
  internal: '服务器内部错误,请稍后重试',
}

onMounted(async () => {
  const m = location.hash.match(/error=([a-z_]+)/)
  if (m) err.value = ERR_MAP[m[1]] || '登录失败: ' + m[1]
  // 仅当 Hub 配置了 GitHub 登录(端点 302/200)时显示按钮;404 = 未启用。
  try {
    const res = await fetch('/api/v1/auth/github/login', { redirect: 'manual' })
    ghEnabled.value = res.status !== 404
  } catch {
    ghEnabled.value = false
  }
})

async function submit() {
  const t = token.value.trim()
  if (!t) {
    err.value = '请输入 token'
    return
  }
  busy.value = true
  err.value = ''
  try {
    await verifyToken(t)
    setToken(t)
    emit('success')
  } catch (e) {
    err.value = e.message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="login-card">
    <h1>Agent Registry</h1>
    <div class="sub">登录管理面板</div>

    <a v-if="ghEnabled" class="btn primary btn-block" href="/api/v1/auth/github/login">
      使用 GitHub 登录
    </a>
    <div v-if="ghEnabled" class="divider">或使用 Token</div>

    <label class="fld">Token(用户 key agt_… ,或 hub 的 admin token)</label>
    <input
      v-model="token"
      type="password"
      style="width: 100%"
      placeholder="agt_…"
      autocomplete="off"
      @keyup.enter="submit"
    />
    <p v-if="err" style="color: var(--err); font-size: 12.5px">{{ err }}</p>
    <button class="btn primary mt16" style="width: 100%" :disabled="busy" @click="submit">
      {{ busy ? '验证中…' : '登录' }}
    </button>
    <p class="muted" style="font-size: 12px; margin-top: 12px">
      使用 admin token 登录可管理用户与签发 runner key。凭证仅保存在本浏览器 localStorage。
    </p>
  </div>
</template>
