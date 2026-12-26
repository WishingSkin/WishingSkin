export type HeadCommandVersion = '1.20.5+' | '1.16-1.20.4' | '1.13-1.15.2' | '1.8-1.12.2'
export type HeadCommandMode = 'name' | 'texture'

export const HEAD_COMMAND_VERSIONS: { id: HeadCommandVersion; label: string }[] = [
  { id: '1.20.5+', label: '1.20.5 / 1.21+' },
  { id: '1.16-1.20.4', label: '1.16 – 1.20.4' },
  { id: '1.13-1.15.2', label: '1.13 – 1.15.2' },
  { id: '1.8-1.12.2', label: '1.8 – 1.12.2' },
]

export const HEAD_COMMAND_STORAGE_KEY = 'ws_head_cmd_version'

const PLAYER_NAME_RE = /^[A-Za-z0-9_]{3,16}$/
const SELECTOR_RE = /^@(?:p|s|a|r)$/
const UNSAFE_URL_CHAR_RE = /[\s\u0000-\u001f\u007f"'\\{}[\]]/

function fnv1a32(input: string, seed: number): number {
  let hash = seed >>> 0
  for (let i = 0; i < input.length; i++) {
    hash ^= input.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193) >>> 0
  }
  return hash >>> 0
}

export function deterministicHeadUuid(seed: string): { uuid: string; intArray: [number, number, number, number] } {
  const s = seed || 'WishingSkinHead'
  const w0 = fnv1a32(`0:${s}`, 0x811c9dc5)
  const w1 = fnv1a32(`1:${s}`, 0x9e3779b9)
  const w2 = fnv1a32(`2:${s}`, 0x85ebca6b)
  const w3 = fnv1a32(`3:${s}`, 0xc2b2ae35)

  // Stamp RFC 4122 version 3 and variant bits so both UUID string and int array stay identical.
  const b1 = ((w1 & 0xffff0fff) | 0x00003000) >>> 0
  const b2 = ((w2 & 0x3fffffff) | 0x80000000) >>> 0

  const h0 = w0.toString(16).padStart(8, '0')
  const h1 = b1.toString(16).padStart(8, '0')
  const h2 = b2.toString(16).padStart(8, '0')
  const h3 = w3.toString(16).padStart(8, '0')
  const uuid = `${h0}-${h1.slice(0, 4)}-${h1.slice(4)}-${h2.slice(0, 4)}-${h2.slice(4)}${h3}`
  return {
    uuid,
    intArray: [w0 | 0, b1 | 0, b2 | 0, w3 | 0],
  }
}

function bytesToBase64(bytes: Uint8Array): string {
  if (typeof btoa === 'function') {
    let binary = ''
    for (let i = 0; i < bytes.length; i++) {
      binary += String.fromCharCode(bytes[i]!)
    }
    return btoa(binary)
  }
  const buf = (globalThis as { Buffer?: { from(input: Uint8Array): { toString(enc: string): string } } }).Buffer
  if (buf) return buf.from(bytes).toString('base64')
  throw new Error('Base64 encoding unavailable')
}

export function validateTextureUrl(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed || UNSAFE_URL_CHAR_RE.test(trimmed)) {
    throw new Error('Invalid texture URL')
  }
  let parsed: URL
  try {
    parsed = new URL(trimmed)
  } catch {
    throw new Error('Invalid texture URL')
  }
  if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') {
    throw new Error('Texture URL must use http or https')
  }
  if (!parsed.hostname) {
    throw new Error('Invalid texture URL host')
  }
  const normalized = parsed.toString()
  if (UNSAFE_URL_CHAR_RE.test(normalized)) {
    throw new Error('Invalid texture URL')
  }
  return normalized
}

export function validateTarget(raw?: string): string {
  const target = (raw ?? '@p').trim() || '@p'
  if (SELECTOR_RE.test(target) || PLAYER_NAME_RE.test(target)) return target
  throw new Error('Invalid command target')
}

export function encodeSkinTextureBase64(textureUrl: string): string {
  const safeUrl = validateTextureUrl(textureUrl)
  const payload = JSON.stringify({ textures: { SKIN: { url: safeUrl } } })
  return bytesToBase64(new TextEncoder().encode(payload))
}

export interface HeadCommandOptions {
  version: HeadCommandVersion
  mode: HeadCommandMode
  playerName?: string
  textureUrl?: string
  target?: string
}

export function buildHeadCommand(options: HeadCommandOptions): string {
  const target = validateTarget(options.target)
  const { version, mode } = options

  if (mode === 'name') {
    const name = (options.playerName ?? '').trim()
    if (!PLAYER_NAME_RE.test(name)) {
      throw new Error('Invalid Minecraft player name')
    }
    switch (version) {
      case '1.20.5+':
        return `/give ${target} minecraft:player_head[minecraft:profile={name:"${name}"}]`
      case '1.16-1.20.4':
      case '1.13-1.15.2':
        return `/give ${target} minecraft:player_head{SkullOwner:"${name}"}`
      case '1.8-1.12.2':
        return `/give ${target} minecraft:skull 1 3 {SkullOwner:"${name}"}`
    }
  }

  const safeUrl = validateTextureUrl(options.textureUrl ?? '')
  const b64 = encodeSkinTextureBase64(safeUrl)
  const { uuid, intArray } = deterministicHeadUuid(safeUrl)
  const intList = `[I;${intArray.join(',')}]`

  switch (version) {
    case '1.20.5+':
      return `/give ${target} minecraft:player_head[minecraft:profile={id:${intList},properties:[{name:"textures",value:"${b64}"}]}]`
    case '1.16-1.20.4':
      return `/give ${target} minecraft:player_head{SkullOwner:{Id:${intList},Properties:{textures:[{Value:"${b64}"}]}}}`
    case '1.13-1.15.2':
      return `/give ${target} minecraft:player_head{SkullOwner:{Id:"${uuid}",Properties:{textures:[{Value:"${b64}"}]}}}`
    case '1.8-1.12.2':
      return `/give ${target} minecraft:skull 1 3 {SkullOwner:{Id:"${uuid}",Properties:{textures:[{Value:"${b64}"}]}}}`
  }
}

export function isHeadCommandVersion(value: string | null | undefined): value is HeadCommandVersion {
  return HEAD_COMMAND_VERSIONS.some(v => v.id === value)
}
