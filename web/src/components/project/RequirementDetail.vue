<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { errorMessage } from '../../api/client'
import { getKnowledgeFile } from '../../api/knowledge'
import type { Agent, Requirement, Task } from '../../api/types'
import { formatDateTime } from '../../lib/format'
import { leaderPresence, leaderPresenceLabel } from '../../lib/leader'
import { renderMarkdown } from '../../lib/markdown'
import {
  isNotFoundError,
  requirementAcceptancePath,
  requirementHasAcceptanceHistory,
} from '../../lib/projectView'
import { requirementOwnerView } from '../../lib/requirementOwner'
import { requirementStatusLabel, requirementStatusTone, taskStatusLabel, taskStatusTone } from '../../lib/status'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'

/**
 * Real requirement detail (shared by desktop + mobile, F slice).
 *
 * Keeps the prototype hierarchy: leader/status/task-count meta, 目标/验收标准/
 * 硬约束 facts, expandable read-only task rows (owner, branch, MR, worktree,
 * dependency), acceptance record (real `knowledge/acceptance/<id>.md` written
 * by the backend on approval) and the read-only board entry.
 *
 * Boss lifecycle actions (N14) stay here for both shells: cancel with an
 * optional audit reason, reopen only for accepted/closed requirements.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    requirement: Requirement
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
const owner = computed(() => (props.requirement.ownerAgentId ? agentsById.value.get(props.requirement.ownerAgentId) : undefined))
const ownerView = computed(() => requirementOwnerView(props.requirement))
const statusTone = computed(() => requirementStatusTone(props.requirement.status))

const acceptanceEmptyCopy = computed(() => {
  if (props.requirement.status === 'accepted' || props.requirement.status === 'closed') return '验收已通过。'
  if (props.requirement.acceptanceRound > 0) return `第 ${props.requirement.acceptanceRound} 轮验收进行中。`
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
  if (!requirementHasAcceptanceHistory(props.requirement)) {
    acceptanceState.value = 'idle'
    acceptanceHtml.value = ''
    return
  }
  acceptanceState.value = 'loading'
  try {
    const file = await getKnowledgeFile(props.projectId, requirementAcceptancePath(props.requirement.id))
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
  () => [props.projectId, props.requirement.id, props.requirement.status, props.requirement.acceptanceRound] as const,
  () => {
    void loadAcceptance()
  },
  { immediate: true },
)
</script>

<template>
  <article
    class="requirement-detail"
    data-testid="requirement-detail"
    :data-requirement-id="props.requirement.id"
    :data-requirement-status="props.requirement.status"
  >
    <header class="requirement-detail-head">
      <h2 v-if="props.showTitle" class="requirement-detail-title" data-testid="requirement-title">
        {{ props.requirement.title }}
      </h2>
      <div class="requirement-head-row">
        <div class="requirement-detail-meta">
          <button
            v-if="owner && ownerView.status === 'active'"
            type="button"
            class="requirement-leader"
            data-testid="requirement-owner"
            :title="`打开 ${owner.name} 的直聊`"
            @click="openLeader(owner.id)"
          >
            <Avatar :name="owner.name" :seed="owner.id" size="md" />
            <span class="requirement-leader-copy">
              <b>{{ owner.name }}</b>
              <small>负责 · {{ owner.runtime }} · {{ ownerPresence(owner) }}</small>
            </span>
            <span class="requirement-leader-go">打开房间 <Icon name="chevron-right" :size="13" /></span>
          </button>
          <div
            v-else
            class="requirement-leader requirement-leader-static"
            data-testid="requirement-owner"
            :data-owner-status="ownerView.status"
          >
            <Avatar
              v-if="props.requirement.ownerAgentId"
              :name="ownerView.ownerLabel"
              :seed="props.requirement.ownerAgentId"
              size="md"
            />
            <span class="requirement-leader-copy">
              <b>{{ ownerView.ownerLabel }}</b>
              <small>
                {{ ownerView.statusLabel }}<template v-if="owner"> · {{ owner.runtime }} · {{ ownerPresence(owner) }}</template>
              </small>
            </span>
          </div>
          <span
            class="owner-state-chip"
            :class="`owner-tone-${ownerView.statusTone}`"
            data-testid="requirement-owner-status"
          >{{ ownerView.statusLabel }}</span>
          <span
            v-if="ownerView.inFlight"
            class="requirement-inflight-chip"
            :class="{ protected: ownerView.protectedInFlight }"
            data-testid="requirement-inflight"
          >{{ ownerView.inFlightLabel }}</span>
          <span class="requirement-status-pill" :class="statusTone" data-testid="requirement-status">
            {{ requirementStatusLabel(props.requirement.status) }}
          </span>
          <span class="requirement-task-count">{{ props.tasks.length }} 个任务</span>
        </div>
        <div v-if="props.canCancel || props.canReopen" class="requirement-actions">
          <Button
            v-if="props.canCancel"
            size="sm"
            variant="quiet"
            data-testid="requirement-cancel"
            :disabled="props.actionBusy"
            :on-click="props.onCancel"
          >取消需求</Button>
          <Button
            v-if="props.canReopen"
            size="sm"
            data-testid="requirement-reopen"
            :disabled="props.actionBusy"
            :on-click="props.onReopen"
          >重开需求</Button>
        </div>
      </div>
      <ErrorBanner
        v-if="props.actionError"
        class="requirement-action-error"
        :message="props.actionError"
        :retrying="props.actionBusy"
        :on-retry="props.onRetry"
        test-id="requirement-action-error"
      />
    </header>

    <section
      v-if="ownerView.warning"
      class="requirement-owner-note"
      :class="`tone-${ownerView.warning.tone}`"
      data-testid="requirement-owner-warning"
      :data-owner-status="ownerView.status"
      :data-in-flight="ownerView.inFlight ? 'true' : 'false'"
    >
      <b class="requirement-owner-note-title">{{ ownerView.warning.title }}</b>
      <p>{{ ownerView.warning.detail }}</p>
      <p v-if="ownerView.claimHint" class="requirement-owner-note-hint" data-testid="requirement-owner-claim-hint">
        <code>{{ ownerView.claimHint }}</code>
      </p>
      <p v-if="ownerView.overrideHint" class="requirement-owner-note-hint" data-testid="requirement-owner-override-hint">
        <code>{{ ownerView.overrideHint }}</code>
      </p>
    </section>

    <div class="requirement-facts">
      <section class="requirement-fact">
        <div class="requirement-fact-label">目标</div>
        <p>{{ props.requirement.goal || '—' }}</p>
      </section>
      <section class="requirement-fact">
        <div class="requirement-fact-label">验收标准</div>
        <p>{{ props.requirement.acceptance || '—' }}</p>
      </section>
      <section class="requirement-fact">
        <div class="requirement-fact-label">硬约束</div>
        <p>{{ props.requirement.constraints || '—' }}</p>
      </section>
    </div>

    <section class="requirement-block">
      <div class="requirement-block-head">
        <h3>任务</h3>
        <span v-if="!props.loading && !props.error">{{ props.tasks.length }} 个</span>
      </div>

      <ErrorBanner
        v-if="props.error"
        message="需求加载失败，请重试。"
        :hint="props.error"
        :retrying="props.loading"
        :on-retry="props.onRetry"
        test-id="requirement-error"
      />
      <div v-else-if="props.loading" class="requirement-tasks-skeleton" aria-hidden="true">
        <div class="requirement-skeleton-row"></div>
        <div class="requirement-skeleton-row short"></div>
      </div>
      <p v-else-if="!props.tasks.length" class="requirement-empty" data-testid="requirement-tasks-empty">还没有任务。</p>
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

    <section class="requirement-block" data-testid="requirement-acceptance">
      <div class="requirement-block-head">
        <h3>验收记录</h3>
        <span v-if="props.requirement.acceptanceRound > 0">第 {{ props.requirement.acceptanceRound }} 轮</span>
      </div>

      <div v-if="acceptanceState === 'loading'" class="requirement-tasks-skeleton" aria-hidden="true">
        <div class="requirement-skeleton-row"></div>
        <div class="requirement-skeleton-row medium"></div>
      </div>
      <ErrorBanner
        v-else-if="acceptanceState === 'error'"
        message="验收记录加载失败，请重试。"
        :hint="acceptanceError"
        :on-retry="retryAcceptance"
        test-id="requirement-acceptance-error"
      />
      <div
        v-else-if="acceptanceState === 'ready'"
        class="knowledge-file-body acceptance-record"
        data-testid="requirement-acceptance-record"
        v-html="acceptanceHtml"
      ></div>
      <p v-else class="requirement-empty" data-testid="requirement-acceptance-empty">{{ acceptanceEmptyCopy }}</p>
    </section>

    <section class="requirement-block requirement-board-card" data-testid="requirement-board-card">
      <div>
        <div class="requirement-block-head"><h3>需求决议白板</h3></div>
        <p class="requirement-empty">所有会议共享。</p>
      </div>
      <Button size="sm" data-testid="requirement-open-board" :on-click="props.onOpenBoard">打开白板</Button>
    </section>
  </article>
</template>

<style scoped>
.requirement-detail {
  min-width: 0;
}
.requirement-detail-head {
  padding-bottom: var(--space-4);
  margin-bottom: var(--space-4);
}
.requirement-detail-title {
  font-size: 30px;
  line-height: 1.2;
  margin: 0 0 var(--space-3);
  overflow-wrap: anywhere;
}
.requirement-head-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2-5);
}
.requirement-head-row .requirement-detail-meta {
  flex: 1 1 0;
  min-width: 0;
  flex-wrap: wrap;
  gap: var(--space-2-5);
}
.requirement-head-row .requirement-status-pill {
  margin-left: auto;
}
.requirement-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  flex: 0 0 auto;
}
.requirement-actions [data-testid='requirement-cancel'] {
  color: var(--red);
}
.requirement-leader-static {
  cursor: default;
}
.requirement-leader-static:hover {
  border-color: var(--hair);
  background: var(--sheet);
}
.requirement-action-error {
  margin-top: var(--space-3);
}
.requirement-status-pill.bad {
  color: var(--red);
}
.requirement-status-pill.warn {
  color: var(--amber);
}
.requirement-status-pill.done {
  color: var(--green);
}
.requirement-facts {
  margin: 0;
}
.requirement-fact p {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.requirement-tasks-skeleton {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2) 0;
}
.requirement-skeleton-row {
  height: 28px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: requirement-pulse 1.3s ease-in-out infinite;
}
.requirement-skeleton-row.short {
  width: 68%;
}
.requirement-skeleton-row.medium {
  width: 82%;
}
@keyframes requirement-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .requirement-skeleton-row {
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
.requirement-board-card {
  align-items: center;
}
@media (max-width: 720px) {
  .requirement-detail-title {
    font-size: 26px;
  }
  .requirement-detail-head {
    padding-bottom: var(--space-3-5);
    margin-bottom: var(--space-3-5);
  }
  .requirement-head-row .requirement-detail-meta {
    flex: 1 1 100%;
    flex-wrap: nowrap;
  }
  .requirement-head-row .requirement-status-pill {
    margin-left: 0;
  }
  .requirement-actions {
    margin-left: 0;
  }
  .requirement-board-card {
    align-items: flex-start;
  }
}
</style>
