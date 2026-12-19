<script setup lang="ts">
export interface TabItem {
  id: string
  label: string
  badge?: string
  alert?: boolean
  /** Accessible name override (e.g. include the unread count). */
  ariaLabel?: string
  children?: { id: string; label: string }[]
}

const props = defineProps<{
  items: TabItem[]
  modelValue: string
  variant?: 'line' | 'segmented' | 'nested'
  subValue?: string
  onSelect: (id: string) => void
  onSubSelect?: (id: string) => void
}>()
</script>

<template>
  <div
    v-if="props.variant === 'nested'"
    class="nested-tabs"
    role="tablist"
  >
    <template v-for="item in props.items" :key="item.id">
      <div v-if="item.children?.length" class="nested-with-sub" :class="{ 'is-active': item.id === props.modelValue }">
        <button
          type="button"
          class="nested-tab nested-tab--parent"
          :class="{ active: item.id === props.modelValue }"
          role="tab"
          :aria-selected="item.id === props.modelValue"
          :aria-label="item.ariaLabel"
          @click="props.onSelect(item.id)"
        >{{ item.label }}</button>
        <div v-if="item.id === props.modelValue" class="nested-tabs__secondary">
          <button
            v-for="sub in item.children"
            :key="sub.id"
            type="button"
            class="nested-subtab"
            :class="{ active: sub.id === props.subValue }"
            role="tab"
            :aria-selected="sub.id === props.subValue"
            @click="props.onSubSelect?.(sub.id)"
          >{{ sub.label }}</button>
        </div>
      </div>
      <button
        v-else
        type="button"
        class="nested-tab"
        :class="{ active: item.id === props.modelValue }"
        role="tab"
        :aria-selected="item.id === props.modelValue"
        :aria-label="item.ariaLabel"
        @click="props.onSelect(item.id)"
      >{{ item.label }}<span v-if="item.badge" class="tab-badge" :class="{ alert: item.alert }">{{ item.badge }}</span></button>
    </template>
  </div>

  <div v-else class="ui-tabs" :class="'ui-tabs--' + (props.variant || 'line')" role="tablist">
    <button
      v-for="item in props.items"
      :key="item.id"
      class="ui-tab"
      :class="{ active: item.id === props.modelValue }"
      role="tab"
      :aria-selected="item.id === props.modelValue"
      :aria-label="item.ariaLabel"
      @click="props.onSelect(item.id)"
    >{{ item.label }}<span v-if="item.badge" class="tab-badge" :class="{ alert: item.alert }">{{ item.badge }}</span></button>
  </div>
</template>

<style scoped>
.tab-badge { margin-left: 5px; font-family: var(--mono); font-size: 8px; color: var(--muted); }
.tab-badge.alert { color: var(--red); }
</style>
