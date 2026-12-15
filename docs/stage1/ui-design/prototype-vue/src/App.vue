<script setup lang="ts">
import { computed, reactive, ref, watch, watchEffect } from 'vue'
import type { ComposerPayload, Leader, Meeting, Message, Project, RoomKind, Route, Secretary, SiteEntry, ThreadReply } from './types'
import { leaders as initialLeaders, meetings as initialMeetings, projects as initialProjects, secretary as initialSecretary } from './data'
import { navigate, parseRoute, routeMeta, routePath } from './router'
import { useEventListener, useRafFn, useToggle } from '@vueuse/core'
import { useViewport } from './composables/useViewport'
import { generateAgentName } from './lib/agentNames'
import { leaderPresence, roomLabel } from './lib/leader'
import { BOSS_SITE, acceptanceSiteId, buildSiteEntries, leaderSiteId, meetingSiteId, siteLabel } from './lib/sites'
import { niumaMembers } from './lib/skills'
import AccessGate from './components/AccessGate.vue'
import Onboarding from './components/Onboarding.vue'
import DesktopShell from './components/DesktopShell.vue'
import MobileShell from './components/MobileShell.vue'
import RouteContent from './components/RouteContent.vue'
import SearchOverlay from './components/SearchOverlay.vue'
import SitePanel from './components/SitePanel.vue'
import { getNotificationPermission, notifyNewMessage, requestNotificationPermission, type NotificationPermissionState } from './lib/browserNotifications'
import { agentSkills, defaultSkillIds } from './lib/skills'
import { defaultNode } from './lib/nodes'

const params = new URLSearchParams(location.search)
const token = params.get('token') || ''
const skipOnboarding = params.get('skipOnboarding') === '1'
const entered = ref(Boolean(token))
const onboarded = ref(Boolean(token) && (skipOnboarding || params.get('onboarded') === '1'))
const [dark, toggleDark] = useToggle(false)
const route = ref<Route>(parseRoute())
const previousRoute = ref<Route | null>(null)
const searchOpen = ref(false)
const sitePanelOpen = ref(false)
const notificationPermission = ref<NotificationPermissionState>(getNotificationPermission())

const leaders = ref<Leader[]>(initialLeaders.map((leader) => ({ ...leader, messages: leader.messages.map((message) => ({ ...message })) })))
const projects = ref<Project[]>(initialProjects)
const meetings = ref<Meeting[]>(initialMeetings.map((meeting) => ({
  ...meeting,
  participantIds: [...meeting.participantIds],
  preMeetingSites: { ...meeting.preMeetingSites },
  state: { ...meeting.state, messages: meeting.state.messages.map((message) => ({ ...message })) },
})))
const secretary = reactive<Secretary>({
  ...initialSecretary,
  skills: [...initialSecretary.skills],
  messages: initialSecretary.messages.map((message) => ({ ...message })),
})
const secretaryThinking = ref(false)
let secretaryReplyTimer: ReturnType<typeof setTimeout> | null = null
let secretaryReplyEpoch = 0

function cancelSecretaryReply() {
  secretaryReplyEpoch += 1
  if (secretaryReplyTimer) {
    clearTimeout(secretaryReplyTimer)
    secretaryReplyTimer = null
  }
  secretaryThinking.value = false
}

/**
 * site === currentRoomId. The boss's site changes only by sending a message
 * (or meeting entry/exit) — never by opening a tab, room or Cmd+K.
 */
const bossSite = ref(BOSS_SITE)
const leaderSites = reactive<Record<string, string>>(
  Object.fromEntries(initialLeaders.map((leader) => [leader.id, leaderSiteId(leader.id)])),
)
for (const meeting of initialMeetings) {
  if (meeting.status !== 'open') continue
  for (const leaderId of meeting.participantIds) if (leaderSites[leaderId]) leaderSites[leaderId] = meetingSiteId(meeting.id)
}
const secretaryUnread = computed(() => secretary.messages.some((message) => message.unread))
const bossSiteText = computed(() => `site: ${siteLabel(bossSite.value, leaders.value, meetings.value)}`)
const siteEntries = computed<SiteEntry[]>(() => buildSiteEntries({
  bossSite: bossSite.value,
  leaderSites,
  leaders: leaders.value,
  meetings: meetings.value,
  niuma: niumaMembers,
  secretaryName: secretary.name,
  secretaryOnline: secretary.status !== 'stalled',
}))

