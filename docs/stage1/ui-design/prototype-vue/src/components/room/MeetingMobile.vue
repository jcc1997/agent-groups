<script setup lang="ts">
import type { ChatMessage, ComposerPayload } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import BoardContent from './BoardContent.vue'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

const props = defineProps<{
  view: 'board' | 'chat'
  pageId: string
  onPageChange: (id: string) => void
  messages: ChatMessage[]
  draft: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  tokenSources?: ComposerTokenSource[]
  skillIds?: string[]
  readonly?: boolean
}>()
</script>

<template>
  <div class="meeting-mobile" :class="{ 'is-chat': view === 'chat' }">
    <BoardContent v-if="view === 'board'" :page-id="pageId" :on-page-change="onPageChange" :readonly="readonly" />
    <div v-else class="mobile-chat-view">
      <MessageList :messages="messages" />
    </div>
    <div v-if="!props.readonly" class="mobile-meeting-composer">
      <Composer placeholder="说点什么…" :model-value="draft" :on-update="onUpdate" :on-send="onSend" :token-sources="tokenSources" :skill-ids="props.skillIds" />
    </div>
  </div>
</template>
