<script setup lang="ts">
import { computed, getCurrentInstance, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Router } from 'vue-router'
import { errorMessage } from '../../api/client'
import type {
  Agent,
  Issue,
  IssueChange,
  IssueOwnerOverrideInput,
  IssueOwnerOverrideResult,
  IssuePatch,
  IssueRelatedDoc,
  Task,
} from '../../api/types'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { scrollElementIntoView } from '../../lib/hashScroll'
import { formatDateTime } from '../../lib/format'
import {
  issueActionCanArchive,
  issueActionCanCancel,
  issueActionCanReopen,
  issueActionCanUnarchive,
  issueChangeActorView,
  issueChangeKey,
  issueChangeMessageTarget,
  issueIsArchived,
} from '../../lib/issueActions'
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
import {
  isIssueDocForbidden,
  issueRelatedDocDisplayTitle,
  issueRelatedDocHref,
  issueRelatedDocIsBroken,
} from '../../lib/issueRelatedDocs'
import { leaderPresence, leaderPresenceLabel } from '../../lib/leader'
import Avatar from '../ui/Avatar.vue'
import Button from '../ui/Button.vue'
import EmptyState from '../ui/EmptyState.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import Icon from '../ui/Icon.vue'
import IconButton from '../ui/IconButton.vue'
import MarkdownView from '../ui/MarkdownView.vue'
import Select, { type SelectOption } from '../ui/Select.vue'
import IssueEditDialog from './IssueEditDialog.vue'
import IssueOwnerDialog from './IssueOwnerDialog.vue'
import IssueRelatedDocPicker from './IssueRelatedDocPicker.vue'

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
    /** Project issues for the edit dialog's waiting-on selector. */
    issues?: Issue[]
    /** Playbook Track names for the Track selector. */
    tracks?: string[]
    /** T7b changes log + loading/error states. */
    changes?: IssueChange[]
    changesLoading?: boolean
    changesError?: string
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
    /** Re-runs the failed issue action (cancel/reopen/archive); load errors use `onRetry`. */
    onRetryAction?: () => void
    onUpdateIssue?: (patch: IssuePatch) => Promise<unknown>
    onOpenPendingRequest?: (url: string) => void
    onEditIssue?: (value: { title: string; waitingOnIssueId: string }) => Promise<void>
    onArchiveIssue?: (archived: boolean) => void | Promise<void>
    onOverrideOwner?: (input: IssueOwnerOverrideInput) => Promise<IssueOwnerOverrideResult | void>
    onRetryChanges?: () => void
    onOpenChangeMessage?: (url: string) => void
    /** #73 linked project-knowledge documents (always an array). */
    relatedDocs?: IssueRelatedDoc[]
    /** #73 related-doc writes: a 403 means the viewer is read-only. */
    onAddRelatedDoc?: (path: string) => Promise<unknown>
    onRemoveRelatedDoc?: (path: string) => Promise<unknown>
    onOpenRelatedDoc?: (path: string) => void
  }>(),
  {
    tasks: () => [],
    agents: () => [],
    issues: () => [],
    tracks: () => [],
    changes: () => [],
    changesLoading: false,
    changesError: '',
    hash: '',
    loading: false,
    error: '',
    actionBusy: false,
    actionError: '',
    canCancel: false,
    canReopen: false,
    showTitle: false,
    initialTaskId: '',
    relatedDocs: () => [],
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

/** Tooltip for the leader tag: keeps runtime/presence available without the old card. */
const leaderTagTitle = computed(() => {
  if (ownerHasAgent.value && ownerView.value.status === 'active') {
    const name = owner.value?.name ?? ownerView.value.ownerLabel
    const details = owner.value ? ` · ${owner.value.runtime} · ${ownerPresence(owner.value)}` : ''
    return `负责人：${name}${details} · 点击打开房间`
  }
  if (!ownerHasAgent.value) return `未指派 · ${ownerView.value.statusLabel}`
  return `${ownerView.value.ownerLabel} · ${ownerView.value.statusLabel}`
})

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
const priorityOptions = computed<SelectOption[]>(() =>
  priorityValid.value
    ? ISSUE_PRIORITY_OPTIONS.map((option) => ({ ...option }))
    : [{ value: '', label: '未设置', disabled: true }, ...ISSUE_PRIORITY_OPTIONS.map((option) => ({ ...option }))],
)
const trackOptions = computed(() => issueTrackSelectOptions(props.tracks, trackValue.value))

async function requestPatch(patch: IssuePatch): Promise<void> {
  if (!props.onUpdateIssue) throw new Error('issue 暂时无法保存，请稍后重试。')
  await props.onUpdateIssue(patch)
}

async function changePriority(next: string | number): Promise<void> {
  const value = String(next)
  const previous = priorityValue.value
  if (value === previous) return
  if (prioritySaving.value) return
  if (!ISSUE_PRIORITY_OPTIONS.some((option) => option.value === value)) {
    priorityError.value = '优先级不合法，只能是高、中、低。'
    return
  }
  priorityValue.value = value
  prioritySaving.value = true
  priorityError.value = ''
  try {
    await requestPatch({ priority: value })
  } catch (cause) {
    priorityValue.value = previous
    priorityError.value = errorMessage(cause)
  } finally {
    prioritySaving.value = false
  }
}

async function changeTrack(next: string | number): Promise<void> {
  const value = String(next)
  const previous = trackValue.value
  if (value === previous) return
  if (trackSaving.value) return
  if (value && !trackOptions.value.some((option) => option.value === value)) {
    trackError.value = 'Track 不在当前 Playbook 的 Track 列表里。'
    return
  }
  trackValue.value = value
  trackSaving.value = true
  trackError.value = ''
  try {
    await requestPatch({ track: value })
  } catch (cause) {
    trackValue.value = previous
    trackError.value = errorMessage(cause)
  } finally {
    trackSaving.value = false
  }
}

/** Clicking the tag chrome (not the select itself) opens the tag's Select menu. */
function openTagSelect(event: MouseEvent): void {
  const target = event.target as Element | null
  if (target?.closest('.ui-select')) return
  const trigger = (event.currentTarget as HTMLElement | null)?.querySelector<HTMLButtonElement>(
    'button.ui-select-trigger',
  )
  if (trigger && !trigger.disabled) trigger.click()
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

const goalDirty = computed(() => goalEditing.value && goalDraft.value !== goalBase.value)
const frameDirty = computed(() => frameEditing.value && frameDraft.value !== frameBase.value)
// Any unsaved draft in either editor blocks leaving via router / beforeunload.
const dirty = computed(() => goalDirty.value || frameDirty.value)
const { allowLeave } = useUnsavedChanges(dirty)

function startEditGoal(): void {
  if (goalSaving.value) return
  if (goalEditing.value) {
    void nextTick(() => goalInputRef.value?.focus?.())
    return
  }
  goalBase.value = props.issue.goal ?? ''
  goalDraft.value = goalBase.value
  goalError.value = ''
  goalEditing.value = true
  void nextTick(() => goalInputRef.value?.focus?.())
}

function isInteractiveTarget(target: EventTarget | null): boolean {
  const element = target as Element | null
  return Boolean(element?.closest?.('a, button, input, textarea, select, [contenteditable]'))
}

function onGoalViewClick(event: MouseEvent): void {
  if (isInteractiveTarget(event.target)) return
  startEditGoal()
}

/** Enter/Space on an embedded link/control belongs to that control, not the edit block. */
function onGoalViewKeydown(event: KeyboardEvent): void {
  if (event.target !== event.currentTarget) return
  if (event.key !== 'Enter' && event.key !== ' ' && event.key !== 'Spacebar') return
  event.preventDefault()
  startEditGoal()
}

function onGoalBlur(): void {
  if (goalSaving.value) return
  if (!goalDirty.value && !goalError.value) goalEditing.value = false
}

function cancelGoal(): void {
  if (goalSaving.value) return
  goalEditing.value = false
  goalDraft.value = goalBase.value
  goalError.value = ''
}

async function saveGoal(): Promise<void> {
  if (goalSaving.value || !goalEditing.value || !goalDirty.value) return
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
  if (frameEditing.value) {
    void nextTick(() => frameInputRef.value?.focus?.())
    return
  }
  frameBase.value = props.issue.frame ?? ''
  frameDraft.value = frameBase.value
  frameError.value = ''
  frameEditing.value = true
  void nextTick(() => frameInputRef.value?.focus?.())
}

function onFrameViewClick(event: MouseEvent): void {
  if (isInteractiveTarget(event.target)) return
  startEditFrame()
}

/** Enter/Space on an embedded link/control belongs to that control, not the edit block. */
function onFrameViewKeydown(event: KeyboardEvent): void {
  if (event.target !== event.currentTarget) return
  if (event.key !== 'Enter' && event.key !== ' ' && event.key !== 'Spacebar') return
  event.preventDefault()
  startEditFrame()
}

function onFrameBlur(): void {
  if (frameSaving.value) return
  if (!frameDirty.value && !frameError.value) frameEditing.value = false
}

function cancelFrame(): void {
  if (frameSaving.value) return
  frameEditing.value = false
  frameDraft.value = frameBase.value
  frameError.value = ''
}

async function saveFrame(): Promise<void> {
  if (frameSaving.value || !frameEditing.value || !frameDirty.value) return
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

/* --------------------------- more menu / dialogs ------------------------- */

const menuOpen = ref(false)
const menuWrapRef = ref<HTMLElement | null>(null)
const menuButtonRef = ref<HTMLButtonElement | null>(null)
const editOpen = ref(false)
const ownerOpen = ref(false)

const isArchived = computed(() => issueIsArchived(props.issue))
const canCancelAction = computed(() => issueActionCanCancel(props.issue))
const canReopenAction = computed(() => issueActionCanReopen(props.issue))
const canArchiveAction = computed(() => issueActionCanArchive(props.issue))
const canUnarchiveAction = computed(() => issueActionCanUnarchive(props.issue))

function toggleMenu(): void {
  menuOpen.value = !menuOpen.value
}

function closeMenu(): void {
  menuOpen.value = false
}

function onDocumentClick(event: MouseEvent): void {
  if (!menuOpen.value) return
  const wrap = menuWrapRef.value
  const target = event.target as Node | null
  if (wrap && target && wrap.contains(target)) return
  closeMenu()
}

function onWindowKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape' || !menuOpen.value) return
  event.preventDefault()
  closeMenu()
  menuButtonRef.value?.focus?.()
}

function handleMenuAction(action: 'edit' | 'cancel' | 'reopen' | 'owner' | 'archive' | 'unarchive'): void {
  if (props.actionBusy) return
  closeMenu()
  switch (action) {
    case 'edit':
      editOpen.value = true
      break
    case 'owner':
      ownerOpen.value = true
      break
    case 'cancel':
      void Promise.resolve(props.onCancel?.()).catch(() => {})
      break
    case 'reopen':
      void Promise.resolve(props.onReopen?.()).catch(() => {})
      break
    case 'archive':
      void Promise.resolve(props.onArchiveIssue?.(true)).catch(() => {})
      break
    case 'unarchive':
      void Promise.resolve(props.onArchiveIssue?.(false)).catch(() => {})
      break
  }
}

async function saveIssueMeta(value: { title: string; waitingOnIssueId: string }): Promise<void> {
  if (!props.onEditIssue) throw new Error('issue 暂时无法保存，请稍后重试。')
  await props.onEditIssue(value)
}

async function submitOwnerOverride(input: IssueOwnerOverrideInput): Promise<IssueOwnerOverrideResult | void> {
  if (!props.onOverrideOwner) throw new Error('issue 暂时无法改派，请稍后重试。')
  return props.onOverrideOwner(input)
}

function closeEditDialog(): void {
  editOpen.value = false
}

function closeOwnerDialog(): void {
  ownerOpen.value = false
}

/* ------------------------------- changes -------------------------------- */

function changeActor(change: IssueChange) {
  return issueChangeActorView(change)
}

/** Changes are shown newest first even if an upstream list arrives unsorted. */
const orderedChanges = computed(() =>
  [...props.changes].sort((left, right) => {
    const leftTime = Date.parse(left.createdAt || '') || 0
    const rightTime = Date.parse(right.createdAt || '') || 0
    if (rightTime !== leftTime) return rightTime - leftTime
    const leftId = Number(left.id)
    const rightId = Number(right.id)
    if (Number.isFinite(leftId) && Number.isFinite(rightId) && rightId !== leftId) {
      return rightId - leftId
    }
    return 0
  }),
)

function changeTarget(change: IssueChange): string {
  return issueChangeMessageTarget(change)
}

function openChangeMessage(target: string): void {
  if (!target) return
  if (props.onOpenChangeMessage) {
    props.onOpenChangeMessage(target)
    return
  }
  if (router?.push) void Promise.resolve(router.push(target)).catch(() => {})
}

/* --------------------------- related docs (#73) --------------------------- */

const relatedDocs = computed<IssueRelatedDoc[]>(() => props.relatedDocs ?? [])
const relatedDocPickerOpen = ref(false)
const relatedDocReadOnly = ref(false)
const removingRelatedDocPath = ref('')
const relatedDocError = ref('')

/** Writes are hidden when the host does not wire them or the Hub said 403. */
const relatedDocsWritable = computed(
  () => !relatedDocReadOnly.value && Boolean(props.onAddRelatedDoc || props.onRemoveRelatedDoc),
)
const relatedDocPaths = computed(() => relatedDocs.value.map((doc) => doc.path))

function relatedDocHref(doc: IssueRelatedDoc): string {
  return issueRelatedDocHref(props.projectId, doc.path)
}

function openRelatedDoc(doc: IssueRelatedDoc): void {
  if (issueRelatedDocIsBroken(doc)) return
  if (props.onOpenRelatedDoc) {
    props.onOpenRelatedDoc(doc.path)
    return
  }
  const href = relatedDocHref(doc)
  if (href && router?.push) void Promise.resolve(router.push(href)).catch(() => {})
}

function openRelatedDocPicker(): void {
  if (!relatedDocsWritable.value) return
  relatedDocError.value = ''
  relatedDocPickerOpen.value = true
}

function closeRelatedDocPicker(): void {
  relatedDocPickerOpen.value = false
}

async function pickRelatedDoc(path: string): Promise<void> {
  relatedDocError.value = ''
  try {
    await props.onAddRelatedDoc?.(path)
    relatedDocPickerOpen.value = false
  } catch (cause) {
    if (isIssueDocForbidden(cause)) {
      relatedDocReadOnly.value = true
      relatedDocPickerOpen.value = false
      return
    }
    throw cause
  }
}

async function removeRelatedDoc(doc: IssueRelatedDoc): Promise<void> {
  if (relatedDocReadOnly.value || removingRelatedDocPath.value) return
  relatedDocError.value = ''
  removingRelatedDocPath.value = doc.path
  try {
    await props.onRemoveRelatedDoc?.(doc.path)
  } catch (cause) {
    if (isIssueDocForbidden(cause)) {
      relatedDocReadOnly.value = true
    } else {
      relatedDocError.value = errorMessage(cause)
    }
  } finally {
    removingRelatedDocPath.value = ''
  }
}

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
  scrollElementIntoView(target, { block: 'center', behavior: 'auto' })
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
  document.addEventListener('click', onDocumentClick)
  window.addEventListener('keydown', onWindowKeydown)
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
  document.removeEventListener('click', onDocumentClick)
  window.removeEventListener('keydown', onWindowKeydown)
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
    <header class="issue-detail-head" data-testid="issue-meta-bar">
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

      <div class="issue-meta-row">
        <div class="issue-tag-list" data-testid="issue-tags">
          <span v-if="isArchived" class="issue-archived-badge" data-testid="issue-archived-badge">已归档</span>
          <button
            v-if="ownerHasAgent && ownerView.status === 'active'"
            type="button"
            class="issue-tag issue-tag--leader issue-tag-button"
            data-testid="issue-owner"
            :title="leaderTagTitle"
            @click.stop="openLeader(props.issue.ownerAgentId)"
          >
            <Avatar
              :name="owner?.name ?? ownerView.ownerLabel"
              :seed="props.issue.ownerAgentId"
              size="sm"
            />
            <span class="issue-tag-label">{{ owner?.name ?? ownerView.ownerLabel }}</span>
            <Icon name="chevron-right" :size="13" class="issue-tag-chevron" />
          </button>
          <span
            v-else
            class="issue-tag issue-tag--leader issue-tag-static"
            :class="{ 'issue-tag--leader-avatar': ownerHasAgent }"
            data-testid="issue-owner"
            :data-owner-status="ownerView.status"
            :title="leaderTagTitle"
          >
            <Avatar
              v-if="ownerHasAgent"
              :name="ownerView.ownerLabel"
              :seed="props.issue.ownerAgentId"
              size="sm"
            />
            <span class="issue-tag-label">{{ ownerHasAgent ? ownerView.ownerLabel : '未指派' }}</span>
            <span class="issue-tag-note">{{ ownerHasAgent ? ownerView.statusLabel : '未分配负责人' }}</span>
          </span>

          <span
            v-if="ownerView.inFlight"
            class="issue-inflight-chip"
            :class="{ protected: ownerView.protectedInFlight }"
            data-testid="issue-inflight"
          >{{ ownerView.inFlightLabel }}</span>

          <span class="issue-tag issue-tag--status" :class="issueStatusToneClass" data-testid="issue-status">
            {{ issueStatusText }}
          </span>

          <div
            class="issue-tag issue-tag--select issue-tag--priority"
            data-testid="issue-priority-tag"
            @click="openTagSelect"
          >
            <span class="issue-tag-key">优先级</span>
            <Select
              class="issue-tag-select"
              data-testid="issue-priority-select"
              aria-label="优先级"
              :model-value="priorityValue"
              :options="priorityOptions"
              placeholder="未设置"
              :disabled="prioritySaving"
              @update:model-value="changePriority"
            />
          </div>

          <div
            class="issue-tag issue-tag--select issue-tag--track"
            data-testid="issue-track-tag"
            @click="openTagSelect"
          >
            <span class="issue-tag-key">Track</span>
            <Select
              class="issue-tag-select"
              data-testid="issue-track-select"
              aria-label="Track"
              :model-value="trackValue"
              :options="trackOptions"
              placeholder="未设置"
              :disabled="trackSaving"
              @update:model-value="changeTrack"
            />
          </div>

          <span class="issue-task-count">{{ props.tasks.length }} 个任务</span>
        </div>
        <div class="issue-meta-actions">
        <div ref="menuWrapRef" class="issue-more" @click.stop>
          <button
            ref="menuButtonRef"
            type="button"
            class="issue-more-trigger"
            data-testid="issue-more-menu"
            aria-haspopup="menu"
            :aria-expanded="menuOpen"
            aria-label="更多操作"
            @click.stop="toggleMenu"
          >⋯</button>
          <div
            v-if="menuOpen"
            class="issue-more-dropdown"
            role="menu"
            data-testid="issue-more-dropdown"
            @click.stop
          >
            <button
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-edit"
              :disabled="props.actionBusy"
              @click="handleMenuAction('edit')"
            >编辑</button>
            <button
              v-if="canCancelAction"
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-cancel"
              :disabled="props.actionBusy"
              @click="handleMenuAction('cancel')"
            >取消</button>
            <button
              v-if="canReopenAction"
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-reopen"
              :disabled="props.actionBusy"
              @click="handleMenuAction('reopen')"
            >重新打开</button>
            <button
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-owner"
              :disabled="props.actionBusy"
              @click="handleMenuAction('owner')"
            >改派</button>
            <button
              v-if="canArchiveAction"
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-archive"
              :disabled="props.actionBusy"
              @click="handleMenuAction('archive')"
            >归档</button>
            <button
              v-if="canUnarchiveAction"
              type="button"
              role="menuitem"
              class="issue-more-item"
              data-testid="issue-menu-unarchive"
              :disabled="props.actionBusy"
              @click="handleMenuAction('unarchive')"
            >取消归档</button>
          </div>
        </div>
        </div>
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
        message="操作失败，请重试。"
        :hint="props.actionError"
        retry-label="重试操作"
        :retrying="props.actionBusy"
        :on-retry="props.onRetryAction"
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
    </section>

    <section class="issue-block issue-edit-section" data-testid="issue-goal-section">
      <div class="issue-block-head">
        <h3>背景和目标</h3>
      </div>
      <template v-if="goalEditing">
        <textarea
          ref="goalInputRef"
          v-model="goalDraft"
          class="textarea ui-control issue-edit-textarea"
          data-testid="issue-goal-input"
          aria-label="背景和目标"
          :disabled="goalSaving"
          @keydown="onGoalKeydown"
          @blur="onGoalBlur"
        ></textarea>
        <p v-if="goalError" class="issue-edit-error" data-testid="issue-goal-error" role="alert">
          {{ goalError }}
        </p>
        <div class="issue-edit-actions">
          <span class="issue-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
          <div v-if="goalDirty" class="issue-edit-icons" data-testid="issue-goal-actions">
            <IconButton
              data-testid="issue-goal-save"
              label="保存"
              title="保存"
              :on-click="saveGoal"
            >
              <Icon name="check" :size="15" />
            </IconButton>
            <IconButton
              data-testid="issue-goal-cancel"
              label="取消"
              title="取消"
              :on-click="cancelGoal"
            >
              <Icon name="close" :size="15" />
            </IconButton>
          </div>
        </div>
      </template>
      <div
        v-else
        class="issue-direct-edit"
        data-testid="issue-goal-view"
        tabindex="0"
        aria-label="编辑背景和目标"
        @click="onGoalViewClick"
        @keydown="onGoalViewKeydown"
      >
        <MarkdownView
          class="issue-markdown-body issue-goal-content"
          data-testid="issue-goal"
          :source="props.issue.goal"
        />
      </div>
    </section>

    <section class="issue-block issue-edit-section" data-testid="issue-frame-section">
      <div class="issue-block-head">
        <h3>Frame</h3>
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
          @blur="onFrameBlur"
        ></textarea>
        <p v-if="frameError" class="issue-edit-error" data-testid="issue-frame-error" role="alert">
          {{ frameError }}
        </p>
        <div class="issue-edit-actions">
          <span class="issue-edit-hint">⌘/Ctrl + Enter 保存 · Esc 取消</span>
          <div v-if="frameDirty" class="issue-edit-icons" data-testid="issue-frame-actions">
            <IconButton
              data-testid="issue-frame-save"
              label="保存"
              title="保存"
              :on-click="saveFrame"
            >
              <Icon name="check" :size="15" />
            </IconButton>
            <IconButton
              data-testid="issue-frame-cancel"
              label="取消"
              title="取消"
              :on-click="cancelFrame"
            >
              <Icon name="close" :size="15" />
            </IconButton>
          </div>
        </div>
      </template>
      <div
        v-else
        class="issue-direct-edit"
        data-testid="issue-frame-view"
        tabindex="0"
        aria-label="编辑 Frame"
        @click="onFrameViewClick"
        @keydown="onFrameViewKeydown"
      >
        <p v-if="!hasFrame" class="issue-empty issue-frame-empty" data-testid="issue-frame-empty">
          {{ emptyFrameCopy }}
        </p>
        <MarkdownView
          v-else
          class="issue-markdown-body issue-frame-content"
          data-testid="issue-frame"
          :source="props.issue.frame ?? ''"
        />
      </div>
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
        retry-label="刷新"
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

    <section class="issue-block issue-related-docs-block" data-testid="issue-related-docs">
      <div class="issue-block-head">
        <h3>关联文档</h3>
        <div class="issue-related-docs-head-actions">
          <span v-if="relatedDocs.length">{{ relatedDocs.length }} 篇</span>
          <Button
            v-if="relatedDocsWritable"
            size="sm"
            variant="quiet"
            data-testid="issue-related-doc-add"
            :on-click="openRelatedDocPicker"
          >＋ 添加关联文档</Button>
        </div>
      </div>

      <ErrorBanner
        v-if="relatedDocError"
        message="关联文档操作失败。"
        :hint="relatedDocError"
        test-id="issue-related-doc-error"
      />

      <ul
        v-if="relatedDocs.length"
        class="issue-related-doc-list"
        data-testid="issue-related-doc-list"
      >
        <li
          v-for="doc in relatedDocs"
          :key="doc.path"
          class="issue-related-doc-item"
          data-testid="issue-related-doc-row"
          :data-path="doc.path"
          :data-broken="issueRelatedDocIsBroken(doc) ? 'true' : 'false'"
        >
          <div class="issue-related-doc-main">
            <template v-if="issueRelatedDocIsBroken(doc)">
              <span class="issue-related-doc-missing" data-testid="issue-related-doc-missing">已失效</span>
              <span class="issue-related-doc-path">{{ doc.path }}</span>
            </template>
            <template v-else>
              <a
                class="issue-related-doc-link"
                data-testid="issue-related-doc-link"
                :href="relatedDocHref(doc) || undefined"
                @click.prevent.stop="openRelatedDoc(doc)"
              >{{ issueRelatedDocDisplayTitle(doc) }}</a>
              <span class="issue-related-doc-path">{{ doc.path }}</span>
            </template>
          </div>
          <div class="issue-related-doc-meta">
            <span v-if="doc.addedBy" data-testid="issue-related-doc-added-by">{{ doc.addedBy }}</span>
            <time
              v-if="doc.addedAt"
              :datetime="doc.addedAt"
              data-testid="issue-related-doc-added-at"
            >{{ formatDateTime(doc.addedAt) }}</time>
            <IconButton
              v-if="relatedDocsWritable"
              label="移除关联文档"
              data-testid="issue-related-doc-remove"
              :disabled="removingRelatedDocPath === doc.path"
              :on-click="() => removeRelatedDoc(doc)"
            >
              <Icon name="close" :size="14" />
            </IconButton>
          </div>
        </li>
      </ul>

      <EmptyState
        v-else
        title="还没有关联文档"
        description="把项目知识库里的文档关联到这里，方便从 issue 直达。"
        data-testid="issue-related-docs-empty"
      >
        <Button
          v-if="relatedDocsWritable"
          size="sm"
          variant="outline"
          data-testid="issue-related-doc-add-empty"
          :on-click="openRelatedDocPicker"
        >＋ 添加关联文档</Button>
      </EmptyState>

      <IssueRelatedDocPicker
        v-if="relatedDocPickerOpen"
        :project-id="props.projectId"
        :existing-paths="relatedDocPaths"
        :on-close="closeRelatedDocPicker"
        :on-pick="pickRelatedDoc"
      />
    </section>

    <section class="issue-block issue-changes-block" data-testid="issue-changes">
      <div class="issue-block-head">
        <h3>改动记录</h3>
        <span v-if="!props.changesLoading && !props.changesError">{{ props.changes.length }} 条</span>
      </div>

      <ErrorBanner
        v-if="props.changesError"
        message="改动记录加载失败，请重试。"
        :hint="props.changesError"
        retry-label="刷新"
        :retrying="props.changesLoading"
        :on-retry="props.onRetryChanges"
        test-id="issue-changes-error"
      />
      <div
        v-if="props.changesLoading && !props.changes.length"
        class="issue-tasks-skeleton"
        aria-hidden="true"
        data-testid="issue-changes-loading"
      >
        <div class="issue-skeleton-row"></div>
        <div class="issue-skeleton-row short"></div>
      </div>
      <EmptyState
        v-else-if="!props.changes.length && !props.changesError"
        title="还没有改动记录"
        description="对 issue 的编辑、改派、取消、重新打开和归档都会记录在这里。"
        data-testid="issue-changes-empty"
      />
      <div v-if="props.changes.length" class="issue-change-card" data-testid="issue-change-card">
        <ol class="issue-change-list" data-testid="issue-change-list">
          <li
            v-for="change in orderedChanges"
            :key="issueChangeKey(change)"
            class="issue-change-item"
            data-testid="issue-change-row"
            :data-change-id="String(change.id)"
            :data-action="change.action"
          >
            <div class="issue-change-main">
              <div class="issue-change-meta">
                <span class="issue-change-actor" data-testid="issue-change-actor">{{ changeActor(change).label }}</span>
                <span
                  v-if="changeActor(change).roleTag"
                  class="issue-change-role"
                  data-testid="issue-change-role"
                >{{ changeActor(change).roleTag }}</span>
                <time class="issue-change-time" data-testid="issue-change-time" :datetime="change.createdAt || undefined">
                  {{ formatDateTime(change.createdAt) || '—' }}
                </time>
              </div>
              <p class="issue-change-summary" data-testid="issue-change-summary">{{ change.summary }}</p>
            </div>
            <a
              v-if="changeTarget(change)"
              class="issue-change-message"
              :href="changeTarget(change)"
              data-testid="issue-change-message-link"
              @click.prevent.stop="openChangeMessage(changeTarget(change))"
            >查看消息</a>
          </li>
        </ol>
      </div>
    </section>

    <IssueEditDialog
      v-if="editOpen"
      :issue="props.issue"
      :issues="props.issues"
      :on-close="closeEditDialog"
      :on-save="saveIssueMeta"
    />
    <IssueOwnerDialog
      v-if="ownerOpen"
      :issue="props.issue"
      :agents="props.agents"
      :on-close="closeOwnerDialog"
      :on-submit="submitOwnerOverride"
    />
  </article>
</template>

<style scoped>
.issue-detail {
  min-width: 0;
}
.issue-detail-head {
  padding-bottom: var(--space-4);
  margin-bottom: var(--space-4);
  /* The first .issue-block below draws the shared top divider; avoid a double line. */
  border-bottom: 0;
}
/* 138: the issue title lives in the project page header (one title per page).
   This block is only the issue's meta bar: status/owner/track tags + actions. */
.issue-meta-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-2);
  min-width: 0;
}
.issue-meta-actions {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
}
.issue-pending-banner {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0 0 var(--space-3);
  padding: var(--space-2-5) var(--space-3);
  border: 1px solid var(--amber);
  border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--amber) 10%, transparent);
  color: var(--ink);
  text-decoration: none;
  font-weight: var(--font-weight-medium);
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
  border-radius: var(--radius-circle);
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
  gap: var(--space-0-5);
  color: var(--copper-ink);
  font-size: var(--font-size-md);
  white-space: nowrap;
}
.issue-tag-list {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  margin-top: 0;
}
.issue-tag {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  min-height: 28px;
  max-width: 100%;
  padding: var(--space-0-5) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: var(--radius-pill);
  background: var(--sheet);
  color: var(--ink-2);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
  white-space: nowrap;
}
.issue-tag-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.issue-tag-note {
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
}
.issue-tag-button {
  cursor: pointer;
  color: var(--ink);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
  transition:
    border-color 0.15s var(--ease),
    background 0.15s var(--ease);
}
.issue-tag-button:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
}
.issue-tag-button:focus-visible {
  outline: none;
  border-color: var(--copper);
  box-shadow: 0 0 0 3px rgba(160, 78, 44, 0.16);
}
.issue-tag--leader {
  gap: var(--space-1-5);
}
.issue-tag--leader-avatar {
  padding-left: var(--space-1-25);
}
.issue-tag-static {
  cursor: default;
}
.issue-tag-chevron {
  flex: 0 0 auto;
  color: var(--copper);
}
.issue-tag--status {
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
  letter-spacing: 0.02em;
}
.issue-tag--status.active {
  color: var(--copper-ink);
}
.issue-tag--status.done {
  color: var(--green);
}
.issue-tag--status.warn {
  color: var(--amber);
}
.issue-tag--status.bad {
  color: var(--red);
}
.issue-tag--status.draft {
  color: var(--muted);
}
.issue-tag--select {
  gap: var(--space-1);
  padding: var(--space-0-5) var(--space-2-5);
  cursor: pointer;
}
.issue-tag--select:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
}
.issue-tag-key {
  color: var(--muted);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
}
.issue-tag--select :deep(.ui-select) {
  min-width: 0;
  max-width: 220px;
}
.issue-tag--select :deep(.ui-select-trigger) {
  height: 22px;
  padding: 0 var(--space-0-5);
  border: 0;
  border-radius: 0;
  background: transparent;
  box-shadow: none;
  gap: var(--space-0-5);
  font-size: var(--font-size-11-5);
  color: inherit;
}
.issue-tag--select :deep(.ui-select-trigger:hover),
.issue-tag--select :deep(.ui-select--open .ui-select-trigger) {
  border-color: transparent;
  background: transparent;
  box-shadow: none;
}
.issue-tag--select :deep(.ui-select-trigger:focus-visible) {
  border-color: transparent;
  box-shadow: none;
  color: var(--copper-ink);
}
.issue-tag--select :deep(.ui-select-chevron) {
  width: 10px;
  height: 10px;
}
.issue-tag-list .issue-inflight-chip {
  display: inline-flex;
  align-items: center;
  min-height: 28px;
  padding: var(--space-0-5) var(--space-2-5);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
}
.issue-task-count {
  margin-left: auto;
  font-family: var(--mono);
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-snug);
  color: var(--muted);
}
.issue-action-error {
  margin-top: var(--space-3);
}
.issue-patch-errors {
  margin-top: var(--space-2);
}
.issue-edit-section .issue-block-head {
  align-items: center;
}
.issue-direct-edit {
  cursor: text;
  border-radius: var(--radius-md);
  outline: none;
  transition: background-color 0.15s var(--ease);
}
.issue-direct-edit:hover {
  background: color-mix(in srgb, var(--sheet-2) 60%, transparent);
}
.issue-direct-edit:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.issue-markdown-body {
  overflow-wrap: anywhere;
}
.issue-edit-textarea {
  width: 100%;
  min-height: 140px;
  resize: vertical;
  font-family: var(--mono);
  font-size: var(--font-size-12-5);
  line-height: var(--line-height-1-55);
  white-space: pre-wrap;
}
.issue-edit-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-top: var(--space-2-5);
}
.issue-edit-icons {
  display: inline-flex;
  align-items: center;
  gap: var(--space-0-5);
  margin-left: auto;
}
.issue-edit-hint {
  color: var(--muted);
  font-size: var(--font-size-11-5);
}
.issue-edit-error {
  margin: var(--space-2) 0 0;
  color: var(--red);
  font-size: var(--font-size-md);
  overflow-wrap: anywhere;
}
.issue-frame-empty {
  color: var(--muted);
}
.issue-tasks-skeleton {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2) 0;
}
.issue-skeleton-row {
  height: 28px;
  border-radius: var(--radius-sm);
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
/* 184: highlight uses a rounded tinted fill, no inset left bar. */
.task-highlight {
  border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--amber) 14%, transparent);
}
.task-summary {
  color: var(--ink);
  cursor: pointer;
}
.task-number {
  flex: 0 0 auto;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-md);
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
  font-size: var(--font-size-11-5);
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
  font-size: var(--font-size-sm);
  letter-spacing: 0.08em;
  text-transform: uppercase;
  color: var(--muted);
}
.task-brief-body {
  font-size: var(--font-size-12-5);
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
  font-size: var(--font-size-11-5);
}
.task-field-value {
  margin: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  min-width: 0;
  font-weight: var(--font-weight-medium);
}
.task-dependency {
  font-family: var(--mono);
  font-size: var(--font-size-md);
  overflow-wrap: anywhere;
}
.task-link {
  color: var(--copper-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
  overflow-wrap: anywhere;
}
/* T7b more menu (the title row is gone: the title is in the page header) */
.issue-archived-badge {
  flex: 0 0 auto;
  padding: var(--space-0-5) var(--space-2);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-pill);
  background: var(--sheet-2);
  color: var(--muted);
  font-size: var(--font-size-sm);
  white-space: nowrap;
}
.issue-more {
  position: relative;
  flex: 0 0 auto;
}
.issue-more-trigger {
  width: 30px;
  height: 30px;
  border: 1px solid transparent;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--muted);
  font-size: var(--font-size-18);
  line-height: var(--line-height-1);
  cursor: pointer;
}
.issue-more-trigger:hover,
.issue-more-trigger[aria-expanded='true'] {
  border-color: var(--hair);
  background: var(--sheet-2);
  color: var(--ink);
}
.issue-more-dropdown {
  position: absolute;
  top: calc(100% + 4px);
  right: 0;
  z-index: 40;
  min-width: 148px;
  padding: var(--space-1);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: 0 16px 40px -20px rgba(0, 0, 0, 0.45);
  display: grid;
  gap: var(--space-0-5);
}
.issue-more-item {
  width: 100%;
  padding: var(--space-1-5) var(--space-2);
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--ink);
  font-size: var(--font-size-12-5);
  text-align: left;
  cursor: pointer;
}
.issue-more-item:hover:not(:disabled) {
  background: var(--sheet-2);
}
.issue-more-item:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
/* T7b changes log */
/* #73 related docs */
.issue-related-docs-block {
  margin-top: var(--space-4);
}
.issue-related-docs-head-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
}
.issue-related-doc-list {
  list-style: none;
  margin: 0;
  padding: var(--space-1) var(--space-3);
  display: grid;
  gap: 0;
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.issue-related-doc-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  min-width: 0;
  padding: var(--space-2) 0;
  border-top: 1px solid color-mix(in srgb, var(--hair) 70%, transparent);
}
.issue-related-doc-item:first-child {
  border-top: 0;
}
.issue-related-doc-main {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: var(--space-0-25) var(--space-2);
  min-width: 0;
  flex: 1 1 auto;
}
.issue-related-doc-link {
  font-size: var(--font-size-13-5);
  font-weight: var(--font-weight-medium);
  color: var(--copper-ink);
  overflow-wrap: anywhere;
}
.issue-related-doc-link:hover {
  color: var(--copper);
  text-decoration: underline;
}
.issue-related-doc-link:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
  border-radius: var(--radius-xs);
}
.issue-related-doc-path {
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-sm);
  overflow-wrap: anywhere;
}
.issue-related-doc-missing {
  display: inline-flex;
  align-items: center;
  padding: var(--space-0-25) var(--space-2);
  border-radius: var(--radius-4);
  background: color-mix(in srgb, var(--amber) 14%, transparent);
  color: var(--ink);
  font-size: var(--font-size-11-5);
  font-weight: var(--font-weight-medium);
}
.issue-related-doc-meta {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  flex: 0 0 auto;
  color: var(--muted);
  font-size: var(--font-size-sm);
}
.issue-changes-block {
  margin-top: var(--space-4);
}
.issue-change-card {
  max-height: 264px;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: var(--space-1) var(--space-3);
  border: 1px solid var(--hair);
  border-radius: var(--radius-lg);
  background: var(--sheet);
}
.issue-change-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 0;
}
.issue-change-item {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-1-5) 0;
  border-top: 1px solid color-mix(in srgb, var(--hair) 70%, transparent);
}
.issue-change-item:first-child {
  border-top: 0;
}
.issue-change-main {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: var(--space-0-25) var(--space-2);
  min-width: 0;
  flex: 1 1 auto;
}
.issue-change-meta {
  display: inline-flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: var(--space-1-5);
  margin: 0;
}
.issue-change-actor {
  font-size: var(--font-size-sm);
  font-weight: var(--font-weight-medium);
  color: var(--ink-2);
}
.issue-change-role {
  font-size: var(--font-size-9-5);
  color: var(--muted);
  border: 1px solid var(--hair);
  border-radius: var(--radius-pill);
  padding: 0 var(--space-1);
  line-height: var(--line-height-base);
}
.issue-change-time {
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  color: var(--muted);
}
.issue-change-summary {
  margin: 0;
  font-size: var(--font-size-11-5);
  line-height: var(--line-height-base);
  color: var(--muted);
  overflow-wrap: anywhere;
}
.issue-change-message {
  flex: 0 0 auto;
  align-self: baseline;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  text-decoration: underline;
  text-underline-offset: 2px;
  white-space: nowrap;
}
.issue-change-message:hover {
  color: var(--copper-ink);
}
@media (max-width: 720px) {
  .issue-detail-head {
    padding-bottom: var(--space-3-5);
    margin-bottom: var(--space-3-5);
  }
  .issue-tag-list {
    gap: var(--space-1-5);
  }
  .task-field {
    grid-template-columns: 1fr;
    gap: var(--space-0-5);
  }
  /* Task row: keep number + title left-aligned and push the meta right instead
     of spreading three blocks across the full width (space-between). */
  .task-summary {
    justify-content: flex-start;
  }
  .task-title {
    flex: 1 1 auto;
    text-align: left;
  }
  .task-meta {
    margin-left: auto;
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .issue-change-role,
  .issue-change-time,
  .issue-change-message {
    font-size: 11px;
  }
}
/* issue #136 (<=720): action buttons match the phone control height; inline tag
   chips stay chip-sized and are documented exceptions. */
@media (max-width: 720px) {
  .issue-more-trigger { width: var(--control-height); height: var(--control-height); }
  .issue-tag-select { height: 22px; }
  .issue-tag-button { height: 30px; }
}
</style>
