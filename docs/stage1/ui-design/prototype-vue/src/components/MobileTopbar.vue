<script setup lang="ts">
import Icon from './Icon.vue'

const props = defineProps<{
  dark?: boolean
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
    <span class="conn"><span class="dot"></span>已连接</span>
    <button
      type="button"
      class="icon-btn mobile-site"
      :title="props.bossSite"
      :aria-label="'查看在场位置：' + props.bossSite"
      @click="props.onSitePanel"
    ><Icon name="site" :size="15" /><span class="mobile-site-label">site</span></button>
    <button
      type="button"
      class="icon-btn mobile-search"
      title="搜索"
      aria-label="搜索"
      @click="props.onSearch"
    ><Icon name="search" :size="15" /></button>
    <button
      type="button"
      class="icon-btn mobile-theme"
      :title="props.dark ? '切换到浅色' : '切换到暗黑'"
      :aria-label="props.dark ? '切换到浅色' : '切换到暗黑'"
      @click="props.onTheme"
    ><Icon :name="props.dark ? 'sun' : 'moon'" :size="15" /></button>
  </header>
</template>
