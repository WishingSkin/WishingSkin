<script setup lang="ts">
import LoadingSkeleton from './LoadingSkeleton.vue'
import CopyButton from './CopyButton.vue'
import { feedbackRef, toast } from '../feedback'
import { computed, onMounted, ref } from 'vue'
import { authlibInjectorDragUrl } from '../formatBytes'
import { t } from '../i18n'

const props = defineProps<{ nonEmailLogin?: boolean }>()

interface ServerIntegration {
  yggdrasilUrl: string
  prefetchedBase64: string
  jvmFlag: string
  jvmFlagPrefetched: string
  authlibInjectorDownloads: {
    officialSite: string
    officialLatestJson: string
    mirrorLatestJson: string
    githubReleases: string
  }
}

interface Configuration {
  authlibInjector: string
  cslRoot: string
  skinTemplate: string
  capeTemplate: string
  customSkinLoader: object
  serverIntegration?: ServerIntegration
}

const config = ref<Configuration | null>(null)
const dragAuthlibUrl = computed(() => config.value ? authlibInjectorDragUrl(config.value.authlibInjector) : '')
const busy = ref(false)
const error = feedbackRef('error')

const serverType = ref<'paper' | 'fabric' | 'velocity' | 'bungeecord'>('paper')
const injectorJarPath = ref('/opt/mc/authlib-injector.jar')
const serverJarName = ref('server.jar')
const maxRam = ref('4G')
const usePrefetched = ref(true)

const authlibJvmArg = computed(() => {
  const srv = config.value?.serverIntegration
  const apiUrl = srv?.yggdrasilUrl || config.value?.authlibInjector || ''
  if (!apiUrl) return ''
  const jar = injectorJarPath.value.trim() || '/opt/mc/authlib-injector.jar'
  let flag = `-javaagent:${jar}=${apiUrl}`
  if (usePrefetched.value && srv?.prefetchedBase64) {
    flag += ` -Dauthlibinjector.yggdrasil.prefetched=${srv.prefetchedBase64}`
  }
  return flag
})

const startupCommand = computed(() => {
  if (!authlibJvmArg.value) return ''
  const ram = maxRam.value.trim() || '4G'
  const jar = serverJarName.value.trim() || 'server.jar'
  switch (serverType.value) {
    case 'velocity':
      return `java -Xms1G -Xmx${ram} -XX:+UseG1GC -XX:+UnlockExperimentalVMOptions -XX:+ParallelRefProcEnabled ${authlibJvmArg.value} -jar ${jar}`
    case 'bungeecord':
      return `java -Xms512M -Xmx${ram} ${authlibJvmArg.value} -jar ${jar}`
    case 'fabric':
      return `java -Xms2G -Xmx${ram} ${authlibJvmArg.value} -jar ${jar} nogui`
    default:
      return `java -Xms2G -Xmx${ram} -XX:+UseG1GC ${authlibJvmArg.value} -jar ${jar} --nogui`
  }
})

const downloadCurlMirror = computed(() => {
  const target = injectorJarPath.value.trim() || '/opt/mc/authlib-injector.jar'
  const mirrorUrl = config.value?.serverIntegration?.authlibInjectorDownloads?.mirrorLatestJson || 'https://bmclapi2.bangbang93.com/mirrors/authlib-injector/artifact/latest.json'
  return `curl -fsSL ${mirrorUrl} | python3 -c "import sys,json,urllib.request; d=json.load(sys.stdin); urllib.request.urlretrieve(d['download_url'], '${target}')"`
})

const downloadCurlOfficial = computed(() => {
  const target = injectorJarPath.value.trim() || '/opt/mc/authlib-injector.jar'
  const officialUrl = config.value?.serverIntegration?.authlibInjectorDownloads?.officialLatestJson || 'https://authlib-injector.yushi.moe/artifact/latest.json'
  return `curl -fsSL ${officialUrl} | python3 -c "import sys,json,urllib.request; d=json.load(sys.stdin); urllib.request.urlretrieve(d['download_url'], '${target}')"`
})

