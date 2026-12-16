<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import AppModal from './AppModal.vue'
import { confirmAction, feedbackRef } from '../feedback'
import { locale, t } from '../i18n'
import { isPasskeySupported, startPasskeyAuthentication, startPasskeyRegistration } from '../webauthn'

const props = defineProps<{ csrfToken: string; refreshKey?: number }>()
const emit = defineEmits<{ expired: []; updated: [] }>()

interface PasskeyItem {
  id: string
  name: string
  alg: number
  transports: string[]
  backupEligible: boolean
  backupState: boolean
  createdAt: number
  lastUsedAt: number
}

const loaded = ref(false)
const busy = ref(false)
const error = feedbackRef('error')
const message = feedbackRef('success')

const twoFactorEnabled = ref(false)
const preferredSecondFactor = ref<'totp' | 'passkey'>('totp')
const totpEnabled = ref(false)
const passkeys = ref<PasskeyItem[]>([])

const passkeySupported = isPasskeySupported()
const addPassword = ref('')
const addName = ref('')
const addEnable2FA = ref(false)

const disableModal = ref(false)
const disablePassword = ref('')
const disableTotp = ref('')
const disableStepUpToken = ref('')

const deleteTarget = ref<PasskeyItem | null>(null)
const deletePassword = ref('')

const renamingId = ref('')
const renameDraft = ref('')

const hasAnyMethod = computed(() => totpEnabled.value || passkeys.value.length > 0)

function formatTime(ts: number): string {
  if (!ts) return t('未使用')
  return new Intl.DateTimeFormat(locale.value === 'en' ? 'en-US' : 'zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ts * 1000))
}

async function load() {
  error.value = ''
  try {
    const r = await fetch('/api/account/security', { credentials: 'same-origin' })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法读取账号安全设置'; return }
    twoFactorEnabled.value = !!data.twoFactorEnabled
    preferredSecondFactor.value = data.preferredSecondFactor === 'passkey' ? 'passkey' : 'totp'
    totpEnabled.value = !!data.totpEnabled
    passkeys.value = Array.isArray(data.passkeys) ? data.passkeys : []
    loaded.value = true
  } catch {
    error.value = '暂时无法读取账号安全设置'
  }
}

async function toggleTwoFactor(next: boolean) {
  if (busy.value) return
  if (!next) {
    disablePassword.value = ''
    disableTotp.value = ''
    disableStepUpToken.value = ''
    disableModal.value = true
    return
  }
  if (!hasAnyMethod.value) {
    error.value = '请先绑定 Passkey 或启用 TOTP 后再开启双重验证 (2FA)'
    return
  }
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch('/api/account/security', {
      method: 'PATCH',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ twoFactorEnabled: true }),
    })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法保存安全设置'; return }
    twoFactorEnabled.value = !!data.twoFactorEnabled
    preferredSecondFactor.value = data.preferredSecondFactor === 'passkey' ? 'passkey' : 'totp'
    message.value = '已开启登录双重验证 (2FA)。'
    emit('updated')
  } catch {
    error.value = '无法确认操作结果，请刷新后检查。'
  } finally {
    busy.value = false
  }
}

async function verifyPasskeyForDisable() {
  if (busy.value || !passkeySupported) return
  busy.value = true
  error.value = ''
  try {
    const optResp = await fetch('/api/account/passkeys/verify/options', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({}),
    })
    if (optResp.status === 401) { emit('expired'); return }
    const optData = await optResp.json().catch(() => ({}))
    if (!optResp.ok) { error.value = optData.error || '暂时无法发起 Passkey 验证'; return }
    const credential = await startPasskeyAuthentication(optData.publicKey)
    const finResp = await fetch('/api/account/passkeys/verify/finish', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ challengeToken: optData.challengeToken, credential }),
    })
    if (finResp.status === 401) { emit('expired'); return }
    const finData = await finResp.json().catch(() => ({}))
    if (!finResp.ok) { error.value = finData.error || 'Passkey 验证未通过'; return }
    disableStepUpToken.value = finData.stepUpToken || ''
    message.value = 'Passkey 验证通过，请确认停用。'
  } catch (e) {
    error.value = (e as Error).message || 'Passkey 验证未完成'
  } finally {
    busy.value = false
  }
}

