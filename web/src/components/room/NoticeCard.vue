<script setup lang="ts">
import { computed } from 'vue'
import type { ChatMessage } from '../../api/types'
import { noticeCardView } from '../../lib/cards'
import { renderInlineMarkdown } from '../../lib/markdown'

const props = defineProps<{ message: ChatMessage }>()
const view = computed(() => noticeCardView(props.message))

/** A link in the title opens normally; it must not toggle the wrapping message/thread. */
function stopTitleLinkPropagation(event: Event): void {
  const target = event.target as Element | null
  if (target?.closest?.('a')) event.stopPropagation()
}
</script>

<template>
  <div class="msg-card notice-card" data-testid="notice-card" :data-message-id="props.message.id">
    <div class="msg-card-head"><span>知会</span><span class="msg-card-status">无需处理</span></div>
    <div
      class="msg-card-title notice-card-title"
      v-html="renderInlineMarkdown(view.text)"
      @click="stopTitleLinkPropagation"
      @pointerdown="stopTitleLinkPropagation"
    ></div>
  </div>
</template>
