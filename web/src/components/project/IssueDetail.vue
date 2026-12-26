<script setup lang="ts">
import { computed, getCurrentInstance, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Router } from 'vue-router'
import { errorMessage } from '../../api/client'
import type { Agent, Issue, IssuePatch, Task } from '../../api/types'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { formatDateTime } from '../../lib/format'
import {
  emptyIssueFrameCopy,
  issuePendingRequestBanner,
  issueTaskStatusLabel,
  issueTaskStatusTone,
  issueTrackSelectOptions,
  taskAnchorFromHash,
  taskAnchorId,
  taskBriefSource,
  taskDependencyDisplays,
} from '../../lib/issueDetail'
import { ISSUE_PRIORITY_OPTIONS, issueListStatusLabel, issueListStatusTone } from '../../lib/issueList'
import { issueOwnerView } from '../../lib/issueOwner'
import { leaderPresence, leaderPresenceLabel } from '../../lib/leader'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import MarkdownView from '../ui/MarkdownView.vue'

/**
 * Issue detail page (T7a): header (`#number title`, four-state status,
 * clickable owner, immediate priority/Track PATCH), pending-request banner,
 * Markdown in-place editing for goal/Frame with unsaved leave guard, and the
 * task list with expandable Brief panels + `#task-N` deep-link anchors.
 *
 * Owner warning/status projections and the legacy cancel/reopen props remain
 * for existing callers/tests; old goal/acceptance/constraint facts, acceptance
 * knowledge loading and the board entry are intentionally removed.
 */
