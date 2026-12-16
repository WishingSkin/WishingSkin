<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { confirmAction, feedbackRef } from '../feedback'
import { locale, t } from '../i18n'

const props = defineProps<{ csrfToken: string }>()
const emit = defineEmits<{ expired: [] }>()

interface WebSessionItem {
  id: string
  current: boolean
  createdAt: number
  lastSeenAt: number
  expiresAt: number
  ipAddress: string
  userAgent: string
  deviceLabel: string
  loginMethod: string
}

interface GameTokenItem {
  id: string
  clientToken: string
  profileUuid: string
  profileName: string
  createdAt: number
  lastUsedAt: number
  expiresAt: number
  ipAddress: string
  deviceLabel: string
}

const loading = ref(true)
const busy = ref(false)
const webSessions = ref<WebSessionItem[]>([])
const gameTokens = ref<GameTokenItem[]>([])
const error = feedbackRef('error')
const message = feedbackRef('success')

function formatTime(ts: number): string {
  if (!ts) return t('未知')
  return new Intl.DateTimeFormat(locale.value === 'en' ? 'en-US' : 'zh-CN', { dateStyle: 'short', timeStyle: 'short' }).format(new Date(ts * 1000))
}

function methodLabel(method: string): string {
  switch (method) {
    case 'passkey': return 'Passkey'
    case 'oidc': return 'OIDC'
    default: return t('密码登录')
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const r = await fetch('/api/account/sessions', { credentials: 'same-origin' })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法读取登录设备与会话'; return }
    webSessions.value = Array.isArray(data.webSessions) ? data.webSessions : []
    gameTokens.value = Array.isArray(data.gameTokens) ? data.gameTokens : []
  } catch {
    error.value = '暂时无法读取登录设备与会话'
  } finally {
    loading.value = false
  }
}

