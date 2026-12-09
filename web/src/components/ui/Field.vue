<script setup lang="ts">
const props = defineProps<{
  label: string
  hint?: string
  forId?: string
}>()
</script>

<template>
  <label class="field ui-field" :for="props.forId">
    <span class="field-label">{{ props.label }}</span>
    <slot />
    <span v-if="props.hint" class="ui-field__hint">{{ props.hint }}</span>
  </label>
</template>
