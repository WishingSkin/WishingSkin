<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppModal from './AppModal.vue'
import ModelThumbnail from './ModelThumbnail.vue'
import { confirmAction, feedbackRef, toast } from '../feedback'
import { t } from '../i18n'
import { dirtyModalConfirm } from '../unsavedGuard'
import type { LibraryRecord, TextureRecord } from '../textureTypes'

interface OutfitItem {
  id: string
  name: string
  skinRecordId: string
  skinModel: string
  skinHash: string
  skinName: string
  skinModelDefault: string
  skinAvailable: boolean
  capeRecordId: string
  capeHash: string
  capeName: string
  capeAvailable: boolean
  createdAt: number
  updatedAt: number
}

const props = defineProps<{
  csrfToken: string
  selectedCharacter?: { id: number; name: string; skinHash: string; capeHash: string; model: string }
  textures: TextureRecord[]
  wardrobe: LibraryRecord[]
}>()
const emit = defineEmits<{ applied: []; expired: [] }>()

const outfits = ref<OutfitItem[]>([])
const loading = ref(false)
const busy = ref(false)
const error = feedbackRef('error')
const editing = ref(false)
const editId = ref('')
const draftName = ref('')
const draftSkinId = ref('')
const draftSkinModel = ref('')
const draftCapeId = ref('')
const editInit = ref('')
const clearUnset = ref(false)
const outfitSnapshot = () => JSON.stringify([draftName.value.trim(), draftSkinId.value, draftSkinModel.value, draftCapeId.value])
const outfitDirty = computed(() => editing.value && outfitSnapshot() !== editInit.value)

const skinOptions = computed(() => {
  const seen = new Set<string>()
  const list: { id: string; name: string; model: string }[] = []
  for (const item of [...props.textures, ...props.wardrobe]) {
    if (item.kind !== 'skin' || seen.has(item.id)) continue
    if (item.reviewState && item.reviewState !== 'approved') continue
    seen.add(item.id)
    list.push({ id: item.id, name: item.name, model: item.model })
  }
  return list
})

const capeOptions = computed(() => {
  const seen = new Set<string>()
  const list: { id: string; name: string }[] = []
  for (const item of [...props.textures, ...props.wardrobe]) {
    if (item.kind !== 'cape' || seen.has(item.id)) continue
    if (item.reviewState && item.reviewState !== 'approved') continue
    seen.add(item.id)
    list.push({ id: item.id, name: item.name })
  }
  return list
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await fetch('/api/outfits', { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法读取装扮套装'; return }
    outfits.value = data.outfits || []
  } catch {
    error.value = '暂时无法读取装扮套装'
  } finally {
    loading.value = false
  }
}

function openCreate(prefillCurrent = false) {
  editId.value = ''
  draftName.value = prefillCurrent && props.selectedCharacter ? props.selectedCharacter.name : ''
  draftSkinId.value = ''
  draftSkinModel.value = ''
  draftCapeId.value = ''
  if (prefillCurrent && props.selectedCharacter) {
    const matchedSkin = [...props.textures, ...props.wardrobe].find(x => x.kind === 'skin' && x.fileHash === props.selectedCharacter?.skinHash)
    const matchedCape = [...props.textures, ...props.wardrobe].find(x => x.kind === 'cape' && x.fileHash === props.selectedCharacter?.capeHash)
    if (matchedSkin) {
      draftSkinId.value = matchedSkin.id
      draftSkinModel.value = props.selectedCharacter.model || ''
    }
    if (matchedCape) draftCapeId.value = matchedCape.id
  }
  editInit.value = outfitSnapshot()
  editing.value = true
}

function openEdit(item: OutfitItem) {
  editId.value = item.id
  draftName.value = item.name
  draftSkinId.value = item.skinRecordId
  draftSkinModel.value = item.skinModel
  draftCapeId.value = item.capeRecordId
  editInit.value = outfitSnapshot()
  editing.value = true
}

async function save() {
  if (busy.value || !draftName.value.trim() || (!draftSkinId.value && !draftCapeId.value)) return
  busy.value = true
  error.value = ''
  try {
    const url = editId.value ? `/api/outfits/${editId.value}` : '/api/outfits'
    const res = await fetch(url, {
      method: editId.value ? 'PATCH' : 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        name: draftName.value.trim(),
        skinRecordId: draftSkinId.value,
        skinModel: draftSkinId.value ? draftSkinModel.value : '',
        capeRecordId: draftCapeId.value,
      }),
    })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法保存装扮套装'; return }
    editing.value = false
    toast(t('装扮套装已保存。'))
    await load()
  } catch {
    error.value = '暂时无法保存装扮套装'
  } finally {
    busy.value = false
  }
}

