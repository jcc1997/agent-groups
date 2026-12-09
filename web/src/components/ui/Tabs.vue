<script setup lang="ts">
export interface TabItem {
  id: string
  label: string
  badge?: string
  alert?: boolean
}

const props = defineProps<{
  items: TabItem[]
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
    >
      {{ item.label }}
      <span v-if="item.badge" class="tab-badge" :class="{ alert: item.alert }">{{ item.badge }}</span>
    </button>
  </div>
</template>

<style scoped>
.tab-badge {
  margin-left: 5px;
  font-family: var(--mono);
  font-size: 8px;
  color: var(--muted);
}
.tab-badge.alert { color: var(--red); }
</style>
