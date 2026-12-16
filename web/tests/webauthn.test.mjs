import assert from 'node:assert/strict'
import { test } from 'node:test'
import { base64UrlToBytes, bytesToBase64Url, decodeCreationOptions, decodeRequestOptions } from '../src/webauthn.ts'

test('webauthn base64url round-trip handles padding and URL-safe characters', () => {
  const sample = new Uint8Array([0, 15, 250, 251, 255, 62, 63, 128, 19])
  const encoded = bytesToBase64Url(sample)
  assert.equal(encoded.includes('+'), false)
  assert.equal(encoded.includes('/'), false)
  assert.equal(encoded.includes('='), false)
  assert.deepEqual(base64UrlToBytes(encoded), sample)
})

test('webauthn option decoders convert challenge and credential ids into ArrayBuffers', () => {
  const challenge = bytesToBase64Url(new Uint8Array([1, 2, 3, 4]))
  const userId = bytesToBase64Url(new Uint8Array([42]))
  const credId = bytesToBase64Url(new Uint8Array([9, 8, 7]))

  const creation = decodeCreationOptions({
    rp: { id: 'example.test', name: 'WishingSkin' },
    user: { id: userId, name: 'u@example.test', displayName: 'Player' },
    challenge,
    excludeCredentials: [{ type: 'public-key', id: credId, transports: ['internal'] }],
  })
  assert.ok(creation.challenge instanceof ArrayBuffer)
  assert.ok(creation.user.id instanceof ArrayBuffer)
  assert.ok(creation.excludeCredentials?.[0]?.id instanceof ArrayBuffer)

  const request = decodeRequestOptions({
    rpId: 'example.test',
    challenge,
    allowCredentials: [{ type: 'public-key', id: credId }],
  })
  assert.ok(request.challenge instanceof ArrayBuffer)
  assert.ok(request.allowCredentials?.[0]?.id instanceof ArrayBuffer)
})
