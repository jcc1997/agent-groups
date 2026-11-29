<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  items: { id: string; label: string }[]
  modelValue: string
  onSelect: (id: string) => void
  subParentId?: string
  subItems?: { id: string; label: string }[]
  subValue?: string
  onSubSelect?: (id: string) => void
}>()

const groupActive = computed(() => props.subParentId === props.modelValue)
</script>

<template>
  <div class="nested-tabs" role="tablist">
    <template v-for="item in props.items" :key="item.id">
      <div
        v-if="item.id === props.subParentId && props.subItems?.length"
        class="nested-with-sub"
        :class="{ 'is-active': groupActive }"
      >
        <button
          type="button"
          class="nested-tab nested-tab--parent"
          :class="{ active: groupActive }"
          @click="props.onSelect(item.id)"
        >{{ item.label }}</button>
        <div v-if="groupActive" class="nested-tabs__secondary">
          <button
            v-for="sub in props.subItems"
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
