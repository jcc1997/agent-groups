<script setup lang="ts">
import type { Agent, Issue } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import {
  canonicalIssueStatus,
  hasPendingRequest,
  isArchivedIssue,
  issueLeaderDisplay,
  issueListStatusLabel,
  issueListStatusTone,
  issuePriorityLabel,
  issuePriorityTone,
  issueTaskProgress,
} from '../../lib/issueList'
import Avatar from '../ui/Avatar.vue'

const props = defineProps<{
  issues: readonly Issue[]
  agents: readonly Agent[]
}>()

const emit = defineEmits<{
  (event: 'open', issue: Issue): void
}>()

function leaderOf(issue: Issue) {
  return issueLeaderDisplay(issue, props.agents)
}

function updatedLabel(issue: Issue): string {
  return formatDateTime(issue.updatedAt) || '—'
}
</script>

<template>
  <div class="issue-list" data-testid="issue-list">
    <div class="issue-list-head" aria-hidden="true" data-testid="issue-list-head">
      <span>#</span>
      <span>标题</span>
      <span>状态</span>
      <span>负责 Leader</span>
      <span>任务</span>
      <span>优先级</span>
      <span>最近动静</span>
    </div>

    <button
      v-for="issue in props.issues"
      :key="issue.id"
      type="button"
      class="issue-row"
      data-testid="issue-row"
      :data-issue-id="issue.id"
      :data-issue-number="issue.number ?? 0"
      :data-status="canonicalIssueStatus(issue.status)"
      :data-pending="hasPendingRequest(issue) ? 'true' : undefined"
      :data-archived="isArchivedIssue(issue) ? 'true' : undefined"
      @click="emit('open', issue)"
    >
      <span class="issue-row-number" data-testid="issue-row-number">#{{ issue.number ?? 0 }}</span>

      <span class="issue-row-title" data-testid="issue-row-title" :title="issue.title">
        {{ issue.title }}
      </span>

      <span class="issue-row-status" data-testid="issue-row-status">
        <span
          class="issue-status-pill"
          :class="`issue-status-pill--${issueListStatusTone(issue.status)}`"
          data-testid="issue-row-status-label"
        >{{ issueListStatusLabel(issue.status) }}</span>
        <span
          v-if="hasPendingRequest(issue)"
          class="issue-pending-badge"
          data-testid="issue-row-pending"
        >等 CoS 批</span>
        <span
          v-if="isArchivedIssue(issue)"
          class="issue-archived-badge"
          data-testid="issue-row-archived"
        >已归档</span>
      </span>

      <span class="issue-row-leader" data-testid="issue-row-leader">
        <Avatar
          v-if="leaderOf(issue).hasOwner"
          :name="leaderOf(issue).label"
          :seed="leaderOf(issue).seed"
          size="sm"
        />
        <span class="issue-leader-name" :class="{ muted: !leaderOf(issue).hasOwner }">
          {{ leaderOf(issue).label }}
        </span>
      </span>

      <span class="issue-row-tasks" data-testid="issue-row-tasks">{{ issueTaskProgress(issue) }}</span>

      <span
        class="issue-priority"
        :class="issuePriorityTone(issue.priority) ? `issue-priority--${issuePriorityTone(issue.priority)}` : ''"
        data-testid="issue-row-priority"
      >{{ issuePriorityLabel(issue.priority) }}</span>

      <span class="issue-row-updated" data-testid="issue-row-updated">
        {{ updatedLabel(issue) }}
      </span>
    </button>
  </div>
</template>

<style scoped>
/* Feedback 147: the list is its own scroll container with a bounded height,
   separated from the filter bar; the header stays visible while rows scroll. */
