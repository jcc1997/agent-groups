<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { MessageContentObject, RequestState } from '../../api/types'
import { getIssue, getProject, type IssueDetail, type ProjectDetail } from '../../api/projects'
import { newClientRequestId } from '../../api/client'
import { parseLinkTarget, formatIssueRef, docTitleFromPath } from '../../lib/linkCards'
import { formatMeetingTime } from '../../lib/format'
import { useProjectsStore } from '../../stores/projects'
import { useRoomsStore } from '../../stores/rooms'
import router from '../../router'
import MarkdownView from '../ui/MarkdownView.vue'

/**
 * Request card (Handback / Final Rollup / Proposal) for T5 request content
 * parts. The visible status always comes from the server `requests` projection:
 * pending (copper rail + waiting actor), approved/rejected one-line summary with
 * expandable body, or withdrawn「不用批了」. Clicking 通过/不通过 uses the same
 * Boss decision API as an agent-authored decision message.
 */
const props = withDefaults(defineProps<{
  /** Raw `{type:'request', kind, url?, body}` content part. */
  part?: MessageContentObject
  /** Aliases accepted for direct component use. */
  requestPart?: MessageContentObject
  request?: MessageContentObject
  kind?: string
  url?: string
  body?: string
  /** Server-derived state for this request part. */
  state?: RequestState
  /** Alias accepted for direct component use. */
  requestState?: RequestState
  /** Id of the message containing the request part. */
  requestMessageId?: string
  /** Aliases accepted for direct component use. */
  messageId?: string
  requestId?: string
  roomId?: string
  /** Boss page can decide; read-only callers pass false. */
  canDecide?: boolean
  readonly?: boolean
  desc?: never
}>(), { canDecide: true })

defineOptions({ inheritAttrs: false })

const rooms = useRoomsStore()
const projects = useProjectsStore()

const partRecord = computed<MessageContentObject>(() =>
  props.requestPart ??
  props.request ??
  props.part ??
  ({
    type: 'request',
    kind: props.kind ?? '',
    url: props.url ?? '',
    body: props.body ?? '',
  } as MessageContentObject),
)
const rawKind = computed(
  () => String((partRecord.value as Record<string, unknown>).kind ?? props.kind ?? '').trim(),
)
const kind = computed(() => rawKind.value.toLowerCase())
const kindLabel = computed(() => {
  if (kind.value === 'handback') return 'HANDBACK'
  if (kind.value === 'final_rollup') return 'FINAL ROLLUP'
  if (kind.value === 'proposal') return 'PROPOSAL'
  return (rawKind.value || '请求').toUpperCase().replace(/_/g, ' ')
})
const body = computed(() => String((partRecord.value as Record<string, unknown>).body ?? props.body ?? ''))
const url = computed(() => String((partRecord.value as Record<string, unknown>).url ?? props.url ?? '').trim())
const requestId = computed(() => props.requestMessageId ?? props.messageId ?? props.requestId ?? '')

const localState = ref<RequestState | undefined>(props.requestState ?? props.state)
watch(
  () => props.requestState ?? props.state,
  (next) => {
    localState.value = next
  },
  { deep: true },
)
const activeState = computed<RequestState>(() => localState.value ?? { status: 'pending' })
const status = computed(() => {
  const value = String(activeState.value.status ?? 'pending').toLowerCase()
  return ['pending', 'approved', 'rejected', 'withdrawn', 'superseded'].includes(value) ? value : 'pending'
})
const isPending = computed(() => status.value === 'pending')
const isDecided = computed(() => status.value === 'approved' || status.value === 'rejected')

const canAct = computed(() => props.canDecide !== false && props.readonly !== true && Boolean(requestId.value))

/* ----------------------------- title / link ----------------------------- */

const titleTarget = computed(() => {
  if (!url.value) return null
  return parseLinkTarget(url.value)
})
const localProject = ref<ProjectDetail | null>(null)
const localIssue = ref<IssueDetail | null>(null)
let titleLoadToken = 0

