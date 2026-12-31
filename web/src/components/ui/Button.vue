<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  variant?: 'solid' | 'outline' | 'quiet'
  size?: 'sm' | 'md'
  type?: 'button' | 'submit' | 'reset'
  disabled?: boolean
  block?: boolean
  title?: string
  loading?: boolean
  onClick?: (event: MouseEvent) => void
}>()

const classes = computed(() => [
  'btn',
  'ui-btn',
  props.variant === 'solid' ? 'btn-solid' : props.variant === 'quiet' ? 'btn-quiet' : '',
  props.size === 'sm' ? 'btn-sm' : '',
  props.block ? 'ui-btn--block' : '',
])

function handleClick(event: MouseEvent) {
  if (props.disabled || props.loading) return
  props.onClick?.(event)
}
</script>

<template>
  <button
    :class="classes"
    :type="props.type || 'button'"
    :disabled="props.disabled || props.loading"
    :title="props.title"
    :aria-busy="props.loading ? 'true' : undefined"
    @click="handleClick"
  ><span v-if="props.loading" class="btn-spinner" aria-hidden="true"></span><slot /></button>
</template>

<style scoped>
.btn-spinner {
  width: 11px;
  height: 11px;
  border: 1.5px solid currentColor;
  border-right-color: transparent;
  border-radius: var(--radius-circle);
  animation: btn-spin 0.7s linear infinite;
  display: inline-block;
  margin-right: var(--space-1-25);
  vertical-align: -1px;
}
@keyframes btn-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) {
  .btn-spinner { animation: none; }
}
</style>
