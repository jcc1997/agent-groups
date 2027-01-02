<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { ComposerPayload, CoS } from '../types'
import { cosStatusOf } from '../lib/leaderView'
import { projectIdFromUrl } from '../lib/issueRefs'
import { pageLabelForUrl, pageLabelWithAnchor } from '../lib/pageContext'
import {
  COS_CHAT_PROJECT_STORAGE_KEY,
  clearStoredProjectPreference,
  readStoredProjectPreference,
  writeStoredProjectPreference,
} from '../lib/projectPreference'
import { useBossRoom } from '../composables/useLeaderRoom'
import { useCosModelControl } from '../composables/useCosModelControl'
import { useViewContextSync } from '../composables/useViewContextSync'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { usePageRouterStore } from '../stores/pageRouter'
import { useProjectsStore } from '../stores/projects'
import { useViewContextStore } from '../stores/viewContext'
import BossConversation from './BossConversation.vue'
import Button from './ui/Button.vue'
import ModelPicker from './ui/ModelPicker.vue'

/**
 * CoS Chat floating window shell (PRD 6.1 / 6.2 / 4.9).
 *
 * Mounted in the desktop shell outside route content so the unique Boss room
 * conversation, its draft, images, reference and scroll position survive page
 * changes. The conversation itself lives in `BossConversation`; this shell
 * owns the window state, CoS model recovery panel, page context and keyboard
 * shortcuts.
 */
const props = defineProps<{
  onNavigate?: (path: string) => void
}>()

const injectedRouter = useRouter() as ReturnType<typeof useRouter> | undefined
const cosStore = useCoSStore()
const chatStore = useCosChatStore()
const pageRouter = usePageRouterStore()
const projects = useProjectsStore()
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

const conversationCos = computed<CoS>(() => {
  const view = cosView.value
  if (view) {
    return {
      ...view,
      id: cosId.value,
      name: cosName.value,
      skills: view.skills ?? cosStore.skills ?? [],
      status: stopped.value ? 'stopped' : view.status,
    }
  }
  return {
    id: cosId.value,
    name: cosName.value,
    runtime: cosStore.agent?.runtime ?? '',
    skills: cosStore.skills ?? [],
    status: stopped.value ? 'stopped' : cosStatusOf(cosStore.agent?.status),
    messages: [],
  }
})

const {
  status,
  cosAgent,
  modelOptions,
  modelSource,
  modelError,
  modelHintText,
  modelsRetrying,
  modelPanelOpen,
  selectedModel,
  modelBusy,
  restarting,
  actionError,
  modelResetKey,
  toggleModelPanel,
  restartCos,
  retryCosModels,
  chooseModel,
} = useCosModelControl({ resetKeyPrefix: 'cos-chat' })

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

/* -------------------------------------------------------------------------- */
/* Page context                                                               */
/* -------------------------------------------------------------------------- */

/* Page context is always attached on send; the chip only showed what the Boss
   is viewing and was removed (feedback 134). */
const routeProjectId = computed(() => projectIdFromUrl(viewContext.viewUrl))

/* Feedback 236: a small project switcher in the chat header. It starts on the
   routed project and lets the Boss override it for the next send.
   #134: the Boss's last choice is remembered in localStorage and wins on a
   reload, so 「不指定项目」 / a manual pick is not reset by the routed default. */
const storedProject = readStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY)
const selectedProjectId = ref(storedProject.present ? storedProject.value : routeProjectId.value)
const selectedProject = computed(() =>
  projects.projects.find((project) => project.id === selectedProjectId.value),
)

function rememberProject(id: string): void {
  writeStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY, id)
}

// In-app navigation to a project page still follows the route and remembers it;
// leaving a project page (no routed project) keeps the current choice.
watch(routeProjectId, (id) => {
  if (!id || id === selectedProjectId.value) return
  selectedProjectId.value = id
  rememberProject(id)
})

// A remembered project that no longer exists falls back to the routed default
// (or 不指定项目) and the stale value is dropped; only a loaded list can tell.
watch(
  [() => projects.loaded, () => projects.projects],
  () => {
    if (!projects.loaded) return
    const id = selectedProjectId.value
    if (!id) return
    if (projects.projects.some((project) => project.id === id)) return
    clearStoredProjectPreference(COS_CHAT_PROJECT_STORAGE_KEY)
    selectedProjectId.value = routeProjectId.value || ''
  },
  { immediate: true },
)

