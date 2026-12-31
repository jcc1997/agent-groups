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
import ListFilterBar, { type ListFilterItem } from '../ui/ListFilterBar.vue'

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
const items = computed<ListFilterItem[]>(() => [
  {
    key: 'status',
    label: '状态',
    value: props.filters.status,
    options: ISSUE_STATUS_FILTER_OPTIONS,
    testId: 'issue-filter-status',
    ariaLabel: '状态',
  },
  {
    key: 'track',
    label: 'Track',
    value: props.filters.track || '',
    options: trackFilterOptions(props.tracks, props.filters.track),
    testId: 'issue-filter-track',
    ariaLabel: 'Track',
  },
  {
    key: 'leader',
    label: '负责 Leader',
    value: props.filters.leader || '',
    options: props.leaders,
    testId: 'issue-filter-leader',
    ariaLabel: '负责 Leader',
  },
  {
    key: 'priority',
    label: '优先级',
    value: props.filters.priority || '',
    options: ISSUE_PRIORITY_FILTER_OPTIONS,
    testId: 'issue-filter-priority',
    ariaLabel: '优先级',
  },
])

function update(rawKey: string, value: string | number): void {
  const key = rawKey as keyof IssueListFilters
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
</script>

<template>
  <ListFilterBar
    :items="items"
    :clearable="true"
    :has-active="hasActiveFilters"
    test-id="issue-filter"
    aria-label="筛选 issue"
    clear-test-id="issue-filter-clear"
    @change="update"
    @clear="emit('clear')"
  />
</template>
