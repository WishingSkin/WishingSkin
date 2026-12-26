<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppModal from './AppModal.vue'
import ModelThumbnail from './ModelThumbnail.vue'
import { confirmAction, feedbackRef, toast } from '../feedback'
import { t } from '../i18n'
import type { LibraryRecord } from '../textureTypes'
import { dirtyModalConfirm } from '../unsavedGuard'

interface CollectionItemPreview {
  id: string
  name: string
  kind: string
  model: string
  fileHash: string
}

interface AdminCollection {
  id: string
  slug: string
  title: string
  description: string
  coverRecordId: string
  isFeatured: boolean
  sortOrder: number
  itemCount: number
  recordIds: string[]
  items?: CollectionItemPreview[]
}

const props = defineProps<{ csrfToken: string }>()
const emit = defineEmits<{ expired: []; updated: [] }>()

const items = ref<AdminCollection[]>([])
const loading = ref(false)
const busy = ref(false)
const error = feedbackRef('error')
const editing = ref(false)
const editId = ref('')
const slug = ref('')
const title = ref('')
const description = ref('')
const coverRecordId = ref('')
const isFeatured = ref(true)
const sortOrder = ref(0)
const selectedItems = ref<CollectionItemPreview[]>([])
const recordIdsText = ref('')
const editInit = ref('')
const pickerQuery = ref('')
const pickerResults = ref<LibraryRecord[]>([])
const pickerLoading = ref(false)
const previewCache = new Map<string, CollectionItemPreview>()

const selectedIdSet = computed(() => new Set(selectedItems.value.map(x => x.id)))
const collectionSnapshot = () => JSON.stringify([
  slug.value.trim(),
  title.value.trim(),
  description.value.trim(),
  coverRecordId.value.trim(),
  isFeatured.value,
  Number(sortOrder.value) || 0,
  selectedItems.value.map(x => x.id),
])
const collectionDirty = computed(() => editing.value && collectionSnapshot() !== editInit.value)

function syncTextFromSelected() {
  recordIdsText.value = selectedItems.value.map(x => x.id).join('\n')
}

function syncSelectedFromText() {
  const seen = new Set<string>()
  const next: CollectionItemPreview[] = []
  for (const raw of recordIdsText.value.split(/[\s,;]+/)) {
    const id = raw.trim()
    if (!id || seen.has(id)) continue
    seen.add(id)
    next.push(previewCache.get(id) || { id, name: id.slice(0, 8), kind: '', model: '', fileHash: '' })
  }
  selectedItems.value = next
  if (coverRecordId.value && !seen.has(coverRecordId.value)) {
    coverRecordId.value = next[0]?.id || ''
  }
}

function rememberPreview(item: CollectionItemPreview) {
  previewCache.set(item.id, item)
}

async function searchLibrary() {
  pickerLoading.value = true
  try {
    const params = new URLSearchParams({ q: pickerQuery.value.trim(), page: '1', pageSize: '12', sort: 'newest' })
    const res = await fetch(`/api/library?${params}`, { credentials: 'same-origin' })
    if (!res.ok) return
    const data = await res.json() as { textures?: LibraryRecord[] }
    pickerResults.value = data.textures || []
    for (const tex of pickerResults.value) {
      rememberPreview({ id: tex.id, name: tex.name, kind: tex.kind, model: tex.model, fileHash: tex.fileHash })
    }
  } catch {
    // Keep manual editing usable even if picker search fails.
  } finally {
    pickerLoading.value = false
  }
}

function addFromPicker(tex: LibraryRecord) {
  if (selectedIdSet.value.has(tex.id)) return
  if (selectedItems.value.length >= 100) { error.value = '单个合集最多包含 100 个材质'; return }
  const preview: CollectionItemPreview = { id: tex.id, name: tex.name, kind: tex.kind, model: tex.model, fileHash: tex.fileHash }
  rememberPreview(preview)
  selectedItems.value = [...selectedItems.value, preview]
  if (!coverRecordId.value) coverRecordId.value = tex.id
  syncTextFromSelected()
}

function moveSelectedItem(index: number, offset: number) {
  const nextIdx = index + offset
  if (nextIdx < 0 || nextIdx >= selectedItems.value.length) return
  const list = [...selectedItems.value]
  const [item] = list.splice(index, 1)
  list.splice(nextIdx, 0, item!)
  selectedItems.value = list
  syncTextFromSelected()
}

