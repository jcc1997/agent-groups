<script setup lang="ts">
import { computed } from 'vue'
import type { Leader, MessageCard } from '../types'
import Button from './ui/Button.vue'

const props = defineProps<{
  card: MessageCard
  leaders?: Leader[]
  secretaryName?: string
  onDecide: (id: string, status: 'approved' | 'rejected') => void
  onConfirmMeeting?: (requestId: string) => void
}>()

const kindLabel = computed(() => props.card.kind === 'approval' ? '审批' : props.card.kind === 'notice' ? '知会' : 'MEETING REQUEST')
const participantNames = computed(() => {
  if (props.card.kind !== 'meeting_request') return ''
  return props.card.participantIds.map((id) => props.leaders?.find((leader) => leader.id === id)?.name ?? id).join('、')
})
</script>

<template>
  <div
    class="msg-card"
    :class="[
      props.card.kind === 'approval' ? 'approval' : props.card.kind === 'meeting_request' ? 'meeting-request' : '',
      props.card.kind === 'approval' ? props.card.status : '',
      props.card.kind === 'meeting_request' ? props.card.status : '',
    ]"
  >
    <div class="msg-card-head">
      <span>{{ kindLabel }}</span>
      <span v-if="props.card.kind === 'approval'" class="msg-card-status">
        {{ props.card.status === 'pending' ? '等待你审批' : props.card.status === 'approved' ? '已同意' : '已拒绝' }}
      </span>
      <span v-else-if="props.card.kind === 'meeting_request'" class="msg-card-status">
        {{ props.card.status === 'pending' ? '等待你确认' : props.card.status === 'confirmed' ? '已确认 · 会议已创建' : '已暂缓' }}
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
    <template v-else-if="props.card.kind === 'meeting_request'">
      <div class="msg-card-title">{{ props.card.title }}</div>
      <div v-if="props.card.agenda" class="msg-card-row"><span>议程</span><span>{{ props.card.agenda }}</span></div>
      <div class="msg-card-row"><span>参会人</span><span>{{ participantNames }} + {{ props.secretaryName || 'Secretary' }}（以及你）</span></div>
      <div class="msg-card-row"><span>确认后</span><span>创建会议；所有成员自动进入 meeting room；你的界面自动跳转。</span></div>
      <div v-if="props.card.status === 'pending'" class="msg-card-actions">
        <Button size="sm" variant="quiet" :on-click="() => { if (props.card.kind === 'meeting_request') props.card.status = 'declined' }">暂不开</Button>
        <Button variant="solid" size="sm" :on-click="() => props.onConfirmMeeting?.(props.card.id)">确认开会 →</Button>
      </div>
      <p v-else-if="props.card.status === 'confirmed'" class="msg-card-footnote">已创建会议；可从「会议」页再次进入。</p>
    </template>
    <template v-else>
      <div class="msg-card-title">{{ props.card.text }}</div>
    </template>
  </div>
</template>