async function confirmDisable2FA() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch('/api/account/security', {
      method: 'PATCH',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        twoFactorEnabled: false,
        currentPassword: disablePassword.value,
        totpCode: disableTotp.value.trim(),
        stepUpToken: disableStepUpToken.value,
      }),
    })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '停用双重验证失败'; return }
    twoFactorEnabled.value = !!data.twoFactorEnabled
    disableModal.value = false
    disablePassword.value = ''
    disableTotp.value = ''
    disableStepUpToken.value = ''
    message.value = '已关闭登录双重验证 (2FA)。'
    emit('updated')
  } catch {
    error.value = '无法确认操作结果，请刷新后检查。'
  } finally {
    busy.value = false
  }
}

async function updatePreferred(next: 'totp' | 'passkey') {
  if (busy.value || next === preferredSecondFactor.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch('/api/account/security', {
      method: 'PATCH',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ preferredSecondFactor: next }),
    })
    if (r.status === 401) { emit('expired'); return }
    const data = await r.json().catch(() => ({}))
    if (!r.ok) { error.value = data.error || '暂时无法保存优先验证方式'; return }
    preferredSecondFactor.value = data.preferredSecondFactor === 'passkey' ? 'passkey' : 'totp'
    message.value = '优先 2FA 验证方式已更新。'
  } catch {
    error.value = '无法确认操作结果，请刷新后检查。'
  } finally {
    busy.value = false
  }
}

async function addPasskey() {
  if (busy.value || !passkeySupported) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const optResp = await fetch('/api/account/passkeys/register/options', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ currentPassword: addPassword.value }),
    })
    if (optResp.status === 401) { emit('expired'); return }
    const optData = await optResp.json().catch(() => ({}))
    if (!optResp.ok) { error.value = optData.error || '暂时无法发起 Passkey 注册'; return }
    const credential = await startPasskeyRegistration(optData.publicKey)
    const finResp = await fetch('/api/account/passkeys/register/finish', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        challengeToken: optData.challengeToken,
        name: addName.value.trim(),
        enableTwoFactor: addEnable2FA.value,
        credential,
      }),
    })
    if (finResp.status === 401) { emit('expired'); return }
    const finData = await finResp.json().catch(() => ({}))
    if (!finResp.ok) { error.value = finData.error || 'Passkey 添加失败'; return }
    addPassword.value = ''
    addName.value = ''
    addEnable2FA.value = false
    message.value = 'Passkey 通行密钥已绑定，可用于无密码登录。'
    await load()
    emit('updated')
  } catch (e) {
    error.value = (e as Error).message || 'Passkey 绑定未完成'
  } finally {
    busy.value = false
  }
}

function startRename(item: PasskeyItem) {
  renamingId.value = item.id
  renameDraft.value = item.name
}

async function saveRename(id: string) {
  if (busy.value || !renameDraft.value.trim()) return
  busy.value = true
  error.value = ''
  try {
    const r = await fetch(`/api/account/passkeys/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ name: renameDraft.value.trim() }),
    })
    if (r.status === 401) { emit('expired'); return }
    if (!r.ok) {
      const data = await r.json().catch(() => ({}))
      error.value = data.error || '重命名 Passkey 失败'
      return
    }
    renamingId.value = ''
    renameDraft.value = ''
    await load()
  } catch {
    error.value = '重命名 Passkey 失败'
  } finally {
    busy.value = false
  }
}

async function confirmDeletePasskey() {
  const item = deleteTarget.value
  if (!item || busy.value) return
  if (!await confirmAction({ title: '移除 Passkey', message: t('确定要移除通行密钥「{name}」吗？', { name: item.name }), danger: true })) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const r = await fetch(`/api/account/passkeys/${encodeURIComponent(item.id)}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ currentPassword: deletePassword.value }),
    })
    if (r.status === 401) { emit('expired'); return }
    if (!r.ok) {
      const data = await r.json().catch(() => ({}))
      error.value = data.error || '移除 Passkey 失败'
      return
    }
    deleteTarget.value = null
    deletePassword.value = ''
    message.value = '已移除该 Passkey 通行密钥。'
    await load()
    emit('updated')
  } catch {
    error.value = '移除 Passkey 失败'
  } finally {
    busy.value = false
  }
}

