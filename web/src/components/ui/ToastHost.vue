<script setup lang="ts">
import { useUiStore } from '../../stores/ui'

const ui = useUiStore()
</script>

<template>
  <Teleport to="body">
    <div class="toast-host" aria-live="polite" aria-atomic="false">
      <div
        v-for="item in ui.toasts"
        :key="item.id"
        class="toast"
        :class="'toast--' + item.tone"
        role="status"
        @click="ui.dismissToast(item.id)"
      >
        {{ item.message }}
      </div>
    </div>
  </Teleport>
</template>
