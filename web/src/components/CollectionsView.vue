<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import CopyButton from './CopyButton.vue'
import LoadingSkeleton from './LoadingSkeleton.vue'
import ModelThumbnail from './ModelThumbnail.vue'
import { t } from '../i18n'
import type { LibraryRecord } from '../textureTypes'
import { collectionPath, creatorPath, libraryItemPath } from '../workspaceRoutes'

interface CollectionSummary {
  id: string
  slug: string
  title: string
  description: string
  coverFileHash: string
  coverKind: string
  coverModel: string
  isFeatured: boolean
  itemCount: number
}

const props = defineProps<{ slug: string }>()
const emit = defineEmits<{ navigate: [path: string] }>()

const collections = ref<CollectionSummary[]>([])
const activeCollection = ref<CollectionSummary | null>(null)
const textures = ref<LibraryRecord[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const error = ref('')
const notFound = ref(false)
const shareUrl = computed(() => typeof window !== 'undefined' ? window.location.href : '')

async function loadList() {
  loading.value = true
  error.value = ''
  notFound.value = false
  try {
    const res = await fetch('/api/collections', { credentials: 'same-origin' })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) { error.value = data.error || '暂时无法读取精选合集'; return }
    collections.value = data.collections || []
  } catch {
    error.value = '暂时无法读取精选合集'
  } finally {
    loading.value = false
  }
}

async function loadDetail(slug: string) {
  loading.value = true
  error.value = ''
  notFound.value = false
  try {
    const res = await fetch(`/api/collections/${encodeURIComponent(slug)}?page=${page.value}&pageSize=24`, { credentials: 'same-origin' })
    const data = await res.json().catch(() => ({}))
    if (res.status === 404) {
      error.value = '合集不存在'
      notFound.value = true
      activeCollection.value = null
      textures.value = []
      return
    }
    if (!res.ok) {
      error.value = data.error || '暂时无法读取合集'
      activeCollection.value = null
      textures.value = []
      return
    }
    activeCollection.value = data.collection
    textures.value = data.textures || []
    total.value = data.total || 0
  } catch {
    error.value = '暂时无法读取合集'
  } finally {
    loading.value = false
  }
}

watch(() => props.slug, next => {
  page.value = 1
  if (next) void loadDetail(next)
  else void loadList()
}, { immediate: true })
</script>

<template>
  <section class="collections-layout">
    <template v-if="!slug">
      <div class="page-heading">
        <div><h1>{{ t('精选合集') }}</h1></div>
        <button type="button" class="secondary-button" @click="emit('navigate', '/library')">{{ t('公开库') }}</button>
      </div>
      <LoadingSkeleton v-if="loading" layout="cards" :count="6" />
      <div v-else-if="error" class="empty-state panel" role="alert">
        <p>{{ t(error) }}</p>
        <button type="button" class="secondary-button" @click="loadList">{{ t('重新加载') }}</button>
      </div>
      <div v-else-if="!collections.length" class="empty-state panel"><p>{{ t('暂无精选合集') }}</p></div>
      <div v-else class="collections-grid">
        <button v-for="col in collections" :key="col.id" type="button" class="panel collection-card" @click="emit('navigate', collectionPath(col.slug))">
          <ModelThumbnail
            v-if="col.coverFileHash"
            class="collection-cover"
            :name="col.title"
            :model="col.coverKind === 'skin' ? (col.coverModel || 'default') : 'default'"
            :skin-hash="col.coverKind === 'skin' ? col.coverFileHash : ''"
            :cape-hash="col.coverKind === 'cape' ? col.coverFileHash : ''"
          />
          <div class="collection-card-copy">
            <strong>{{ col.title }}</strong>
            <p v-if="col.description">{{ col.description }}</p>
            <span>{{ t('共 {count} 份材质', { count: col.itemCount }) }}</span>
          </div>
        </button>
      </div>
    </template>

    <template v-else>
      <div class="page-heading">
        <div>
          <button type="button" class="text-button" @click="emit('navigate', '/collections')">{{ t('返回精选合集') }}</button>
          <h1>{{ activeCollection?.title || t('精选合集') }}</h1>
          <p v-if="activeCollection?.description">{{ activeCollection.description }}</p>
        </div>
        <div class="page-heading-actions">
          <CopyButton v-if="activeCollection" :text="shareUrl" variant="text" :label="t('复制链接')" />
        </div>
      </div>
      <LoadingSkeleton v-if="loading" layout="cards" :count="6" />
      <div v-else-if="error" class="empty-state panel" role="alert">
        <p>{{ t(error) }}</p>
        <button v-if="!notFound" type="button" class="secondary-button" @click="loadDetail(slug)">{{ t('重新加载') }}</button>
      </div>
      <div v-else-if="!textures.length" class="empty-state panel"><p>{{ t('该合集暂无公开材质。') }}</p></div>
      <div v-else class="panel">
        <div class="material-cards">
          <div v-for="item in textures" :key="item.id" class="material-card" role="button" tabindex="0" @click="emit('navigate', libraryItemPath(item.id))" @keydown.enter="emit('navigate', libraryItemPath(item.id))">
            <ModelThumbnail class="material-thumbnail" :name="item.name" :model="item.kind === 'skin' ? item.model : 'default'" :skin-hash="item.kind === 'skin' ? item.fileHash : ''" :cape-hash="item.kind === 'cape' ? item.fileHash : ''" />
            <span class="material-card-copy">
              <strong>{{ item.name }}</strong>
              <span>
                <button v-if="item.ownerId" type="button" class="text-button creator-inline-link" @click.stop="emit('navigate', creatorPath(item.ownerId))">{{ item.ownerName || `#${item.ownerId}` }}</button>
                <small>{{ item.kind === 'skin' ? t('皮肤') : t('披风') }}</small>
              </span>
            </span>
          </div>
        </div>
        <nav v-if="total > 24" class="library-pagination">
          <button type="button" class="secondary-button" :disabled="page <= 1" @click="page--; loadDetail(slug)">{{ t('上一页') }}</button>
          <span>{{ t('第 {page} / {total} 页', { page, total: Math.ceil(total / 24) }) }}</span>
          <button type="button" class="secondary-button" :disabled="page * 24 >= total" @click="page++; loadDetail(slug)">{{ t('下一页') }}</button>
        </nav>
      </div>
    </template>
  </section>
</template>
