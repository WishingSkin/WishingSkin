export interface WebAuthnDescriptorJSON {
  type: 'public-key'
  id: string
  transports?: string[]
}

export interface WebAuthnRegistrationPayload {
  id: string
  rawId: string
  response: {
    clientDataJSON: string
    attestationObject: string
    transports: string[]
  }
}

export interface WebAuthnAssertionPayload {
  id: string
  rawId: string
  response: {
    clientDataJSON: string
    authenticatorData: string
    signature: string
    userHandle: string
  }
}

export function isPasskeySupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof PublicKeyCredential !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    !!navigator.credentials &&
    typeof navigator.credentials.create === 'function' &&
    typeof navigator.credentials.get === 'function'
  )
}

export function base64UrlToBytes(input: string): Uint8Array {
  const padded = input.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (input.length % 4)) % 4)
  const binary = atob(padded)
  const out = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) {
    out[i] = binary.charCodeAt(i)
  }
  return out
}

export function bytesToBase64Url(input: ArrayBuffer | Uint8Array): string {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input)
  let binary = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

function toBufferSource(bytes: Uint8Array): ArrayBuffer {
  const copy = new ArrayBuffer(bytes.byteLength)
  new Uint8Array(copy).set(bytes)
  return copy
}

export function decodeCreationOptions(publicKey: Record<string, any>): PublicKeyCredentialCreationOptions {
  const excludeCredentials = Array.isArray(publicKey.excludeCredentials)
    ? (publicKey.excludeCredentials as WebAuthnDescriptorJSON[]).map(item => ({
        type: 'public-key' as const,
        id: toBufferSource(base64UrlToBytes(item.id)),
        ...(Array.isArray(item.transports) && item.transports.length
          ? { transports: item.transports as AuthenticatorTransport[] }
          : {}),
      }))
    : undefined
  return {
    ...publicKey,
    challenge: toBufferSource(base64UrlToBytes(String(publicKey.challenge || ''))),
    user: {
      ...publicKey.user,
      id: toBufferSource(base64UrlToBytes(String(publicKey.user?.id || ''))),
    },
    ...(excludeCredentials ? { excludeCredentials } : {}),
  } as PublicKeyCredentialCreationOptions
}

export function decodeRequestOptions(publicKey: Record<string, any>): PublicKeyCredentialRequestOptions {
  const allowCredentials = Array.isArray(publicKey.allowCredentials)
    ? (publicKey.allowCredentials as WebAuthnDescriptorJSON[]).map(item => ({
        type: 'public-key' as const,
        id: toBufferSource(base64UrlToBytes(item.id)),
        ...(Array.isArray(item.transports) && item.transports.length
          ? { transports: item.transports as AuthenticatorTransport[] }
          : {}),
      }))
    : undefined
  return {
    ...publicKey,
    challenge: toBufferSource(base64UrlToBytes(String(publicKey.challenge || ''))),
    ...(allowCredentials ? { allowCredentials } : {}),
  } as PublicKeyCredentialRequestOptions
}

export async function startPasskeyRegistration(publicKey: Record<string, any>): Promise<WebAuthnRegistrationPayload> {
  if (!isPasskeySupported()) {
    throw new Error('当前浏览器不支持 Passkey (WebAuthn)')
  }
  const options = decodeCreationOptions(publicKey)
  const cred = (await navigator.credentials.create({ publicKey: options })) as PublicKeyCredential | null
  if (!cred) {
    throw new Error('已取消 Passkey 创建')
  }
  const resp = cred.response as AuthenticatorAttestationResponse
  const transports = typeof resp.getTransports === 'function' ? resp.getTransports() : []
  return {
    id: cred.id,
    rawId: bytesToBase64Url(cred.rawId),
    response: {
      clientDataJSON: bytesToBase64Url(resp.clientDataJSON),
      attestationObject: bytesToBase64Url(resp.attestationObject),
      transports,
    },
  }
}

export async function startPasskeyAuthentication(publicKey: Record<string, any>): Promise<WebAuthnAssertionPayload> {
  if (!isPasskeySupported()) {
    throw new Error('当前浏览器不支持 Passkey (WebAuthn)')
  }
  const options = decodeRequestOptions(publicKey)
  const cred = (await navigator.credentials.get({ publicKey: options })) as PublicKeyCredential | null
  if (!cred) {
    throw new Error('已取消 Passkey 验证')
  }
  const resp = cred.response as AuthenticatorAssertionResponse
  return {
    id: cred.id,
    rawId: bytesToBase64Url(cred.rawId),
    response: {
      clientDataJSON: bytesToBase64Url(resp.clientDataJSON),
      authenticatorData: bytesToBase64Url(resp.authenticatorData),
      signature: bytesToBase64Url(resp.signature),
      userHandle: resp.userHandle ? bytesToBase64Url(resp.userHandle) : '',
    },
  }
}
