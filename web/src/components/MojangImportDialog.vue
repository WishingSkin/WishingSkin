<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import AppModal from './AppModal.vue'
import CopyButton from './CopyButton.vue'
import { modelThumbnailFromDataUrl } from './previewModel'
import { toast } from '../feedback'
import { t } from '../i18n'
import { dirtyModalConfirm } from '../unsavedGuard'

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
const error = ref('')
const lookup = ref<LookupResult | null>(null)
const skinPreviewUrl = ref('')
const capePreviewUrl = ref('')
const importSkin = ref(true)
const importCape = ref(false)
const skinName = ref('')
const capeName = ref('')
const defaultSkinName = ref('')
const defaultCapeName = ref('')
const isPublic = ref(false)
const applyCharacterId = ref('')
let previewController: AbortController | undefined

const mojangDirty = computed(() => Boolean(lookup.value && (
  skinName.value.trim() !== defaultSkinName.value ||
  capeName.value.trim() !== defaultCapeName.value ||
  isPublic.value ||
  applyCharacterId.value !== ''
)))

function abortPreviews() {
  previewController?.abort()
  previewController = undefined
}

async function buildPreviews(res: LookupResult) {
  abortPreviews()
  skinPreviewUrl.value = ''
  capePreviewUrl.value = ''
  const controller = new AbortController()
  previewController = controller
  const model = res.skinModel === 'slim' ? 'slim' : 'default'
  const tasks: Promise<void>[] = []
  if (res.hasSkin && res.skinBase64) {
    const rawSkin = 'data:image/png;base64,' + res.skinBase64
    skinPreviewUrl.value = rawSkin
    tasks.push(
      modelThumbnailFromDataUrl(rawSkin, '', model, controller.signal)
        .then(url => { if (!controller.signal.aborted) skinPreviewUrl.value = url })
        .catch(() => { /* Keep pixelated PNG fallback if WebGL is unavailable. */ }),
    )
  }
  if (res.hasCape && res.capeBase64) {
    const rawCape = 'data:image/png;base64,' + res.capeBase64
    capePreviewUrl.value = rawCape
    tasks.push(
      modelThumbnailFromDataUrl('', rawCape, 'default', controller.signal)
        .then(url => { if (!controller.signal.aborted) capePreviewUrl.value = url })
        .catch(() => { /* Keep pixelated PNG fallback if WebGL is unavailable. */ }),
    )
  }
  await Promise.allSettled(tasks)
}

