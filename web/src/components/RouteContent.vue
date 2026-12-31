<script setup lang="ts">
import { computed } from 'vue'
import type { PageProps, Route } from '../types'
import { routeShell } from '../lib/routeTable'
import DashboardPage from './dashboard/DashboardPage.vue'
import DesktopLeaderPage from './leader/DesktopLeaderPage.vue'
import DesktopProjectPage from './project/DesktopProjectPage.vue'
import NotFoundPage from './NotFoundPage.vue'
import SettingsPage from './SettingsPage.vue'

/**
 * Frozen dispatch contract (A slice):
 *   props = { route, onNavigate }
 * Page containers receive exactly `PageProps` and read stores themselves.
 * Leaf components stay props + callbacks. Do not add per-slice props here.
 */
const props = defineProps<{
  route: Route
  onNavigate: (path: string) => void
}>()

const pageProps = computed<PageProps>(() => ({
  route: props.route,
  onNavigate: props.onNavigate,
}))

/** Page shell dispatch comes from the route descriptor table. */
const shell = computed(() => routeShell(props.route))
</script>

<template>
  <template v-if="shell === 'dashboard'">
    <DashboardPage v-bind="pageProps" />
  </template>
  <template v-else-if="shell === 'leaders'">
    <DesktopLeaderPage v-bind="pageProps" />
  </template>
  <template v-else-if="shell === 'projects'">
    <DesktopProjectPage v-bind="pageProps" />
  </template>
  <NotFoundPage v-else-if="shell === 'not-found'" :on-navigate="props.onNavigate" />
  <SettingsPage v-else v-bind="pageProps" />
</template>
