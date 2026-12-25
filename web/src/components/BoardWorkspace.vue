<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useViewport } from '../composables/useViewport'
import { buildBoardTokenSources } from '../lib/boardView'
import type { ComposerTokenSource } from '../lib/composerTokens'
import type { ReferenceCard } from '../lib/referenceCards'
import type { ChatImage } from '../lib/chatImages'
import type { RoomDraft } from '../lib/drafts'
import type { Board } from '../api/types'
import type { BoardViewKind, ChatMessage, ComposerPayload } from '../types'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import MessageList from './room/MessageList.vue'
import BoardContent from './room/BoardContent.vue'
import MeetingDesktop from './room/MeetingDesktop.vue'
import MeetingMedium from './room/MeetingMedium.vue'
import MeetingMobile from './room/MeetingMobile.vue'
import WorkingIndicator from './room/WorkingIndicator.vue'

/**
 * Meeting workspace: read-only issue board + discussion (Stage 4 D).
 *
 * Reuse contract:
 * - Meeting room (`MeetingRoomPage`) passes the real meeting context: linked
 *   `issueId`, the mapped timeline (`messages`), draft state, send /
 *   retry callbacks, mention + skill candidates.
 * - F's project issue view can reuse the board read-only either as
 *   `<BoardContent :issue-id="issueId" :title="reqTitle" />` or as
 *   `<BoardWorkspace :issue-id="issueId" :board-title="reqTitle" :chat="false" />`.
 *   With `chat=false` no meeting timeline/composer is rendered.
 *
 * `discussionOnly=true` hides the board (a meeting without a linked
 * issue is discussion only; no meeting-local board is ever created).
 */
const props = withDefaults(
  defineProps<{
    /** Linked issue id → `GET /api/v1/boards/{issueId}` (never fetched for discussion-only). */
    issueId?: string
    /** Meeting room id (H3: scopes the transient working indicator, never a message). */
    roomId?: string
    /** Board header title (usually the issue title). */
    boardTitle?: string
    /** Mobile panel from the meeting route (`board` | `chat`); desktop and medium show both panes. */
    view?: BoardViewKind
    /** Meeting closed → chat is read-only (composer hidden); the board is always read-only. */
    readonly?: boolean
    /** No linked issue → discussion only (no whiteboard pane). */
    discussionOnly?: boolean
    /** `false` renders the read-only board alone (F's project view reuse). */
    chat?: boolean
    /** View-model timeline mapped from the rooms store / API. */
    messages?: ChatMessage[]
    messagesLoading?: boolean
    messagesError?: string
    onRetryMessages?: () => void
    /** Composer draft (persisted by the page per room). */
    draft?: string
    onUpdateDraft?: (value: string) => void
    /** Restored draft images / reference and the room draft key. */
    draftKey?: string
    initialImages?: ChatImage[]
    initialReference?: ReferenceCard | null
    onDraftChange?: (draft: RoomDraft) => void
    onSend?: (payload: ComposerPayload) => void | string | null | boolean | Promise<void | string | null | boolean>
    /** Mention candidates (items are agent ids; labels are display names). */
    tokenSources?: ComposerTokenSource[]
    /** Selected skill ids for the meeting participants (union) + cos. */
    skillIds?: string[]
    /** Real shared-repo skills for `/` and `/skill` candidates. */
    skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
    onRetrySend?: (localId: string) => void
    onDeleteSend?: (localId: string) => void
    sendError?: string
    /** Older history exists but is not loaded (explicit backfill affordance). */
    hasEarlier?: boolean
    loadingEarlier?: boolean
    onLoadEarlier?: () => void
    /** Optional controlled board page id. */
    pageId?: string
    onPageChange?: (pageId: string) => void
    /** `chat=false` reuse: show the board's own title header (default true; pass false if the host shows it). */
    showBoardHeader?: boolean
  }>(),
  {
    view: 'board',
    readonly: false,
    discussionOnly: false,
    chat: true,
    showBoardHeader: true,
    messages: () => [],
    draft: '',
    initialImages: () => [],
    initialReference: null,
    tokenSources: () => [],
    skillIds: () => [],
    skillOptions: () => [],
  },
)

const { size } = useViewport()
const chatOpen = ref(false)
const boardData = ref<Board | null>(null)
const activeBoardPageId = ref('')

/** Composer handle exposed by Composer / the layout components (`insertReference`). */
interface ComposerHandle {
  insertReference: (card: ReferenceCard) => void
}

