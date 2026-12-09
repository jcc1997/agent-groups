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
