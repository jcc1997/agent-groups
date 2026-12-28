<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Agent } from '../api/types'
import type { ComposerPayload } from '../types'
import type { LeaderMessage } from '../lib/leaderView'
import { patchAgentConfig } from '../api/agents'
import { buildPersonRefSource } from '../lib/composerTokens'
import { errorMessage } from '../api/client'
import { refreshNodeModels } from '../api/nodes'
import { useChatScroll } from '../composables/useChatScroll'
import { useBossRoom } from '../composables/useLeaderRoom'
import { useRoomDraft } from '../composables/useRoomDraft'
import { useViewContextSync } from '../composables/useViewContextSync'
import { appendQuoteHtml, quoteReferenceCard } from '../lib/chatQuoteDraft'
import type { ReferenceCard } from '../lib/referenceCards'
import { resolveCosStatus } from '../lib/cosStatus'
import { projectIdFromUrl } from '../lib/issueRefs'
import { pageLabelForUrl, pageLabelWithAnchor } from '../lib/pageContext'
import { buildMessageStream } from '../lib/messageStream'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import { useChatQuoteStore } from '../stores/chatQuotes'
import { useAgentsStore } from '../stores/agents'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useNodesStore } from '../stores/nodes'
import { usePageRouterStore, type PageFlipEntry } from '../stores/pageRouter'
import { useViewContextStore } from '../stores/viewContext'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Icon from './ui/Icon.vue'
import MessageBubble from './ui/MessageBubble.vue'
import MessageDateDivider from './ui/MessageDateDivider.vue'
import ModelPicker from './ui/ModelPicker.vue'

/**
 * CoS Chat floating window (PRD 6.2 / 4.9).
 *
 * Mounted in the desktop shell outside route content so the unique Boss room
 * conversation, its draft, images, reference and scroll position survive page
 * changes. Reuses the existing `useBossRoom`, `useRoomDraft`, `useChatScroll`,
 * `MessageBubble` and `Composer` instead of introducing a second room or
 * message protocol.
 */
const props = defineProps<{
  onNavigate?: (path: string) => void
}>()

const injectedRouter = useRouter() as ReturnType<typeof useRouter> | undefined
const cosStore = useCoSStore()
const agentsStore = useAgentsStore()
const nodesStore = useNodesStore()
const chatStore = useCosChatStore()
const quoteStore = useChatQuoteStore()
const pageRouter = usePageRouterStore()
const viewContext = useViewContextStore()
const { sources } = useViewContextSync()

const {
  bossRoomId,
  messages,
  hasEarlierMessages,
  hasLaterMessages,
  loadingEarlier,
  loadingLaterMessages,
  loadEarlierMessages,
  loadLaterMessages,
  unreadFromSeq,
  loading,
  initialised,
  error: bossError,
  load,
  reload,
  thinking,
  stopped,
  skillOptions,
  send,
  retrySend,
  deleteMessage,
  cos: cosView,
} = useBossRoom()

const cosName = computed(() => cosStore.name || cosView.value?.name || 'CoS')
const cosId = computed(() => cosStore.id || cosView.value?.id || '')
const cosAgent = computed<Agent | null>(() => cosStore.agent)
const status = computed(() => resolveCosStatus(cosAgent.value, nodesStore.nodes))

const draftKey = computed(() => bossRoomId.value || `boss-room:${cosStore.id || 'cos'}`)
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
/* Data readiness gate (feedback 133)                                         */
/* -------------------------------------------------------------------------- */

// The first open of the dialog must already have the boss-room messages,
// draft and page context prepared; otherwise keep the previous (hidden or
// collapsed) state until the load settles and let the store apply the open.
const dataReady = computed(() => !loading.value && (initialised.value || Boolean(bossError.value)))
watch(
  dataReady,
  (value) => {
    chatStore.setReady(value)
  },
  { immediate: true, flush: 'sync' },
)

function quoteReference(card: ReferenceCard): void {
  composerRef.value?.insertReference?.(card)
}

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
/* Page context chip / send payload                                           */
/* -------------------------------------------------------------------------- */

/* Page context is always attached; the chip only shows what the Boss is viewing. */

/* -------------------------------------------------------------------------- */
/* Message stream + scroll                                                    */
/* -------------------------------------------------------------------------- */

