<script setup lang="ts">
import Icon from './Icon.vue'

const props = defineProps<{
  connected?: boolean
  onTheme: () => void
  onSearch: () => void
}>()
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
    <span class="conn" data-testid="sse-status" :data-state="props.connected === false ? 'disconnected' : 'connected'"><span class="dot" :class="{ off: props.connected === false }"></span>{{ props.connected === false ? '重连中…' : '已连接' }}</span>
    <div class="topbar-tools">
      <button class="icon-btn" title="搜索" aria-label="搜索" data-testid="search-trigger" @click="props.onSearch"><Icon name="search" /></button>
      <button class="icon-btn" title="切换主题" aria-label="切换主题" data-testid="theme-toggle" @click="props.onTheme"><Icon name="sun" /></button>
    </div>
  </header>
</template>
