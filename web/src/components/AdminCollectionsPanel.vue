<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import AppModal from './AppModal.vue'
import { confirmAction, feedbackRef, toast } from '../feedback'
import { t } from '../i18n'
import { dirtyModalConfirm } from '../unsavedGuard'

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
const recordIdsText = ref('')
const editInit = ref('')
const collectionSnapshot = () => JSON.stringify([slug.value.trim(), title.value.trim(), description.value.trim(), coverRecordId.value.trim(), isFeatured.value, Number(sortOrder.value) || 0, recordIdsText.value.trim()])
const collectionDirty = computed(() => editing.value && collectionSnapshot() !== editInit.value)

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await fetch('/api/admin/collections', { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法读取合集列表'; return }
    items.value = data.collections || []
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
  recordIdsText.value = ''
  editInit.value = collectionSnapshot()
  editing.value = true
}

function openEdit(col: AdminCollection) {
  editId.value = col.id
  slug.value = col.slug
  title.value = col.title
  description.value = col.description
  coverRecordId.value = col.coverRecordId
  isFeatured.value = col.isFeatured
  sortOrder.value = col.sortOrder
  recordIdsText.value = (col.recordIds || []).join('\n')
  editInit.value = collectionSnapshot()
  editing.value = true
}

async function save() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const recordIds = recordIdsText.value.split(/[\s,;]+/).map(x => x.trim()).filter(Boolean)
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

    <AppModal v-if="editing" :title="t(editId ? '编辑合集' : '新建合集')" :busy="busy" :confirm-close="collectionDirty ? dirtyModalConfirm : false" @close="editing = false">
      <form class="admin-manage-section" @submit.prevent="save">
        <label class="binding-field"><span>{{ t('合集标识（slug）') }}</span><input v-model="slug" pattern="[a-z0-9]+(?:-[a-z0-9]+)*" maxlength="64" required placeholder="winter-2026" :disabled="busy" /></label>
        <label class="binding-field"><span>{{ t('合集标题') }}</span><input v-model="title" maxlength="120" required :disabled="busy" /></label>
        <label class="binding-field"><span>{{ t('合集简介') }}</span><textarea v-model="description" rows="2" maxlength="500" :disabled="busy"></textarea></label>
        <div class="admin-manage-fields">
          <label class="binding-field"><span>{{ t('封面材质编号（可选）') }}</span><input v-model="coverRecordId" maxlength="32" :disabled="busy" /></label>
          <label class="binding-field"><span>{{ t('排序权重') }}</span><input v-model.number="sortOrder" type="number" step="1" :disabled="busy" /></label>
        </div>
        <label class="visibility-choice"><input v-model="isFeatured" type="checkbox" :disabled="busy" /><span><strong>{{ t('设为精选') }}</strong></span></label>
        <label class="binding-field"><span>{{ t('包含材质编号（每行或逗号分隔）') }}</span><textarea v-model="recordIdsText" rows="4" :disabled="busy"></textarea></label>
        <div class="modal-actions">
          <button type="button" class="secondary-button" :disabled="busy" @click="editing = false">{{ t('取消') }}</button>
          <button type="submit" class="primary-button" :disabled="busy">{{ t('保存合集') }}</button>
        </div>
      </form>
    </AppModal>
  </section>
</template>
