<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{
  modelValue?: string | number | null
  type?: string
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
    :type="props.type || 'text'"
    :value="props.modelValue ?? ''"
    @input="onInput"
  />
</template>
