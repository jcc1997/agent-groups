<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import type { MessageContent as MessageContentPart } from '../../api/types'
import type { ChatImage } from '../../lib/chatImages'
import type { ReferenceCard } from '../../lib/referenceCards'
import type { ThreadReply } from '../../types'
import Avatar from './Avatar.vue'
import Icon from '../Icon.vue'
import MessageContent from './MessageContent.vue'
import MessageImages from './MessageImages.vue'
import MessageThread from './MessageThread.vue'
import ReferenceCardView from './ReferenceCard.vue'

const props = defineProps<{
  name: string
  seed?: string | number
  text: string
  /** Ordered message content array; falls back to `text` when absent/empty. */
  content?: MessageContentPart[]
  html?: string
  images?: ChatImage[]
  /** Quoted-reference card from message data.ref. */
  reference?: ReferenceCard
  role?: string
  tone?: 'leader' | 'boss' | 'cos'
  at?: string
  variant?: 'timeline' | 'compact'
  replies?: ThreadReply[]
  onStartThread?: () => void
  onThreadToggle?: (open: boolean) => void
  onMention?: (name: string) => void
  onRefQuote?: (card: ReferenceCard) => void
  /** Optimistic send still in flight: render lighter until confirmed. */
  pending?: boolean
}>()

const threadOpen = ref(false)
const longPressed = ref(false)
let pressTimer: ReturnType<typeof setTimeout> | null = null
let startX = 0
let startY = 0
function toggleThread() {
  if (!props.replies?.length) return
  threadOpen.value = !threadOpen.value
  props.onThreadToggle?.(threadOpen.value)
}
function startLongPress(event: PointerEvent) {
  if (!props.onStartThread) return
  longPressed.value = false
  startX = event.clientX
  startY = event.clientY
  pressTimer = setTimeout(() => {
    pressTimer = null
    longPressed.value = true
    props.onStartThread?.()
  }, 480)
}
function moveLongPress(event: PointerEvent) {
  if (!pressTimer) return
  if (Math.abs(event.clientX - startX) > 8 || Math.abs(event.clientY - startY) > 8) cancelLongPress()
}
function cancelLongPress() {
  if (pressTimer) clearTimeout(pressTimer)
  pressTimer = null
}
let avatarTimer: ReturnType<typeof setTimeout> | null = null
function startAvatarPress() {
  if (!props.onMention) return
  avatarTimer = setTimeout(() => {
    avatarTimer = null
    longPressed.value = true
    props.onMention?.(props.name)
  }, 480)
}
function cancelAvatarPress() {
  if (avatarTimer) clearTimeout(avatarTimer)
  avatarTimer = null
}
function handleClick() {
  if (longPressed.value) {
    longPressed.value = false
    return
  }
  toggleThread()
}
watch(
  () => props.replies?.length || 0,
  (next, prev) => {
    if (next > prev) threadOpen.value = true
  },
)
onBeforeUnmount(() => {
  cancelLongPress()
  cancelAvatarPress()
})
</script>

<template>
  <article
    v-if="props.variant !== 'compact'"
    class="msg ui-message"
    data-testid="message-item"
    :class="{ boss: props.tone === 'boss', cos: props.tone === 'cos', 'has-thread': Boolean(props.replies?.length), 'thread-open': threadOpen, pending: props.pending }"
    @click="handleClick"
    @pointerdown="startLongPress"
    @pointermove="moveLongPress"
    @pointerup="cancelLongPress"
    @pointercancel="cancelLongPress"
    @pointerleave="cancelLongPress"
  >
    <span
      class="msg-avatar-wrap"
      @pointerdown.stop="startAvatarPress"
      @pointerup.stop="cancelAvatarPress"
      @pointerleave.stop="cancelAvatarPress"
      @pointercancel.stop="cancelAvatarPress"
    ><Avatar :name="props.name" :seed="props.seed ?? props.name" size="lg" class="msg-avatar" /></span>
    <div class="ui-message__body">
      <div class="msg-meta">
        <span>{{ props.name }}</span><span v-if="props.role">{{ props.role }}</span><span v-if="props.at" class="msg-time">{{ props.at }}</span>
      </div>
      <template v-if="props.html">
        <div class="msg-text-rich" v-html="props.html"></div>
        <MessageImages v-if="props.images?.length" :images="props.images" />
      </template>
      <MessageContent
        v-else
        :content="props.content"
        :text="props.text"
        :images="props.images"
        text-class="msg-text msg-text-rich"
        text-test-id="message-text"
      />
      <ReferenceCardView
        v-if="props.reference"
        :reference="props.reference"
        :on-quote="props.onRefQuote"
      />
      <slot />
      <button
        v-if="props.replies?.length"
        type="button"
        class="msg-thread-toggle"
        :aria-expanded="threadOpen"
        @click.stop="toggleThread"
      >
        {{ threadOpen ? '收起回复' : `${props.replies.length} 条回复` }}
        <Icon name="chevron-right" :size="12" />
      </button>
      <MessageThread v-if="threadOpen && props.replies?.length" :replies="props.replies" />
    </div>
  </article>
  <article v-else class="discussion-msg ui-message ui-message--compact" data-testid="message-item">
    <div class="discussion-who">{{ props.name }}</div>
    <MessageContent
      :content="props.content"
      :text="props.text"
      :images="props.images"
      text-class="ui-message__text msg-text-rich"
      text-test-id="message-text"
    />
  </article>
</template>
