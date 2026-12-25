<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import type {
  ChatMessage,
  DecisionState,
  MessageContent,
  MessageContentObject,
} from '../../api/types'
import { isDecisionApproved } from '../../lib/cards'
import { useRoomsStore } from '../../stores/rooms'

/**
 * Small approval card for a decision content part (T5).
 *
 * Shows `✓ 通过` / `✕ 没通过` with the request kind and title; clicking scrolls
 * to the referenced request card and flashes it. The kind/title/url come from
 * the server `decisions[i]` summary, falling back to the referenced request
 * message content when absent. The legacy `kind='decision'` card API is kept
 * for old MessageItem callers.
 */
const props = defineProps<{
  /** Server decision summary for this decision part. */
  decision?: DecisionState
  /** Aliases accepted for direct component use. */
  state?: DecisionState
  decisionState?: DecisionState
  /** Raw `{type:'decision', request, approve}` content part. */
  part?: MessageContentObject
  decisionPart?: MessageContentObject
  /** All decision summaries on the message (if indexed/projection not passed). */
  decisions?: readonly DecisionState[] | null
  decisionIndex?: number
  /** Message content array (used to find the raw decision part when needed). */
  content?: readonly MessageContent[] | null
  messageContent?: readonly MessageContent[] | null
  /** Referenced request part when already known by the parent. */
  requestPart?: MessageContentObject
  roomId?: string
  messageId?: string
  /** Optional host handler; defaults to local DOM scroll+flash / focus event. */
  onFocusRequest?: (requestId: string) => void
  /** Legacy MessageItem input (`kind='decision'` with data.refMessageId). */
  message?: ChatMessage
}>()

const rooms = useRoomsStore()
const rootRef = ref<HTMLElement | null>(null)
let flashTimer: ReturnType<typeof setTimeout> | null = null

const contentParts = computed<readonly MessageContent[]>(() =>
  props.messageContent ?? props.content ?? props.message?.content ?? [],
)
const inlineDecisionPart = computed<MessageContentObject | undefined>(() => {
  if (props.decisionPart ?? props.part) return props.decisionPart ?? props.part
  return contentParts.value.find(
    (item): item is MessageContentObject =>
      Boolean(item) && typeof item === 'object' && (item as MessageContentObject).type === 'decision',
  ) as MessageContentObject | undefined
})
const indexedDecision = computed<DecisionState | undefined>(() => {
  if (props.decision ?? props.state ?? props.decisionState) {
    return props.decision ?? props.state ?? props.decisionState
  }
  if (props.decisions?.length) return props.decisions[props.decisionIndex ?? 0] ?? props.decisions[0]
  if (props.message?.decisions?.length) return props.message.decisions[props.decisionIndex ?? 0] ?? props.message.decisions[0]
  return undefined
})
const isNewCard = computed(() => {
  if (
    indexedDecision.value ||
    props.decisions ||
    props.messageContent !== undefined ||
    props.content !== undefined ||
    props.part ||
    props.decisionPart
  ) {
    return true
  }
  const legacy = props.message
  if (!legacy) return false
  if (legacy.kind === 'decision' && legacy.data && (legacy.data as Record<string, unknown>).refMessageId) return false
  return Boolean(inlineDecisionPart.value)
})

const requestId = computed(() => {
  return (
    indexedDecision.value?.request ??
    String((inlineDecisionPart.value as Record<string, unknown> | undefined)?.request ?? '').trim()
  )
})
const approve = computed(() => {
  if (indexedDecision.value) return indexedDecision.value.approve === true
  return (inlineDecisionPart.value as Record<string, unknown> | undefined)?.approve === true
})

const referencedRequestPart = computed<MessageContentObject | undefined>(() => {
  if (props.requestPart) return props.requestPart
  const id = requestId.value
  if (!id) return undefined
  const roomMessages = props.roomId ? rooms.messagesByRoom[props.roomId] : undefined
  const search = (list: readonly ChatMessage[] | undefined): MessageContentObject | undefined => {
    const msg = list?.find((item) => item.id === id)
    if (!msg) return undefined
    return (msg.content ?? []).find(
      (part): part is MessageContentObject =>
        Boolean(part) && typeof part === 'object' && (part as MessageContentObject).type === 'request',
    )
  }
  if (roomMessages) {
    const found = search(roomMessages)
    if (found) return found
  }
  for (const list of Object.values(rooms.messagesByRoom)) {
    const found = search(list)
    if (found) return found
  }
  return undefined
})

const rawKind = computed(
  () => (indexedDecision.value?.kind ?? String((referencedRequestPart.value as Record<string, unknown> | undefined)?.kind ?? '')).trim(),
)
const kindLabel = computed(() => {
  const kind = rawKind.value.toLowerCase()
  if (kind === 'handback') return 'HANDBACK'
  if (kind === 'final_rollup') return 'FINAL ROLLUP'
  if (kind === 'proposal') return 'PROPOSAL'
  return (rawKind.value || '请求').toUpperCase().replace(/_/g, ' ')
})
const fallbackTitle = computed(() => {
  const body = String((referencedRequestPart.value as Record<string, unknown> | undefined)?.body ?? '')
  const firstLine = body.split(/\r?\n/).map((line) => line.trim()).find(Boolean) ?? ''
  const url = indexedDecision.value?.url ?? String((referencedRequestPart.value as Record<string, unknown> | undefined)?.url ?? '')
  return firstLine || url || requestId.value
})
const title = computed(() => indexedDecision.value?.title?.trim() || fallbackTitle.value)

