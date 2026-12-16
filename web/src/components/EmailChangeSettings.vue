<script setup lang="ts">
import { feedbackRef } from '../feedback'
import { computed, onMounted, ref } from 'vue'
import { locale, t } from '../i18n'

const props = defineProps<{
  csrfToken: string
  email: string
  mailEnabled: boolean
  emailDomains: string[]
}>()
const emit = defineEmits<{ expired: [] }>()

const pendingEmail = ref('')
const expiresAt = ref(0)
const currentPassword = ref('')
const newEmail = ref('')
const loading = ref(true)
const busy = ref(false)
const error = feedbackRef('error')
const message = feedbackRef('success')

const expiresText = computed(() => {
  if (!expiresAt.value) return ''
  return new Intl.DateTimeFormat(locale.value === 'en' ? 'en-US' : 'zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(expiresAt.value * 1000))
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const response = await fetch('/api/account/email-change', { credentials: 'same-origin' })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({})) as { pendingEmail?: string; expiresAt?: number; error?: string }
    if (!response.ok) { error.value = data.error || '暂时无法读取更换邮箱状态'; return }
    pendingEmail.value = data.pendingEmail || ''
    expiresAt.value = typeof data.expiresAt === 'number' ? data.expiresAt : 0
  } catch {
    error.value = '暂时无法读取更换邮箱状态'
  } finally {
    loading.value = false
  }
}

async function submit() {
  if (busy.value || !props.mailEnabled) return
  const target = newEmail.value.trim()
  if (!target) { error.value = '新邮箱格式无效'; return }
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const response = await fetch('/api/account/email-change', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ currentPassword: currentPassword.value, newEmail: target }),
    })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({})) as { message?: string; pendingEmail?: string; expiresAt?: number; error?: string }
    if (!response.ok) { error.value = data.error || '暂时无法发送更换邮箱确认邮件'; return }
    pendingEmail.value = data.pendingEmail || target
    expiresAt.value = typeof data.expiresAt === 'number' ? data.expiresAt : 0
    currentPassword.value = ''
    newEmail.value = ''
    message.value = data.message || '确认邮件已提交发送到新邮箱，请在 30 分钟内查收并完成确认。'
  } catch {
    error.value = '无法确认操作结果，请检查新邮箱或稍后重试。'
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
    expiresAt.value = 0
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
    <p>{{ t('向新邮箱发送确认链接并在 30 分钟内完成确认。更换后所有网页会话与游戏令牌都将失效，需用新邮箱重新登录。') }}</p>
    <p class="password-rule">{{ t('当前绑定邮箱：{email}', { email }) }}</p>
    <div v-if="!loading && pendingEmail" class="notice email-change-pending" role="status">
      <p>{{ t('待确认的新邮箱：{email}（有效期至 {expires}）', { email: pendingEmail, expires: expiresText }) }}</p>
      <button class="secondary-button" type="button" :disabled="busy" @click="cancelPending">{{ t('取消更换') }}</button>
    </div>
    <p v-if="!mailEnabled" class="notice">{{ t('邮件服务尚未配置，暂时无法自助更换邮箱，请联系管理员。') }}</p>
    <form class="password-form" @submit.prevent="submit">
      <fieldset :disabled="busy || !mailEnabled">
        <input type="hidden" name="username" :value="email" autocomplete="username" />
        <label class="binding-field"><span>{{ t('当前密码') }}</span><input v-model="currentPassword" type="password" autocomplete="current-password" required /></label>
        <label class="binding-field"><span>{{ t('新绑定邮箱') }}</span><input v-model="newEmail" type="email" autocomplete="email" maxlength="254" required /></label>
        <p v-if="emailDomains.length" class="password-rule">{{ t('仅允许这些邮箱域名：') }}{{ emailDomains.join('、') }}</p>
        <button class="primary-button" type="submit" :disabled="busy || !mailEnabled">{{ busy ? t('正在发送…') : t('发送确认邮件') }}</button>
      </fieldset>
    </form>
  </section>
</template>

<style scoped>
.email-change-pending {
  display: grid;
  gap: 10px;
  justify-items: start;
  max-width: 520px;
  background: var(--subtle);
  border: 1px solid var(--border);
}
</style>
