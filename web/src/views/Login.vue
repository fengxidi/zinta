<script setup>
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { setToken, verifyToken } from '../api.js'

const { t } = useI18n()
const emit = defineEmits(['success'])
const token = ref('')
const busy = ref(false)
const err = ref('')
const providers = ref({}) // { github: {enabled}, oidc: {enabled, name} }

const hasSSO = computed(() => !!(providers.value.github || providers.value.oidc))

onMounted(async () => {
  const m = location.hash.match(/error=([a-z_]+)/)
  if (m) err.value = t('login.err.' + m[1]) || t('login.loginFailed', { reason: m[1] })
  try {
    const res = await fetch('/api/v1/auth/providers')
    if (res.ok) providers.value = await res.json()
  } catch {
    providers.value = {}
  }
})

async function submit() {
  const tk = token.value.trim()
  if (!tk) {
    err.value = t('login.inputRequired')
    return
  }
  busy.value = true
  err.value = ''
  try {
    await verifyToken(tk)
    setToken(tk)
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
    <div class="sub">{{ t('login.subtitle') }}</div>

    <a v-if="providers.oidc" class="btn primary btn-block" href="/api/v1/auth/oidc/login">
      {{ t('login.useSSO', { name: providers.oidc.name || 'SSO' }) }}
    </a>
    <a
      v-if="providers.github"
      class="btn btn-block"
      :style="providers.oidc ? 'margin-top: 8px' : ''"
      href="/api/v1/auth/github/login"
    >
      {{ t('login.useGitHub') }}
    </a>
    <div v-if="hasSSO" class="divider">{{ t('login.orToken') }}</div>

    <label class="fld">{{ t('login.tokenLabel') }}</label>
    <input
      v-model="token"
      type="password"
      style="width: 100%"
      :placeholder="t('login.tokenPlaceholder')"
      autocomplete="off"
      @keyup.enter="submit"
    />
    <p v-if="err" style="color: var(--err); font-size: 12.5px">{{ err }}</p>
    <button class="btn primary mt16" style="width: 100%" :disabled="busy" @click="submit">
      {{ busy ? t('login.verifying') : t('login.loginBtn') }}
    </button>
    <p class="muted" style="font-size: 12px; margin-top: 12px">
      {{ t('login.adminHint') }}
    </p>
  </div>
</template>