function escapeAttr(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/"/g, '\\"')
}

function findTarget(id: string): HTMLElement | null {
  if (!id) return null
  const findIn = (root: ParentNode | null): HTMLElement | null => {
    if (!root) return null
    const escaped = escapeAttr(id)
    return (
      (root.querySelector(`[data-request-message-id="${escaped}"]`) as HTMLElement | null) ??
      (root.querySelector(`[data-message-id="${escaped}"]`) as HTMLElement | null) ??
      (root.querySelector(`#msg-${escaped}`) as HTMLElement | null)
    )
  }
  let top: HTMLElement | null = rootRef.value
  if (top) {
    let candidate: HTMLElement | null = top
    while (candidate.parentElement) candidate = candidate.parentElement
    const found = findIn(candidate)
    if (found) return found
  }
  if (typeof document !== 'undefined') return findIn(document)
  return null
}

const flashTargets = new Set<Element>()

function clearFlash(): void {
  if (flashTimer) {
    clearTimeout(flashTimer)
    flashTimer = null
  }
  for (const node of flashTargets) {
    node.classList.remove('is-request-target', 'request-flash', 'is-msg-target')
  }
  flashTargets.clear()
  if (typeof document !== 'undefined') {
    document.querySelectorAll('.is-request-target, .request-flash').forEach((node) => {
      node.classList.remove('is-request-target', 'request-flash', 'is-msg-target')
    })
  }
}

function focusRequest(event?: Event): void {
  event?.preventDefault()
  event?.stopPropagation()
  const id = requestId.value
  if (!id) return
  if (props.onFocusRequest) {
    props.onFocusRequest(id)
    return
  }
  const target = findTarget(id)
  if (target) {
    if (typeof target.scrollIntoView === 'function') {
      target.scrollIntoView({ behavior: 'smooth', block: 'center' })
    }
    clearFlash()
    const nodes: Element[] = [target]
    const wrapper = target.closest('[data-message-id]')
    if (wrapper && wrapper !== target) nodes.push(wrapper)
    for (const node of nodes) {
      node.classList.add('is-request-target', 'request-flash', 'is-msg-target')
      flashTargets.add(node)
    }
    flashTimer = setTimeout(() => {
      clearFlash()
    }, 1400)
    return
  }
  // The request message may be outside the loaded window: let the room page
  // reuse its deep-link/around behavior (no crash for standalone mounts).
  if (typeof window !== 'undefined') {
    window.dispatchEvent(
      new CustomEvent('ag-focus-message', {
        detail: { id, roomId: props.roomId ?? '' },
      }),
    )
  }
}

onBeforeUnmount(clearFlash)

/* ------------------------------ legacy path ----------------------------- */

const legacyDecision = computed(() => {
  const legacy = props.message
  if (!legacy) return { approved: false, rejected: false, note: '' }
  const raw = legacy.data.decision
  const value = typeof raw === 'string' ? raw : ''
  const note = legacy.data.note
  return {
    approved: isDecisionApproved(value),
    rejected: Boolean(value) && !isDecisionApproved(value),
    note: typeof note === 'string' ? note : '',
  }
})
const legacyStateLabel = computed(() => {
  if (props.message?.pending) return '发送中…'
  if (props.message?.failed) return '发送失败'
  return 'boss 裁决'
})
</script>

<template>
  <template v-if="isNewCard">
    <button
      ref="rootRef"
      type="button"
      class="decision-card approval-decision-card"
      :class="{ approved: approve, rejected: !approve }"
      data-testid="decision-card"
      data-part="decision"
      :data-message-id="props.messageId"
      :data-request-id="requestId"
      :data-approve="approve ? 'true' : 'false'"
      @click="focusRequest"
    >
      <span class="decision-verdict">{{ approve ? '✓ 通过' : '✕ 没通过' }}</span>
      <span class="decision-kind">{{ kindLabel }}</span>
      {{ ' ' }}
      <span class="decision-title">{{ title }}</span>
      <span class="decision-chevron" aria-hidden="true">›</span>
    </button>
  </template>
  <div
    v-else
    class="msg-card decision-card"
    :class="{ approved: legacyDecision.approved, rejected: legacyDecision.rejected }"
    data-testid="decision-card"
    :data-message-id="props.message?.id"
  >
    <div class="msg-card-head">
      <span>裁决</span>
      <span class="msg-card-status">{{ legacyStateLabel }}</span>
    </div>
    <div class="decision-line">
      <span class="decision-verdict">{{ legacyDecision.approved ? '已同意' : legacyDecision.rejected ? '已打回' : '裁决' }}</span>
      <span v-if="legacyDecision.note" class="decision-note">{{ legacyDecision.note }}</span>
    </div>
  </div>
</template>

<style scoped>
.approval-decision-card {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  max-width: 100%;
  margin: var(--space-1) 0;
  padding: var(--space-1) var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: 6px;
  background: var(--sheet-1);
  color: var(--ink);
  font: inherit;
  font-size: 10.5px;
  line-height: 1.5;
  text-align: left;
  cursor: pointer;
}
.approval-decision-card:hover { border-color: var(--ink-2); }
.decision-verdict { font-weight: 700; white-space: nowrap; }
.approval-decision-card.approved .decision-verdict { color: var(--green); }
.approval-decision-card.rejected .decision-verdict { color: var(--red); }
.decision-kind {
  font-family: var(--mono);
  font-size: 9px;
  letter-spacing: .06em;
  color: var(--muted);
  white-space: nowrap;
}
.decision-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.decision-chevron { color: var(--muted); }
</style>