const props = withDefaults(
  defineProps<{
    projectId: string
    issue: Issue
    tasks?: Task[]
    agents?: Agent[]
    /** Playbook Track names for the Track selector. */
    tracks?: string[]
    /** Current route hash (with or without `#`) for `#task-N` deep links. */
    hash?: string
    loading?: boolean
    error?: string
    actionBusy?: boolean
    actionError?: string
    canCancel?: boolean
    canReopen?: boolean
    /** Kept for older callers; the header is always rendered in T7a. */
    showTitle?: boolean
    initialTaskId?: string
    onCancel?: () => void
    onReopen?: () => void
    /** Kept for older callers; the board entry is no longer shown. */
    onOpenBoard?: () => void
    onOpenLeader?: (agentId: string) => void
    onRetry?: () => void
    onUpdateIssue?: (patch: IssuePatch) => Promise<unknown>
    onOpenPendingRequest?: (url: string) => void
  }>(),
  {
    tasks: () => [],
    agents: () => [],
    tracks: () => [],
    hash: '',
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

const instance = getCurrentInstance()
const router = instance?.appContext.config.globalProperties.$router as Router | undefined
const rootRef = ref<HTMLElement | null>(null)

/* ------------------------------ owner / status --------------------------- */

const agentsById = computed(() => new Map(props.agents.map((agent) => [agent.id, agent])))
const owner = computed(() =>
  props.issue.ownerAgentId ? agentsById.value.get(props.issue.ownerAgentId) : undefined,
)
const ownerView = computed(() => issueOwnerView(props.issue))
const ownerHasAgent = computed(() => Boolean(props.issue.ownerAgentId))
const issueStatusText = computed(() => issueListStatusLabel(props.issue.status))
const issueStatusToneClass = computed(() => issueListStatusTone(props.issue.status))

function ownerPresence(agent: Agent): string {
  return leaderPresenceLabel(leaderPresence(agent.status))
}

function openLeader(agentId?: string): void {
  if (agentId) props.onOpenLeader?.(agentId)
}

/* --------------------------- priority / Track PATCH ---------------------- */

const priorityValue = ref((props.issue.priority ?? '').trim().toLowerCase())
const prioritySaving = ref(false)
const priorityError = ref('')
const trackValue = ref((props.issue.track ?? '').trim())
const trackSaving = ref(false)
const trackError = ref('')

watch(
  () => (props.issue.priority ?? '').trim().toLowerCase(),
  (value) => {
    if (!prioritySaving.value) priorityValue.value = value
  },
)
watch(
  () => (props.issue.track ?? '').trim(),
  (value) => {
    if (!trackSaving.value) trackValue.value = value
  },
)

const priorityValid = computed(() =>
  ISSUE_PRIORITY_OPTIONS.some((option) => option.value === priorityValue.value),
)
const trackOptions = computed(() => issueTrackSelectOptions(props.tracks, trackValue.value))

async function requestPatch(patch: IssuePatch): Promise<void> {
  if (!props.onUpdateIssue) throw new Error('issue 暂时无法保存，请稍后重试。')
  await props.onUpdateIssue(patch)
}

async function changePriority(event: Event): Promise<void> {
  const select = event.target as HTMLSelectElement
  const next = select.value
  const previous = priorityValue.value
  if (next === previous) return
  if (prioritySaving.value) {
    select.value = previous
    return
  }
  if (!ISSUE_PRIORITY_OPTIONS.some((option) => option.value === next)) {
    select.value = previous
    priorityError.value = '优先级不合法，只能是高、中、低。'
    return
  }
  priorityValue.value = next
  prioritySaving.value = true
  priorityError.value = ''
  try {
    await requestPatch({ priority: next })
  } catch (cause) {
    priorityValue.value = previous
    select.value = previous
    priorityError.value = errorMessage(cause)
  } finally {
    prioritySaving.value = false
  }
}

async function changeTrack(event: Event): Promise<void> {
  const select = event.target as HTMLSelectElement
  const next = select.value
  const previous = trackValue.value
  if (next === previous) return
  if (trackSaving.value) {
    select.value = previous
    return
  }
  if (next && !trackOptions.value.some((option) => option.value === next)) {
    select.value = previous
    trackError.value = 'Track 不在当前 Playbook 的 Track 列表里。'
    return
  }
  trackValue.value = next
  trackSaving.value = true
  trackError.value = ''
  try {
    await requestPatch({ track: next })
  } catch (cause) {
    trackValue.value = previous
    select.value = previous
    trackError.value = errorMessage(cause)
  } finally {
    trackSaving.value = false
  }
}

/* -------------------------- pending approval banner ---------------------- */

const pendingBanner = computed(() => issuePendingRequestBanner(props.issue.pendingRequest))

function openPendingRequest(): void {
  const path = pendingBanner.value?.path
  if (!path) return
  if (props.onOpenPendingRequest) {
    props.onOpenPendingRequest(path)
    return
  }
  if (router?.push) void Promise.resolve(router.push(path)).catch(() => {})
}

/* --------------------------- goal / Frame editing ------------------------ */

const goalEditing = ref(false)
const goalDraft = ref('')
const goalBase = ref('')
const goalSaving = ref(false)
const goalError = ref('')
const goalInputRef = ref<HTMLTextAreaElement | null>(null)

const frameEditing = ref(false)
const frameDraft = ref('')
const frameBase = ref('')
const frameSaving = ref(false)
const frameError = ref('')
const frameInputRef = ref<HTMLTextAreaElement | null>(null)

const hasFrame = computed(() => (props.issue.frame ?? '').trim() !== '')
const emptyFrameCopy = computed(() => emptyIssueFrameCopy(props.issue, props.agents))

// Any unsaved draft in either editor blocks leaving via router / beforeunload.
const dirty = computed(
  () =>
    (goalEditing.value && goalDraft.value !== goalBase.value) ||
    (frameEditing.value && frameDraft.value !== frameBase.value),
)
const { allowLeave } = useUnsavedChanges(dirty)

function startEditGoal(): void {
  if (goalSaving.value) return
  goalBase.value = props.issue.goal ?? ''
  goalDraft.value = goalBase.value
  goalError.value = ''
  goalEditing.value = true
  void nextTick(() => goalInputRef.value?.focus?.())
}

function cancelGoal(): void {
  if (goalSaving.value) return
  goalEditing.value = false
  goalDraft.value = goalBase.value
  goalError.value = ''
}

async function saveGoal(): Promise<void> {
  if (goalSaving.value || !goalEditing.value) return
  const content = goalDraft.value
  goalSaving.value = true
  goalError.value = ''
  try {
    await requestPatch({ goal: content })
    goalBase.value = content
    goalDraft.value = content
    goalEditing.value = false
  } catch (cause) {
    goalError.value = errorMessage(cause)
  } finally {
    goalSaving.value = false
  }
}

function onGoalKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    if (goalSaving.value) return
    event.preventDefault()
    event.stopPropagation()
    cancelGoal()
    return
  }
  if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
    event.preventDefault()
    void saveGoal()
  }
}

