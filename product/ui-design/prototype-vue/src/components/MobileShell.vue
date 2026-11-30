<script setup lang="ts">
import DetailContextbar from './DetailContextbar.vue'
import MobileTabbar from './MobileTabbar.vue'
import MobileTopbar from './MobileTopbar.vue'

const props = defineProps<{
  active: 'leaders' | 'projects' | 'settings'
  detail: boolean
  page: string
  section: string
  context: { title: string; subtitle?: string; backLabel?: string; avatarName?: string; avatarSeed?: string; onBack: () => void; onConfig?: () => void }
  onNavigate: (path: string) => void
  dark?: boolean
  onTheme: () => void
}>()
</script>

<template>
  <div
    class="app app-mobile"
    :class="{ 'has-tabbar': !props.detail }"
    :data-view="props.detail ? 'detail' : 'root'"
    :data-section="props.section"
    :data-page="props.page"
  >
    <MobileTopbar :dark="props.dark" :on-theme="props.onTheme" />
    <DetailContextbar v-if="props.detail" v-bind="props.context" />
    <main class="main"><slot /></main>
    <MobileTabbar v-if="!props.detail" :active="props.active" :on-navigate="props.onNavigate" />
  </div>
</template>
