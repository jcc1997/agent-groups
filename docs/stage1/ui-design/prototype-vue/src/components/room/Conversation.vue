<script setup lang="ts">
import type { ChatMessage, ComposerPayload } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import { computed } from 'vue'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

const props = defineProps<{
  messages: ChatMessage[]
  draft: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  tokenSources?: ComposerTokenSource[]
  readonly?: boolean
}>()

const participants = computed(() => new Set([...props.messages.map((m) => m.name), '你']).size)
</script>

<template>
  <aside class="conversation" aria-label="讨论">
    <div class="conversation-head"><b>讨论</b><span class="small muted">{{ participants }} 人</span></div>
    <div class="conversation-body">
      <MessageList :messages="props.messages" />
    </div>
    <Composer v-if="!props.readonly" placeholder="说点什么…" :model-value="props.draft" :on-update="props.onUpdate" :on-send="props.onSend" :token-sources="props.tokenSources" />
  </aside>
</template>
