<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type {
  DecisionState,
  MessageContent as MessageContentPart,
  RequestState,
} from '../../api/types'
import type { ChatImage } from '../../lib/chatImages'
import { formatClock, formatFullDateTime } from '../../lib/format'
import type { IssueRefTarget } from '../../lib/issueRefs'
import { messageText } from '../../lib/messageContent'
import { estimateMessageLines, MESSAGE_COLLAPSE_LINES } from '../../lib/messageStream'
import { parseProjectPrefix, projectContextOf } from '../../lib/projectContext'
import type { ReferenceCard } from '../../lib/referenceCards'
import { buildThreadSummary, type ThreadSummary } from '../../lib/threadSummary'
import type { ThreadReplyView } from '../../types'
import Avatar from './Avatar.vue'
import Icon from './Icon.vue'
import MessageContent from './MessageContent.vue'
import MessageImages from './MessageImages.vue'
import ReferenceCardView from './ReferenceCard.vue'

const props = withDefaults(defineProps<{
  /** Stable message id used to resolve request/decision content in the thread. */
  messageId?: string
  name: string
  seed?: string | number
  text: string
  /** Ordered message content array; falls back to `text` when absent/empty. */
  content?: MessageContentPart[]
  /** Room id + server projections for request/decision cards (T5). */
  roomId?: string
  requests?: readonly RequestState[]
  decisions?: readonly DecisionState[]
  canDecideRequests?: boolean
  onFocusRequest?: (requestId: string) => void
  /** Agent ids mentioned by this message (resolved to named mention chips). */
  mentions?: readonly string[]
  /** Explicit project context for `#11` issue references (omitted = plain text). */
  issueProjectId?: string
  /** Explicit issue refs chosen from `#` search (cross-project links). */
  issueRefs?: readonly IssueRefTarget[]
  html?: string
  images?: ChatImage[]
  /** Quoted-reference card from message data.ref. */
  reference?: ReferenceCard
  /** Leader-room reply-as-reference: one-line quote of the message being answered. */
  quote?: { id: string; name: string; text: string }
  role?: string
  /** Boss-authored CoS message (T6; Boss view only): show a small Boss badge beside the name. */
  bossAuthored?: boolean
  tone?: 'leader' | 'boss' | 'cos'
  at?: string
  /** Raw timestamp for day grouping and the full-date time tooltip. */
  ts?: string
  /** Latest message in the stream: long messages never collapse. */
  isLatest?: boolean
  /** False for grouped continuations: avatar and name/time header are hidden. */
  showHeader?: boolean
  /** First message id of the visual group. */
  groupId?: string
  variant?: 'timeline' | 'compact'
  replies?: ThreadReplyView[]
  /** Room pages opt into thread UI; CoS Chat leaves this off. */
  threadEnabled?: boolean
  /** Room-wide summary projection (unresolved requests); falls back to local replies. */
  threadSummary?: ThreadSummary
  leaderName?: string
  cosName?: string
  /** Hover 「回复」: opens/selects this message's thread. */
  onReply?: () => void
  /** Click thread summary row: opens this message's thread in the side panel. */
  onOpenThread?: () => void
  /** Leader room: hover 「引用」 quotes this message as a one-line reference instead of a thread. */
  onQuote?: () => void
  onMention?: (name: string) => void
  onRefQuote?: (card: ReferenceCard) => void
  /** Optimistic send still in flight: render lighter until confirmed. */
  pending?: boolean
  /** Structured message data (e.g. CoS project context: projectId/projectName). */
  data?: Record<string, unknown>
}>(), { canDecideRequests: true, isLatest: true, showHeader: true })

const continuation = computed(() => props.showHeader === false)
const displayTime = computed(() => props.at || (props.ts ? formatClock(props.ts) : ''))
const timeTitle = computed(() => (props.ts ? formatFullDateTime(props.ts) : ''))
const lineSource = computed(() => props.text || messageText({ content: props.content }))

// #102: CoS conversation Boss messages show the project as a quiet chip in the
// meta row. Structured message data wins; historic `{project: …}` prefixes
// fall back to the same chip and are stripped from the rendered body.
const bossProjectContext = computed(() => {
  if (props.tone !== 'boss') return null
  return projectContextOf(lineSource.value, props.data)
})
const displayText = computed(() => {
  const ctx = bossProjectContext.value
  return ctx ? ctx.rest : props.text
})
const displayContent = computed<MessageContentPart[]>(() => {
  const parts = props.content ?? []
  if (!bossProjectContext.value || !parts.length) return parts
  let stripped = false
  return parts.map((part) => {
    if (stripped || typeof part !== 'string') return part
    const parsed = parseProjectPrefix(part)
    if (!parsed) return part
    stripped = true
    return parsed.rest
  })
})
const canCollapse = computed(
  () => !props.isLatest && estimateMessageLines(lineSource.value) > MESSAGE_COLLAPSE_LINES,
)
const expanded = ref(false)
const collapsed = computed(() => canCollapse.value && !expanded.value)
function toggleCollapsed(): void {
  expanded.value = !expanded.value
}

