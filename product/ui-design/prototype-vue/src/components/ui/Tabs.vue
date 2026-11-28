<script setup lang="ts">
const props = defineProps<{
  items: { id: string; label: string }[]
  modelValue: string
  variant?: 'line' | 'segmented'
  onSelect: (id: string) => void
}>()
</script>

<template>
  <div class="ui-tabs" :class="'ui-tabs--' + (props.variant || 'line')" role="tablist">
    <button
      v-for="item in props.items"
      :key="item.id"
      class="ui-tab"
      :class="{ active: item.id === props.modelValue }"
      role="tab"
      :aria-selected="item.id === props.modelValue"
      @click="props.onSelect(item.id)"
    >{{ item.label }}</button>
  </div>
</template>
