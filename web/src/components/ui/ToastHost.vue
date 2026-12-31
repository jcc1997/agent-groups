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
        @mouseenter="ui.pauseToast(item.id, 'hover')"
        @mouseleave="ui.resumeToast(item.id, 'hover')"
        @focusin="ui.pauseToast(item.id, 'focus')"
        @focusout="ui.resumeToast(item.id, 'focus')"
      >
        <span class="toast__message">{{ item.message }}</span>
        <button
          type="button"
          class="toast__close"
          aria-label="关闭提示"
          data-testid="toast-close"
          @click.stop="ui.dismissToast(item.id)"
        >
          <span aria-hidden="true">×</span>
        </button>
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
  z-index: var(--z-toast);
  display: grid;
  gap: var(--space-2);
  pointer-events: none;
}
.toast {
  pointer-events: auto;
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  max-width: min(420px, 86vw);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-lg);
  border: 1px solid var(--hair-strong);
  background: var(--sheet);
  color: var(--ink);
  font-size: var(--font-size-md);
  line-height: var(--line-height-base);
  box-shadow: var(--shadow);
  animation: ag-toast-in var(--duration-slow) var(--ease);
}
.toast__message {
  flex: 1 1 auto;
  min-width: 0;
}
.toast__close {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  margin: calc(var(--space-0-5) * -1) calc(var(--space-1) * -1) calc(var(--space-0-5) * -1) 0;
  padding: 0 var(--space-1);
  border: 0;
  border-radius: var(--radius-4);
  background: transparent;
  color: inherit;
  font: inherit;
  line-height: var(--line-height-1);
  cursor: pointer;
  opacity: .75;
}
.toast__close:hover,
.toast__close:focus-visible {
  opacity: 1;
}
.toast__close:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 1px;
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
@media (prefers-reduced-motion: reduce) {
  .toast { animation: none; }
}
</style>