const { size } = useViewport()
const isMobile = computed(() => size.value === 'small')
const meta = computed(() => routeMeta(route.value))
const isDetail = computed(() => meta.value.view === 'detail')
const activeNav = computed(() => meta.value.section)

const activeLeader = computed(() => {
  const current = route.value
  if (current.name === 'leader' || current.name === 'leader-config') {
    return leaders.value.find((item) => item.id === current.leaderId) ?? null
  }
  return null
})
const activeMeeting = computed(() => {
  const current = route.value
  return current.name === 'meeting' ? meetings.value.find((item) => item.id === current.meetingId) ?? null : null
})
const activeRequirement = computed(() => {
  const current = route.value
  if (current.name !== 'project-requirement') return null
  const project = projects.value.find((item) => item.id === current.projectId)
  return project?.requirements.find((item) => item.id === current.requirementId) ?? null
})
const activeProject = computed(() => {
  const current = route.value
  if (current.name === 'project' || current.name === 'project-settings' || current.name === 'project-knowledge' || current.name === 'project-requirement') {
    return projects.value.find((item) => item.id === current.projectId) ?? null
  }
  return null
})

/** Mobile page-stack topbar: one contextual header, no duplicate room header. */
const topbarTitle = computed(() => {
  if (route.value.name === 'project-requirement') return '需求'
  const current = route.value
  if (current.name === 'leader') return activeLeader.value?.name || 'Leader'
  if (current.name === 'leader-config') return 'Leader 配置'
  if (current.name === 'secretary') return secretary.name
  if (current.name === 'meeting') return activeMeeting.value?.title || '会议'
  if (current.name === 'meetings') return '会议'
  if (current.name === 'project' || current.name === 'project-settings' || current.name === 'project-knowledge') return activeProject.value?.name || '项目'
  return meta.value.title
})
const topbarSubtitle = computed(() => {
  const current = route.value
  if (current.name === 'leader') {
    const leader = activeLeader.value
    if (!leader) return ''
    return `${roomLabel(current.room)} · ${leader.runtime} · ${leaderPresence(leader, leaderSites[leader.id])}`
  }
  if (current.name === 'leader-config') return activeLeader.value?.name || ''
  if (current.name === 'secretary') {
    const status = secretary.status === 'busy' ? '工作中' : secretary.status === 'sleeping' ? '已停止' : '随行'
    return `Secretary · ${status}`
  }
  if (current.name === 'meeting') {
    const meeting = activeMeeting.value
    return meeting ? `${meeting.participantIds.length + 2} 人 · ${meeting.status === 'open' ? '进行中' : '已结束'}` : ''
  }
  if (current.name === 'project-knowledge') return '知识库'
  if (current.name === 'project-requirement') {
    return activeProject.value && activeRequirement.value
      ? `${activeProject.value.name} / ${activeRequirement.value.title}`
      : ''
  }
  if (current.name === 'project' || current.name === 'project-settings') return ''
  return ''
})
function openLeaderConfig() {
  if (activeLeader.value) go(routePath({ name: 'leader-config', leaderId: activeLeader.value.id }))
}
function openProjectSettings() {
  const current = route.value
  if (current.name === 'project') go(routePath({ name: 'project-settings', projectId: current.projectId }))
}

const { resume: scheduleScrollReset, pause: pauseScrollReset } = useRafFn(
  () => {
    const main = document.querySelector<HTMLElement>('.main')
    if (main) main.scrollTop = 0
    pauseScrollReset()
  },
  { immediate: false },
)

