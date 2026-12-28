<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { ThreadReplyView } from '../../types'
import { orderThreadReplies } from '../../lib/threadSummary'
import Avatar from './Avatar.vue'
import MessageContent from './MessageContent.vue'
import ReferenceCard from './ReferenceCard.vue'

const props = defineProps<{
  replies: ThreadReplyView[]
  /** Room id for request decisions inside thread replies. */
  roomId?: string
  /** Explicit project context for `#11` issue references (omitted = plain text). */
  issueProjectId?: string
  /** Deep-link target reply id: scroll to it and flash briefly. */
  focusReplyId?: string
  onRetry?: (localId: string) => void
  onDelete?: (localId: string) => void
}>()

const orderedReplies = computed(() => orderThreadReplies(props.replies ?? []))
const listRef = ref<HTMLElement | null>(null)
const focusedReplyId = ref('')
let focusTimer: ReturnType<typeof setTimeout> | null = null
let focusSeq = 0

function findReplyElement(replyId: string): HTMLElement | undefined {
  const list = listRef.value
  if (!list) return undefined
  return Array.from(list.querySelectorAll<HTMLElement>('[data-testid="thread-reply"]')).find(
    (el) => el.dataset.replyId === replyId,
  )
}

async function applyFocusReply(replyId: string): Promise<void> {
  const seq = ++focusSeq
  if (focusTimer) {
    clearTimeout(focusTimer)
    focusTimer = null
  }
  if (!replyId) {
    focusedReplyId.value = ''
    return
  }
  let target = findReplyElement(replyId)
  if (!target) {
    await nextTick()
    if (seq !== focusSeq) return
    target = findReplyElement(replyId)
  }
  if (!target) return
  target.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
  focusedReplyId.value = replyId
  focusTimer = setTimeout(() => {
    if (focusedReplyId.value === replyId) focusedReplyId.value = ''
    focusTimer = null
  }, 1400)
}

watch(
  [
    () => props.focusReplyId ?? '',
    () => orderedReplies.value.map((reply) => reply.id).join('|'),
  ],
  ([replyId]) => {
    void applyFocusReply(replyId)
  },
  { immediate: true, flush: 'post' },
)

onBeforeUnmount(() => {
  focusSeq += 1
  if (focusTimer) clearTimeout(focusTimer)
})
</script>

<template>
  <div ref="listRef" class="msg-thread" data-testid="thread-replies" @click.stop>
    <div
      v-for="reply in orderedReplies"
      :key="reply.id"
      class="thread-reply"
      :class="{ pending: reply.pending, failed: reply.failed, 'is-thread-target': focusedReplyId === reply.id }"
      data-testid="thread-reply"
      :data-reply-id="reply.id"
      :data-thread-target="focusedReplyId === reply.id ? 'true' : undefined"
    >
      <Avatar :name="reply.name" :seed="reply.seed ?? reply.name" size="sm" class="thread-avatar" />
      <div class="thread-reply-body">
        <div class="thread-reply-meta">
          <span class="thread-reply-name">{{ reply.name }}</span>
          <span v-if="reply.bossAuthored" class="boss-authored-badge" data-testid="boss-authored-badge">Boss</span>
          <span class="thread-role">{{ reply.role || (reply.name === '你' ? 'boss' : 'leader') }}</span>
          <span v-if="reply.at" class="thread-time">{{ reply.at }}</span>
          <span v-if="reply.pending" class="thread-reply-state" data-testid="thread-reply-pending">发送中…</span>
        </div>
        <MessageContent
          :content="reply.content"
          :text="reply.text"
          :images="reply.images"
          :mentions="reply.mentions"
          :issue-project-id="props.issueProjectId"
          :message-id="reply.id"
          :room-id="props.roomId"
          :requests="reply.requests"
          :decisions="reply.decisions"
          text-class="thread-reply-text msg-text-rich"
          text-test-id="thread-reply-text"
        />
        <ReferenceCard v-if="reply.reference" :reference="reply.reference" />
        <div
          v-if="reply.failed"
          class="thread-reply-failure"
          role="alert"
          data-testid="thread-reply-failure"
        >
          <span>发送失败{{ reply.errorText ? `：${reply.errorText}` : '' }}</span>
          <button
            type="button"
            class="thread-reply-action"
            data-testid="message-retry"
            @click.stop="props.onRetry?.(reply.id)"
          >重发</button>
          <button
            type="button"
            class="thread-reply-action"
            data-testid="message-delete"
            @click.stop="props.onDelete?.(reply.id)"
          >删除</button>
        </div>
      </div>
    </div>
  </div>
</template>
