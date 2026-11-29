<script setup lang="ts">
export interface NestedTabItem {
  id: string
  label: string
  children?: { id: string; label: string }[]
}

const props = defineProps<{
  items: NestedTabItem[]
  modelValue: string
  onSelect: (id: string) => void
  subValue?: string
  onSubSelect?: (id: string) => void
}>()
</script>

<template>
  <div class="nested-tabs" role="tablist">
    <template v-for="item in props.items" :key="item.id">
      <div
        v-if="item.children?.length"
        class="nested-with-sub"
        :class="{ 'is-active': item.id === props.modelValue }"
      >
        <button
          type="button"
          class="nested-tab nested-tab--parent"
          :class="{ active: item.id === props.modelValue }"
          @click="props.onSelect(item.id)"
        >{{ item.label }}</button>
        <div v-if="item.id === props.modelValue" class="nested-tabs__secondary">
          <button
            v-for="sub in item.children"
            :key="sub.id"
            type="button"
            class="nested-subtab"
            :class="{ active: sub.id === props.subValue }"
            @click="props.onSubSelect?.(sub.id)"
          >{{ sub.label }}</button>
        </div>
      </div>
      <button
        v-else
        type="button"
        class="nested-tab"
        :class="{ active: item.id === props.modelValue }"
        @click="props.onSelect(item.id)"
      >{{ item.label }}</button>
    </template>
  </div>
</template>
