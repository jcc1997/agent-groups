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
      :seed="message.seed ?? (message.from === 'secretary' ? 'secretary' : message.name)"
      :text="message.text"
      :html="message.html"
      :images="message.images"
      :replies="message.replies"
      :at="message.at"
      :role="message.from === 'boss' || message.name === '你' ? 'Boss' : message.from === 'secretary' ? 'Secretary' : ''"
      :tone="message.from === 'boss' || message.name === '你' ? 'boss' : message.from === 'secretary' ? 'secretary' : 'leader'"
    />
  </div>
</template>
