<script setup lang="ts">
import { computed } from 'vue'
import type { Agent, ChatMessage } from '../../api/types'
import { bossAuthor, messageAuthorName, type CardDecision } from '../../lib/cards'
import { formatClock } from '../../lib/format'
import { messageText } from '../../lib/messageContent'
import type { ReferenceCard } from '../../lib/referenceCards'
import Avatar from '../ui/Avatar.vue'
import MessageContent from '../ui/MessageContent.vue'
import MessageImages from '../ui/MessageImages.vue'
import ReferenceCardView from '../ui/ReferenceCard.vue'
import AcceptanceCard from './AcceptanceCard.vue'
import ApprovalCard from './ApprovalCard.vue'
import DecisionCard from './DecisionCard.vue'
import NoticeCard from './NoticeCard.vue'

const props = defineProps<{
  message: ChatMessage
  agent: Agent
  roomId?: string
  decisions: Map<string, CardDecision>
  onDecide: (message: ChatMessage, decision: 'approved' | 'rejected') => void
  onRetrySend: (localId: string) => void
  onDeleteSend?: (localId: string) => void
  onRefQuote?: (card: ReferenceCard) => void
}>()

const isBoss = computed(() => bossAuthor(props.message))
const name = computed(() => messageAuthorName(props.message, props.agent.name, props.agent.id))
const role = computed(() => {
  if (isBoss.value) return 'boss'
  if (props.message.author === 'system') return '系统'
  return 'leader'
})
const clock = computed(() => formatClock(props.message.ts))
const cardDecision = computed<CardDecision>(
  () => props.decisions.get(props.message.id) ?? { status: 'pending' },
)
const isCardKind = computed(() =>
  ['approval_request', 'notice', 'acceptance', 'decision'].includes(props.message.kind),
)
/** Text is stored raw; Markdown is parsed at display time by the shared safe renderer. */
const text = computed(() => (props.message.kind === 'text' ? messageText(props.message) : ''))
</script>

<template>
  <article
    class="msg ui-message message-item"
    :class="{
      boss: isBoss,
      pending: props.message.pending,
      failed: props.message.failed,
      'is-card': isCardKind,
    }"
    data-testid="message-item"
    :data-message-id="props.message.id"
    :data-kind="props.message.kind"
  >
    <span class="msg-avatar-wrap">
      <Avatar :name="name" :seed="isBoss ? 'boss' : props.agent.id" size="sm" class="msg-avatar" />
    </span>
    <div class="ui-message__body">
      <div class="msg-meta">
        <span class="msg-author">{{ name }}</span>
        <span v-if="props.message.bossAuthored" class="boss-authored-badge" data-testid="boss-authored-badge">Boss</span>
        <span class="msg-role">{{ role }}</span>
        <span v-if="clock" class="msg-time">{{ clock }}</span>
        <span v-if="props.message.pending" class="msg-state pending">发送中…</span>
        <span v-else-if="props.message.failed" class="msg-state failed">发送失败</span>
      </div>

      <MessageContent
        v-if="props.message.kind === 'text'"
        :content="props.message.content"
        :text="text"
        :images="props.message.images"
        :mentions="props.message.mentions"
        :message-id="props.message.id"
        :room-id="props.roomId"
        :requests="props.message.requests"
        :decisions="props.message.decisions"
        text-class="msg-text msg-text-rich"
        text-test-id="message-text"
      />
      <template v-else>
        <MessageImages v-if="props.message.images?.length" :images="props.message.images" />

        <ApprovalCard
          v-else-if="props.message.kind === 'approval_request'"
          :message="props.message"
          :decision="cardDecision"
          :on-decide="props.onDecide"
          :on-retry-decision="props.onRetrySend"
        />
        <NoticeCard v-else-if="props.message.kind === 'notice'" :message="props.message" />
        <AcceptanceCard
          v-else-if="props.message.kind === 'acceptance'"
          :message="props.message"
          :decision="cardDecision"
          :on-decide="props.onDecide"
        />
        <DecisionCard v-else-if="props.message.kind === 'decision'" :message="props.message" />
      </template>

      <ReferenceCardView
        v-if="props.message.reference"
        :reference="props.message.reference"
        :on-quote="props.onRefQuote"
      />

      <div v-if="props.message.failed" class="msg-failure">
        <span class="msg-failure-text">{{ props.message.errorText || '发送失败，请重试。' }}</span>
        <button
          class="btn btn-sm"
          type="button"
          data-testid="message-retry"
          @click="props.onRetrySend(props.message.id)"
        >重试</button>
        <button
          class="btn btn-sm"
          type="button"
          data-testid="message-delete"
          @click="props.onDeleteSend?.(props.message.id)"
        >删除</button>
      </div>
    </div>
  </article>
</template>