const visibleMessages = computed<LeaderMessage[]>(() =>
  messages.value.filter((message) => (message as LeaderMessage).kind !== 'decision'),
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
const routeProjectId = computed(() => projectIdFromUrl(viewContext.viewUrl))

function messageIssueProjectId(message: LeaderMessage): string {
  return projectIdFromUrl(message.viewUrl) || routeProjectId.value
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
  const flips = pageRouter.flips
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
  return pageLabelWithAnchor(url, sources)
}

function goBackToBeforeFlip(flip: PageFlipEntry): void {
  if (!flip.beforeUrl) return
  navigateTo(flip.beforeUrl)
}

const bossSkillIds = computed(() => {
  const skills = cosView.value?.skills ?? cosStore.skills ?? []
  return skills.length ? skills : ['__none__']
})

// CoS Chat has no @ mention: `#` references a team member (Leader/Niuma) as
// plain-text name so CoS reads who is meant without notifying anyone.
const composerTokenSources = computed(() => [
  buildPersonRefSource(agentsStore.agents, { excludeIds: [cosId.value, cosStore.id, 'boss'] }),
])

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
  hasEarlier: () => Boolean(hasEarlierMessages.value),
  loadingEarlier: () => Boolean(loadingEarlier.value),
  loadEarlier: () => loadEarlierMessages(),
})

const firstUnreadId = computed(() => {
  const from = unreadFromSeq.value ?? 0
  if (from <= 0) return ''
  const found = visibleMessages.value.find((message) => (message.seq ?? 0) >= from && (message.seq ?? 0) > 0)
  return found?.id ?? ''
})

let anchoredUnreadKey = ''
async function scrollToFirstUnread(): Promise<void> {
  const from = unreadFromSeq.value ?? 0
  if (from <= 0) {
    anchoredUnreadKey = ''
    return
  }
  const id = firstUnreadId.value
  if (!id) return
  const key = `${bossRoomId.value}:${from}:${id}`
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
  syncScrollPosition()
}

function onNewMessagesClick(): void {
  scrollToBottom()
  if (hasLaterMessages.value && !loadingLaterMessages.value) void loadLaterMessages()
}

watch(
  [() => visibleMessages.value.length, () => unreadFromSeq.value, firstUnreadId, () => bossRoomId.value],
  () => {
    void scrollToFirstUnread()
  },
  { immediate: true, flush: 'post' },
)

watch(
  () => bossRoomId.value,
  () => {
    anchoredUnreadKey = ''
  },
)

watch(thinking, (value) => {
  if (value && atBottom.value) scrollToBottom()
})

// Follow a new page-flip line when the reader is already at the bottom.
watch(
  () => pageRouter.flips.length,
  (length, previous) => {
    if (length > (previous ?? 0) && atBottom.value) scrollToBottom()
  },
)

/* -------------------------------------------------------------------------- */
/* Unread while collapsed                                                     */
/* -------------------------------------------------------------------------- */

const seenCosIds = new Set<string>()
let unreadSeeded = false
watch(
  () => messages.value,
  (list) => {
    if (!unreadSeeded) {
      for (const message of list) if (message.id) seenCosIds.add(message.id)
      unreadSeeded = true
      return
    }
    for (const message of list) {
      if (!message.id || seenCosIds.has(message.id)) continue
      seenCosIds.add(message.id)
      if (message.from === 'cos' && !message.pending && !message.failed && !chatStore.open) {
        chatStore.addUnread(1)
      }
    }
  },
  { immediate: true },
)

watch(
  () => chatStore.open,
  (open) => {
    if (open) chatStore.clearUnread()
  },
)

/* -------------------------------------------------------------------------- */
/* Send (page context included unless cancelled)                              */
/* -------------------------------------------------------------------------- */

async function sendMessage(payload: ComposerPayload): Promise<string | null> {
  if (
    !payload.text.trim() &&
    !payload.images.length &&
    !payload.imageRefs?.length &&
    !payload.reference
  ) {
    return '消息不能为空。'
  }
  sendError.value = ''
  const context = { viewId: viewContext.viewId, viewUrl: viewContext.viewUrl }
  const result = await Promise.resolve(send(payload, context))
  if (result) {
    sendError.value = `发送失败：${result}`
    updateDraftHtml(payload.html || payload.text)
    return result
  }
  clearDraft()
  scrollToBottom()
  return null
}

