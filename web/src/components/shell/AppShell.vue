<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { computed as vueComputed } from 'vue'
import AppTopbar from './AppTopbar.vue'
import GlobalNav from './GlobalNav.vue'
import MobileTabbar from './MobileTabbar.vue'
import ErrorBanner from '../ui/ErrorBanner.vue'
import { useEventsStore } from '../../stores/events'
import { useViewport } from '../../lib/useViewport'

const route = useRoute()
const events = useEventsStore()
const { isMobile } = useViewport()

/** data-page mirrors the Stage 1 shell semantics used by mobile.css. */
const currentRoomId = vueComputed(() => {
  const param = route.params.id
  if (typeof param === 'string' && param) return param
  const query = route.query.room
  return typeof query === 'string' ? query : ''
})

const page = computed(() => {
  const name = String(route.name ?? '')
  if (name === 'leaders') return route.query.leader ? 'leader' : 'leaders'
  if (name === 'acceptance') return 'leader'
  return name || 'leaders'
})

const hasTabbar = computed(() => {
  if (!isMobile.value) return false
  if (route.name === 'leaders') return !route.query.leader
  return route.name === 'projects' || route.name === 'settings'
})

const banner = computed(() => {
  if (events.status === 'reconnecting') {
    return {
      message: '连接已断开，正在自动重连…',
      hint: events.attempt ? `第 ${events.attempt} 次重试；期间消息会在重连后补拉。` : undefined,
    }
  }
  if (events.status === 'offline') {
    return {
      message: '无法连接事件流。',
      hint: '请确认 agent-groups hub 正在运行，然后重试。',
    }
  }
  return null
})
</script>

<template>
  <div
    class="app app-desktop"
    :class="{ 'has-tabbar': hasTabbar }"
    :data-page="page"
    :data-route="String(route.name ?? '')"
    :data-room-id="currentRoomId"
    data-view="root"
    data-testid="app-shell"
  >
    <AppTopbar />
    <div class="workspace">
      <GlobalNav />
      <main class="main">
        <ErrorBanner
          v-if="banner"
          class="page-conn-banner"
          :message="banner.message"
          :hint="banner.hint"
          :on-retry="() => events.restart()"
        />
        <router-view />
      </main>
    </div>
    <MobileTabbar v-if="hasTabbar" />
  </div>
</template>
