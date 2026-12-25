<script setup lang="ts">
import type { ThreadReply } from '../../types'
import Avatar from './Avatar.vue'
import MessageContent from './MessageContent.vue'
import ReferenceCard from './ReferenceCard.vue'

defineProps<{ replies: ThreadReply[] }>()
</script>

<template>
  <div class="msg-thread" @click.stop>
    <div v-for="reply in replies" :key="reply.id" class="thread-reply" data-testid="thread-reply">
      <Avatar :name="reply.name" :seed="reply.name" size="sm" class="thread-avatar" />
      <div class="thread-reply-body">
        <div class="thread-reply-meta">
          <span>{{ reply.name }}</span>
          <span class="thread-role">{{ reply.role || (reply.name === '你' ? 'boss' : 'leader') }}</span>
          <span v-if="reply.at" class="thread-time">{{ reply.at }}</span>
        </div>
        <MessageContent
          :content="reply.content"
          :text="reply.text"
          :images="reply.images"
          text-class="thread-reply-text msg-text-rich"
          text-test-id="thread-reply-text"
        />
        <ReferenceCard v-if="reply.reference" :reference="reply.reference" />
      </div>
    </div>
  </div>
</template>
