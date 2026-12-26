<script setup lang="ts">
import { computed } from 'vue'
import { resolveCosStatus } from '../lib/cosStatus'
import { useCoSStore } from '../stores/cos'
import { useCosChatStore } from '../stores/cosChat'
import { useNodesStore } from '../stores/nodes'
import Icon from './Icon.vue'

const props = defineProps<{
  connected?: boolean
  onTheme: () => void
  onSearch: () => void
  onNavigate?: (path: string) => void
}>()

const cos = useCoSStore()
const chat = useCosChatStore()
const nodes = useNodesStore()
const status = computed(() => resolveCosStatus(cos.agent, nodes.nodes))
const hasCos = computed(() => Boolean(cos.id || cos.name))
const toggleState = computed(() => (status.value.state === 'ok' ? 'ok' : status.value.state))
const toggleTitle = computed(() =>
  status.value.state === 'ok'
    ? `${cos.name || 'CoS'} · 正常`
    : status.value.summary || status.value.message,
)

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
        <span
          class="dot"
          :class="{
            busy: cos.status === 'busy' || cos.status === 'starting',
            off: status.state !== 'ok',
          }"
        ></span>
        <span class="cos-toggle-name">{{ cos.name || 'CoS' }}</span>
        <span v-if="status.state !== 'ok'" class="cos-toggle-badge">{{ status.state === 'error' ? '异常' : '离线' }}</span>
        <span
          v-if="chat.unreadCount > 0"
          class="cos-toggle-unread"
          data-testid="cos-chat-unread"
          :data-count="chat.unreadCount"
          :aria-label="`${chat.unreadCount} 条新回复`"
        >{{ chat.unreadCount > 99 ? '99+' : chat.unreadCount }}</span>
      </span>
    </button>
    <span class="conn" data-testid="sse-status" :data-state="props.connected === false ? 'disconnected' : 'connected'"><span class="dot" :class="{ off: props.connected === false }"></span>{{ props.connected === false ? '重连中…' : '已连接' }}</span>
    <div class="topbar-tools">
      <button class="icon-btn" title="搜索" aria-label="搜索" data-testid="search-trigger" @click="props.onSearch"><Icon name="search" /></button>
      <button class="icon-btn" title="切换主题" aria-label="切换主题" data-testid="theme-toggle" @click="props.onTheme"><Icon name="sun" /></button>
    </div>
  </header>
</template>

<style scoped>
.cos-toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1-5);
  height: 26px;
  padding: 0 var(--space-2);
  border: 1px solid var(--hair);
  border-radius: 999px;
  background: var(--sheet);
  color: var(--ink-2);
  font-size: 11px;
  line-height: 1;
  cursor: pointer;
}
.cos-toggle:hover { border-color: var(--hair-strong); color: var(--ink); }
.cos-toggle.is-bad {
  border-color: var(--red);
  background: var(--red-soft);
  color: var(--red);
}
.cos-toggle-inner { display: inline-flex; align-items: center; gap: var(--space-1-5); min-width: 0; }
.cos-toggle-name { max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.cos-toggle-badge { font-size: 9px; font-weight: 600; }
.cos-toggle-unread {
  display: inline-flex;
  align-items: center;
  justify-content: center;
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
}
.cos-toggle:has(.cos-toggle-unread) { border-color: var(--red); }
</style>
