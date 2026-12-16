<script setup lang="ts">
import { computed, ref } from 'vue'
import type { BoardViewKind, Leader, Meeting, Project, Route } from '../types'
import { agentSkills } from '../lib/skills'
import { routePath } from '../router'
import BoardWorkspace from './BoardWorkspace.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import EmptyState from './ui/EmptyState.vue'
import Icon from './Icon.vue'
import PageHeader from './ui/PageHeader.vue'
import Tabs from './ui/Tabs.vue'
import Tag from './ui/Tag.vue'

const props = defineProps<{
  route: Route
  meeting?: Meeting
  leaders: Leader[]
  projects: Project[]
  secretaryName?: string
  mobile: boolean
  bossSiteText: string
  onNavigate: (path: string) => void
  onCloseMeeting: (meetingId: string) => void
  onMeetingSent: (meetingId: string) => void
}>()

const confirmingClose = ref(false)

const boardView = computed<BoardViewKind>(() => props.route.name === 'meeting' ? props.route.boardView || 'board' : 'board')
const participantNames = computed(() => (props.meeting?.participantIds ?? [])
  .map((id) => props.leaders.find((leader) => leader.id === id)?.name ?? id))
const mentionNames = computed(() => [...participantNames.value, 'Secretary'])
/** A meeting gathers several agents, so its skill picker is the union of their selections. */
const meetingSkillIds = computed(() => {
  const ids = new Set<string>()
  for (const id of props.meeting?.participantIds ?? []) {
    for (const skillId of agentSkills[id] ?? []) ids.add(skillId)
  }
  return [...ids]
})
const projectName = computed(() => props.projects.find((project) => project.id === props.meeting?.projectId)?.name ?? '')
const discussionOnly = computed(() => !props.meeting?.requirementId)

function backToList() {
  props.onNavigate(routePath({ name: 'meetings' }))
}
function setView(id: string) {
  if (!props.meeting) return
  props.onNavigate(routePath({ name: 'meeting', meetingId: props.meeting.id, boardView: id as BoardViewKind }))
}
function confirmClose() {
  if (!props.meeting) return
  confirmingClose.value = false
  props.onCloseMeeting(props.meeting.id)
}
</script>

<template>
  <section v-if="props.meeting" class="leader-page meeting-page">
    <PageHeader v-if="!props.mobile" :title="props.meeting.title" :sub="`创建于 ${props.meeting.createdAt}${props.meeting.status === 'closed' && props.meeting.closedAt ? ' · 结束于 ' + props.meeting.closedAt : ''}`">
      <template #actions>
        <Button variant="quiet" :on-click="backToList">← 会议列表</Button>
        <Button v-if="props.meeting.status === 'open'" :on-click="() => confirmingClose = true">结束会议</Button>
      </template>
    </PageHeader>

    <div v-if="confirmingClose" class="meeting-close-confirm" role="alertdialog" aria-label="确认结束会议">
      <div>
        <b>结束会议？</b>
        <span>结束后成员回到会前所在房间；会议记录保留为只读。</span>
      </div>
      <div class="meeting-close-actions">
        <Button size="sm" variant="quiet" :on-click="() => confirmingClose = false">取消</Button>
        <Button size="sm" variant="solid" :on-click="confirmClose">确认结束</Button>
      </div>
    </div>

    <section class="room meeting-room-host">
      <header class="room-head meeting-room-head">
        <div class="room-head-inner">
          <div class="meeting-room-top">
            <div class="meeting-participants" aria-label="会议成员">
              <span class="meeting-avatar"><Avatar name="你" seed="你" size="sm" /></span>
              <span v-for="id in props.meeting.participantIds" :key="id" class="meeting-avatar">
                <Avatar :name="props.leaders.find((leader) => leader.id === id)?.name || id" :seed="id" size="sm" />
              </span>
              <span class="meeting-avatar"><Avatar name="Secretary" seed="secretary" size="sm" /></span>
              <span class="meeting-participant-copy">
                <b>你、{{ participantNames.join('、') }} + {{ props.secretaryName || 'Secretary' }}</b>
                <span v-if="projectName">{{ projectName }}</span>
              </span>
            </div>
            <div class="meeting-room-side">
              <Tag v-if="discussionOnly">无关联需求 · 仅讨论</Tag>
              <Tag v-if="props.meeting.status === 'open'" alert>进行中</Tag>
              <span class="meeting-room-site mono"><Icon name="site" :size="12" /> {{ props.bossSiteText }}</span>
              <Button v-if="props.mobile && props.meeting.status === 'open'" size="sm" :on-click="() => confirmingClose = true">结束会议</Button>
            </div>
          </div>
          <div v-if="props.mobile && !discussionOnly" class="meeting-room-tabs">
            <Tabs
              :items="[{ id: 'board', label: '白板' }, { id: 'chat', label: '讨论' }]"
              :model-value="boardView"
              :on-select="setView"
            />
          </div>
        </div>
      </header>

      <div v-if="props.meeting.status === 'closed'" class="meeting-closed-banner">
        <span class="meeting-closed-title"><span class="dot closed"></span>已结束 · 只读</span>
        <span>{{ props.meeting.minutes || '未生成纪要' }}</span>
        <span class="meeting-closed-site mono">你的 site 已回到 {{ props.bossSiteText.replace('site: ', '') }}</span>
      </div>

      <div class="room-body meeting-room-body">
        <div class="room-inner">
          <BoardWorkspace
            :meeting-state="props.meeting.state"
            :view="boardView"
            :readonly="props.meeting.status === 'closed'"
            :discussion-only="discussionOnly"
            :mention-names="mentionNames"
            :secretary-name="props.secretaryName"
            :skill-ids="meetingSkillIds"
            :on-after-send="() => props.meeting && props.onMeetingSent(props.meeting.id)"
          />
        </div>
      </div>
    </section>
  </section>

  <section v-else class="leader-page meeting-page">
    <PageHeader v-if="!props.mobile" title="会议" />
    <EmptyState title="找不到这场会议">
      <Button :on-click="backToList">返回会议列表</Button>
    </EmptyState>
  </section>
</template>