function syncRoute() {
  const next = parseRoute()
  if (routePath(route.value) !== routePath(next)) previousRoute.value = route.value
  route.value = next
  scheduleScrollReset()
  if (next.name === 'secretary') {
    for (const message of secretary.messages) message.unread = false
  }
}
function go(path: string) {
  navigate(path)
}
function goBack() {
  if (isMobile.value && previousRoute.value?.name === 'project-requirement') {
    go(routePath(previousRoute.value))
    return
  }
  const parent = meta.value.backPath
  if (parent) go(parent)
}
async function requestNotifications() {
  notificationPermission.value = await requestNotificationPermission()
}
async function simulateIncomingMessage() {
  if (notificationPermission.value === 'default') await requestNotifications()
  const meeting = meetings.value.find((item) => item.status === 'open')
  if (!meeting) return
  const speaker = leaders.value.find((leader) => meeting.participantIds.includes(leader.id))
  if (!speaker) return
  const text = '跨零点方案我补了一版，放在会议讨论里，请你确认。'
  meeting.state.messages.push({ id: `sim-${Date.now()}`, name: speaker.name, from: 'leader', text, at: '现在' })
  notifyNewMessage({ title: `${meeting.title} · 会议`, body: text, path: `#/meetings/${meeting.id}/chat` })
}
function openSearch() {
  searchOpen.value = true
}
function closeSearch() {
  searchOpen.value = false
}
function onSearchKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault()
    openSearch()
  }
}
useEventListener(window, 'keydown', onSearchKeydown)
function openSitePanel() { sitePanelOpen.value = true }
function closeSitePanel() { sitePanelOpen.value = false }

function decideCard(id: string, status: 'approved' | 'rejected') {
  for (const leader of leaders.value) {
    const message = leader.messages.find((m) => m.card?.kind === 'approval' && m.card.id === id)
    if (message?.card?.kind === 'approval') {
      message.card.status = status
      message.unread = false
    }
  }
}

function replaceQuery(updates: Record<string, string>) {
  const url = new URL(location.href)
  for (const [key, value] of Object.entries(updates)) url.searchParams.set(key, value)
  history.replaceState(null, '', url)
}
function onEnter(value: string) {
  if (!value.trim()) return
  entered.value = true
  replaceQuery({ token: value.trim() })
}
function toggleTheme() {
  toggleDark()
}

function syncSecretaryMessageNames() {
  for (const message of secretary.messages) if (message.from === 'secretary') message.name = secretary.name
  for (const meeting of meetings.value) {
    for (const message of meeting.state.messages) if (message.from === 'secretary') message.name = secretary.name
  }
}
function createSecretary(value: { name?: string; runtime: string; model?: string; prompt?: string; skills?: string[] }) {
  secretary.name = value.name?.trim() || 'Old Humpy'
  syncSecretaryMessageNames()
  secretary.runtime = value.runtime || secretary.runtime
  secretary.model = value.model || secretary.model
  secretary.prompt = value.prompt ?? secretary.prompt
  secretary.skills = value.skills?.length ? [...value.skills] : ['secretary-duty']
  secretary.status = 'idle'
}
function updateSecretary(patch: Partial<Secretary>) {
  if (patch.status === 'sleeping' || patch.runtime !== undefined) cancelSecretaryReply()
  if (patch.name !== undefined && patch.name.trim()) {
    secretary.name = patch.name.trim()
    syncSecretaryMessageNames()
  }
  if (patch.runtime !== undefined) secretary.runtime = patch.runtime
  if (patch.model !== undefined) secretary.model = patch.model
  if (patch.prompt !== undefined) secretary.prompt = patch.prompt
  if (patch.skills !== undefined) secretary.skills = [...patch.skills]
  if (patch.status !== undefined) secretary.status = patch.status
}
function resetSecretarySession() {
  cancelSecretaryReply()
  secretary.status = 'idle'
  const name = secretary.name
  secretary.messages.splice(0, secretary.messages.length, {
    id: `sec-reset-${Date.now()}`,
    from: 'secretary', name, text: '会话已重置。新的对话开始了；长期知识文档仍然保留。', at: '现在',
  })
}
function createLeader(value: { name: string; runtime: string; model?: string; nodeId?: string; prompt?: string; skills?: string[] }) {
  const id = `l${Date.now()}`
  const slug = generateAgentName().slug
  leaders.value.push({
    id,
    slug,
    name: value.name,
    runtime: value.runtime,
    model: value.model,
    prompt: value.prompt,
    nodeId: value.nodeId ?? defaultNode()?.id,
    status: 'idle',
    messages: [],
  })
  agentSkills[id] = [...(value.skills ?? defaultSkillIds())]
  leaderSites[id] = leaderSiteId(id)
  go(routePath({ name: 'leader', leaderId: id, room: 'direct' }))
}
function createProject(value: { name: string }) {
  const id = `p${Date.now()}`
  projects.value.push({ id, name: value.name, description: '', requirements: [] })
  go(routePath({ name: 'project', projectId: id }))
}
function onFinishOnboarding() {
  onboarded.value = true
  replaceQuery({ onboarded: '1' })
  navigate(routePath({ name: 'secretary' }))
}