async function loadTitle(): Promise<void> {
  const target = titleTarget.value
  if (!target) return
  const token = ++titleLoadToken
  localProject.value = null
  localIssue.value = null
  if (target.kind !== 'issue' && target.kind !== 'task') return
  try {
    const project = projects.details[target.projectId] ?? (await getProject(target.projectId))
    if (token !== titleLoadToken) return
    localProject.value = project
    if (target.kind === 'task' && !project.issues.some((issue) => issue.id === target.issueId)) {
      localIssue.value = await getIssue(target.issueId)
    } else if (target.kind === 'task' && !projects.issueDetails[target.issueId]) {
      localIssue.value = await getIssue(target.issueId)
    }
  } catch {
    // Title resolution is best-effort; the card still renders a stable ref.
  }
}
watch(() => url.value, () => void loadTitle(), { immediate: true })

function textOf(record: unknown, key = 'title'): string {
  if (!record || typeof record !== 'object') return ''
  const value = (record as Record<string, unknown>)[key]
  return typeof value === 'string' ? value.trim() : ''
}

const titleInfo = computed<{ text: string; href: string; title: string }>(() => {
  const target = titleTarget.value
  const firstBodyLine = body.value.split(/\r?\n/).map((line) => line.trim()).find(Boolean) ?? ''
  if (target) {
    if (target.kind === 'issue' || target.kind === 'task') {
      const project =
        projects.details[target.projectId]?.project ??
        localProject.value?.project
      const detailIssues =
        projects.details[target.projectId]?.issues ??
        localProject.value?.issues ??
        []
      const issue =
        projects.issueDetails[target.issueId]?.issue ??
        localIssue.value?.issue ??
        detailIssues.find((item) => item.id === target.issueId)
      const tasks =
        projects.issueDetails[target.issueId]?.tasks ??
        localIssue.value?.tasks ??
        []
      const task = target.kind === 'task' ? tasks.find((item) => item.id === target.taskId) : undefined
      const ref = formatIssueRef(
        target.kind === 'task' ? target.taskId || target.issueId : target.issueId,
      )
      const title = textOf(task) || textOf(issue)
      const projectTitle = textOf(project)
      const text = title ? `${ref} ${title}` : projectTitle ? `${ref} ${projectTitle}` : ref
      return { text, href: target.path, title: text }
    }
    if (target.kind === 'doc') {
      const text = docTitleFromPath(target.docPath) || url.value
      return { text, href: target.route, title: text }
    }
    if (target.kind === 'external') {
      const text = url.value || target.label || firstBodyLine || kindLabel.value
      return { text, href: target.href, title: text }
    }
    const text = url.value || firstBodyLine || kindLabel.value
    return { text, href: '', title: text }
  }
  const text = firstBodyLine || body.value.trim() || kindLabel.value
  return { text, href: '', title: text }
})

const titleHref = computed(() => {
  const target = titleTarget.value
  if (!target) return ''
  if (target.kind === 'issue' || target.kind === 'task') return target.path
  if (target.kind === 'doc') return target.route
  if (target.kind === 'external') return target.href
  return ''
})

/** Only truly external targets open in a new window/tab; in-app routes stay in the PWA window. */
const titleExternal = computed(() => titleTarget.value?.kind === 'external')

function onTitleClick(event: MouseEvent): void {
  if (titleExternal.value) return
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
  event.preventDefault()
  event.stopPropagation()
  const href = titleHref.value
  if (href) void router.push(href)
}

/* --------------------------- waiting/decided ---------------------------- */

function actorName(actor: RequestState['decidedBy'], fallback = ''): string {
  if (!actor) return fallback
  if (actor.isBoss) return 'Boss'
  const name = (actor.name || '').trim()
  if (name) return name
  const id = (actor.id || '').trim()
  return id || fallback
}

const waitingText = computed(() => {
  const actor = activeState.value.pendingWith
  if (!actor) return '等人批'
  const name = (actor.name || actor.id || '').trim()
  if (!name) return '等人批'
  if (name.toLowerCase() === 'cos') return '等 CoS 批'
  return `等${name}批`
})

