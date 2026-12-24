<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { acceptanceCardView, type CardDecision } from '../../lib/cards'
import { renderInlineMarkdown } from '../../lib/markdown'
import type { AcceptanceCard as AcceptanceCardData } from '../../types'
import Button from '../ui/Button.vue'

/**
 * Real acceptance card (CR-004: a leader room / acceptance room message card).
 *
 * New usage (Leader pages): `<AcceptanceCard :card="..." :deciding="..." @accept @reject>`.
 * The decision is NOT applied locally here — the parent calls sendDecision and the
 * card status comes back from the message/card projection (SSE or refetch).
 *
 * Legacy props (`message` / `decision` / `onDecide`) are kept so the old
 * (unrouted) MessageItem still type-checks; both render the same card body.
 */
const props = defineProps<{
  card?: AcceptanceCardData
  deciding?: boolean
  errorText?: string
  readonly?: boolean
  onAccept?: () => void
  onReject?: () => void
  /* legacy compatibility */
  message?: ChatMessage
  decision?: CardDecision
  onDecide?: (message: ChatMessage, decision: 'approved' | 'rejected') => void
}>()

interface EvidenceRow {
  label: string
  href?: string
}

interface AcceptanceView {
  title: string
  summary: string
  howVerified: string[]
  evidence: EvidenceRow[]
  knownLimits: string
  branch?: string
  round?: number
  requirementId?: string
  requirementIds?: string[]
  note?: string
}

function normalizeList(value: string[] | string | undefined): string[] {
  if (!value) return []
  const items = Array.isArray(value) ? value : value.split(/\n+/)
  return items.map((item) => item.trim()).filter(Boolean)
}