watch(() => props.refreshKey, () => { void load() })
onMounted(load)
</script>

<template>
  <section class="account-password security-settings" aria-labelledby="security-pref-title">
    <h3 id="security-pref-title">{{ t('Passkey 通行密钥与 2FA 偏好') }}</h3>
    <p>{{ t('Passkey 为可选项，绑定后可用于无密码一键登录或作为双重验证 (2FA) 方式；你也可自由选择是否开启登录 2FA 以及优先验证方式。') }}</p>

    <p v-if="!loaded" role="status"><button class="text-button" type="button" @click="load">{{ t('重新加载') }}</button></p>

    <template v-else>
      <div class="security-pref-card">
        <div class="toggle-setting">
          <div class="toggle-setting__text">
            <label class="toggle-setting__title" for="sec-2fa-switch">{{ t('登录时使用双重验证 (2FA)') }}</label>
            <p class="toggle-setting__desc">{{ hasAnyMethod ? t('开启后，账号密码或 OIDC 登录成功时需再验证一次 Passkey 或 TOTP。') : t('需先启用 TOTP 验证器或绑定至少一个 Passkey 后才可开启 2FA。') }}</p>
          </div>
          <input
            id="sec-2fa-switch"
            class="switch"
            type="checkbox"
            role="switch"
            :checked="twoFactorEnabled"
            :disabled="busy || (!twoFactorEnabled && !hasAnyMethod)"
            @change="toggleTwoFactor(($event.target as HTMLInputElement).checked)"
          />
        </div>

        <div class="preferred-2fa-row">
          <span class="pref-label">{{ t('优先 2FA 验证方式') }}</span>
          <div class="pref-options" role="radiogroup" :aria-label="t('优先 2FA 验证方式')">
            <button
              type="button"
              class="secondary-button"
              :class="{ active: preferredSecondFactor === 'totp' }"
              :disabled="busy || !totpEnabled"
              @click="updatePreferred('totp')"
            >{{ t('验证器 (TOTP)') }}{{ !totpEnabled ? t('（未启用）') : '' }}</button>
            <button
              type="button"
              class="secondary-button"
              :class="{ active: preferredSecondFactor === 'passkey' }"
              :disabled="busy || !passkeys.length"
              @click="updatePreferred('passkey')"
            >{{ t('通行密钥 (Passkey)') }}{{ !passkeys.length ? t('（未绑定）') : '' }}</button>
          </div>
        </div>
      </div>

      <div class="passkeys-block">
        <h4>{{ t('已绑定的 Passkey 通行密钥（{count}/10）', { count: passkeys.length }) }}</h4>
        <ul v-if="passkeys.length" class="passkey-list">
          <li v-for="item in passkeys" :key="item.id" class="passkey-item">
            <div class="passkey-meta">
              <template v-if="renamingId === item.id">
                <div class="inline-controls">
                  <input v-model="renameDraft" maxlength="64" :disabled="busy" />
                  <button class="primary-button" type="button" :disabled="busy || !renameDraft.trim()" @click="saveRename(item.id)">{{ t('保存') }}</button>
                  <button class="secondary-button" type="button" :disabled="busy" @click="renamingId = ''">{{ t('取消') }}</button>
                </div>
              </template>
              <template v-else>
                <strong>{{ item.name }}</strong>
                <small>{{ t('创建于 {created} · 最近使用：{used}', { created: formatTime(item.createdAt), used: formatTime(item.lastUsedAt) }) }}</small>
              </template>
            </div>
            <div v-if="renamingId !== item.id" class="settings-actions">
              <button class="secondary-button" type="button" :disabled="busy" @click="startRename(item)">{{ t('重命名') }}</button>
              <button class="danger-button" type="button" :disabled="busy" @click="deleteTarget = item; deletePassword = ''">{{ t('移除') }}</button>
            </div>
          </li>
        </ul>
        <p v-else class="password-rule">{{ t('尚未绑定 Passkey。绑定后可在登录页免输密码快速登录，也可作为 2FA 验证方式。') }}</p>

        <p v-if="!passkeySupported" class="notice">{{ t('当前浏览器或访问协议不支持 WebAuthn Passkey（请使用现代浏览器并通过 HTTPS 或 localhost 访问）。') }}</p>
        <form v-else class="password-form" @submit.prevent="addPasskey">
          <fieldset :disabled="busy || passkeys.length >= 10">
            <label class="binding-field"><span>{{ t('Passkey 名称（可选）') }}</span><input v-model="addName" maxlength="64" :placeholder="t('例如：笔记本指纹 / YubiKey')" /></label>
            <label class="binding-field"><span>{{ t('当前密码') }}</span><input v-model="addPassword" type="password" autocomplete="current-password" required /></label>
            <label class="visibility-choice"><input v-model="addEnable2FA" type="checkbox" /><span><strong>{{ t('绑定后同时开启登录 2FA 并优先使用 Passkey') }}</strong><small>{{ t('不勾选则仅将 Passkey 用于无密码快捷登录，不强制开启登录 2FA。') }}</small></span></label>
            <button class="secondary-button" type="submit">{{ t('添加 Passkey 通行密钥') }}</button>
          </fieldset>
        </form>
      </div>
    </template>

    <AppModal v-if="disableModal" :title="t('停用登录双重验证 (2FA)')" :busy="busy" @close="disableModal = false">
      <form class="settings-form" @submit.prevent="confirmDisable2FA">
        <p class="password-rule">{{ t('为确保账号安全，停用 2FA 需要验证当前密码，并完成一项当前已绑定的 2FA 验证。') }}</p>
        <label class="binding-field"><span>{{ t('当前密码') }}</span><input v-model="disablePassword" type="password" autocomplete="current-password" required /></label>
        <label v-if="totpEnabled" class="binding-field"><span>{{ t('TOTP 验证码或恢复码') }}</span><input v-model="disableTotp" autocomplete="one-time-code" maxlength="32" /></label>
        <div v-if="passkeys.length && passkeySupported" class="settings-actions">
          <button class="secondary-button" type="button" :disabled="busy" @click="verifyPasskeyForDisable">{{ disableStepUpToken ? t('已通过 Passkey 验证') : t('使用 Passkey 验证') }}</button>
        </div>
        <div class="modal-actions">
          <button class="secondary-button" type="button" :disabled="busy" @click="disableModal = false">{{ t('取消') }}</button>
          <button class="danger-button" type="submit" :disabled="busy || !disablePassword || (!disableTotp.trim() && !disableStepUpToken)">{{ t('确认停用 2FA') }}</button>
        </div>
      </form>
    </AppModal>

    <AppModal v-if="deleteTarget" :title="t('移除 Passkey')" :busy="busy" @close="deleteTarget = null">
      <form class="settings-form" @submit.prevent="confirmDeletePasskey">
        <p class="password-rule">{{ t('请输入当前密码以移除「{name}」。', { name: deleteTarget.name }) }}</p>
        <label class="binding-field"><span>{{ t('当前密码') }}</span><input v-model="deletePassword" type="password" autocomplete="current-password" required /></label>
        <div class="modal-actions">
          <button class="secondary-button" type="button" :disabled="busy" @click="deleteTarget = null">{{ t('取消') }}</button>
          <button class="danger-button" type="submit" :disabled="busy || !deletePassword">{{ t('确认移除') }}</button>
        </div>
      </form>
    </AppModal>
  </section>
</template>

<style scoped>
.security-pref-card { display: grid; gap: 16px; margin-top: 16px; padding: 16px; border: 1px solid var(--border); border-radius: var(--radius-control); background: var(--subtle); }
.preferred-2fa-row { display: grid; gap: 8px; padding-top: 12px; border-top: 1px solid var(--border); }
.pref-label { font-size: var(--font-small); font-weight: 600; }
.pref-options { display: flex; flex-wrap: wrap; gap: 8px; }
.pref-options .active { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
.passkeys-block { margin-top: 20px; display: grid; gap: 12px; }
.passkeys-block h4 { margin: 0; font-size: var(--font-body); }
.passkey-list { list-style: none; padding: 0; margin: 0; display: grid; gap: 10px; }
.passkey-item { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--radius-control); background: var(--panel); }
.passkey-meta { display: grid; gap: 4px; min-width: 0; flex: 1; }
.passkey-meta small { color: var(--muted); font-size: var(--font-small); }
</style>