function removeSelectedItem(id: string) {
  selectedItems.value = selectedItems.value.filter(x => x.id !== id)
  if (coverRecordId.value === id) coverRecordId.value = selectedItems.value[0]?.id || ''
  syncTextFromSelected()
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await fetch('/api/admin/collections', { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法读取合集列表'; return }
    items.value = data.collections || []
    for (const col of items.value) {
      for (const p of col.items || []) rememberPreview(p)
    }
  } catch {
    error.value = '暂时无法读取合集列表'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editId.value = ''
  slug.value = ''
  title.value = ''
  description.value = ''
  coverRecordId.value = ''
  isFeatured.value = true
  sortOrder.value = 0
  selectedItems.value = []
  syncTextFromSelected()
  pickerQuery.value = ''
  editInit.value = collectionSnapshot()
  editing.value = true
  void searchLibrary()
}

function openEdit(col: AdminCollection) {
  editId.value = col.id
  slug.value = col.slug
  title.value = col.title
  description.value = col.description
  coverRecordId.value = col.coverRecordId
  isFeatured.value = col.isFeatured
  sortOrder.value = col.sortOrder
  const previews = col.items?.length
    ? col.items.map(p => ({ ...p }))
    : (col.recordIds || []).map(id => previewCache.get(id) || { id, name: id.slice(0, 8), kind: '', model: '', fileHash: '' })
  for (const p of previews) rememberPreview(p)
  selectedItems.value = previews
  syncTextFromSelected()
  pickerQuery.value = ''
  editInit.value = collectionSnapshot()
  editing.value = true
  void searchLibrary()
}

async function save() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const recordIds = selectedItems.value.map(x => x.id)
    const url = editId.value ? `/api/admin/collections/${editId.value}` : '/api/admin/collections'
    const res = await fetch(url, {
      method: editId.value ? 'PATCH' : 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify({
        slug: slug.value.trim(),
        title: title.value.trim(),
        description: description.value.trim(),
        coverRecordId: coverRecordId.value.trim(),
        isFeatured: isFeatured.value,
        sortOrder: Number(sortOrder.value) || 0,
        recordIds,
      }),
    })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法保存合集'; return }
    editing.value = false
    toast(t('合集已保存。'))
    emit('updated')
    await load()
  } finally {
    busy.value = false
  }
}

async function remove(col: AdminCollection) {
  if (busy.value) return
  if (!await confirmAction({ title: t('删除合集'), message: `${col.title} (${col.slug})?`, danger: true })) return
  busy.value = true
  try {
    const res = await fetch(`/api/admin/collections/${col.id}`, {
      method: 'DELETE',
      credentials: 'same-origin',
      headers: { 'X-CSRF-Token': props.csrfToken },
    })
    if (res.status === 401) { emit('expired'); return }
    if (!res.ok) { error.value = '暂时无法删除合集'; return }
    toast(t('合集已删除。'))
    emit('updated')
    await load()
  } finally {
    busy.value = false
  }
}

onMounted(() => { void load() })
</script>

