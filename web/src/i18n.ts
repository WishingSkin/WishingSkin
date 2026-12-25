import { ref, watch } from 'vue'
import { interfaceText } from './interfaceAppearance'
import { english } from './i18n.en'
import { traditionalChinese } from './i18n.zh-TW'

export type Locale = 'zh-CN' | 'zh-TW' | 'en'
const storageKey = 'wishingskin-locale'
function storedLocale(): Locale {
  try {
    const raw = localStorage.getItem(storageKey)
    if (raw === 'en' || raw === 'zh-TW') return raw
    return 'zh-CN'
  } catch { return 'zh-CN' }
}
export const locale = ref<Locale>(storedLocale())

export function setLocale(value: string) {
  locale.value = value === 'en' ? 'en' : value === 'zh-TW' ? 'zh-TW' : 'zh-CN'
}

export function t(source: string, params: Record<string, string | number> = {}) {
  const limit = source.match(/^当前角色上限为 (\d+) 个$/)
  if (limit) return t('当前角色上限为 {limit} 个', { limit: limit[1] })
  let fallback = source
  if (locale.value === 'en') {
    const key = Object.hasOwn(english, source) ? source : source + '。'
    if (Object.hasOwn(english, key)) fallback = english[key]!
  } else if (locale.value === 'zh-TW') {
    const key = Object.hasOwn(traditionalChinese, source) ? source : source + '。'
    if (Object.hasOwn(traditionalChinese, key)) fallback = traditionalChinese[key]!
  }
  const text = interfaceText(source, locale.value, fallback)
  return text.replace(/\{(\w+)\}/g, (placeholder, name: string) => Object.hasOwn(params, name) ? String(params[name]) : placeholder)
}

watch(locale, value => {
  document.documentElement.lang = value
  document.cookie = `ws_locale=${value}; Path=/; SameSite=Lax`
  try { localStorage.setItem(storageKey, value) } catch { /* Switching still works without storage. */ }
}, { immediate: true, flush: 'sync' })