/* -------------------------------------------------------------------------- */
/* Error / offline reason + restart + model change                            */
/* -------------------------------------------------------------------------- */

const cosNode = computed(() => {
  const id = cosAgent.value?.nodeId
  return id ? nodesStore.byId.get(id) : undefined
})
const runtimeOptions = computed<NodeRuntimeOption[]>(() => nodeRuntimeOptions(cosNode.value))
const cosRuntime = computed<NodeRuntimeOption | undefined>(() => {
  const options = runtimeOptions.value
  if (!options.length) return undefined
  const rawConfig = cosStore.info?.config ?? {}
  const configRuntime = typeof rawConfig.runtime === 'string' ? rawConfig.runtime : ''
  const candidates = [cosStore.info?.effectiveConfig?.runtime, configRuntime, cosAgent.value?.runtime]
    .map((value) => (typeof value === 'string' ? value.trim().toLowerCase() : ''))
    .filter(Boolean)
    .map((value) => (value === 'claude-code' || value === 'claudecode' ? 'claude' : value))
  return (
    options.find(
      (option) =>
        candidates.includes(option.id.toLowerCase()) ||
        candidates.includes((option.name || '').toLowerCase()),
    ) ??
    (options.length === 1 ? options[0] : undefined)
  )
})
const modelOptions = computed(() => modelOptionsForRuntime(cosRuntime.value))
const modelSource = computed(() => modelSourceForRuntime(cosRuntime.value))
const modelHint = computed(() => modelHintForRuntime(cosRuntime.value))
const modelRefreshError = ref('')
const modelsRetrying = ref(false)
const noNodeReason = computed(() => {
  if (!cosAgent.value?.nodeId) return 'CoS 所在执行节点未知，无法获取模型列表。'
  if (!cosNode.value) return '找不到 CoS 所在执行节点，无法获取模型列表。'
  if (!cosRuntime.value) return '该节点没有上报 CoS 使用的 Runtime，无法获取模型列表。'
  return ''
})
const modelError = computed(() => {
  if (noNodeReason.value) return noNodeReason.value
  const base = modelErrorForRuntime(cosRuntime.value, modelRefreshError.value, nodesStore.error)
  if (base) return base
  if (!modelOptions.value.length) {
    if (cosRuntime.value?.modelsStatus === 'unsupported' || cosRuntime.value?.modelsSource === 'none') {
      return '该 runtime 不支持自动获取模型列表，无法换模型。'
    }
    return '模型列表获取失败：节点暂未上报模型列表。'
  }
  return ''
})
const modelHintText = computed(() => {
  if (status.value.offline.offline && !modelOptions.value.length) {
    const machine = status.value.nodeName ? ` ${status.value.nodeName}` : ''
    return `CoS 所在机器${machine} 离线，且没有可用模型列表，暂时不能换模型。`
  }
  return modelHint.value
})

const modelPanelOpen = ref(false)
const selectedModel = ref('')
const modelBusy = ref(false)
const restarting = ref(false)
const actionError = ref('')

watch(
  () => status.value.state,
  (state) => {
    if (state === 'ok') {
      modelPanelOpen.value = false
      actionError.value = ''
    }
  },
)

function toggleModelPanel(): void {
  if (modelPanelOpen.value) {
    modelPanelOpen.value = false
    return
  }
  selectedModel.value = cosAgent.value?.model ?? ''
  actionError.value = ''
  modelPanelOpen.value = true
}

async function restartCos(): Promise<void> {
  if (!cosId.value || restarting.value || modelBusy.value) return
  restarting.value = true
  actionError.value = ''
  try {
    const result = await cosStore.restart()
    if (result?.error) actionError.value = `重启失败：${result.error}`
    else modelPanelOpen.value = false
  } catch (cause) {
    actionError.value = `重启失败：${errorMessage(cause)}`
  } finally {
    restarting.value = false
  }
}

