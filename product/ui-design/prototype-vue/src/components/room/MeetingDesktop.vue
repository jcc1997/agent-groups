<script setup lang="ts">
import type { ChatMessage, ComposerPayload } from '../../types'
import BoardContent from './BoardContent.vue'
import Conversation from './Conversation.vue'

defineProps<{
  pageId: string
  onPageChange: (id: string) => void
  messages: ChatMessage[]
  draft: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
}>()
</script>

<template>
  <div class="meeting-desktop">
    <BoardContent :page-id="pageId" :on-page-change="onPageChange" />
    <Conversation :messages="messages" :draft="draft" :on-update="onUpdate" :on-send="onSend" />
  </div>
</template>
