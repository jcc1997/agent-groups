<script setup lang="ts">
import type { ComposerPayload, Leader, Meeting, Project, Route, RoomKind, Secretary } from '../types'
import type { NotificationPermissionState } from '../lib/browserNotifications'
import DesktopLeaderPage from './leader/DesktopLeaderPage.vue'
import MobileLeaderPage from './leader/MobileLeaderPage.vue'
import DesktopSecretaryPage from './leader/DesktopSecretaryPage.vue'
import MobileSecretaryPage from './leader/MobileSecretaryPage.vue'
import MeetingsPage from './MeetingsPage.vue'
import MeetingRoomPage from './MeetingRoomPage.vue'
import DesktopProjectPage from './project/DesktopProjectPage.vue'
import MobileProjectPage from './project/MobileProjectPage.vue'
import SettingsPage from './SettingsPage.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  projects: Project[]
  meetings: Meeting[]
  secretary: Secretary
  leaderSites: Record<string, string>
  secretaryUnread: boolean
  secretaryThinking: boolean
  bossSiteText: string
  mobile: boolean
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
  onCreateLeader: (value: { name: string; runtime: string; model?: string; nodeId?: string }) => void
  onCreateProject: (value: { name: string }) => void
  onConfirmMeeting: (requestId: string) => void
  onCloseMeeting: (meetingId: string) => void
  onBossSent: (leaderId: string, room: RoomKind) => void
  onMeetingSent: (meetingId: string) => void
  onBossRoomSend: (payload: ComposerPayload) => void
  onUpdateSecretary: (patch: Partial<Secretary>) => void
  onResetSecretarySession: () => void
  notificationPermission: NotificationPermissionState
  dark: boolean
  onToggleTheme: () => void
  onRequestNotifications: () => void
  onSimulateMessage: () => void
}>()
</script>

<template>
  <template v-if="props.route.name === 'secretary'">
    <MobileSecretaryPage
      v-if="props.mobile"
      :leaders="props.leaders"
      :secretary="props.secretary"
      :secretary-thinking="props.secretaryThinking"
      :boss-site-text="props.bossSiteText"
      :on-boss-room-send="props.onBossRoomSend"
    />
    <DesktopSecretaryPage
      v-else
      :route="props.route"
      :leaders="props.leaders"
      :secretary="props.secretary"
      :secretary-unread="props.secretaryUnread"
      :secretary-thinking="props.secretaryThinking"
      :boss-site-text="props.bossSiteText"
      :leader-sites="props.leaderSites"
      :on-navigate="props.onNavigate"
      :on-create-leader="props.onCreateLeader"
      :on-boss-room-send="props.onBossRoomSend"
    />
  </template>
  <template v-else-if="props.route.name === 'leaders' || props.route.name === 'leader' || props.route.name === 'leader-config'">
    <MobileLeaderPage
      v-if="props.mobile"
      :route="props.route"
      :leaders="props.leaders"
      :secretary="props.secretary"
      :secretary-unread="props.secretaryUnread"
      :boss-site-text="props.bossSiteText"
      :leader-sites="props.leaderSites"
      :on-navigate="props.onNavigate"
      :on-decide="props.onDecide"
      :on-create-leader="props.onCreateLeader"
      :on-confirm-meeting="props.onConfirmMeeting"
      :on-boss-sent="props.onBossSent"
    />
    <DesktopLeaderPage
      v-else
      :route="props.route"
      :leaders="props.leaders"
      :secretary="props.secretary"
      :secretary-unread="props.secretaryUnread"
      :boss-site-text="props.bossSiteText"
      :leader-sites="props.leaderSites"
      :on-navigate="props.onNavigate"
      :on-decide="props.onDecide"
      :on-create-leader="props.onCreateLeader"
      :on-confirm-meeting="props.onConfirmMeeting"
      :on-boss-sent="props.onBossSent"
    />
  </template>
  <template v-else-if="props.route.name === 'meetings'">
    <MeetingsPage
      :meetings="props.meetings"
      :leaders="props.leaders"
      :projects="props.projects"
      :secretary-name="props.secretary.name"
      :on-navigate="props.onNavigate"
    />
  </template>
  <template v-else-if="props.route.name === 'meeting'">
    <MeetingRoomPage
      :route="props.route"
      :meeting="props.meetings.find((item) => item.id === (props.route.name === 'meeting' ? props.route.meetingId : ''))"
      :leaders="props.leaders"
      :projects="props.projects"
      :secretary-name="props.secretary.name"
      :mobile="props.mobile"
      :boss-site-text="props.bossSiteText"
      :on-navigate="props.onNavigate"
      :on-close-meeting="props.onCloseMeeting"
      :on-meeting-sent="props.onMeetingSent"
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
    :secretary="props.secretary"
    :boss-site-text="props.bossSiteText"
    :on-navigate="props.onNavigate"
    :on-update-secretary="props.onUpdateSecretary"
    :on-reset-secretary-session="props.onResetSecretarySession"
    :dark="props.dark"
    :on-toggle-theme="props.onToggleTheme"
    :notification-permission="props.notificationPermission"
    :on-request-notifications="props.onRequestNotifications"
    :on-simulate-message="props.onSimulateMessage"
  />
</template>