async function revokeWeb(item: WebSessionItem) {
  if (busy.value || item.current) return
  if (!await confirmAction({ title: '下线设备会话', message: t('使「{device}」的网页登录会话失效？', { device: item.deviceLabel }), danger: true })) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch(`/api/account/sessions/web/${encodeURIComponent(item.id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (r.status === 401) { emit('expired'); return }
    if (!r.ok) {
      const data = await r.json().catch(() => ({}))
      error.value = data.error || '暂时无法撤销会话'
      return
    }
    message.value = '该设备网页会话已下线。'
    await load()
  } catch {
    error.value = '暂时无法撤销会话'
  } finally {
    busy.value = false
  }
}

async function revokeOtherWeb() {
  if (busy.value) return
  if (!await confirmAction({ title: '下线其他网页设备', message: t('将除当前设备以外的所有网页会话全部踢下线？'), danger: true })) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch('/api/account/sessions/web', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法撤销其他会话'; return }
    message.value = t('已下线 {count} 个其他网页会话。', { count: Number(data.revoked || 0) })
    await load()
  } catch {
    error.value = '暂时无法撤销其他会话'
  } finally {
    busy.value = false
  }
}

async function revokeGame(item: GameTokenItem) {
  if (busy.value) return
  if (!await confirmAction({ title: '吊销游戏令牌', message: t('吊销「{device}」的游戏登录令牌？玩家下次启动需重新认证。', { device: item.deviceLabel }), danger: true })) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch(`/api/account/sessions/game/${encodeURIComponent(item.id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (r.status === 401) { emit('expired'); return }
    if (!r.ok) {
      const data = await r.json().catch(() => ({}))
      error.value = data.error || '暂时无法吊销游戏令牌'
      return
    }
    message.value = '该游戏登录令牌已吊销。'
    await load()
  } catch {
    error.value = '暂时无法吊销游戏令牌'
  } finally {
    busy.value = false
  }
}

async function revokeAllGames() {
  if (busy.value) return
  if (!await confirmAction({ title: '撤销全部游戏令牌', message: t('撤销所有启动器持有的 Yggdrasil 游戏令牌？'), danger: true })) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch('/api/account/sessions/game', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法吊销游戏令牌'; return }
    message.value = t('已吊销 {count} 个游戏令牌。', { count: Number(data.revoked || 0) })
    await load()
  } catch {
    error.value = '暂时无法吊销游戏令牌'
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="account-password device-sessions" aria-labelledby="sessions-title">
    <div class="sessions-head">
      <div>
        <h3 id="sessions-title">{{ t('活跃设备与游戏会话管理') }}</h3>
        <p class="password-rule">{{ t('查看并随时下线异常网页登录设备或游戏启动器令牌。') }}</p>
      </div>
      <button type="button" class="text-button" :disabled="busy || loading" @click="load">{{ t('刷新') }}</button>
    </div>

    <div class="session-group">
      <div class="sessions-subhead">
        <h4>{{ t('网页登录设备（{count}）', { count: webSessions.length }) }}</h4>
        <button v-if="webSessions.some(s => !s.current)" type="button" class="secondary-button" :disabled="busy" @click="revokeOtherWeb">{{ t('下线其他所有网页设备') }}</button>
      </div>
      <ul v-if="webSessions.length" class="session-list">
        <li v-for="item in webSessions" :key="item.id" class="session-item">
          <div class="session-meta">
            <div class="session-title-row">
              <strong>{{ item.deviceLabel }}</strong>
              <span v-if="item.current" class="session-badge current">{{ t('当前设备') }}</span>
              <span class="session-badge">{{ methodLabel(item.loginMethod) }}</span>
            </div>
            <small>{{ t('IP：{ip} · 最近活跃：{seen} · 过期：{exp}', { ip: item.ipAddress || t('未知'), seen: formatTime(item.lastSeenAt), exp: formatTime(item.expiresAt) }) }}</small>
          </div>
          <button v-if="!item.current" type="button" class="danger-button" :disabled="busy" @click="revokeWeb(item)">{{ t('下线') }}</button>
        </li>
      </ul>
      <p v-else-if="!loading" class="password-rule">{{ t('暂无活跃网页会话') }}</p>
    </div>

    <div class="session-group">
      <div class="sessions-subhead">
        <h4>{{ t('Minecraft 游戏会话令牌（{count}）', { count: gameTokens.length }) }}</h4>
        <button v-if="gameTokens.length" type="button" class="danger-button" :disabled="busy" @click="revokeAllGames">{{ t('撤销全部游戏令牌') }}</button>
      </div>
      <ul v-if="gameTokens.length" class="session-list">
        <li v-for="item in gameTokens" :key="item.id" class="session-item">
          <div class="session-meta">
            <div class="session-title-row">
              <strong>{{ item.deviceLabel }}</strong>
              <span v-if="item.profileName || item.profileUuid" class="session-badge">{{ item.profileName || item.profileUuid }}</span>
            </div>
            <small>{{ t('客户端：{client} · IP：{ip} · 最近使用：{used}', { client: item.clientToken, ip: item.ipAddress || t('未知'), used: formatTime(item.lastUsedAt) }) }}</small>
          </div>
          <button type="button" class="danger-button" :disabled="busy" @click="revokeGame(item)">{{ t('撤销') }}</button>
        </li>
      </ul>
      <p v-else-if="!loading" class="password-rule">{{ t('当前没有活跃的 Yggdrasil 游戏令牌。') }}</p>
    </div>
  </section>
</template>

<style scoped>
.sessions-head, .sessions-subhead { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; }
.session-group { margin-top: 18px; display: grid; gap: 10px; }
.session-group h4 { margin: 0; font-size: var(--font-body); }
.session-list { list-style: none; padding: 0; margin: 0; display: grid; gap: 8px; }
.session-item { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--radius-control); background: var(--subtle); }
.session-meta { display: grid; gap: 4px; min-width: 0; flex: 1; }
.session-meta small { color: var(--muted); font-size: var(--font-small); overflow-wrap: anywhere; }
.session-title-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.session-badge { font-size: var(--font-small); padding: 2px 8px; border-radius: 999px; border: 1px solid var(--border); background: var(--panel); color: var(--muted); }
.session-badge.current { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); font-weight: 600; }
</style>
