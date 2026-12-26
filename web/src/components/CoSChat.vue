<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { Agent } from '../api/types'
import type { ComposerPayload, ComposerToken } from '../types'
import type { LeaderMessage } from '../lib/leaderView'
import { patchAgentConfig } from '../api/agents'
import { errorMessage } from '../api/client'
import { refreshNodeModels } from '../api/nodes'
import { useChatScroll } from '../composables/useChatScroll'
import { useBossRoom } from '../composables/useLeaderRoom'
import { useRoomDraft } from '../composables/useRoomDraft'
import { useViewContextSync } from '../composables/useViewContextSync'
import { appendQuoteHtml, quoteReferenceCard } from '../lib/chatQuoteDraft'
import type { ReferenceCard } from '../lib/referenceCards'
import {
  COS_CHAT_MIN_HEIGHT,
  COS_CHAT_MIN_WIDTH,
  clampChatWindowRect,
  currentViewport,
  readChatWindowRect,
  writeChatWindowRect,
  type ChatWindowRect,
} from '../lib/cosChatWindow'
import { resolveCosStatus } from '../lib/cosStatus'
import { pageLabelForUrl } from '../lib/pageContext'
import {
  modelErrorForRuntime,
  modelHintForRuntime,
  modelOptionsForRuntime,
  modelSourceForRuntime,
  nodeRuntimeOptions,
  type NodeRuntimeOption,
} from '../lib/nodeRuntimes'
import { useChatQuoteStore } from '../stores/chatQuotes'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useCosChatLayoutStore } from '../stores/cosChatLayout'
import { useNodesStore } from '../stores/nodes'
import { useViewContextStore } from '../stores/viewContext'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import ErrorBanner from './ui/ErrorBanner.vue'
import Icon from './Icon.vue'
import MessageBubble from './ui/MessageBubble.vue'
import ModelPicker from './ui/ModelPicker.vue'
import Tag from './ui/Tag.vue'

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
const nodesStore = useNodesStore()
const chatStore = useCosChatStore()
const chatLayout = useCosChatLayoutStore()
const quoteStore = useChatQuoteStore()
const viewContext = useViewContextStore()
const { pageLabel, routeFullPath, sources } = useViewContextSync()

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
const composerRef = ref<{ insertReference?: (card: ReferenceCard) => void } | null>(null)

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
  { immediate: true },
)

/* -------------------------------------------------------------------------- */
/* Page context chip / send payload                                           */
/* -------------------------------------------------------------------------- */

const contextEnabled = ref(true)

function cancelContext(): void {
  contextEnabled.value = false
}

function restoreContext(): void {
  contextEnabled.value = true
}

watch(routeFullPath, () => {
  contextEnabled.value = true
})

/* -------------------------------------------------------------------------- */
/* Message stream + scroll                                                    */
/* -------------------------------------------------------------------------- */

const visibleMessages = computed<LeaderMessage[]>(() =>
  messages.value.filter((message) => (message as LeaderMessage).kind !== 'decision'),
)

const bossSkillIds = computed(() => {
  const skills = cosView.value?.skills ?? cosStore.skills ?? []
  return skills.length ? skills : ['__none__']
})

