<script setup lang="ts">
import {
  REQUIREMENT_FILTER_OPTIONS,
  type RequirementFilter,
} from '../../lib/projectFilter'

const props = defineProps<{
  modelValue: RequirementFilter
  /** Fill the parent width (compact 4-column control in the desktop rail). */
  fill?: boolean
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: RequirementFilter): void
}>()
</script>

<template>
  <div
    class="requirement-filter"
    :class="{ 'requirement-filter--fill': props.fill }"
    role="group"
    aria-label="按状态筛选需求"
    data-testid="requirement-filter"
  >
    <button
      v-for="option in REQUIREMENT_FILTER_OPTIONS"
      :key="option.value"
      type="button"
      class="requirement-filter-btn"
      :class="{ active: props.modelValue === option.value }"
      :aria-pressed="props.modelValue === option.value"
      :data-filter="option.value"
      :data-testid="`requirement-filter-${option.value}`"
      @click="emit('update:modelValue', option.value)"
    >{{ option.label }}</button>
  </div>
</template>

<style scoped>
.requirement-filter {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  max-width: 100%;
  min-width: 0;
  padding: 2px;
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet-2);
}
.requirement-filter--fill {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  width: 100%;
}
.requirement-filter-btn {
  min-width: 0;
  border: 0;
  border-radius: 4px;
  background: none;
  padding: 3px 6px;
  color: var(--muted);
  font-family: var(--sans);
  font-size: 10px;
  font-weight: 500;
  line-height: 1.5;
  white-space: nowrap;
}
.requirement-filter--fill .requirement-filter-btn {
  padding: 3px 2px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.requirement-filter-btn:hover {
  color: var(--ink);
}
.requirement-filter-btn:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -1px;
}
.requirement-filter-btn.active {
  background: var(--sheet);
  color: var(--ink);
  font-weight: 600;
  box-shadow: 0 1px 0 rgba(27, 26, 23, 0.08);
}
</style>