const decidedByName = computed(() => actorName(activeState.value.decidedBy, '有人'))
function withActor(name: string, rest: string): string {
  return /[A-Za-z0-9]$/.test(name) ? `${name} ${rest}` : `${name}${rest}`
}
const decidedSummary = computed(() => {
  if (status.value === 'approved') return withActor(decidedByName.value, '通过了')
  if (status.value === 'rejected') return withActor(decidedByName.value, '没通过')
  return ''
})
const decidedAtText = computed(() => {
  const ts = activeState.value.decidedAt
  return ts ? formatMeetingTime(ts) : ''
})
const resultLabel = computed(() => {
  const result = activeState.value.result
  if (!result) return ''
  return (result.label || result.refId || result.url || '').trim()
})
const resultUrl = computed(() => {
  const result = activeState.value.result
  if (!result) return ''
  return (result.url || '').trim()
})
const resultTarget = computed(() => (resultUrl.value ? parseLinkTarget(resultUrl.value) : null))
const resultInternalHref = computed(() => {
  const target = resultTarget.value
  if (!target) return ''
  if (target.kind === 'issue' || target.kind === 'task') return target.path
  if (target.kind === 'doc') return target.route
  return ''
})
const resultHref = computed(() => resultInternalHref.value || resultUrl.value)
const resultExternal = computed(() => Boolean(resultUrl.value) && !resultInternalHref.value)

function onResultClick(event: MouseEvent): void {
  event.stopPropagation()
  if (!resultInternalHref.value) return
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
  event.preventDefault()
  void router.push(resultInternalHref.value)
}
const reasonText = computed(() => (activeState.value.reason ?? '').trim())

/* ------------------------------ body fold ------------------------------- */

const lines = computed(() => (body.value ? body.value.split(/\r?\n/) : []))
const collapsible = computed(() => lines.value.length > 8)
const pendingExpanded = ref(false)
const detailExpanded = ref(false)
const pendingBody = computed(() => {
  if (!collapsible.value || pendingExpanded.value) return body.value
  return lines.value.slice(0, 8).join('\n')
})

/* --------------------------- decisions/actions -------------------------- */

const approving = ref(false)
const submittingReject = ref(false)
const rejectMode = ref(false)
const reasonInput = ref('')
const actionError = ref('')
const conflictNotice = ref('')
const lastAction = ref<{ approve: boolean; reason: string } | null>(null)
const attemptClientRequestId = ref('')

const busy = computed(() => approving.value || submittingReject.value)

function beginAction(approve: boolean, reason = ''): void {
  actionError.value = ''
  conflictNotice.value = ''
  lastAction.value = { approve, reason }
  if (!attemptClientRequestId.value) attemptClientRequestId.value = newClientRequestId()
}

function resetAttempt(): void {
  attemptClientRequestId.value = ''
  lastAction.value = null
}

async function submitDecision(approve: boolean): Promise<void> {
  if (busy.value) return
  const trimmed = reasonInput.value.trim()
  if (!approve && !trimmed) return
  const rid = requestId.value
  const roomId = props.roomId ?? ''
  beginAction(approve, approve ? '' : trimmed)
  if (!rid || !roomId) {
    actionError.value = '缺少请求位置，无法提交。'
    return
  }
  if (approve) approving.value = true
  else submittingReject.value = true
  try {
    const outcome = await rooms.decideRequest(roomId, {
      request: rid,
      approve,
      ...(approve ? {} : { reason: trimmed }),
      clientRequestId: attemptClientRequestId.value,
    })
    if (outcome.actual) {
      const actual = outcome.actual
      const approved = String(actual.status).toLowerCase() === 'approved'
      const who = actorName(actual.decidedBy, '别人')
      localState.value = actual
      conflictNotice.value = approved ? withActor(who, '已经通过了') : withActor(who, '没通过')
      rejectMode.value = false
      actionError.value = ''
      resetAttempt()
      return
    }
    if (outcome.error) {
      actionError.value = outcome.error
      return
    }
    const resolved: RequestState = outcome.state ?? {
      status: approve ? 'approved' : 'rejected',
      decidedBy: { id: 'boss', name: 'Boss', role: 'boss', isBoss: true },
      decidedAt: new Date().toISOString(),
      ...(outcome.message?.id ? { decisionMessageId: outcome.message.id } : {}),
      ...(approve ? {} : { reason: trimmed }),
    }
    localState.value = resolved
    rejectMode.value = false
    actionError.value = ''
    conflictNotice.value = ''
    resetAttempt()
  } catch (cause) {
    actionError.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    approving.value = false
    submittingReject.value = false
  }
}

function approve(): void {
  if (!isPending.value || busy.value) return
  void submitDecision(true)
}

