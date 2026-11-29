<script setup lang="ts">
const props = defineProps<{
  items: { id: string; label: string }[]
  modelValue: string
  onSelect: (id: string) => void
  subItems?: { id: string; label: string }[]
  subValue?: string
  onSubSelect?: (id: string) => void
}>()
</script>

<template>
  <div class="nested-tabs" role="tablist">
    <div class="nested-tabs__primary">
      <button
        v-for="item in props.items"
        :key="item.id"
        type="button"
        class="nested-tab"
        :class="{ active: item.id === props.modelValue }"
        @click="props.onSelect(item.id)"
      >{{ item.label }}</button>
    </div>
    <div v-if="props.subItems?.length" class="nested-tabs__secondary">
      <button
        v-for="item in props.subItems"
        :key="item.id"
        type="button"
        class="nested-subtab"
        :class="{ active: item.id === props.subValue }"
        @click="props.onSubSelect?.(item.id)"
      >{{ item.label }}</button>
    </div>
  </div>
</template>
