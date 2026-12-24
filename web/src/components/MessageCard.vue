<script setup lang="ts">
import { computed } from 'vue'
import type { Leader, MeetingRequestCard, MessageCard } from '../types'
import { renderInlineMarkdown } from '../lib/markdown'
import Button from './ui/Button.vue'

const props = defineProps<{
  card: MessageCard
  leaders?: Leader[]
  secretaryName?: string
  readonly?: boolean
  /** Decision/confirm request in flight — disables the card actions. */
  deciding?: boolean
  onDecide?: (id: string, status: 'approved' | 'rejected') => void
  /** Confirm the meeting request: caller does POST /meetings/{meetingId}/confirm, pushes only on 2xx. */
  onConfirmMeeting?: (card: MeetingRequestCard) => void
  /** Defer: caller does POST /meetings/{meetingId}/close (requested → cancelled). */
  onDeferMeeting?: (card: MeetingRequestCard) => void
}>()

const kindLabel = computed(() => {
  if (props.card.kind === 'approval') return '审批'
  if (props.card.kind === 'notice') return '知会'
  if (props.card.kind === 'meeting_request') return '会议请求'
  return '验收'
})

const participantNames = computed(() => {
  if (props.card.kind !== 'meeting_request') return ''
  return props.card.participantIds
    .map((id) => props.leaders?.find((leader) => leader.id === id)?.name ?? id)
    .join('、')
})

const acceptanceStatus = computed(() => {
  if (props.card.kind !== 'acceptance') return ''
  return props.card.status === 'pending' ? '等待你验收' : props.card.status === 'approved' ? '已通过' : '已打回'
})

function decide(status: 'approved' | 'rejected'): void {
  if (props.readonly || props.deciding || !props.onDecide) return
  props.onDecide(props.card.id, status)
}

function confirmMeeting(): void {
  if (props.readonly || props.deciding || !props.onConfirmMeeting) return
  if (props.card.kind === 'meeting_request') props.onConfirmMeeting(props.card)
}

function deferMeeting(): void {
  if (props.readonly || props.deciding || !props.onDeferMeeting) return
  if (props.card.kind === 'meeting_request') props.onDeferMeeting(props.card)
}

/** A link in the title opens normally; it must not toggle the wrapping message/thread. */
function stopTitleLinkPropagation(event: Event): void {
  const target = event.target as Element | null
  if (target?.closest?.('a')) event.stopPropagation()
}
</script>

<template>
  <template v-if="props.card.kind === 'acceptance'">
    <slot name="acceptance" :card="props.card">
      <div
        class="msg-card acceptance-card"
        :class="props.card.status"
        data-testid="acceptance-card"
        :data-status="props.card.status"
      >
        <div class="msg-card-head">
          <span>验收</span>
          <span class="msg-card-status">{{ acceptanceStatus }}</span>
        </div>
        <div
          class="msg-card-title"
          v-html="renderInlineMarkdown(props.card.title)"
          @click="stopTitleLinkPropagation"
          @pointerdown="stopTitleLinkPropagation"
        ></div>
        <p v-if="props.card.summary" class="msg-card-row"><span>{{ props.card.summary }}</span></p>
        <div v-if="!props.readonly && props.card.status === 'pending'" class="msg-card-actions" @click.stop>
          <Button size="sm" data-testid="acceptance-reject" :disabled="props.deciding" :on-click="() => decide('rejected')">打回</Button>
          <Button variant="solid" size="sm" data-testid="acceptance-accept" :disabled="props.deciding" :on-click="() => decide('approved')">通过</Button>
        </div>
      </div>
    </slot>
  </template>

  <div
    v-else
    class="msg-card"
    :class="[
      props.card.kind === 'approval' ? 'approval' : props.card.kind === 'meeting_request' ? 'meeting-request' : '',
      props.card.kind === 'approval' ? props.card.status : '',
      props.card.kind === 'meeting_request' ? props.card.status : '',
    ]"
    :data-testid="props.card.kind === 'approval' ? 'approval-card' : props.card.kind === 'meeting_request' ? 'meeting-request-card' : 'notice-card'"
    :data-status="props.card.kind === 'notice' ? undefined : props.card.status"
    :data-card-id="props.card.id"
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
      <div
        class="msg-card-title"
        v-html="renderInlineMarkdown(props.card.title)"
        @click="stopTitleLinkPropagation"
        @pointerdown="stopTitleLinkPropagation"
      ></div>
      <div class="msg-card-row"><span>要做什么</span><span>{{ props.card.why }}</span></div>
      <div class="msg-card-row"><span>风险</span><span>{{ props.card.risk }}</span></div>
      <div v-if="!props.readonly && props.card.status === 'pending'" class="msg-card-actions" @click.stop>
        <Button
          size="sm"
          data-testid="decide-reject"
          :disabled="props.deciding || !props.onDecide"
          :on-click="() => decide('rejected')"
        >拒绝</Button>
        <Button
          variant="solid"
          size="sm"
          data-testid="decide-approve"
          :disabled="props.deciding || !props.onDecide"
          :on-click="() => decide('approved')"
        >同意</Button>
      </div>
    </template>
    <template v-else-if="props.card.kind === 'meeting_request'">
      <div
        class="msg-card-title"
        v-html="renderInlineMarkdown(props.card.title)"
        @click="stopTitleLinkPropagation"
        @pointerdown="stopTitleLinkPropagation"
      ></div>
      <div v-if="props.card.agenda" class="msg-card-row"><span>议程</span><span>{{ props.card.agenda }}</span></div>
      <div class="msg-card-row"><span>参会人</span><span>{{ participantNames }} + {{ props.secretaryName || 'Secretary' }}</span></div>
      <div class="msg-card-row"><span>确认后</span><span>全员入会并跳转</span></div>
      <div v-if="!props.readonly && props.card.status === 'pending'" class="msg-card-actions" @click.stop>
        <Button
          size="sm"
          variant="quiet"
          data-testid="meeting-request-defer"
          :disabled="props.deciding || !props.onDeferMeeting"
          :on-click="deferMeeting"
        >暂不开</Button>
        <Button
          variant="solid"
          size="sm"
          data-testid="meeting-request-confirm"
          :disabled="props.deciding || !props.onConfirmMeeting"
          :on-click="confirmMeeting"
        >确认开会 →</Button>
      </div>
    </template>
    <template v-else>
      <div
        class="msg-card-title"
        v-html="renderInlineMarkdown(props.card.text)"
        @click="stopTitleLinkPropagation"
        @pointerdown="stopTitleLinkPropagation"
      ></div>
    </template>
  </div>
</template>