function startEditFrame(): void {
  if (frameSaving.value) return
  frameBase.value = props.issue.frame ?? ''
  frameDraft.value = frameBase.value
  frameError.value = ''
  frameEditing.value = true
  void nextTick(() => frameInputRef.value?.focus?.())
}

function cancelFrame(): void {
  if (frameSaving.value) return
  frameEditing.value = false
  frameDraft.value = frameBase.value
  frameError.value = ''
}

async function saveFrame(): Promise<void> {
  if (frameSaving.value || !frameEditing.value) return
  const content = frameDraft.value
  frameSaving.value = true
  frameError.value = ''
  try {
    await requestPatch({ frame: content })
    frameBase.value = content
    frameDraft.value = content
    frameEditing.value = false
  } catch (cause) {
    frameError.value = errorMessage(cause)
  } finally {
    frameSaving.value = false
  }
}

function onFrameKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') {
    if (frameSaving.value) return
    event.preventDefault()
    event.stopPropagation()
    cancelFrame()
    return
  }
  if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
    event.preventDefault()
    void saveFrame()
  }
}

// Switching issue (same mounted component) starts clean; server SSE updates
// never touch an active draft, and displayed content follows latest props
// once editing ends.
watch(
  () => props.issue.id,
  () => {
    goalEditing.value = false
    frameEditing.value = false
    goalError.value = ''
    frameError.value = ''
    goalDraft.value = goalBase.value
    frameDraft.value = frameBase.value
    allowLeave.value = false
  },
)

/* ------------------------------ task list -------------------------------- */

const expandedTaskId = ref('')
const highlightedAnchor = ref('')
let highlightTimer: ReturnType<typeof setTimeout> | null = null

const tasksKey = computed(() => props.tasks.map((task) => `${task.id}:${task.number ?? 0}`).join('|'))
const currentHash = computed(() => {
  if (props.hash) return props.hash
  return typeof window !== 'undefined' ? window.location.hash : ''
})

function agentDisplayName(agentId?: string): string {
  if (!agentId) return '未指派'
  return agentsById.value.get(agentId)?.name ?? agentId
}

function taskOwner(task: Task): string {
  return task.ownerAgentId ? agentDisplayName(task.ownerAgentId) : '未指派'
}

function taskTime(task: Task): string {
  return task.updatedAt ? formatDateTime(task.updatedAt) : ''
}

function toggleTask(taskId: string): void {
  expandedTaskId.value = expandedTaskId.value === taskId ? '' : taskId
}

function isTaskExpanded(task: Task): boolean {
  return expandedTaskId.value === task.id
}

function isTaskHighlighted(task: Task): boolean {
  const anchor = taskAnchorId(task)
  return Boolean(anchor && highlightedAnchor.value === anchor)
}

function taskCompletion(task: Task): string {
  return (task.completionCriteria ?? '').trim() ? (task.completionCriteria ?? '') : '—'
}

function taskDependencies(task: Task) {
  return taskDependencyDisplays(task, props.tasks)
}

function httpUrl(value?: string): string {
  return value && /^https?:\/\//i.test(value) ? value : ''
}

