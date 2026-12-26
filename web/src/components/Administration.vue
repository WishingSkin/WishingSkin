<script setup lang="ts">
import LoadingSkeleton from './LoadingSkeleton.vue'
import AppModal from './AppModal.vue'
import AppIcon from './AppIcon.vue'
import { feedbackRef } from '../feedback'
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { formatBytes, quotaPercent } from '../formatBytes'
import { locale, t } from '../i18n'
import ContentReview from './ContentReview.vue'
import TextureModeration from './TextureModeration.vue'
import AdminCollectionsPanel from './AdminCollectionsPanel.vue'
import AdminTrendsPanel from './AdminTrendsPanel.vue'
import ResourceAdministration from './ResourceAdministration.vue'
import ReportsView from './ReportsView.vue'
import PluginWorkspace from './PluginWorkspace.vue'
import eventLabels from '../../../internal/httpapi/admin_event_labels.json'
import { adminPath, type AdminTab } from '../workspaceRoutes'
import { fontPresetNames, fontScopeNames, themePackNames } from '../themePacks'
import { validNewPassword } from '../passwordPolicy'
import { dirtyModalConfirm } from '../unsavedGuard'

interface AdminUser { id: string; email: string; nickname: string; isAdmin: boolean; banned: boolean; emailVerified: boolean; verificationRequired: boolean; score: string; characterLimit: number | null; characterCount: number; minecraftLinked?: boolean; createdAt?: number }
interface AdminEvent { id: string; actorId: string; action: string; targetType: string; targetId: string; createdAt: number; changes?: { field: string; before: string; after: string }[] }
interface AdminOverview {
  users: number
  characters: number
  textures: number
  pendingReviews: number
  pendingReports: number
  storage: { siteUsedBytes: number; siteLimitBytes: number; accountLimitBytes: number }
  plugins: { enabled: number; total: number }
  backup: { configured: boolean; count: number; latestCreatedAt?: string; latestState?: string; latestUnverifiedFiles?: number }
}
const props = defineProps<{ csrfToken: string; userId: string; activeTab: AdminTab; pluginId: string }>()
const emit = defineEmits<{ expired: []; updated: []; userUpdated: []; navigate: [path: string] }>()
const tab = computed(() => props.activeTab)
const overview = ref<AdminOverview | null>(null)
const overviewBusy = ref(false)
const search = ref('')
const query = ref('')
const filterRole = ref('')
const filterStatus = ref('')
const filterMinecraft = ref('')
const selectedUserIds = ref<string[]>([])
const bulkModal = ref<'adjust_points' | 'notify' | null>(null)
const bulkDelta = ref<number>(0)
const bulkReason = ref('')
const bulkTitle = ref('')
const bulkBody = ref('')
const bulkLink = ref('')
const users = ref<AdminUser[]>([])
const events = ref<AdminEvent[]>([])
const userPage = ref(1)
const eventPage = ref(1)
const eventSearch = ref('')
const eventQuery = ref('')
const eventActionFilter = ref('')
const eventTargetFilter = ref('')
const eventFromDate = ref('')
const eventToDate = ref('')
const userTotal = ref(0)
const eventTotal = ref(0)
const usersBusy = ref(false)
const eventsBusy = ref(false)
const saving = ref(false)
const userError = feedbackRef('error')
const eventError = feedbackRef('error')
const actionError = feedbackRef('error')
const message = feedbackRef('success')
const pending = ref<{ user: AdminUser; field: 'banned' | 'isAdmin' | 'emailVerified'; value: boolean } | null>(null)
const managedUser = ref<AdminUser | null>(null)
const manageScore = ref<string | number>('0')
const manageScoreReason = ref('')
const manageCharLimit = ref<string | number>('')
const managePassword = ref('')
const manageEmail = ref('')
const manageInitScore = ref('0')
const manageInitCharLimit = ref('')
const manageInitEmail = ref('')
const manageDirty = computed(() => !!managedUser.value && (
  String(manageScore.value ?? '') !== manageInitScore.value ||
  manageScoreReason.value !== '' ||
  String(manageCharLimit.value ?? '') !== manageInitCharLimit.value ||
  manageEmail.value.trim() !== manageInitEmail.value ||
  managePassword.value !== ''
))
const bulkDirty = computed(() => Boolean(bulkModal.value && (
  bulkDelta.value !== 0 ||
  bulkReason.value.trim() !== '' ||
  bulkTitle.value.trim() !== '' ||
  bulkBody.value.trim() !== '' ||
  bulkLink.value.trim() !== ''
)))
const confirmButton = ref<HTMLButtonElement | null>(null)
const pendingLabel = computed(() => pending.value ? actionLabel(pending.value.field, pending.value.value) : '')
const actionNames = Object.fromEntries(Object.entries(eventLabels.actions).map(([key, labels]) => [key, labels['zh-CN']]))
const targetNames = Object.fromEntries(Object.entries(eventLabels.targets).map(([key, labels]) => [key, labels['zh-CN']]))
const settingNames = Object.fromEntries(Object.entries(eventLabels.settings).map(([key, labels]) => [key, labels['zh-CN']]))
const tabNames = { users: '用户管理', characters: '角色管理', wardrobe: '衣柜管理', resources: '材质管理', reports: '举报管理', events: '管理记录', settings: '站点设置', plugins: '插件管理' }
const fieldNames: Record<string, string> = { homepage_blocks: '首页区块', homepage_background: '首页背景', site_appearance: '界面外观', backup_schedule: '自动备份', cdn_config: 'CDN', storage_quota: '存储配额', accountLimitBytes: '单账号配额（字节）', siteLimitBytes: '全站配额（字节）', content_policy: '内容设置', services: '邮件与验证', smtpEnabled: 'SMTP', notificationEmailEnabled: '个人通知邮件', turnstileEnabled: 'Turnstile', address: '服务地址', from: '发件人', tlsMode: '连接加密', smtpPassword: 'SMTP 凭据', turnstileSecret: 'Turnstile 凭据', objectStorage: '对象存储', object_storage_config: '对象存储', external_connectors: '账号连接器', oidc_config: 'OIDC 配置', oidc_providers: 'OIDC 提供商', oidc: 'OIDC', minecraft: '正版验证', minecraft_verify_config: '正版验证配置', mcUUID: '正版 UUID', connectors: '账号连接器', plugin: '插件', oauth: '授权应用', allowedScopes: '允许权限', credentials: '访问凭据', endpoint: '服务地址', bucket: '存储桶', prefix: '存储前缀', region: '区域', issuer: 'Issuer', clientId: '应用 ID', clientSecret: '应用密钥', kind: '类型', initialPoints: '新用户初始积分', dailyReward: '每日签到积分', uploadCost: '上传消耗积分', characterCost: '创建角色消耗积分', points: '积分规则', score: '积分余额', note: '备注', point_code: '活动积分码', pointCode: '活动积分码', disabled: '已停用', password: '登录密码', email: '绑定邮箱', ygg_non_email_login: 'Yggdrasil 非邮箱登录', public: '公开客户端', redirects: '回调地址',  site_name: '站点名称', site_tagline: '站点简介', site_footer: '页脚信息', site_notice: '站点公告', site_notice_format: '公告格式', character_limit: '角色数量上限', registration_mode: '注册模式', name: '名称', model: '手臂模型', banned: '封禁状态', permission: '用户权限', emailVerified: '邮箱验证', review_state: '审核状态', review_reason: '审核备注', title: '标题', body: '正文', image: '图片', imageAlt: '图片说明', enabled: '启用', overlay: '背景遮罩', time: '每日备份时间', timezone: '备份时区', directory: '备份目录', accent: '主题配色', themePack: '主题包', layoutPreset: '首页布局预设', defaultTheme: '默认明暗模式', surfaceEffect: '面板效果', surfaceOpacity: '面板不透明度', surfaceBlur: '毛玻璃模糊度', allowUserTheme: '允许用户自选主题', disableParticles: '关闭氛围粒子', fontPreset: '字体预设', fontScope: '字体应用范围', customFontUrl: '自定义字体地址', customFontFamily: 'CSS 字体族名称', source: '展示内容来源', reviewUploads: '上传审核', categories: '分类', maxSkinWidth: '皮肤最大宽度', maxCapeWidth: '披风最大宽度', maxFileBytes: 'PNG 文件上限（字节）', buttonHref: '按钮链接', buttonLabel: '按钮文字', skin: '皮肤', cape: '披风', reason: '备注', registration_email_domains: '允许注册域名', registration_blocked_domains: '禁止注册域名', manual_email_verification: '管理员邮箱验证', random_user_ids: '随机用户 ID', maxAge: '缓存上限', baseUrl: 'CDN 地址', count: '生成数量', maxUses: '每码可用次数', hours: '有效时长（小时）', addItem: '添加材质', custom: '自定义码', keepConfig: '保留配置', remainingUses: '剩余次数', slug: '合集标识', state: '审核状态', version: '版本' }
function changeField(value: string) { return value.split('.').map(part => { const match = part.match(/^(.*?)(\[\d+\])?$/); return t(fieldNames[match?.[1] || part] || match?.[1] || part) + (match?.[2] || '') }).join(' / ') }
const changeValues: Record<string, Record<string, string>> = {
  themePack: themePackNames,
  fontPreset: fontPresetNames,
  fontScope: fontScopeNames,
  defaultTheme: { system: '跟随系统', light: '浅色', dark: '深色' },
  surfaceEffect: { solid: '实色', translucent: '半透明', glass: '毛玻璃' },
  review_state: { pending: '待审核', approved: '已通过', rejected: '已拒绝' },
  permission: { '0': '普通用户', '2': '管理员' },
  registration_mode: { closed: '关闭注册', open: '开放注册', invitation: '启用邀请码注册' },
  model: { default: '标准手臂', slim: '纤细手臂' },
}
function changeValue(value: string, field: string) { return value === '' ? t('未设置') : value === 'true' ? t('是') : value === 'false' ? t('否') : t(changeValues[field.split('.').at(-1) || field]?.[value] || value) }
function actionLabel(field: 'banned' | 'isAdmin' | 'emailVerified', value: boolean) { return field === 'emailVerified' ? '完成邮箱验证' : field === 'banned' ? (value ? '封禁用户' : '解封用户') : (value ? '设为管理员' : '设为普通用户') }
function timeLabel(value: number) { return new Date(value * 1000).toLocaleString(locale.value === 'en' ? 'en-US' : locale.value === 'zh-TW' ? 'zh-TW' : 'zh-CN') }
const allUsersSelected = computed(() => users.value.length > 0 && users.value.every(u => selectedUserIds.value.includes(u.id)))
function toggleSelectAllUsers() {
  if (allUsersSelected.value) selectedUserIds.value = []
  else selectedUserIds.value = users.value.map(u => u.id)
}
function toggleSelectUser(id: string) {
  if (selectedUserIds.value.includes(id)) selectedUserIds.value = selectedUserIds.value.filter(x => x !== id)
  else selectedUserIds.value = [...selectedUserIds.value, id]
}
async function submitBulkUsers() {
  if (!bulkModal.value || !selectedUserIds.value.length || saving.value) return
  saving.value = true; actionError.value = ''; message.value = ''
  try {
    const payload = bulkModal.value === 'adjust_points'
      ? { userIds: selectedUserIds.value, action: 'adjust_points', delta: Number(bulkDelta.value), reason: bulkReason.value.trim() }
      : { userIds: selectedUserIds.value, action: 'notify', title: bulkTitle.value.trim(), body: bulkBody.value.trim(), link: bulkLink.value.trim() }
    const response = await fetch('/api/admin/users/bulk', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify(payload),
    })
    if (response.status === 401) { emit('expired'); return }
    const data = await response.json().catch(() => ({}))
    if (!response.ok) { actionError.value = data.error || '批量操作失败'; return }
    bulkModal.value = null
    selectedUserIds.value = []
    bulkDelta.value = 0; bulkReason.value = ''; bulkTitle.value = ''; bulkBody.value = ''; bulkLink.value = ''
    message.value = '批量操作已完成。'
    await loadUsers()
  } finally {
    saving.value = false
  }
}
function buildEventParams(extra: Record<string, string> = {}) {
  const params = new URLSearchParams({ q: eventQuery.value, ...extra })
  if (eventActionFilter.value) params.set('action', eventActionFilter.value)
  if (eventTargetFilter.value) params.set('targetType', eventTargetFilter.value)
  if (eventFromDate.value) {
    const ts = Math.floor(new Date(eventFromDate.value + 'T00:00:00').getTime() / 1000)
    if (!Number.isNaN(ts) && ts >= 0) params.set('from', String(ts))
  }
  if (eventToDate.value) {
    const ts = Math.floor(new Date(eventToDate.value + 'T23:59:59').getTime() / 1000)
    if (!Number.isNaN(ts) && ts >= 0) params.set('to', String(ts))
  }
  return params
}
async function refreshUsers() {
  if (usersBusy.value) return
  usersBusy.value = true; userError.value = ''
  try {
    const params = new URLSearchParams({ q: query.value, page: String(userPage.value) })
    if (filterRole.value) params.set('role', filterRole.value)
    if (filterStatus.value) params.set('status', filterStatus.value)
    if (filterMinecraft.value) params.set('minecraft', filterMinecraft.value)
    const response = await fetch(`/api/admin/users?${params}`, { credentials: 'same-origin' })
    if (response.status === 401) { emit('expired'); return }
    if (!response.ok) { const data = await response.json().catch(() => ({})); userError.value = data.error || '暂时无法读取用户列表'; return }
    const data = await response.json() as { users: AdminUser[]; total: number }
    users.value = data.users; userTotal.value = data.total; selectedUserIds.value = []
  } catch { userError.value = '暂时无法读取用户列表' }
  finally { usersBusy.value = false }
}
async function loadUsers() {
  if (saving.value) return
  await refreshUsers()
}
async function loadEvents() {
  if (eventsBusy.value) return
  eventsBusy.value = true; eventError.value = ''
  try {
    const response = await fetch(`/api/admin/events?${buildEventParams({ page: String(eventPage.value) })}`, { credentials: 'same-origin' })
    if (response.status === 401) { emit('expired'); return }
    if (!response.ok) { const data = await response.json().catch(() => ({})); eventError.value = data.error || '暂时无法读取管理记录'; return }
    const data = await response.json() as { events: AdminEvent[]; total: number }
    events.value = data.events; eventTotal.value = data.total
  } catch { eventError.value = '暂时无法读取管理记录' }
  finally { eventsBusy.value = false }
}
function readUrlFilters() {
  if (typeof window === 'undefined') return
  const params = new URLSearchParams(window.location.search)
  const uq = params.get('q') || ''
  search.value = uq
  query.value = uq
  filterRole.value = params.get('role') || ''
  filterStatus.value = params.get('status') || ''
  filterMinecraft.value = params.get('mc') || ''
  const up = Number(params.get('page'))
  userPage.value = Number.isInteger(up) && up >= 1 ? up : 1

  const eq = params.get('eq') || ''
  eventSearch.value = eq
  eventQuery.value = eq
  eventActionFilter.value = params.get('action') || ''
  eventTargetFilter.value = params.get('target') || ''
  eventFromDate.value = params.get('from') || ''
  eventToDate.value = params.get('to') || ''
  const ep = Number(params.get('epage'))
  eventPage.value = Number.isInteger(ep) && ep >= 1 ? ep : 1
}

