<script setup lang="ts">
import { ref } from 'vue'
import AppModal from './AppModal.vue'
import { feedbackRef, toast } from '../feedback'
import { t } from '../i18n'

const props = defineProps<{
  csrfToken: string
  characters: { id: number; name: string }[]
  uploadCost: number
  pointsEnabled: boolean
  reviewUploads: boolean
}>()
const emit = defineEmits<{ close: []; imported: []; expired: [] }>()

interface LookupResult {
  uuid: string
  name: string
  hasSkin: boolean
  skinModel: string
  skinBase64?: string
  hasCape: boolean
  capeBase64?: string
}

const username = ref('')
const looking = ref(false)
const importing = ref(false)
const error = feedbackRef('error')
const lookup = ref<LookupResult | null>(null)
const importSkin = ref(true)
const importCape = ref(false)
const skinName = ref('')
const capeName = ref('')
const isPublic = ref(false)
const applyCharacterId = ref('')

async function doLookup() {
  const name = username.value.trim()
  if (!name || looking.value || importing.value) return
  looking.value = true
  error.value = ''
  lookup.value = null
  try {
    const res = await fetch(`/api/mojang/lookup?${new URLSearchParams({ name })}`, { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法查询该正版玩家的材质，请稍后重试'; return }
    lookup.value = data as LookupResult
    importSkin.value = Boolean(lookup.value.hasSkin)
    importCape.value = Boolean(lookup.value.hasCape)
    skinName.value = lookup.value.name ? `${lookup.value.name} 皮肤` : ''
    capeName.value = lookup.value.name ? `${lookup.value.name} 披风` : ''
  } catch {
    error.value = '网络异常，请稍后重试。'
  } finally {
    looking.value = false
  }
}

async function doImport() {
  if (!lookup.value || importing.value || (!importSkin.value && !importCape.value)) return
  importing.value = true
  error.value = ''
  try {
    const res = await fetch('/api/mojang/import', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        username: lookup.value.name,
        importSkin: importSkin.value && lookup.value.hasSkin,
        importCape: importCape.value && lookup.value.hasCape,
        skinName: skinName.value.trim(),
        capeName: capeName.value.trim(),
        isPublic: isPublic.value,
        applyCharacterId: applyCharacterId.value ? Number(applyCharacterId.value) : 0,
        expectedCost: props.pointsEnabled ? props.uploadCost : 0,
      }),
    })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '导入失败，请稍后重试'; return }
    toast(t('正版材质已导入。'))
    emit('imported')
    emit('close')
  } catch {
    error.value = '网络异常，请稍后重试。'
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <AppModal :title="t('从正版玩家名导入皮肤/披风')" :busy="looking || importing" @close="emit('close')">
    <div class="mojang-import-dialog">
      <form class="inline-form" @submit.prevent="doLookup">
        <label for="mojang-username">{{ t('Minecraft 正版玩家名') }}</label>
        <div class="inline-controls">
          <input
            id="mojang-username"
            v-model="username"
            maxlength="16"
            pattern="[A-Za-z0-9_]{3,16}"
            required
            placeholder="Notch"
            :disabled="looking || importing"
          />
          <button type="submit" class="secondary-button" :disabled="looking || importing || !username.trim()">
            {{ t(looking ? '正在查询…' : '查询正版材质') }}
          </button>
        </div>
      </form>

      <div v-if="error" class="notice error" role="alert">{{ t(error) }}</div>

      <form v-if="lookup" class="mojang-preview-form" @submit.prevent="doImport">
        <div class="mojang-player-meta">
          <strong>{{ lookup.name }}</strong>
          <code>{{ lookup.uuid }}</code>
          <span>{{ lookup.skinModel === 'slim' ? t('纤细手臂') : t('标准手臂') }}</span>
        </div>
        <div class="mojang-preview-grid">
          <div class="mojang-preview-card">
            <img v-if="lookup.hasSkin && lookup.skinBase64" class="pixelated-img" :src="'data:image/png;base64,' + lookup.skinBase64" :alt="lookup.name" width="96" height="96" />
            <span v-else class="mojang-empty">{{ t('该玩家未设置自定义皮肤') }}</span>
            <label v-if="lookup.hasSkin" class="visibility-choice">
              <input v-model="importSkin" type="checkbox" :disabled="importing" />
              <span><strong>{{ t('导入皮肤') }}</strong></span>
            </label>
            <input v-if="lookup.hasSkin && importSkin" v-model="skinName" maxlength="255" :placeholder="t('皮肤名称')" :disabled="importing" />
          </div>
          <div class="mojang-preview-card">
            <img v-if="lookup.hasCape && lookup.capeBase64" class="pixelated-img" :src="'data:image/png;base64,' + lookup.capeBase64" :alt="lookup.name" width="96" height="48" />
            <span v-else class="mojang-empty">{{ t('该玩家未装备披风') }}</span>
            <label v-if="lookup.hasCape" class="visibility-choice">
              <input v-model="importCape" type="checkbox" :disabled="importing" />
              <span><strong>{{ t('导入披风') }}</strong></span>
            </label>
            <input v-if="lookup.hasCape && importCape" v-model="capeName" maxlength="255" :placeholder="t('披风名称')" :disabled="importing" />
          </div>
        </div>
        <label class="visibility-choice">
          <input v-model="isPublic" type="checkbox" :disabled="importing" />
          <span><strong>{{ t('公开这份材质') }}</strong></span>
        </label>
        <label v-if="characters.length" class="binding-field">
          <span>{{ t('导入后立即穿戴到角色') }}</span>
          <select v-model="applyCharacterId" :disabled="importing">
            <option value="">{{ t('暂不穿戴') }}</option>
            <option v-for="ch in characters" :key="ch.id" :value="String(ch.id)">{{ ch.name }}</option>
          </select>
        </label>
        <p v-if="reviewUploads" class="password-rule">{{ t('本站已开启上传审核，审核通过后方可穿戴和下载。') }}</p>
        <p v-if="pointsEnabled" class="point-fee">{{ t('每次上传需 {cost} 积分，包括相同图片的新记录；失败不扣费。', { cost: uploadCost }) }}</p>
        <div class="admin-actions">
          <button type="submit" class="primary-button" :disabled="importing || (!importSkin && !importCape)">
            {{ t(importing ? '正在导入…' : '开始导入') }}
          </button>
          <button type="button" class="secondary-button" :disabled="importing" @click="emit('close')">{{ t('取消') }}</button>
        </div>
      </form>
    </div>
  </AppModal>
</template>
