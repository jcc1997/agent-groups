<script setup lang="ts">
import type { DetailContext, Route } from '../types'
import type { NavSection } from '../router'
import DetailContextbar from './DetailContextbar.vue'
import MobileTabbar from './MobileTabbar.vue'
import MobileTopbar from './MobileTopbar.vue'

const props = defineProps<{
  active: NavSection
  detail: boolean
  page: Route['name']
  section: NavSection
  context: DetailContext
  onNavigate: (path: string) => void
  bossSite: string
  onSitePanel: () => void
  dark?: boolean
  onTheme: () => void
  onSearch: () => void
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
    <MobileTopbar :dark="props.dark" :boss-site="props.bossSite" :on-site-panel="props.onSitePanel" :on-theme="props.onTheme" :on-search="props.onSearch" />
    <DetailContextbar v-if="props.detail" v-bind="props.context" />
    <main class="main"><slot /></main>
    <MobileTabbar v-if="!props.detail" :active="props.active" :on-navigate="props.onNavigate" />
  </div>
</template>
