<script setup lang="ts">
import MessageBubble from '../ui/MessageBubble.vue'
import type { ReferenceCard } from '../../lib/referenceCards'
import type { ChatMessage } from '../../types'

defineProps<{
  messages: ChatMessage[]
  /** Older pages exist but are not loaded yet (the room opened on its newest window). */
  hasEarlier?: boolean
  loadingEarlier?: boolean
  onLoadEarlier?: () => void
  /** Quote an existing reference card back into the room composer. */
  onRefQuote?: (card: ReferenceCard) => void
}>()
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
    <MessageBubble
      v-for="message in messages"
      :key="message.id"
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
      :tone="message.from === 'boss' || message.name === '你' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
    />
  </div>
</template>

<style scoped>
.load-earlier-row { display: flex; justify-content: center; margin: var(--space-2) 0; }
.load-earlier { color: var(--muted); }
</style>
