<script setup lang="ts">
import MessageBubble from '../ui/MessageBubble.vue'
import type { ChatMessage } from '../../types'

defineProps<{
  messages: ChatMessage[]
}>()
</script>

<template>
  <div class="timeline meeting-timeline">
    <MessageBubble
      v-for="message in messages"
      :key="message.id"
      :name="message.name"
      :seed="message.name"
      :text="message.text"
      :html="message.html"
      :images="message.images"
      :replies="message.replies"
      :at="message.at"
      :role="message.name === '你' ? 'boss' : 'leader'"
      :tone="message.name === '你' ? 'boss' : 'leader'"
    />
  </div>
</template>
