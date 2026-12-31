<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{
  modelValue?: string | number | null
  type?: string
  size?: 'md' | 'sm'
}>()
const emit = defineEmits<{ (event: 'update:modelValue', value: string | number): void }>()

function onInput(event: Event): void {
  const value = (event.target as HTMLInputElement).value
  emit('update:modelValue', props.type === 'number' && value !== '' ? Number(value) : value)
}
</script>

<template>
  <input
    v-bind="$attrs"
    class="input ui-control"
    :class="{ 'ui-input--sm': props.size === 'sm' }"
    :type="props.type || 'text'"
    :value="props.modelValue ?? ''"
    @input="onInput"
  />
</template>

<style scoped>
.ui-input--sm {
  height: 28px;
  padding: var(--space-1) var(--space-2);
  border-radius: var(--radius-md);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
}
</style>