function startReject(): void {
  if (!isPending.value || busy.value) return
  rejectMode.value = true
  actionError.value = ''
  resetAttempt()
  if (rejectMode.value) reasonInput.value = reasonInput.value ?? ''
  void Promise.resolve().then(() => {
    const node = typeof document !== 'undefined'
      ? document.querySelector<HTMLTextAreaElement>('[data-testid="request-reject-reason"]')
      : null
    node?.focus?.()
  })
}

function cancelReject(): void {
  rejectMode.value = false
  actionError.value = ''
  resetAttempt()
}

function submitReject(): void {
  if (!rejectMode.value || busy.value || !reasonInput.value.trim()) return
  void submitDecision(false)
}

function retryLast(): void {
  const last = lastAction.value
  if (!last || busy.value) return
  if (last.approve) void submitDecision(true)
  else void submitDecision(false)
}

function toggleBody(): void {
  pendingExpanded.value = !pendingExpanded.value
}

function onCardClick(): void {
  if (isDecided.value || status.value === 'withdrawn' || status.value === 'superseded') {
    detailExpanded.value = !detailExpanded.value
  }
}
</script>

<template>
  <div
    class="request-card"
    :class="[
      `request-card--${status}`,
      {
        'is-pending': isPending,
        'is-approved': status === 'approved',
        'is-rejected': status === 'rejected',
        'is-withdrawn': status === 'withdrawn',
        'is-superseded': status === 'superseded',
        'is-expanded': detailExpanded,
        'is-rejecting': rejectMode,
      },
    ]"
    data-testid="request-card"
    data-part="request"
    :data-request-kind="rawKind"
    :data-request-status="status"
    :data-request-message-id="requestId"
    :data-approve="status === 'approved' ? 'true' : status === 'rejected' ? 'false' : undefined"
    @click="onCardClick"
  >
    <!-- pending: full card with copper rail, waiting actor, folded body and actions -->
    <template v-if="isPending">
      <div class="request-head">
        <span class="request-kind" data-testid="request-kind">{{ kindLabel }}</span>
        <span class="request-waiting" data-testid="request-waiting">{{ waitingText }}</span>
      </div>
      <div class="request-title-row" @click.stop>
        <a
          v-if="titleHref"
          class="request-title request-title--link"
          data-testid="request-title"
          :href="titleHref"
          :title="titleInfo.title"
          :target="titleExternal ? '_blank' : undefined"
          :rel="titleExternal ? 'noopener noreferrer' : undefined"
          @click="onTitleClick"
        >{{ titleInfo.text }}</a>
        <span v-else class="request-title" data-testid="request-title">{{ titleInfo.text }}</span>
        <span class="request-chevron" aria-hidden="true">›</span>
      </div>
      <div class="request-divider" aria-hidden="true"></div>
      <div class="request-body-wrap" :class="{ 'is-collapsed': collapsible && !pendingExpanded }" data-testid="request-body">
        <MarkdownView
          class="request-body markdown-body"
          :source="pendingBody"
          data-testid="request-body-markdown"
        />
        <button
          v-if="collapsible"
          type="button"
          class="request-toggle request-body-toggle"
          data-testid="request-body-toggle"
          @click.stop="toggleBody"
        >{{ pendingExpanded ? '收起' : '展开全文' }}</button>
      </div>

      <p
        v-if="conflictNotice"
        class="request-notice"
        data-testid="request-notice"
        role="status"
      >{{ conflictNotice }}</p>

      <template v-if="!rejectMode">
        <div v-if="canAct" class="request-actions">
          <button
            type="button"
            class="btn btn-sm request-reject"
            data-testid="request-reject"
            :disabled="busy"
            @click.stop="startReject"
          >不通过</button>
          <button
            type="button"
            class="btn btn-sm request-approve"
            data-testid="request-approve"
            :disabled="busy"
            @click.stop="approve"
          >{{ approving ? '正在通过…' : '通过' }}</button>
        </div>
        <div v-if="actionError" class="request-error" data-testid="request-error" role="alert">
          <span>{{ actionError }}</span>
          <button
            type="button"
            class="request-retry"
            data-testid="request-retry"
            :disabled="busy"
            @click.stop="retryLast"
          >重试</button>
        </div>
      </template>
      <template v-else>
        <div class="request-reject-form" @click.stop>
          <textarea
            v-model="reasonInput"
            class="request-reject-input"
            data-testid="request-reject-reason"
            placeholder="哪里不行、要改成什么样…"
            aria-label="不通过原因"
            :disabled="submittingReject"
          ></textarea>
          <div class="request-reject-actions">
            <button
              type="button"
              class="btn btn-sm request-reject-cancel"
              data-testid="request-reject-cancel"
              :disabled="submittingReject"
              @click.stop="cancelReject"
            >取消</button>
            <button
              type="button"
              class="btn btn-sm request-reject-submit"
              data-testid="request-reject-submit"
              :disabled="submittingReject || !reasonInput.trim()"
              @click.stop="submitReject"
            >{{ submittingReject ? '正在发回…' : '发回去' }}</button>
          </div>
        </div>
        <div v-if="actionError" class="request-error" data-testid="request-error" role="alert">
          <span>{{ actionError }}</span>
          <button
            type="button"
            class="request-retry"
            data-testid="request-retry"
            :disabled="busy"
            @click.stop="retryLast"
          >重试</button>
        </div>
      </template>
    </template>

    <!-- decided: one collapsed line, expandable body/reason/result -->
    <template v-else-if="isDecided">
      <button
        type="button"
        class="request-decided-line"
        data-testid="request-summary"
        :aria-expanded="detailExpanded ? 'true' : 'false'"
        @click.stop="onCardClick"
      >
        <span class="request-verdict" aria-hidden="true">{{ status === 'approved' ? '✓' : '✕' }}</span>
        <span class="request-kind" data-testid="request-kind">{{ kindLabel }}</span>
        <span class="request-title" data-testid="request-title">{{ titleInfo.text }}</span>
        <span class="request-decided-meta">
          <span class="request-decided-by" data-testid="request-decided-by">{{ decidedSummary }}</span>
          <template v-if="decidedAtText"><span class="request-sep" aria-hidden="true"> · </span><span class="request-decided-at" data-testid="request-decided-at">{{ decidedAtText }}</span></template>
        </span>
        <span class="request-chevron" aria-hidden="true">{{ detailExpanded ? '⌃' : '⌄' }}</span>
      </button>
      <p
        v-if="conflictNotice"
        class="request-notice"
        data-testid="request-notice"
        role="status"
      >{{ conflictNotice }}</p>
      <p
        v-if="status === 'rejected' && reasonText"
        class="request-reason"
        data-testid="request-reason"
      >{{ reasonText }}</p>
      <div
        v-if="status === 'approved' && resultLabel"
        class="request-result"
        data-testid="request-result"
      >
        <a
          v-if="resultUrl"
          class="request-result-link"
          data-testid="request-result-link"
          :href="resultHref"
          :target="resultExternal ? '_blank' : undefined"
          :rel="resultExternal ? 'noopener noreferrer' : undefined"
          @click="onResultClick"
        >{{ resultLabel }}</a>
        <span v-else>{{ resultLabel }}</span>
      </div>
      <div v-if="detailExpanded" class="request-detail" data-testid="request-detail">
        <MarkdownView class="request-body markdown-body" :source="body" />
        <p v-if="status === 'rejected' && reasonText" class="request-reason" data-testid="request-detail-reason">{{ reasonText }}</p>
      </div>
    </template>

    <!-- withdrawn / superseded: settled without a decision, no buttons, expandable body -->
    <template v-else>
      <button
        type="button"
        class="request-decided-line request-withdrawn-line"
        data-testid="request-summary"
        :aria-expanded="detailExpanded ? 'true' : 'false'"
        @click.stop="onCardClick"
      >
        <span class="request-withdrawn-label" data-testid="request-withdrawn">{{ status === 'superseded' ? '已关闭' : '不用批了' }}</span>
        <span class="request-kind" data-testid="request-kind">{{ kindLabel }}</span>
        <span class="request-title" data-testid="request-title">{{ titleInfo.text }}</span>
        <span class="request-chevron" aria-hidden="true">{{ detailExpanded ? '⌃' : '⌄' }}</span>
      </button>
      <div v-if="detailExpanded" class="request-detail" data-testid="request-detail">
        <MarkdownView class="request-body markdown-body" :source="body" />
      </div>
    </template>
  </div>
