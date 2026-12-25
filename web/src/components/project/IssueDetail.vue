<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import { getKnowledgeFile } from '../../api/knowledge'
import type { Agent, Issue, Task } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import { leaderPresence, leaderPresenceLabel } from '../../lib/leader'
import { renderMarkdown } from '../../lib/markdown'
import {
  isNotFoundError,
  issueAcceptancePath,
  issueHasAcceptanceHistory,
} from '../../lib/projectView'
import { issueOwnerView } from '../../lib/issueOwner'
import { issueStatusLabel, issueStatusTone, taskStatusLabel, taskStatusTone } from '../../lib/status'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'

/**
 * Real issue detail (shared by desktop + mobile, F slice).
 *
 * Keeps the prototype hierarchy: leader/status/task-count meta, 目标/验收标准/
 * 硬约束 facts, expandable read-only task rows (owner, branch, MR, worktree,
 * dependency), acceptance record (real `knowledge/acceptance/<id>.md` written
 * by the backend on approval) and the read-only board entry.
 *
 * Boss lifecycle actions (N14) stay here for both shells: cancel with an
 * optional audit reason, reopen only for accepted/closed issues.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    issue: Issue
    tasks?: Task[]
    agents?: Agent[]
    loading?: boolean
    error?: string
    actionBusy?: boolean
    actionError?: string
    canCancel?: boolean
    canReopen?: boolean
    showTitle?: boolean
    initialTaskId?: string
    onCancel: () => void
    onReopen: () => void
    onOpenBoard: () => void
    onOpenLeader: (agentId: string) => void
    onRetry: () => void
  }>(),
  {
    tasks: () => [],
    agents: () => [],
    loading: false,
    error: '',
    actionBusy: false,
    actionError: '',
    canCancel: false,
    canReopen: false,
    showTitle: false,
    initialTaskId: '',
  },
)

const expandedTaskId = ref('')
const acceptanceState = ref<'idle' | 'loading' | 'ready' | 'missing' | 'error'>('idle')
const acceptanceHtml = ref('')
const acceptanceError = ref('')
let acceptanceSeq = 0

const agentsById = computed(() => new Map(props.agents.map((agent) => [agent.id, agent])))
const owner = computed(() => (props.issue.ownerAgentId ? agentsById.value.get(props.issue.ownerAgentId) : undefined))
const ownerView = computed(() => issueOwnerView(props.issue))
const statusTone = computed(() => issueStatusTone(props.issue.status))

const acceptanceEmptyCopy = computed(() => {
  if (props.issue.status === 'accepted' || props.issue.status === 'closed') return '验收已通过。'
  if (props.issue.acceptanceRound > 0) return `第 ${props.issue.acceptanceRound} 轮验收进行中。`
  return '尚未验收。'
})

watch(
  () => [props.initialTaskId, props.tasks] as const,
  ([taskId, tasks]) => {
    if (!taskId) return
    if (tasks.some((task) => task.id === taskId)) expandedTaskId.value = taskId
  },
  { immediate: true },
)

function agentName(agentId?: string): string {
  if (!agentId) return '未指派'
  return agentsById.value.get(agentId)?.name ?? agentId
}

function ownerPresence(agent: Agent): string {
  return leaderPresenceLabel(leaderPresence(agent.status))
}

function taskOwner(task: Task): string {
  return task.ownerAgentId ? agentName(task.ownerAgentId) : '未指派'
}

function toggleTask(taskId: string): void {
  expandedTaskId.value = expandedTaskId.value === taskId ? '' : taskId
}

function httpUrl(value?: string): string {
  return value && /^https?:\/\//i.test(value) ? value : ''
}

function taskTime(task: Task): string {
  return formatDateTime(task.updatedAt) || '—'
}

/** The backend may project an empty dependency set as the literal "[]". */
function taskDependencies(task: Task): string {
  const raw = (task.dependsOn ?? '').trim()
  if (!raw || raw === '[]' || raw === 'null') return ''
  return raw
}

function openLeader(agentId?: string): void {
  if (agentId) props.onOpenLeader(agentId)
}

