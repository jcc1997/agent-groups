<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import type { ComposerPayload, CoS } from '../types'
import type { LeaderMessage } from '../lib/leaderView'
import type { ReferenceCard } from '../lib/referenceCards'
import { buildPersonRefSource } from '../lib/composerTokens'
import { buildMessageStream } from '../lib/messageStream'
import { projectIdFromUrl } from '../lib/issueRefs'
import { useChatScroll } from '../composables/useChatScroll'
import { useRoomDraft } from '../composables/useRoomDraft'
import { useAgentsStore } from '../stores/agents'
import Avatar from './ui/Avatar.vue'
import Composer from './ui/Composer.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Icon from './ui/Icon.vue'
import MessageBubble from './ui/MessageBubble.vue'
import MessageDateDivider from './ui/MessageDateDivider.vue'
import Tag from './ui/Tag.vue'

const props = defineProps<{
  cos: CoS
  /** Boss room id; scopes the per-room composer draft. */
  roomId?: string
  messages: LeaderMessage[]
  thinking?: boolean
  siteText?: string
  loading?: boolean
  error?: string
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  hasEarlier?: boolean
  hasLater?: boolean
  loadingEarlier?: boolean
  loadingLater?: boolean
  /** First unread seq from this open's newest-page response (0: none). */
  unreadFromSeq?: number
  onLoadEarlier?: () => void
  onLoadLater?: () => void
  onRetry?: () => void
  onRetryMessage?: (localId: string) => void
  onDeleteMessage?: (localId: string) => void
  onSend: (payload: ComposerPayload) => Promise<string | null> | void
  onOpenSettings?: () => void
}>()

const agentsStore = useAgentsStore()
const draftKey = computed(() => props.roomId || `boss-room:${props.cos.id || 'cos'}`)
const {
  draft,
  updateDraftHtml,
  updateDraft: updateDraftState,
  clearDraft,
} = useRoomDraft(() => draftKey.value)
const sendError = ref('')
const composerRef = ref<{ insertReference?: (card: ReferenceCard) => void } | null>(null)
function quoteReference(card: ReferenceCard): void {
  composerRef.value?.insertReference?.(card)
}

const stopped = computed(() => props.cos.status === 'stopped')

const bossSkillIds = computed(() =>
  props.cos.skills.length ? props.cos.skills : ['__none__'],
)

const visibleMessages = computed(() =>
  (props.messages ?? []).filter((message) => (message as LeaderMessage).kind !== 'decision'),
)

const streamEntries = computed(() => buildMessageStream(visibleMessages.value))
const streamEntryById = computed(
  () => new Map(streamEntries.value.map((entry) => [entry.message.id, entry])),
)
function streamEntryOf(message: LeaderMessage) {
  return streamEntryById.value.get(message.id)
}

const bodyRef = ref<HTMLElement | null>(null)
const {
  atBottom,
  pendingNew,
  hasNewMessages,
  scrollToBottom,
  onScroll,
  syncScrollPosition,
  resetToBottom,
} = useChatScroll({
  el: bodyRef,
  count: () => visibleMessages.value.length,
  lastId: () => visibleMessages.value.at(-1)?.id,
  hasEarlier: () => Boolean(props.hasEarlier),
  loadingEarlier: () => Boolean(props.loadingEarlier),
  loadEarlier: () => props.onLoadEarlier?.(),
})

/** First visible message at/after unreadFromSeq: the divider sits above it. */
const firstUnreadId = computed(() => {
  const from = props.unreadFromSeq ?? 0
  if (from <= 0) return ''
  const found = visibleMessages.value.find((message) => (message.seq ?? 0) >= from && (message.seq ?? 0) > 0)
  return found?.id ?? ''
})

let anchoredUnreadKey = ''
async function scrollToFirstUnread(): Promise<void> {
  const from = props.unreadFromSeq ?? 0
  if (from <= 0) {
    anchoredUnreadKey = ''
    return
  }
  const id = firstUnreadId.value
  if (!id) return
  const key = `${props.roomId || props.cos.id}:${from}:${id}`
  if (anchoredUnreadKey === key) return
  await nextTick()
  await nextTick()
  const node = bodyRef.value
  if (!node) return
  const target =
    (node.querySelector('[data-testid="new-messages-divider"]') as HTMLElement | null) ??
    (node.querySelector(`[data-message-id="${id}"]`) as HTMLElement | null)
  if (!target) return
  anchoredUnreadKey = key
  if (typeof target.scrollIntoView === 'function') {
    target.scrollIntoView({ block: 'start' })
  } else {
    node.scrollTop = Math.max(0, target.offsetTop - 8)
  }
  // Keep the reader's "not at bottom" state in sync after the jump without
  // firing the near-top earlier-page request.
  syncScrollPosition()
}

