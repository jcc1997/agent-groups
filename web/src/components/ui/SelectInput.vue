<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{ modelValue?: string | number | null }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: string | number): void }>()

function onChange(event: Event): void {
  const select = event.target as HTMLSelectElement
  emit('update:modelValue', select.value)
}
</script>

<template>
  <select v-bind="$attrs" class="select ui-control" :value="props.modelValue ?? ''" @change="onChange">
    <slot />
  </select>
</template>
