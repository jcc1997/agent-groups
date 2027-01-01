<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { IssueListFilters } from '../../lib/issueList'
import {
  ISSUE_PRIORITY_FILTER_OPTIONS,
  ISSUE_STATUS_FILTER_OPTIONS,
  hasActiveIssueFilters,
  trackFilterOptions,
  type IssueFilterOption,
} from '../../lib/issueList'
import Icon from '../ui/Icon.vue'
import ListFilterBar, { type ListFilterItem } from '../ui/ListFilterBar.vue'
import TextInput from '../ui/TextInput.vue'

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

// The URL stores q trimmed; keep the raw draft locally so typing a trailing
// space does not snap the caret back while the query string is rewritten.
const searchDraft = ref(props.filters.q)
watch(
  () => props.filters.q,
  (next) => {
    if (next !== searchDraft.value.trim()) searchDraft.value = next
  },
)

function onSearchInput(value: string | number): void {
  searchDraft.value = String(value ?? '')
  emit('change', 'q', searchDraft.value)
}

function clearSearch(): void {
  if (searchDraft.value === '') return
  searchDraft.value = ''
  emit('change', 'q', '')
}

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
  <div class="issue-filter-bar">
    <div class="issue-filter-search">
      <label class="issue-filter-search__label" for="issue-list-search-input">搜索</label>
      <div class="issue-filter-search__control">
        <Icon name="search" :size="13" class="issue-filter-search__icon" />
        <TextInput
          id="issue-list-search-input"
          size="sm"
          type="search"
          class="issue-filter-search__input"
          data-testid="issue-list-search"
          placeholder="搜索 issue（编号 / 标题 / 目标）"
          aria-label="搜索 issue（编号 / 标题 / 目标）"
          autocomplete="off"
          :model-value="searchDraft"
          @update:model-value="onSearchInput"
        />
        <button
          v-if="searchDraft"
          type="button"
          class="issue-filter-search__clear"
          data-testid="issue-list-search-clear"
          aria-label="清除搜索词"
          @click="clearSearch"
        >
          <Icon name="close" :size="12" />
        </button>
      </div>
    </div>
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
  </div>
</template>

<style scoped>
.issue-filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2) var(--space-3);
  min-width: 0;
}
.issue-filter-bar .ui-list-filter {
  flex: 1 1 380px;
  min-width: 0;
}
.issue-filter-search {
  display: grid;
  gap: var(--space-0-75);
  flex: 0 1 240px;
  min-width: 0;
}
.issue-filter-search__label {
  font-family: var(--mono);
  font-size: var(--font-size-8-5);
  letter-spacing: .05em;
  color: var(--muted);
  white-space: nowrap;
}
.issue-filter-search__control {
  position: relative;
  display: flex;
  align-items: center;
  min-width: 0;
}
.issue-filter-search__icon {
  position: absolute;
  left: var(--space-2);
  color: var(--muted);
  pointer-events: none;
}
.issue-filter-search .issue-filter-search__input {
  width: 100%;
  min-width: 0;
  height: 28px;
  padding: 0 var(--space-6) 0 calc(var(--space-2) + 19px);
  font-size: var(--font-size-sm);
}
/* The clear button below replaces the native search cancel affordance. */
.issue-filter-search .issue-filter-search__input::-webkit-search-cancel-button {
  display: none;
}
.issue-filter-search__clear {
  position: absolute;
  right: var(--space-1);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-pill);
  background: none;
  color: var(--muted);
  cursor: pointer;
}
.issue-filter-search__clear:hover {
  color: var(--ink);
  background: var(--sheet-2);
}
.issue-filter-search__clear:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 1px;
}
/* Phones: search takes its own full-width row above the scrollable filter rail. */
@media (max-width: 720px) {
  .issue-filter-bar {
    flex-direction: column;
    align-items: stretch;
    gap: var(--space-2);
  }
  .issue-filter-search {
    flex: 0 0 auto;
    width: 100%;
  }
  /* Column direction turns the desktop flex-basis into height; keep the rail compact. */
  .issue-filter-bar .ui-list-filter {
    flex: 0 0 auto;
  }
  .issue-filter-search__label {
    font-size: 11px;
  }
  .issue-filter-search .issue-filter-search__input {
    height: 32px;
  }
}
</style>