const avatarMenuOpen = ref(false)
const avatarWrapRef = ref<HTMLElement | null>(null)

function openAvatarMenu(): void {
  if (!props.onMention) return
  avatarMenuOpen.value = true
}
function closeAvatarMenu(): void {
  avatarMenuOpen.value = false
}
function onAvatarContextMenu(event: MouseEvent): void {
  if (!props.onMention) return
  event.preventDefault()
  event.stopPropagation()
  openAvatarMenu()
}
function mentionCurrent(): void {
  const name = props.name
  closeAvatarMenu()
  props.onMention?.(name)
}
function onDocumentPointerDown(event: PointerEvent): void {
  const target = event.target as Node | null
  if (target && avatarWrapRef.value?.contains(target)) return
  closeAvatarMenu()
}
watch(avatarMenuOpen, (open) => {
  if (typeof document === 'undefined') return
  if (open) document.addEventListener('pointerdown', onDocumentPointerDown)
  else document.removeEventListener('pointerdown', onDocumentPointerDown)
})
onBeforeUnmount(() => {
  if (typeof document !== 'undefined') document.removeEventListener('pointerdown', onDocumentPointerDown)
})

const summary = computed<ThreadSummary | undefined>(() => {
  if (props.threadSummary) return props.threadSummary
  if (!props.threadEnabled) return undefined
  return buildThreadSummary(
    {
      id: props.messageId,
      name: props.name,
      role: props.role,
      content: props.content,
      requests: props.requests,
      text: props.text,
      replies: props.replies,
    },
    {
      leaderName: props.leaderName,
      cosName: props.cosName,
      rootId: props.messageId,
    },
  )
})
const showSummary = computed(() => Boolean(props.threadEnabled && summary.value && summary.value.count > 0))
const summaryRepliers = computed(() => summary.value?.repliers ?? [])
const latestAt = computed(() => summary.value?.latest?.at || '刚刚')
const summaryText = computed(() => {
  const value = summary.value
  if (!value) return ''
  const latestName = value.latest?.name || value.repliers.at(-1) || '成员'
  const who = value.repliers.length ? value.repliers.join('、') : latestName
  return `${value.count} 条回复 · ${who} 回复过 · 最近 ${latestName} ${latestAt.value}`
})
function replierSeed(name: string): string {
  return props.replies?.find((reply) => reply.name === name)?.seed ?? name
}
</script>