<template>
  <section class="panel admin-collections-panel" :aria-label="t('合集管理')">
    <div class="panel-title">
      <h2>{{ t('合集管理') }}</h2>
      <button type="button" class="primary-button" :disabled="busy" @click="openCreate">{{ t('新建合集') }}</button>
    </div>
    <p v-if="error" class="form-error" role="alert">{{ t(error) }}</p>
    <p v-if="loading" class="password-rule">{{ t('正在加载…') }}</p>
    <p v-else-if="!items.length" class="password-rule">{{ t('暂无精选合集') }}</p>
    <div v-else class="admin-list">
      <article v-for="col in items" :key="col.id" class="admin-user">
        <div class="admin-user-copy">
          <h2>{{ col.title }} <small>/collections/{{ col.slug }}</small></h2>
          <p v-if="col.description">{{ col.description }}</p>
          <div class="admin-status">
            <span v-if="col.isFeatured">{{ t('设为精选') }}</span>
            <span>{{ t('共 {count} 份材质', { count: col.itemCount }) }}</span>
          </div>
        </div>
        <div class="admin-actions">
          <button type="button" class="secondary-button" :disabled="busy" @click="openEdit(col)">{{ t('编辑合集') }}</button>
          <button type="button" class="danger-button" :disabled="busy" @click="remove(col)">{{ t('删除合集') }}</button>
        </div>
      </article>
    </div>

    <AppModal v-if="editing" :title="t(editId ? '编辑合集' : '新建合集')" wide :busy="busy" :confirm-close="collectionDirty ? dirtyModalConfirm : false" @close="editing = false">
      <form class="admin-manage-section" @submit.prevent="save">
        <div class="admin-manage-fields">
          <label class="binding-field"><span>{{ t('合集标识（slug）') }}</span><input v-model="slug" pattern="[a-z0-9]+(?:-[a-z0-9]+)*" maxlength="64" required placeholder="winter-2026" :disabled="busy" /></label>
          <label class="binding-field"><span>{{ t('排序权重') }}</span><input v-model.number="sortOrder" type="number" step="1" :disabled="busy" /></label>
        </div>
        <label class="binding-field"><span>{{ t('合集标题') }}</span><input v-model="title" maxlength="120" required :disabled="busy" /></label>
        <label class="binding-field"><span>{{ t('合集简介') }}</span><textarea v-model="description" rows="2" maxlength="500" :disabled="busy"></textarea></label>
        <label class="visibility-choice"><input v-model="isFeatured" type="checkbox" :disabled="busy" /><span><strong>{{ t('设为精选') }}</strong></span></label>

        <div class="collection-picker-section">
          <h3>{{ t('已选材质') }} ({{ selectedItems.length }} / 100)</h3>
          <p v-if="!selectedItems.length" class="password-rule">{{ t('尚未选择材质，请在下方搜索公开库添加。') }}</p>
          <div v-else class="collection-selected-list">
            <div v-for="(item, idx) in selectedItems" :key="item.id" class="collection-selected-row">
              <ModelThumbnail
                v-if="item.fileHash"
                class="collection-picker-thumb"
                :name="item.name || item.id"
                :model="item.kind === 'skin' ? (item.model || 'default') : 'default'"
                :skin-hash="item.kind === 'skin' ? item.fileHash : ''"
                :cape-hash="item.kind === 'cape' ? item.fileHash : ''"
              />
              <div class="collection-selected-meta">
                <strong>{{ item.name || item.id }}</strong>
                <small>{{ item.id.slice(0, 12) }}<template v-if="coverRecordId === item.id"> · {{ t('当前封面') }}</template></small>
              </div>
              <div class="collection-selected-actions">
                <button type="button" class="text-button" :disabled="busy || coverRecordId === item.id" @click="coverRecordId = item.id">{{ coverRecordId === item.id ? t('当前封面') : t('设为封面') }}</button>
                <button type="button" class="text-button" :disabled="busy || idx === 0" @click="moveSelectedItem(idx, -1)">{{ t('上移') }}</button>
                <button type="button" class="text-button" :disabled="busy || idx === selectedItems.length - 1" @click="moveSelectedItem(idx, 1)">{{ t('下移') }}</button>
                <button type="button" class="text-button danger-text" :disabled="busy" @click="removeSelectedItem(item.id)">{{ t('移除') }}</button>
              </div>
            </div>
          </div>
        </div>

        <div class="collection-picker-section">
          <h3>{{ t('从公开库搜索添加') }}</h3>
          <div class="inline-controls">
            <input v-model="pickerQuery" maxlength="100" :placeholder="t('搜索公开材质名称…')" :disabled="busy" @keydown.enter.prevent="searchLibrary" />
            <button type="button" class="secondary-button" :disabled="busy || pickerLoading" @click="searchLibrary">{{ pickerLoading ? t('正在加载…') : t('搜索') }}</button>
          </div>
          <div v-if="pickerResults.length" class="collection-picker-grid">
            <div v-for="tex in pickerResults" :key="tex.id" class="collection-picker-card">
              <ModelThumbnail
                class="collection-picker-thumb"
                :name="tex.name"
                :model="tex.kind === 'skin' ? tex.model : 'default'"
                :skin-hash="tex.kind === 'skin' ? tex.fileHash : ''"
                :cape-hash="tex.kind === 'cape' ? tex.fileHash : ''"
              />
              <div class="collection-picker-card-copy">
                <strong>{{ tex.name }}</strong>
                <small>{{ tex.kind === 'skin' ? t('皮肤') : t('披风') }}</small>
              </div>
              <button type="button" class="secondary-button" :disabled="busy || selectedIdSet.has(tex.id)" @click="addFromPicker(tex)">
                {{ selectedIdSet.has(tex.id) ? t('已在合集') : t('添加') }}
              </button>
            </div>
          </div>
        </div>

        <details class="texture-sources collection-manual-ids">
          <summary>{{ t('手动编辑材质编号（高级）') }}</summary>
          <div class="collection-manual-body">
            <label class="binding-field"><span>{{ t('封面材质编号（可选）') }}</span><input v-model="coverRecordId" maxlength="32" :disabled="busy" /></label>
            <label class="binding-field"><span>{{ t('包含材质编号（每行或逗号分隔）') }}</span><textarea v-model="recordIdsText" rows="3" :disabled="busy" @change="syncSelectedFromText"></textarea></label>
          </div>
        </details>

        <div class="modal-actions">
          <button type="button" class="secondary-button" :disabled="busy" @click="editing = false">{{ t('取消') }}</button>
          <button type="submit" class="primary-button" :disabled="busy">{{ t('保存合集') }}</button>
        </div>
      </form>
    </AppModal>
  </section>
</template>
