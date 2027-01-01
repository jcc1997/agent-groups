<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { setupPwa, type PwaHandle } from '../lib/pwa'

/**
 * "New version available" banner (PWA update flow).
 *
 * The service worker waits after installing; this prompt lets the boss decide.
 * Applying posts SKIP_WAITING and the controllerchange reloads the page. Drafts
 * are persisted in localStorage, so the reload keeps them.
 */
const visible = ref(false)
const applying = ref(false)
let handle: PwaHandle | null = null
let applyUpdate: (() => void) | null = null

onMounted(() => {
  handle = setupPwa({
    onUpdateReady: (apply) => {
      applyUpdate = apply
      visible.value = true
    },
  })
})

onBeforeUnmount(() => handle?.dispose())

function later(): void {
  visible.value = false
}

function update(): void {
  applying.value = true
  applyUpdate?.()
}
</script>

<template>
  <div v-if="visible" class="pwa-update" data-testid="pwa-update" role="status" aria-live="polite">
    <span class="pwa-update-text">有新版本可用，本机草稿不会丢失。</span>
    <div class="pwa-update-actions">
      <button type="button" class="pwa-update-later" data-testid="pwa-update-later" :disabled="applying" @click="later">
        稍后
      </button>
      <button type="button" class="pwa-update-apply" data-testid="pwa-update-apply" :disabled="applying" @click="update">
        {{ applying ? '更新中…' : '更新' }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.pwa-update {
  position: fixed;
  left: 50%;
  bottom: calc(var(--space-4) + env(safe-area-inset-bottom, 0px));
  z-index: 1200;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: var(--space-3);
  width: min(520px, calc(100vw - 2 * var(--space-4)));
  padding: var(--space-2) var(--space-2) var(--space-2) var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-xl);
  background: var(--sheet);
  box-shadow: 0 12px 36px -18px rgba(27, 26, 23, 0.5);
}
.pwa-update-text {
  flex: 1 1 auto;
  min-width: 0;
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-base);
  color: var(--ink);
}
.pwa-update-actions {
  display: flex;
  flex: 0 0 auto;
  gap: var(--space-1-5);
}
.pwa-update button {
  min-height: 28px;
  padding: 0 var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-pill);
  background: none;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  cursor: pointer;
}
.pwa-update button:hover:not(:disabled) { border-color: var(--ink-2); color: var(--ink); }
.pwa-update button:disabled { opacity: 0.55; cursor: default; }
.pwa-update-apply {
  border-color: var(--copper) !important;
  background: var(--copper) !important;
  color: var(--sheet) !important;
}
@media (max-width: 520px) {
  .pwa-update { align-items: stretch; flex-direction: column; gap: var(--space-2); }
  .pwa-update-actions { justify-content: flex-end; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .pwa-update button {
    font-size: 11px;
  }
}
</style>
