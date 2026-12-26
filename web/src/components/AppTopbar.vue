<script setup lang="ts">
import { computed } from 'vue'
import { resolveCosStatus } from '../lib/cosStatus'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useNodesStore } from '../stores/nodes'
import Icon from './Icon.vue'
import Avatar from './ui/Avatar.vue'

const props = defineProps<{
  connected?: boolean
  onTheme: () => void
  onNavigate?: (path: string) => void
}>()

const cos = useCoSStore()
const chat = useCosChatStore()
const nodes = useNodesStore()
const status = computed(() => resolveCosStatus(cos.agent, nodes.nodes))
const hasCos = computed(() => Boolean(cos.id || cos.name))
const cosName = computed(() => cos.name || 'CoS')
const toggleState = computed(() => (status.value.state === 'ok' ? 'ok' : status.value.state))
const toggleTitle = computed(() =>
  status.value.state === 'ok'
    ? `${cosName.value} · 正常`
    : status.value.summary || status.value.message,
)
const statusDotBusy = computed(() => cos.status === 'busy' || cos.status === 'starting')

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
      class="cos-toggle"
      :class="{ 'is-bad': status.state !== 'ok', 'has-unread': chat.unreadCount > 0 }"
      :data-state="toggleState"
      data-testid="cos-status-toggle"
      :title="toggleTitle"
      :aria-label="`CoS 状态：${toggleTitle}`"
      :aria-expanded="chat.open ? 'true' : 'false'"
      @click="toggleCosChat"
    >
      <span
        class="cos-toggle-inner"
        data-testid="cos-chat-toggle"
        :data-state="toggleState"
        :title="toggleTitle"
        :class="{ 'is-bad': status.state !== 'ok' }"
        @click.stop="toggleCosChat"
      >
        <Avatar :name="cosName" seed="cos" size="sm" />
        <span
          class="cos-toggle-status-dot"
          :class="{ busy: statusDotBusy, off: status.state !== 'ok' }"
          aria-hidden="true"
        ></span>
        <span
          v-if="chat.unreadCount > 0"
          class="cos-toggle-unread"
          data-testid="cos-chat-unread"
          :data-count="chat.unreadCount"
          :aria-label="`${chat.unreadCount} 条新回复`"
        >{{ chat.unreadCount > 99 ? '99+' : chat.unreadCount }}</span>
      </span>
    </button>
    <kbd
      v-if="hasCos"
      class="cos-toggle-shortcut"
      data-testid="cos-chat-shortcut"
      :title="`唤起 CoS 输入框（${shortcutLabel}）`"
      aria-label="唤起 CoS 输入框快捷键"
    >{{ shortcutLabel }}</kbd>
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
.cos-toggle {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  flex: 0 0 auto;
  padding: 0;
  border: 1px solid transparent;
  border-radius: 999px;
  background: none;
  color: var(--ink-2);
  line-height: 1;
  cursor: pointer;
}
.cos-toggle:hover { border-color: var(--hair); background: var(--sheet-2); }
.cos-toggle-shortcut {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  height: 20px;
  margin: 0 var(--space-1) 0 calc(var(--space-1) * -0.5);
  padding: 0 var(--space-1-5);
  border: 1px solid var(--hair);
  border-radius: 5px;
  background: var(--sheet-2);
  color: var(--muted);
  font-family: var(--mono);
  font-size: 9px;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  pointer-events: none;
}
.cos-toggle.is-bad {
  border-color: var(--red);
  background: var(--red-soft);
  color: var(--red);
}
.cos-toggle-inner {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}
.cos-toggle-status-dot {
  position: absolute;
  right: -2px;
  bottom: -2px;
  width: 8px;
  height: 8px;
  border: 1.5px solid var(--paper);
  border-radius: 50%;
  background: var(--green);
  box-sizing: border-box;
  pointer-events: none;
}
.cos-toggle-status-dot.busy { background: var(--amber); }
.cos-toggle-status-dot.off { background: var(--red); }
.cos-toggle-unread {
  position: absolute;
  top: -4px;
  right: -5px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 15px;
  height: 15px;
  padding: 0 4px;
  border: 1.5px solid var(--paper);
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
