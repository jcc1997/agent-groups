<script setup lang="ts">
import { ref } from 'vue'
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
}>()

const chatOpen = ref(false)
</script>

<template>
  <div class="meeting-medium" :class="{ 'chat-open': chatOpen }">
    <BoardContent :page-id="props.pageId" :on-page-change="props.onPageChange" />

    <div v-if="chatOpen" class="medium-chat" aria-live="polite">
      <div class="medium-chat-head"><b>讨论</b><button type="button" @click="chatOpen = false">收起</button></div>
      <div class="medium-chat-body"><MessageList :messages="props.messages" /></div>
    </div>

    <div class="medium-composer" @focusin="chatOpen = true" @click="chatOpen = true">
      <Composer placeholder="说点什么…" :model-value="props.draft" :on-update="props.onUpdate" :on-send="props.onSend" />
    </div>
  </div>
</template>
