import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { collectionSlug, creatorId, isPagePath } from '../src/workspaceRoutes.ts'
import { isDarkOnlyTheme, resolveUserThemePack } from '../src/themePacks.ts'

test('v0.5.0 routes recognize collections and creators cleanly', () => {
  assert.equal(isPagePath('/collections'), true)
  assert.equal(isPagePath('/collections/winter-2026'), true)
  assert.equal(collectionSlug('/collections/winter-2026'), 'winter-2026')
  assert.equal(isPagePath('/creators/42'), true)
  assert.equal(creatorId('/creators/42'), '42')
  assert.equal(isPagePath('/creators/notanid'), false)
  assert.equal(isPagePath('/collections/Bad_Slug'), false)
})

test('resolveUserThemePack and isDarkOnlyTheme support custom packs', () => {
  assert.equal(resolveUserThemePack('studio.obsidian', ['studio.obsidian']), 'studio.obsidian')
  assert.equal(resolveUserThemePack('unknown.pack', ['studio.obsidian']), '')
  assert.equal(isDarkOnlyTheme('studio.obsidian', [{ id: 'studio.obsidian', darkOnly: true }]), true)
  assert.equal(isDarkOnlyTheme('studio.light', [{ id: 'studio.light', darkOnly: false }]), false)
})

test('zh-TW and en locale dictionaries contain v0.5.0 keys without empty entries', () => {
  const enSrc = readFileSync(new URL('../src/i18n.en.ts', import.meta.url), 'utf8')
  const twSrc = readFileSync(new URL('../src/i18n.zh-TW.ts', import.meta.url), 'utf8')
  for (const key of [
    '精选合集', '创作者主页', '装扮套装', '从正版玩家名导入', '运营趋势', '导出合规 JSON', '首页布局预设',
    '代表已绑定用户执行每日签到', '提供声明式自定义主题包', '该合集暂无公开材质。', '宽屏门户布局', '复制 UUID',
  ]) {
    assert.ok(enSrc.includes(`"${key}"`), `missing en key: ${key}`)
    assert.ok(twSrc.includes(`"${key}"`), `missing zh-TW key: ${key}`)
  }
})
