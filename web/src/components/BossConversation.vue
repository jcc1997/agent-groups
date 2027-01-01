<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { ComposerPayload, CoS } from '../types'
import type { LeaderMessage } from '../lib/leaderView'
import type { ReferenceCard } from '../lib/referenceCards'
import type { PageFlipEntry } from '../stores/pageRouter'
import { listIssues } from '../api/projects'
import type { Issue } from '../api/types'
import {
  buildIssueRefSource,
  buildPersonRefSource,
  issueRefsFromTokens,
} from '../lib/composerTokens'
import { appendQuoteHtml, quoteReferenceCard } from '../lib/chatQuoteDraft'
import {
  issueRefTargetsFromData,
  projectIdFromUrl,
  type IssueRefTarget,
} from '../lib/issueRefs'
import { issueStatusLabel } from '../lib/status'
import { buildMessageStream } from '../lib/messageStream'
import { useChatScroll } from '../composables/useChatScroll'
import { useRoomDraft } from '../composables/useRoomDraft'
import { useAgentsStore } from '../stores/agents'
import { useChatQuoteStore } from '../stores/chatQuotes'
import { useCosChatStore } from '../stores/cosChat'
import { useProjectsStore } from '../stores/projects'
import Composer from './ui/Composer.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Icon from './ui/Icon.vue'
import MessageBubble from './ui/MessageBubble.vue'
import MessageDateDivider from './ui/MessageDateDivider.vue'

/**
 * The single Boss ↔ CoS conversation implementation (PRD 6.1/6.2).
 *
 * `CoSChat` owns the floating window shell; this component owns the
 * conversation content: message stream, unread divider, draft persistence,
 * composer/send, scroll and retry/delete. `DesktopShell` mounts only
 * `CoSChat`, so there is no second Boss room page.
 */
const props = defineProps<{
  cos: CoS
  /** Boss room id; scopes the per-room composer draft and message bubbles. */
  roomId?: string
  messages: LeaderMessage[]
  thinking?: boolean
  loading?: boolean
  error?: string
  skillOptions?: { id: string; name?: string; description?: string; enabled?: boolean }[]
  hasEarlier?: boolean
  hasLater?: boolean
  loadingEarlier?: boolean
  loadingLater?: boolean
  /** First unread seq from this open's newest-page response (0: none). */
  unreadFromSeq?: number
  /** CoS-driven page flips interleaved with the message timeline. */
  flips?: PageFlipEntry[]
  /** Collapsed compact bar: keep the body inert/hidden. */
  collapsed?: boolean
  /** Project route fallback for `#issue` links without a recorded viewUrl. */
  fallbackProjectId?: string
  messageContextLabel?: (url: string) => string
  pageFlipLabel?: (url: string) => string
  onLoadEarlier?: () => void
  onLoadLater?: () => void
  onRetry?: () => void
  onRetryMessage?: (localId: string) => void
  onDeleteMessage?: (localId: string) => void
  onSend: (payload: ComposerPayload) => Promise<string | null> | string | null | void
  onOpenSettings?: () => void
  onNavigate?: (path: string) => void
  onComposerPointerDown?: () => void
  onComposerFocusIn?: () => void
}>()

const agentsStore = useAgentsStore()
const chatStore = useCosChatStore()
const quoteStore = useChatQuoteStore()
const projectsStore = useProjectsStore()

const stopped = computed(() => props.cos.status === 'stopped')
const draftKey = computed(() => props.roomId || `boss-room:${props.cos.id || 'cos'}`)
const {
  draft,
  updateDraftHtml,
  updateDraft: updateDraftState,
  clearDraft,
} = useRoomDraft(() => draftKey.value)

const sendError = ref('')
const composerRef = ref<{
  insertReference?: (card: ReferenceCard) => void
  hasContent?: () => boolean
} | null>(null)

/* -------------------------------------------------------------------------- */
/* Draft quotes (FIFO inbox, only drained while the window is open)           */
/* -------------------------------------------------------------------------- */