async function doLookup() {
  const name = username.value.trim()
  if (!name || looking.value || importing.value) return
  abortPreviews()
  looking.value = true
  error.value = ''
  lookup.value = null
  skinPreviewUrl.value = ''
  capePreviewUrl.value = ''
  try {
    const res = await fetch(`/api/mojang/lookup?${new URLSearchParams({ name })}`, { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法查询该正版玩家的材质，请稍后重试'; return }
    const parsed = data as LookupResult
    lookup.value = parsed
    importSkin.value = Boolean(parsed.hasSkin)
    importCape.value = Boolean(parsed.hasCape)
    defaultSkinName.value = parsed.name ? `${parsed.name} 皮肤` : ''
    defaultCapeName.value = parsed.name ? `${parsed.name} 披风` : ''
    skinName.value = defaultSkinName.value
    capeName.value = defaultCapeName.value
    isPublic.value = false
    applyCharacterId.value = ''
    void buildPreviews(parsed)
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
    const data = await res.json().catch(() => ({})) as {
      error?: string
      code?: string
      appliedCharacterId?: string
      application?: {
        requested?: boolean
        applied?: boolean
        characterId?: string
        reason?: string
      }
    }
    if (!res.ok) {
      error.value = data.code === 'texture_account_capacity'
        ? '已达到当前账号的材质存储上限，请先清理不需要的旧材质后再上传。'
        : data.code === 'texture_site_capacity'
          ? '站点材质存储空间已满，请联系管理员扩容或清理。'
          : (data.error || '导入失败，请稍后重试')
      return
    }
    const requestedApply = Boolean(applyCharacterId.value)
    const app = data.application
    const applied = app
      ? Boolean(app.applied)
      : Boolean(data.appliedCharacterId && data.appliedCharacterId !== '0')
    const reason = app?.reason || (!applied && requestedApply && props.reviewUploads ? 'review_pending' : '')
    if (app?.requested ?? requestedApply) {
      if (applied) {
        toast(t('正版材质已导入并穿戴到所选角色。'))
      } else if (reason === 'review_pending') {
        toast(t('正版材质已导入，因站点开启上传审核，审核通过后方可穿戴。'))
      } else if (reason === 'character_not_found') {
        toast(t('正版材质已导入，但所选角色不存在或已删除，未能自动穿戴。'))
      } else {
        toast(t('正版材质已导入，但自动穿戴到角色失败，请稍后在角色管理中手动穿戴。'))
      }
    } else {
      toast(t('正版材质已导入。'))
    }
    emit('imported')
    emit('close')
  } catch {
    error.value = '网络异常，请稍后重试。'
  } finally {
    importing.value = false
  }
}

onBeforeUnmount(() => { abortPreviews() })
</script>

<template>
  <AppModal :title="t('从正版玩家名导入皮肤/披风')" :busy="looking || importing" :confirm-close="mojangDirty ? dirtyModalConfirm : false" @close="emit('close')">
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
          <span class="mojang-uuid-row">
            <code>{{ lookup.uuid }}</code>
            <CopyButton :text="lookup.uuid" :label="t('复制 UUID')" />
          </span>
          <span class="notice-current-badge">{{ lookup.skinModel === 'slim' ? t('纤细手臂') : t('标准手臂') }}</span>
        </div>
        <div class="mojang-preview-grid">
          <div class="mojang-preview-card">
            <div class="mojang-preview-stage checkerboard">
              <img v-if="lookup.hasSkin && skinPreviewUrl" class="pixelated-img" :src="skinPreviewUrl" :alt="lookup.name" />
              <span v-else class="mojang-empty">{{ t('该玩家未设置自定义皮肤') }}</span>
            </div>
            <label v-if="lookup.hasSkin" class="visibility-choice">
              <input v-model="importSkin" type="checkbox" :disabled="importing" />
              <span><strong>{{ t('导入皮肤') }}</strong></span>
            </label>
            <label v-if="lookup.hasSkin && importSkin" class="binding-field">
              <span>{{ t('皮肤名称') }}</span>
              <input v-model="skinName" maxlength="255" :placeholder="t('皮肤名称')" :disabled="importing" />
            </label>
          </div>
          <div class="mojang-preview-card">
            <div class="mojang-preview-stage checkerboard">
              <img v-if="lookup.hasCape && capePreviewUrl" class="pixelated-img" :src="capePreviewUrl" :alt="lookup.name" />
              <span v-else class="mojang-empty">{{ t('该玩家未装备披风') }}</span>
            </div>
            <label v-if="lookup.hasCape" class="visibility-choice">
              <input v-model="importCape" type="checkbox" :disabled="importing" />
              <span><strong>{{ t('导入披风') }}</strong></span>
            </label>
            <label v-if="lookup.hasCape && importCape" class="binding-field">
              <span>{{ t('披风名称') }}</span>
              <input v-model="capeName" maxlength="255" :placeholder="t('披风名称')" :disabled="importing" />
            </label>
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
        <div class="modal-actions">
          <button type="button" class="secondary-button" :disabled="importing" @click="emit('close')">{{ t('取消') }}</button>
          <button type="submit" class="primary-button" :disabled="importing || (!importSkin && !importCape)">
            {{ t(importing ? '正在导入…' : '开始导入') }}
          </button>
        </div>
      </form>
    </div>
  </AppModal>
</template>