async function remove(item: OutfitItem) {
  if (busy.value) return
  if (!await confirmAction({ title: t('删除套装'), message: `${item.name}?`, danger: true })) return
  busy.value = true
  try {
    const res = await fetch(`/api/outfits/${item.id}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (res.status === 401) { emit('expired'); return }
    if (!res.ok) { error.value = '暂时无法删除装扮套装'; return }
    toast(t('装扮套装已删除。'))
    await load()
  } finally {
    busy.value = false
  }
}

async function apply(item: OutfitItem) {
  if (busy.value || !props.selectedCharacter) return
  busy.value = true
  error.value = ''
  try {
    const res = await fetch(`/api/outfits/${item.id}/apply`, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({ characterId: props.selectedCharacter.id, clearUnset: clearUnset.value }),
    })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法应用装扮套装'; return }
    toast(t('已将套装应用到角色。'))
    emit('applied')
  } finally {
    busy.value = false
  }
}

onMounted(() => { void load() })
</script>

<template>
  <section class="panel outfits-panel" :aria-label="t('装扮套装')">
    <div class="panel-title">
      <h2>{{ t('装扮套装') }}</h2>
      <div class="outfits-head-actions">
        <button v-if="selectedCharacter && (selectedCharacter.skinHash || selectedCharacter.capeHash)" type="button" class="text-button" :disabled="busy" @click="openCreate(true)">{{ t('保存当前外观为套装') }}</button>
        <button type="button" class="secondary-button" :disabled="busy" @click="openCreate(false)">{{ t('新建套装') }}</button>
      </div>
    </div>
    <p v-if="error" class="form-error" role="alert">{{ t(error) }}</p>
    <p v-if="loading" class="password-rule">{{ t('正在加载…') }}</p>
    <p v-else-if="!outfits.length" class="password-rule">{{ t('暂未保存装扮套装。') }}</p>
    <template v-else>
      <label class="visibility-choice outfits-clear-toggle">
        <input v-model="clearUnset" type="checkbox" />
        <span><small>{{ t('同时清空未包含部位') }}</small></span>
      </label>
      <div class="outfits-grid">
        <article v-for="item in outfits" :key="item.id" class="outfit-card">
          <ModelThumbnail
            class="outfit-thumb"
            :name="item.name"
            :model="item.skinModel || item.skinModelDefault || 'default'"
            :skin-hash="item.skinAvailable ? item.skinHash : ''"
            :cape-hash="item.capeAvailable ? item.capeHash : ''"
          />
          <div class="outfit-meta">
            <strong>{{ item.name }}</strong>
            <small v-if="item.skinRecordId && !item.skinAvailable" class="form-error">{{ t('皮肤已失效') }}</small>
            <small v-if="item.capeRecordId && !item.capeAvailable" class="form-error">{{ t('披风已失效') }}</small>
          </div>
          <div class="outfit-actions">
            <button type="button" class="primary-button" :disabled="busy || !selectedCharacter || (!!item.skinRecordId && !item.skinAvailable) || (!!item.capeRecordId && !item.capeAvailable)" @click="apply(item)">
              {{ selectedCharacter ? t('一键穿戴') : t('请先选择角色') }}
            </button>
            <button type="button" class="text-button" :disabled="busy" @click="openEdit(item)">{{ t('编辑套装') }}</button>
            <button type="button" class="text-button danger-text" :disabled="busy" @click="remove(item)">{{ t('删除套装') }}</button>
          </div>
        </article>
      </div>
    </template>

    <AppModal v-if="editing" :title="t(editId ? '编辑套装' : '新建套装')" :busy="busy" :confirm-close="outfitDirty ? dirtyModalConfirm : false" @close="editing = false">
      <form class="outfit-form" @submit.prevent="save">
        <label class="binding-field"><span>{{ t('套装名称') }}</span><input v-model="draftName" maxlength="80" required :disabled="busy" /></label>
        <label class="binding-field">
          <span>{{ t('皮肤（可选）') }}</span>
          <select v-model="draftSkinId" :disabled="busy">
            <option value="">{{ t('暂不选择') }}</option>
            <option v-for="s in skinOptions" :key="s.id" :value="s.id">{{ s.name }}</option>
          </select>
        </label>
        <label v-if="draftSkinId" class="binding-field">
          <span>{{ t('手臂模型覆盖') }}</span>
          <select v-model="draftSkinModel" :disabled="busy">
            <option value="">{{ t('跟随材质') }}</option>
            <option value="default">{{ t('标准手臂') }}</option>
            <option value="slim">{{ t('纤细手臂') }}</option>
          </select>
        </label>
        <label class="binding-field">
          <span>{{ t('披风（可选）') }}</span>
          <select v-model="draftCapeId" :disabled="busy">
            <option value="">{{ t('暂不选择') }}</option>
            <option v-for="c in capeOptions" :key="c.id" :value="c.id">{{ c.name }}</option>
          </select>
        </label>
        <div class="modal-actions">
          <button type="button" class="secondary-button" :disabled="busy" @click="editing = false">{{ t('取消') }}</button>
          <button type="submit" class="primary-button" :disabled="busy || !draftName.trim() || (!draftSkinId && !draftCapeId)">{{ t('保存套装') }}</button>
        </div>
      </form>
    </AppModal>
  </section>
</template>
