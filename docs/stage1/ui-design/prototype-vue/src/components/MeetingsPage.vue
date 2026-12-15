<script setup lang="ts">
import { computed } from 'vue'
import type { Leader, Meeting, Project } from '../types'
import { routePath } from '../router'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Icon from './Icon.vue'
import PageHeader from './ui/PageHeader.vue'
import Tag from './ui/Tag.vue'

const props = defineProps<{
  meetings: Meeting[]
  leaders: Leader[]
  projects: Project[]
  secretaryName?: string
  onNavigate: (path: string) => void
}>()

const openMeetings = computed(() => props.meetings.filter((meeting) => meeting.status === 'open'))
const closedMeetings = computed(() => props.meetings.filter((meeting) => meeting.status === 'closed'))

const pendingRequests = computed(() => {
  const found: { leaderId: string; leaderName: string; title: string; agenda: string; participants: string; requestId: string }[] = []
  for (const leader of props.leaders) {
    for (const message of leader.messages) {
      const card = message.card
      if (!card || card.kind !== 'meeting_request' || card.status !== 'pending') continue
      found.push({
        leaderId: leader.id,
        leaderName: leader.name,
        title: card.title,
        agenda: card.agenda || '',
        participants: card.participantIds.map((id) => props.leaders.find((item) => item.id === id)?.name ?? id).join('、'),
        requestId: card.id,
      })
    }
  }
  return found
})

function namesOf(meeting: Meeting): string {
  return meeting.participantIds.map((id) => props.leaders.find((item) => item.id === id)?.name ?? id).join('、')
}
function projectName(id?: string): string {
  return props.projects.find((project) => project.id === id)?.name ?? ''
}
function open(meeting: Meeting) {
  props.onNavigate(routePath({ name: 'meeting', meetingId: meeting.id }))
}
function goConfirm(request: { leaderId: string }) {
  props.onNavigate(routePath({ name: 'leader', leaderId: request.leaderId, room: 'direct' }))
}
</script>

<template>
  <section class="meetings-page leader-page">
    <PageHeader
      title="会议"
      sub="会议不再挂在某个 leader 的房间下。多 leader 同会、白板、讨论与纪要都在这里。"
    />

    <div v-if="pendingRequests.length" class="meeting-pending-zone">
      <div class="meeting-zone-label"><span>待你确认</span><span>{{ String(pendingRequests.length).padStart(2, '0') }}</span></div>
      <article v-for="request in pendingRequests" :key="request.requestId" class="meeting-pending-card">
        <div class="meeting-pending-main">
          <div class="meeting-pending-kicker"><Icon name="meetings" :size="12" /> meeting request · {{ request.leaderName }}</div>
          <h3>{{ request.title }}</h3>
          <p>{{ request.agenda }}</p>
          <div class="meeting-pending-meta">参会人：{{ request.participants }} <span>·</span> 你确认后，所有人自动进入会议</div>
        </div>
        <Button variant="solid" size="sm" :on-click="() => goConfirm(request)">去直聊确认 →</Button>
      </article>
    </div>

    <section class="meeting-list-zone">
      <div class="meeting-zone-label"><span>进行中</span><span>{{ String(openMeetings.length).padStart(2, '0') }}</span></div>
      <div v-if="openMeetings.length" class="meeting-grid">
        <button v-for="meeting in openMeetings" :key="meeting.id" type="button" class="meeting-tile is-open" @click="open(meeting)">
          <span class="meeting-tile-top">
            <span class="meeting-status"><span class="dot open"></span>进行中</span>
            <span class="meeting-time">{{ meeting.createdAt }}</span>
          </span>
          <span class="meeting-tile-title">{{ meeting.title }}</span>
          <span class="meeting-tile-desc">{{ meeting.state.messages[meeting.state.messages.length - 1]?.text || '会议已开始' }}</span>
          <span class="meeting-tile-foot">
            <span class="meeting-people">
              <span v-for="id in meeting.participantIds" :key="id" class="meeting-avatar">
                <Avatar :name="props.leaders.find((item) => item.id === id)?.name || id" :seed="id" size="sm" />
              </span>
              <Avatar :name="props.secretaryName || 'Secretary'" seed="secretary" size="sm" />
              <span class="meeting-people-names">{{ namesOf(meeting) }} + {{ props.secretaryName || 'Secretary' }}</span>
            </span>
            <span v-if="projectName(meeting.projectId)" class="meeting-project mono">{{ projectName(meeting.projectId) }}</span>
          </span>
        </button>
      </div>
      <p v-else class="meeting-empty-line">没有进行中的会议。leader 可在直聊里发起 meeting request；你确认后会出现在这里。</p>
    </section>

    <section class="meeting-list-zone">
      <div class="meeting-zone-label"><span>已结束</span><span>{{ String(closedMeetings.length).padStart(2, '0') }}</span></div>
      <div v-if="closedMeetings.length" class="meeting-grid">
        <button v-for="meeting in closedMeetings" :key="meeting.id" type="button" class="meeting-tile is-closed" @click="open(meeting)">
          <span class="meeting-tile-top">
            <span class="meeting-status"><span class="dot closed"></span>已结束</span>
            <span class="meeting-time">{{ meeting.closedAt || meeting.createdAt }}</span>
          </span>
          <span class="meeting-tile-title">{{ meeting.title }}</span>
          <span class="meeting-tile-desc">{{ meeting.minutes || '会议聊天仍可被成员查看' }}</span>
          <span class="meeting-tile-foot">
            <span class="meeting-people">
              <span v-for="id in meeting.participantIds" :key="id" class="meeting-avatar">
                <Avatar :name="props.leaders.find((item) => item.id === id)?.name || id" :seed="id" size="sm" />
              </span>
              <span class="meeting-people-names">{{ namesOf(meeting) }}</span>
            </span>
            <span class="meeting-project mono">只读 · {{ meeting.closedAt || '已结束' }}</span>
          </span>
        </button>
      </div>
      <p v-else class="meeting-empty-line">还没有已结束的会议。</p>
    </section>
  </section>
</template>