function syncUrlFilters() {
  if (typeof window === 'undefined') return
  const params = new URLSearchParams()
  if (tab.value === 'users') {
    if (query.value.trim()) params.set('q', query.value.trim())
    if (filterRole.value) params.set('role', filterRole.value)
    if (filterStatus.value) params.set('status', filterStatus.value)
    if (filterMinecraft.value) params.set('mc', filterMinecraft.value)
    if (userPage.value > 1) params.set('page', String(userPage.value))
  } else if (tab.value === 'events') {
    if (eventQuery.value.trim()) params.set('eq', eventQuery.value.trim())
    if (eventActionFilter.value.trim()) params.set('action', eventActionFilter.value.trim())
    if (eventTargetFilter.value.trim()) params.set('target', eventTargetFilter.value.trim())
    if (eventFromDate.value) params.set('from', eventFromDate.value)
    if (eventToDate.value) params.set('to', eventToDate.value)
    if (eventPage.value > 1) params.set('epage', String(eventPage.value))
  }
  const qs = params.toString()
  const next = window.location.pathname + (qs ? `?${qs}` : '')
  if (next !== window.location.pathname + window.location.search) {
    window.history.replaceState(window.history.state, '', next)
  }
}

function findEvents() { eventPage.value = 1; eventQuery.value = eventSearch.value.trim(); syncUrlFilters(); loadEvents() }
async function exportEvents(format: 'csv' | 'json' = 'csv') {
  if (eventsBusy.value) return
  const response = await fetch(`/api/admin/events/export?${buildEventParams({ format })}`, { credentials: 'same-origin' })
  if (response.status === 401) { emit('expired'); return }
  if (!response.ok) { eventError.value = '暂时无法导出管理记录'; return }
  const blob = await response.blob()
  const url = URL.createObjectURL(blob); const link = document.createElement('a'); link.href = url; link.download = format === 'json' ? 'wishingskin-audit-export.json' : 'wishingskin-admin-events.csv'; link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000)
}
function findUsers() { if (usersBusy.value || saving.value) return; query.value = search.value; userPage.value = 1; pending.value = null; syncUrlFilters(); loadUsers() }
function turnPage(kind: 'users' | 'events', offset: number) { if (kind === 'users') { userPage.value += offset; pending.value = null; syncUrlFilters(); loadUsers() } else { eventPage.value += offset; syncUrlFilters(); loadEvents() } }
function selectTab(value: AdminTab) { emit('navigate', adminPath(value)) }
async function confirm(user: AdminUser, field: 'banned' | 'isAdmin' | 'emailVerified') { pending.value = { user, field, value: !user[field] }; actionError.value = ''; message.value = ''; await nextTick(); confirmButton.value?.focus() }
async function apply() {
  const change = pending.value
  if (!change || saving.value) return
  saving.value = true; actionError.value = ''; message.value = ''
  try {
    const response = await fetch(`/api/admin/users/${change.user.id}`, { method: 'PATCH', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken }, body: JSON.stringify({ [change.field]: change.value }) })
    if (response.status === 401) { emit('expired'); return }
    if (!response.ok) { const data = await response.json().catch(() => ({})); actionError.value = data.error || '管理操作未完成，请重试'; return }
    pending.value = null
    if (change.user.id === props.userId && change.field !== 'emailVerified') { emit('expired'); return }
    message.value = '用户状态已更新。'
  } catch { actionError.value = '无法确认操作结果，请刷新用户列表后检查。' }
  finally { saving.value = false }
  await Promise.all([loadUsers(), loadOverview()])
}
function openManageModal(user: AdminUser) {
  managedUser.value = user
  manageScore.value = user.score || '0'
  manageScoreReason.value = ''
  manageCharLimit.value = user.characterLimit !== null ? String(user.characterLimit) : ''
  manageEmail.value = user.email
  managePassword.value = ''
  manageInitScore.value = String(manageScore.value)
  manageInitCharLimit.value = String(manageCharLimit.value)
  manageInitEmail.value = user.email
  actionError.value = ''
  message.value = ''
}
async function patchManagedUser(payload: Record<string, unknown>, successText: string, expireSelf = false) {
  const target = managedUser.value
  if (!target || saving.value) return false
  saving.value = true; actionError.value = ''; message.value = ''
  try {
    const response = await fetch(`/api/admin/users/${target.id}`, {
      method: 'PATCH',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': props.csrfToken },
      body: JSON.stringify(payload),
    })
    if (response.status === 401) { emit('expired'); return false }
    if (!response.ok) {
      const data = await response.json().catch(() => ({}))
      actionError.value = data.error || '管理操作未完成，请重试'
      return false
    }
    if (expireSelf && target.id === props.userId) { emit('expired'); return true }
    message.value = successText
    await refreshUsers()
    const refreshed = users.value.find(item => item.id === target.id)
    if (refreshed) {
      managedUser.value = refreshed
      if ('score' in payload) { manageScore.value = refreshed.score || '0'; manageInitScore.value = String(manageScore.value) }
      if ('characterLimit' in payload || 'clearCharacterLimit' in payload) {
        manageCharLimit.value = refreshed.characterLimit !== null ? String(refreshed.characterLimit) : ''
        manageInitCharLimit.value = String(manageCharLimit.value)
      }
      if ('newEmail' in payload) {
        manageEmail.value = refreshed.email
        manageInitEmail.value = refreshed.email
      }
    }
    if (target.id === props.userId && ('characterLimit' in payload || 'clearCharacterLimit' in payload)) {
      emit('userUpdated')
    }
    return true
  } catch {
    actionError.value = '无法确认操作结果，请刷新用户列表后检查。'
    return false
  } finally {
    saving.value = false
  }
}
async function saveUserScore() {
  const raw = String(manageScore.value ?? '').trim()
  if (!/^\d+$/.test(raw)) { actionError.value = '积分须为不小于 0 的整数。'; return }
  const value = Number(raw)
  if (!Number.isSafeInteger(value) || value > 1_000_000_000_000) { actionError.value = '积分须为 0–1000000000000 的整数。'; return }
  if (await patchManagedUser({ score: value, scoreReason: manageScoreReason.value.trim() }, '用户积分已更新。')) {
    manageScoreReason.value = ''
  }
}
async function saveUserCharacterLimit(clear = false) {
  const raw = String(manageCharLimit.value ?? '').trim()
  if (clear || !raw) {
    await patchManagedUser({ clearCharacterLimit: true }, '已恢复使用站点默认角色上限。')
    return
  }
  if (!/^\d+$/.test(raw)) { actionError.value = '角色上限须为正整数。'; return }
  const value = Number(raw)
  if (value < 1 || value > 10000) { actionError.value = '角色上限须为 1–10000 的整数。'; return }
  await patchManagedUser({ characterLimit: value }, '用户角色上限已更新。')
}
async function resetUserPassword() {
  if (!validNewPassword(managePassword.value)) { actionError.value = '新密码须为 8–128 个字符，且同时包含英文字母、数字和符号'; return }
  if (await patchManagedUser({ newPassword: managePassword.value }, '用户密码已重置，所有会话与游戏令牌已撤销。', true)) {
    managePassword.value = ''
  }
}
async function saveUserEmail() {
  const nextEmail = manageEmail.value.trim()
  if (!nextEmail || !nextEmail.includes('@')) { actionError.value = '新邮箱格式无效'; return }
  await patchManagedUser({ newEmail: nextEmail }, '用户绑定邮箱已更新，所有会话与游戏令牌已撤销。', true)
}
async function loadOverview() {
  if (overviewBusy.value) return
  overviewBusy.value = true
  try {
    const response = await fetch('/api/admin/overview', { credentials: 'same-origin' })
    if (response.status === 401) { emit('expired'); return }
    if (response.ok) overview.value = await response.json() as AdminOverview
  } catch {
    // Keep admin tabs usable even if overview summary temporarily fails.
  } finally {
    overviewBusy.value = false
  }
}
function formatBackupDate(value?: string) {
  if (!value) return ''
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString(locale.value === 'en' ? 'en-US' : locale.value === 'zh-TW' ? 'zh-TW' : 'zh-CN')
}
onMounted(() => { readUrlFilters(); void loadOverview(); if (tab.value === 'users') void loadUsers(); if (tab.value === 'events') void loadEvents() })
watch(tab, (value, oldValue) => {
  if (oldValue !== undefined) {
    if (value === 'users') void loadUsers()
    if (value === 'events') void loadEvents()
    syncUrlFilters()
  }
})
</script>

