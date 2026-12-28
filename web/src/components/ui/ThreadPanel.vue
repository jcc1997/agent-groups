<script setup lang="ts">
import { computed } from 'vue'
import type { ComposerPayload, ComposerToken, Message, ThreadReply } from '../../types'
import type { ComposerTokenSource } from '../../lib/composerTokens'
import type { RoomDraft } from '../../lib/drafts'
import { orderThreadReplies } from '../../lib/threadSummary'
import Icon from '../Icon.vue'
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
  root?: RootMessage
  replies: ThreadReply[]
  /** Agent ids mentioned by the root message. */
  mentions?: readonly string[]
  /** Explicit project context for `#11` issue references (omitted = plain text). */
  issueProjectId?: string
  /** Deep-linked thread id that is not in the currently loaded messages. */
  missingThreadId?: string
  /** Reply id from a `?thread=` deep link to scroll to and highlight. */
  focusReplyId?: string
  /** Parent computed narrow/fullscreen layout state. */
  fullscreen?: boolean
  /** Explicit override for module 7 (CoS Chat expanded); default false. */
  forceFull?: boolean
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
const isFullscreen = computed(() => Boolean(props.fullscreen || props.forceFull))
const rootSeed = computed(() => {
  const root = props.root
  if (!root) return ''
  if (root.seed !== undefined) return root.seed
  if (root.from === 'boss') return '你'
  if (root.from === 'cos') return 'cos'
  return root.name
})
const rootRole = computed(() => {
  const root = props.root
  if (!root) return ''
  if (root.role) return root.role
  if (root.from === 'boss') return 'Boss'
  if (root.from === 'cos') return 'CoS'
  return ''
})
const rootAt = computed(() => props.root?.at || '')
</script>

<template>
  <aside
    class="thread-panel"
    :class="{ 'thread-panel--fullscreen': isFullscreen }"
    data-testid="thread-panel"
    :data-thread-root="props.root?.id ?? ''"
    :data-thread-missing="props.missingThreadId || undefined"
    :data-fullscreen="isFullscreen ? 'true' : undefined"
    aria-label="thread"
  >
    <header class="thread-panel-head">
      <button
        v-if="isFullscreen"
        type="button"
        class="thread-panel-back"
        data-testid="thread-back"
        aria-label="返回对话"
        @click="props.onClose"
      >
        <Icon name="arrow-left" :size="15" />
        <span>返回</span>
      </button>
      <button
        type="button"
        class="thread-panel-close"
        data-testid="thread-panel-close"
        aria-label="关闭 thread"
        title="关闭 thread"
        @click="props.onClose"
      >
        <Icon name="close" :size="16" />
      </button>
    </header>

    <div class="thread-panel-body">
      <div
        v-if="!props.root && props.missingThreadId"
        class="thread-panel-missing"
        data-testid="thread-missing"
        role="status"
      >
        <p class="thread-panel-missing-title">这条消息还没加载</p>
        <p class="thread-panel-missing-hint">
          这条 thread 对应的消息不在当前已加载的消息里，可能在更早的历史中。加载更早的消息后再试，或先返回对话。
        </p>
        <button
          type="button"
          class="btn btn-sm thread-panel-missing-close"
          data-testid="thread-missing-close"
          @click="props.onClose"
        >返回对话</button>
      </div>

      <template v-else-if="props.root">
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
              <span v-if="props.root.bossAuthored" class="boss-authored-badge" data-testid="boss-authored-badge">Boss</span>
              <span v-if="rootRole" class="thread-root-role">{{ rootRole }}</span>
              <span v-if="rootAt" class="thread-root-time msg-time">{{ rootAt }}</span>
            </div>
            <MessageContent
              :content="props.root.content"
              :text="props.root.text"
              :images="props.root.images"
              :mentions="props.mentions"
              :issue-project-id="props.issueProjectId"
              :message-id="props.root.id"
              :room-id="props.roomId"
              :requests="props.root.requests"
              :decisions="props.root.decisions"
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
          :room-id="props.roomId"
          :issue-project-id="props.issueProjectId"
          :focus-reply-id="props.focusReplyId"
          :on-retry="props.onRetryReply"
          :on-delete="props.onDeleteReply"
        />
        <p v-else class="thread-panel-empty" data-testid="thread-empty">还没有回复。</p>
        <WorkingIndicator v-if="props.roomId" :room-id="props.roomId" />
      </template>
    </div>

    <div v-if="props.root" class="thread-panel-composer">
      <Composer
        :key="props.root.id"
        allow-images
        borderless
        :model-value="props.draft.html"
        :initial-images="props.draft.images"
        :initial-reference="props.draft.reference"
        :draft-key="props.draftKey"
        placeholder="回复…"
        input-label="回复线程"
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