async function retryCosModels(): Promise<void> {
  if (modelsRetrying.value) return
  modelsRetrying.value = true
  modelRefreshError.value = ''
  actionError.value = ''
  try {
    let node = cosNode.value
    if (!node) {
      await nodesStore.load(true)
      node = cosNode.value
    }
    if (!node) {
      modelRefreshError.value = '找不到 CoS 所在执行节点，无法刷新模型列表。'
      return
    }
    const updated = await refreshNodeModels(node.id, cosRuntime.value?.id)
    if (updated) {
      const index = nodesStore.nodes.findIndex((item) => item.id === updated.id)
      if (index >= 0) nodesStore.nodes[index] = updated
      else nodesStore.nodes.push(updated)
    } else {
      await nodesStore.load(true)
    }
  } catch (cause) {
    modelRefreshError.value = `模型列表刷新失败：${errorMessage(cause)}`
  } finally {
    modelsRetrying.value = false
  }
}

async function chooseModel(value: string): Promise<void> {
  const id = cosId.value
  if (!id || !value || modelBusy.value) return
  if (status.value.offline.offline && !modelOptions.value.length) {
    actionError.value = modelHintText.value
    return
  }
  modelBusy.value = true
  actionError.value = ''
  selectedModel.value = value
  try {
    const patched = await patchAgentConfig(id, { model: value })
    if (patched) cosStore.applyAgentPatch(patched)
    const result = await cosStore.restart()
    if (result?.error) actionError.value = `换模型失败：${result.error}`
    else modelPanelOpen.value = false
  } catch (cause) {
    actionError.value = `换模型失败：${errorMessage(cause)}`
  } finally {
    modelBusy.value = false
  }
}

/* -------------------------------------------------------------------------- */
/* Message page-context link (当时在看)                                       */
/* -------------------------------------------------------------------------- */

function messageContextLabel(url: string): string {
  return pageLabelForUrl(url, sources)
}

function navigateTo(path: string): void {
  if (!path) return
  if (props.onNavigate) {
    props.onNavigate(path)
    return
  }
  if (injectedRouter) {
    void injectedRouter.push(path)
    return
  }
  if (typeof window !== 'undefined') {
    try {
      window.history.pushState({}, '', path)
    } catch {
      // No router/navigation available in this environment.
    }
  }
}

function openViewedPage(url: string | undefined): void {
  if (url) navigateTo(url)
}

function openSettings(): void {
  navigateTo('/settings/cos')
}

/* -------------------------------------------------------------------------- */
/* Window state: outside click, collapsed bar, focus                          */
/* -------------------------------------------------------------------------- */

const chatRoot = ref<HTMLElement | null>(null)

function focusComposer(): void {
  void nextTick(() => {
    const editor = chatRoot.value?.querySelector<HTMLElement>('[data-testid="chat-composer"]')
    if (!editor) return
    editor.focus()
    try {
      const selection = window.getSelection()
      if (!selection) return
      const range = document.createRange()
      range.selectNodeContents(editor)
      range.collapse(false)
      selection.removeAllRanges()
      selection.addRange(range)
    } catch {
      // Selection APIs unavailable (SSR / test env): focus is enough.
    }
  })
}

watch(
  () => chatStore.focusNonce,
  () => focusComposer(),
)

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

function onDocumentPointerDown(event: PointerEvent): void {
  if (!chatStore.open) return
  const target = event.target as Element | null
  if (!target) return
  if (chatRoot.value?.contains(target)) return
  // The topbar CoS toggle owns its own click-to-expand behaviour.
  if (target.closest?.('[data-testid="cos-status-toggle"]')) return
  chatStore.collapse(draftHasContent())
}

function onComposerPointerDown(): void {
  if (chatStore.collapsed) chatStore.expand()
}

function onComposerFocusIn(): void {
  if (chatStore.collapsed) chatStore.expand()
}

/* -------------------------------------------------------------------------- */
/* Keyboard (⌘K opens/focuses CoS Chat; ⌘J toggles; never steals typing)      */
/* -------------------------------------------------------------------------- */

function isTypingTarget(target: EventTarget | null): boolean {
  const element = target as HTMLElement | null
  if (!element || !element.tagName) return false
  const tag = element.tagName.toLowerCase()
  if (tag === 'input' || tag === 'textarea' || tag === 'select') return true
  if (element.isContentEditable) return true
  return Boolean(element.closest?.('input, textarea, select, [contenteditable="true"], [role="textbox"]'))
}

