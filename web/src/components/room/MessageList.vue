<script setup lang="ts">
import { computed } from 'vue'
import MessageBubble from '../ui/MessageBubble.vue'
import type { ReferenceCard } from '../../lib/referenceCards'
import type { ChatMessage } from '../../types'

const props = defineProps<{
  messages: ChatMessage[]
  /** Room id for request decisions in cards (T5). */
  roomId?: string
  /** Older pages exist but are not loaded yet (the room opened on its newest window). */
  hasEarlier?: boolean
  hasLater?: boolean
  loadingEarlier?: boolean
  loadingLater?: boolean
  /** Deep-link target id: scroll + flash it. */
  highlightMessageId?: string
  /** First unread seq for the "new messages" divider (0/undefined: none). */
  unreadFromSeq?: number
  onLoadEarlier?: () => void
  onLoadLater?: () => void
  /** Quote an existing reference card back into the room composer. */
  onRefQuote?: (card: ReferenceCard) => void
}>()

const firstUnreadId = computed(() => {
  const from = props.unreadFromSeq ?? 0
  if (from <= 0) return ''
  const found = props.messages.find((message) => (message.seq ?? 0) >= from && (message.seq ?? 0) > 0)
  return found?.id ?? ''
})
</script>

<template>
  <div class="timeline meeting-timeline">
    <div v-if="hasEarlier" class="load-earlier-row">
      <button
        type="button"
        class="btn btn-sm load-earlier"
        data-testid="load-earlier"
        :disabled="loadingEarlier"
        @click="onLoadEarlier?.()"
      >{{ loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
    </div>
    <template v-for="message in messages" :key="message.id">
      <div
        v-if="firstUnreadId === message.id"
        class="new-messages-divider"
        data-testid="new-messages-divider"
        role="separator"
      >新消息</div>
      <MessageBubble
        :id="'msg-' + message.id"
        :class="{ 'is-msg-target': highlightMessageId === message.id }"
        :message-id="message.id"
        :room-id="props.roomId"
        :requests="message.requests"
        :decisions="message.decisions"
        :name="message.name"
        :seed="message.seed ?? (message.from === 'cos' ? 'cos' : message.name)"
        :text="message.text"
        :content="message.content"
        :html="message.html"
        :images="message.images"
        :mentions="message.mentions"
        :reference="message.reference"
        :on-ref-quote="onRefQuote"
        :replies="message.replies"
        :at="message.at"
        :pending="message.pending"
        :role="message.from === 'boss' || message.name === '你' ? 'Boss' : message.from === 'cos' ? 'CoS' : ''"
        :boss-authored="message.bossAuthored"
        :tone="message.from === 'boss' || message.name === '你' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
      />
    </template>
    <div v-if="hasLater" class="load-earlier-row">
      <button
        type="button"
        class="btn btn-sm load-earlier"
        data-testid="load-later"
        :disabled="loadingLater"
        @click="onLoadLater?.()"
      >{{ loadingLater ? '加载中…' : '加载更多消息' }}</button>
    </div>
  </div>
</template>

<style scoped>
.load-earlier-row { display: flex; justify-content: center; margin: var(--space-2) 0; }
.load-earlier { color: var(--muted); }
.new-messages-divider {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: var(--space-2) 0;
  color: var(--copper);
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: .04em;
}
.new-messages-divider::before,
.new-messages-divider::after { content: ''; flex: 1; height: 1px; background: var(--hair-strong); }
:deep(.is-msg-target) {
  border-radius: 6px;
  background: var(--copper-soft);
  box-shadow: 0 0 0 3px rgba(160, 78, 44, .3);
  animation: msg-target-flash 1.4s var(--ease);
}
@keyframes msg-target-flash {
  0%, 25% { background: var(--copper-soft); box-shadow: 0 0 0 3px rgba(160, 78, 44, .35); }
  100% { background: var(--copper-soft); box-shadow: 0 0 0 0 transparent; }
}
</style>
