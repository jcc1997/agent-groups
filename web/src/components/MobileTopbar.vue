<script setup lang="ts">
import Icon from './Icon.vue'

const props = defineProps<{
  dark?: boolean
  connected?: boolean
  bossSite: string
  onSitePanel: () => void
  onTheme: () => void
  onSearch: () => void
}>()
</script>

<template>
  <header class="topbar app-topbar mobile-topbar">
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
    <button
      type="button"
      class="icon-btn mobile-site"
      data-testid="site-pill"
      :title="props.bossSite"
      :aria-label="'查看在场位置：' + props.bossSite"
      @click="props.onSitePanel"
    ><Icon name="site" :size="15" /><span class="mobile-site-label">site</span></button>
    <button
      type="button"
      class="icon-btn mobile-search"
      data-testid="search-trigger"
      title="搜索"
      aria-label="搜索"
      @click="props.onSearch"
    ><Icon name="search" :size="15" /></button>
    <button
      type="button"
      class="icon-btn mobile-theme"
      data-testid="theme-toggle"
      :title="props.dark ? '切换到浅色' : '切换到暗黑'"
      :aria-label="props.dark ? '切换到浅色' : '切换到暗黑'"
      @click="props.onTheme"
    ><Icon :name="props.dark ? 'sun' : 'moon'" :size="15" /></button>
  </header>
</template>
