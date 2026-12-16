<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, generateShareLink, deleteShareLink } from '../api.js'
import { fmtSince, fmtTime, statusClass, truncate, copyText } from '../utils.js'

const { t } = useI18n()
const toast = inject('toast')
const currentUser = inject('userName')
const currentUserId = inject('userId')

const agents = ref([])
const loading = ref(false)
const err = ref('')
const cursorStack = ref([''])
const nextCursor = ref('')
const fStatus = ref('')
const fType = ref('')

const types = computed(() => [...new Set(agents.value.map((a) => a.type))].sort())

const filtered = computed(() =>
  agents.value.filter(
    (a) => (!fStatus.value || a.status === fStatus.value) && (!fType.value || a.type === fType.value),
  ),
)

async function load(cursor = '') {
  loading.value = true
  err.value = ''
  try {
    const q = new URLSearchParams({ limit: '50' })
    if (cursor) q.set('cursor', cursor)
    const page = await api('/api/v1/agents?' + q.toString())
    agents.value = page.items || []
    nextCursor.value = page.nextCursor || ''
  } catch (e) {
    err.value = e.message
  } finally {
    loading.value = false
  }
}

function nextPage() {
  if (!nextCursor.value) return
  cursorStack.value.push(nextCursor.value)
  load(nextCursor.value)
}

function prevPage() {
  if (cursorStack.value.length <= 1) return
  cursorStack.value.pop()
  load(cursorStack.value[cursorStack.value.length - 1] || '')
}

function refresh() {
  cursorStack.value = ['']
  load('')
}

async function checkAgent(a) {
  try {
    const res = await api(`/api/v1/agents/${a.id}/check`, { method: 'POST' })
    toast(t('agents.checkResult', { name: a.name, result: res.ok ? t('agents.checkOk') : t('agents.checkFail'), detail: res.detail || '' }), res.ok ? 'ok' : 'err')
    refresh()
  } catch (e) {
    toast(friendly(e), 'err')
  }
}

async function removeAgent(a) {
  if (!window.confirm(t('agents.confirmDelete', { name: a.name }))) return
  try {
    await api(`/api/v1/agents/${a.id}?force=1`, { method: 'DELETE' })
    toast(t('agents.deleted', { name: a.name }), 'ok')
    refresh()
  } catch (e) {
    toast(friendly(e), 'err')
  }
}

// ---- 分享 ----

const shareTarget = ref(null)
const shareList = ref([])
const shareInput = ref('')
const shareBusy = ref(false)
const shareLinkToken = ref('')
const shareLinkBusy = ref(false)

async function openShare(a) {
  shareTarget.value = a
  shareInput.value = ''
  shareList.value = []
  shareLinkToken.value = a.shareToken || ''
  try {
    const res = await api(`/api/v1/agents/${a.id}/shares`)
    shareList.value = res.shares || []
  } catch (e) {
    toast(e.code === 'forbidden' ? t('agents.shareOnlyOwner') : e.message, 'err')
    shareTarget.value = null
  }
}