/** Discussion-only layout renders its own composer; the three meeting layouts share one ref (v-if branches). */
const discussionComposer = ref<ComposerHandle | null>(null)
const meetingComposer = ref<ComposerHandle | null>(null)

/** Quote an existing reference card back into the active meeting composer. */
function quoteReference(card: ReferenceCard): void {
  const target = props.discussionOnly ? discussionComposer.value : meetingComposer.value
  target?.insertReference(card)
}

const messages = computed<ChatMessage[]>(() => props.messages || [])
const failedMessages = computed(() => messages.value.filter((message) => message.failed))

function onBoardLoaded(board: Board): void {
  boardData.value = board
  if (!board.pages.some((page) => page.pageId === activeBoardPageId.value)) {
    activeBoardPageId.value = board.pages[0]?.pageId || ''
  }
}

function onBoardPageChange(pageId: string): void {
  activeBoardPageId.value = pageId
  props.onPageChange?.(pageId)
}

function updateDraft(value: string): void {
  props.onUpdateDraft?.(value)
}

function send(payload: ComposerPayload): void | string | null | boolean | Promise<void | string | null | boolean> {
  return props.onSend?.(payload)
}

function retrySend(localId: string): void {
  props.onRetrySend?.(localId)
}

watch(
  () => props.issueId,
  () => {
    boardData.value = null
    activeBoardPageId.value = ''
    chatOpen.value = false
  },
)

const pageTokenSources = computed<ComposerTokenSource[]>(() => {
  if (props.discussionOnly || !boardData.value) return []
  return buildBoardTokenSources(boardData.value, activeBoardPageId.value)
})

/** Page-node tokens first (only when a linked issue board is loaded), then mentions. */
const allTokenSources = computed<ComposerTokenSource[]>(() => [
  ...pageTokenSources.value,
  ...(props.tokenSources || []),
])
</script>