function onProjectSelect(event: Event): void {
  const id = (event.target as HTMLSelectElement).value
  selectedProjectId.value = id
  rememberProject(id)
}

function pageFlipLabel(url: string): string {
  return pageLabelWithAnchor(url, sources)
}

function messageContextLabel(url: string): string {
  return pageLabelForUrl(url, sources)
}

/* -------------------------------------------------------------------------- */
/* Unread while collapsed                                                     */
/* -------------------------------------------------------------------------- */

const seenCosIds = new Set<string>()
let unreadSeeded = false
watch(
  [() => messages.value, initialised],
  ([list, ready]) => {
    if (!unreadSeeded) {
      // The immediate run happens while the boss room is still loading
      // (empty list, not initialised yet). Wait for the first load to settle
      // so existing history becomes the seen baseline instead of counting as
      // unread after every refresh (feedback 226).
      if (!ready && list.length === 0) return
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
/* Send (page context included)                                               */
/* -------------------------------------------------------------------------- */

function sendFromConversation(payload: ComposerPayload): Promise<string | null> {
  const context = { viewId: viewContext.viewId, viewUrl: viewContext.viewUrl }
  return Promise.resolve(send(withProjectContext(payload), context))
}

// Feedback #102: the project context travels as structured message data
// (projectId/projectName), never glued onto the message text. No project is
// selected -> no context fields are attached.
function withProjectContext(payload: ComposerPayload): ComposerPayload {
  const id = selectedProjectId.value.trim()
  const name = selectedProject.value?.name?.trim() ?? ''
  if (!id && !name) return payload
  const data: Record<string, unknown> = { ...(payload.data ?? {}) }
  if (id) data.projectId = id
  if (name) data.projectName = name
  return { ...payload, data }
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

function onDocumentPointerDown(event: PointerEvent): void {
  if (!chatStore.open) return
  const target = event.target as Element | null
  if (!target) return
  if (chatRoot.value?.contains(target)) return
  // The topbar CoS toggle owns its own click-to-expand behaviour.
  if (target.closest?.('[data-testid="cos-status-toggle"]')) return
  // The image viewer is teleported to <body>; pointerdowns inside it belong to
  // the preview (close/overlay/prev/next), not to an outside click (issue 120).
  if (target.closest?.('[data-testid="msg-image-viewer"]')) return
  // Feedback #003: outside click always falls back to the persistent input
  // bar, even with an empty composer. Only the header 「-」 fully closes it.
  chatStore.collapse()
}

function onComposerPointerDown(): void {
  if (chatStore.collapsed) chatStore.expand()
}

function onComposerFocusIn(): void {
  if (chatStore.collapsed) chatStore.expand()
}

/** <=720 (issue #125 M6): while the sheet is open, make the page behind it inert. */
function syncPageInert(): void {
  if (typeof document === 'undefined' || typeof window === 'undefined') return
  const narrow = window.matchMedia?.('(max-width: 720px)').matches ?? false
  const main = document.querySelector<HTMLElement>('.main')
  if (main) main.inert = Boolean(chatStore.open && narrow)
}

watch(() => chatStore.open, syncPageInert)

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
  void projects.loadProjects()
})

onBeforeUnmount(() => {
  if (typeof window !== 'undefined') {
    window.removeEventListener('keydown', onShortcutKeydown)
  }
  if (typeof document !== 'undefined') {
    document.removeEventListener('pointerdown', onDocumentPointerDown)
  }
})
</script>

<template>
  <div
    v-if="chatStore.open"
    class="cos-chat-scrim"
    data-testid="cos-chat-scrim"
    aria-hidden="true"
  ></div>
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
    <div class="cos-chat-project-header" data-testid="cos-chat-project-header">
      <label class="cos-chat-project-label" for="cos-chat-project-select">项目</label>
      <select
        id="cos-chat-project-select"
        class="cos-chat-project-select"
        data-testid="cos-chat-project-select"
        aria-label="切换 CoS 对话项目"
        @change="onProjectSelect"
      >
        <option value="" :selected="selectedProjectId === ''">不指定项目</option>
        <option
          v-for="project in projects.projects"
          :key="project.id"
          :value="project.id"
          :selected="project.id === selectedProjectId"
        >{{ project.name }}</option>
      </select>
      <button
        type="button"
        class="cos-chat-minimize"
        data-testid="cos-chat-minimize"
        aria-label="关闭 CoS 对话窗"
        title="关闭 CoS 对话窗（点外面只收起到输入栏）"
        @click="chatStore.close()"
      >-</button>
    </div>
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
          :reset-key="modelResetKey"
          @update:model-value="chooseModel"
          @retry="retryCosModels"
        />
      </div>
    </div>

    <BossConversation
      :cos="conversationCos"
      :room-id="bossRoomId"
      :messages="messages"
      :thinking="thinking"
      :loading="loading"
      :error="bossError"
      :skill-options="skillOptions"
      :has-earlier="hasEarlierMessages"
      :has-later="hasLaterMessages"
      :loading-earlier="loadingEarlier"
      :loading-later="loadingLaterMessages"
      :unread-from-seq="unreadFromSeq"
      :flips="pageRouter.flips"
      :collapsed="chatStore.collapsed"
      :fallback-project-id="routeProjectId"
      :message-context-label="messageContextLabel"
      :page-flip-label="pageFlipLabel"
      :on-load-earlier="loadEarlierMessages"
      :on-load-later="loadLaterMessages"
      :on-retry="reload"
      :on-retry-message="retrySend"
      :on-delete-message="deleteMessage"
      :on-send="sendFromConversation"
      :on-open-settings="openSettings"
      :on-navigate="navigateTo"
      :on-composer-pointer-down="onComposerPointerDown"
      :on-composer-focus-in="onComposerFocusIn"
    />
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
  border-radius: var(--radius-14);
  background: var(--sheet);
  box-shadow: var(--shadow);
  overflow: hidden;
  color: var(--ink);
  /* Feedback #003: expanding and collapsing both animate the window frame
     (width/position/height); the body still switches instantly. */
  interpolate-size: allow-keywords;
  transition:
    transform .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    width .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    max-width .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    height .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    border-radius .22s var(--ease, cubic-bezier(.22, .61, .36, 1));
}
/* Collapsed: a compact input bar resting near the bottom of the viewport,
   leaving a real gap to the bottom edge (feedback 092 — never half cut off). */
.cos-chat.is-collapsed {
  z-index: 39;
  width: 440px;
  height: auto;
  transform: translate(-50%, calc(50dvh - 100% - 24px));
  /* Feedback 175/#003: only the input bar shrinks + drops; width and transform
     run together with no delay (the chat body disappears immediately). */
  transition:
    transform .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    width .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    max-width .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    height .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
    border-radius .22s var(--ease, cubic-bezier(.22, .61, .36, 1));
}
.cos-chat-project-header {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
  padding: var(--space-1-5) var(--space-3);
  border-bottom: 1px solid var(--hair);
  background: var(--sheet);
}
.cos-chat.is-collapsed .cos-chat-project-header { display: none; }
.cos-chat-project-label {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: var(--font-size-10-5);
  line-height: var(--line-height-base);
  white-space: nowrap;
}
.cos-chat-project-select {
  flex: 0 1 auto;
  min-width: 0;
  max-width: 100%;
  border: 1px solid var(--hair);
  border-radius: var(--radius-md);
  background: var(--sheet-2);
  color: var(--ink);
  font-size: var(--font-size-sm);
  line-height: var(--line-height-base);
  padding: var(--space-0-5) var(--space-1-5);
  cursor: pointer;
}
.cos-chat-project-select:hover { border-color: var(--copper); }
.cos-chat-project-select:focus-visible { outline: 2px solid var(--copper); outline-offset: 1px; }
/* Feedback #003: the rightmost 「-」 is the only control that fully closes the
   window; outside clicks just fall back to the input bar. */
.cos-chat-minimize {
  flex: 0 0 auto;
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-15);
  line-height: var(--line-height-1);
  cursor: pointer;
}
.cos-chat-minimize:hover { background: var(--sheet-2); color: var(--ink); }
.cos-chat-minimize:focus-visible { outline: 2px solid var(--copper); outline-offset: 1px; }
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
.cos-chat-error-copy { min-width: 0; display: grid; gap: var(--space-0-5); flex: 1 1 140px; }
.cos-chat-error-message { font-size: var(--font-size-11-5); font-weight: var(--font-weight-semibold); line-height: var(--line-height-base); color: var(--ink); }
.cos-chat-error-detail { font-size: var(--font-size-xs); line-height: var(--line-height-base); color: var(--ink-2); overflow-wrap: anywhere; }
.cos-chat-error-actions { display: flex; align-items: center; gap: var(--space-1-5); flex: 0 0 auto; }
.cos-chat-error-action { font-size: var(--font-size-10-5); line-height: var(--line-height-base); color: var(--red); }
.cos-chat-model-panel {
  display: grid;
  gap: var(--space-2);
  padding: var(--space-2-5);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-lg);
  background: var(--sheet);
  box-shadow: var(--shadow);
}
.cos-chat-model-head { display: flex; align-items: flex-start; justify-content: space-between; gap: var(--space-2); }
.cos-chat-model-title { display: grid; gap: var(--space-0-5); font-size: var(--font-size-md); font-weight: var(--font-weight-semibold); color: var(--ink); }
.cos-chat-model-title small { font-size: var(--font-size-xs); font-weight: var(--font-weight-regular); color: var(--muted); }
.cos-chat-model-close {
  border: 0;
  background: none;
  color: var(--muted);
  font-size: var(--font-size-15);
  line-height: var(--line-height-1);
  padding: 0 var(--space-1);
  cursor: pointer;
}
.cos-chat-model-close:hover { color: var(--ink); }
.cos-chat-model-busy { font-size: var(--font-size-sm); color: var(--amber); }

