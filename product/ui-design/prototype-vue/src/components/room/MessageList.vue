<script setup lang="ts">
import MessageBubble from '../ui/MessageBubble.vue'

defineProps<{
  messages: { id: string; name: string; text: string }[]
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
      :role="message.name === '你' ? 'boss' : 'leader'"
      :tone="message.name === '你' ? 'boss' : 'leader'"
    />
  </div>
</template>
