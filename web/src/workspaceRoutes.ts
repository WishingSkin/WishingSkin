import pageRoutes from '../../internal/httpapi/page_routes.json' with { type: 'json' }

export type AdminTab = 'users' | 'characters' | 'wardrobe' | 'resources' | 'reports' | 'events' | 'settings' | 'plugins'
export type SettingsTab = 'site' | 'appearance' | 'services' | 'operations'

export function normalizePath(path: string) {
  const normalized = path.replace(/\/+/g, '/') || '/'
  return normalized.length > 1 ? normalized.replace(/\/$/, '') : normalized
}

export function canonicalWorkspaceURL(path: string, search = '') {
  let pathname = normalizePath(path)
  const params = new URLSearchParams(search)
  if (pathname === '/user/materials') {
    const tab = params.get('tab')
    pathname = tab === 'upload' ? '/user/resources/upload' : pageRoutes.aliases['/user/materials']
    params.delete('tab')
    if (tab === 'skin' || tab === 'cape') params.set('kind', tab)
  }
  pathname = (pageRoutes.aliases as Record<string, string>)[pathname] || pathname
  const query = params.toString()
  return pathname + (query ? `?${query}` : '')
}

const pagePaths = new Set(pageRoutes.paths)
const libraryPagePattern = new RegExp(pageRoutes.libraryPath)
const creatorPagePattern = new RegExp(pageRoutes.creatorPath)
const collectionPagePattern = new RegExp(pageRoutes.collectionPath)
const pluginPagePattern = new RegExp(pageRoutes.pluginPath)
const userToolPagePattern = new RegExp(pageRoutes.userToolPath)

export function libraryItemId(path: string) {
  const normalized = normalizePath(path)
  return libraryPagePattern.test(normalized) ? normalized.slice('/library/'.length) : ''
}

export function libraryItemPath(id: string) {
  return id ? `/library/${encodeURIComponent(id)}` : '/library'
}

export function creatorId(path: string) {
  const normalized = normalizePath(path)
  return creatorPagePattern.test(normalized) ? normalized.slice('/creators/'.length) : ''
}

export function creatorPath(id: string | number) {
  return id ? `/creators/${encodeURIComponent(String(id))}` : '/library'
}

export function collectionSlug(path: string) {
  const normalized = normalizePath(path)
  if (!collectionPagePattern.test(normalized)) return ''
  const slug = normalized.slice('/collections/'.length)
  return slug.length <= 64 ? slug : ''
}

export function collectionPath(slug = '') {
  return slug ? `/collections/${encodeURIComponent(slug)}` : '/collections'
}

export function userToolPath(pluginId = '', frontendId = '') {
  return pluginId && frontendId ? `/user/tools/${encodeURIComponent(pluginId)}/${encodeURIComponent(frontendId)}` : '/user/tools'
}

export function userToolRoute(path: string) {
  const normalized = canonicalWorkspaceURL(path)
  if (!userToolPagePattern.test(normalized)) return null
  const [pluginId = '', frontendId = ''] = normalized.slice('/user/tools/'.length).split('/')
  if (!pluginId || !frontendId || pluginId.length > 64 || frontendId.length > 64) return null
  return { pluginId, frontendId }
}

export function isPagePath(path: string) {
  const normalized = normalizePath(path)
  const canonical = (pageRoutes.aliases as Record<string, string>)[normalized] || normalized
  return pagePaths.has(canonical) || libraryPagePattern.test(canonical) || creatorPagePattern.test(canonical) || (collectionPagePattern.test(canonical) && canonical.slice('/collections/'.length).length <= 64) || (pluginPagePattern.test(canonical) && canonical.slice('/admin/plugins/'.length).length <= 64) || !!userToolRoute(canonical)
}

export function isProtectedPath(path: string) {
  return path === '/user' || path.startsWith('/user/') || path === '/admin' || path.startsWith('/admin/')
}

export function resourcePath(view: 'browse' | 'upload', kind = '') {
  return view === 'upload' ? '/user/resources/upload' : '/user/resources' + (kind ? `?kind=${encodeURIComponent(kind)}` : '')
}

export function adminPath(tab: AdminTab) {
  return tab === 'settings' ? '/admin/settings/site' : `/admin/${tab}`
}

export function adminRoute(path: string) {
  const normalized = canonicalWorkspaceURL(path)
  if (!normalized.startsWith('/admin/') || !isPagePath(normalized)) return null
  const parts = normalized.split('/')
  const tab = parts[2] as AdminTab
  const settingsTab: SettingsTab = tab === 'settings' ? parts[3] as SettingsTab : 'site'
  const pluginId = tab === 'plugins' ? parts[3] || '' : ''
  return { tab, settingsTab, pluginId }
}

// Keep each workspace's heading and navigation still when only its panel changes.
export function navigationRegion(from: string, to: string) {
  if (from === to) return ''
  const inLibrary = (path: string) => path === '/library' || libraryPagePattern.test(path)
  if (inLibrary(from) && inLibrary(to)) return ''
  const within = (prefix: string) => [from, to].every(path => path === prefix || path.startsWith(prefix + '/'))
  if (within('/user/account')) return '[data-panel-region="account"]'
  if (within('/user/resources')) return '[data-panel-region="resources"]'
  if (within('/user/tools')) return '[data-panel-region="tools"]'
  if (within('/admin/settings')) return '[data-panel-region="settings"]'
  if (within('/admin/plugins')) return '[data-panel-region="plugins"]'
  if (within('/admin')) return '[data-panel-region="admin"]'
  return '.workspace-content, .public-home-page, .login-layout, .public-library-layout, .access-layout, .not-found-layout, .collections-layout, .creator-layout'
}
