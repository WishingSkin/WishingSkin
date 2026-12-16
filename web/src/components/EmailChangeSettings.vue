<script setup lang="ts">
import { feedbackRef } from '../feedback'
import { computed, onMounted, ref } from 'vue'
import { locale, t } from '../i18n'
import { isPasskeySupported, startPasskeyAuthentication } from '../webauthn'

const props = defineProps<{
  csrfToken: string
  email: string
  mailEnabled: boolean
  emailDomains: string[]
}>()
const emit = defineEmits<{ expired: [] }>()

const pendingEmail = ref('')
const stage = ref<'' | 'verify_old' | 'verify_new'>('')
const expiresAt = ref(0)
const oldVerifyExpiresAt = ref(0)
const oldVerifiedVia = ref('')
const fallbackMethods = ref<{ totp: boolean; passkey: boolean }>({ totp: false, passkey: false })

const currentPassword = ref('')
const newEmail = ref('')
const verifyMethod = ref<'old_email' | 'totp' | 'passkey'>('old_email')
const totpCode = ref('')
const oldEmailCode = ref('')
const stepUpToken = ref('')
const showAltVerify = ref(false)

const loading = ref(true)
const busy = ref(false)
const error = feedbackRef('error')
const message = feedbackRef('success')
const passkeySupported = isPasskeySupported()

const expiresText = computed(() => formatTs(expiresAt.value))
const oldExpiresText = computed(() => formatTs(oldVerifyExpiresAt.value))
const hasFallback = computed(() => fallbackMethods.value.totp || (fallbackMethods.value.passkey && passkeySupported))

function formatTs(ts: number): string {
  if (!ts) return ''
  return new Intl.DateTimeFormat(locale.value === 'en' ? 'en-US' : 'zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ts * 1000))
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await fetch('/api/account/email-change', { credentials: 'same-origin' })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({})) as {
      pendingEmail?: string
      stage?: string
      expiresAt?: number
      oldVerifyExpiresAt?: number
      oldVerifiedVia?: string
      fallbackMethods?: { totp?: boolean; passkey?: boolean }
      error?: string
    }
    if (!response.ok) { error.value = data.error || '暂时无法读取更换邮箱状态'; return }
    pendingEmail.value = data.pendingEmail || ''
    stage.value = data.stage === 'verify_old' || data.stage === 'verify_new' ? data.stage : (pendingEmail.value ? 'verify_new' : '')
    expiresAt.value = typeof data.expiresAt === 'number' ? data.expiresAt : 0
    oldVerifyExpiresAt.value = typeof data.oldVerifyExpiresAt === 'number' ? data.oldVerifyExpiresAt : 0
    oldVerifiedVia.value = data.oldVerifiedVia || ''
    fallbackMethods.value = {
      totp: !!data.fallbackMethods?.totp,
      passkey: !!data.fallbackMethods?.passkey,
    }
  } catch {
    error.value = '暂时无法读取更换邮箱状态'
  } finally {
    loading.value = false
  }
}

async function acquirePasskeyStepUp(): Promise<string> {
  const optResp = await fetch('/api/account/passkeys/verify/options', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
    body: JSON.stringify({}),
  })
  if (optResp.status === 401) { emit('expired'); throw new Error('登录已过期') }
  const optData = await optResp.json().catch(() => ({}))
  if (!optResp.ok) throw new Error(optData.error || '暂时无法发起 Passkey 验证')
  const credential = await startPasskeyAuthentication(optData.publicKey)
  const finResp = await fetch('/api/account/passkeys/verify/finish', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
    body: JSON.stringify({ challengeToken: optData.challengeToken, credential }),
  })
  if (finResp.status === 401) { emit('expired'); throw new Error('登录已过期') }
  const finData = await finResp.json().catch(() => ({}))
  if (!finResp.ok || !finData.stepUpToken) throw new Error(finData.error || 'Passkey 验证未通过')
  return finData.stepUpToken as string
}