function onNewMessagesClick(): void {
  scrollToBottom()
  if (props.hasLater && !props.loadingLater) props.onLoadLater?.()
}

watch(
  [() => visibleMessages.value.length, () => props.unreadFromSeq, firstUnreadId, () => props.roomId],
  () => {
    void scrollToFirstUnread()
  },
  { immediate: true, flush: 'post' },
)

watch(
  () => props.roomId,
  () => {
    anchoredUnreadKey = ''
  },
)

onMounted(() => {
  void scrollToFirstUnread()
})

// Boss room has no @CoS mention: `#` references a team member as plain text.
const composerTokenSources = computed(() => [
  buildPersonRefSource(agentsStore.agents, { excludeIds: [props.cos.id, 'boss'] }),
])

async function send(payload: ComposerPayload): Promise<string | null> {
  if (
    !payload.text.trim() &&
    !payload.images.length &&
    !payload.imageRefs?.length &&
    !payload.reference
  ) {
    return '消息不能为空。'
  }
  sendError.value = ''
  const result = await Promise.resolve(props.onSend(payload))
  if (result) {
    // Pre-send failure (validation/upload): keep the composer content and draft
    // so the user can retry. A failure after the message entered the room is
    // reported as null below so the composer clears instead.
    sendError.value = `发送失败：${result}`
    updateDraftHtml(payload.html || payload.text)
    return result
  }
  clearDraft()
  scrollToBottom()
  return null
}

watch(
  () => props.cos.id,
  () => {
    sendError.value = ''
    resetToBottom()
  },
)

watch(
  () => props.thinking,
  (value) => {
    // The typing row sits at the bottom: keep it visible only when the reader
    // is already there, never while they are reading older messages.
    if (value && atBottom.value) scrollToBottom()
  },
)
</script>

