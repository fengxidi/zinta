<script setup>
import { computed, onMounted, onUnmounted, provide, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  api,
  acceptShare,
  clearToken,
  detectAdmin,
  fetchMe,
  getToken,
  setToken,
  setUnauthorizedHandler,
} from './api.js'
import { availableLocales, getLocale, setLocale } from './i18n.js'
import Login from './views/Login.vue'
import Overview from './views/Overview.vue'
import Agents from './views/Agents.vue'
import Runners from './views/Runners.vue'
import Audit from './views/Audit.vue'
import Users from './views/Users.vue'
import Keys from './views/Keys.vue'
import Chat from './views/Chat.vue'
import Shared from './views/Shared.vue'

const { t } = useI18n()

const authed = ref(!!getToken())
const isAdmin = ref(false)
const adminChecked = ref(false)
const hubHost = location.host
const userName = ref(localStorage.getItem('agent_registry_user') || '')
const userId = ref(localStorage.getItem('agent_registry_user_id') || '')

/* ---------- hash 路由(VIEWS 必须先于 view 初始化声明,避免 TDZ) ---------- */
const VIEWS = {
  overview: { i18nKey: 'nav.overview', component: Overview, admin: false },
  agents: { i18nKey: 'nav.agents', component: Agents, admin: false },
  runners: { i18nKey: 'nav.runners', component: Runners, admin: true },
  audit: { i18nKey: 'nav.audit', component: Audit, admin: true },
  users: { i18nKey: 'nav.users', component: Users, admin: true },
  keys: { i18nKey: 'nav.keys', component: Keys, admin: false },
  chat: { i18nKey: 'nav.chat', component: Chat, admin: false, hidden: true },
}

