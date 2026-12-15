<script setup lang="ts">
import Icon from './Icon.vue'

const props = defineProps<{
  bossSite: string
  onSitePanel: () => void
  onTheme: () => void
  onSettings: () => void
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
    <span class="conn"><span class="dot"></span>已连接</span>
    <button class="site-trigger" type="button" :title="props.bossSite + ' · 查看所有角色 site'" @click="props.onSitePanel">
      <Icon name="site" :size="13" />
      <span class="site-trigger-text">{{ props.bossSite }}</span>
      <span class="site-trigger-caret" aria-hidden="true">⌄</span>
    </button>
    <div class="topbar-tools">
      <button class="icon-btn" title="搜索" @click="props.onSearch"><Icon name="search" /></button>
      <button class="icon-btn" title="切换主题" @click="props.onTheme"><Icon name="sun" /></button>
      <button class="icon-btn" title="设置" @click="props.onSettings"><Icon name="settings" /></button>
    </div>
  </header>
</template>
