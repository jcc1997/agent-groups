<script setup lang="ts">
import { computed } from 'vue'
import type { SseState } from '../api/sse'
import { resolveCosStatus } from '../lib/cosStatus'
import { topbarConnection } from '../lib/connectionStatus'
import { defaultHomePath } from '../lib/dashboardAccess'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useNodesStore } from '../stores/nodes'
import { useWorkingStore } from '../stores/working'
import Icon from './ui/Icon.vue'

const props = defineProps<{
  connected?: boolean
  status?: SseState
  onTheme: () => void
  onNavigate?: (path: string) => void
}>()

const connection = computed(() => topbarConnection(props.status, props.connected))

const cos = useCoSStore()
const chat = useCosChatStore()
const nodes = useNodesStore()
const working = useWorkingStore()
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
 * - CoS Chat open while the agent is mid-turn *in the boss room* → Thinking ...
 *   (the chat itself shows 正在整理…); otherwise active CoS → Working. When CoS
 *   is on another site the chat is not showing that turn, so it stays Working
 *   (feedback 231).
 * - everything else → Idle.
 */
function resolveCosPhase(input: {
  state: string
  agentStatus: string
  working: boolean
  chatOpen: boolean
  inBossRoom: boolean
}): CosPhase {
  if (input.state !== 'ok') return 'idle'
  const active = input.working || input.agentStatus === 'busy' || input.agentStatus === 'starting'
  if (!active) return 'idle'
  if (
    input.inBossRoom &&
    input.chatOpen &&
    (input.agentStatus === 'busy' || input.agentStatus === 'starting')
  ) return 'thinking'
  return 'working'
}

/**
 * CoS usually sits in the boss room (its home site). An explicit `currentRoom`
 * elsewhere (e.g. a leader/team room) means CoS Chat is not what it is working
 * on, so the topbar must not show Thinking for the boss chat.
 */
const cosInBossRoom = computed(() => {
  const current = cos.currentRoom
  if (!current) return true
  if (current.id && cos.roomId) return current.id === cos.roomId
  return current.kind === 'boss'
})

const cosPhase = computed<CosPhase>(() =>
  resolveCosPhase({
    state: status.value.state,
    agentStatus: cos.status,
    working: working.isWorking(cos.id),
    chatOpen: chat.open,
    inBossRoom: cosInBossRoom.value,
  }),
)
const phaseText = computed(() =>
  cosPhase.value === 'thinking' ? 'Thinking ...' : cosPhase.value === 'working' ? 'Working' : 'Idle',
)
function isMacPlatform(): boolean {
  if (typeof navigator === 'undefined') return false
  const uaData = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData
  const platform = `${uaData?.platform ?? ''} ${navigator.platform ?? ''}`.toLowerCase()
  if (platform.includes('mac')) return true
  if (platform.includes('win') || platform.includes('linux')) return false
  const ua = (navigator.userAgent || '').toLowerCase()
  return ua.includes('mac') || ua.includes('darwin') || ua.includes('iphone') || ua.includes('ipad')
}

/** Shortcut tag text beside the CoS toggle (192): ⌘ + K on macOS, Ctrl + K elsewhere. */
const shortcutLabel = isMacPlatform() ? '⌘ + K' : 'Ctrl + K'

function toggleCosChat(): void {
  chat.toggle()
}

/** Brand is a home link (issue #125 A-01): phones land here with no sidebar. */
function goHome(): void {
  props.onNavigate?.(defaultHomePath())
}
</script>

