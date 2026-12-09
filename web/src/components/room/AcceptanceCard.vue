<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { acceptanceCardView, isDecisionApproved, type CardDecision } from '../../lib/cards'

const props = defineProps<{
  message: ChatMessage
  decision: CardDecision
  onDecide: (message: ChatMessage, decision: 'approved' | 'rejected') => void
}>()

const view = computed(() => acceptanceCardView(props.message))

const status = computed(() => {
  if (props.decision.status === 'decided') {
    return isDecisionApproved(props.decision.decision) ? '已通过' : '已打回'
  }
  if (props.decision.status === 'sending') return '裁决发送中…'
  if (props.decision.status === 'failed') return '裁决发送失败'
  return '等待你验收'
})

const tone = computed(() => {
  if (props.decision.status !== 'decided') return ''
  return isDecisionApproved(props.decision.decision) ? 'approved' : 'rejected'
})

const pending = computed(() => props.decision.status === 'pending')
const showSummary = computed(() => Boolean(view.value.summary) && view.value.summary !== view.value.title)
</script>

<template>
  <div
    class="msg-card acceptance-card"
    :class="[tone, { 'is-sending': props.decision.status === 'sending', 'is-failed': props.decision.status === 'failed' }]"
    data-testid="acceptance-card"
    :data-message-id="props.message.id"
    :data-status="props.decision.status"
  >
    <div class="acceptance-card-head">
      <span class="acceptance-kicker">验收 · 已自验</span>
      <span class="acceptance-status">{{ status }}</span>
    </div>
    <div class="acceptance-title">{{ view.title }}</div>
    <p v-if="showSummary" class="acceptance-summary">{{ view.summary }}</p>

    <div v-if="view.requirementId || view.branch || view.commit" class="acceptance-refs">
      <span v-if="view.requirementId" class="mono">需求 {{ view.requirementId }}</span>
      <span v-if="view.branch" class="mono">分支 {{ view.branch }}</span>
      <span v-if="view.commit" class="mono">提交 {{ view.commit }}</span>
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

    <div v-if="props.decision.status === 'decided'" class="msg-card-decision">
      <span class="msg-card-decision-label">{{ status }}</span>
      <span v-if="props.decision.note" class="msg-card-decision-note">{{ props.decision.note }}</span>
    </div>

    <div v-if="props.decision.status === 'failed'" class="msg-card-failure">
      {{ props.decision.errorText || '裁决发送失败，请重试。' }}
    </div>

    <div v-if="pending" class="acceptance-actions">
      <button
        class="btn btn-sm"
        type="button"
        data-testid="acceptance-reject"
        @click="props.onDecide(props.message, 'rejected')"
      >打回</button>
      <button
        class="btn btn-sm btn-solid"
        type="button"
        data-testid="acceptance-accept"
        @click="props.onDecide(props.message, 'approved')"
      >通过</button>
    </div>
  </div>
</template>

<style scoped>
.acceptance-card { max-width: 560px; padding: var(--space-3-5) var(--space-4); }
.acceptance-card.approved { border-left-color: var(--green); }
.acceptance-card.rejected { border-left-color: var(--red); }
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
.acceptance-actions { display: flex; justify-content: flex-end; gap: var(--space-1-5); margin-top: var(--space-3); }
@media (max-width: 720px) {
  .acceptance-card { max-width: none; padding: var(--space-3) var(--space-3-5); }
}
</style>
