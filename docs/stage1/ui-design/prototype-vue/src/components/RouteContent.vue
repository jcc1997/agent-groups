<script setup lang="ts">
import type { Leader, MeetingState, Project, Route } from '../types'
import type { NotificationPermissionState } from '../lib/browserNotifications'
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
  onCreateLeader: (value: { name: string; runtime: string; model?: string; nodeId?: string }) => void
  onCreateProject: (value: { name: string }) => void
  notificationPermission: NotificationPermissionState
  onRequestNotifications: () => void
  onSimulateMessage: () => void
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
      :on-create-leader="props.onCreateLeader"
    />
    <DesktopLeaderPage
      v-else
      :route="props.route"
      :leaders="props.leaders"
      :meeting-states="props.meetingStates"
      :on-navigate="props.onNavigate"
      :on-decide="props.onDecide"
      :on-create-leader="props.onCreateLeader"
    />
  </template>
  <template v-else-if="props.route.name === 'projects' || props.route.name === 'project' || props.route.name === 'project-settings' || props.route.name === 'project-knowledge' || props.route.name === 'project-requirement'">
    <MobileProjectPage
      v-if="props.mobile"
      :route="props.route"
      :projects="props.projects"
      :leaders="props.leaders"
      :on-navigate="props.onNavigate"
      :on-create-project="props.onCreateProject"
    />
    <DesktopProjectPage
      v-else
      :route="props.route"
      :projects="props.projects"
      :leaders="props.leaders"
      :on-navigate="props.onNavigate"
      :on-create-project="props.onCreateProject"
    />
  </template>
  <SettingsPage
    v-else
    :route="props.route"
    :leaders="props.leaders"
    :on-navigate="props.onNavigate"
    :notification-permission="props.notificationPermission"
    :on-request-notifications="props.onRequestNotifications"
    :on-simulate-message="props.onSimulateMessage"
  />
</template>