/** Sending a message is the only boss action that changes boss/secretary site. */
function onBossSent(leaderId: string, room: RoomKind) {
  if (room === 'direct') {
    const site = leaderSiteId(leaderId)
    bossSite.value = site
    leaderSites[leaderId] = site
  } else {
    const site = acceptanceSiteId(leaderId)
    bossSite.value = site
    leaderSites[leaderId] = site
  }
}

function onMeetingSent(meetingId: string) {
  if (meetings.value.some((meeting) => meeting.id === meetingId)) bossSite.value = meetingSiteId(meetingId)
}

function confirmMeetingRequest(requestId: string) {
  let found = false
  for (const leader of leaders.value) {
    for (const message of leader.messages) {
      const card = message.card
      if (!card || card.kind !== 'meeting_request' || card.id !== requestId || card.status !== 'pending') continue
      found = true
      const id = `mtg-${Date.now()}`
      const preMeetingSites: Record<string, string> = { boss: bossSite.value }
      for (const participantId of card.participantIds) {
        preMeetingSites[participantId] = leaderSites[participantId] ?? leaderSiteId(participantId)
      }
      const agenda = card.agenda || '对齐目标、范围、验收与下一步。'
      const meeting: Meeting = {
        id,
        title: card.title,
        status: 'open',
        participantIds: [...card.participantIds],
        createdAt: '刚刚',
        preMeetingSites,
        sourceRequestId: card.id,
        state: {
          pageId: '', draft: '', chatOpen: false,
          messages: [
            {
              id: `${id}-agenda`, name: secretary.name, from: 'secretary', role: 'secretary', at: '现在',
              text: `会议开始。议程：${agenda} 请参会者直接给结论；结束前我会收束未决项。`,
            },
            ...card.participantIds.map((participantId, index) => ({
              id: `${id}-join-${participantId}`,
              name: leaders.value.find((item) => item.id === participantId)?.name ?? participantId,
              from: 'leader' as const,
              role: 'leader',
              at: '现在',
              text: index === 0 ? '已到场。先把已确认的范围和风险同步一下。' : '已到场，我补充跨团队依赖。',
            })),
          ],
        },
      }
      meetings.value.push(meeting)
      for (const participantId of card.participantIds) leaderSites[participantId] = meetingSiteId(id)
      bossSite.value = meetingSiteId(id)
      card.status = 'confirmed'
      message.unread = false
      go(routePath({ name: 'meeting', meetingId: id }))
      break
    }
    if (found) break
  }
}