<template>
  <!-- F reuse: read-only board only -->
  <div v-if="!props.chat" class="board-workspace board-workspace--solo">
    <BoardContent
      :issue-id="props.issueId"
      :title="props.boardTitle"
      :page-id="props.pageId"
      :show-header="props.showBoardHeader !== false"
      :on-page-change="onBoardPageChange"
      :on-loaded="onBoardLoaded"
    />
  </div>

  <!-- No linked issue: discussion only, no board / no board-node tokens -->
  <div v-else-if="props.discussionOnly" class="meeting-discussion-only" data-testid="meeting-chat" data-discussion-only="true">
    <aside class="conversation" aria-label="讨论">
      <div class="conversation-head"><b>讨论</b></div>
      <div class="conversation-body">
        <ErrorBanner
          v-if="props.messagesError && !props.messages.length"
          message="会议加载失败，请重试。"
          :hint="props.messagesError"
          :retrying="props.messagesLoading"
          :on-retry="props.onRetryMessages"
          test-id="meeting-chat-error"
        />
        <div v-else-if="props.messagesLoading && !messages.length" class="meeting-chat-skeleton" aria-hidden="true">
          <div v-for="n in 3" :key="n" class="meeting-chat-skeleton-row" :class="{ short: n === 2 }">
            <span class="meeting-chat-skeleton-avatar"></span>
            <span class="meeting-chat-skeleton-lines"><span></span><span></span></span>
          </div>
        </div>
        <p v-else-if="!messages.length" class="meeting-chat-empty">还没有讨论消息。</p>
        <MessageList
          v-else
          :messages="messages"
          :has-earlier="props.hasEarlier"
          :loading-earlier="props.loadingEarlier"
          :on-load-earlier="props.onLoadEarlier"
          :on-ref-quote="props.readonly ? undefined : quoteReference"
        />
        <WorkingIndicator v-if="props.roomId" :room-id="props.roomId" />
        <div v-if="failedMessages.length" class="meeting-send-failed" role="alert">
          <p class="meeting-send-failed-title">消息发送失败，请重试。</p>
          <div v-for="item in failedMessages" :key="item.id" class="meeting-send-failed-row">
            <span class="meeting-send-failed-text">{{ item.errorText || '发送失败' }}</span>
            <Button size="sm" data-testid="message-retry" :on-click="() => retrySend(item.id)">重发</Button>
            <Button size="sm" data-testid="message-delete" :on-click="() => props.onDeleteSend?.(item.id)">删除</Button>
          </div>
        </div>
        <p v-if="props.sendError" class="meeting-send-error" role="alert">{{ props.sendError }}</p>
      </div>
      <Composer
        v-if="!props.readonly"
        ref="discussionComposer"
        placeholder="说点什么…"
        :model-value="props.draft || ''"
        :initial-images="props.initialImages"
        :initial-reference="props.initialReference"
        :draft-key="props.draftKey"
        :on-update="updateDraft"
        :on-draft-change="props.onDraftChange"
        :on-send="send"
        :token-sources="allTokenSources"
        :skill-ids="props.skillIds"
        :skill-options="props.skillOptions"
      />
    </aside>
  </div>

  <MeetingDesktop
    v-else-if="size === 'large'"
    ref="meetingComposer"
    :issue-id="props.issueId"
    :board-title="props.boardTitle"
    :room-id="props.roomId"
    :messages="messages"
    :messages-loading="props.messagesLoading"
    :messages-error="props.messagesError"
    :on-retry-messages="props.onRetryMessages"
    :draft="props.draft || ''"
    :initial-images="props.initialImages"
    :initial-reference="props.initialReference"
    :draft-key="props.draftKey"
    :on-update="updateDraft"
    :on-draft-change="props.onDraftChange"
    :on-send="send"
    :token-sources="allTokenSources"
    :skill-ids="props.skillIds"
    :skill-options="props.skillOptions"
    :readonly="props.readonly"
    :has-earlier="props.hasEarlier"
    :loading-earlier="props.loadingEarlier"
    :on-load-earlier="props.onLoadEarlier"
    :on-retry-send="retrySend"
    :on-delete-send="props.onDeleteSend"
    :on-ref-quote="props.readonly ? undefined : quoteReference"
    :send-error="props.sendError"
    :on-board-loaded="onBoardLoaded"
    :on-board-page-change="onBoardPageChange"
  />

  <MeetingMedium
    v-else-if="size === 'medium'"
    ref="meetingComposer"
    :issue-id="props.issueId"
    :board-title="props.boardTitle"
    :room-id="props.roomId"
    :messages="messages"
    :messages-loading="props.messagesLoading"
    :messages-error="props.messagesError"
    :on-retry-messages="props.onRetryMessages"
    :draft="props.draft || ''"
    :initial-images="props.initialImages"
    :initial-reference="props.initialReference"
    :draft-key="props.draftKey"
    :on-update="updateDraft"
    :on-draft-change="props.onDraftChange"
    :on-send="send"
    :token-sources="allTokenSources"
    :skill-ids="props.skillIds"
    :skill-options="props.skillOptions"
    :readonly="props.readonly"
    :chat-open="chatOpen"
    :on-chat-open-change="(value: boolean) => (chatOpen = value)"
    :has-earlier="props.hasEarlier"
    :loading-earlier="props.loadingEarlier"
    :on-load-earlier="props.onLoadEarlier"
    :on-retry-send="retrySend"
    :on-delete-send="props.onDeleteSend"
    :on-ref-quote="props.readonly ? undefined : quoteReference"
    :send-error="props.sendError"
    :on-board-loaded="onBoardLoaded"
    :on-board-page-change="onBoardPageChange"
  />

  <MeetingMobile
    v-else
    ref="meetingComposer"
    :view="props.view || 'board'"
    :issue-id="props.issueId"
    :board-title="props.boardTitle"
    :room-id="props.roomId"
    :messages="messages"
    :messages-loading="props.messagesLoading"
    :messages-error="props.messagesError"
    :on-retry-messages="props.onRetryMessages"
    :draft="props.draft || ''"
    :initial-images="props.initialImages"
    :initial-reference="props.initialReference"
    :draft-key="props.draftKey"
    :on-update="updateDraft"
    :on-draft-change="props.onDraftChange"
    :on-send="send"
    :token-sources="allTokenSources"
    :skill-ids="props.skillIds"
    :skill-options="props.skillOptions"
    :readonly="props.readonly"
    :has-earlier="props.hasEarlier"
    :loading-earlier="props.loadingEarlier"
    :on-load-earlier="props.onLoadEarlier"
    :on-retry-send="retrySend"
    :on-delete-send="props.onDeleteSend"
    :on-ref-quote="props.readonly ? undefined : quoteReference"
    :send-error="props.sendError"
    :on-board-loaded="onBoardLoaded"
    :on-board-page-change="onBoardPageChange"
  />
</template>

<style scoped>
.board-workspace--solo {
  display: block;
  min-width: 0;
}
.meeting-chat-skeleton {
  display: grid;
  gap: var(--space-3-5);
  padding: var(--space-1) 0;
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
  padding: var(--space-3) 0;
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
