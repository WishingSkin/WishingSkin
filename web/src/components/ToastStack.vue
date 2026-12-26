<script setup lang="ts">
import AppIcon from './AppIcon.vue'
import { nextTick, onMounted, ref, watch } from 'vue'
import { notifications, dismissToast, modalStack } from '../feedback'
import { t } from '../i18n'

const toastLayer = ref<HTMLDivElement | null>(null)

async function syncTopLayer() {
  await nextTick()
  const el = toastLayer.value as (HTMLDivElement & { showPopover?: () => void; hidePopover?: () => void }) | null
  if (!el || typeof el.showPopover !== 'function' || typeof el.hidePopover !== 'function') return
  try {
    if (notifications.value.length === 0) {
      if (el.matches(':popover-open')) el.hidePopover()
      return
    }
    if (el.matches(':popover-open')) el.hidePopover()
    el.showPopover()
  } catch {
    // Fallback for test environments without Popover Top Layer API.
  }
}

watch([() => notifications.value.length, () => modalStack.value.length], () => {
  void syncTopLayer()
})

onMounted(() => {
  void syncTopLayer()
})
</script>
<template>
  <div ref="toastLayer" popover="manual" class="toast-layer" @pointerdown.stop @click.stop>
    <TransitionGroup name="toast-motion" tag="div" class="toast-stack" :aria-label="t('通知')">
      <div v-for="item in notifications" :key="item.id" class="toast" :class="`toast-${item.tone}`" :role="item.tone === 'error' ? 'alert' : 'status'" @pointerdown.stop @click.stop>
        <span>{{ item.message }}</span>
        <button type="button" :aria-label="t('关闭')" @click.stop="dismissToast(item.id)"><AppIcon name="close" /></button>
      </div>
    </TransitionGroup>
  </div>
</template>