async function loadAcceptance(): Promise<void> {
  const seq = ++acceptanceSeq
  acceptanceError.value = ''
  if (!issueHasAcceptanceHistory(props.issue)) {
    acceptanceState.value = 'idle'
    acceptanceHtml.value = ''
    return
  }
  acceptanceState.value = 'loading'
  try {
    const file = await getKnowledgeFile(props.projectId, issueAcceptancePath(props.issue.id))
    if (seq !== acceptanceSeq) return
    acceptanceHtml.value = renderMarkdown(file.content)
    acceptanceState.value = 'ready'
  } catch (cause) {
    if (seq !== acceptanceSeq) return
    acceptanceHtml.value = ''
    if (isNotFoundError(cause)) {
      acceptanceState.value = 'missing'
    } else {
      acceptanceError.value = errorMessage(cause)
      acceptanceState.value = 'error'
    }
  }
}

function retryAcceptance(): void {
  void loadAcceptance()
}

watch(
  () => [props.projectId, props.issue.id, props.issue.status, props.issue.acceptanceRound] as const,
  () => {
    void loadAcceptance()
  },
  { immediate: true },
)
</script>

<template>
  <article
    class="issue-detail"
    data-testid="issue-detail"
    :data-issue-id="props.issue.id"
    :data-issue-status="props.issue.status"
  >
    <header class="issue-detail-head">
      <h2 v-if="props.showTitle" class="issue-detail-title" data-testid="issue-title">
        {{ props.issue.title }}
      </h2>
      <div class="issue-head-row">
        <div class="issue-detail-meta">
          <button
            v-if="owner && ownerView.status === 'active'"
            type="button"
            class="issue-leader"
            data-testid="issue-owner"
            :title="`打开 ${owner.name} 的直聊`"
            @click="openLeader(owner.id)"
          >
            <Avatar :name="owner.name" :seed="owner.id" size="md" />
            <span class="issue-leader-copy">
              <b>{{ owner.name }}</b>
              <small>负责 · {{ owner.runtime }} · {{ ownerPresence(owner) }}</small>
            </span>
            <span class="issue-leader-go">打开房间 <Icon name="chevron-right" :size="13" /></span>
          </button>
          <div
            v-else
            class="issue-leader issue-leader-static"
            data-testid="issue-owner"
            :data-owner-status="ownerView.status"
          >
            <Avatar
              v-if="props.issue.ownerAgentId"
              :name="ownerView.ownerLabel"
              :seed="props.issue.ownerAgentId"
              size="md"
            />
            <span class="issue-leader-copy">
              <b>{{ ownerView.ownerLabel }}</b>
              <small>
                {{ ownerView.statusLabel }}<template v-if="owner"> · {{ owner.runtime }} · {{ ownerPresence(owner) }}</template>
              </small>
            </span>
          </div>
          <span
            class="owner-state-chip"
            :class="`owner-tone-${ownerView.statusTone}`"
            data-testid="issue-owner-status"
          >{{ ownerView.statusLabel }}</span>
          <span
            v-if="ownerView.inFlight"
            class="issue-inflight-chip"
            :class="{ protected: ownerView.protectedInFlight }"
            data-testid="issue-inflight"
          >{{ ownerView.inFlightLabel }}</span>
          <span class="issue-status-pill" :class="statusTone" data-testid="issue-status">
            {{ issueStatusLabel(props.issue.status) }}
          </span>
          <span class="issue-task-count">{{ props.tasks.length }} 个任务</span>
        </div>
        <div v-if="props.canCancel || props.canReopen" class="issue-actions">
          <Button
            v-if="props.canCancel"
            size="sm"
            variant="quiet"
            data-testid="issue-cancel"
            :disabled="props.actionBusy"
            :on-click="props.onCancel"
          >取消 issue</Button>
          <Button
            v-if="props.canReopen"
            size="sm"
            data-testid="issue-reopen"
            :disabled="props.actionBusy"
            :on-click="props.onReopen"
          >重开 issue</Button>
        </div>
      </div>
      <ErrorBanner
        v-if="props.actionError"
        class="issue-action-error"
        :message="props.actionError"
        :retrying="props.actionBusy"
        :on-retry="props.onRetry"
        test-id="issue-action-error"
      />
    </header>

    <section
      v-if="ownerView.warning"
      class="issue-owner-note"
      :class="`tone-${ownerView.warning.tone}`"
      data-testid="issue-owner-warning"
      :data-owner-status="ownerView.status"
      :data-in-flight="ownerView.inFlight ? 'true' : 'false'"
    >
      <b class="issue-owner-note-title">{{ ownerView.warning.title }}</b>
      <p>{{ ownerView.warning.detail }}</p>
      <p v-if="ownerView.claimHint" class="issue-owner-note-hint" data-testid="issue-owner-claim-hint">
        <code>{{ ownerView.claimHint }}</code>
      </p>
      <p v-if="ownerView.overrideHint" class="issue-owner-note-hint" data-testid="issue-owner-override-hint">
        <code>{{ ownerView.overrideHint }}</code>
      </p>
    </section>

    <div class="issue-facts">
      <section class="issue-fact">
        <div class="issue-fact-label">目标</div>
        <p>{{ props.issue.goal || '—' }}</p>
      </section>
      <section class="issue-fact">
        <div class="issue-fact-label">验收标准</div>
        <p>{{ props.issue.acceptance || '—' }}</p>
      </section>
      <section class="issue-fact">
        <div class="issue-fact-label">硬约束</div>
        <p>{{ props.issue.constraints || '—' }}</p>
      </section>
    </div>

    <section class="issue-block">
      <div class="issue-block-head">
        <h3>任务</h3>
        <span v-if="!props.loading && !props.error">{{ props.tasks.length }} 个</span>
      </div>

      <ErrorBanner
        v-if="props.error"
        message="issue 加载失败，请重试。"
        :hint="props.error"
        :retrying="props.loading"
        :on-retry="props.onRetry"
        test-id="issue-error"
      />
      <div v-else-if="props.loading" class="issue-tasks-skeleton" aria-hidden="true">
        <div class="issue-skeleton-row"></div>
        <div class="issue-skeleton-row short"></div>
      </div>
      <EmptyState
        v-else-if="!props.tasks.length"
        title="还没有任务"
        description="Leader 收到 issue 后会拆成任务并派给 niuma；可以先在 Leader 房间确认目标。"
        data-testid="issue-tasks-empty"
      />
      <div v-else class="task-list">
        <article
          v-for="task in props.tasks"
          :key="task.id"
          class="task-item"
          data-testid="task-row"
          :data-task-id="task.id"
        >
          <button
            type="button"
            class="task-summary"
            data-testid="task-toggle"
            :aria-expanded="expandedTaskId === task.id"
            @click="toggleTask(task.id)"
          >
            <span class="task-title">{{ task.title }}</span>
            <span class="task-meta">
              <span class="task-owner">{{ taskOwner(task) }}</span>
              <span class="task-status" :class="taskStatusTone(task.status)">{{ taskStatusLabel(task.status) }}</span>
              <Icon name="chevron-right" :size="13" class="task-chevron" :class="{ open: expandedTaskId === task.id }" />
            </span>
          </button>
          <div v-if="expandedTaskId === task.id" class="task-detail" data-testid="task-detail">
            <div class="task-detail-grid">
              <span>负责人</span><b>{{ taskOwner(task) }}</b>
              <template v-if="task.updatedAt"><span>更新时间</span><b>{{ taskTime(task) }}</b></template>
              <template v-if="task.branch"><span>分支</span><b class="mono task-detail-value">{{ task.branch }}</b></template>
              <template v-if="task.mrUrl">
                <span>MR</span>
                <b class="mono task-detail-value">
                  <a
                    v-if="httpUrl(task.mrUrl)"
                    :href="httpUrl(task.mrUrl)"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="task-link"
                  >{{ task.mrUrl }}</a>
                  <template v-else>{{ task.mrUrl }}</template>
                </b>
              </template>
              <template v-if="taskDependencies(task)"><span>依赖</span><b class="mono task-detail-value">{{ taskDependencies(task) }}</b></template>
              <template v-if="task.worktree"><span>worktree</span><b class="mono task-detail-value">{{ task.worktree }}</b></template>
            </div>
            <p v-if="task.description" class="task-detail-text">{{ task.description }}</p>
          </div>
        </article>
      </div>
    </section>

    <section class="issue-block" data-testid="issue-acceptance">
      <div class="issue-block-head">
        <h3>验收记录</h3>
        <span v-if="props.issue.acceptanceRound > 0">第 {{ props.issue.acceptanceRound }} 轮</span>
      </div>

      <div v-if="acceptanceState === 'loading'" class="issue-tasks-skeleton" aria-hidden="true">
        <div class="issue-skeleton-row"></div>
        <div class="issue-skeleton-row medium"></div>
      </div>
      <ErrorBanner
        v-else-if="acceptanceState === 'error'"
        message="验收记录加载失败，请重试。"
        :hint="acceptanceError"
        :on-retry="retryAcceptance"
        test-id="issue-acceptance-error"
      />
      <div
        v-else-if="acceptanceState === 'ready'"
        class="knowledge-file-body acceptance-record"
        data-testid="issue-acceptance-record"
        v-html="acceptanceHtml"
      ></div>
      <p v-else class="issue-empty" data-testid="issue-acceptance-empty">{{ acceptanceEmptyCopy }}</p>
    </section>

    <section class="issue-block issue-board-card" data-testid="issue-board-card">
      <div>
        <div class="issue-block-head"><h3>issue 决议白板</h3></div>
        <p class="issue-empty">所有会议共享。</p>
      </div>
      <Button size="sm" data-testid="issue-open-board" :on-click="props.onOpenBoard">打开白板</Button>
    </section>
  </article>