/* <=720 (issue #125 M6): the floating window becomes a bottom sheet so the
   page (room) composer no longer peeks out below it; a scrim blocks the page
   behind it; the collapsed draft bar sits above the MobileNav tab bar. */
.cos-chat-scrim { display: none; }
@media (max-width: 720px) {
  .cos-chat-scrim {
    display: block;
    position: fixed;
    left: 0;
    right: 0;
    /* The phone topbar is 48px (issue #125 A-10) + the notch safe-area inset. */
    top: calc(48px + var(--safe-top, 0px));
    bottom: 0;
    z-index: 39;
    background: rgba(12, 14, 20, .32);
  }
  .cos-chat {
    top: auto;
    bottom: 0;
    left: 0;
    right: 0;
    width: 100%;
    max-width: none;
    height: min(88dvh, calc(100dvh - 48px - var(--safe-top, 0px)));
    max-height: calc(100dvh - 48px - var(--safe-top, 0px));
    transform: none;
    border-radius: 14px 14px 0 0;
    border-bottom: 0;
    padding-bottom: var(--safe-bottom, 0px);
    transition:
      bottom .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      left .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      right .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      height .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      border-radius .22s var(--ease, cubic-bezier(.22, .61, .36, 1));
  }
  .cos-chat.is-collapsed {
    top: auto;
    left: var(--space-2);
    right: var(--space-2);
    bottom: calc(56px + var(--safe-bottom, 0px) + var(--space-2));
    width: auto;
    max-width: none;
    height: auto;
    transform: none;
    border-radius: 14px;
    padding-bottom: 0;
    transition:
      bottom .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      left .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      right .22s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      height .24s var(--ease, cubic-bezier(.22, .61, .36, 1)),
      border-radius .22s var(--ease, cubic-bezier(.22, .61, .36, 1));
  }
  .cos-chat-minimize {
    width: 44px;
    height: 44px;
    margin-right: calc(-1 * var(--space-2));
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .cos-chat-project-label,
  .cos-chat-error-detail,
  .cos-chat-error-action,
  .cos-chat-model-title small {
    font-size: 11px;
  }
}
/* issue #136 (<=720): the CoS project select matches the phone control height. */
@media (max-width: 720px) {
  .cos-chat-project-select { min-height: var(--control-height); }
  /* issue #139 (<=720): 16px floor for the select and its option rows. */
  .cos-chat-project-select { font-size: var(--control-font-size); }
  .cos-chat-project-select option { font-size: var(--control-font-size); }
}


/* Feedback #003: expanded/collapsed animation degrades to none when the Boss
   prefers reduced motion. */
@media (prefers-reduced-motion: reduce) {
  .cos-chat,
  .cos-chat.is-collapsed {
    transition: none;
  }
}
</style>
