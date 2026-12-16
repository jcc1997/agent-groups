<script setup lang="ts">
import type { ThreadReply } from '../../types'
import Avatar from './Avatar.vue'

defineProps<{ replies: ThreadReply[] }>()
</script>

<template>
  <div class="msg-thread" @click.stop>
    <div v-for="reply in replies" :key="reply.id" class="thread-reply">
      <Avatar :name="reply.name" :seed="reply.name" size="sm" class="thread-avatar" />
      <div class="thread-reply-body">
        <div class="thread-reply-meta">
          <span>{{ reply.name }}</span>
          <span class="thread-role">{{ reply.role || (reply.name === '你' ? 'boss' : 'leader') }}</span>
          <span v-if="reply.at" class="thread-time">{{ reply.at }}</span>
        </div>
        <div class="thread-reply-text">{{ reply.text }}</div>
        <div v-if="reply.images?.length" class="msg-images">
          <img v-for="src in reply.images" :key="src" :src="src" alt="附件图片" />
        </div>
      </div>
    </div>
  </div>
</template>