function onShortcutKeydown(event: KeyboardEvent): void {
  if (!(event.metaKey || event.ctrlKey) || event.altKey || event.shiftKey) return
  const key = (event.key || '').toLowerCase()
  if (key !== 'k' && key !== 'j') return
  // Feedback 109: ⌘K / Ctrl+K must still open and focus CoS Chat while the
  // caret is in any input (thread replies, room composer, forms). Only ⌘J
  // stays out of typing targets so it never steals a keystroke.
  if (key === 'j' && isTypingTarget(event.target)) return
  event.preventDefault()
  if (key === 'k') chatStore.openAndFocus()
  else chatStore.toggle()
}

/* -------------------------------------------------------------------------- */
/* Lifecycle                                                                  */
/* -------------------------------------------------------------------------- */

onMounted(() => {
  // Feedback 174: entering any page (including the first visit) never
  // auto-opens CoS Chat; the Boss opens it from the topbar toggle or ⌘K.
  if (typeof window !== 'undefined') {
    window.addEventListener('keydown', onShortcutKeydown)
    document.addEventListener('pointerdown', onDocumentPointerDown)
  }
  if (!initialised.value) void load()
})

onBeforeUnmount(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', onShortcutKeydown)
  }
  if (typeof document !== 'undefined') {
    document.removeEventListener('pointerdown', onDocumentPointerDown)
  }
})

watch(
  () => cosStore.id,
  () => {
    sendError.value = ''
    resetToBottom()
  },
)
</script>

