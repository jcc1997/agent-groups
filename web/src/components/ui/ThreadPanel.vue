<script setup lang="ts">
import { computed } from 'vue'
import type { ComposerPayload, ComposerToken, Message, ThreadReply } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import type { RoomDraft } from '../../lib/drafts'
import { orderThreadReplies } from '../../lib/threadSummary'
import WorkingIndicator from '../room/WorkingIndicator.vue'
import Avatar from './Avatar.vue'
import Composer from './Composer.vue'
import MessageContent from './MessageContent.vue'
import MessageThread from './MessageThread.vue'
import ReferenceCard from './ReferenceCard.vue'

type RootMessage = Message & {
  seed?: string | number
  role?: string
  ts?: string
}

const props = defineProps<{
  root: RootMessage
  replies: ThreadReply[]
  roomId?: string
  draft: RoomDraft
  draftKey: string
  tokenSources?: ComposerTokenSource[]
  skillIds?: string[]
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  tokenRequest?: { token: ComposerToken; nonce: number }
  onClose: () => void
  onSend: (
    payload: ComposerPayload,
  ) => void | string | null | boolean | Promise<void | string | null | boolean>
  onUpdateDraftHtml: (html: string) => void
  onUpdateDraftState: (draft: RoomDraft) => void
  onRetryReply?: (localId: string) => void
  onDeleteReply?: (localId: string) => void
}>()

const orderedReplies = computed(() => orderThreadReplies(props.replies ?? []))
const rootSeed = computed(() => {
  if (props.root.seed !== undefined) return props.root.seed
  if (props.root.from === 'boss') return '你'
  if (props.root.from === 'cos') return 'cos'
  return props.root.name
})
const rootRole = computed(() => {
  if (props.root.role) return props.root.role
  if (props.root.from === 'boss') return 'Boss'
  if (props.root.from === 'cos') return 'CoS'
  return ''
})
const rootAt = computed(() => props.root.at || '')
</script>

<template>
  <aside
    class="thread-panel"
    data-testid="thread-panel"
    :data-thread-root="props.root.id"
    aria-label="thread"
  >
    <header class="thread-panel-head">
      <h2 class="thread-panel-title">thread</h2>
      <button
        type="button"
        class="thread-panel-close"
        data-testid="thread-panel-close"
        aria-label="关闭 thread"
        @click="props.onClose"
      >×</button>
    </header>

    <div class="thread-panel-body">
      <article class="thread-root" data-testid="thread-root" :data-message-id="props.root.id">
        <Avatar
          :name="props.root.name"
          :seed="rootSeed"
          size="lg"
          class="thread-root-avatar"
        />
        <div class="thread-root-copy">
          <div class="thread-root-meta msg-meta">
            <span class="thread-root-name">{{ props.root.name }}</span>
            <span v-if="rootRole" class="thread-root-role">{{ rootRole }}</span>
            <span v-if="rootAt" class="thread-root-time msg-time">{{ rootAt }}</span>
          </div>
          <MessageContent
            :content="props.root.content"
            :text="props.root.text"
            :images="props.root.images"
            text-class="thread-root-text msg-text-rich"
            text-test-id="thread-root-text"
          />
          <ReferenceCard v-if="props.root.reference" :reference="props.root.reference" />
          <slot />
        </div>
      </article>

      <div
        v-if="orderedReplies.length"
        class="thread-replies-divider"
        data-testid="thread-replies-divider"
      >{{ orderedReplies.length }} 条回复</div>
      <MessageThread
        v-if="orderedReplies.length"
        :replies="orderedReplies"
        :on-retry="props.onRetryReply"
        :on-delete="props.onDeleteReply"
      />
      <p v-else class="thread-panel-empty" data-testid="thread-empty">还没有回复。</p>
      <WorkingIndicator v-if="props.roomId" :room-id="props.roomId" />
    </div>

    <div class="thread-panel-composer">
      <Composer
        :key="props.root.id"
        allow-images
        :model-value="props.draft.html"
        :initial-images="props.draft.images"
        :initial-reference="props.draft.reference"
        :draft-key="props.draftKey"
        placeholder="回复…"
        send-label="回复"
        :on-update="props.onUpdateDraftHtml"
        :on-draft-change="props.onUpdateDraftState"
        :on-send="props.onSend"
        :token-sources="props.tokenSources"
        :skill-ids="props.skillIds"
        :skill-options="props.skillOptions"
        :token-request="props.tokenRequest"
      />
    </div>
  </aside>
</template>
