<script setup>
import { inject, onMounted, ref } from 'vue'
import { api } from '../api.js'
import { fmtBytes, fmtSince, fmtTime } from '../utils.js'

const toast = inject('toast')
const runners = ref([])
const loading = ref(false)
const err = ref('')

async function load() {
  loading.value = true
  err.value = ''
  try {
    const data = await api('/api/v1/admin/runners')
    runners.value = data.runners || []
  } catch (e) {
    err.value = e.message
    toast(e.message, 'err')
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="card">
    <div class="card-hd">
      <span>Runner 连接</span>
      <span class="grow"></span>
      <button class="btn sm" :disabled="loading" @click="load">刷新</button>
    </div>

    <p v-if="err" class="card-bd" style="color: var(--err)">{{ err }}</p>

    <table class="tbl" v-if="runners.length">
      <thead>
        <tr>
          <th>Runner</th>
          <th>主机</th>
          <th>连接时长</th>
          <th>Turns</th>
          <th>失败</th>
          <th>收发流量</th>
          <th>重连</th>
          <th>认领 Agents</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in runners" :key="r.runnerId">
          <td><span class="mono">{{ r.runnerId }}</span></td>
          <td>{{ r.hostname || '-' }}</td>
          <td>
            <span class="dot ok"></span>
            <span :title="fmtTime(r.connectedAt)">{{ fmtSince(r.connectedAt) }}</span>
          </td>
          <td>{{ r.turnsExecuted }}</td>
          <td>
            <span :class="{ err: r.turnsFailed > 0 }">{{ r.turnsFailed }}</span>
          </td>
          <td class="muted">↑{{ fmtBytes(r.bytesUp) }} / ↓{{ fmtBytes(r.bytesDown) }}</td>
          <td>{{ r.reconnects }}</td>
          <td>
            <span v-for="a in r.claimedAgents" :key="a" class="badge" style="margin-right: 4px">{{ a }}</span>
            <span v-if="!r.claimedAgents || !r.claimedAgents.length" class="muted">-</span>
          </td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="!loading && !err" class="empty">当前没有在线的 runner</div>
  </div>
</template>