<template>
  <aside
    v-show="chatStore.visible"
    ref="chatRoot"
    class="cos-chat"
    :class="{
      'is-open': chatStore.open,
      'is-collapsed': chatStore.collapsed,
    }"
    data-testid="cos-chat"
    :data-cos-chat-state="chatStore.state"
    :data-cos-chat-pending="chatStore.pending ? 'true' : undefined"
    aria-label="CoS Chat：和 CoS 的对话"
  >
    <div
      v-if="status.state !== 'ok'"
      class="cos-chat-error"
      :data-state="status.state"
      data-testid="cos-chat-error"
      role="alert"
    >
      <div class="cos-chat-error-main">
        <div class="cos-chat-error-copy">
          <p class="cos-chat-error-message" data-testid="cos-chat-error-message">{{ status.message }}</p>
          <p v-if="status.detail" class="cos-chat-error-detail" data-testid="cos-chat-error-detail">{{ status.detail }}</p>
        </div>
        <div class="cos-chat-error-actions">
          <Button
            size="sm"
            data-testid="cos-chat-restart"
            :loading="restarting"
            :disabled="!cosId || restarting || modelBusy"
            :on-click="restartCos"
          >{{ restarting ? '正在重启…' : '重启' }}</Button>
          <Button
            size="sm"
            data-testid="cos-chat-change-model"
            :disabled="!cosId || modelBusy || restarting"
            :on-click="toggleModelPanel"
          >{{ modelPanelOpen ? '收起换模型' : '换模型' }}</Button>
        </div>
      </div>
      <p v-if="actionError" class="cos-chat-error-action" data-testid="cos-chat-error-action" role="alert">{{ actionError }}</p>
      <div
        v-if="modelPanelOpen"
        class="cos-chat-model-panel"
        data-testid="cos-chat-model-panel"
        role="dialog"
        aria-label="给 CoS 换模型"
      >
        <div class="cos-chat-model-head">
          <span class="cos-chat-model-title">
            给 {{ cosName }} 换模型
            <small>当前：{{ cosAgent?.model || cosAgent?.runtime || '—' }}</small>
          </span>
          <button
            type="button"
            class="cos-chat-model-close"
            aria-label="关闭换模型"
            data-testid="cos-chat-model-close"
            @click="modelPanelOpen = false"
          >×</button>
        </div>
        <p v-if="modelBusy" class="cos-chat-model-busy" data-testid="cos-chat-model-saving">正在应用新模型并重启…</p>
        <ModelPicker
          input-label="搜索 CoS 模型"
          :options="modelOptions"
          :model-value="selectedModel"
          :source="modelSource"
          :error="modelError"
          :hint="modelHintText"
          :retrying="modelsRetrying"
          :reset-key="`cos-chat:${cosAgent?.nodeId ?? ''}:${cosRuntime?.id ?? ''}`"
          @update:model-value="chooseModel"
          @retry="retryCosModels"
        />
      </div>
    </div>

    <div
      ref="bodyRef"
      class="cos-chat-body"
      :inert="chatStore.collapsed || undefined"
      :aria-hidden="chatStore.collapsed ? 'true' : undefined"
      @scroll.passive="onScroll"
    >
      <div class="cos-chat-inner">
        <ErrorBanner
          v-if="bossError"
          :message="bossError"
          :on-retry="reload"
          test-id="cos-chat-error-banner"
        />
        <div v-if="loading && !visibleMessages.length" class="cos-chat-loading" aria-hidden="true">
          <span class="skeleton-line"></span>
          <span class="skeleton-line short"></span>
        </div>
        <p v-else-if="!visibleMessages.length && !bossError" class="cos-chat-empty">还没有消息。</p>
        <button
          v-if="hasEarlierMessages"
          type="button"
          class="cos-chat-load-more"
          data-testid="load-earlier"
          :disabled="loadingEarlier"
          @click="loadEarlierMessages()"
        >{{ loadingEarlier ? '加载中…' : '加载更早的消息' }}</button>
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
              >新消息</div>
              <MessageBubble
                :id="'msg-' + entry.message.id"
                :message-id="entry.message.id"
                :room-id="bossRoomId"
                :requests="entry.message.requests"
                :decisions="entry.message.decisions"
                :name="entry.message.name"
                :seed="entry.message.from === 'boss' ? '你' : entry.message.from === 'cos' ? 'cos' : entry.message.name"
                :role="entry.message.from === 'boss' ? 'Boss' : entry.message.from === 'cos' ? 'CoS' : ''"
                :boss-authored="entry.message.bossAuthored"
                :text="entry.message.text"
                :content="entry.message.content"
                :html="entry.message.html"
                :images="entry.message.images"
                :mentions="entry.message.mentions"
                :issue-project-id="messageIssueProjectId(entry.message)"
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
                  @click="retrySend(entry.message.id)"
                >重发</button>
                <button
                  type="button"
                  class="cos-chat-msg-retry"
                  data-testid="message-delete"
                  @click="deleteMessage(entry.message.id)"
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
          <div v-if="thinking" class="cos-typing" role="status" aria-live="polite">
            <span><b>{{ cosName }}</b> 正在整理…</span>
          </div>
        </div>
        <button
          v-if="hasLaterMessages"
          type="button"
          class="cos-chat-load-more"
          data-testid="load-later"
          :disabled="loadingLaterMessages"
          @click="loadLaterMessages()"
        >{{ loadingLaterMessages ? '加载中…' : '加载更多消息' }}</button>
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
            placeholder="对 CoS 说点什么…"
            allow-images
            borderless
            :model-value="draft.html"
            :initial-images="draft.images"
            :initial-reference="draft.reference"
            :draft-key="draftKey"
            :on-update="updateDraftHtml"
            :on-draft-change="updateDraftState"
            :on-send="sendMessage"
            :token-sources="composerTokenSources"
            :skill-ids="bossSkillIds"
            :skill-options="skillOptions"
          />
        </div>
        <div v-if="stopped" class="cos-chat-stopped" role="status">
          CoS 已停止。去
          <a href="/settings/cos" @click.prevent="openSettings">设置 → CoS</a>
          启动后再发消息。
        </div>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.cos-chat {
  position: fixed;
  z-index: 40;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  display: flex;
  flex-direction: column;
  width: 600px;
  max-width: calc(100vw - 32px);
  height: min(720px, calc(100dvh - 32px));
  max-height: calc(100dvh - 32px);
  min-width: 0;
  min-height: 0;
  border: 1px solid var(--hair-strong);
  border-radius: 14px;
  background: var(--sheet);
  box-shadow: var(--shadow);
  overflow: hidden;
  color: var(--ink);
  /* Feedback 133/175: opening paints the prepared window on the first frame
     (no expand animation); the collapse transition lives on .is-collapsed. */
}
/* Collapsed: a compact input bar resting near the bottom of the viewport,
   leaving a real gap to the bottom edge (feedback 092 — never half cut off). */