<template>
  <div class="administration">
    <div class="page-heading">
      <div><h1>{{ t('管理后台') }}</h1><p>{{ t('管理用户、查看操作记录和配置站点。') }}</p></div>
      <div class="page-heading-actions"><button type="button" class="secondary-button" :disabled="overviewBusy" @click="loadOverview">{{ overviewBusy ? t('正在刷新…') : t('刷新概览') }}</button></div>
    </div>
    <section v-if="overview" class="admin-overview-grid" :aria-label="t('站点运行概览')">
      <button type="button" class="panel admin-overview-card" @click="selectTab('users')">
        <span class="admin-overview-label">{{ t('用户与角色') }}</span>
        <strong>{{ overview.users }}</strong>
        <span class="admin-overview-meta">{{ t('{count} 个角色', { count: overview.characters }) }}</span>
      </button>
      <button type="button" class="panel admin-overview-card" @click="selectTab('resources')">
        <span class="admin-overview-label">{{ t('材质与审核') }}</span>
        <strong>{{ overview.textures }}</strong>
        <span class="admin-overview-meta" :class="{ attention: overview.pendingReviews > 0 }">{{ overview.pendingReviews > 0 ? t('{count} 份待审核', { count: overview.pendingReviews }) : t('当前无待审核') }}</span>
      </button>
      <div class="panel admin-overview-card admin-overview-static">
        <span class="admin-overview-label">{{ t('全站材质存储') }}</span>
        <strong>{{ formatBytes(overview.storage.siteUsedBytes) }}</strong>
        <span class="admin-overview-meta">{{ overview.storage.siteLimitBytes > 0 ? t('上限 {limit}', { limit: formatBytes(overview.storage.siteLimitBytes) }) : t('未设容量上限') }}</span>
        <div v-if="overview.storage.siteLimitBytes > 0" class="quota-bar" role="progressbar" :aria-valuenow="quotaPercent(overview.storage.siteUsedBytes, overview.storage.siteLimitBytes)" aria-valuemin="0" aria-valuemax="100" :aria-label="t('全站材质存储使用比例')">
          <span class="quota-bar-fill" :class="{ warning: quotaPercent(overview.storage.siteUsedBytes, overview.storage.siteLimitBytes) >= 85 }" :style="{ width: `${quotaPercent(overview.storage.siteUsedBytes, overview.storage.siteLimitBytes)}%` }"></span>
        </div>
      </div>
      <button type="button" class="panel admin-overview-card" @click="emit('navigate', '/admin/settings/operations')">
        <span class="admin-overview-label">{{ t('备份状态') }}</span>
        <strong>{{ overview.backup.configured ? t('{count} 份', { count: overview.backup.count }) : t('未配置') }}</strong>
        <span class="admin-overview-meta">{{ overview.backup.latestCreatedAt ? formatBackupDate(overview.backup.latestCreatedAt) : overview.backup.configured ? t('暂无已生成备份') : t('前往存储与备份配置') }}</span>
      </button>
      <button type="button" class="panel admin-overview-card" @click="selectTab(overview.pendingReports > 0 ? 'reports' : 'plugins')">
        <span class="admin-overview-label">{{ t('插件与举报') }}</span>
        <strong>{{ overview.plugins.enabled }} / {{ overview.plugins.total }}</strong>
        <span class="admin-overview-meta" :class="{ attention: overview.pendingReports > 0 }">{{ overview.pendingReports > 0 ? t('{count} 条待处理举报', { count: overview.pendingReports }) : t('暂无待处理举报') }}</span>
      </button>
    </section>
    <AdminTrendsPanel @expired="emit('expired')" />
    <nav class="admin-tabs admin-navigation" :aria-label="t('管理栏目')"><div class="admin-core-navigation"><span class="admin-group-label">{{ t('核心管理') }}</span><div><button v-for="item in (['users', 'characters', 'resources', 'wardrobe', 'reports', 'events', 'settings'] as const)" :key="item" type="button" class="secondary-button" :aria-current="tab === item ? 'page' : undefined" :class="{ active: tab === item }" :disabled="saving" @click="selectTab(item)">{{ t(tabNames[item]) }}</button></div></div><div class="admin-plugin-navigation"><span class="admin-group-label">{{ t('插件') }}</span><button type="button" class="secondary-button" :aria-current="tab === 'plugins' ? 'page' : undefined" :class="{ active: tab === 'plugins' }" :disabled="saving" @click="selectTab('plugins')">{{ t('插件管理') }}</button></div></nav>
    <div data-panel-region="admin">
    <ContentReview v-if="tab === 'resources'" :csrf-token="csrfToken" @expired="emit('expired')" @updated="emit('updated')" /><TextureModeration v-if="tab === 'resources'" :csrf-token="csrfToken" @expired="emit('expired')" /><AdminCollectionsPanel v-if="tab === 'resources'" :csrf-token="csrfToken" @expired="emit('expired')" @updated="emit('updated')" />
    <ResourceAdministration v-if="tab === 'characters' || tab === 'wardrobe'" :key="tab" :mode="tab" :csrf-token="csrfToken" @expired="emit('expired')" />
    <section v-show="tab === 'users'" :aria-label="t('用户管理')">
      <form class="admin-search panel admin-users-filters" @submit.prevent="findUsers">
        <label class="binding-field"><span>{{ t('搜索用户') }}</span><input v-model="search" maxlength="255" :placeholder="t('邮箱、昵称、角色名或用户编号')" :disabled="saving" /></label>
        <label class="binding-field"><span>{{ t('角色筛选') }}</span><select v-model="filterRole" @change="findUsers"><option value="">{{ t('全部') }}</option><option value="admin">{{ t('仅管理员') }}</option><option value="user">{{ t('仅普通用户') }}</option></select></label>
        <label class="binding-field"><span>{{ t('状态筛选') }}</span><select v-model="filterStatus" @change="findUsers"><option value="">{{ t('全部') }}</option><option value="active">{{ t('正常活跃') }}</option><option value="banned">{{ t('已封禁') }}</option><option value="unverified">{{ t('待验证邮箱') }}</option></select></label>
        <label class="binding-field"><span>{{ t('正版绑定') }}</span><select v-model="filterMinecraft" @change="findUsers"><option value="">{{ t('全部') }}</option><option value="linked">{{ t('已绑定正版') }}</option><option value="unlinked">{{ t('未绑定正版') }}</option></select></label>
        <button type="submit" class="primary-button" :disabled="usersBusy || saving">{{ t('搜索') }}</button>
        <button type="button" class="secondary-button" :disabled="usersBusy || saving" @click="loadUsers">{{ t('刷新列表') }}</button>
      </form>
      <div v-if="users.length" class="bulk-toolbar panel">
        <label class="visibility-choice"><input type="checkbox" :checked="allUsersSelected" :disabled="saving" @change="toggleSelectAllUsers" /><span>{{ t('全选本页') }}</span></label>
        <span v-if="selectedUserIds.length">{{ t('已选 {count} 项', { count: selectedUserIds.length }) }}</span>
        <button v-if="selectedUserIds.length" type="button" class="secondary-button" :disabled="saving" @click="bulkModal = 'adjust_points'">{{ t('批量调分') }}</button>
        <button v-if="selectedUserIds.length" type="button" class="secondary-button" :disabled="saving" @click="bulkModal = 'notify'">{{ t('批量发通知') }}</button>
      </div>
      <AppModal v-if="bulkModal" :title="t(bulkModal === 'adjust_points' ? '批量调分' : '批量发通知')" :busy="saving" :confirm-close="bulkDirty ? dirtyModalConfirm : false" @close="bulkModal = null">
        <form class="admin-manage-section" @submit.prevent="submitBulkUsers">
          <p class="password-rule">{{ t('已选 {count} 项', { count: selectedUserIds.length }) }}</p>
          <template v-if="bulkModal === 'adjust_points'">
            <label class="binding-field"><span>{{ t('积分增减值（正加负减）') }}</span><input v-model.number="bulkDelta" type="number" step="1" required :disabled="saving" /></label>
            <label class="binding-field"><span>{{ t('调整备注（可选）') }}</span><input v-model="bulkReason" maxlength="120" :disabled="saving" /></label>
          </template>
          <template v-else>
            <label class="binding-field"><span>{{ t('通知标题') }}</span><input v-model="bulkTitle" maxlength="80" required :disabled="saving" /></label>
            <label class="binding-field"><span>{{ t('通知正文') }}</span><textarea v-model="bulkBody" rows="3" maxlength="400" required :disabled="saving"></textarea></label>
            <label class="binding-field"><span>{{ t('跳转链接（可选）') }}</span><input v-model="bulkLink" maxlength="200" placeholder="/collections" :disabled="saving" /></label>
          </template>
          <div class="modal-actions">
            <button type="button" class="secondary-button" :disabled="saving" @click="bulkModal = null">{{ t('取消') }}</button>
            <button type="submit" class="primary-button" :disabled="saving">{{ t('执行批量操作') }}</button>
          </div>
        </form>
      </AppModal>
      <AppModal v-if="pending" :title="t('确认{action}', { action: t(pendingLabel) })" :busy="saving" @close="pending = null"><div  class="admin-confirm panel" aria-describedby="admin-confirm-description">
        <p class="admin-identity">{{ pending.user.nickname }} / {{ pending.user.email }} / #{{ pending.user.id }}</p><p id="admin-confirm-description">{{ pending.field === 'emailVerified' ? t('将此用户的邮箱标记为已验证。') : t('确认修改此用户的账号状态？') }}</p>
        <div class="admin-actions"><button ref="confirmButton" :class="pending.field === 'emailVerified' ? 'primary-button' : 'danger-button'" type="button" :disabled="saving" @click="apply">{{ saving ? t('正在保存…') : t('确认{action}', { action: t(pendingLabel) }) }}</button><button class="secondary-button" type="button" :disabled="saving" @click="pending = null; actionError = ''">{{ t('取消') }}</button></div>
      </div></AppModal>
      <AppModal v-if="managedUser" :title="t('管理账号：{name}', { name: managedUser.nickname || managedUser.email })" :busy="saving" :confirm-close="manageDirty ? dirtyModalConfirm : false" @close="managedUser = null">
        <div class="admin-manage-modal">
          <p class="admin-identity">{{ managedUser.email }} / #{{ managedUser.id }}</p>
          <form class="admin-manage-section" @submit.prevent="saveUserScore">
            <h3>{{ t('调整积分') }}</h3>
            <div class="admin-manage-fields">
              <label class="binding-field"><span>{{ t('目标积分') }}</span><input v-model="manageScore" type="number" min="0" step="1" required :disabled="saving" /></label>
              <label class="binding-field"><span>{{ t('调整备注（可选）') }}</span><input v-model="manageScoreReason" maxlength="48" :placeholder="t('例如：活动奖励')" :disabled="saving" /></label>
            </div>
            <button type="submit" class="secondary-button" :disabled="saving">{{ t('保存积分') }}</button>
          </form>
          <form class="admin-manage-section" @submit.prevent="saveUserCharacterLimit(false)">
            <h3>{{ t('角色数量上限') }}</h3>
            <label class="binding-field"><span>{{ t('独立上限（留空则使用站点默认）') }}</span><input v-model="manageCharLimit" type="number" min="1" max="10000" step="1" :placeholder="t('使用站点默认')" :disabled="saving" /></label>
            <div class="admin-manage-actions">
              <button type="submit" class="secondary-button" :disabled="saving">{{ t('保存上限') }}</button>
              <button v-if="managedUser.characterLimit !== null" type="button" class="text-button" :disabled="saving" @click="saveUserCharacterLimit(true)">{{ t('恢复站点默认') }}</button>
            </div>
          </form>
          <form class="admin-manage-section" @submit.prevent="saveUserEmail">
            <h3>{{ t('更换绑定邮箱') }}</h3>
            <p class="password-rule">{{ t('更改后将立即撤销该用户全部网页会话与游戏登录令牌。') }}</p>
            <label class="binding-field"><span>{{ t('新绑定邮箱') }}</span><input v-model="manageEmail" type="email" maxlength="254" required :disabled="saving" /></label>
            <button type="submit" class="secondary-button" :disabled="saving || manageEmail.trim() === manageInitEmail">{{ t('保存绑定邮箱') }}</button>
          </form>
          <form class="admin-manage-section" @submit.prevent="resetUserPassword">
            <h3>{{ t('重置密码') }}</h3>
            <p class="password-rule">{{ t('重置后将立即撤销该用户全部网页会话与游戏登录令牌。') }}</p>
            <label class="binding-field"><span>{{ t('新密码') }}</span><input v-model="managePassword" type="password" autocomplete="new-password" required :disabled="saving" /></label>
            <p class="password-rule">{{ t('8–128 个字符，须同时包含英文字母、数字和符号；空白不计作符号。') }}</p>
            <button type="submit" class="danger-button" :disabled="saving">{{ t('重置密码') }}</button>
          </form>
        </div>
      </AppModal>

      <LoadingSkeleton v-if="usersBusy" class="panel" label="正在加载用户…" />
      <div v-else-if="userError" class="empty-state panel" role="alert"><button class="secondary-button" type="button" @click="loadUsers">{{ t('重新加载') }}</button></div>
      <div v-else class="panel admin-list"><p v-if="!users.length" class="empty-state">{{ t('没有找到匹配的用户。') }}</p><article v-for="item in users" :key="item.id" class="admin-user"><input type="checkbox" class="bulk-row-check" :checked="selectedUserIds.includes(item.id)" :disabled="saving" :aria-label="item.nickname || item.email" @change="toggleSelectUser(item.id)" /><div class="admin-user-copy"><h2>{{ item.nickname || t('用户') }} <small>#{{ item.id }}{{ item.id === userId ? ` / ${t('你自己')}` : '' }}</small></h2><p>{{ item.email }}</p><div class="admin-status"><span>{{ item.isAdmin ? t('管理员') : t('普通用户') }}</span><span :class="{ 'form-error': item.banned }">{{ item.banned ? t('已封禁') : t('正常') }}</span><span>{{ item.emailVerified ? t('邮箱已验证') : item.verificationRequired ? t('待验证邮箱后登录') : t('邮箱未验证') }}</span><span v-if="item.minecraftLinked" class="mc-verified-badge">{{ t('正版') }}</span><span>{{ t('积分 {score}', { score: item.score }) }}</span><span>{{ item.characterLimit !== null ? t('角色 {count} / {limit}', { count: item.characterCount, limit: item.characterLimit }) : t('角色 {count}（默认上限）', { count: item.characterCount }) }}</span></div></div><div class="admin-actions"><button type="button" class="secondary-button" :disabled="saving" @click="openManageModal(item)">{{ t('管理账号') }}</button><button v-if="!item.emailVerified" type="button" class="secondary-button" :disabled="saving" @click="confirm(item, 'emailVerified')">{{ t('完成邮箱验证') }}</button><button type="button" class="secondary-button" :disabled="saving" @click="confirm(item, 'isAdmin')">{{ t(actionLabel('isAdmin', !item.isAdmin)) }}</button><button type="button" :class="item.banned ? 'secondary-button' : 'danger-button'" :disabled="saving" @click="confirm(item, 'banned')">{{ t(actionLabel('banned', !item.banned)) }}</button></div></article>
        <div class="library-pagination"><button class="secondary-button" type="button" :disabled="userPage <= 1 || saving" @click="turnPage('users', -1)">{{ t('上一页') }}</button><span>{{ t('第 {page} 页，共 {total} 位用户', { page: userPage, total: userTotal }) }}</span><button class="secondary-button" type="button" :disabled="userPage * 20 >= userTotal || saving" @click="turnPage('users', 1)">{{ t('下一页') }}</button></div>
      </div>
    </section>
    <ReportsView v-if="tab === 'reports'" admin :csrf-token="csrfToken" @expired="emit('expired')" />
    <section v-show="tab === 'events'" :aria-label="t('管理记录')">
      <form class="admin-search panel admin-events-filters" @submit.prevent="findEvents">
        <label class="binding-field"><span>{{ t('搜索管理记录') }}</span><input v-model="eventSearch" maxlength="255" :placeholder="t('动作、对象类型、对象编号或操作者')" :disabled="eventsBusy" /></label>
        <label class="binding-field"><span>{{ t('操作动作') }}</span><input v-model="eventActionFilter" maxlength="128" placeholder="user.ban" :disabled="eventsBusy" /></label>
        <label class="binding-field"><span>{{ t('对象类型') }}</span><input v-model="eventTargetFilter" maxlength="64" placeholder="user / texture" :disabled="eventsBusy" /></label>
        <label class="binding-field"><span>{{ t('起始日期') }}</span><input v-model="eventFromDate" type="date" :disabled="eventsBusy" /></label>
        <label class="binding-field"><span>{{ t('结束日期') }}</span><input v-model="eventToDate" type="date" :disabled="eventsBusy" /></label>
        <button type="submit" class="primary-button" :disabled="eventsBusy">{{ t('搜索') }}</button>
        <button type="button" class="secondary-button" :disabled="eventsBusy" @click="loadEvents">{{ t('刷新列表') }}</button>
        <button type="button" class="secondary-button" :disabled="eventsBusy" @click="exportEvents('csv')">{{ t('导出 CSV') }}</button>
        <button type="button" class="secondary-button" :disabled="eventsBusy" @click="exportEvents('json')">{{ t('导出合规 JSON') }}</button>
      </form>
      <div class="admin-record-heading"><p>{{ t('查看用户与站点的管理记录。') }}</p></div>
      <LoadingSkeleton v-if="eventsBusy" class="panel" label="正在加载管理记录…" /><div v-else-if="eventError" class="empty-state panel" role="alert"><button class="secondary-button" type="button" @click="loadEvents">{{ t('重新加载') }}</button></div>
      <div v-else class="panel admin-list"><p v-if="!events.length" class="empty-state">{{ t('暂无管理记录。') }}</p><article v-for="item in events" :key="item.id" class="admin-event"><h2>{{ t(actionNames[item.action] || '其他管理操作') }}</h2><time :datetime="new Date(item.createdAt * 1000).toISOString()">{{ timeLabel(item.createdAt) }}</time><p>{{ t('操作者') }}：{{ item.actorId === '0' ? t('本机初始化') : `#${item.actorId}` }}</p><p>{{ t(targetNames[item.targetType] || '管理对象') }}：{{ item.targetType === 'site' ? t(settingNames[item.targetId] || '站点设置') : item.targetType === 'invitation' ? t('已生成（不显示邀请码）') : item.targetType === 'point_code' ? (item.targetId === 'batch' ? t('批量生成（不显示积分码）') : item.targetId.startsWith('status=') ? item.targetId : `#${item.targetId}`) : `#${item.targetId}` }}</p><div v-if="item.changes?.length" class="admin-change-list"><div v-for="(change, index) in item.changes" :key="index" class="admin-change-row"><strong>{{ changeField(change.field) }}</strong><del>{{ changeValue(change.before, change.field) }}</del><AppIcon name="arrow-right" /><span>{{ changeValue(change.after, change.field) }}</span></div></div></article><div class="library-pagination"><button class="secondary-button" type="button" :disabled="eventPage <= 1" @click="turnPage('events', -1)">{{ t('上一页') }}</button><span>{{ t('第 {page} 页，共 {total} 条记录', { page: eventPage, total: eventTotal }) }}</span><button class="secondary-button" type="button" :disabled="eventPage * 20 >= eventTotal" @click="turnPage('events', 1)">{{ t('下一页') }}</button></div></div>
    </section>
    <PluginWorkspace v-if="tab === 'plugins'" :selected-id="pluginId" @navigate="emit('navigate', $event)" :csrf-token="csrfToken" @expired="emit('expired')" @updated="emit('updated')" />
    <section v-if="tab === 'settings'" class="admin-settings panel" :aria-label="t('站点设置')"><slot name="settings" /></section>
    </div>
  </div>
</template>