<template>
  <article
    v-if="props.variant !== 'compact'"
    class="msg ui-message"
    data-testid="message-item"
    :data-message-id="props.messageId"
    :data-group-id="props.groupId"
    :data-continuation="continuation ? 'true' : undefined"
    :data-tone="props.tone ?? 'leader'"
    :class="{
      boss: props.tone === 'boss',
      cos: props.tone === 'cos',
      'has-thread': showSummary,
      'thread-enabled': props.threadEnabled,
      'is-continuation': continuation,
      pending: props.pending,
    }"
  >
    <span ref="avatarWrapRef" class="msg-avatar-wrap" @contextmenu="onAvatarContextMenu">
      <Avatar :name="props.name" :seed="props.seed ?? props.name" size="lg" class="msg-avatar" />
      <div
        v-if="avatarMenuOpen && props.onMention"
        class="avatar-context-menu"
        role="menu"
        data-testid="avatar-menu"
      >
        <button
          type="button"
          class="avatar-context-menu-item"
          role="menuitem"
          data-testid="avatar-mention"
          @click.stop="mentionCurrent"
        >@ 他</button>
      </div>
    </span>
    <div class="ui-message__body">
      <div class="msg-meta">
        <span class="msg-author-name">{{ props.name }}</span><span v-if="props.bossAuthored" class="boss-authored-badge" data-testid="boss-authored-badge">Boss</span><span v-if="props.role">{{ props.role }}</span><span v-if="bossProjectContext" class="msg-project-chip" data-testid="message-project-chip" :title="`项目：${bossProjectContext.name}`"><Icon name="folder" :size="10" class="msg-project-chip-icon" /><span class="msg-project-chip-name">{{ bossProjectContext.name }}</span></span><span v-if="displayTime" class="msg-time" :title="timeTitle || undefined">{{ displayTime }}</span>
      </div>
      <div v-if="props.quote" class="msg-quote" data-testid="message-quote-ref">
        <span class="msg-quote-author">{{ props.quote.name }}</span>
        <span class="msg-quote-text" data-testid="message-quote-text">{{ props.quote.text }}</span>
      </div>
      <template v-if="canCollapse">
        <div
          class="msg-collapse"
          :class="{ 'is-collapsed': collapsed }"
          data-testid="message-body"
        >
          <template v-if="props.html">
            <div class="msg-text-rich" v-html="props.html"></div>
            <MessageImages v-if="props.images?.length" :images="props.images" />
          </template>
          <MessageContent
            v-else
            :content="displayContent"
            :text="displayText"
            :images="props.images"
            :mentions="props.mentions"
            :issue-project-id="props.issueProjectId"
            :issue-refs="props.issueRefs"
            :message-id="props.messageId"
            :room-id="props.roomId"
            :requests="props.requests"
            :decisions="props.decisions"
            :can-decide-requests="props.canDecideRequests"
            :on-focus-request="props.onFocusRequest"
            text-class="msg-text msg-text-rich"
            text-test-id="message-text"
          />
          <ReferenceCardView
            v-if="props.reference"
            :reference="props.reference"
            :on-quote="props.onRefQuote"
          />
          <slot />
        </div>
        <button
          type="button"
          class="msg-expand-btn"
          data-testid="message-collapse-toggle"
          :aria-expanded="expanded ? 'true' : 'false'"
          @click.stop="toggleCollapsed"
        >{{ expanded ? '收起' : '展开全文' }}</button>
      </template>
      <template v-else>
        <template v-if="props.html">
          <div class="msg-text-rich" v-html="props.html"></div>
          <MessageImages v-if="props.images?.length" :images="props.images" />
        </template>
        <MessageContent
          v-else
          :content="displayContent"
          :text="displayText"
          :images="props.images"
          :mentions="props.mentions"
          :issue-project-id="props.issueProjectId"
          :issue-refs="props.issueRefs"
          :message-id="props.messageId"
          :room-id="props.roomId"
          :requests="props.requests"
          :decisions="props.decisions"
          :can-decide-requests="props.canDecideRequests"
          :on-focus-request="props.onFocusRequest"
          text-class="msg-text msg-text-rich"
          text-test-id="message-text"
        />
        <ReferenceCardView
          v-if="props.reference"
          :reference="props.reference"
          :on-quote="props.onRefQuote"
        />
        <slot />
      </template>
      <button
        v-if="showSummary"
        type="button"
        class="msg-thread-summary"
        data-testid="thread-summary"
        :title="`打开 thread：${summaryText}`"
        @click.stop="props.onOpenThread?.()"
      >
        <span class="thread-summary-avatars" aria-hidden="true">
          <Avatar
            v-for="replier in summaryRepliers.slice(0, 3)"
            :key="replier"
            :name="replier"
            :seed="replierSeed(replier)"
            size="sm"
            class="thread-summary-avatar"
          />
        </span>
        <span v-if="summary?.pendingRequest" class="thread-summary-request" data-testid="thread-summary-request">{{ summary.pendingRequest.text }}</span>
        <span v-if="summary?.pendingRequest" class="thread-summary-sep" aria-hidden="true">·</span>
        <span class="thread-summary-text" data-testid="thread-summary-text">{{ summaryText }}</span>
        <Icon name="chevron-right" :size="12" class="thread-summary-chevron" />
      </button>
      <div v-if="props.threadEnabled || props.onQuote" class="msg-actions">
        <button
          v-if="props.threadEnabled"
          type="button"
          class="msg-reply-button"
          data-testid="message-reply"
          aria-label="回复"
          @click.stop="props.onReply?.()"
        >回复</button>
        <button
          v-else
          type="button"
          class="msg-reply-button msg-quote-button"
          data-testid="message-quote"
          aria-label="引用"
          title="引用这条消息"
          @click.stop="props.onQuote?.()"
        >引用</button>
      </div>
    </div>
  </article>
  <article v-else class="discussion-msg ui-message ui-message--compact" data-testid="message-item">
    <div class="discussion-who">{{ props.name }}<span v-if="props.bossAuthored" class="boss-authored-badge" data-testid="boss-authored-badge">Boss</span></div>
    <MessageContent
      :content="props.content"
      :text="props.text"
      :images="props.images"
      :mentions="props.mentions"
      :issue-project-id="props.issueProjectId"
      :issue-refs="props.issueRefs"
      :message-id="props.messageId"
      :room-id="props.roomId"
      :requests="props.requests"
      :decisions="props.decisions"
      :can-decide-requests="props.canDecideRequests"
      :on-focus-request="props.onFocusRequest"
      text-class="ui-message__text msg-text-rich"
      text-test-id="message-text"
    />
  </article>
</template>

<style scoped>
/* #102: quiet project chip beside the Boss message meta (name + Boss + chip +
   time). Long project names truncate instead of widening the meta row. */
.msg-project-chip {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  min-width: 0;
  max-width: 220px;
  padding: 0 6px;
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet-2);
  color: var(--ink-2);
  font-family: var(--sans);
  font-size: 10px;
  line-height: 1.6;
  white-space: nowrap;
}
.msg-project-chip-icon { flex: 0 0 auto; color: var(--muted); }
.msg-project-chip-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .msg-project-chip {
    font-size: 11px;
  }
}
</style>