async function applyTaskAnchor(hash: string): Promise<void> {
  const anchor = taskAnchorFromHash(hash)
  if (!anchor) return
  await nextTick()
  const root = rootRef.value
  const target =
    root?.querySelector<HTMLElement>(`[id="${anchor}"]`) ??
    (typeof document !== 'undefined' ? document.getElementById(anchor) : null)
  if (!target) return
  const task = props.tasks.find((item) => taskAnchorId(item) === anchor)
  if (task) expandedTaskId.value = task.id
  highlightedAnchor.value = anchor
  if (highlightTimer) clearTimeout(highlightTimer)
  highlightTimer = setTimeout(() => {
    if (highlightedAnchor.value === anchor) highlightedAnchor.value = ''
    highlightTimer = null
  }, 1800)
  if (typeof target.scrollIntoView === 'function') {
    target.scrollIntoView({ block: 'center', behavior: 'auto' })
  }
}

watch(
  () => [currentHash.value, tasksKey.value] as const,
  () => {
    void applyTaskAnchor(currentHash.value)
  },
  { flush: 'post' },
)

onMounted(() => {
  void applyTaskAnchor(currentHash.value)
})

watch(
  () => [props.initialTaskId, props.tasks] as const,
  ([taskId, tasks]) => {
    if (taskId && tasks.some((task) => task.id === taskId)) expandedTaskId.value = taskId
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (highlightTimer) clearTimeout(highlightTimer)
  highlightTimer = null
})
</script>

