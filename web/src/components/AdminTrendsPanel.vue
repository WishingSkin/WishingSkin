<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { t } from '../i18n'

interface TrendBucket {
  day: string
  newUsers: number
  newTextures: number
  activeAuths: number
  pointsEarned: number
  pointsSpent: number
}

const emit = defineEmits<{ expired: [] }>()
const days = ref<7 | 14 | 30>(30)
const buckets = ref<TrendBucket[]>([])
const summary = ref<TrendBucket>({ day: '', newUsers: 0, newTextures: 0, activeAuths: 0, pointsEarned: 0, pointsSpent: 0 })
const loading = ref(false)
const error = ref('')

async function load(nextDays = days.value) {
  days.value = nextDays
  loading.value = true
  error.value = ''
  try {
    const res = await fetch(`/api/admin/trends?days=${nextDays}`, { credentials: 'same-origin' })
    if (res.status === 401) { emit('expired'); return }
    if (!res.ok) {
      error.value = '暂时无法读取运营趋势'
      return
    }
    const data = await res.json() as { buckets: TrendBucket[]; summary: TrendBucket }
    buckets.value = data.buckets || []
    if (data.summary) summary.value = data.summary
  } catch {
    error.value = '暂时无法读取运营趋势'
  } finally {
    loading.value = false
  }
}

const charts = computed(() => [
  { key: 'newUsers' as const, label: '新增用户', value: String(summary.value.newUsers) },
  { key: 'newTextures' as const, label: '新增材质', value: String(summary.value.newTextures) },
  { key: 'activeAuths' as const, label: '活跃认证', value: String(summary.value.activeAuths) },
  { key: 'pointsEarned' as const, label: '积分流转', value: t('发放 {earned} / 消耗 {spent}', { earned: summary.value.pointsEarned, spent: summary.value.pointsSpent }) },
])

function maxOf(key: 'newUsers' | 'newTextures' | 'activeAuths' | 'pointsEarned') {
  return Math.max(1, ...buckets.value.map(b => b[key]))
}

onMounted(() => { void load(30) })
</script>

<template>
  <section class="panel admin-trends-panel" :aria-label="t('运营趋势')">
    <div class="panel-title">
      <h2>{{ t('运营趋势') }}</h2>
      <div class="trend-range-tabs">
        <button v-for="d in ([7, 14, 30] as const)" :key="d" type="button" class="secondary-button" :class="{ active: days === d }" :disabled="loading" @click="load(d)">
          {{ t(d === 7 ? '近 7 天' : d === 14 ? '近 14 天' : '近 30 天') }}
        </button>
      </div>
    </div>
    <div v-if="error" class="trend-error-row" role="alert">
      <p class="form-error">{{ t(error) }}</p>
      <button type="button" class="secondary-button" :disabled="loading" @click="load(days)">{{ t('重新加载') }}</button>
    </div>
    <div v-else class="admin-trends-grid">
      <div v-for="c in charts" :key="c.key" class="admin-trend-card">
        <div class="admin-trend-head">
          <span>{{ t(c.label) }}</span>
          <strong>{{ c.value }}</strong>
        </div>
        <svg v-if="buckets.length" class="admin-trend-svg" viewBox="0 0 180 44" preserveAspectRatio="none" role="img" :aria-label="t(c.label)">
          <rect
            v-for="(b, idx) in buckets"
            :key="b.day"
            :x="(idx * 180) / buckets.length + 1"
            :width="Math.max(1, 180 / buckets.length - 2)"
            :y="42 - (b[c.key] / maxOf(c.key)) * 38"
            :height="Math.max(b[c.key] > 0 ? 2 : 0, (b[c.key] / maxOf(c.key)) * 38)"
            rx="1"
          >
            <title>{{ b.day }}: {{ b[c.key] }}</title>
          </rect>
        </svg>
      </div>
    </div>
  </section>
</template>
