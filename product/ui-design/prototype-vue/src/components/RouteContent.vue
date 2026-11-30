<script setup lang="ts">
import type { Leader, Project, Route, Message } from '../types'
import type { MeetingState } from '../composables/useMeetingStore'
import DesktopLeaderPage from './leader/DesktopLeaderPage.vue'
import MobileLeaderPage from './leader/MobileLeaderPage.vue'
import DesktopProjectPage from './project/DesktopProjectPage.vue'
import MobileProjectPage from './project/MobileProjectPage.vue'
import SettingsPage from './SettingsPage.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  projects: Project[]
  meetingStates: Record<string, MeetingState>
  mobile: boolean
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()
</script>

<template>
  <template v-if="props.route.name === 'leaders' || props.route.name === 'leader' || props.route.name === 'leader-config'">
    <MobileLeaderPage
      v-if="props.mobile"
      :route="props.route"
      :leaders="props.leaders"
      :meeting-states="props.meetingStates"
      :on-navigate="props.onNavigate"
      :on-decide="props.onDecide"
    />
    <DesktopLeaderPage
      v-else
      :route="props.route"
      :leaders="props.leaders"
      :meeting-states="props.meetingStates"
      :on-navigate="props.onNavigate"
      :on-decide="props.onDecide"
    />
  </template>
  <template v-else-if="props.route.name === 'projects' || props.route.name === 'project' || props.route.name === 'project-settings'">
    <MobileProjectPage
      v-if="props.mobile"
      :route="props.route"
      :projects="props.projects"
      :leaders="props.leaders"
      :on-navigate="props.onNavigate"
    />
    <DesktopProjectPage
      v-else
      :route="props.route"
      :projects="props.projects"
      :leaders="props.leaders"
      :on-navigate="props.onNavigate"
    />
  </template>
  <SettingsPage
    v-else
    :route="props.route"
    :leaders="props.leaders"
    :on-navigate="props.onNavigate"
  />
</template>
