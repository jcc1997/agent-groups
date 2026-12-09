<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { isDecisionApproved } from '../../lib/cards'

const props = defineProps<{ message: ChatMessage }>()

const decision = computed(() => {
  const raw = props.message.data.decision
  const value = typeof raw === 'string' ? raw : ''
  const note = props.message.data.note
  return {
    approved: isDecisionApproved(value),
    rejected: Boolean(value) && !isDecisionApproved(value),
    note: typeof note === 'string' ? note : '',
  }
})

const stateLabel = computed(() => {
  if (props.message.pending) return '发送中…'
  if (props.message.failed) return '发送失败'
  return 'boss 裁决'
})
</script>

<template>
  <div
    class="msg-card decision-card"
    :class="{ approved: decision.approved, rejected: decision.rejected }"
    data-testid="decision-card"
    :data-message-id="props.message.id"
  >
    <div class="msg-card-head">
      <span>裁决</span>
      <span class="msg-card-status">{{ stateLabel }}</span>
    </div>
    <div class="decision-line">
      <span class="decision-verdict">{{ decision.approved ? '已同意' : decision.rejected ? '已打回' : '裁决' }}</span>
      <span v-if="decision.note" class="decision-note">{{ decision.note }}</span>
    </div>
  </div>
</template>
