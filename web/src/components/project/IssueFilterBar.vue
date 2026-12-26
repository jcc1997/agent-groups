<script setup lang="ts">
import { computed } from 'vue'
import type { IssueListFilters } from '../../lib/issueList'
import {
  ISSUE_PRIORITY_FILTER_OPTIONS,
  ISSUE_STATUS_FILTER_OPTIONS,
  hasActiveIssueFilters,
  trackFilterOptions,
  type IssueFilterOption,
} from '../../lib/issueList'
import SelectInput from '../ui/SelectInput.vue'

const props = defineProps<{
  filters: IssueListFilters
  tracks: readonly string[]
  leaders: readonly IssueFilterOption[]
}>()

const emit = defineEmits<{
  (event: 'change', key: keyof IssueListFilters, value: string): void
  (event: 'clear'): void
}>()

const hasActiveFilters = computed(() => hasActiveIssueFilters(props.filters))
const trackOptions = computed(() => trackFilterOptions(props.tracks, props.filters.track))

function update(key: keyof IssueListFilters, value: string | number): void {
  const next = String(value ?? '')
  // Defensive clamp for status/priority values coming from native selects.
  if (key === 'status' && !ISSUE_STATUS_FILTER_OPTIONS.some((option) => option.value === next)) {
    emit('change', 'status', 'incomplete')
    return
  }
  if (key === 'priority' && !ISSUE_PRIORITY_FILTER_OPTIONS.some((option) => option.value === next)) {
    emit('change', 'priority', '')
    return
  }
  emit('change', key, next)
}

const statusOptions = ISSUE_STATUS_FILTER_OPTIONS
</script>

<template>
  <div
    class="issue-filter"
    role="group"
    aria-label="筛选 issue"
    data-testid="issue-filter"
  >
    <label class="issue-filter-field">
      <span class="issue-filter-label">状态</span>
      <SelectInput
        :model-value="props.filters.status"
        class="issue-filter-select"
        data-testid="issue-filter-status"
        aria-label="状态"
        @update:model-value="(value) => update('status', value)"
      >
        <option v-for="option in statusOptions" :key="option.value" :value="option.value">
          {{ option.label }}
        </option>
      </SelectInput>
    </label>

    <label class="issue-filter-field">
      <span class="issue-filter-label">Track</span>
      <SelectInput
        :model-value="props.filters.track || ''"
        class="issue-filter-select"
        data-testid="issue-filter-track"
        aria-label="Track"
        @update:model-value="(value) => update('track', value)"
      >
        <option v-for="option in trackOptions" :key="option.value" :value="option.value">
          {{ option.label }}
        </option>
      </SelectInput>
    </label>

    <label class="issue-filter-field">
      <span class="issue-filter-label">负责 Leader</span>
      <SelectInput
        :model-value="props.filters.leader || ''"
        class="issue-filter-select"
        data-testid="issue-filter-leader"
        aria-label="负责 Leader"
        @update:model-value="(value) => update('leader', value)"
      >
        <option v-for="option in props.leaders" :key="option.value" :value="option.value">
          {{ option.label }}
        </option>
      </SelectInput>
    </label>

    <label class="issue-filter-field">
      <span class="issue-filter-label">优先级</span>
      <SelectInput
        :model-value="props.filters.priority || ''"
        class="issue-filter-select"
        data-testid="issue-filter-priority"
        aria-label="优先级"
        @update:model-value="(value) => update('priority', value)"
      >
        <option v-for="option in ISSUE_PRIORITY_FILTER_OPTIONS" :key="option.value" :value="option.value">
          {{ option.label }}
        </option>
      </SelectInput>
    </label>

    <button
      type="button"
      class="issue-filter-clear"
      :class="{ active: hasActiveFilters }"
      data-testid="issue-filter-clear"
      @click="emit('clear')"
    >清除筛选</button>
  </div>
</template>

<style scoped>
.issue-filter {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2) var(--space-3);
  min-width: 0;
}
.issue-filter-field {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.issue-filter-label {
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: .05em;
  color: var(--muted);
  white-space: nowrap;
}
.issue-filter-select {
  width: auto;
  min-width: 112px;
  max-width: 200px;
  height: 28px;
  padding-top: 0;
  padding-bottom: 0;
  font-size: 11px;
}
.issue-filter-clear {
  height: 28px;
  border: 1px solid var(--hair);
  border-radius: 5px;
  background: none;
  padding: 0 var(--space-2-5);
  font-family: var(--sans);
  font-size: 10.5px;
  color: var(--muted);
  white-space: nowrap;
  cursor: pointer;
}
.issue-filter-clear:hover,
.issue-filter-clear.active {
  border-color: var(--hair-strong);
  color: var(--ink);
  background: var(--sheet-2);
}
.issue-filter-clear:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
.issue-filter-select:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
@media (max-width: 640px) {
  .issue-filter-field {
    flex: 1 1 calc(50% - var(--space-3));
  }
  .issue-filter-select {
    width: 100%;
    max-width: none;
  }
}
</style>