</template>

<style scoped>
.issue-detail {
  min-width: 0;
}
.issue-detail-head {
  padding-bottom: var(--space-4);
  margin-bottom: var(--space-4);
}
.issue-detail-title {
  font-size: 30px;
  line-height: 1.2;
  margin: 0 0 var(--space-3);
  overflow-wrap: anywhere;
}
.issue-head-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2-5);
}
.issue-head-row .issue-detail-meta {
  flex: 1 1 0;
  min-width: 0;
  flex-wrap: wrap;
  gap: var(--space-2-5);
}
.issue-head-row .issue-status-pill {
  margin-left: auto;
}
.issue-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  flex: 0 0 auto;
}
.issue-actions [data-testid='issue-cancel'] {
  color: var(--red);
}
.issue-leader-static {
  cursor: default;
}
.issue-leader-static:hover {
  border-color: var(--hair);
  background: var(--sheet);
}
.issue-action-error {
  margin-top: var(--space-3);
}
.issue-status-pill.bad {
  color: var(--red);
}
.issue-status-pill.warn {
  color: var(--amber);
}
.issue-status-pill.done {
  color: var(--green);
}
.issue-facts {
  margin: 0;
}
.issue-fact p {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.issue-tasks-skeleton {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2) 0;
}
.issue-skeleton-row {
  height: 28px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: issue-pulse 1.3s ease-in-out infinite;
}
.issue-skeleton-row.short {
  width: 68%;
}
.issue-skeleton-row.medium {
  width: 82%;
}
@keyframes issue-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .issue-skeleton-row {
    animation: none;
  }
}
.task-summary {
  color: var(--ink);
  cursor: pointer;
}
.task-title {
  min-width: 0;
  overflow-wrap: anywhere;
}
.task-meta {
  flex: 0 0 auto;
}
.task-owner {
  white-space: nowrap;
}
.task-status {
  white-space: nowrap;
}
.task-status.done {
  color: var(--green);
}
.task-status.warn {
  color: var(--amber);
}
.task-status.bad {
  color: var(--red);
}
.task-chevron {
  transition: transform 0.16s var(--ease);
}
.task-chevron.open {
  transform: rotate(90deg);
}
.task-detail-value {
  min-width: 0;
  overflow-wrap: anywhere;
  font-weight: 500;
}
.task-link {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
  overflow-wrap: anywhere;
}
.task-detail-grid {
  grid-template-columns: 72px minmax(0, 1fr);
  align-items: baseline;
}
.task-detail-text {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.acceptance-record {
  max-width: none;
  font-size: 12.5px;
}
.acceptance-record :deep(h1) {
  font-family: var(--serif);
  font-size: 19px;
  font-weight: 500;
  color: var(--ink);
  margin: 0 0 var(--space-2);
  line-height: 1.25;
}
.acceptance-record :deep(h2) {
  font-family: var(--serif);
  font-size: 14px;
  font-weight: 500;
  color: var(--ink);
  margin: var(--space-3) 0 var(--space-1-5);
}
.acceptance-record :deep(p) {
  margin: 0 0 var(--space-2);
}
.acceptance-record :deep(ul) {
  margin: 0 0 var(--space-2);
  padding-left: var(--space-5);
}
.acceptance-record :deep(li) {
  margin-bottom: var(--space-0-5);
}
.issue-board-card {
  align-items: center;
}
@media (max-width: 720px) {
  .issue-detail-title {
    font-size: 26px;
  }
  .issue-detail-head {
    padding-bottom: var(--space-3-5);
    margin-bottom: var(--space-3-5);
  }
  .issue-head-row .issue-detail-meta {
    flex: 1 1 100%;
    flex-wrap: nowrap;
  }
  .issue-head-row .issue-status-pill {
    margin-left: 0;
  }
  .issue-actions {
    margin-left: 0;
  }
  .issue-board-card {
    align-items: flex-start;
  }
}
</style>