.cos-chat.is-collapsed {
  z-index: 39;
  width: 440px;
  height: auto;
  transform: translate(-50%, calc(50dvh - 100% - 24px));
  /* Feedback 175: only the input bar shrinks + drops; width and transform run
     together with no delay (the chat body disappears immediately). */
  transition:
    transform .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    width .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    max-width .22s var(--ease, cubic-bezier(.22, .61, .36, 1));
}
.cos-chat-error {
  position: relative;
  flex: 0 0 auto;
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--red);
  background: var(--red-soft);
}
.cos-chat.is-collapsed .cos-chat-error { display: none; }
.cos-chat-error-main {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}
.cos-chat-error-copy { min-width: 0; display: grid; gap: 2px; flex: 1 1 140px; }
.cos-chat-error-message { font-size: 11.5px; font-weight: 600; line-height: 1.5; color: var(--ink); }
.cos-chat-error-detail { font-size: 10px; line-height: 1.5; color: var(--ink-2); overflow-wrap: anywhere; }
.cos-chat-error-actions { display: flex; align-items: center; gap: var(--space-1-5); flex: 0 0 auto; }
.cos-chat-error-action { font-size: 10.5px; line-height: 1.5; color: var(--red); }
.cos-chat-model-panel {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: 8px;
  background: var(--sheet);
  box-shadow: var(--shadow);
}
.cos-chat-model-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-2); }
.cos-chat-model-title { display: grid; gap: 2px; font-size: 12px; font-weight: 600; color: var(--ink); }
.cos-chat-model-title small { font-size: 10px; font-weight: 400; color: var(--muted); }
.cos-chat-model-close {
  border: 0;
  background: none;
  color: var(--muted);
  font-size: 15px;
  line-height: 1;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.cos-chat-model-close:hover { color: var(--ink); }
.cos-chat-model-busy { font-size: 11px; color: var(--amber); }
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
.cos-chat.is-collapsed .cos-chat-body {
  display: none;
}
.cos-chat-inner { width: 100%; min-width: 0; }
.cos-chat-loading { display: grid; gap: var(--space-2); padding: var(--space-4) 0; }
.cos-chat-empty { margin: var(--space-3) 0; font-size: 11px; color: var(--muted); }
.cos-chat-load-more {
  display: block;
  margin: 0 auto var(--space-2);
  border: 1px solid var(--hair-strong);
  border-radius: 999px;
  background: transparent;
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.6;
  padding: 2px var(--space-2);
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
/* Feedback 130: tighter message rhythm (18px -> 12px between messages plus a
   6px margin, ~1/3 less than before) while staying readable. */
.cos-chat-timeline { gap: var(--space-3); }
/* CoS and Boss messages carry no avatars in the floating chat. */
.cos-chat-timeline :deep(.msg-avatar-wrap) { display: none; }
.cos-chat-timeline :deep(.msg-time) { font-size: 12px; }
.cos-typing {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--muted);
  font-size: 11px;
}
.cos-chat-msg-context {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin: -4px 0 var(--space-2) 0;
  padding: 2px var(--space-2);
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet-2);
  color: var(--muted);
  font-size: 10px;
  line-height: 1.55;
  cursor: pointer;
  text-align: left;
}
.cos-chat-msg-context:hover { border-color: var(--copper); color: var(--copper-ink); }
/* CoS page_router flip record: a small clickable line returning to beforeUrl. */
.cos-chat-page-flip {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 5px;
  max-width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: 10px;
  line-height: 1.55;
  text-align: left;
  cursor: pointer;
}
.cos-chat-page-flip:hover { color: var(--copper-ink); text-decoration: underline; }
.cos-chat-page-flip:focus-visible { outline: 2px solid var(--copper); outline-offset: 2px; border-radius: 3px; }
.cos-chat-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: -6px 0 var(--space-2) 0;
  font-size: 10.5px;
  color: var(--red);
}
.cos-chat-msg-retry {
  border: 1px solid currentColor;
  border-radius: 4px;
  background: none;
  color: inherit;
  font-size: 10px;
  line-height: 1.5;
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
.cos-chat.is-collapsed .cos-chat-composer { border-top: 0; }
.cos-chat-send-error { margin: 0 0 var(--space-1-5); font-size: 11px; color: var(--red); line-height: 1.5; }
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
  border-radius: 8px;
  padding: var(--space-2) var(--space-3);
  font-size: 11px;
  color: var(--muted);
  background: var(--sheet-2);
}
.cos-chat-stopped a { color: var(--copper-ink); text-decoration: underline; }
.cos-chat :deep(.composer) { padding: 0; border: 0; background: none; }
.cos-chat :deep(.composer-box) { padding: 0; }
.cos-chat :deep(.ui-message__body) { min-width: 0; }
</style>
