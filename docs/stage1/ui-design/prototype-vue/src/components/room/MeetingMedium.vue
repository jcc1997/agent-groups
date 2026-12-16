<script setup lang="ts">
import type { ChatMessage, ComposerPayload } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import BoardContent from './BoardContent.vue'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

const props = defineProps<{
  pageId: string
  onPageChange: (id: string) => void
  messages: ChatMessage[]
  draft: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  chatOpen: boolean
  onChatOpenChange: (value: boolean) => void
  tokenSources?: ComposerTokenSource[]
  skillIds?: string[]
  readonly?: boolean
}>()
</script>

<template>
  <div class="meeting-medium" :class="{ 'chat-open': chatOpen }">
    <BoardContent :page-id="props.pageId" :on-page-change="props.onPageChange" :readonly="props.readonly" />

    <div class="medium-panel" :class="{ 'is-open': props.chatOpen || props.readonly }" @focusin="!props.readonly && props.onChatOpenChange(true)" @click="!props.readonly && props.onChatOpenChange(true)">
      <div v-if="props.chatOpen || props.readonly" class="medium-chat-body" aria-live="polite">
        <MessageList :messages="props.messages" />
      </div>
      <div v-if="!props.readonly" class="medium-composer">
        <Composer placeholder="说点什么…" :model-value="props.draft" :on-update="props.onUpdate" :on-send="props.onSend" :token-sources="props.tokenSources" :skill-ids="props.skillIds" />
      </div>
    </div>
  </div>
</template>
