<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  variant?: 'solid' | 'outline' | 'quiet'
  size?: 'sm' | 'md'
  type?: 'button' | 'submit' | 'reset'
  disabled?: boolean
  block?: boolean
  title?: string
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
  props.onClick?.(event)
}
</script>

<template>
  <button
    :class="classes"
    :type="props.type || 'button'"
    :disabled="props.disabled"
    :title="props.title"
    @click="handleClick"
  ><slot /></button>
</template>