const composerTokenSources = computed(() => [
  {
    type: 'mention',
    label: '成员',
    items: [
      {
        type: 'mention',
        id: cosStore.id || 'cos',
        label: cosName.value,
        description: '助理 / 文书',
      },
    ] as ComposerToken[],
  },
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
  const context = contextEnabled.value
    ? { viewId: viewContext.viewId, viewUrl: viewContext.viewUrl }
    : {}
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
/* Floating geometry: default right dock, drag, resize, persistence, clamp    */
/* -------------------------------------------------------------------------- */

const windowRect = ref<ChatWindowRect>(readChatWindowRect())
const windowStyle = computed(() => ({
  left: `${windowRect.value.x}px`,
  top: `${windowRect.value.y}px`,
  width: `${windowRect.value.width}px`,
  height: `${windowRect.value.height}px`,
}))

type InteractionMode = 'move' | 'resize'
interface WindowInteraction {
  mode: InteractionMode
  startX: number
  startY: number
  startRect: ChatWindowRect
}
let interaction: WindowInteraction | null = null

function persistRect(): void {
  writeChatWindowRect({ ...windowRect.value })
}

function onWindowPointerMove(event: PointerEvent): void {
  if (!interaction) return
  const clientX = Number(event.clientX) || 0
  const clientY = Number(event.clientY) || 0
  const dx = clientX - interaction.startX
  const dy = clientY - interaction.startY
  const start = interaction.startRect
  const next =
    interaction.mode === 'move'
      ? { ...start, x: start.x + dx, y: start.y + dy }
      : {
          ...start,
          width: Math.max(COS_CHAT_MIN_WIDTH, start.width + dx),
          height: Math.max(COS_CHAT_MIN_HEIGHT, start.height + dy),
        }
  windowRect.value = clampChatWindowRect(next, currentViewport())
  persistRect()
}

function stopInteraction(): void {
  if (!interaction) return
  interaction = null
  if (typeof window !== 'undefined') {
    window.removeEventListener('pointermove', onWindowPointerMove)
    window.removeEventListener('pointerup', stopInteraction)
    window.removeEventListener('pointercancel', stopInteraction)
    window.removeEventListener('blur', stopInteraction)
  }
  if (typeof document !== 'undefined') {
    document.body.style.userSelect = ''
    document.body.style.cursor = ''
  }
  persistRect()
}

function beginInteraction(event: PointerEvent, mode: InteractionMode): void {
  if (event.button !== undefined && event.button !== 0) return
  if (mode === 'move') {
    const target = event.target as HTMLElement | null
    if (target?.closest?.('button, a, input, textarea, select, [contenteditable="true"]')) return
  }
  event.preventDefault?.()
  interaction = {
    mode,
    startX: Number(event.clientX) || 0,
    startY: Number(event.clientY) || 0,
    startRect: { ...windowRect.value },
  }
  if (typeof window !== 'undefined') {
    window.addEventListener('pointermove', onWindowPointerMove)
    window.addEventListener('pointerup', stopInteraction)
    window.addEventListener('pointercancel', stopInteraction)
    window.addEventListener('blur', stopInteraction)
  }
  if (typeof document !== 'undefined') {
    document.body.style.userSelect = 'none'
    document.body.style.cursor = mode === 'move' ? 'grabbing' : 'nwse-resize'
  }
}

function startDrag(event: PointerEvent): void {
  beginInteraction(event, 'move')
}

function startResize(event: PointerEvent): void {
  beginInteraction(event, 'resize')
}

function onWindowResize(): void {
  windowRect.value = clampChatWindowRect(windowRect.value, currentViewport())
  persistRect()
}

/* -------------------------------------------------------------------------- */
/* Document page dock linkage                                                 */
/* -------------------------------------------------------------------------- */

const isDocsRoute = computed(() => {
  const path = viewContext.viewPath || ''
  if (/^\/projects\/[^/]+\/docs(?:\/|$)/.test(path)) return true
  return pageLabelForUrl(viewContext.viewUrl, sources) === '文档' && Boolean(viewContext.viewPath)
})

function syncDock(): void {
  const docked = Boolean(chatStore.open && isDocsRoute.value)
  chatLayout.setCosChatDocked(docked)
  if (docked) chatLayout.setCosChatDockWidth(windowRect.value.width)
}

watch(
  [() => chatStore.open, isDocsRoute, () => windowRect.value.width],
  syncDock,
  { immediate: true },
)

/* -------------------------------------------------------------------------- */
/* Keyboard (⌘J toggle; never steals typing/search)                           */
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
  if ((event.key || '').toLowerCase() !== 'j') return
  if (isTypingTarget(event.target)) return
  if (typeof document !== 'undefined' && document.querySelector('[data-testid="search-overlay"]')) return
  event.preventDefault()
  chatStore.toggle()
}

/* -------------------------------------------------------------------------- */
/* Lifecycle                                                                  */
/* -------------------------------------------------------------------------- */

onMounted(() => {
  if (typeof window !== 'undefined') {
    window.addEventListener('keydown', onShortcutKeydown)
    window.addEventListener('resize', onWindowResize)
  }
  windowRect.value = clampChatWindowRect(windowRect.value, currentViewport())
  syncDock()
  if (!initialised.value) void load()
})

onBeforeUnmount(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', onShortcutKeydown)
    window.removeEventListener('resize', onWindowResize)
  }
  stopInteraction()
  chatLayout.setCosChatDocked(false)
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
    v-show="chatStore.open"
    class="cos-chat"
    :style="windowStyle"
    data-testid="cos-chat"
    data-cos-chat-state="open"
    aria-label="CoS Chat：和 CoS 的对话"
  >
    <header
      class="cos-chat-head"
      data-testid="cos-chat-drag-handle"
      title="拖动移动"
      @pointerdown="startDrag"
    >
      <div class="cos-chat-title">
        <Avatar :name="cosName" seed="cos" size="sm" />
        <strong class="cos-chat-name">{{ cosName }}</strong>
        <Tag>CoS</Tag>
        <span class="cos-chat-viewing" data-testid="cos-chat-viewing">在看 {{ pageLabel }}</span>
      </div>
      <button
        type="button"
        class="cos-chat-collapse"
        data-testid="cos-chat-collapse"
        aria-label="收起 CoS Chat"
        title="收起（⌘J）"
        @click.stop="chatStore.setOpen(false)"
      >–</button>
    </header>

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

    <div ref="bodyRef" class="cos-chat-body" @scroll.passive="onScroll">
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
          <template v-for="message in visibleMessages" :key="message.id">
            <div
              v-if="firstUnreadId === message.id"
              class="new-messages-divider"
              data-testid="new-messages-divider"
              role="separator"
            >新消息</div>
            <MessageBubble
              :id="'msg-' + message.id"
              :message-id="message.id"
              :room-id="bossRoomId"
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
              :reference="message.reference"
              :on-ref-quote="quoteReference"
              :tone="message.from === 'boss' ? 'boss' : message.from === 'cos' ? 'cos' : 'leader'"
              :at="message.at"
              :pending="message.pending"
            />
            <button
              v-if="message.viewUrl"
              type="button"
              class="cos-chat-msg-context"
              data-testid="cos-chat-message-context"
              :data-view-url="message.viewUrl"
              :title="`回到 ${message.viewUrl}`"
              @click="openViewedPage(message.viewUrl)"
            >
              <Icon name="site" :size="11" />
              <span>当时在看 {{ messageContextLabel(message.viewUrl) }}</span>
            </button>
            <div v-if="message.failed" class="cos-chat-msg-fail" role="alert">
              <span>发送失败{{ message.errorText ? `：${message.errorText}` : '' }}</span>
              <button
                type="button"
                class="cos-chat-msg-retry"
                data-testid="message-retry"
                @click="retrySend(message.id)"
              >重发</button>
              <button
                type="button"
                class="cos-chat-msg-retry"
                data-testid="message-delete"
                @click="deleteMessage(message.id)"
              >删除</button>
            </div>
          </template>
          <div v-if="thinking" class="cos-typing" role="status" aria-live="polite">
            <Avatar :name="cosName" seed="cos" size="lg" />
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

    <div class="cos-chat-composer">
      <div class="cos-chat-inner">
        <p v-if="sendError" class="cos-chat-send-error" role="alert">{{ sendError }}</p>
        <div
          v-if="contextEnabled"
          class="cos-chat-context-chip"
          data-testid="cos-chat-context-chip"
        >
          <Icon name="site" :size="11" />
          <span class="cos-chat-context-label" data-testid="cos-chat-context-label">正在看：{{ pageLabel }}</span>
          <button
            type="button"
            class="cos-chat-context-cancel"
            data-testid="cos-chat-context-cancel"
            aria-label="取消页面上下文"
            title="这次不带页面上下文"
            @click="cancelContext"
          >×</button>
        </div>
        <div
          v-else
          class="cos-chat-context-chip is-cancelled"
          data-testid="cos-chat-context-cancelled"
        >
          <span>已取消页面上下文</span>
          <button
            type="button"
            class="cos-chat-context-restore"
            data-testid="cos-chat-context-restore"
            @click="restoreContext"
          >恢复</button>
        </div>
        <Composer
          v-if="!stopped"
          ref="composerRef"
          placeholder="对 CoS 说点什么…"
          allow-images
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
        <div v-else class="cos-chat-stopped" role="status">
          CoS 已停止。去
          <a href="/settings/cos" @click.prevent="openSettings">设置 → CoS</a>
          启动后再发消息。
        </div>
      </div>
    </div>

    <div
      class="cos-chat-resize"
      data-testid="cos-chat-resize"
      title="拖动调整大小"
      aria-hidden="true"
      @pointerdown.stop.prevent="startResize"
    ></div>
  </aside>
</template>

<style scoped>
.cos-chat {
  position: fixed;
  z-index: 40;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border: 1px solid var(--hair-strong);
  border-radius: 12px;
  background: var(--sheet);
  box-shadow: var(--shadow);
  overflow: hidden;
  color: var(--ink);
}
.cos-chat-head {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet-2);
  cursor: grab;
  user-select: none;
  touch-action: none;
}
.cos-chat-head:active { cursor: grabbing; }
.cos-chat-title {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.cos-chat-name {
  font-family: var(--serif);
  font-size: 15px;
  font-weight: 600;
  line-height: 1.2;
  white-space: nowrap;
}
.cos-chat-viewing {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9.5px;
  letter-spacing: .02em;
}
.cos-chat-collapse {
  flex: 0 0 auto;
  width: 24px;
  height: 24px;
  border: 1px solid var(--hair);
  border-radius: 6px;
  background: var(--sheet);
  color: var(--muted);
  font-size: 15px;
  line-height: 1;
  cursor: pointer;
}
.cos-chat-collapse:hover { border-color: var(--ink-2); color: var(--ink); }
.cos-chat-error {
  position: relative;
  flex: 0 0 auto;
  display: grid;
  gap: var(--space-1-5);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--red);
  background: var(--red-soft);
}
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
  overflow: auto;
  padding: var(--space-3) var(--space-3-5);
  position: relative;
}
.cos-chat-inner { width: 100%; min-width: 0; }
.cos-chat-loading { display: grid; gap: var(--space-2); padding: var(--space-4) 0; }
.cos-chat-empty { margin: var(--space-5) 0; font-size: 11px; color: var(--muted); }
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
.cos-chat-timeline :deep(.msg) { margin-bottom: var(--space-3); }
.cos-chat-timeline :deep(.msg-time) { font-size: 9.5px; }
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
  margin: -4px 0 var(--space-3) 44px;
  padding: 2px var(--space-2);
  max-width: calc(100% - 44px);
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
.cos-chat-msg-fail {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: -6px 0 var(--space-3) 44px;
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
  padding: var(--space-2) var(--space-3) var(--space-3);
}
.cos-chat-send-error { margin: 0 0 var(--space-1-5); font-size: 11px; color: var(--red); line-height: 1.5; }
.cos-chat-context-chip {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  margin-bottom: var(--space-1-5);
  padding: 2px var(--space-2);
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet-2);
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9.5px;
  line-height: 1.6;
  min-width: 0;
}
.cos-chat-context-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1 1 auto;
}
.cos-chat-context-cancel,
.cos-chat-context-restore {
  flex: 0 0 auto;
  border: 0;
  background: none;
  color: var(--muted);
  font-size: 11px;
  line-height: 1;
  padding: 0 var(--space-1);
  cursor: pointer;
}
.cos-chat-context-cancel:hover,
.cos-chat-context-restore:hover { color: var(--ink); }
.cos-chat-context-chip.is-cancelled { justify-content: space-between; color: var(--muted); }
.cos-chat-stopped {
  border: 1px dashed var(--hair-strong);
  border-radius: 8px;
  padding: var(--space-2) var(--space-3);
  font-size: 11px;
  color: var(--muted);
  background: var(--sheet-2);
}
.cos-chat-stopped a { color: var(--copper-ink); text-decoration: underline; }
.cos-chat-resize {
  position: absolute;
  right: 0;
  bottom: 0;
  width: 16px;
  height: 16px;
  cursor: nwse-resize;
  background: linear-gradient(135deg, transparent 0 55%, var(--hair-strong) 55% 62%, transparent 62% 70%, var(--hair-strong) 70% 77%, transparent 77%);
  touch-action: none;
}
.cos-chat :deep(.composer) { padding: 0; border: 0; background: none; }
.cos-chat :deep(.composer-box) { padding: var(--space-2); }
.cos-chat :deep(.ui-message__body) { min-width: 0; }
</style>