async function load() {
  if (busy.value) return
  busy.value = true; error.value = ''
  try {
    const response = await fetch('/api/integration')
    if (!response.ok) { error.value = '暂时无法读取接入配置'; return }
    config.value = await response.json()
  } catch { error.value = '暂时无法读取接入配置' }
  finally { busy.value = false }
}

async function copy(value: string) {
  try { await navigator.clipboard.writeText(value); toast('已复制。') }
  catch { toast('无法自动复制，请选择并复制文本。', 'error') }
}

function download() {
  if (!config.value) return
  const url = URL.createObjectURL(new Blob([JSON.stringify(config.value.customSkinLoader, null, 2) + '\n'], { type: 'application/json' }))
  const link = document.createElement('a')
  link.href = url; link.download = 'CustomSkinLoader.json'; link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

onMounted(load)
</script>

<template>
  <section class="integration-panel panel" :aria-label="t('游戏接入')">
    <h2>{{ t('游戏接入') }}</h2>
    <p>{{ t('使用 authlib-injector 进行游戏外置登录，或通过 CustomSkinLoader / 传统链接加载皮肤和披风。') }}</p>
    <LoadingSkeleton v-if="busy" label="正在加载…" :count="2" />
    <div v-else-if="error"><button class="text-button" type="button" @click="load">{{ t('重试') }}</button></div>
    <template v-else-if="config">
      <div v-if="dragAuthlibUrl" class="integration-drag-box">
        <a
          class="primary-button authlib-drag-link"
          :href="dragAuthlibUrl"
          draggable="true"
          @click.prevent="copy(config.authlibInjector)"
        >{{ t('拖拽到启动器快捷接入') }}</a>
        <p>{{ t('将上方按钮直接拖入 HMCL、PCL2 或 BakaXL 等启动器即可自动配置外置登录；点击则复制地址。') }}</p>
      </div>
      <div v-for="item in [{ label: '外置登录地址', value: config.authlibInjector }, { label: 'CustomSkinLoader 根地址', value: config.cslRoot }, { label: '传统皮肤地址模板', value: config.skinTemplate }, { label: '传统披风地址模板', value: config.capeTemplate }]" :key="item.label" class="integration-address">
        <label class="binding-field"><span>{{ t(item.label) }}</span><input :value="item.value" readonly spellcheck="false" /></label>
        <CopyButton :text="item.value" :label="t('复制{label}', { label: t(item.label) })" />
      </div>
      <p>{{ t('使用传统链接模板时，请将 {USERNAME} 替换为游戏角色名。') }}</p>
      <p class="integration-login-mode">{{ props.nonEmailLogin ? t('当前站点已开启非邮箱登录：在启动器外置登录界面既可填账号邮箱，也可直接填游戏角色名。') : t('当前站点需使用账号邮箱与密码在启动器内登录。') }}</p>
      <button class="secondary-button" type="button" @click="download">{{ t('下载 CustomSkinLoader 配置') }}</button>
      <p>{{ t('生成的配置会优先从本站加载外观，未命中时再回退至 Mojang。合并前建议备份原配置。') }}</p>

      <details v-if="config.serverIntegration" class="server-integration-box" open>
        <summary>{{ t('服务端联机接入辅助（authlib-injector 参数与下载）') }}</summary>
        <div class="server-int-body">
          <p class="password-rule">{{ t('在服务端或代理端添加 authlib-injector 启动参数并保持 online-mode=true，即可让玩家使用本皮肤站账号与正版验证风格协议联机。') }}</p>

          <div class="server-tabs" role="tablist" :aria-label="t('服务端架构')">
            <button v-for="item in ([['paper', 'Paper / Purpur / Spigot'], ['fabric', 'Fabric / NeoForge'], ['velocity', 'Velocity 代理'], ['bungeecord', 'BungeeCord / Waterfall']] as const)" :key="item[0]" type="button" class="secondary-button" :class="{ active: serverType === item[0] }" @click="serverType = item[0]">{{ t(item[1]) }}</button>
          </div>

          <div class="server-params-grid">
            <label class="binding-field"><span>{{ t('authlib-injector.jar 路径') }}</span><input v-model="injectorJarPath" spellcheck="false" /></label>
            <label class="binding-field"><span>{{ t('服务端核心 JAR 文件名') }}</span><input v-model="serverJarName" spellcheck="false" /></label>
            <label class="binding-field"><span>{{ t('最大内存 (-Xmx)') }}</span><input v-model="maxRam" spellcheck="false" placeholder="4G" /></label>
          </div>

          <label v-if="config.serverIntegration.prefetchedBase64" class="visibility-choice">
            <input v-model="usePrefetched" type="checkbox" />
            <span><strong>{{ t('附带 prefetched 元数据参数（推荐）') }}</strong><small>{{ t('将 Yggdrasil 公钥元数据直接内联到启动参数，防止服务端启动阶段因网络波动无法拉取站点元数据。') }}</small></span>
          </label>

          <div class="integration-address">
            <label class="binding-field"><span>{{ t('JVM 启动参数片段') }}</span><textarea :value="authlibJvmArg" rows="2" readonly spellcheck="false"></textarea></label>
            <CopyButton :text="authlibJvmArg" :label="t('复制 JVM 参数')" />
          </div>

          <div class="integration-address">
            <label class="binding-field"><span>{{ t('完整启动命令示例') }}</span><textarea :value="startupCommand" rows="3" readonly spellcheck="false"></textarea></label>
            <CopyButton :text="startupCommand" :label="t('复制启动命令')" />
          </div>

          <p v-if="serverType === 'velocity'" class="password-rule">{{ t('Velocity 提示：请在 velocity.toml 中开启 online-mode = true，并在下游后端 Paper 服务端开启 forwarding-secret，无需重复挂载 authlib-injector 到子服。') }}</p>
          <p v-else-if="serverType === 'bungeecord'" class="password-rule">{{ t('BungeeCord 提示：请在 config.yml 中将 online_mode 设为 true，并将后端 Spigot/Paper 设为 bungeecord: true / online-mode=false。') }}</p>
          <p v-else class="password-rule">{{ t('单端提示：请确保 server.properties 中 online-mode=true。') }}</p>

          <div class="injector-downloads">
            <h4>{{ t('获取 authlib-injector.jar') }}</h4>
            <div class="settings-actions">
              <a class="secondary-button" :href="config.serverIntegration.authlibInjectorDownloads.officialSite" target="_blank" rel="noopener noreferrer">{{ t('官方网站') }}</a>
              <a class="secondary-button" :href="config.serverIntegration.authlibInjectorDownloads.githubReleases" target="_blank" rel="noopener noreferrer">GitHub Releases</a>
              <a class="secondary-button" :href="config.serverIntegration.authlibInjectorDownloads.mirrorLatestJson" target="_blank" rel="noopener noreferrer">{{ t('BMCLAPI 国内镜像元信息') }}</a>
            </div>
            <div class="integration-address">
              <label class="binding-field"><span>{{ t('Linux 一键下载命令（BMCLAPI 镜像）') }}</span><input :value="downloadCurlMirror" readonly spellcheck="false" /></label>
              <CopyButton :text="downloadCurlMirror" :label="t('复制镜像下载命令')" />
            </div>
            <div class="integration-address">
              <label class="binding-field"><span>{{ t('Linux 一键下载命令（官方源）') }}</span><input :value="downloadCurlOfficial" readonly spellcheck="false" /></label>
              <CopyButton :text="downloadCurlOfficial" :label="t('复制官方下载命令')" />
            </div>
          </div>
        </div>
      </details>
    </template>
  </section>
</template>

<style scoped>
.server-integration-box { margin-top: 24px; padding-top: 20px; border-top: 1px solid var(--border); }
.server-integration-box > summary { font-weight: 600; cursor: pointer; font-size: var(--font-body); }
.server-int-body { margin-top: 14px; display: grid; gap: 14px; }
.server-tabs { display: flex; flex-wrap: wrap; gap: 8px; }
.server-tabs .active { border-color: var(--accent); background: var(--accent-soft); color: var(--accent); }
.server-params-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 12px; }
.injector-downloads { padding-top: 12px; border-top: 1px solid var(--border); display: grid; gap: 10px; }
.injector-downloads h4 { margin: 0; font-size: var(--font-body); }
</style>