<template>
  <section class="boss-room" data-testid="boss-room" aria-label="Boss room：和 CoS 的对话">
    <header class="boss-room-head">
      <div class="boss-room-title">
        <h2>{{ props.cos.name }}</h2>
        <Tag>CoS</Tag>
      </div>
      <div class="boss-room-site mono">
        <Icon name="site" :size="12" />
        <span>{{ props.siteText || 'site: boss room' }}</span>
      </div>
    </header>

    <div ref="bodyRef" class="boss-room-body" @scroll.passive="onScroll">
      <div class="boss-room-inner">
        <ErrorBanner
          v-if="props.error"
          :message="props.error"
          :on-retry="props.onRetry"
          test-id="boss-room-error"
        />
        <div v-if="props.loading && !visibleMessages.length" class="boss-room-loading" aria-hidden="true">
          <span class="skeleton-line"></span>
          <span class="skeleton-line short"></span>
        </div>
        <p v-else-if="!visibleMessages.length && !props.error" class="boss-room-empty">还没有消息。</p>
        <button
          v-if="props.hasEarlier"
          type="button"
          class="boss-load-earlier"
          data-testid="load-earlier"
          :disabled="props.loadingEarlier"
          @click="props.onLoadEarlier?.()"
        >{{ props.loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
        <div class="timeline boss-timeline">
          <template v-for="message in visibleMessages" :key="message.id">
            <MessageDateDivider
              v-if="streamEntryOf(message)?.dateLabel"
              :label="streamEntryOf(message)?.dateLabel || ''"
            />
            <div
              v-if="firstUnreadId === message.id"
              class="new-messages-divider"
              data-testid="new-messages-divider"
              role="separator"
            >新消息</div>
            <MessageBubble
              :id="'msg-' + message.id"
              :message-id="message.id"
              :room-id="props.roomId"
              :requests="message.requests"
              :decisions="message.decisions"
              :name="message.name"
              :seed="message.from === 'boss' ? '你' : message.from === 'cos' ? 'cos' : message.name"
              :role="message.from === 'boss' ? 'Boss' : message.from === 'cos' ? 'CoS' : ''"
              :boss-authored="message.bossAuthored"
              :text="message.text"
              :content="message.content"
              :html="message.html"
              :images="message.images"
              :mentions="message.mentions"
              :issue-project-id="projectIdFromUrl(message.viewUrl)"
              :reference="message.reference"
              :on-ref-quote="quoteReference"
              :tone="message.from === 'boss' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
              :at="message.at"
              :ts="message.ts"
              :is-latest="streamEntryOf(message)?.isLatest ?? false"
              :show-header="streamEntryOf(message)?.showHeader ?? true"
              :group-id="streamEntryOf(message)?.groupId ?? message.id"
              :pending="message.pending"
            />
            <div v-if="message.failed" class="boss-msg-fail" role="alert">
              <span>发送失败{{ message.errorText ? `：${message.errorText}` : '' }}</span>
              <button
                type="button"
                class="boss-msg-retry"
                data-testid="message-retry"
                @click="props.onRetryMessage?.(message.id)"
              >重发</button>
              <button
                type="button"
                class="boss-msg-retry"
                data-testid="message-delete"
                @click="props.onDeleteMessage?.(message.id)"
              >删除</button>
            </div>
          </template>
          <div v-if="props.thinking" class="cos-typing" role="status" aria-live="polite">
            <Avatar :name="props.cos.name" seed="cos" size="lg" />
            <span><b>{{ props.cos.name }}</b> 正在整理…</span>
          </div>
        </div>
        <button
          v-if="props.hasLater"
          type="button"
          class="boss-load-later"
          data-testid="load-later"
          :disabled="props.loadingLater"
          @click="props.onLoadLater?.()"
        >{{ props.loadingLater ? '加载中…' : '加载更多消息' }}</button>
      </div>
      <button
        v-if="hasNewMessages"
        type="button"
        class="new-messages-pill"
        data-testid="new-messages"
        @click="onNewMessagesClick"
      >{{ pendingNew }} 条新消息 ↓</button>
    </div>

    <div class="boss-room-composer">
      <div class="boss-room-inner">
        <p v-if="sendError" class="boss-send-error" role="alert">{{ sendError }}</p>
        <Composer
          v-if="!stopped"
          ref="composerRef"
          input-label="给 CoS 发消息"
          placeholder="对 CoS 说点什么…"
          allow-images
          :model-value="draft.html"
          :initial-images="draft.images"
          :initial-reference="draft.reference"
          :draft-key="draftKey"
          :on-update="updateDraftHtml"
          :on-draft-change="updateDraftState"
          :on-send="send"
          :token-sources="composerTokenSources"
          :skill-ids="bossSkillIds"
          :skill-options="props.skillOptions"
        />
        <div v-else class="boss-room-stopped" role="status">
          CoS 已停止。去
          <a
            href="/settings/cos"
            @click.prevent="props.onOpenSettings?.()"
          >设置 → CoS</a>
          启动后再发消息。
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.new-messages-divider {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: var(--space-2) 0;
  color: var(--copper);
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: .04em;
}
.new-messages-divider::before,
.new-messages-divider::after {
  content: '';
  flex: 1;
  height: 1px;
  background: var(--hair-strong);
}
.boss-load-later {
  display: block;
  margin: var(--space-2) auto 0;
  border: 1px solid var(--hair-strong);
  border-radius: 999px;
  background: transparent;
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.6;
  padding: var(--space-0-5) var(--space-2-5);
  cursor: pointer;
}
.boss-load-later:hover:not(:disabled) { border-color: var(--ink-2); color: var(--ink); }
.boss-load-later:disabled { opacity: .5; cursor: default; }
.boss-room-loading { display: grid; gap: var(--space-2); padding: var(--space-4) 0; }
.boss-room-empty { margin: var(--space-6) 0; font-size: 11px; color: var(--muted); }
.boss-load-earlier {
  display: block;
  margin: 0 auto var(--space-3);
  border: 1px solid var(--hair-strong);
  border-radius: 999px;
  background: transparent;
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.6;
  padding: var(--space-0-5) var(--space-2-5);
  cursor: pointer;
}
.boss-load-earlier:hover:not(:disabled) { border-color: var(--ink-2); color: var(--ink); }
.boss-load-earlier:disabled { opacity: .5; cursor: default; }
.boss-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: var(--space-1) 0 var(--space-2) 44px;
  font-size: 10.5px;
  color: var(--red);
}
.boss-msg-retry {
  border: 1px solid currentColor;
  border-radius: 4px;
  background: none;
  color: inherit;
  font-size: 10px;
  line-height: 1.5;
  padding: 0 var(--space-1-5);
  cursor: pointer;
}
.boss-send-error { margin: 0 0 var(--space-1-5); font-size: 11px; color: var(--red); line-height: 1.5; }
</style>
