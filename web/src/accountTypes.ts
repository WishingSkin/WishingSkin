import type { PointRules } from './pointTypes'
import type { FontPreset, FontScope, LayoutPreset } from './themePacks'

export interface PublicThemePackParticles {
  motion: 'fall' | 'rise' | 'float'
  count: number
  sizePx: number
  assetKey?: string
}

export interface PublicThemePack {
  id: string
  version: string
  nameZh: string
  nameEn: string
  descriptionZh?: string
  descriptionEn?: string
  author?: string
  darkOnly?: boolean
  swatches: [string, string, string, string]
  lightTokens?: Record<string, string>
  darkTokens?: Record<string, string>
  surfaceEffect?: string
  surfaceOpacity?: number
  surfaceBlur?: number
  fontPreset?: string
  layoutPreset?: LayoutPreset
  particles?: { light?: PublicThemePackParticles; dark?: PublicThemePackParticles }
  lightSceneUrl?: string
  darkSceneUrl?: string
  particleAssetUrls?: Record<string, string>
  assetsVersion: string
  sourcePluginId?: string
  updatedAt: number
}

export interface PublicThemeAssets {
  version: string
  sourceName?: string
  importedAt?: string
  count: number
  keys: string[]
}

export interface PublicThemeFont {
  version: string
  fileName?: string
  size?: number
  uploadedAt?: string
  url?: string
}

export interface Appearance {
  logoImage: string
  accent: 'blue' | 'green' | 'violet' | 'rose' | 'orange' | 'teal' | 'gray'
  defaultTheme: 'light' | 'dark' | 'system'
  themePack?: string
  layoutPreset?: LayoutPreset
  surfaceEffect?: 'solid' | 'translucent' | 'glass'
  surfaceOpacity?: number
  surfaceBlur?: number
  allowUserTheme?: boolean
  disableParticles?: boolean
  fontPreset?: FontPreset
  fontScope?: FontScope
  customFontUrl?: string
  customFontFamily?: string
  advanced?: AdvancedAppearance
}

export interface AdvancedAppearance {
  light: Record<string, string>
  dark: Record<string, string>
  copy: Record<string, string>
  localizedCopy: Record<'zh-CN' | 'zh-TW' | 'en', Record<string, string>>
  icons: Record<string, string>
}

export interface HomepageFeature { title: string; body: string; href: string; icon?: string; iconImage?: string }
export interface HomepageBlock { id: string; name?: string; image?: string; imageAlt?: string; source?: '' | 'trending' | 'likes' | 'collections' | 'featured_collections'; kind: 'intro' | 'features' | 'notice' | 'cta' | 'showcase'; enabled: boolean; title: string; body: string; buttonLabel: string; buttonHref: string; features?: HomepageFeature[]; iconImage?: string }
export interface HomepageSettings { blocks: HomepageBlock[]; background?: { image?: string; imageUrl?: string; overlay: number } }

export interface SiteAccess {
  contentPolicy?: {
    reviewUploads: boolean
    categories: string[]
    maxSkinWidth?: number
    maxCapeWidth?: number
    maxFileBytes?: number
  }
  loginImageUrl?: string
  oidcProviders?: { id: string; name: string }[]
  oidc?: { enabled: boolean; name: string }
  appearance: Appearance
  customThemePacks?: PublicThemePack[]
  themeAssets?: PublicThemeAssets
  themeFont?: PublicThemeFont
  homepage: HomepageSettings
  noticeFormat: 'plain' | 'markdown' | ''
  noticeHtml: string
  points: PointRules
  name: string
  tagline: string
  footer: string
  notice: string
  registration: 'closed' | 'open' | 'invitation'
  randomUserIds?: boolean
  emailDomains: string[]
  blockedEmailDomains?: string[]
  manualEmailVerification?: boolean
  mailEnabled: boolean
  turnstileSiteKey: string
  characterLimit?: number
  yggNonEmailLogin?: boolean
}

export type AccessMode = 'register' | 'mail' | 'verify' | 'reset' | 'change-email'