<template>
  <article
    ref="rootRef"
    class="issue-detail"
    data-testid="issue-detail"
    :data-issue-id="props.issue.id"
    :data-issue-status="props.issue.status"
  >
    <header class="issue-detail-head">
      <h2 class="issue-detail-title" data-testid="issue-title" :title="props.issue.title">#{{ props.issue.number ?? 0 }} {{ props.issue.title }}</h2>

      <a
        v-if="pendingBanner"
        class="issue-pending-banner"
        :class="{ 'issue-pending-banner-static': !pendingBanner.path }"
        :href="pendingBanner.path || undefined"
        data-testid="issue-pending-request"
        :data-kind="pendingBanner.kind || undefined"
        :data-target="pendingBanner.path || undefined"
        :aria-disabled="pendingBanner.path ? undefined : 'true'"
        @click.prevent.stop="openPendingRequest"
      >
        <span class="issue-pending-dot" aria-hidden="true"></span>
        <span class="issue-pending-copy" data-testid="issue-pending-copy">{{ pendingBanner.copy }}</span>
        <span v-if="pendingBanner.path" class="issue-pending-go">去房间处理 <Icon name="chevron-right" :size="13" /></span>
      </a>

      <div class="issue-head-row">
        <div class="issue-detail-meta">
          <button
            v-if="ownerHasAgent && ownerView.status === 'active'"
            type="button"
            class="issue-leader"
            data-testid="issue-owner"
            :title="`打开 ${owner?.name ?? ownerView.ownerLabel} 的直聊`"
            @click.stop="openLeader(props.issue.ownerAgentId)"
          >
            <Avatar
              :name="owner?.name ?? ownerView.ownerLabel"
              :seed="props.issue.ownerAgentId"
              size="md"
            />
            <span class="issue-leader-copy">
              <b>{{ owner?.name ?? ownerView.ownerLabel }}</b>
              <small>
                负责<template v-if="owner"> · {{ owner.runtime }} · {{ ownerPresence(owner) }}</template>
              </small>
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
              v-if="ownerHasAgent"
              :name="ownerView.ownerLabel"
              :seed="props.issue.ownerAgentId"
              size="md"
            />
            <span class="issue-leader-copy">
              <b>{{ ownerHasAgent ? ownerView.ownerLabel : '未指派' }}</b>
              <small v-if="ownerHasAgent">
                {{ ownerView.statusLabel }}<template v-if="owner"> · {{ owner.runtime }} · {{ ownerPresence(owner) }}</template>
              </small>
              <small v-else>未分配负责人 · {{ ownerView.statusLabel }}</small>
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
          <span class="issue-status-pill" :class="issueStatusToneClass" data-testid="issue-status">
            {{ issueStatusText }}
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

      <div class="issue-controls" data-testid="issue-controls">
        <label class="issue-control">
          <span class="issue-control-label">优先级</span>
          <select
            class="ui-control issue-control-select"
            data-testid="issue-priority-select"
            aria-label="优先级"
            :value="priorityValue"
            :disabled="prioritySaving"
            @change="changePriority"
          >
            <option v-if="!priorityValid" value="" disabled>未设置</option>
            <option v-for="option in ISSUE_PRIORITY_OPTIONS" :key="option.value" :value="option.value">
              {{ option.label }}
            </option>
          </select>
        </label>
        <label class="issue-control">
          <span class="issue-control-label">Track</span>
          <select
            class="ui-control issue-control-select"
            data-testid="issue-track-select"
            aria-label="Track"
            :value="trackValue"
            :disabled="trackSaving"
            @change="changeTrack"
          >
            <option v-for="option in trackOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </option>
          </select>
        </label>
      </div>
      <div v-if="priorityError || trackError" class="issue-patch-errors">
        <p v-if="priorityError" class="issue-edit-error" data-testid="issue-priority-error" role="alert">
          {{ priorityError }}
        </p>
        <p v-if="trackError" class="issue-edit-error" data-testid="issue-track-error" role="alert">
          {{ trackError }}
        </p>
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

    <section class="issue-block issue-edit-section" data-testid="issue-goal-section">
      <div class="issue-block-head">
        <h3>背景和想要的结果</h3>
        <Button
          v-if="!goalEditing"
          size="sm"
          variant="quiet"
          data-testid="issue-goal-edit"
          :on-click="startEditGoal"
        >编辑</Button>
      </div>
      <template v-if="goalEditing">
        <textarea
          ref="goalInputRef"
          v-model="goalDraft"
          class="textarea ui-control issue-edit-textarea"
          data-testid="issue-goal-input"
          aria-label="背景和想要的结果"
          :disabled="goalSaving"
          @keydown="onGoalKeydown"
        ></textarea>
        <p v-if="goalError" class="issue-edit-error" data-testid="issue-goal-error" role="alert">
          {{ goalError }}
        </p>
        <div class="issue-edit-actions">
          <Button
            size="sm"
            variant="solid"
            data-testid="issue-goal-save"
            :loading="goalSaving"
            :disabled="goalSaving"
            :on-click="saveGoal"
          >保存</Button>
          <Button
            size="sm"
            variant="quiet"
            data-testid="issue-goal-cancel"
            :disabled="goalSaving"
            :on-click="cancelGoal"
          >取消</Button>
          <span class="issue-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
        </div>
      </template>
      <MarkdownView
        v-else
        class="issue-markdown-body issue-goal-content"
        data-testid="issue-goal"
        :source="props.issue.goal"
      />
    </section>

    <section class="issue-block issue-edit-section" data-testid="issue-frame-section">
      <div class="issue-block-head">
        <h3>Frame</h3>
        <Button
          v-if="!frameEditing"
          size="sm"
          variant="quiet"
          data-testid="issue-frame-edit"
          :on-click="startEditFrame"
        >编辑</Button>
      </div>
      <template v-if="frameEditing">
        <textarea
          ref="frameInputRef"
          v-model="frameDraft"
          class="textarea ui-control issue-edit-textarea"
          data-testid="issue-frame-input"
          aria-label="Frame"
          :disabled="frameSaving"
          @keydown="onFrameKeydown"
        ></textarea>
        <p v-if="frameError" class="issue-edit-error" data-testid="issue-frame-error" role="alert">
          {{ frameError }}
        </p>
        <div class="issue-edit-actions">
          <Button
            size="sm"
            variant="solid"
            data-testid="issue-frame-save"
            :loading="frameSaving"
            :disabled="frameSaving"
            :on-click="saveFrame"
          >保存</Button>
          <Button
            size="sm"
            variant="quiet"
            data-testid="issue-frame-cancel"
            :disabled="frameSaving"
            :on-click="cancelFrame"
          >取消</Button>
          <span class="issue-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
        </div>
      </template>
      <template v-else>
        <p v-if="!hasFrame" class="issue-empty issue-frame-empty" data-testid="issue-frame-empty">
          {{ emptyFrameCopy }}
        </p>
        <MarkdownView
          v-else
          class="issue-markdown-body issue-frame-content"
          data-testid="issue-frame"
          :source="props.issue.frame ?? ''"
        />
      </template>
    </section>

    <section class="issue-block issue-tasks-block" data-testid="issue-tasks">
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
          :id="taskAnchorId(task) || undefined"
          class="task-item"
          :class="{ 'task-highlight': isTaskHighlighted(task) }"
          data-testid="task-row"
          :data-task-id="task.id"
          :data-task-number="(task.number ?? 0) > 0 ? task.number : undefined"
          :data-anchor="taskAnchorId(task) || undefined"
          :data-highlighted="isTaskHighlighted(task) ? 'true' : undefined"
        >
          <button
            type="button"
            class="task-summary"
            data-testid="task-toggle"
            :aria-expanded="isTaskExpanded(task)"
            @click="toggleTask(task.id)"
          >
            <span v-if="(task.number ?? 0) > 0" class="task-number" data-testid="task-number">#{{ task.number }}</span>
            <span class="task-title" data-testid="task-title">{{ task.title }}</span>
            <span class="task-meta">
              <span class="task-owner" data-testid="task-owner">{{ taskOwner(task) }}</span>
              <span class="task-status" :class="issueTaskStatusTone(task.status)" data-testid="task-status">
                {{ issueTaskStatusLabel(task.status) }}
              </span>
              <span v-if="taskTime(task)" class="task-time" data-testid="task-time">{{ taskTime(task) }}</span>
              <Icon name="chevron-right" :size="13" class="task-chevron" :class="{ open: isTaskExpanded(task) }" />
            </span>
          </button>
          <div v-if="isTaskExpanded(task)" class="task-detail" data-testid="task-detail">
            <div class="task-brief-panel" data-testid="task-brief-panel">
              <h4 class="task-brief-heading">Brief</h4>
              <MarkdownView
                v-if="taskBriefSource(task)"
                class="task-brief-body issue-markdown-body"
                data-testid="task-brief"
                :source="taskBriefSource(task)"
              />
              <p v-else class="issue-empty task-brief-empty" data-testid="task-brief-empty">还没有 Brief</p>

              <div class="task-fields">
                <div class="task-field" data-testid="task-completion-criteria">
                  <span class="task-field-label">怎样算完成</span>
                  <p class="task-field-value">{{ taskCompletion(task) }}</p>
                </div>
                <div class="task-field" data-testid="task-dependencies">
                  <span class="task-field-label">依赖</span>
                  <p v-if="taskDependencies(task).length" class="task-field-value">
                    <template v-for="(dependency, index) in taskDependencies(task)" :key="dependency.id">
                      <span v-if="index" class="task-dependency-sep">、</span>
                      <span class="task-dependency" data-testid="task-dependency">{{ dependency.label }}</span>
                    </template>
                  </p>
                  <p v-else class="task-field-value" data-testid="task-dependencies-empty">无</p>
                </div>
                <div v-if="task.branch" class="task-field" data-testid="task-branch">
                  <span class="task-field-label">分支</span>
                  <p class="task-field-value mono">{{ task.branch }}</p>
                </div>
                <div v-if="task.mrUrl" class="task-field" data-testid="task-mr">
                  <span class="task-field-label">MR</span>
                  <p class="task-field-value">
                    <a
                      v-if="httpUrl(task.mrUrl)"
                      :href="httpUrl(task.mrUrl)"
                      target="_blank"
                      rel="noopener noreferrer"
                      class="task-link"
                    >{{ task.mrUrl }}</a>
                    <span v-else class="mono">{{ task.mrUrl }}</span>
                  </p>
                </div>
              </div>
            </div>
          </div>
        </article>
      </div>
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
.issue-pending-banner {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0 0 var(--space-3);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--amber);
  border-radius: 6px;
  background: color-mix(in srgb, var(--amber) 10%, transparent);
  color: var(--ink);
  text-decoration: none;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.issue-pending-banner:hover {
  background: color-mix(in srgb, var(--amber) 16%, transparent);
}
.issue-pending-banner-static {
  cursor: default;
}
.issue-pending-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--amber);
  flex: 0 0 auto;
}
.issue-pending-copy {
  flex: 1 1 auto;
  min-width: 0;
}
.issue-pending-go {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  color: var(--copper-ink);
  font-size: 12px;
  white-space: nowrap;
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
.issue-status-pill.active {
  color: var(--copper-ink);
}
.issue-status-pill.draft {
  color: var(--muted);
}
.issue-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3);
  margin-top: var(--space-3);
}
.issue-control {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  font-size: 12px;
  color: var(--muted);
}
.issue-control-select {
  min-width: 110px;
  height: 28px;
  padding: 0 var(--space-2);
  font-size: 12.5px;
}
.issue-patch-errors {
  margin-top: var(--space-2);
}
.issue-edit-section .issue-block-head {
  align-items: center;
}
.issue-markdown-body {
  overflow-wrap: anywhere;
}
.issue-edit-textarea {
  width: 100%;
  min-height: 140px;
  resize: vertical;
  font-family: var(--mono);
  font-size: 12.5px;
  line-height: 1.55;
  white-space: pre-wrap;
}
.issue-edit-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-top: var(--space-2-5);
}
.issue-edit-hint {
  color: var(--muted);
  font-size: 11.5px;
}
.issue-edit-error {
  margin: var(--space-2) 0 0;
  color: var(--red);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.issue-frame-empty {
  color: var(--muted);
  font-style: italic;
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
.task-item {
  scroll-margin-top: 24px;
  transition: background-color 0.2s var(--ease);
}
.task-highlight {
  background: color-mix(in srgb, var(--amber) 14%, transparent);
  box-shadow: inset 2px 0 0 var(--amber);
}
.task-summary {
  color: var(--ink);
  cursor: pointer;
}
.task-number {
  flex: 0 0 auto;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 12px;
}
.task-title {
  min-width: 0;
  overflow-wrap: anywhere;
}
.task-meta {
  flex: 0 0 auto;
  flex-wrap: wrap;
  justify-content: flex-end;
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
.task-status.active {
  color: var(--copper-ink);
}
.task-status.warn {
  color: var(--amber);
}
.task-status.bad {
  color: var(--red);
}
.task-status.muted {
  color: var(--muted);
}
.task-time {
  color: var(--muted);
  font-size: 11.5px;
  white-space: nowrap;
}
.task-chevron {
  transition: transform 0.16s var(--ease);
}
.task-chevron.open {
  transform: rotate(90deg);
}
.task-brief-panel {
  display: grid;
  gap: var(--space-2);
}
.task-brief-heading {
  margin: 0;
  font-size: 11px;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted);
}
.task-brief-body {
  font-size: 12.5px;
}
.task-fields {
  display: grid;
  gap: var(--space-1-5);
}
.task-field {
  display: grid;
  grid-template-columns: 84px minmax(0, 1fr);
  align-items: baseline;
  gap: var(--space-2);
}
.task-field-label {
  color: var(--muted);
  font-size: 11.5px;
}
.task-field-value {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
  font-weight: 500;
}
.task-dependency {
  font-family: var(--mono);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.task-link {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
  overflow-wrap: anywhere;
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
    flex-wrap: wrap;
  }
  .issue-head-row .issue-status-pill {
    margin-left: 0;
  }
  .issue-actions {
    margin-left: 0;
  }
  .task-field {
    grid-template-columns: 1fr;
    gap: 2px;
  }
}
</style>
