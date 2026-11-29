<script setup lang="ts">
import BoardContent from './BoardContent.vue'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

const props = defineProps<{
  pageId: string
  onPageChange: (id: string) => void
  messages: { id: string; name: string; text: string }[]
  draft: string
  onUpdate: (value: string) => void
  onSend: () => void
  chatOpen: boolean
  onChatOpenChange: (value: boolean) => void
}>()
</script>

<template>
  <div class="meeting-medium" :class="{ 'chat-open': chatOpen }">
    <BoardContent :page-id="props.pageId" :on-page-change="props.onPageChange" />

    <div class="medium-panel" :class="{ 'is-open': props.chatOpen }" @focusin="props.onChatOpenChange(true)" @click="props.onChatOpenChange(true)">
      <div v-if="props.chatOpen" class="medium-chat-body" aria-live="polite">
        <MessageList :messages="props.messages" />
      </div>
      <div class="medium-composer">
        <Composer placeholder="说点什么…" :model-value="props.draft" :on-update="props.onUpdate" :on-send="props.onSend" />
      </div>
    </div>
  </div>
</template>
