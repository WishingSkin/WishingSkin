<script setup lang="ts">
import { ref } from 'vue'
import { feedbackRef } from '../feedback'
import { t } from '../i18n'

const props = defineProps<{ csrfToken: string }>()
const emit = defineEmits<{ dismissed: []; goSecurity: []; expired: [] }>()

const busy = ref(false)
const error = feedbackRef('error')

async function dismiss() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const r = await fetch('/api/account/security/onboarding/dismiss', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({}),
    })
    if (r.status === 401) { emit('expired'); return }
    if (!r.ok) {
      const data = await r.json().catch(() => ({}))
      error.value = data.error || '暂时无法保存设置'
      return
    }
    emit('dismissed')
  } catch {
    error.value = '暂时无法保存设置'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="panel onboarding-banner" role="region" :aria-label="t('可选账号安全引导')">
    <div class="onboarding-copy">
      <strong>{{ t('欢迎加入！是否需要开启额外的账号登录保护？') }}</strong>
      <p>{{ t('Passkey 通行密钥与 TOTP 双重验证 (2FA) 均为可选项：开启后可防盗号，或绑定 Passkey 体验无密码登录；也可随时关闭此提示并在「个人资料与安全」中配置。') }}</p>
    </div>
    <div class="settings-actions">
      <button type="button" class="primary-button" :disabled="busy" @click="emit('goSecurity')">{{ t('前往配置安全选项') }}</button>
      <button type="button" class="secondary-button" :disabled="busy" @click="dismiss">{{ t('暂不启用') }}</button>
    </div>
  </section>
</template>

<style scoped>
.onboarding-banner { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 16px; padding: 16px 20px; margin-bottom: 20px; border-color: var(--accent); background: color-mix(in srgb, var(--accent-soft) 45%, var(--panel)); }
.onboarding-copy { display: grid; gap: 4px; flex: 1; min-width: 240px; }
.onboarding-copy p { font-size: var(--font-small); color: var(--muted); line-height: 1.7; }
</style>
