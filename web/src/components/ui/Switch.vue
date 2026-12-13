<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{
  modelValue: boolean
  disabled?: boolean
}>()
const emit = defineEmits<{ (event: 'update:modelValue', value: boolean): void }>()
</script>

<template>
  <button
    v-bind="$attrs"
    class="switch ui-switch"
    type="button"
    role="switch"
    :aria-checked="props.modelValue ? 'true' : 'false'"
    :disabled="props.disabled"
    @click="emit('update:modelValue', !props.modelValue)"
  ></button>
</template>
