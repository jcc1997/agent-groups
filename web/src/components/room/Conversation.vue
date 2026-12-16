<script setup lang="ts">
import type { ChatMessage, ComposerPayload } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import Composer from '../ui/Composer.vue'
import MessageList from './MessageList.vue'

const props = defineProps<{
  messages: ChatMessage[]
  draft: string
  onUpdate: (value: string) => void
  onSend: (payload: ComposerPayload) => void
  tokenSources?: ComposerTokenSource[]
  skillIds?: string[]
  /** Real shared-repo skills for the `/` and `/skill` candidates. */
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  readonly?: boolean
}>()

</script>

<template>
  <aside class="conversation" aria-label="讨论">
    <div class="conversation-head"><b>讨论</b></div>
    <div class="conversation-body">
      <MessageList :messages="props.messages" />
    </div>
    <Composer v-if="!props.readonly" placeholder="说点什么…" :model-value="props.draft" :on-update="props.onUpdate" :on-send="props.onSend" :token-sources="props.tokenSources" :skill-ids="props.skillIds" :skill-options="props.skillOptions" />
  </aside>
</template>
