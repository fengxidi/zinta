<script setup>
import { computed, onMounted, onUnmounted, provide, ref } from 'vue'
import {
  api,
  clearToken,
  detectAdmin,
  getToken,
  setToken,
  setUnauthorizedHandler,
} from './api.js'
import Login from './views/Login.vue'
import Overview from './views/Overview.vue'
import Agents from './views/Agents.vue'
import Runners from './views/Runners.vue'
import Audit from './views/Audit.vue'
import Users from './views/Users.vue'
import Keys from './views/Keys.vue'
import Chat from './views/Chat.vue'

const authed = ref(!!getToken())
const isAdmin = ref(false)
const adminChecked = ref(false)
const hubHost = location.host
const userName = ref(localStorage.getItem('agent_registry_user') || '')

/* ---------- hash 路由(VIEWS 必须先于 view 初始化声明,避免 TDZ) ---------- */
const VIEWS = {
  overview: { title: '概览', component: Overview, admin: false },
  agents: { title: 'Agents', component: Agents, admin: false },
  runners: { title: 'Runners', component: Runners, admin: true },
  audit: { title: '审计', component: Audit, admin: true },
  users: { title: '用户', component: Users, admin: true },
  keys: { title: '凭证', component: Keys, admin: false },
  chat: { title: '对话', component: Chat, admin: false, hidden: true },
}

function currentView() {
  const raw = location.hash.replace(/^#\/?/, '').split('?')[0]
  return VIEWS[raw] ? raw : 'overview'
}

const view = ref(currentView())

function onHash() {
  view.value = currentView()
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

/* ---------- 登录 / 登出 ---------- */
async function afterLogin() {
  authed.value = true
  adminChecked.value = false
  isAdmin.value = await detectAdmin()
  adminChecked.value = true
  if (!VIEWS[view.value] || (VIEWS[view.value].admin && !isAdmin.value)) {
    location.hash = '#/overview'
    view.value = 'overview'
  }
}

function logout() {
  clearToken()
  localStorage.removeItem('agent_registry_user')
  userName.value = ''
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
    toast('登录已失效,请重新登录', 'err')
  }
})

onMounted(async () => {
  if (await handleOAuthCallback()) return
  if (authed.value) {
    isAdmin.value = await detectAdmin()
    adminChecked.value = true
  }
})
</script>

<template>
  <!-- 未登录:登录页 -->
  <div v-if="!authed" class="login-wrap">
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
      <div class="brand">Agent Registry<small>管理面板</small></div>
      <nav class="nav">
        <a
          v-for="item in navItems"
          :key="item.key"
          :href="'#/' + item.key"
          :class="{ active: view === item.key }"
        >
          {{ item.title }}
          <span v-if="item.admin" class="admin-tag">admin</span>
        </a>
      </nav>
      <button class="btn" @click="logout">退出登录</button>
    </aside>

    <div class="main">
      <header class="topbar">
        <strong>{{ current.title }}</strong>
        <span v-if="isAdmin" class="badge admin">admin token</span>
        <span class="grow"></span>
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
