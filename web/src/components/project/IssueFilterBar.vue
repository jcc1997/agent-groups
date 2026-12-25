<script setup lang="ts">
import {
  ISSUE_FILTER_OPTIONS,
  type IssueFilter,
} from '../../lib/projectFilter'

const props = defineProps<{
  modelValue: IssueFilter
  /** Fill the parent width (compact 4-column control in the desktop rail). */
  fill?: boolean
}>()
const emit = defineEmits<{
  (event: 'update:modelValue', value: IssueFilter): void
}>()
</script>

<template>
  <div
    class="issue-filter"
    :class="{ 'issue-filter--fill': props.fill }"
    role="group"
    aria-label="按状态筛选 issue"
    data-testid="issue-filter"
  >
    <button
      v-for="option in ISSUE_FILTER_OPTIONS"
      :key="option.value"
      type="button"
      class="issue-filter-btn"
      :class="{ active: props.modelValue === option.value }"
      :aria-pressed="props.modelValue === option.value"
      :data-filter="option.value"
      :data-testid="`issue-filter-${option.value}`"
      @click="emit('update:modelValue', option.value)"
    >{{ option.label }}</button>
  </div>
</template>

<style scoped>
.issue-filter {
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
.issue-filter--fill {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  width: 100%;
}
.issue-filter-btn {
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
.issue-filter--fill .issue-filter-btn {
  padding: 3px 2px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.issue-filter-btn:hover {
  color: var(--ink);
}
.issue-filter-btn:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -1px;
}
.issue-filter-btn.active {
  background: var(--sheet);
  color: var(--ink);
  font-weight: 600;
  box-shadow: 0 1px 0 rgba(27, 26, 23, 0.08);
}
</style>
