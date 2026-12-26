<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import CopyButton from './CopyButton.vue'
import LoadingSkeleton from './LoadingSkeleton.vue'
import ModelThumbnail from './ModelThumbnail.vue'
import { locale, t } from '../i18n'
import type { LibraryRecord } from '../textureTypes'
import { libraryItemPath } from '../workspaceRoutes'

interface CreatorProfile {
  id: string
  nickname: string
  joinedAt: number
  avatarUrl: string
  publicTextureCount: number
  totalLikes: number
  totalCollections: number
}

const props = defineProps<{ creatorId: string }>()
const emit = defineEmits<{ navigate: [path: string] }>()

const creator = ref<CreatorProfile | null>(null)
const textures = ref<LibraryRecord[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(false)
const error = ref('')
const notFound = ref(false)
const shareUrl = computed(() => typeof window !== 'undefined' ? window.location.href : '')

async function loadAll() {
  if (!props.creatorId) return
  loading.value = true
  error.value = ''
  notFound.value = false
  try {
    const [pRes, lRes] = await Promise.all([
      fetch(`/api/creators/${encodeURIComponent(props.creatorId)}`, { credentials: 'same-origin' }),
      fetch(`/api/library?owner=${encodeURIComponent(props.creatorId)}&sort=newest&page=${page.value}&pageSize=24`, { credentials: 'same-origin' }),
    ])
    if (pRes.status === 404) {
      error.value = '创作者不存在'
      notFound.value = true
      creator.value = null
      textures.value = []
      return
    }
    if (!pRes.ok) {
      error.value = '暂时无法读取创作者主页'
      creator.value = null
      textures.value = []
      return
    }
    creator.value = await pRes.json() as CreatorProfile
    if (lRes.ok) {
      const data = await lRes.json() as { textures: LibraryRecord[]; total: number }
      textures.value = data.textures || []
      total.value = data.total || 0
    }
  } catch {
    error.value = '暂时无法读取创作者主页'
  } finally {
    loading.value = false
  }
}

watch(() => props.creatorId, () => {
  page.value = 1
  void loadAll()
}, { immediate: true })

function formatJoined(ts: number) {
  if (!ts) return ''
  return new Date(ts * 1000).toLocaleDateString(locale.value === 'en' ? 'en-US' : locale.value === 'zh-TW' ? 'zh-TW' : 'zh-CN')
}
</script>

<template>
  <section class="creator-layout">
    <div class="page-heading">
      <div><h1>{{ t('创作者主页') }}</h1></div>
      <div class="page-heading-actions">
        <CopyButton v-if="creator" :text="shareUrl" variant="text" :label="t('复制链接')" />
        <button type="button" class="secondary-button" @click="emit('navigate', '/library')">{{ t('公开库') }}</button>
      </div>
    </div>
    <LoadingSkeleton v-if="loading" layout="cards" :count="6" />
    <div v-else-if="error || !creator" class="empty-state panel" role="alert">
      <p>{{ t(error || '创作者不存在') }}</p>
      <button v-if="!notFound" type="button" class="secondary-button" @click="loadAll">{{ t('重新加载') }}</button>
    </div>
    <template v-else>
      <div class="panel creator-hero">
        <img class="user-avatar large pixelated-img" :src="creator.avatarUrl" alt="" width="64" height="64" />
        <div class="creator-hero-copy">
          <h2>{{ creator.nickname || `#${creator.id}` }}</h2>
          <p v-if="creator.joinedAt">{{ t('加入时间') }}：{{ formatJoined(creator.joinedAt) }}</p>
        </div>
        <div class="creator-stats">
          <div><strong>{{ creator.publicTextureCount }}</strong><span>{{ t('公开材质') }}</span></div>
          <div><strong>{{ creator.totalLikes }}</strong><span>{{ t('获赞总数') }}</span></div>
          <div><strong>{{ creator.totalCollections }}</strong><span>{{ t('被收藏总数') }}</span></div>
        </div>
      </div>

      <div class="panel">
        <p v-if="!textures.length" class="empty-state">{{ t('该创作者暂未发布公开材质。') }}</p>
        <div v-else class="material-cards">
          <button v-for="item in textures" :key="item.id" type="button" class="material-card" @click="emit('navigate', libraryItemPath(item.id))">
            <ModelThumbnail class="material-thumbnail" :name="item.name" :model="item.kind === 'skin' ? item.model : 'default'" :skin-hash="item.kind === 'skin' ? item.fileHash : ''" :cape-hash="item.kind === 'cape' ? item.fileHash : ''" />
            <span class="material-card-copy">
              <strong>{{ item.name }}</strong>
              <span>{{ item.kind === 'skin' ? t('皮肤') : t('披风') }}<small>{{ item.likeCount ?? 0 }} / {{ item.collectionCount ?? 0 }}</small></span>
            </span>
          </button>
        </div>
        <nav v-if="total > 24" class="library-pagination">
          <button type="button" class="secondary-button" :disabled="page <= 1" @click="page--; loadAll()">{{ t('上一页') }}</button>
          <span>{{ t('第 {page} / {total} 页', { page, total: Math.ceil(total / 24) }) }}</span>
          <button type="button" class="secondary-button" :disabled="page * 24 >= total" @click="page++; loadAll()">{{ t('下一页') }}</button>
        </nav>
      </div>
    </template>
  </section>
</template>
