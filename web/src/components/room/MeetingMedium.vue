<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Board } from '../../api/types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import type { ReferenceCard } from '../../lib/referenceCards'
import type { ChatImage } from '../../lib/chatImages'
import type { RoomDraft } from '../../lib/drafts'
import type { ChatMessage, ComposerPayload } from '../../types'
import BoardContent from './BoardContent.vue'
import Button from '../ui/Button.vue'
import Composer from '../ui/Composer.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import MessageList from './MessageList.vue'
import WorkingIndicator from './WorkingIndicator.vue'

/**
 * Medium (721–1199) meeting workspace: board fills the room and the
 * discussion is a floating panel docked at the bottom centre; focusing or
 * clicking the composer opens the message history inside the same panel.
 */
const props = defineProps<{
  issueId?: string
  boardTitle?: string
  roomId?: string
  messages: ChatMessage[]
  messagesLoading?: boolean
  messagesError?: string
  onRetryMessages?: () => void
  draft: string
  initialImages?: ChatImage[]
  initialReference?: ReferenceCard | null
  draftKey?: string
  onUpdate: (value: string) => void
  onDraftChange?: (draft: RoomDraft) => void
  onSend: (payload: ComposerPayload) => void | string | null | boolean | Promise<void | string | null | boolean>
  tokenSources?: ComposerTokenSource[]
  skillIds?: string[]
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  chatOpen: boolean
  onChatOpenChange: (value: boolean) => void
  readonly?: boolean
  hasEarlier?: boolean
  loadingEarlier?: boolean
  onLoadEarlier?: () => void
  onRetrySend?: (localId: string) => void
  onDeleteSend?: (localId: string) => void
  sendError?: string
  /** Quote an existing reference card back into this layout's composer. */
  onRefQuote?: (card: ReferenceCard) => void
  onBoardLoaded?: (board: Board) => void
  onBoardPageChange?: (pageId: string) => void
}>()

const failedMessages = computed(() => props.messages.filter((message) => message.failed))
const composer = ref<InstanceType<typeof Composer> | null>(null)
defineExpose({
  insertReference: (card: ReferenceCard) => composer.value?.insertReference(card),
})

function openChat(): void {
  if (props.readonly) return
  if (!props.chatOpen) props.onChatOpenChange(true)
}
</script>

<template>
  <div class="meeting-medium" :class="{ 'chat-open': props.chatOpen }">
    <BoardContent
      test-id="meeting-board"
      :issue-id="props.issueId"
      :title="props.boardTitle"
      :readonly="props.readonly"
      :on-loaded="props.onBoardLoaded"
      :on-page-change="props.onBoardPageChange"
    />

    <div
      class="medium-panel"
      :class="{ 'is-open': props.chatOpen || props.readonly }"
      data-testid="meeting-chat"
      @focusin="openChat"
      @click="openChat"
    >
      <div v-if="props.chatOpen || props.readonly" class="medium-chat-body" aria-live="polite">
        <ErrorBanner
          v-if="props.messagesError && !props.messages.length"
          message="会议加载失败，请重试。"
          :hint="props.messagesError"
          :retrying="props.messagesLoading"
          :on-retry="props.onRetryMessages"
          test-id="meeting-chat-error"
        />
        <div v-else-if="props.messagesLoading && !props.messages.length" class="meeting-chat-skeleton" aria-hidden="true">
          <div v-for="n in 2" :key="n" class="meeting-chat-skeleton-row" :class="{ short: n === 2 }">
            <span class="meeting-chat-skeleton-avatar"></span>
            <span class="meeting-chat-skeleton-lines"><span></span><span></span></span>
          </div>
        </div>
        <p v-else-if="!props.messages.length" class="meeting-chat-empty">还没有讨论消息。</p>
        <MessageList
          v-else
          :messages="props.messages"
          :room-id="props.roomId"
          :has-earlier="props.hasEarlier"
          :loading-earlier="props.loadingEarlier"
          :on-load-earlier="props.onLoadEarlier"
          :on-ref-quote="props.onRefQuote"
        />
        <WorkingIndicator v-if="props.roomId" :room-id="props.roomId" />

        <div v-if="failedMessages.length" class="meeting-send-failed" role="alert">
          <p class="meeting-send-failed-title">消息发送失败，请重试。</p>
          <div v-for="item in failedMessages" :key="item.id" class="meeting-send-failed-row">
            <span class="meeting-send-failed-text">{{ item.errorText || '发送失败' }}</span>
            <Button size="sm" data-testid="message-retry" :on-click="() => props.onRetrySend?.(item.id)">重发</Button>
            <Button size="sm" data-testid="message-delete" :on-click="() => props.onDeleteSend?.(item.id)">删除</Button>
          </div>
        </div>
        <p v-if="props.sendError" class="meeting-send-error" role="alert">{{ props.sendError }}</p>
      </div>

      <div v-if="!props.readonly" class="medium-composer">
        <Composer
          ref="composer"
          placeholder="说点什么…"
          allow-images
          :model-value="props.draft"
          :initial-images="props.initialImages"
          :initial-reference="props.initialReference"
          :draft-key="props.draftKey"
          :on-update="props.onUpdate"
          :on-draft-change="props.onDraftChange"
          :on-send="props.onSend"
          :token-sources="props.tokenSources"
          :skill-ids="props.skillIds"
          :skill-options="props.skillOptions"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.meeting-chat-skeleton {
  display: grid;
  gap: var(--space-3);
}
.meeting-chat-skeleton-row {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2-5);
}
.meeting-chat-skeleton-avatar {
  flex: 0 0 auto;
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: var(--sheet-2);
  animation: meeting-chat-pulse 1.3s ease-in-out infinite;
}
.meeting-chat-skeleton-lines {
  display: grid;
  gap: var(--space-1-5);
  flex: 1;
  max-width: 72%;
}
.meeting-chat-skeleton-lines > span {
  display: block;
  height: 12px;
  border-radius: 5px;
  background: var(--sheet-2);
  animation: meeting-chat-pulse 1.3s ease-in-out infinite;
}
.meeting-chat-skeleton-row.short .meeting-chat-skeleton-lines > span:last-child {
  width: 58%;
}
.meeting-chat-skeleton-row.short .meeting-chat-skeleton-lines > span:first-child {
  width: 84%;
}
.meeting-chat-empty {
  margin: 0;
  padding: var(--space-2) 0;
  font-size: 11px;
  line-height: 1.6;
  color: var(--muted);
}
.meeting-send-failed {
  margin-top: var(--space-3);
  padding: var(--space-2) var(--space-2-5);
  border: 1px solid var(--hair);
  border-radius: 8px;
  background: var(--sheet-2);
}
.meeting-send-failed-title {
  margin: 0 0 var(--space-1-5);
  font-size: 11px;
  color: var(--red);
}
.meeting-send-failed-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}
.meeting-send-failed-row + .meeting-send-failed-row {
  margin-top: var(--space-1-5);
}
.meeting-send-failed-text {
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: 10.5px;
  line-height: 1.5;
  color: var(--muted);
}
.meeting-send-error {
  margin: var(--space-2) 0 0;
  font-size: 11px;
  line-height: 1.5;
  color: var(--red);
}
@keyframes meeting-chat-pulse {
  0%,
  100% {
    opacity: 0.55;
  }
  50% {
    opacity: 1;
  }
}
@media (prefers-reduced-motion: reduce) {
  .meeting-chat-skeleton-avatar,
  .meeting-chat-skeleton-lines > span {
    animation: none;
  }
}
</style>
