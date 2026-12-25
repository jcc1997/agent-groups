<script setup lang="ts">
import { computed } from 'vue'
import type { ThreadReply } from '../../types'
import { orderThreadReplies } from '../../lib/threadSummary'
import Avatar from './Avatar.vue'
import MessageContent from './MessageContent.vue'
import ReferenceCard from './ReferenceCard.vue'

const props = defineProps<{
  replies: ThreadReply[]
  onRetry?: (localId: string) => void
  onDelete?: (localId: string) => void
}>()

const orderedReplies = computed(() => orderThreadReplies(props.replies ?? []))
</script>

<template>
  <div class="msg-thread" data-testid="thread-replies" @click.stop>
    <div
      v-for="reply in orderedReplies"
      :key="reply.id"
      class="thread-reply"
      :class="{ pending: reply.pending, failed: reply.failed }"
      data-testid="thread-reply"
      :data-reply-id="reply.id"
    >
      <Avatar :name="reply.name" :seed="reply.seed ?? reply.name" size="sm" class="thread-avatar" />
      <div class="thread-reply-body">
        <div class="thread-reply-meta">
          <span>{{ reply.name }}</span>
          <span class="thread-role">{{ reply.role || (reply.name === '你' ? 'boss' : 'leader') }}</span>
          <span v-if="reply.at" class="thread-time">{{ reply.at }}</span>
          <span v-if="reply.pending" class="thread-reply-state" data-testid="thread-reply-pending">发送中…</span>
        </div>
        <MessageContent
          :content="reply.content"
          :text="reply.text"
          :images="reply.images"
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
