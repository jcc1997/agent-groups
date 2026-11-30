<script setup lang="ts">
import type { Leader, Project, Route, Message } from '../types'
import type { MeetingState } from '../composables/useMeetingStore'
import LeaderPage from './LeaderPage.vue'
import ProjectPage from './ProjectPage.vue'
import SettingsPage from './SettingsPage.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  projects: Project[]
  meetingStates: Record<string, MeetingState>
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()
</script>

<template>
  <LeaderPage
    v-if="props.route.name === 'leaders' || props.route.name === 'leader' || props.route.name === 'leader-config'"
    :route="props.route"
    :leaders="props.leaders"
    :meeting-states="props.meetingStates"
    :on-navigate="props.onNavigate"
    :on-decide="props.onDecide"
  />
  <ProjectPage
    v-else-if="props.route.name === 'projects' || props.route.name === 'project' || props.route.name === 'project-settings'"
    :route="props.route"
    :projects="props.projects"
    :leaders="props.leaders"
    :on-navigate="props.onNavigate"
  />
  <SettingsPage
    v-else
    :route="props.route"
    :leaders="props.leaders"
    :on-navigate="props.onNavigate"
  />
</template>