function closeMeeting(meetingId: string) {
  const meeting = meetings.value.find((item) => item.id === meetingId)
  if (!meeting || meeting.status === 'closed') return
  const site = meetingSiteId(meeting.id)
  meeting.status = 'closed'
  meeting.closedAt = '刚刚'
  if (bossSite.value === site) bossSite.value = meeting.preMeetingSites.boss || BOSS_SITE
  for (const participantId of meeting.participantIds) {
    if (leaderSites[participantId] === site) {
      leaderSites[participantId] = meeting.preMeetingSites[participantId] || leaderSiteId(participantId)
    }
  }
  // Hub/UI must not fabricate secretary minutes on close. The secretary agent
  // produces conclusions per its prompt/skill before the boss asks to end.
  meeting.state.messages.push({
    id: `${meeting.id}-closed-${Date.now()}`,
    name: '系统', at: '现在',
    text: '会议已结束。聊天与已产生的纪要保留为只读。',
  })
}

function secretaryReplyFor(text: string): string {
  const lower = text.toLowerCase()
  if (lower.includes('idle') || text.includes('空闲')) {
    const idle = leaders.value.filter((leader) => leader.status === 'idle')
    return idle.length
      ? `现在 idle 的 leader：${idle.map((leader) => leader.name).join('、')}。其余 leader 都还在忙。`
      : '现在没有 idle 的 leader。'
  }
  if (text.includes('进度') || text.includes('总结')) {
    const lines = leaders.value.map((leader) => `${leader.name}：${leader.messages[leader.messages.length - 1]?.text?.slice(0, 28) || '暂无汇报'}`)
    return `当前 leader 进展：\n${lines.join('\n')}`
  }
  if (text.includes('会议') || text.includes('拉会')) {
    return '好。我会先确认参会人，再发起会议；确认后你会自动进入会议室。'
  }
  if (text.includes('删掉') || text.includes('删除')) {
    return '删除 leader 是破坏性操作。如果确定要删，请把 leader 的名字和原因一起告诉我；我会按你的明确指令执行。'
  }
  if (text.includes('周') && text.includes('审批')) {
    return '周 leader 的越界审批还在待你裁决：只写临时目录，风险低。需要我准备同意或拒绝的结论吗？'
  }
  return '收到。我会跟进这件事：先把你的要求整理成给对应 leader 的 prompt，再同步结果给你。'
}

function sendBossRoom(payload: ComposerPayload) {
  const text = payload.text.trim()
  if (!text && !payload.images.length) return
  if (secretary.status === 'sleeping' || secretaryThinking.value) return
  bossSite.value = BOSS_SITE
  if (secretary.messages.some((message) => message.unread)) {
    for (const message of secretary.messages) message.unread = false
  }
  secretary.messages.push({
    id: `boss-${Date.now()}`, from: 'boss', name: '你', text,
    html: payload.html, images: payload.images, tokens: payload.tokens, at: '现在',
  })
  secretaryThinking.value = true
  secretary.status = 'busy'
  const epoch = ++secretaryReplyEpoch
  secretaryReplyTimer = window.setTimeout(() => {
    secretaryReplyTimer = null
    if (epoch !== secretaryReplyEpoch || secretary.status === 'sleeping') return
    secretary.messages.push({
      id: `sec-${Date.now()}`, from: 'secretary', name: secretary.name,
      text: secretaryReplyFor(text), at: '现在',
    })
    secretaryThinking.value = false
    secretary.status = 'idle'
  }, 700)
}

if (route.value.name === 'secretary') {
  for (const message of secretary.messages) message.unread = false
}
watchEffect(() => {
  document.documentElement.dataset.theme = dark.value ? 'dark' : 'light'
})
watch(route, (next) => {
  sitePanelOpen.value = false
  if (next.name === 'leader') {
    const active = leaders.value.find((leader) => leader.id === next.leaderId)
    if (active) for (const message of active.messages) message.unread = false
  }
}, { immediate: true })

useEventListener(window, 'hashchange', syncRoute)
</script>

