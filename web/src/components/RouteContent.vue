<script setup lang="ts">
import { computed } from 'vue'
import type { PageProps, Route } from '../types'
import DesktopLeaderPage from './leader/DesktopLeaderPage.vue'
import MobileLeaderPage from './leader/MobileLeaderPage.vue'
import DesktopCoSPage from './leader/DesktopCoSPage.vue'
import MobileCoSPage from './leader/MobileCoSPage.vue'
import MeetingsPage from './MeetingsPage.vue'
import MeetingRoomPage from './MeetingRoomPage.vue'
import AcceptancesPage from './AcceptancesPage.vue'
import DesktopProjectPage from './project/DesktopProjectPage.vue'
import MobileProjectPage from './project/MobileProjectPage.vue'
import NotFoundPage from './NotFoundPage.vue'
import PageStub from './PageStub.vue'
import SettingsPage from './SettingsPage.vue'

/**
 * Frozen dispatch contract (A slice):
 *   props = { route, mobile, onNavigate }
 * Page containers receive exactly `PageProps` and read stores themselves.
 * Leaf components stay props + callbacks. Do not add per-slice props here.
 */
const props = defineProps<{
  route: Route
  mobile: boolean
  onNavigate: (path: string) => void
}>()

const pageProps = computed<PageProps>(() => ({
  route: props.route,
  mobile: props.mobile,
  onNavigate: props.onNavigate,
}))

const isCoS = computed(() => props.route.name === 'cos')
const isLeaders = computed(
  () =>
    props.route.name === 'leaders' ||
    props.route.name === 'leader' ||
    props.route.name === 'leader-config',
)
const isMeetings = computed(() => props.route.name === 'meetings')
const isMeeting = computed(() => props.route.name === 'meeting')
const isAcceptances = computed(() => props.route.name === 'acceptances')
const isProjects = computed(
  () =>
    props.route.name === 'projects' ||
    props.route.name === 'project' ||
    props.route.name === 'project-settings' ||
    props.route.name === 'project-knowledge' ||
    props.route.name === 'project-issue',
)
</script>

<template>
  <template v-if="isCoS">
    <MobileCoSPage v-if="props.mobile" v-bind="pageProps" />
    <DesktopCoSPage v-else v-bind="pageProps" />
  </template>
  <template v-else-if="isLeaders">
    <MobileLeaderPage v-if="props.mobile" v-bind="pageProps" />
    <DesktopLeaderPage v-else v-bind="pageProps" />
  </template>
  <MeetingsPage v-else-if="isMeetings" v-bind="pageProps" />
  <MeetingRoomPage v-else-if="isMeeting" v-bind="pageProps" />
  <AcceptancesPage v-else-if="isAcceptances" v-bind="pageProps" />
  <PageStub v-else-if="props.route.name === 'project-playbook'" title="Playbook" />
  <template v-else-if="isProjects">
    <MobileProjectPage v-if="props.mobile" v-bind="pageProps" />
    <DesktopProjectPage v-else v-bind="pageProps" />
  </template>
  <NotFoundPage v-else-if="props.route.name === 'not-found'" :on-navigate="props.onNavigate" />
  <SettingsPage v-else v-bind="pageProps" />
</template>
