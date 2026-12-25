<script setup lang="ts">
import { computed } from 'vue'
import type { SseState } from '../api/sse'

/**
 * Non-blocking strip below the desktop topbar while the event stream is down.
 * The page stays visible, scrollable and interactive; the stream store bumps
 * `resyncEpoch` when it returns to `live` so pages refresh their own data.
 */
const props = defineProps<{ status?: SseState }>()

const visible = computed(
  () => props.status === 'reconnecting' || props.status === 'offline',
)
</script>

<template>
  <div
    v-if="visible"
    class="connection-banner"
    role="status"
    data-testid="connection-banner"
  >
    <span class="connection-banner-dot" aria-hidden="true"></span>
    <span>连接断了，正在重连</span>
  </div>
</template>

<style scoped>
.connection-banner {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-1-5) var(--space-4);
  border-bottom: 1px solid var(--red);
  background: var(--red-soft);
  color: var(--ink);
  font-family: var(--mono);
  font-size: 11px;
  line-height: 1.5;
  letter-spacing: .02em;
}
.connection-banner-dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--red);
}
</style>
