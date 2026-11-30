<script setup lang="ts">
import AppTopbar from './AppTopbar.vue'
import GlobalNav from './GlobalNav.vue'

const props = defineProps<{
  detail: boolean
  page: string
  section: string
  active: 'leaders' | 'projects' | 'settings'
  onTheme: () => void
  onSettings: () => void
  onNavigate: (path: string) => void
}>()
</script>

<template>
  <div class="app app-desktop" :data-view="props.detail ? 'detail' : 'root'" :data-section="props.section" :data-page="props.page">
    <AppTopbar :on-theme="props.onTheme" :on-settings="props.onSettings" />
    <div class="workspace">
      <GlobalNav :active="props.active" :on-navigate="props.onNavigate" />
      <main class="main"><slot /></main>
    </div>
  </div>
</template>
