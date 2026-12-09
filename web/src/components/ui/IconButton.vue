<script setup lang="ts">
const props = defineProps<{
  label?: string
  title?: string
  onClick?: (event: MouseEvent) => void
}>()

function handleClick(event: MouseEvent): void {
  props.onClick?.(event)
}
</script>

<template>
  <button
    class="icon-btn ui-icon-btn"
    type="button"
    :title="props.title || props.label"
    :aria-label="props.label || props.title"
    @click="handleClick"
  >
    <slot />
  </button>
</template>
