<script setup lang="ts">
import { computed } from 'vue'
import type { PageProps, Route } from '../types'
import DesktopLeaderPage from './leader/DesktopLeaderPage.vue'
import DesktopCoSPage from './leader/DesktopCoSPage.vue'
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

const isCoS = computed(() => props.route.name === 'cos')
const isLeaders = computed(
  () =>
    props.route.name === 'leaders' ||
    props.route.name === 'leader' ||
    props.route.name === 'leader-config',
)
const isProjects = computed(
  () =>
    props.route.name === 'projects' ||
    props.route.name === 'project' ||
    props.route.name === 'project-playbook' ||
    props.route.name === 'project-settings' ||
    props.route.name === 'project-knowledge' ||
    props.route.name === 'project-issue',
)
</script>

<template>
  <template v-if="isCoS">
    <DesktopCoSPage v-bind="pageProps" />
  </template>
  <template v-else-if="isLeaders">
    <DesktopLeaderPage v-bind="pageProps" />
  </template>
  <template v-else-if="isProjects">
    <DesktopProjectPage v-bind="pageProps" />
  </template>
  <NotFoundPage v-else-if="props.route.name === 'not-found'" :on-navigate="props.onNavigate" />
  <SettingsPage v-else v-bind="pageProps" />
</template>