<template>
  <header class="topbar app-topbar">
    <button
      type="button"
      class="brand brand-home"
      data-testid="brand-home"
      aria-label="回到首页"
      @click="goHome"
    >
      <span class="brand-mark" aria-hidden="true">
        <svg width="22" height="22" viewBox="0 0 28 28" fill="none">
          <path d="M7.5 5.5h-3v17h3M20.5 5.5h3v17h-3" stroke="currentColor" stroke-width="1.4" />
          <circle cx="10.8" cy="14" r="1.25" fill="currentColor" />
          <circle cx="14" cy="14" r="1.6" fill="currentColor" />
          <circle cx="17.2" cy="14" r="1.25" fill="currentColor" />
        </svg>
      </span>
      <span class="brand-name">Agent Groups</span>
    </button>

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
        <span class="cos-status-text" data-testid="cos-status-text"><span class="cos-status-tag cos-status-shortcut" data-testid="cos-shortcut-tag">{{ shortcutLabel }}</span>{{ ' ' }}<span class="cos-status-name">CoS</span>{{ ' ' }}<span class="cos-status-sep" aria-hidden="true">·</span>{{ ' ' }}<span class="cos-status-phase" data-testid="cos-phase"><span class="cos-status-dot" aria-hidden="true"></span><span class="cos-status-phase-text">{{ phaseText }}</span></span></span>
        <span
          v-if="chat.unreadCount > 0"
          class="cos-status-unread"
          data-testid="cos-chat-unread"
          :data-count="chat.unreadCount"
          :aria-label="`${chat.unreadCount} 条新回复`"
        >{{ chat.unreadCount > 99 ? '99+' : chat.unreadCount }}</span>
      </span>
    </button>
    <span
      class="conn"
      data-testid="sse-status"
      :data-state="connection.state"
      :title="connection.title"
      :aria-label="connection.title"
    ><span
      class="dot"
      :class="{ busy: connection.dotClass === 'busy', off: connection.dotClass === 'off' }"
    ></span>{{ connection.label }}</span>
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
/* Feedback 164/192/197: one refined pill centered at the top of the bar.
   Keycap shortcut, medium-weight CoS name, muted site chip, dot separator,
   then a colored status dot + phase. Brand stays left and connection/theme
   stay right, so the pill is constrained to never overlap them. */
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
  max-width: calc(100% - 380px);
  height: 32px;
  padding: 0 var(--space-2) 0 var(--space-1-75);
  border: 1px solid var(--hair);
  border-radius: var(--radius-pill);
  background: var(--sheet);
  color: var(--ink);
  font-family: var(--sans);
  font-size: var(--font-size-lg);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1);
  white-space: nowrap;
  cursor: pointer;
  transition: background-color .15s ease, border-color .15s ease;
}
.cos-status:hover {
  border-color: var(--hair-strong);
  background: var(--sheet-2);
  color: var(--ink);
}
.cos-status:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 2px;
}
.cos-status-inner {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.cos-status-text {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  overflow: hidden;
  line-height: var(--line-height-1);
  white-space: nowrap;
}
/* Keycap / site chip base. */
.cos-status-tag {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  height: 20px;
  padding: 0 var(--space-1-75);
  border: 1px solid var(--hair-strong);
  border-radius: var(--radius-sm);
  background: var(--sheet-2);
  color: var(--muted);
  font-family: var(--mono);
  font-size: var(--font-size-10-5);
  font-weight: var(--font-weight-medium);
  line-height: var(--line-height-1);
  white-space: nowrap;
}
.cos-status-shortcut {
  font-family: var(--mono);
  letter-spacing: .02em;
  box-shadow: inset 0 -1px 0 var(--hair-strong);
}
.cos-status-name {
  flex: 0 0 auto;
  color: var(--ink);
  font-size: var(--font-size-lg);
  font-weight: var(--font-weight-semibold);
  letter-spacing: .01em;
}
.cos-status-sep {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: var(--font-size-lg);
  line-height: var(--line-height-1);
}
.cos-status-phase {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-25);
  flex: 0 0 auto;
  color: var(--ink-2);
  font-size: var(--font-size-md);
  font-weight: var(--font-weight-semibold);
  letter-spacing: .01em;
}
.cos-status-dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: var(--radius-circle);
  background: var(--green);
}
.cos-status.is-thinking .cos-status-phase,
.cos-status.is-working .cos-status-phase { color: var(--copper-ink); }
.cos-status.is-thinking .cos-status-dot,
.cos-status.is-working .cos-status-dot {
  background: var(--copper);
  animation: cos-status-pulse 1.4s ease-in-out infinite;
}
@keyframes cos-status-pulse {
  0%, 100% { opacity: 1; }
  50% { opacity: .35; }
}
@media (prefers-reduced-motion: reduce) {
  .cos-status-dot { animation: none !important; }
}
.cos-status.is-bad { border-color: var(--red); }
.cos-status.is-bad .cos-status-phase { color: var(--red); }
.cos-status.is-bad .cos-status-dot { background: var(--red); }
.cos-status-unread {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  min-width: 16px;
  height: 16px;
  padding: 0 var(--space-1);
  border-radius: var(--radius-pill);
  background: var(--red);
  color: var(--sheet);
  font-family: var(--mono);
  font-size: var(--font-size-9-5);
  font-weight: var(--font-weight-semibold);
  line-height: var(--line-height-1);
  pointer-events: none;
}
/* Brand home link (issue #125 A-01): reset button chrome, keep .brand styling. */
.brand-home {
  border: 0;
  margin: 0;
  padding: 0;
  background: none;
  color: inherit;
  text-align: left;
  cursor: pointer;
  -webkit-appearance: none;
  appearance: none;
}
.brand-home:focus-visible {
  outline: 2px solid var(--copper);
  outline-offset: 4px;
  border-radius: 4px;
}
/* <=720: .cos-status max-width calc(100% - 380px) squeezes the pill to ~17px
   (issue #125 A-02/M2). Keep it visible + tappable: drop shortcut/sep/phase
   text, keep "CoS" + the status dot in a 44px tall target. */
@media (max-width: 720px) {
  .cos-status {
    height: 44px;
    min-width: 44px;
    max-width: calc(100% - 220px);
    padding: 0 var(--space-2-5);
  }
  .cos-status .cos-status-shortcut,
  .cos-status .cos-status-sep,
  .cos-status .cos-status-phase-text {
    display: none;
  }
  .cos-status-text {
    gap: var(--space-1-5);
  }
}

/* #125 M13: mobile meta font-size floor (<=720) */
@media (max-width: 720px) {
  .cos-status-tag,
  .cos-status-unread {
    font-size: 11px;
  }
}
/* issue #136 (<=720): the brand home button matches the phone control height. */
@media (max-width: 720px) {
  .brand-home { min-height: var(--control-height); }
}
</style>