async function submit() {
  if (busy.value || !props.mailEnabled) return
  const target = newEmail.value.trim()
  if (!target) { error.value = '新邮箱格式无效'; return }
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    let token = stepUpToken.value
    if (verifyMethod.value === 'passkey' && !token) {
      token = await acquirePasskeyStepUp()
      stepUpToken.value = token
    }
    const response = await fetch('/api/account/email-change', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        currentPassword: currentPassword.value,
        newEmail: target,
        verifyMethod: verifyMethod.value,
        totpCode: verifyMethod.value === 'totp' ? totpCode.value.trim() : '',
        stepUpToken: verifyMethod.value === 'passkey' ? token : '',
      }),
    })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({})) as {
      message?: string
      stage?: string
      pendingEmail?: string
      expiresAt?: number
      oldVerifyExpiresAt?: number
      oldVerifiedVia?: string
      error?: string
    }
    if (!response.ok) { error.value = data.error || '暂时无法发起更换邮箱'; return }
    pendingEmail.value = data.pendingEmail || target
    stage.value = data.stage === 'verify_old' ? 'verify_old' : 'verify_new'
    expiresAt.value = typeof data.expiresAt === 'number' ? data.expiresAt : 0
    oldVerifyExpiresAt.value = typeof data.oldVerifyExpiresAt === 'number' ? data.oldVerifyExpiresAt : 0
    oldVerifiedVia.value = data.oldVerifiedVia || ''
    currentPassword.value = ''
    newEmail.value = ''
    totpCode.value = ''
    stepUpToken.value = ''
    oldEmailCode.value = ''
    message.value = data.message || (stage.value === 'verify_old' ? '验证码已发送至原绑定邮箱。' : '确认邮件已发送至新邮箱。')
  } catch (e) {
    error.value = (e as Error).message || '无法确认操作结果，请检查邮箱或稍后重试。'
  } finally {
    busy.value = false
  }
}

async function submitOldVerify(method: 'old_email' | 'totp' | 'passkey') {
  if (busy.value || !props.mailEnabled) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    let token = ''
    if (method === 'passkey') {
      token = await acquirePasskeyStepUp()
    }
    const response = await fetch('/api/account/email-change/verify-old', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        verifyMethod: method,
        code: method === 'old_email' ? oldEmailCode.value.trim() : '',
        totpCode: method === 'totp' ? totpCode.value.trim() : '',
        stepUpToken: token,
      }),
    })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({})) as {
      message?: string
      stage?: string
      pendingEmail?: string
      expiresAt?: number
      oldVerifiedVia?: string
      error?: string
    }
    if (!response.ok) { error.value = data.error || '原身份验证失败'; return }
    stage.value = 'verify_new'
    pendingEmail.value = data.pendingEmail || pendingEmail.value
    expiresAt.value = typeof data.expiresAt === 'number' ? data.expiresAt : expiresAt.value
    oldVerifiedVia.value = data.oldVerifiedVia || method
    oldVerifyExpiresAt.value = 0
    oldEmailCode.value = ''
    totpCode.value = ''
    message.value = data.message || '原身份已验证，确认邮件已发送至新邮箱。'
  } catch (e) {
    error.value = (e as Error).message || '原身份验证失败'
  } finally {
    busy.value = false
  }
}

