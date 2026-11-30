<script setup lang="ts">
const props = defineProps<{ onSettings?: () => void }>()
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
  </header>
</template>
