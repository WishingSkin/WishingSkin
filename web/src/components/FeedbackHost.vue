<script setup lang="ts">
import AppModal from './AppModal.vue'
import ToastStack from './ToastStack.vue'
import { confirmation, decideConfirmation, modalStack } from '../feedback'
import { t } from '../i18n'
</script>
<template>
  <Teleport to="body">
    <ToastStack v-if="!modalStack.length" />
  </Teleport>
  <AppModal v-if="confirmation" alert :title="t(confirmation.title)" @close="decideConfirmation(false)"><p>{{ confirmation.message }}</p><div class="modal-actions"><button class="secondary-button" type="button" autofocus @click="decideConfirmation(false)">{{ t(confirmation.cancelLabel || '取消') }}</button><button :class="confirmation.danger ? 'danger-button' : 'primary-button'" type="button" @click="decideConfirmation(true)">{{ t(confirmation.confirmLabel || '确认') }}</button></div></AppModal>
</template>