.issue-list {
  min-width: 0;
  max-height: min(46vh, 460px);
  overflow-y: auto;
  overflow-x: auto;
  border: 1px solid var(--hair);
  border-radius: var(--list-radius);
  background: var(--list-surface-bg);
}
.issue-list-head,
.issue-row {
  display: grid;
  grid-template-columns:
    40px
    minmax(0, 1fr)
    128px
    112px
    48px
    44px
    132px;
  align-items: center;
  column-gap: var(--list-row-gap);
  min-width: 760px;
}
.issue-list-head {
  position: sticky;
  top: 0;
  z-index: 1;
  padding: var(--space-2) var(--space-2-5);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet);
  font-family: var(--mono);
  font-size: 8.5px;
  letter-spacing: .04em;
  color: var(--muted);
  white-space: nowrap;
}
.issue-list-head span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.issue-row {
  width: 100%;
  min-height: var(--list-row-min-height);
  border: 0;
  border-bottom: 1px solid var(--hair);
  background: none;
  padding: var(--list-row-py) var(--list-row-px);
  text-align: left;
  font: inherit;
  color: var(--ink);
  cursor: pointer;
}
.issue-row:last-child {
  border-bottom: 0;
}
.issue-row:hover {
  background: var(--list-row-hover);
}
.issue-row:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: -2px;
}
.issue-row-number {
  font-family: var(--mono);
  font-size: 10px;
  color: var(--muted);
  white-space: nowrap;
}
.issue-row-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--list-title-size);
  font-weight: var(--list-title-weight);
  color: var(--ink);
}
.issue-row-status {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  min-width: 0;
}
.issue-status-pill {
  display: inline-flex;
  align-items: center;
  padding: var(--list-pill-py) var(--list-pill-px);
  border: 1px solid var(--hair);
  border-radius: var(--list-pill-radius);
  font-family: var(--list-pill-font);
  font-size: var(--list-pill-size);
  line-height: 1.5;
  color: var(--muted);
  white-space: nowrap;
}
.issue-status-pill--draft {
  color: var(--muted);
  background: var(--sheet-2);
}
.issue-status-pill--active {
  color: var(--amber);
  border-color: color-mix(in srgb, var(--amber) 35%, var(--hair));
}
.issue-status-pill--done {
  color: var(--green);
  border-color: color-mix(in srgb, var(--green) 35%, var(--hair));
}
.issue-status-pill--bad {
  color: var(--red);
  border-color: color-mix(in srgb, var(--red) 35%, var(--hair));
}
.issue-pending-badge {
  display: inline-flex;
  align-items: center;
  padding: var(--list-pill-py) var(--list-badge-px);
  border: 1px solid color-mix(in srgb, var(--copper) 45%, var(--hair));
  border-radius: var(--list-badge-radius);
  background: color-mix(in srgb, var(--copper) 10%, transparent);
  font-size: var(--list-pill-size);
  line-height: 1.5;
  color: var(--copper);
  white-space: nowrap;
}
.issue-archived-badge {
  display: inline-flex;
  align-items: center;
  padding: var(--list-pill-py) var(--list-badge-px);
  border: 1px solid var(--hair-strong);
  border-radius: var(--list-badge-radius);
  font-family: var(--list-pill-font);
  font-size: var(--list-badge-size);
  line-height: 1.5;
  color: var(--muted);
  white-space: nowrap;
}
.issue-row-leader {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.issue-row-leader :deep(.ui-avatar) {
  flex: 0 0 auto;
}
.issue-leader-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 11.5px;
  color: var(--ink-2);
}
.issue-leader-name.muted {
  color: var(--muted);
}
.issue-row-tasks {
  font-family: var(--mono);
  font-size: 10px;
  color: var(--ink-2);
  white-space: nowrap;
}
.issue-priority {
  font-size: 10.5px;
  color: var(--muted);
  white-space: nowrap;
}
.issue-priority--high {
  color: var(--red);
  font-weight: 600;
}
.issue-priority--medium {
  color: var(--copper);
  font-weight: 600;
}
.issue-priority--low {
  color: var(--muted);
}
.issue-row-updated {
  font-family: var(--mono);
  font-size: var(--list-meta-size);
  line-height: 1.5;
  color: var(--muted);
  white-space: nowrap;
}
</style>