let drainingQuotes = false
function drainQuotes(): void {
  if (!chatStore.open || drainingQuotes || !quoteStore.pending.length) return
  drainingQuotes = true
  try {
    let html = draft.value.html
    let reference = draft.value.reference
    let changed = false
    while (quoteStore.pending.length) {
      const quote = quoteStore.consumeQuote()
      if (!quote) break
      html = appendQuoteHtml(html, quote)
      if (!reference) reference = quoteReferenceCard(quote)
      changed = true
    }
    if (changed) updateDraftState({ ...draft.value, html, reference: reference ?? null })
  } finally {
    drainingQuotes = false
  }
}

watch(
  () => [chatStore.open, quoteStore.pending.length] as const,
  () => {
    if (chatStore.open) drainQuotes()
  },
  { immediate: true, flush: 'sync' },
)

/* -------------------------------------------------------------------------- */
/* Message stream + scroll                                                    */
/* -------------------------------------------------------------------------- */

const visibleMessages = computed<LeaderMessage[]>(() =>
  (props.messages ?? []).filter((message) => (message as LeaderMessage).kind !== 'decision'),
)

const streamEntries = computed(() => buildMessageStream(visibleMessages.value))
const streamEntryById = computed(
  () => new Map(streamEntries.value.map((entry) => [entry.message.id, entry])),
)
function streamEntryOf(message: LeaderMessage) {
  return streamEntryById.value.get(message.id)
}

// Site records ("当时在看") show only when the recorded viewUrl differs from
// the previously displayed record: repeated sends from the same page stay
// hidden, only the latest site between messages is shown, and old messages
// without viewUrl never show a record.
const contextMessageIds = computed<Set<string>>(() => {
  const ids = new Set<string>()
  let lastShown = ''
  for (const message of visibleMessages.value) {
    const url = message.viewUrl
    if (!url || url === lastShown) continue
    ids.add(message.id)
    lastShown = url
  }
  return ids
})

/* -------------------------------------------------------------------------- */
/* Issue references and CoS page-flip records                                 */
/* -------------------------------------------------------------------------- */

// Explicit project context for `#11` links: a Boss message's own recorded
// page URL first, else the current project route (CoS Chat floats over every
// page). Without a project context the Markdown keeps `#11` as plain text.
function messageIssueProjectId(message: LeaderMessage): string {
  return projectIdFromUrl(message.viewUrl) || props.fallbackProjectId || ''
}

/** Explicit issue refs chosen from `#` search (cross-project links). */
function messageIssueRefs(message: LeaderMessage): IssueRefTarget[] {
  const data = message.data
  if (!data || typeof data !== 'object') return []
  return issueRefTargetsFromData((data as Record<string, unknown>).issueRefs)
}

type TimelineItem =
  | { kind: 'message'; key: string; message: LeaderMessage }
  | { kind: 'flip'; key: string; flip: PageFlipEntry }

function pageTimestamp(value: string | undefined): number {
  const parsed = Date.parse(value ?? '')
  return Number.isFinite(parsed) ? parsed : 0
}

// Merge CoS-driven page flips into the message timeline by time so a flip
// sits where it happened (after the latest message at that moment and before
// later replies).
const timelineItems = computed<TimelineItem[]>(() => {
  const items: TimelineItem[] = []
  const flips = props.flips ?? []
  let flipIndex = 0
  for (const message of visibleMessages.value) {
    const messageTs = pageTimestamp(message.ts)
    while (flipIndex < flips.length && pageTimestamp(flips[flipIndex]!.at) <= messageTs) {
      const flip = flips[flipIndex]!
      items.push({ kind: 'flip', key: `flip-${flip.id}`, flip })
      flipIndex += 1
    }
    items.push({ kind: 'message', key: `msg-${message.id}`, message })
  }
  while (flipIndex < flips.length) {
    const flip = flips[flipIndex]!
    items.push({ kind: 'flip', key: `flip-${flip.id}`, flip })
    flipIndex += 1
  }
  return items
})

function pageFlipLabel(url: string): string {
  return props.pageFlipLabel?.(url) ?? url
}

function goBackToBeforeFlip(flip: PageFlipEntry): void {
  if (!flip.beforeUrl) return
  props.onNavigate?.(flip.beforeUrl)
}

function messageContextLabel(url: string): string {
  return props.messageContextLabel?.(url) ?? url
}

function openViewedPage(url: string | undefined): void {
  if (url) props.onNavigate?.(url)
}

const bossSkillIds = computed(() => {
  const skills = props.cos.skills ?? []
  return skills.length ? skills : ['__none__']
})