function normalizeEvidence(value: AcceptanceCardData['evidence']): EvidenceRow[] {
  if (!value) return []
  const rows: EvidenceRow[] = []
  for (const item of value) {
    if (typeof item === 'string') {
      const label = item.trim()
      if (label) rows.push({ label, href: /^https?:\/\//i.test(label) ? label : undefined })
      continue
    }
    const label = (item.label ?? '').trim()
    const href = item.href
    if (label || href) rows.push({ label: label || href || '', href })
  }
  return rows
}

const legacyView = computed<AcceptanceView | null>(() => {
  if (!props.message) return null
  const view = acceptanceCardView(props.message)
  return {
    title: view.title,
    summary: view.summary,
    howVerified: view.howVerified,
    evidence: normalizeEvidence(view.evidence as AcceptanceCardData['evidence']),
    knownLimits: view.knownLimits,
    branch: view.branch,
    requirementId: view.requirementId,
    requirementIds: view.requirementIds,
    note: view.note,
  }
})

const view = computed<AcceptanceView | null>(() => {
  const card = props.card
  if (card) {
    return {
      title: card.title,
      summary: card.summary ?? '',
      howVerified: normalizeList(card.howVerified),
      evidence: normalizeEvidence(card.evidence),
      knownLimits: card.knownLimits ?? '',
      branch: card.branch,
      round: card.round,
      requirementId: card.requirementId,
      requirementIds: card.requirementIds,
      note: card.note,
    }
  }
  return legacyView.value
})

const legacyStatus = computed<'pending' | 'approved' | 'rejected'>(() => {
  const decision = props.decision
  if (!decision) return 'pending'
  if (decision.status === 'decided') {
    return decision.decision === 'rejected' || decision.decision === '打回' ? 'rejected' : 'approved'
  }
  return 'pending'
})

const status = computed<'pending' | 'approved' | 'rejected' | 'withdrawn' | 'superseded'>(() => props.card?.status ?? legacyStatus.value)

const statusLabel = computed(() => {
  if (props.deciding || props.decision?.status === 'sending') return '裁决发送中…'
  if (props.decision?.status === 'failed') return '裁决发送失败'
  if (status.value === 'approved') return '已通过'
  if (status.value === 'rejected') return '已打回'
  if (status.value === 'withdrawn') return '已撤回'
  if (status.value === 'superseded') return '已替代'
  return '等待你验收'
})

const decisionNote = computed(() => {
  const note = view.value?.note ?? props.decision?.note ?? ''
  return typeof note === 'string' ? note.trim() : ''
})
const showSummary = computed(() => Boolean(view.value?.summary) && view.value?.summary !== view.value?.title)
const pending = computed(() => status.value === 'pending' && !props.readonly)
const resultLabel = computed(() => {
  if (status.value === 'approved') return '已通过'
  if (status.value === 'rejected') return '已打回'
  if (status.value === 'withdrawn') return '已撤回'
  if (status.value === 'superseded') return '已替代'
  return ''
})

function accept(): void {
  if (props.card) props.onAccept?.()
  else if (props.message) props.onDecide?.(props.message, 'approved')
}
function reject(): void {
  if (props.card) props.onReject?.()
  else if (props.message) props.onDecide?.(props.message, 'rejected')
}

/** A link in the title opens normally; it must not toggle the wrapping message/thread. */
function stopTitleLinkPropagation(event: Event): void {
  const target = event.target as Element | null
  if (target?.closest?.('a')) event.stopPropagation()
}
</script>

<template>
  <div
    v-if="view"
    class="msg-card acceptance-card"
    :class="[status, { 'is-sending': props.deciding, 'is-failed': Boolean(props.errorText) }]"
    data-testid="acceptance-card"
    :data-status="status"
    :data-message-id="props.card?.id"
  >
    <div class="acceptance-card-head">
      <span class="acceptance-kicker">验收 · 已自验</span>
      <span class="acceptance-status">{{ statusLabel }}</span>
    </div>
    <div
      class="acceptance-title"
      v-html="renderInlineMarkdown(view.title)"
      @click="stopTitleLinkPropagation"
      @pointerdown="stopTitleLinkPropagation"
    ></div>
    <p v-if="showSummary" class="acceptance-summary">{{ view.summary }}</p>

    <div v-if="view.requirementId || view.requirementIds?.length || view.branch || view.round" class="acceptance-refs">
      <span v-if="view.requirementIds?.length || view.requirementId" class="mono" data-testid="acceptance-requirement-ids">
        需求 {{ (view.requirementIds?.length ? view.requirementIds : [view.requirementId]).join(' / ') }}
      </span>
      <span v-if="view.branch" class="mono">分支 {{ view.branch }}</span>
      <span v-if="view.round" class="mono">第 {{ view.round }} 轮</span>
    </div>

    <div v-if="view.howVerified.length" class="acceptance-section">
      <div class="acceptance-label">怎么验证</div>
      <ol class="acceptance-list">
        <li v-for="step in view.howVerified" :key="step">{{ step }}</li>
      </ol>
    </div>

    <div v-if="view.evidence.length" class="acceptance-section">
      <div class="acceptance-label">证据</div>
      <ul class="acceptance-list evidence-list">
        <li v-for="item in view.evidence" :key="item.label">
          <a v-if="item.href" :href="item.href" target="_blank" rel="noopener noreferrer">{{ item.label }}</a>
          <span v-else class="mono">{{ item.label }}</span>
        </li>
      </ul>
    </div>

    <div v-if="view.knownLimits" class="acceptance-section">
      <div class="acceptance-label">已知限制</div>
      <p class="acceptance-limits">{{ view.knownLimits }}</p>
    </div>

    <div v-if="status !== 'pending'" class="acceptance-result">
      <span class="acceptance-result-label">{{ resultLabel }}</span>
      <span v-if="decisionNote" class="acceptance-result-note" data-testid="acceptance-decision-note">
        {{ status === 'rejected' ? '打回原因' : 'Boss 备注' }}：{{ decisionNote }}
      </span>
    </div>

    <p v-if="props.errorText || props.decision?.errorText" class="acceptance-error" role="alert">
      {{ props.errorText || props.decision?.errorText }}
    </p>

    <div v-if="pending" class="acceptance-actions">
      <Button
        size="sm"
        data-testid="acceptance-reject"
        :disabled="props.deciding"
        :on-click="reject"
      >打回</Button>
      <Button
        size="sm"
        variant="solid"
        data-testid="acceptance-accept"
        :loading="props.deciding"
        :on-click="accept"
      >通过</Button>
    </div>
  </div>
</template>

<style scoped>
.acceptance-card { max-width: 560px; padding: var(--space-3-5) var(--space-4); }
.acceptance-card.approved { border-color: var(--green); }
.acceptance-card.rejected { border-color: var(--red); }
.acceptance-card.withdrawn { border-color: var(--hair); opacity: .86; }
.acceptance-card.superseded { border-color: var(--hair); opacity: .86; }
.acceptance-card-head { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
.acceptance-kicker { font-family: var(--mono); font-size: 8.5px; letter-spacing: .08em; color: var(--copper); }
.acceptance-status { font-family: var(--mono); font-size: 8.5px; color: var(--muted); }
.acceptance-title { font-family: var(--serif); font-size: 20px; line-height: 1.25; margin: var(--space-2) 0 var(--space-1-5); }
.acceptance-summary { margin: 0; font-size: 12px; line-height: 1.7; color: var(--ink-2); }
.acceptance-refs { display: flex; flex-wrap: wrap; gap: var(--space-2); margin-top: var(--space-2); font-size: 10px; color: var(--muted); }
.acceptance-section { margin-top: var(--space-3); }
.acceptance-label { font-family: var(--mono); font-size: 8.5px; letter-spacing: .08em; color: var(--muted); margin-bottom: var(--space-1); }
.acceptance-list { margin: 0; padding-left: var(--space-4-5); font-size: 12px; line-height: 1.7; }
.evidence-list { padding-left: var(--space-3-5); }
.evidence-list a { color: var(--copper); }
.acceptance-limits { margin: 0; font-size: 12px; line-height: 1.7; color: var(--ink-2); }
.acceptance-result { display: flex; flex-wrap: wrap; align-items: baseline; gap: var(--space-2); margin-top: var(--space-3); padding-top: var(--space-2); border-top: 1px solid var(--hair); font-size: 11px; }
.acceptance-result-label { font-family: var(--mono); font-size: 8.5px; color: var(--muted); letter-spacing: .06em; }
.acceptance-result-note { color: var(--ink-2); }
.acceptance-error { margin: var(--space-2) 0 0; font-size: 11px; line-height: 1.6; color: var(--red); }
.acceptance-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); margin-top: var(--space-3); }
@media (max-width: 720px) {
  .acceptance-card { max-width: none; padding: var(--space-3) var(--space-3-5); }
}
</style>