<template>
  <AccessGate v-if="!entered" :on-enter="onEnter" />
  <Onboarding
    v-else-if="!onboarded"
    :on-finish="onFinishOnboarding"
    :on-create-secretary="createSecretary"
    :initial-secretary="{ runtime: secretary.runtime, model: secretary.model }"
  />
  <DesktopShell
    v-else-if="!isMobile"
    :detail="isDetail"
    :page="route.name"
    :section="meta.section"
    :active="activeNav"
    :boss-site="bossSiteText"
    :on-site-panel="openSitePanel"
    :on-theme="toggleTheme"
    :on-settings="() => go(routePath({ name: 'settings', section: 'access' }))"
    :on-search="openSearch"
    :on-navigate="go"
  >
    <RouteContent
      :route="route"
      :leaders="leaders"
      :projects="projects"
      :meetings="meetings"
      :secretary="secretary"
      :leader-sites="leaderSites"
      :secretary-unread="secretaryUnread"
      :secretary-thinking="secretaryThinking"
      :boss-site-text="bossSiteText"
      :mobile="isMobile"
      :on-navigate="go"
      :on-decide="decideCard"
      :on-create-leader="createLeader"
      :on-create-project="createProject"
      :on-confirm-meeting="confirmMeetingRequest"
      :on-close-meeting="closeMeeting"
      :on-boss-sent="onBossSent"
      :on-meeting-sent="onMeetingSent"
      :on-boss-room-send="sendBossRoom"
      :on-update-secretary="updateSecretary"
      :on-reset-secretary-session="resetSecretarySession"
      :dark="dark"
      :on-toggle-theme="toggleDark"
      :notification-permission="notificationPermission"
      :on-request-notifications="requestNotifications"
      :on-simulate-message="simulateIncomingMessage"
    />
  </DesktopShell>

  <MobileShell
    v-else
    :detail="isDetail"
    :page="route.name"
    :section="meta.section"
    :active="activeNav"
    :context="{
      title: topbarTitle,
      subtitle: topbarSubtitle,
      site: route.name === 'leader' || route.name === 'secretary' || route.name === 'meeting' ? bossSiteText : undefined,
      backLabel: meta.backLabel,
      avatarName: activeLeader && route.name === 'leader' ? activeLeader.name : route.name === 'secretary' ? secretary.name : '',
      avatarSeed: activeLeader?.id ?? (route.name === 'secretary' ? 'secretary' : undefined),
      onBack: goBack,
      onConfig: route.name === 'leader'
        ? openLeaderConfig
        : route.name === 'project'
          ? openProjectSettings
          : undefined,
      actionLabel: route.name === 'project' ? '项目设置' : 'Leader 配置',
    }"
    :boss-site="bossSiteText"
    :on-site-panel="openSitePanel"
    :on-navigate="go"
    :dark="dark"
    :on-theme="toggleTheme"
    :on-search="openSearch"
  >
    <RouteContent
      :route="route"
      :leaders="leaders"
      :projects="projects"
      :meetings="meetings"
      :secretary="secretary"
      :leader-sites="leaderSites"
      :secretary-unread="secretaryUnread"
      :secretary-thinking="secretaryThinking"
      :boss-site-text="bossSiteText"
      :mobile="isMobile"
      :on-navigate="go"
      :on-decide="decideCard"
      :on-create-leader="createLeader"
      :on-create-project="createProject"
      :on-confirm-meeting="confirmMeetingRequest"
      :on-close-meeting="closeMeeting"
      :on-boss-sent="onBossSent"
      :on-meeting-sent="onMeetingSent"
      :on-boss-room-send="sendBossRoom"
      :on-update-secretary="updateSecretary"
      :on-reset-secretary-session="resetSecretarySession"
      :dark="dark"
      :on-toggle-theme="toggleDark"
      :notification-permission="notificationPermission"
      :on-request-notifications="requestNotifications"
      :on-simulate-message="simulateIncomingMessage"
    />
  </MobileShell>

  <SearchOverlay
    v-if="searchOpen"
    :mobile="isMobile"
    :leaders="leaders"
    :projects="projects"
    :on-close="closeSearch"
    :on-navigate="go"
  />
  <SitePanel
    v-if="sitePanelOpen"
    :entries="siteEntries"
    :secretary="secretary"
    :on-close="closeSitePanel"
  />
</template>
