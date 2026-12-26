<script setup lang="ts">
import { computed } from 'vue'
import { resolveCosStatus } from '../lib/cosStatus'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useNodesStore } from '../stores/nodes'
import { useViewContextStore } from '../stores/viewContext'
import { useWorkingStore } from '../stores/working'
import Icon from './Icon.vue'

const props = defineProps<{
  connected?: boolean
  onTheme: () => void
  onNavigate?: (path: string) => void
}>()

const cos = useCoSStore()
const chat = useCosChatStore()
const nodes = useNodesStore()
const working = useWorkingStore()
const viewContext = useViewContextStore()
const status = computed(() => resolveCosStatus(cos.agent, nodes.nodes))
const hasCos = computed(() => Boolean(cos.id || cos.name))
const cosName = computed(() => cos.name || 'CoS')
const toggleState = computed(() => (status.value.state === 'ok' ? 'ok' : status.value.state))
const toggleTitle = computed(() =>
  status.value.state === 'ok'
    ? `${cosName.value} · 正常`
    : status.value.summary || status.value.message,
)

type CosPhase = 'idle' | 'thinking' | 'working'

/**
 * Feedback 164: the topbar shows a plain-text CoS phase.
 * - error/offline (`resolveCosStatus` not ok) → Idle (the button keeps its
 *   `data-state`/`is-bad` error styling and tooltip).
 * - active = hub working projection for CoS, or `cos.status` busy/starting.
 * - CoS Chat open while the agent is mid-turn → Thinking ... (the chat itself
 *   shows 正在整理…); otherwise active CoS → Working.
 * - everything else → Idle.
 */
function resolveCosPhase(input: {
  state: string
  agentStatus: string
  working: boolean
  chatOpen: boolean
}): CosPhase {
  if (input.state !== 'ok') return 'idle'
  const active = input.working || input.agentStatus === 'busy' || input.agentStatus === 'starting'
  if (!active) return 'idle'
  if (input.chatOpen && (input.agentStatus === 'busy' || input.agentStatus === 'starting')) return 'thinking'
  return 'working'
}

const cosPhase = computed<CosPhase>(() =>
  resolveCosPhase({
    state: status.value.state,
    agentStatus: cos.status,
    working: working.isWorking(cos.id),
    chatOpen: chat.open,
  }),
)
const phaseText = computed(() =>
  cosPhase.value === 'thinking' ? 'Thinking ...' : cosPhase.value === 'working' ? 'Working' : 'Idle',
)
/** Current site label from the page context (e.g. 房间 / 小周 直聊). */
const siteLabel = computed(() => viewContext.label || '页面')
const statusText = computed(() => `${shortcutLabel} CoS <site: ${siteLabel.value}> : ${phaseText.value}`)

function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false
  const uaData = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData
  const platform = `${uaData?.platform ?? ''} ${navigator.platform ?? ''}`.toLowerCase()
  if (platform.includes('mac')) return true
  if (platform.includes('win') || platform.includes('linux')) return false
  const ua = (navigator.userAgent || '').toLowerCase()
  return ua.includes('mac') || ua.includes('darwin') || ua.includes('iphone') || ua.includes('ipad')
}

/** Shortcut shown beside the CoS toggle: ⌘K on macOS, Ctrl K elsewhere. */
const shortcutLabel = isMacPlatform() ? '⌘K' : 'Ctrl K'

function toggleCosChat(): void {
  chat.toggle()
}
</script>

<template>
  <header class="topbar app-topbar">
    <div class="brand">
      <span class="brand-mark" aria-hidden="true">
        <svg width="22" height="22" viewBox="0 0 28 28" fill="none">
          <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
          <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
          <circle cx="14" cy="14" r="1.6" fill="currentColor" />
          <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
        </svg>
      </span>
      <span class="brand-name">Agent Groups</span>
    </div>

    <span class="topbar-spacer"></span>
    <button
      v-if="hasCos"
      type="button"
      class="cos-status"
      :class="{
        'is-bad': status.state !== 'ok',
        'has-unread': chat.unreadCount > 0,
        'is-thinking': cosPhase === 'thinking',
        'is-working': cosPhase === 'working',
      }"
      :data-state="toggleState"
      :data-phase="cosPhase"
      data-testid="cos-status-toggle"
      :title="toggleTitle"
      :aria-label="`CoS 状态：${toggleTitle}`"
      :aria-expanded="chat.open ? 'true' : 'false'"
      @click="toggleCosChat"
    >
      <span
        class="cos-status-inner"
        data-testid="cos-chat-toggle"
        :data-state="toggleState"
        :data-phase="cosPhase"
        :title="toggleTitle"
        :class="{ 'is-bad': status.state !== 'ok' }"
        @click.stop="toggleCosChat"
      >
        <span class="cos-status-text">{{ statusText }}</span>
        <span
          v-if="chat.unreadCount > 0"
          class="cos-status-unread"
          data-testid="cos-chat-unread"
          :data-count="chat.unreadCount"
          :aria-label="`${chat.unreadCount} 条新回复`"
        >{{ chat.unreadCount > 99 ? '99+' : chat.unreadCount }}</span>
      </span>
    </button>
    <span class="conn" data-testid="sse-status" :data-state="props.connected === false ? 'disconnected' : 'connected'"><span class="dot" :class="{ off: props.connected === false }"></span>{{ props.connected === false ? '重连中…' : '已连接' }}</span>
    <div class="topbar-tools">
      <button class="icon-btn" title="切换主题" aria-label="切换主题" data-testid="theme-toggle" @click="props.onTheme"><Icon name="sun" /></button>
    </div>
  </header>
</template>

<style scoped>
.topbar-tools {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  flex: 0 0 auto;
  flex-wrap: nowrap;
  white-space: nowrap;
}
.topbar-tools .icon-btn {
  flex: 0 0 auto;
}
/* Feedback 164: the CoS status is plain text centered at the top of the bar
   (no avatar), while brand stays left and connection/theme stay right. */
.app-topbar {
  position: relative;
}
.cos-status {
  position: absolute;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  max-width: calc(100% - 340px);
  height: 26px;
  padding: 0 var(--space-2);
  border: 1px solid transparent;
  border-radius: 999px;
  background: none;
  color: var(--muted);
  font-family: var(--mono);
  font-size: 10px;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
}
.cos-status:hover {
  border-color: var(--hair);
  background: var(--sheet-2);
  color: var(--ink-2);
}
.cos-status-inner {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-width: 0;
}
.cos-status-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cos-status.is-thinking,
.cos-status.is-working { color: var(--ink-2); }
.cos-status.has-unread .cos-status-text { color: var(--ink); }
.cos-status.is-bad { color: var(--red); }
.cos-status-unread {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  min-width: 15px;
  height: 15px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--red);
  color: var(--sheet);
  font-family: var(--mono);
  font-size: 9px;
  font-weight: 600;
  line-height: 1;
  pointer-events: none;
}
</style>
