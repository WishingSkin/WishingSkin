import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildHeadCommand,
  deterministicHeadUuid,
  encodeSkinTextureBase64,
  HEAD_COMMAND_VERSIONS,
} from '../src/headCommand.ts'

const sampleUrl = 'https://skin.example.com/textures/abcdef0123456789'

test('builds name and texture head commands for all four MC versions', () => {
  assert.equal(HEAD_COMMAND_VERSIONS.length, 4)

  const byName = {
    '1.20.5+': buildHeadCommand({ version: '1.20.5+', mode: 'name', playerName: 'Steve_01' }),
    '1.16-1.20.4': buildHeadCommand({ version: '1.16-1.20.4', mode: 'name', playerName: 'Steve_01' }),
    '1.13-1.15.2': buildHeadCommand({ version: '1.13-1.15.2', mode: 'name', playerName: 'Steve_01' }),
    '1.8-1.12.2': buildHeadCommand({ version: '1.8-1.12.2', mode: 'name', playerName: 'Steve_01' }),
  }
  assert.equal(byName['1.20.5+'], '/give @p minecraft:player_head[minecraft:profile={name:"Steve_01"}]')
  assert.equal(byName['1.16-1.20.4'], '/give @p minecraft:player_head{SkullOwner:"Steve_01"}')
  assert.equal(byName['1.13-1.15.2'], '/give @p minecraft:player_head{SkullOwner:"Steve_01"}')
  assert.equal(byName['1.8-1.12.2'], '/give @p minecraft:skull 1 3 {SkullOwner:"Steve_01"}')

  const { uuid, intArray } = deterministicHeadUuid(sampleUrl)
  const b64 = encodeSkinTextureBase64(sampleUrl)
  assert.match(uuid, /^[0-9a-f]{8}-[0-9a-f]{4}-3[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)

  const decoded = JSON.parse(Buffer.from(b64, 'base64').toString('utf8'))
  assert.equal(decoded.textures.SKIN.url, sampleUrl)

  const cmd121 = buildHeadCommand({ version: '1.20.5+', mode: 'texture', textureUrl: sampleUrl })
  assert.ok(cmd121.includes(`id:[I;${intArray.join(',')}]`))
  assert.ok(cmd121.includes(`value:"${b64}"`))
  assert.ok(cmd121.startsWith('/give @p minecraft:player_head[minecraft:profile='))

  const cmd120 = buildHeadCommand({ version: '1.16-1.20.4', mode: 'texture', textureUrl: sampleUrl })
  assert.ok(cmd120.includes(`Id:[I;${intArray.join(',')}]`))
  assert.ok(cmd120.includes(`Value:"${b64}"`))

  const cmd114 = buildHeadCommand({ version: '1.13-1.15.2', mode: 'texture', textureUrl: sampleUrl })
  assert.ok(cmd114.includes(`Id:"${uuid}"`))
  assert.ok(cmd114.startsWith('/give @p minecraft:player_head{SkullOwner:'))

  const cmd112 = buildHeadCommand({ version: '1.8-1.12.2', mode: 'texture', textureUrl: sampleUrl })
  assert.ok(cmd112.includes(`Id:"${uuid}"`))
  assert.ok(cmd112.startsWith('/give @p minecraft:skull 1 3 {SkullOwner:'))
})

test('deterministic UUID stays stable and matches between intArray and hex string', () => {
  const a = deterministicHeadUuid(sampleUrl)
  const b = deterministicHeadUuid(sampleUrl)
  assert.deepEqual(a, b)
  const compact = a.intArray.map(n => (n >>> 0).toString(16).padStart(8, '0')).join('')
  assert.equal(a.uuid.replaceAll('-', ''), compact)
})

test('rejects SNBT injection attempts in name, target, and texture URL', () => {
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'name', playerName: 'Steve"}]' }))
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'name', playerName: 'ab' }))
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'name', playerName: 'Steve', target: '@p[name=x]' }))
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'texture', textureUrl: 'javascript:alert(1)' }))
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'texture', textureUrl: 'https://example.com/a"b.png' }))
  assert.throws(() => buildHeadCommand({ version: '1.20.5+', mode: 'texture', textureUrl: 'https://example.com/a\nb.png' }))
})