async function genShareLink() {
  if (!shareTarget.value) return
  shareLinkBusy.value = true
  try {
    const token = await generateShareLink(shareTarget.value.id)
    shareLinkToken.value = token
    shareTarget.value.shareToken = token
    toast(t('agents.shareLinkGenerated'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    shareLinkBusy.value = false
  }
}

async function removeShareLink() {
  if (!shareTarget.value) return
  shareLinkBusy.value = true
  try {
    await deleteShareLink(shareTarget.value.id)
    shareLinkToken.value = ''
    shareTarget.value.shareToken = ''
    toast(t('agents.shareLinkRemoved'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    shareLinkBusy.value = false
  }
}

function shareLinkUrl() {
  return `${location.origin}/ui/?share=${shareLinkToken.value}`
}

async function copyShareLink() {
  const ok = await copyText(shareLinkUrl())
  toast(ok ? t('common.copied') : t('common.copyFailed'), ok ? 'ok' : 'err')
}

async function addShare() {
  const name = shareInput.value.trim()
  if (!name || !shareTarget.value) return
  shareBusy.value = true
  try {
    const res = await api(`/api/v1/agents/${shareTarget.value.id}/shares/${encodeURIComponent(name)}`, {
      method: 'PUT',
    })
    shareList.value = res.shares || []
    shareInput.value = ''
    toast(t('agents.shared', { name }), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    shareBusy.value = false
  }
}

async function revokeShare(sh) {
  if (!shareTarget.value) return
  try {
    const res = await api(
      `/api/v1/agents/${shareTarget.value.id}/shares/${encodeURIComponent(sh.userName || sh.userId)}`,
      { method: 'DELETE' },
    )
    shareList.value = res.shares || []
    toast(t('agents.shareRemoved', { name: sh.userName || sh.userId }), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  }
}

function friendly(e) {
  if (e.code === 'forbidden') return t('agents.errForbidden')
  if (e.code === 'agent_offline') return t('agents.errOffline')
  return e.message
}

function goChat(agentId) {
  location.hash = '#/chat?agent=' + agentId
}

// ---- 编辑 native config ----

const editCfgTarget = ref(null)
const editCfgEntries = ref([])
const editCfgBusy = ref(false)

const MODEL_PRESETS = ['opus', 'sonnet', 'haiku', 'gpt-4o', 'gpt-4o-mini', 'claude-3-5-sonnet-20241022']

function openEditCfg(a) {
  editCfgTarget.value = a
  const native = a.conn?.native || {}
  editCfgEntries.value = Object.entries(native).map(([key, val]) => ({
    key,
    value: Array.isArray(val) ? JSON.stringify(val) : String(val ?? ''),
  }))
}

function addCfgEntry() {
  editCfgEntries.value.push({ key: '', value: '' })
}

function removeCfgEntry(idx) {
  editCfgEntries.value.splice(idx, 1)
}

function buildNative() {
  const native = {}
  for (const e of editCfgEntries.value) {
    const k = e.key.trim()
    if (!k) continue
    // 尝试解析为 JSON（数组等复合类型），否则保留原始字符串
    let v = e.value
    try {
      const parsed = JSON.parse(v)
      if (Array.isArray(parsed) || typeof parsed === 'object') {
        v = parsed
      }
    } catch {
      // keep as string
    }
    native[k] = v
  }
  return native
}

async function saveCfg() {
  if (!editCfgTarget.value) return
  editCfgBusy.value = true
  try {
    const native = buildNative()
    const updated = await api(`/api/v1/agents/${editCfgTarget.value.id}`, {
      method: 'PATCH',
      body: { conn: { native } },
    })
    const idx = agents.value.findIndex((x) => x.id === updated.id)
    if (idx >= 0) agents.value[idx] = updated
    editCfgTarget.value = null
    toast(t('agents.cfgSaved'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    editCfgBusy.value = false
  }
}

function applyModelPreset(model) {
  const entry = editCfgEntries.value.find((e) => e.key === 'model')
  if (entry) {
    entry.value = model
  } else {
    editCfgEntries.value.push({ key: 'model', value: model })
  }
}

// ---- Agent 执行策略 ----

const policyTarget = ref(null)
const policyTurns = ref(0)
const policyDuration = ref(0)
const policyBusy = ref(false)

function openPolicy(a) {
  policyTarget.value = a
  policyTurns.value = a.policy?.maxTurnsPerSession || 0
  policyDuration.value = a.policy?.maxDurationSeconds || 0
}

function fmtDuration(sec) {
  if (sec % 3600 === 0) return sec / 3600 + 'h'
  if (sec % 60 === 0) return sec / 60 + 'm'
  return sec + 's'
}

function policySummary(a) {
  const p = a.policy || {}
  const parts = []
  if (p.maxTurnsPerSession) parts.push(t('agents.policyTurns', { n: p.maxTurnsPerSession }))
  if (p.maxDurationSeconds) parts.push(t('agents.policyDuration', { v: fmtDuration(p.maxDurationSeconds) }))
  return parts.join(' ')
}

async function savePolicy() {
  if (!policyTarget.value) return
  const turns = Number(policyTurns.value)
  const duration = Number(policyDuration.value)
  if (!Number.isInteger(turns) || turns < 0 || turns > 100000 ||
      !Number.isInteger(duration) || duration < 0 || duration > 86400) {
    toast(t('agents.policyInvalid'), 'err')
    return
  }
  policyBusy.value = true
  try {
    const updated = await api(`/api/v1/agents/${policyTarget.value.id}`, {
      method: 'PATCH',
      body: { policy: { maxTurnsPerSession: turns, maxDurationSeconds: duration } },
    })
    const idx = agents.value.findIndex((x) => x.id === updated.id)
    if (idx >= 0) agents.value[idx] = updated
    policyTarget.value = null
    toast(t('agents.policySaved'), 'ok')
  } catch (e) {
    toast(e.message, 'err')
  } finally {
    policyBusy.value = false
  }
}

function cfgSummary(a) {
  const native = a.conn?.native
  if (!native) return '-'
  const keys = Object.keys(native)
  if (!keys.length) return '-'
  const parts = []
  if (native.model) parts.push(`model=${native.model}`)
  for (const k of keys) {
    if (k === 'model') continue
    const v = native[k]
    const s = Array.isArray(v) ? `[${v.length}]` : String(v ?? '')
    parts.push(`${k}=${s.length > 12 ? s.slice(0, 12) + '…' : s}`)
  }
  return parts.join(' ')
}

function isOwner(a) {
  return a.ownerId === currentUserId.value
}

function hasEditableCfg(a) {
  return !!a.conn?.native || !!a.conn?.endpoint
}

onMounted(() => load(''))
</script>

<template>
  <div class="card">
    <div class="card-hd">
      <span>{{ t('agents.title') }}</span>
      <span class="grow"></span>
      <select v-model="fStatus">
        <option value="">{{ t('agents.allStatus') }}</option>
        <option value="online">online</option>
        <option value="offline">offline</option>
        <option value="disabled">disabled</option>
      </select>
      <select v-model="fType">
        <option value="">{{ t('agents.allTypes') }}</option>
        <option v-for="tp in types" :key="tp" :value="tp">{{ tp }}</option>
      </select>
      <button class="btn sm" :disabled="loading" @click="refresh">{{ t('common.refresh') }}</button>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="filtered.length">
      <thead>
        <tr>
          <th>{{ t('agents.th.agent') }}</th>
          <th>{{ t('agents.th.type') }}</th>
          <th>{{ t('agents.th.config') }}</th>
          <th>{{ t('agents.th.status') }}</th>
          <th>{{ t('agents.th.visibility') }}</th>
          <th>{{ t('agents.th.lastCheck') }}</th>
          <th>{{ t('agents.th.desc') }}</th>
          <th style="width: 280px">{{ t('agents.th.actions') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="a in filtered" :key="a.id">
          <td>
            <span class="mono">{{ a.owner }}/{{ a.name }}</span>
          </td>
          <td><span class="badge">{{ a.type }}</span></td>
          <td class="mono" style="font-size: 12px; max-width: 180px; overflow: hidden; text-overflow: ellipsis">
            <div :title="cfgSummary(a)">{{ cfgSummary(a) }}</div>
            <div v-if="policySummary(a)" class="muted" style="font-size: 11px; font-family: inherit">{{ policySummary(a) }}</div>
          </td>
          <td>
            <span class="dot" :class="statusClass(a.status)"></span>{{ a.status }}
          </td>
          <td>{{ a.visibility }}</td>
          <td>
            <template v-if="a.lastCheck">
              <span class="dot" :class="a.lastCheck.ok ? 'ok' : 'err'"></span>
              <span class="muted" :title="fmtTime(a.lastCheck.at)">{{ fmtSince(a.lastCheck.at) }}</span>
            </template>
            <span v-else class="muted">-</span>
          </td>
          <td class="muted">{{ truncate(a.description, 40) || '-' }}</td>
          <td>
            <button
              v-if="isOwner(a) && hasEditableCfg(a)"
              class="btn sm"
              style="margin-right: 4px"
              :title="t('agents.editCfg')"
              @click="openEditCfg(a)"
            >
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" style="vertical-align: -1px; margin-right: 3px">
                <path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/>
                <path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/>
              </svg>
              {{ t('agents.editCfg') }}
            </button>
            <button
              class="btn-icon-action"
              :disabled="a.status !== 'online'"
              :title="a.status === 'online' ? t('agents.chat') : t('agents.chatDisabled')"
              @click="goChat(a.id)"
            >
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>
              </svg>
            </button>
            <template v-if="isOwner(a)">
              <button class="btn sm" style="margin-left: 4px" :title="t('agents.policy')" @click="openPolicy(a)">{{ t('agents.policy') }}</button>
              <button class="btn sm" style="margin-left: 4px" @click="checkAgent(a)">{{ t('agents.check') }}</button>
              <button v-if="a.visibility !== 'public'" class="btn sm" style="margin-left: 4px" @click="openShare(a)">{{ t('agents.share') }}</button>
              <button class="btn sm danger" style="margin-left: 4px" @click="removeAgent(a)">{{ t('common.delete') }}</button>
            </template>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">{{ t('agents.noAgent') }}</div>

    <div class="pager">
      <button class="btn sm" :disabled="cursorStack.length <= 1" @click="prevPage">{{ t('common.prevPage') }}</button>
      <button class="btn sm" :disabled="!nextCursor" @click="nextPage">{{ t('common.nextPage') }}</button>
    </div>
  </div>

  <!-- 分享弹窗 -->
  <div v-if="shareTarget" class="modal-mask" @click.self="shareTarget = null">
    <div class="modal">
      <div class="modal-hd">{{ t('agents.shareTitle', { owner: shareTarget.owner, name: shareTarget.name }) }}</div>
      <p class="muted" style="font-size: 12.5px; margin: 4px 0 10px">
        {{ t('agents.shareDesc') }}
      </p>
      <div class="row">
        <input v-model="shareInput" type="text" :placeholder="t('agents.sharePlaceholder')" style="flex: 1" @keyup.enter="addShare" />
        <button class="btn primary" :disabled="shareBusy" @click="addShare">{{ t('common.add') }}</button>
      </div>

      <!-- Share Link Section -->
      <div style="margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--border)">
        <div class="muted" style="font-size: 12.5px; margin-bottom: 6px">{{ t('agents.shareLinkTitle') }}</div>
        <div v-if="shareLinkToken" class="row" style="gap: 6px">
          <input :value="shareLinkUrl()" readonly style="flex: 1; font-size: 12px" @click="$event.target.select()" />
          <button class="btn sm" @click="copyShareLink">{{ t('common.copy') }}</button>
          <button class="btn sm danger" :disabled="shareLinkBusy" @click="removeShareLink">{{ t('common.remove') }}</button>
        </div>
        <div v-else>
          <button class="btn sm primary" :disabled="shareLinkBusy" @click="genShareLink">{{ t('agents.shareLinkGenerate') }}</button>
        </div>
      </div>

      <table class="tbl" v-if="shareList.length" style="margin-top: 10px">
        <thead>
          <tr>
            <th>{{ t('agents.shareUser') }}</th>
            <th>{{ t('agents.shareTime') }}</th>
            <th style="width: 70px"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="sh in shareList" :key="sh.userId">
            <td>{{ sh.userName || sh.userId }}</td>
            <td class="muted">{{ fmtTime(sh.createdAt) }}</td>
            <td style="text-align: right">
              <button class="btn sm danger" @click="revokeShare(sh)">{{ t('common.remove') }}</button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-else class="empty" style="padding: 10px 0">{{ t('agents.shareEmpty') }}</div>
      <div class="row" style="justify-content: flex-end; margin-top: 12px">
        <button class="btn" @click="shareTarget = null">{{ t('common.close') }}</button>
      </div>
    </div>
  </div>

  <!-- 编辑配置弹窗 -->
  <div v-if="editCfgTarget" class="modal-mask" @click.self="editCfgTarget = null">
    <div class="modal" style="width: 520px">
      <div class="modal-hd">{{ t('agents.editCfgTitle', { name: editCfgTarget.name }) }}</div>
      <p class="muted" style="font-size: 12.5px; margin: 4px 0 10px">
        {{ t('agents.editCfgHint') }}
      </p>

      <!-- 模型快捷选择 -->
      <div style="margin-bottom: 10px">
        <span class="muted" style="font-size: 12px">{{ t('agents.cfgPresets') }}</span>
        <div style="display: flex; flex-wrap: wrap; gap: 4px; margin-top: 4px">
          <button
            v-for="m in MODEL_PRESETS"
            :key="m"
            class="btn sm"
            :class="{ primary: editCfgEntries.some(e => e.key === 'model' && e.value === m) }"
            @click="applyModelPreset(m)"
          >{{ m }}</button>
        </div>
      </div>

      <!-- KV 编辑表格 -->
      <table class="tbl" style="font-size: 13px">
        <thead>
          <tr>
            <th style="width: 110px">{{ t('agents.cfgKey') }}</th>
            <th>{{ t('agents.cfgValue') }}</th>
            <th style="width: 40px"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(e, i) in editCfgEntries" :key="i">
            <td>
              <input v-model="e.key" type="text" class="mono" style="font-size: 12.5px; padding: 4px 6px" placeholder="key" />
            </td>
            <td>
              <input v-model="e.value" type="text" class="mono" style="font-size: 12.5px; padding: 4px 6px" placeholder="value" />
            </td>
            <td style="text-align: center">
              <button class="btn-icon-action danger" style="width: 24px; height: 24px" @click="removeCfgEntry(i)" :title="t('common.remove')">
                <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                  <line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/>
                </svg>
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <button class="btn sm" style="margin-top: 6px" @click="addCfgEntry">+ {{ t('agents.cfgAddRow') }}</button>

      <div class="row" style="justify-content: flex-end; margin-top: 14px">
        <button class="btn" @click="editCfgTarget = null">{{ t('common.cancel') }}</button>
        <button class="btn primary" :disabled="editCfgBusy" @click="saveCfg">
          {{ editCfgBusy ? t('common.loading') : t('common.confirm') }}
        </button>
      </div>
    </div>
  </div>

  <!-- 执行策略弹窗 -->
  <div v-if="policyTarget" class="modal-mask" @click.self="policyTarget = null">
    <div class="modal" style="width: 460px">
      <div class="modal-hd">{{ t('agents.policyTitle', { name: policyTarget.name }) }}</div>
      <p class="muted" style="font-size: 12.5px; margin: 4px 0 12px">{{ t('agents.policyHint') }}</p>
      <div class="row">
        <label style="font-size: 12.5px; min-width: 180px">{{ t('agents.policyMaxTurns') }}</label>
        <input v-model.number="policyTurns" type="number" min="0" max="100000" step="1" style="width: 120px" />
      </div>
      <p class="muted" style="font-size: 11.5px; margin: 2px 0 10px">{{ t('agents.policyMaxTurnsHint') }}</p>
      <div class="row">
        <label style="font-size: 12.5px; min-width: 180px">{{ t('agents.policyMaxDuration') }}</label>
        <input v-model.number="policyDuration" type="number" min="0" max="86400" step="1" style="width: 120px" />
        <span class="muted" style="font-size: 11.5px">s</span>
      </div>
      <p class="muted" style="font-size: 11.5px; margin: 2px 0 10px">{{ t('agents.policyMaxDurationHint') }}</p>
      <div class="row" style="justify-content: flex-end; margin-top: 6px">
        <button class="btn" @click="policyTarget = null">{{ t('common.cancel') }}</button>
        <button class="btn primary" :disabled="policyBusy" @click="savePolicy">
          {{ policyBusy ? t('common.loading') : t('common.confirm') }}
        </button>
      </div>
    </div>
  </div>
</template>
