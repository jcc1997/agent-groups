<script setup lang="ts">
import type { MessageCard } from '../types'
import Button from './ui/Button.vue'

const props = defineProps<{
  card: MessageCard
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()
</script>

<template>
  <div
    class="msg-card approval"
    :class="props.card.kind === 'approval' ? props.card.status : ''"
  >
    <div class="msg-card-head">
      <span>{{ props.card.kind === 'approval' ? '审批' : '知会' }}</span>
      <span v-if="props.card.kind === 'approval'" class="msg-card-status">
        {{ props.card.status === 'pending' ? '等待你审批' : props.card.status === 'approved' ? '已同意' : '已拒绝' }}
      </span>
    </div>
    <template v-if="props.card.kind === 'approval'">
      <div class="msg-card-title">{{ props.card.title }}</div>
      <div class="msg-card-row"><span>要做什么</span><span>{{ props.card.why }}</span></div>
      <div class="msg-card-row"><span>风险</span><span>{{ props.card.risk }}</span></div>
      <div v-if="props.card.status === 'pending'" class="msg-card-actions">
        <Button size="sm" :on-click="() => props.onDecide(props.card.id, 'rejected')">拒绝</Button>
        <Button variant="solid" size="sm" :on-click="() => props.onDecide(props.card.id, 'approved')">同意</Button>
      </div>
    </template>
    <template v-else>
      <div class="msg-card-title">{{ props.card.text }}</div>
    </template>
  </div>
</template>