</template>

<style scoped>
.request-card {
  margin: var(--space-2) 0;
  padding: var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  max-width: 640px;
}
.request-card--pending {
  border-left: 3px solid var(--copper);
  padding-left: calc(var(--space-3) - 1px);
}
.request-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-1-5);
}
.request-kind {
  flex: 0 0 auto;
  white-space: nowrap;
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  letter-spacing: .08em;
  color: var(--copper);
}
.request-waiting {
  font-size: var(--font-size-10-5);
  color: var(--muted);
  white-space: nowrap;
}
.request-title-row {
  display: flex;
  align-items: center;
  min-width: 0;
}
.request-title {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-semibold);
  color: var(--ink);
  text-decoration: none;
}
.request-title--link:hover { text-decoration: underline; }
.request-chevron { flex: 0 0 auto; color: var(--muted); font-size: var(--font-size-md); margin-left: var(--space-1); }
.request-divider { height: 1px; background: var(--hair); margin: var(--space-2-5) 0; }
.request-body-wrap { min-width: 0; }
.request-body { font-size: var(--font-size-sm); line-height: var(--line-height-relaxed); color: var(--ink-2); overflow-wrap: anywhere; }
.request-body-toggle {
  display: block;
  margin: var(--space-1-5) 0 0 auto;
  border: none;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  cursor: pointer;
  padding: 0;
}
.request-body-toggle:hover { color: var(--ink); }
.request-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
  margin-top: var(--space-3);
}
.request-approve {
  border-color: var(--copper);
  background: var(--copper);
  color: var(--on-copper);
}
.request-reject { color: var(--muted); }
.request-reject-input {
  width: 100%;
  min-height: 64px;
  resize: vertical;
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-md);
  background: var(--paper);
  color: var(--ink);
  font: inherit;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  padding: var(--space-2);
  box-sizing: border-box;
}
.request-reject-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
  margin-top: var(--space-2);
}
.request-error {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-top: var(--space-2);
  color: var(--red);
  font-size: var(--font-size-10-5);
}
.request-retry {
  border: 1px solid currentColor;
  border-radius: var(--radius-4);
  background: none;
  color: inherit;
  font-size: var(--font-size-xs);
  padding: var(--space-0-25) var(--space-1-5);
  cursor: pointer;
}
.request-notice {
  margin: var(--space-2) 0 0;
  font-size: var(--font-size-10-5);
  color: var(--copper);
}
.request-decided-line {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-width: 0;
  overflow: hidden;
  padding: 0;
  border: none;
  background: none;
  color: inherit;
  font: inherit;
  font-size: var(--font-size-sm);
  text-align: left;
  cursor: pointer;
}
.request-verdict { flex: 0 0 auto; font-weight: var(--font-weight-bold); }
.request-card--approved .request-verdict { color: var(--green); }
.request-card--rejected .request-verdict { color: var(--red); }
.request-decided-line .request-title {
  flex: 1 1 auto;
  display: block;
  font-weight: var(--font-weight-medium);
}
.request-decided-meta {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  white-space: nowrap;
}
.request-decided-by { color: var(--ink-2); }
.request-withdrawn-label { flex: 0 0 auto; white-space: nowrap; font-weight: var(--font-weight-semibold); color: var(--muted); }
.request-withdrawn-line .request-title { flex: 1 1 auto; color: var(--muted); }
.request-reason {
  margin: var(--space-2) 0 0;
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.request-result {
  margin-top: var(--space-2);
  font-size: var(--font-size-10-5);
  color: var(--ink-2);
}
.request-result-link {
  color: var(--copper);
  text-decoration: none;
}
.request-result-link:hover { text-decoration: underline; }
.request-detail {
  margin-top: var(--space-2-5);
  padding-top: var(--space-2-5);
  border-top: 1px solid var(--hair);
}
:global(.is-request-target),
:global(.request-flash) {
  border-radius: var(--radius-lg);
  animation: request-target-flash 1.4s var(--ease, ease);
}
@keyframes request-target-flash {
  0%, 25% { background: var(--copper-soft); box-shadow: 0 0 0 3px rgba(160, 78, 44, .3); }
  100% { box-shadow: 0 0 0 0 transparent; }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .request-kind,
  .request-waiting,
  .request-body-toggle,
  .request-error,
  .request-notice,
  .request-decided-meta,
  .request-result {
    font-size: 11px;
  }
}
</style>