async function cancelPending() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const response = await fetch('/api/account/email-change', {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (response.status === 401) { emit('expired'); return }
    if (!response.ok) {
      const data = await response.json().catch(() => ({})) as { error?: string }
      error.value = data.error || '暂时无法取消更换邮箱'
      return
    }
    pendingEmail.value = ''
    stage.value = ''
    expiresAt.value = 0
    oldVerifyExpiresAt.value = 0
    oldVerifiedVia.value = ''
    oldEmailCode.value = ''
    message.value = '已取消待确认的更换邮箱申请。'
  } catch {
    error.value = '无法确认操作结果，请刷新页面后检查。'
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="account-password email-change-settings" aria-labelledby="email-change-title">
    <h3 id="email-change-title">{{ t('更换绑定邮箱') }}</h3>
    <p>{{ t('更换邮箱需先核验原身份（默认向原邮箱发送 6 位验证码，若原邮箱不可用也可改用已启用的 TOTP 或 Passkey），验证通过后再向新邮箱发送确认链接，更换完成后将向原邮箱发送安全提醒。') }}</p>
    <p class="password-rule">{{ t('当前绑定邮箱：{email}', { email }) }}</p>

    <div v-if="!loading && stage === 'verify_old' && pendingEmail" class="notice email-change-pending" role="status">
      <p><strong>{{ t('第一步：验证原绑定邮箱') }}</strong></p>
      <p>{{ t('目标新邮箱：{email}（原邮箱验证码有效期至 {expires}）', { email: pendingEmail, expires: oldExpiresText || expiresText }) }}</p>
      <form class="old-verify-form" @submit.prevent="submitOldVerify('old_email')">
        <label class="binding-field"><span>{{ t('原邮箱 6 位验证码') }}</span><input v-model="oldEmailCode" inputmode="numeric" maxlength="6" autocomplete="one-time-code" placeholder="000000" required :disabled="busy" /></label>
        <div class="settings-actions">
          <button class="primary-button" type="submit" :disabled="busy || !oldEmailCode.trim()">{{ t('验证并发送新邮箱确认链接') }}</button>
          <button class="secondary-button" type="button" :disabled="busy" @click="cancelPending">{{ t('取消更换') }}</button>
        </div>
      </form>
      <div v-if="hasFallback" class="fallback-box">
        <p class="password-rule">{{ t('无法收到原邮箱验证码？可使用备选验证方式跳过原邮箱确认：') }}</p>
        <div v-if="fallbackMethods.totp" class="inline-controls">
          <input v-model="totpCode" autocomplete="one-time-code" maxlength="32" :placeholder="t('输入 TOTP 验证码或恢复码')" :disabled="busy" />
          <button class="secondary-button" type="button" :disabled="busy || !totpCode.trim()" @click="submitOldVerify('totp')">{{ t('改用 TOTP 验证') }}</button>
        </div>
        <div v-if="fallbackMethods.passkey && passkeySupported" class="settings-actions">
          <button class="secondary-button" type="button" :disabled="busy" @click="submitOldVerify('passkey')">{{ t('改用 Passkey 验证') }}</button>
        </div>
      </div>
    </div>

    <div v-else-if="!loading && pendingEmail" class="notice email-change-pending" role="status">
      <p>{{ t('第二步：待确认的新邮箱 {email}（有效期至 {expires}）', { email: pendingEmail, expires: expiresText }) }}</p>
      <p class="password-rule">{{ t('请登录新邮箱点击确认链接；确认后旧会话与游戏令牌将失效，且系统会向原邮箱发送安全变更提醒。') }}</p>
      <button class="secondary-button" type="button" :disabled="busy" @click="cancelPending">{{ t('取消更换') }}</button>
    </div>

    <p v-if="!mailEnabled" class="notice">{{ t('邮件服务尚未配置，暂时无法自助更换邮箱，请联系管理员。') }}</p>

    <form class="password-form" @submit.prevent="submit">
      <fieldset :disabled="busy || !mailEnabled">
        <input type="hidden" name="username" :value="email" autocomplete="username" />
        <label class="binding-field"><span>{{ t('当前密码') }}</span><input v-model="currentPassword" type="password" autocomplete="current-password" required /></label>
        <label class="binding-field"><span>{{ t('新绑定邮箱') }}</span><input v-model="newEmail" type="email" autocomplete="email" maxlength="254" required /></label>
        <p v-if="emailDomains.length" class="password-rule">{{ t('仅允许这些邮箱域名：') }}{{ emailDomains.join('、') }}</p>

        <div class="alt-verify-wrap">
          <button type="button" class="text-button" @click="showAltVerify = !showAltVerify; if (!showAltVerify) verifyMethod = 'old_email'">
            {{ showAltVerify ? t('收起验证方式（使用默认原邮箱验证码）') : t('原邮箱无法接收验证码？选择其他验证方式') }}
          </button>
          <div v-if="showAltVerify" class="alt-verify-panel">
            <label class="binding-field">
              <span>{{ t('原身份验证方式') }}</span>
              <select v-model="verifyMethod">
                <option value="old_email">{{ t('向原绑定邮箱发送 6 位验证码（默认）') }}</option>
                <option v-if="fallbackMethods.totp" value="totp">{{ t('验证器 TOTP / 恢复码（原邮箱不可用时）') }}</option>
                <option v-if="fallbackMethods.passkey && passkeySupported" value="passkey">{{ t('Passkey 通行密钥（原邮箱不可用时）') }}</option>
              </select>
            </label>
            <label v-if="verifyMethod === 'totp'" class="binding-field">
              <span>{{ t('TOTP 验证码或恢复码') }}</span>
              <input v-model="totpCode" autocomplete="one-time-code" maxlength="32" required />
            </label>
            <p v-if="verifyMethod === 'passkey'" class="password-rule">{{ t('提交时将唤起浏览器 Passkey 验证。') }}</p>
            <p v-if="!hasFallback" class="password-rule">{{ t('当前账号尚未配置 TOTP 或 Passkey；如原邮箱已完全无法使用，请联系站点管理员协助更换。') }}</p>
          </div>
        </div>

        <button class="primary-button" type="submit" :disabled="busy || !mailEnabled">{{ busy ? t('正在处理…') : verifyMethod === 'old_email' ? t('向原邮箱发送验证码') : t('验证身份并发送确认邮件') }}</button>
      </fieldset>
    </form>
  </section>
</template>

<style scoped>
.email-change-pending {
  display: grid;
  gap: 10px;
  justify-items: stretch;
  max-width: 560px;
  background: var(--subtle);
  border: 1px solid var(--border);
}
.old-verify-form, .fallback-box { display: grid; gap: 10px; }
.fallback-box { padding-top: 10px; border-top: 1px solid var(--border); }
.alt-verify-wrap { margin-top: 14px; display: grid; gap: 10px; justify-items: start; }
.alt-verify-panel { width: 100%; padding: 12px; border: 1px solid var(--border); border-radius: var(--radius-control); background: var(--subtle); display: grid; gap: 8px; }
</style>
