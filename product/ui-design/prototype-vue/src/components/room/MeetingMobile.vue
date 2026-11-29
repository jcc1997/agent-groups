<script setup lang="ts">
import BoardContent from './BoardContent.vue'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

defineProps<{
  view: 'board' | 'chat'
  pageId: string
  onPageChange: (id: string) => void
  messages: { id: string; name: string; text: string }[]
  draft: string
  onUpdate: (value: string) => void
  onSend: () => void
}>()
</script>

<template>
  <div class="meeting-mobile" :class="{ 'is-chat': view === 'chat' }">
    <BoardContent v-if="view === 'board'" :page-id="pageId" :on-page-change="onPageChange" />
    <div v-else class="mobile-chat-view">
      <div class="conversation-head"><b>讨论</b></div>
      <MessageList :messages="messages" />
    </div>
    <div class="mobile-meeting-composer">
      <Composer placeholder="说点什么…" :model-value="draft" :on-update="onUpdate" :on-send="onSend" />
    </div>
  </div>
</template>
