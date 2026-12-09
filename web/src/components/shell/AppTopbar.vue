<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'
import Icon from '../ui/Icon.vue'
import { useUiStore } from '../../stores/ui'
import { useEventsStore } from '../../stores/events'

const router = useRouter()
const ui = useUiStore()
const events = useEventsStore()

const connection = computed(() => {
  switch (events.status) {
    case 'live':
      return { label: '已连接', tone: 'live' as const }
    case 'connecting':
      return { label: '连接中', tone: 'pending' as const }
    case 'reconnecting':
      return { label: '重连中', tone: 'pending' as const }
    case 'offline':
      return { label: '已断开', tone: 'down' as const }
    default:
      return { label: '未连接', tone: 'pending' as const }
  }
})

function openSettings(): void {
  void router.push({ name: 'settings' })
}
</script>

<template>
  <header class="topbar app-topbar">
    <div class="brand" role="link" tabindex="0" @click="router.push({ name: 'leaders' })" @keydown.enter="router.push({ name: 'leaders' })">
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
    <span class="conn" :class="'conn--' + connection.tone" :title="`事件流：${connection.label}`">
      <span class="dot" :class="connection.tone === 'live' ? '' : connection.tone === 'down' ? 'off' : 'busy'"></span>
      {{ connection.label }}
    </span>
    <div class="topbar-tools">
      <button class="icon-btn" type="button" title="切换主题" aria-label="切换主题" @click="ui.toggleTheme()">
        <Icon :name="ui.dark ? 'sun' : 'moon'" />
      </button>
      <button class="icon-btn" type="button" title="设置" aria-label="设置" @click="openSettings">
        <Icon name="settings" />
      </button>
    </div>
  </header>
</template>

<style scoped>
.brand { cursor: pointer; }
.conn--live { color: var(--muted); }
.conn--pending { color: var(--amber); }
.conn--down { color: var(--red); }
</style>
