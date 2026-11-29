<script setup lang="ts">
import BoardContent from './BoardContent.vue'
import Conversation from './Conversation.vue'

defineProps<{
  pageId: string
  onPageChange: (id: string) => void
  messages: { id: string; name: string; text: string }[]
  draft: string
  onUpdate: (value: string) => void
  onSend: () => void
}>()
</script>

<template>
  <div class="meeting-desktop">
    <BoardContent :page-id="pageId" :on-page-change="onPageChange" />
    <Conversation :messages="messages" :draft="draft" :on-update="onUpdate" :on-send="onSend" />
  </div>
</template>
