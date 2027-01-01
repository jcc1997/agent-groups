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
import ListSurface from '../ui/ListSurface.vue'
import StatusPill from '../ui/StatusPill.vue'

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

type PillTone = 'draft' | 'active' | 'done' | 'bad' | 'neutral'

function statusTone(status: string | undefined): PillTone {
  return (issueListStatusTone(status) as PillTone) || 'neutral'
}
</script>

<template>
  <ListSurface class="issue-list" test-id="issue-list">
    <div class="ui-list-head issue-list-head" aria-hidden="true" data-testid="issue-list-head">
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
        <StatusPill
          :tone="statusTone(issue.status)"
          data-testid="issue-row-status-label"
        >{{ issueListStatusLabel(issue.status) }}</StatusPill>
        <StatusPill
          v-if="hasPendingRequest(issue)"
          tone="pending"
          shape="badge"
          data-testid="issue-row-pending"
        >等 CoS 批</StatusPill>
        <StatusPill
          v-if="isArchivedIssue(issue)"
          tone="archived"
          shape="badge"
          data-testid="issue-row-archived"
        >已归档</StatusPill>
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
  </ListSurface>
</template>

<style scoped>
/* Surface (border / radius / bounded inner scroll) + sticky head visual come
   from the shared ListSurface + `.ui-list-head` primitives; IssueList only
   owns its 7-column grid. */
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
  font-size: var(--font-size-xs);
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
  gap: var(--space-1);
  min-width: 0;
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
  font-size: var(--font-size-11-5);
  color: var(--ink-2);
}
.issue-leader-name.muted {
  color: var(--muted);
}
.issue-row-tasks {
  font-family: var(--mono);
  font-size: var(--font-size-xs);
  color: var(--ink-2);
  white-space: nowrap;
}
.issue-priority {
  font-size: var(--font-size-10-5);
  color: var(--muted);
  white-space: nowrap;
}
.issue-priority--high {
  color: var(--red);
  font-weight: var(--font-weight-semibold);
}
.issue-priority--medium {
  color: var(--copper);
  font-weight: var(--font-weight-semibold);
}
.issue-priority--low {
  color: var(--muted);
}
.issue-row-updated {
  font-family: var(--mono);
  font-size: var(--list-meta-size);
  line-height: var(--line-height-base);
  color: var(--muted);
  white-space: nowrap;
}

/* Phones (<=720): the 7-column table does not fit. Show each issue as a
   compact multi-line row that keeps number, title, status, owner, tasks,
   priority and updated time all on screen (no horizontal scroll). */
@media (max-width: 720px) {
  .issue-list-head { display: none; }
  .issue-row {
    grid-template-columns: auto minmax(0, 1fr) auto;
    grid-template-areas:
      'num title title'
      'status status leader'
      'priority tasks updated';
    row-gap: var(--space-1-25);
    column-gap: var(--space-2);
    min-width: 0;
    padding: var(--space-2-75) var(--space-2-5);
    align-items: center;
  }
  .issue-row-number {
    grid-area: num;
    align-self: start;
    padding-top: 3px;
  }
  .issue-row-title {
    grid-area: title;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    white-space: normal;
    overflow: hidden;
  }
  .issue-row-status {
    grid-area: status;
    justify-self: start;
  }
  .issue-row-leader {
    grid-area: leader;
    justify-self: end;
    max-width: 56vw;
  }
  .issue-priority {
    grid-area: priority;
    justify-self: start;
  }
  .issue-row-tasks {
    grid-area: tasks;
    justify-self: start;
    margin-left: var(--space-1);
  }
  .issue-row-updated {
    grid-area: updated;
    justify-self: end;
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .issue-row-number,
  .issue-row-tasks,
  .issue-priority {
    font-size: 11px;
  }
}
</style>
