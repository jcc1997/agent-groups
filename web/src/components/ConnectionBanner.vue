<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { SseState } from '../api/sse'
import { connectionBannerCopy } from '../lib/connectionStatus'

/**
 * Non-blocking strip below the desktop topbar while the event stream is down.
 * The page stays visible, scrollable and interactive; the stream store bumps
 * `resyncEpoch` when it returns to `live` so pages refresh their own data.
 * Reconnecting/offline/auth-failure states get distinct copy and a manual
 * retry that restarts the SSE connection (events.restart()).
 */
const props = defineProps<{ status?: SseState; onRetry?: () => void }>()

const retrying = ref(false)
const failureCopy = computed(() => connectionBannerCopy(props.status))
const visible = computed(
  () => failureCopy.value !== null || (retrying.value && props.status !== 'live'),
)
const text = computed(
  () => failureCopy.value?.text ?? (retrying.value ? '正在重试连接…' : ''),
)
const tone = computed(() => failureCopy.value?.tone ?? 'reconnecting')
const retryLabel = computed(() => (retrying.value ? '重试中…' : '重试'))

watch(
  () => props.status,
  (status) => {
    // restart() emits idle → connecting; keep the retry feedback until the
    // attempt settles (live hides the strip, another failure re-enables it).
    if (status !== 'idle' && status !== 'connecting') retrying.value = false
  },
)

function retry(): void {
  if (retrying.value || !props.onRetry) return
  retrying.value = true
  props.onRetry()
}
</script>

<template>
  <div
    v-if="visible"
    class="connection-banner"
    :class="`is-${tone}`"
    role="status"
    data-testid="connection-banner"
    :data-connection-status="props.status"
  >
    <span class="connection-banner-dot" aria-hidden="true"></span>
    <span class="connection-banner-text">{{ text }}</span>
    <button
      type="button"
      class="connection-banner-retry"
      data-testid="connection-retry"
      :disabled="retrying"
      @click="retry"
    >{{ retryLabel }}</button>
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
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  letter-spacing: .02em;
}
.connection-banner-dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: var(--radius-circle);
  background: var(--red);
}
.connection-banner-retry {
  flex: 0 0 auto;
  margin-left: var(--space-1);
  padding: var(--space-0-25) var(--space-2);
  border: 1px solid currentColor;
  border-radius: var(--radius-4);
  background: transparent;
  color: inherit;
  font: inherit;
  line-height: var(--line-height-base);
  cursor: pointer;
}
.connection-banner-retry:hover:not(:disabled) {
  background: var(--sheet);
}
.connection-banner-retry:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.connection-banner-retry:disabled {
  opacity: .6;
  cursor: default;
}
</style>
