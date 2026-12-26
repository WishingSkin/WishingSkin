<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import CopyButton from './CopyButton.vue'
import {
  buildHeadCommand,
  HEAD_COMMAND_STORAGE_KEY,
  HEAD_COMMAND_VERSIONS,
  isHeadCommandVersion,
  type HeadCommandMode,
  type HeadCommandVersion,
} from '../headCommand'
import { t } from '../i18n'

const props = defineProps<{
  playerName?: string
  skinHash?: string
}>()

function readSavedVersion(): HeadCommandVersion {
  try {
    const saved = window.localStorage.getItem(HEAD_COMMAND_STORAGE_KEY)
    if (isHeadCommandVersion(saved)) return saved
  } catch {
    // Ignore storage access errors.
  }
  return '1.20.5+'
}

const version = ref<HeadCommandVersion>(typeof window !== 'undefined' ? readSavedVersion() : '1.20.5+')
const validName = computed(() => /^[A-Za-z0-9_]{3,16}$/.test((props.playerName || '').trim()))
const textureUrl = computed(() => {
  if (!props.skinHash || typeof window === 'undefined') return ''
  return `${window.location.origin}/textures/${encodeURIComponent(props.skinHash)}`
})
const hasTexture = computed(() => !!textureUrl.value)

const mode = ref<HeadCommandMode>(validName.value ? 'name' : 'texture')

watch([validName, hasTexture], ([canName, canTex]) => {
  if (mode.value === 'name' && !canName && canTex) mode.value = 'texture'
  else if (mode.value === 'texture' && !canTex && canName) mode.value = 'name'
})

watch(version, next => {
  try {
    window.localStorage.setItem(HEAD_COMMAND_STORAGE_KEY, next)
  } catch {
    // Ignore storage quota / privacy mode errors.
  }
})

const commandResult = computed(() => {
  try {
    if (mode.value === 'name' && validName.value) {
      return { command: buildHeadCommand({ version: version.value, mode: 'name', playerName: props.playerName }), error: '' }
    }
    if (mode.value === 'texture' && hasTexture.value) {
      return { command: buildHeadCommand({ version: version.value, mode: 'texture', textureUrl: textureUrl.value }), error: '' }
    }
    return { command: '', error: '' }
  } catch {
    return { command: '', error: '无法生成该格式的头颅指令' }
  }
})
</script>

<template>
  <details v-if="validName || hasTexture" class="texture-sources head-command-panel">
    <summary>{{ t('快速获取头颅指令') }}</summary>
    <div class="head-command-body">
      <div class="head-command-controls">
        <label class="binding-field">
          <span>{{ t('Minecraft 版本') }}</span>
          <select v-model="version">
            <option v-for="item in HEAD_COMMAND_VERSIONS" :key="item.id" :value="item.id">{{ item.label }}</option>
          </select>
        </label>
        <div v-if="validName && hasTexture" class="segmented head-command-modes" role="group" :aria-label="t('头颅指令来源')">
          <label><input v-model="mode" type="radio" value="name" />{{ t('按角色名') }}</label>
          <label><input v-model="mode" type="radio" value="texture" />{{ t('按贴图地址') }}</label>
        </div>
      </div>
      <div v-if="commandResult.command" class="head-command-output">
        <textarea :value="commandResult.command" readonly rows="2" :aria-label="t('获取头颅 /give 指令')" spellcheck="false"></textarea>
        <CopyButton :text="commandResult.command" :label="t('复制指令')" variant="text" />
      </div>
      <p v-else-if="commandResult.error" class="form-error">{{ t(commandResult.error) }}</p>
      <p class="password-rule">
        {{ t('“按角色名”依赖游戏内接入的外置登录或 CustomSkinLoader / Mojang 解析；“按贴图地址”内嵌本站直链（原版离线需客户端允许访问本站域名）。') }}
      </p>
    </div>
  </details>
</template>
