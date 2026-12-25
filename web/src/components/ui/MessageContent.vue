<script setup lang="ts">
import { computed } from 'vue'
import type { MessageContent } from '../../api/types'
import type { ChatImage } from '../../lib/chatImages'
import { buildMessageParts } from '../../lib/messageParts'
import LinkCard from './LinkCard.vue'
import MarkdownView from './MarkdownView.vue'
import MessageImages from './MessageImages.vue'

/**
 * Shared ordered renderer for a message content array (PRD 4.4 / 6.2).
 *
 * Renders text (Markdown), image rows, link-card groups and minimal
 * placeholders for request/decision objects in array order. No wrapper element
 * is emitted, so existing direct-child layout selectors keep matching the
 * rendered text/images inside message bubbles.
 */
const props = withDefaults(
  defineProps<{
    content?: readonly MessageContent[] | null
    /** Legacy/plain text fallback when `content` is absent or empty. */
    text?: string
    /** Legacy `message.images` (`data.images`) appended after content, deduped. */
    images?: readonly ChatImage[] | null
    /** Agent ids mentioned by the message (highest-priority mention map). */
    mentions?: readonly string[] | null
    textClass?: string
    textTestId?: string
  }>(),
  {
    content: () => [],
    text: '',
    images: () => [],
    mentions: () => [],
    textClass: 'msg-text msg-text-rich',
    textTestId: 'message-text',
  },
)

const parts = computed(() => buildMessageParts(props.content, props.text, props.images))
</script>

<template>
  <template v-for="(part, index) in parts" :key="`${part.kind}-${index}`">
    <MarkdownView
      v-if="part.kind === 'text'"
      :class="props.textClass"
      :data-testid="props.textTestId"
      :source="part.text"
      :mentions="props.mentions"
    />
    <MessageImages v-else-if="part.kind === 'images'" :images="part.images" />
    <div v-else-if="part.kind === 'links'" class="msg-link-group" data-testid="link-group">
      <LinkCard v-for="(url, linkIndex) in part.links" :key="`${linkIndex}-${url}`" :url="url" />
    </div>
    <div
      v-else-if="part.kind === 'request'"
      class="msg-part-placeholder msg-part-request"
      data-part="request"
      :data-request-kind="part.requestKind"
      role="note"
    >{{ part.label }}</div>
    <div
      v-else-if="part.kind === 'decision'"
      class="msg-part-placeholder msg-part-decision"
      data-part="decision"
      :data-approve="part.approve ? 'true' : 'false'"
      role="note"
    >{{ part.label }}</div>
    <div
      v-else
      class="msg-part-placeholder msg-part-unknown"
      data-part="unknown"
      :data-type="part.kind === 'unknown' ? part.partType : ''"
      role="note"
    >{{ part.kind === 'unknown' ? part.label : '' }}</div>
  </template>
</template>
