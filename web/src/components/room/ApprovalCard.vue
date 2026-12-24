<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { approvalCardView, isDecisionApproved, isDecisionRejected, type CardDecision } from '../../lib/cards'
import { renderInlineMarkdown } from '../../lib/markdown'
import Button from '../ui/Button.vue'

const props = defineProps<{
  message: ChatMessage
  decision: CardDecision
  onDecide: (message: ChatMessage, decision: 'approved' | 'rejected') => void
  onRetryDecision?: (localId: string) => void
}>()

const view = computed(() => approvalCardView(props.message))

const status = computed(() => {
  const decision = props.decision
  if (decision.status === 'decided') {
    return isDecisionApproved(decision.decision) ? '已同意' : '已拒绝'
  }
  if (decision.status === 'sending') return '裁决发送中…'
  if (decision.status === 'failed') return '裁决发送失败'
  return '等待你审批'
})

const decided = computed(() => props.decision.status === 'decided')
const decidedTone = computed(() => {
  if (props.decision.status !== 'decided') return ''
  return isDecisionApproved(props.decision.decision) ? 'approved' : 'rejected'
})

/** A link in the title opens normally; it must not toggle the wrapping message/thread. */
function stopTitleLinkPropagation(event: Event): void {
  const target = event.target as Element | null
  if (target?.closest?.('a')) event.stopPropagation()
}
</script>

<template>
  <div
    class="msg-card approval"
    :class="[decided ? decidedTone : '', { 'is-sending': props.decision.status === 'sending', 'is-failed': props.decision.status === 'failed' }]"
    data-testid="approval-card"
    :data-message-id="props.message.id"
    :data-status="props.decision.status"
  >
    <div class="msg-card-head">
      <span>审批</span>
      <span class="msg-card-status" :class="{ ok: decided && isDecisionApproved(props.decision.decision), bad: decided && isDecisionRejected(props.decision.decision) }">
        {{ status }}
      </span>
    </div>
    <div
      class="msg-card-title"
      v-html="renderInlineMarkdown(view.action)"
      @click="stopTitleLinkPropagation"
      @pointerdown="stopTitleLinkPropagation"
    ></div>
    <div v-if="view.summary" class="msg-card-row"><span>要做什么</span><span>{{ view.summary }}</span></div>
    <div v-if="view.risk" class="msg-card-row"><span>风险</span><span class="msg-card-risk">{{ view.risk }}</span></div>
    <div v-if="view.options.length" class="msg-card-row"><span>选项</span><span>{{ view.options.join(' / ') }}</span></div>
    <div v-if="view.expiresAt" class="msg-card-row"><span>有效期</span><span>{{ view.expiresAt }}</span></div>

    <div v-if="props.decision.status === 'decided'" class="msg-card-decision">
      <span class="msg-card-decision-label">{{ status }}</span>
      <span v-if="props.decision.note" class="msg-card-decision-note">{{ props.decision.note }}</span>
    </div>

    <div v-if="props.decision.status === 'failed'" class="msg-card-failure">
      <span>{{ props.decision.errorText || '裁决发送失败，请重试。' }}</span>
      <Button
        v-if="props.decision.localMessageId && props.onRetryDecision"
        size="sm"
        :on-click="() => props.onRetryDecision?.(props.decision.localMessageId as string)"
      >重试</Button>
    </div>

    <div v-if="props.decision.status === 'pending'" class="msg-card-actions">
      <Button size="sm" data-testid="decide-reject" :on-click="() => props.onDecide(props.message, 'rejected')">拒绝</Button>
      <Button
        size="sm"
        variant="solid"
        data-testid="decide-approve"
        :on-click="() => props.onDecide(props.message, 'approved')"
      >同意</Button>
    </div>
  </div>
</template>
