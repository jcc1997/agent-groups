<script setup lang="ts">
const props = defineProps<{
  message: string
  hint?: string
  retryLabel?: string
  retrying?: boolean
  onRetry?: () => void
  testId?: string
}>()
</script>

<template>
  <div class="error-banner" role="alert" :data-testid="props.testId || 'error-banner'">
    <span class="error-banner-mark" aria-hidden="true">!</span>
    <div class="error-banner-copy">
      <p class="error-banner-message">{{ props.message }}</p>
      <p v-if="props.hint" class="error-banner-hint">{{ props.hint }}</p>
    </div>
    <button
      v-if="props.onRetry"
      type="button"
      class="btn btn-sm error-banner-retry"
      :disabled="props.retrying"
      @click="props.onRetry"
    >
      {{ props.retrying ? '重试中…' : (props.retryLabel || '重试') }}
    </button>
  </div>
</template>

<style scoped>
.error-banner {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2-5);
  width: 100%;
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--red);
  border-radius: var(--radius-lg);
  background: var(--red-soft);
  color: var(--ink);
}
.error-banner-mark {
  flex: 0 0 auto;
  width: 16px;
  height: 16px;
  margin-top: var(--space-0-25);
  border-radius: var(--radius-circle);
  background: var(--red);
  color: var(--sheet);
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  display: grid;
  place-items: center;
}
.error-banner-copy { flex: 1; min-width: 0; }
.error-banner-message { font-size: var(--font-size-md); line-height: var(--line-height-1-55); }
.error-banner-hint { margin-top: var(--space-0-5); color: var(--muted); font-size: var(--font-size-10-5); line-height: var(--line-height-base); }
.error-banner-retry { flex: 0 0 auto; align-self: center; }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .error-banner-hint {
    font-size: 11px;
  }
}
</style>
