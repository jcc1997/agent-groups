<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{ modelValue?: string }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: string): void }>()
</script>

<template>
  <textarea
    v-bind="$attrs"
    class="textarea ui-control ui-control--textarea"
    :value="props.modelValue ?? ''"
    @input="emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)"
  ></textarea>
</template>
