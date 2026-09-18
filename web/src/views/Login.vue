<script setup>
import { computed, onMounted, ref } from 'vue'
import { setToken, verifyToken } from '../api.js'

const emit = defineEmits(['success'])
const token = ref('')
const busy = ref(false)
const err = ref('')
const providers = ref({}) // { github: {enabled}, oidc: {enabled, name} }

// OAuth/OIDC 回调失败时跳回 #/login?error=xxx,映射成中文提示。
const ERR_MAP = {
  bad_request: 'OAuth 请求参数缺失,请重试',
  invalid_state: '登录状态已过期,请重新发起登录',
  exchange_failed: '授权失败(code 交换被拒绝)',
  id_token_invalid: '身份令牌校验失败,请重试或联系管理员',
  discovery_failed: '无法连接身份服务(SSO),请稍后重试',
  provider_unavailable: '身份服务不可用,请稍后重试',
  user_fetch_failed: '获取用户信息失败,请重试',
  name_conflict: '用户名已被占用,请联系管理员处理',
  internal: '服务器内部错误,请稍后重试',
}

const hasSSO = computed(() => !!(providers.value.github || providers.value.oidc))

onMounted(async () => {
  const m = location.hash.match(/error=([a-z_]+)/)
  if (m) err.value = ERR_MAP[m[1]] || '登录失败: ' + m[1]
  try {
    const res = await fetch('/api/v1/auth/providers')
    if (res.ok) providers.value = await res.json()
  } catch {
    providers.value = {}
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

    <a v-if="providers.oidc" class="btn primary btn-block" href="/api/v1/auth/oidc/login">
      使用 {{ providers.oidc.name || 'SSO' }} 登录
    </a>
    <a
      v-if="providers.github"
      class="btn btn-block"
      :style="providers.oidc ? 'margin-top: 8px' : ''"
      href="/api/v1/auth/github/login"
    >
      使用 GitHub 登录
    </a>
    <div v-if="hasSSO" class="divider">或使用 Token</div>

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
