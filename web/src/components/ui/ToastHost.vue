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
        data-testid="toast"
        @click="ui.dismissToast(item.id)"
      >
        {{ item.message }}
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.toast-host {
  position: fixed;
  left: 50%;
  bottom: calc(var(--space-16) + env(safe-area-inset-bottom, 0px));
  transform: translateX(-50%);
  z-index: 200;
  display: grid;
  gap: var(--space-2);
  pointer-events: none;
}
.toast {
  pointer-events: auto;
  max-width: min(420px, 86vw);
  padding: var(--space-2) var(--space-3);
  border-radius: 8px;
  border: 1px solid var(--hair-strong);
  background: var(--sheet);
  color: var(--ink);
  font-size: 12px;
  line-height: 1.5;
  box-shadow: var(--shadow);
  animation: ag-toast-in .18s var(--ease);
}
.toast--error {
  border-color: var(--red);
  color: var(--red);
}
.toast--info {
  border-color: var(--copper);
  color: var(--copper);
}
@keyframes ag-toast-in {
  from { opacity: 0; transform: translateY(6px); }
  to { opacity: 1; transform: translateY(0); }
}
</style>