/* -------------------------------------------------------------------------- */
/* # issue search + @ person references                                       */
/* -------------------------------------------------------------------------- */

/**
 * All accessible projects' issues, loaded once when the `#` picker first
 * opens (BossIssues rejects an empty projectId, so we merge per project).
 * A failed project only drops that project's candidates.
 */
const issueOptions = ref<Issue[]>([])
const issueOptionsLoading = ref(false)
const issueOptionsLoaded = ref(false)
const issueQuery = ref<string | null>(null)
let issueLoadPromise: Promise<void> | null = null

async function loadIssueOptions(): Promise<void> {
  if (issueOptionsLoaded.value) return
  if (issueLoadPromise) return issueLoadPromise
  issueOptionsLoading.value = true
  issueLoadPromise = (async () => {
    try {
      const projectList = projectsStore.loaded
        ? projectsStore.projects
        : await projectsStore.loadProjects()
      const results = await Promise.allSettled(
        projectList.map((project) => listIssues(project.id)),
      )
      const merged: Issue[] = []
      let anyFulfilled = false
      for (const result of results) {
        if (result.status === 'fulfilled') {
          anyFulfilled = true
          merged.push(...result.value)
        }
      }
      issueOptions.value = merged
      // Cache only when at least one project answered; otherwise retry next open.
      issueOptionsLoaded.value = anyFulfilled
    } catch {
      // Leave the list empty: the picker shows its no-result state.
    } finally {
      issueOptionsLoading.value = false
      issueLoadPromise = null
    }
  })()
  return issueLoadPromise
}

function ensureIssueOptions(): void {
  if (issueOptionsLoaded.value || issueOptionsLoading.value) return
  void loadIssueOptions()
}

function onIssueQuery(query: string | null): void {
  issueQuery.value = query
}

watch(
  () => projectsStore.issueActivity,
  (activity) => {
    if (!activity) return
    issueOptionsLoaded.value = false
    if (issueQuery.value !== null) void loadIssueOptions()
  },
)

const issueSource = computed(() =>
  buildIssueRefSource(issueOptions.value, {
    projectId: props.fallbackProjectId,
    query: issueQuery.value ?? '',
    projectName: (id) => projectsStore.projects.find((project) => project.id === id)?.name,
    statusLabel: issueStatusLabel,
  }),
)

// `#` searches issues; `@` references a team member (Leader/Niuma) as plain
// text so CoS reads who is meant without any notification.
const composerTokenSources = computed(() => [
  buildPersonRefSource(agentsStore.agents, { excludeIds: [props.cos.id, 'boss'] }),
  issueSource.value,
])