function currentView() {
  const raw = location.hash.replace(/^#\/?/, '').split('?')[0]
  return VIEWS[raw] ? raw : 'overview'
}

const view = ref(currentView())
const sharedMode = ref(/^#\/shared(\?|\/|$)/.test(location.hash))

function onHash() {
  view.value = currentView()
  sharedMode.value = /^#\/shared(\?|\/|$)/.test(location.hash)
}
onMounted(() => window.addEventListener('hashchange', onHash))
onUnmounted(() => window.removeEventListener('hashchange', onHash))

const navItems = computed(() =>
  Object.entries(VIEWS)
    .filter(([, v]) => !v.admin || isAdmin.value)
    .filter(([, v]) => !v.hidden)
    .map(([key, v]) => ({ key, ...v })),
)
const current = computed(() => VIEWS[view.value])
const isFullScreen = computed(() => current.value && current.value.hidden)
const currentComponent = computed(() => {
  const v = VIEWS[view.value]
  // 普通用户直接访问 admin 视图时回退概览
  if (v.admin && !isAdmin.value && adminChecked.value) return Overview
  return v.component
})

/* ---------- i18n 语言切换 ---------- */
const currentLang = ref(getLocale())

function switchLang(code) {
  setLocale(code)
  currentLang.value = code
}

/* ---------- toast ---------- */
const toasts = ref([])
let toastSeq = 0

function toast(message, kind = '') {
  const id = ++toastSeq
  toasts.value.push({ id, message, kind })
  setTimeout(() => {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }, kind === 'err' ? 6000 : 3500)
}
provide('toast', toast)
provide('isAdmin', isAdmin)
provide('userName', userName)
provide('userId', userId)

/* ---------- 登录 / 登出 ---------- */
async function afterLogin() {
  authed.value = true
  adminChecked.value = false
  isAdmin.value = await detectAdmin()
  adminChecked.value = true
  await loadUserName()
  if (!VIEWS[view.value] || (VIEWS[view.value].admin && !isAdmin.value)) {
    location.hash = '#/overview'
    view.value = 'overview'
  }
}

async function loadUserName() {
  try {
    const me = await fetchMe()
    userName.value = me.name || ''
    userId.value = me.id || ''
    if (userName.value) localStorage.setItem('agent_registry_user', userName.value)
    if (userId.value) localStorage.setItem('agent_registry_user_id', userId.value)
  } catch {
    // best effort
  }
}

function logout() {
  clearToken()
  localStorage.removeItem('agent_registry_user')
  localStorage.removeItem('agent_registry_user_id')
  userName.value = ''
  userId.value = ''
  authed.value = false
  isAdmin.value = false
  adminChecked.value = false
  location.hash = ''
  view.value = 'overview'
}

// GitHub OAuth 回调:#/oauth?code=xxx → 用一次性 code 换正式凭证。
// 返回是否处理了回调(处理过则跳过常规的登录态探测)。
async function handleOAuthCallback() {
  const m = location.hash.match(/^#\/oauth\?code=([a-zA-Z0-9]+)/)
  if (!m) return false
  try {
    const res = await api('/api/v1/auth/exchange', { method: 'POST', body: { code: m[1] } })
    setToken(res.token)
    userName.value = (res.user && res.user.name) || ''
    if (userName.value) localStorage.setItem('agent_registry_user', userName.value)
    location.hash = '#/overview' // 清掉 URL 里的一次性 code
    view.value = 'overview'
    authed.value = true
    adminChecked.value = false
    isAdmin.value = await detectAdmin()
    adminChecked.value = true
  } catch (e) {
    location.hash = '#/login?error=exchange_failed'
    authed.value = false
  }
  return true
}

setUnauthorizedHandler(() => {
  if (authed.value) {
    authed.value = false
    toast(t('nav.expired'), 'err')
  }
})

onMounted(async () => {
  if (await handleOAuthCallback()) return
  if (authed.value) {
    isAdmin.value = await detectAdmin()
    adminChecked.value = true
    await loadUserName()
    await handleShareAccept()
  }
})

// 处理 ?share={token} 参数：自动接受分享邀请
async function handleShareAccept() {
  const params = new URLSearchParams(location.search)
  const token = params.get('share')
  if (!token) return
  try {
    const res = await acceptShare(token)
    toast(t('agents.shareAccepted', { name: res.agentName }), 'ok')
  } catch (e) {
    toast(e.message || t('agents.shareAcceptFailed'), 'err')
  }
  // 清除 URL 中的 share 参数并跳转至 agents 页面
  location.search = ''
  location.hash = '#/agents'
  view.value = 'agents'
}
</script>

<template>
  <!-- 公开只读分享页(无需登录) -->
  <div v-if="sharedMode" class="shell-full">
    <main class="content-full">
      <Shared />
    </main>
    <div class="toasts">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">{{ t.message }}</div>
    </div>
  </div>
  <!-- 未登录:登录页 -->
  <div v-else-if="!authed" class="login-wrap">
    <Login @success="afterLogin" />
    <div class="toasts">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">{{ t.message }}</div>
    </div>
  </div>

  <!-- 已登录:主布局 -->
  <div v-else-if="isFullScreen" class="shell-full">
    <main class="content-full">
      <component :is="currentComponent" />
    </main>
    <div class="toasts">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">{{ t.message }}</div>
    </div>
  </div>
  <div v-else class="shell">
    <aside class="sidebar">
      <div class="brand">{{ t('nav.title') }}<small>{{ t('nav.subtitle') }}</small></div>
      <nav class="nav">
        <a
          v-for="item in navItems"
          :key="item.key"
          :href="'#/' + item.key"
          :class="{ active: view === item.key }"
        >
          {{ t(item.i18nKey) }}
          <span v-if="item.admin" class="admin-tag">admin</span>
        </a>
      </nav>
      <button class="btn" @click="logout">{{ t('nav.logout') }}</button>
    </aside>

    <div class="main">
      <header class="topbar">
        <strong>{{ t(current.i18nKey) }}</strong>
        <span v-if="isAdmin" class="badge admin">admin token</span>
        <span class="grow"></span>
        <select class="lang-select" :value="currentLang" @change="switchLang($event.target.value)">
          <option v-for="l in availableLocales" :key="l.code" :value="l.code">{{ l.label }}</option>
        </select>
        <span class="who">{{ userName ? userName + ' · ' + hubHost : hubHost }}</span>
      </header>
      <main class="content">
        <component :is="currentComponent" />
      </main>
    </div>

    <div class="toasts">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="t.kind">{{ t.message }}</div>
    </div>
  </div>
</template>