function quoteReference(card: ReferenceCard): void {
  composerRef.value?.insertReference?.(card)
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

watch(
  () => props.thinking,
  (value) => {
    // The typing row sits at the bottom: keep it visible only when the reader
    // is already there, never while they are reading older messages.
    if (value && atBottom.value) scrollToBottom()
  },
)

// Follow a new page-flip line when the reader is already at the bottom.
watch(
  () => (props.flips ?? []).length,
  (length, previous) => {
    if (length > (previous ?? 0) && atBottom.value) scrollToBottom()
  },
)

/* -------------------------------------------------------------------------- */
/* Send                                                                       */
/* -------------------------------------------------------------------------- */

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
  const issueRefs = issueRefsFromTokens(payload.tokens, issueOptions.value)
  const outgoing: ComposerPayload = issueRefs.length ? { ...payload, issueRefs } : payload
  const result = await Promise.resolve(props.onSend(outgoing))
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

/* -------------------------------------------------------------------------- */
/* Shell helpers                                                              */
/* -------------------------------------------------------------------------- */

function onComposerPointerDown(): void {
  props.onComposerPointerDown?.()
}

function onComposerFocusIn(): void {
  props.onComposerFocusIn?.()
}

function openSettings(): void {
  props.onOpenSettings?.()
}

/**
 * Feedback 137: outside click with draft content (text, images or a quoted
 * reference) keeps the compact bar; an empty composer hides the whole window.
 */
function draftHasContent(): boolean {
  if (composerRef.value?.hasContent) return composerRef.value.hasContent()
  const current = draft.value
  const text = String(current.html ?? '')
    .replace(/<[^>]*>/g, '')
    .replace(/&nbsp;/g, ' ')
    .replace(/\u200b/g, '')
    .trim()
  return Boolean(text) || (current.images?.length ?? 0) > 0 || current.reference != null
}

defineExpose({ draftHasContent })
</script>

<template>
  <div
    ref="bodyRef"
    class="cos-chat-body"
    :class="{ 'is-collapsed': props.collapsed }"
    :inert="props.collapsed || undefined"
    :aria-hidden="props.collapsed ? 'true' : undefined"
    @scroll.passive="onScroll"
  >
    <div class="cos-chat-inner">
      <ErrorBanner
        v-if="props.error"
        :message="props.error"
        :on-retry="props.onRetry"
        test-id="cos-chat-error-banner"
      />
      <div v-if="props.loading && !visibleMessages.length" class="cos-chat-loading" aria-hidden="true">
        <span class="skeleton-line"></span>
        <span class="skeleton-line short"></span>
      </div>
      <p v-else-if="!visibleMessages.length && !props.error" class="cos-chat-empty">还没有消息。</p>
      <button
        v-if="props.hasEarlier"
        type="button"
        class="cos-chat-load-more"
        data-testid="load-earlier"
        :disabled="props.loadingEarlier"
        @click="props.onLoadEarlier?.()"
      >{{ props.loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
      <div class="timeline cos-chat-timeline">
        <template v-for="entry in timelineItems" :key="entry.key">
          <template v-if="entry.kind === 'message'">
            <MessageDateDivider
              v-if="streamEntryOf(entry.message)?.dateLabel"
              :label="streamEntryOf(entry.message)?.dateLabel || ''"
            />
            <div
              v-if="firstUnreadId === entry.message.id"
              class="new-messages-divider"
              data-testid="new-messages-divider"
              role="separator"
            ><span>新消息</span></div>
            <MessageBubble
              :id="'msg-' + entry.message.id"
              :message-id="entry.message.id"
              :room-id="props.roomId"
              :requests="entry.message.requests"
              :decisions="entry.message.decisions"
              :name="entry.message.name"
              :seed="entry.message.from === 'boss' ? '你' : entry.message.from === 'cos' ? 'cos' : entry.message.name"
              :role="entry.message.from === 'boss' ? 'Boss' : entry.message.from === 'cos' ? 'CoS' : ''"
              :boss-authored="entry.message.bossAuthored"
              :text="entry.message.text"
              :content="entry.message.content"
              :data="entry.message.data"
              :html="entry.message.html"
              :images="entry.message.images"
              :mentions="entry.message.mentions"
              :issue-project-id="messageIssueProjectId(entry.message)"
              :issue-refs="messageIssueRefs(entry.message)"
              :reference="entry.message.reference"
              :on-ref-quote="quoteReference"
              :tone="entry.message.from === 'boss' ? 'boss' : entry.message.from === 'cos' ? 'cos' : 'leader'"
              :at="entry.message.at"
              :ts="entry.message.ts"
              :is-latest="streamEntryOf(entry.message)?.isLatest ?? false"
              :show-header="streamEntryOf(entry.message)?.showHeader ?? true"
              :group-id="streamEntryOf(entry.message)?.groupId ?? entry.message.id"
              :pending="entry.message.pending"
            />
            <button
              v-if="entry.message.viewUrl && contextMessageIds.has(entry.message.id)"
              type="button"
              class="cos-chat-msg-context"
              data-testid="cos-chat-message-context"
              :data-view-url="entry.message.viewUrl"
              :title="`回到 ${entry.message.viewUrl}`"
              @click="openViewedPage(entry.message.viewUrl)"
            >
              <Icon name="site" :size="11" />
              <span>当时在看 {{ messageContextLabel(entry.message.viewUrl) }}</span>
            </button>
            <div v-if="entry.message.failed" class="cos-chat-msg-fail" role="alert">
              <span>发送失败{{ entry.message.errorText ? `：${entry.message.errorText}` : '' }}</span>
              <button
                type="button"
                class="cos-chat-msg-retry"
                data-testid="message-retry"
                @click="props.onRetryMessage?.(entry.message.id)"
              >重发</button>
              <button
                type="button"
                class="cos-chat-msg-retry"
                data-testid="message-delete"
                @click="props.onDeleteMessage?.(entry.message.id)"
              >删除</button>
            </div>
          </template>
          <button
            v-else
            type="button"
            class="cos-chat-page-flip"
            data-testid="cos-chat-page-flip"
            :data-before-url="entry.flip.beforeUrl"
            :data-after-url="entry.flip.afterUrl"
            :data-status="entry.flip.status"
            :title="`回到 ${entry.flip.beforeUrl}`"
            :aria-label="`打开了 ${pageFlipLabel(entry.flip.afterUrl)}，点击回到翻页前的位置`"
            @click="goBackToBeforeFlip(entry.flip)"
          >
            <Icon name="site" :size="11" />
            <span>打开了 {{ pageFlipLabel(entry.flip.afterUrl) }}</span>
          </button>
        </template>
        <div v-if="props.thinking" class="cos-typing" role="status" aria-live="polite">
          <span><b>{{ props.cos.name }}</b> 正在整理…</span>
        </div>
      </div>
      <button
        v-if="props.hasLater"
        type="button"
        class="cos-chat-load-more"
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

  <div
    class="cos-chat-composer"
    :class="{ 'is-collapsed': props.collapsed }"
    @pointerdown="onComposerPointerDown"
    @focusin="onComposerFocusIn"
  >
    <div class="cos-chat-inner">
      <p v-if="sendError" class="cos-chat-send-error" role="alert">{{ sendError }}</p>
      <div class="cos-chat-input-row">
        <Composer
          v-if="!stopped"
          ref="composerRef"
          input-label="给 CoS 发消息"
          placeholder="对 CoS 说点什么…（# 搜索 issue，@ 引用成员）"
          allow-images
          borderless
          :model-value="draft.html"
          :initial-images="draft.images"
          :initial-reference="draft.reference"
          :draft-key="draftKey"
          :on-update="updateDraftHtml"
          :on-draft-change="updateDraftState"
          :on-send="send"
          :token-sources="composerTokenSources"
          :issue-candidates-loading="issueOptionsLoading"
          :on-issue-ref-open="ensureIssueOptions"
          :on-issue-query="onIssueQuery"
          :skill-ids="bossSkillIds"
          :skill-options="props.skillOptions"
        />
      </div>
      <div v-if="stopped" class="cos-chat-stopped" role="status">
        CoS 已停止。去
        <a href="/settings/cos" @click.prevent="openSettings">设置 → CoS</a>
        启动后再发消息。
      </div>
    </div>
  </div>
</template>

<style scoped>
.cos-chat-body {
  flex: 1 1 auto;
  min-height: 0;
  max-height: calc(100dvh - 46px);
  overflow: auto;
  padding: var(--space-2-5) var(--space-3);
  position: relative;
  opacity: 1;
  /* Feedback 133/175: the prepared history paints immediately on open and is
     hidden outright on collapse — the body has no transition of its own. */
}
.cos-chat-body.is-collapsed {
  display: none;
}
.cos-chat-inner { width: 100%; min-width: 0; }
.cos-chat-loading { display: grid; gap: var(--space-2); padding: var(--space-4) 0; }
.cos-chat-empty { margin: var(--space-3) 0; font-size: var(--font-size-sm); color: var(--muted); }
.cos-chat-load-more {
  display: block;
  margin: 0 auto var(--space-2);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-pill);
  background: transparent;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-relaxed);
  padding: var(--space-0-5) var(--space-2);
  cursor: pointer;
}
.cos-chat-load-more:hover:not(:disabled) { border-color: var(--ink-2); color: var(--ink); }
.cos-chat-load-more:disabled { opacity: .5; cursor: default; }
.cos-chat-timeline :deep(.msg),
.cos-chat-timeline :deep(.msg.boss) {
  grid-template-columns: minmax(0, 1fr);
  gap: 0;
  margin-left: 0;
  margin-bottom: var(--space-1-5);
}
/* The floating chat drops the avatar gutter and uses one grid column. The
   shared `.msg:not(.boss) > .ui-message__body { grid-column: 2 }` rule for
   avatar-gutter rooms would otherwise place CoS bodies in an implicit second
   column, pushing them right and narrowing them. */
.cos-chat-timeline :deep(.msg > .ui-message__body) {
  grid-column: 1;
}
/* Feedback 130: tighter message rhythm (18px -> 12px between messages plus a
   6px margin, ~1/3 less than before) while staying readable. */
.cos-chat-timeline { gap: var(--space-3); }
/* CoS and Boss messages carry no avatars in the floating chat. */
.cos-chat-timeline :deep(.msg-avatar-wrap) { display: none; }
.cos-chat-timeline :deep(.msg-time) { font-size: var(--font-size-md); }
/* Feedback 223/238: the unread marker is a proper divider (two lines around a
   centered label), not bare text. */
.new-messages-divider {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  margin: var(--space-2) 0;
  color: var(--copper-ink);
  font-size: var(--font-size-sm);
  font-weight: var(--font-weight-semibold);
  line-height: var(--line-height-snug);
  letter-spacing: .02em;
}
.new-messages-divider::before,
.new-messages-divider::after {
  content: '';
  flex: 1 1 auto;
  min-width: var(--space-3);
  height: 1px;
  background: var(--copper);
  opacity: .45;
}
.new-messages-divider > span {
  flex: 0 0 auto;
  white-space: nowrap;
}
.cos-typing {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--muted);
  font-size: var(--font-size-sm);
}
.cos-chat-msg-context {
  display: inline-flex;
  align-items: center;
  align-self: center;
  gap: var(--space-1);
  margin: calc(var(--space-1) * -1) 0 var(--space-2) 0;
  padding: var(--space-0-25) var(--space-1-5);
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: var(--radius-pill);
  background: var(--sheet-2);
  color: var(--muted);
  font-size: var(--font-size-9-5);
  line-height: var(--line-height-base);
  cursor: pointer;
  text-align: left;
}
.cos-chat-msg-context > span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cos-chat-msg-context:hover { border-color: var(--copper); color: var(--copper-ink); }
/* CoS page_router flip record: a small clickable line returning to beforeUrl. */
.cos-chat-page-flip {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: var(--space-1-25);
  max-width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-xs);
  line-height: var(--line-height-1-55);
  text-align: left;
  cursor: pointer;
}
.cos-chat-page-flip:hover { color: var(--copper-ink); text-decoration: underline; }
.cos-chat-page-flip:focus-visible { outline: 2px solid var(--copper); outline-offset: 2px; border-radius: var(--radius-xs); }
.cos-chat-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: calc(var(--space-1-5) * -1) 0 var(--space-2) 0;
  font-size: var(--font-size-10-5);
  color: var(--red);
}
.cos-chat-msg-retry {
  border: 1px solid currentColor;
  border-radius: var(--radius-4);
  background: none;
  color: inherit;
  font-size: var(--font-size-xs);
  line-height: var(--line-height-base);
  padding: 0 var(--space-1-5);
  cursor: pointer;
}
.cos-chat-composer {
  flex: 0 0 auto;
  border-top: 1px solid var(--hair);
  background: var(--sheet);
  /* Feedback 138/140: the outer composer is the single padding layer;
     .composer-box/.composer-editor add none inside CoS Chat. */
  padding: var(--space-1) var(--space-2-5);
}
.cos-chat-composer.is-collapsed { border-top: 0; }
.cos-chat-send-error { margin: 0 0 var(--space-1-5); font-size: var(--font-size-sm); color: var(--red); line-height: var(--line-height-base); }
.cos-chat-input-row {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.cos-chat-input-row :deep(.ui-composer) {
  flex: 1 1 auto;
  min-width: 0;
}
.cos-chat-stopped {
  border: 1px dashed var(--hair-strong);
  border-radius: var(--radius-lg);
  padding: var(--space-2) var(--space-3);
  font-size: var(--font-size-sm);
  color: var(--muted);
  background: var(--sheet-2);
}
.cos-chat-stopped a { color: var(--copper-ink); text-decoration: underline; }
.cos-chat-composer :deep(.composer) { padding: 0; border: 0; background: none; }
.cos-chat-composer :deep(.composer-box) { padding: 0; }
.cos-chat-body :deep(.ui-message__body) { min-width: 0; }

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .cos-chat-load-more,
  .cos-chat-msg-context,
  .cos-chat-page-flip,
  .cos-chat-msg-fail,
  .cos-chat-msg-retry {
    font-size: 11px;
  }
}
</style>
