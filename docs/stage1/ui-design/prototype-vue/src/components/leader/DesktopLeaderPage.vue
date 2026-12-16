<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import type { ComposerToken, Leader, Message, RoomKind, Route, Secretary, ThreadReply } from '../../types'
import { acceptance } from '../../data'
import { consumeListFocusPending, markListFocusPending } from '../../lib/listFocusIntent'
import { useLeaderRoom } from '../../composables/useLeaderRoom'
import { useViewport } from '../../composables/useViewport'
import { leaderPresence, roomLabel } from '../../lib/leader'
import { agentSkills, niumaMembers } from '../../lib/skills'
import { routePath } from '../../router'
import Icon from '../Icon.vue'
import LeaderConfig from '../LeaderConfig.vue'
import MessageCard from '../MessageCard.vue'
import AcceptanceCard from '../room/AcceptanceCard.vue'
import Tabs from '../ui/Tabs.vue'
import DesktopLeaderIndex from './DesktopLeaderIndex.vue'
import Button from '../ui/Button.vue'
import CreateDialog from '../ui/CreateDialog.vue'
import Composer from '../ui/Composer.vue'
import IconButton from '../ui/IconButton.vue'
import MessageBubble from '../ui/MessageBubble.vue'
import PageHeader from '../ui/PageHeader.vue'
import SplitLayout from '../ui/SplitLayout.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  secretary: Secretary
  secretaryUnread: boolean
  leaderSites: Record<string, string>
  bossSiteText: string
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
  onCreateLeader: (value: { name: string; runtime: string; model?: string; nodeId?: string }) => void
  onConfirmMeeting: (requestId: string) => void
  onBossSent: (leaderId: string, room: RoomKind) => void
}>()

const { width } = useViewport()
/** 721–900 is a compact page stack: the list page OR the room page, never both. */
const isCompact = computed(() => width.value > 720 && width.value <= 900)
const routeLeaderId = props.route.name === 'leader' || props.route.name === 'leader-config' ? props.route.leaderId : ''
const activeId = ref(routeLeaderId || props.leaders[0]?.id || '')
const paneMode = ref<'closed' | 'narrow' | 'open'>(
  routeLeaderId ? 'open' : activeId.value ? 'narrow' : 'closed',
)
const roomRoute = computed(() => props.route.name === 'leader' || props.route.name === 'leader-config')
const viewState = computed<'closed' | 'narrow' | 'open'>(() => {
  if (isCompact.value) return roomRoute.value ? 'open' : 'closed'
  return paneMode.value
})
const compactRoom = computed(() => isCompact.value && roomRoute.value)
const selectedId = computed(() => activeId.value)
const leader = computed(() => props.leaders.find((l) => l.id === selectedId.value))
const paneOpen = computed(() => viewState.value !== 'closed')
const paneState = computed<'closed' | 'narrow' | 'open'>(() => (leader.value ? viewState.value : 'closed'))

const showCreate = ref(false)
function focusList() {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
function onListPointerDown() {
  if (isCompact.value || paneMode.value !== 'open') return
  paneMode.value = 'narrow'
}
const acceptanceThread: ThreadReply[] = [
  { id: 'acceptance-r1', name: '小北', text: 'QA 已按这三步跑完，API 78/78、UI 36/36 都通过。', at: '今天 10:20' },
  { id: 'acceptance-r2', name: '阿岚', text: '内网地址我在工位能访问，出门打不开属于已知限制。', at: '今天 10:26' },
]

const {
  isConfig,
  room,
  rooms,
  draft,
  acceptanceDraft,
  messages,
  acceptanceMessages,
  threadTarget,
  startThread,
  cancelThread,
  repliesFor,
  updateDraft,
  updateAcceptanceDraft,
  send,
  sendAcceptance,
  navigateRoom,
  openConfig,
  backToDirect,
} = useLeaderRoom({
  route: () => props.route,
  leader: () => leader.value,
  navigate: props.onNavigate,
  secretaryName: props.secretary.name,
  onBossSent: (sentRoom) => {
    if (leader.value) props.onBossSent(leader.value.id, sentRoom)
  },
})

watch(() => props.route, (next) => {
  if (next.name === 'leader' || next.name === 'leader-config') {
    activeId.value = next.leaderId
    const pending = consumeListFocusPending()
    paneMode.value = isCompact.value ? 'open' : pending ? 'narrow' : 'open'
  } else if (next.name === 'leaders') {
    // Desktop keeps the selected room as a narrow pane while the list regains focus.
    paneMode.value = activeId.value ? 'narrow' : 'closed'
  }
})

onMounted(() => {
  if (consumeListFocusPending()) {
    paneMode.value = 'narrow'
    return
  }
  if (props.route.name === 'leader' || props.route.name === 'leader-config') paneMode.value = 'open'
})

function clickIndex(event: MouseEvent) {
  if (isCompact.value || paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom() {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
  if (props.route.name === 'leaders' || (props.route.name === 'leader' && props.route.leaderId !== activeId.value)) {
    props.onNavigate(routePath({ name: 'leader', leaderId: activeId.value, room: 'direct' }))
  }
}
function selectLeader(leaderItem: Leader) {
  activeId.value = leaderItem.id
  if (isCompact.value) {
    // Compact is a route-driven page stack: selecting a leader opens its room page.
    if (props.route.name === 'leader' && props.route.leaderId === leaderItem.id) return
    props.onNavigate(routePath({ name: 'leader', leaderId: leaderItem.id, room: 'direct' }))
    return
  }
  // Selecting from the list keeps the list focused (narrow); the URL follows
  // the selection so reload / back-forward never points at another leader.
  paneMode.value = 'narrow'
  if (props.route.name === 'leader' && props.route.leaderId === leaderItem.id) return
  markListFocusPending()
  props.onNavigate(routePath({ name: 'leader', leaderId: leaderItem.id, room: 'direct' }))
}

function selectSecretary() {
  // A list item click keeps the list focused; only the room focus expands it.
  if (!isCompact.value) markListFocusPending()
  props.onNavigate(routePath({ name: 'secretary' }))
}

function backToList() {
  props.onNavigate(routePath({ name: 'leaders' }))
}

const tokenRequest = ref<{ token: ComposerToken; nonce: number } | null>(null)
function mention(name: string) {
  tokenRequest.value = { token: { type: 'mention', id: name, label: name }, nonce: Date.now() }
}
const chatMembers = computed(() => {
  const names = new Set<string>()
  if (leader.value) names.add(leader.value.name)
  for (const message of [...messages.value, ...acceptanceMessages.value]) {
    names.add(message.name)
    for (const reply of message.replies || []) names.add(reply.name)
  }
  return [...names]
})
const mentionNames = computed(() => ['Secretary', ...chatMembers.value.filter((name) => name !== '你')])
const leaderSkillIds = computed(() => (leader.value ? agentSkills[leader.value.id] : undefined))
function mentionDescription(name: string) {
  if (name === 'Secretary' || name === props.secretary.name) return '幕僚长'
  if (props.leaders.some((item) => item.name === name)) return 'Leader'
  const member = niumaMembers.find((item) => name === item.name || name.startsWith(`${item.name}（`))
  return member ? `niuma · ${member.role}` : undefined
}
const composerTokenSources = computed(() => [{
  type: 'mention',
  label: '成员',
  items: mentionNames.value.map((name) => ({
    type: 'mention',
    id: name,
    label: name,
    description: mentionDescription(name),
  })),
}])
const acceptanceCardMessage = computed<Message>(() => ({
  id: 'acceptance-card',
  from: 'leader',
  name: leader.value?.name || 'leader',
  text: acceptance.summary,
  at: '今天 10:15',
  replies: acceptanceThread,
}))
function handleThreadToggle(message: Message, open: boolean) {
  if (open) startThread(message)
  else if (threadTarget.value?.id === message.id) cancelThread()
}
</script>

<template>
  <section class="leader-page">
    <PageHeader v-if="!compactRoom" title="Leader">
      <template #actions>
        <Button :on-click="() => showCreate = true">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <SplitLayout variant="leader" :state="paneState" :class="{ 'is-compact': isCompact }">
      <template #index>
        <DesktopLeaderIndex
          :leaders="props.leaders"
          :leader-sites="props.leaderSites"
          :secretary="props.secretary"
          :secretary-unread="props.secretaryUnread"
          :active-id="selectedId"
          :on-select="selectLeader"
          :on-select-secretary="selectSecretary"
          :on-click-index="clickIndex"
          :on-focus-list="focusList"
          :on-pointer-down="onListPointerDown"
        />
      </template>

      <div v-if="compactRoom" class="compact-room-bar">
        <button type="button" class="compact-room-back" aria-label="返回 Leader 列表" @click="backToList">
          <Icon name="arrow-left" :size="16" />
          <span>返回 Leader 列表</span>
        </button>
      </div>

      <section v-if="leader && paneOpen" class="room" @focusin="focusRoom" @click="focusRoom">
        <header class="room-head">
          <div class="room-head-inner">
          <div class="room-title-row">
            <div>
              <div class="room-name">{{ leader.name }}</div>
              <div class="room-meta">
                <span>{{ leader.runtime }}</span>
                <span class="room-presence">{{ leaderPresence(leader, props.leaderSites[leader.id]) }}</span>
                <span class="room-site">{{ props.bossSiteText }}</span>
              </div>
            </div>
          </div>
          <div v-if="!isConfig" class="room-tabs-row">
            <Tabs
              :items="rooms.map((r) => ({ id: r, label: roomLabel(r) }))"
              :model-value="room"
              :on-select="(id) => navigateRoom(id as RoomKind)"
            />
          </div>
          <IconButton
            v-if="!isConfig"
            class="room-config-entry"
            label="Leader 配置"
            :on-click="openConfig"
          >
            <Icon name="settings" :size="15" />
          </IconButton>
          </div>
        </header>

        <div class="room-body">
          <div class="room-inner">
          <LeaderConfig
            v-if="isConfig"
            :leader-id="leader.id"
            :leader-name="leader.name"
            :leader-runtime="leader.runtime"
            :leader-model="leader.model"
            :leader-prompt="leader.prompt"
            :leader-node-id="leader.nodeId"
            :on-back="backToDirect"
          />

          <template v-else-if="room === 'acceptance'">
            <div class="acceptance-room">
              <div class="timeline acceptance-timeline">
                <MessageBubble
                  :name="acceptanceCardMessage.name"
                  :seed="leader.id"
                  role=""
                  text=""
                  tone="leader"
                  :replies="repliesFor(acceptanceCardMessage)"
                  :at="acceptanceCardMessage.at"
                  :on-start-thread="() => startThread(acceptanceCardMessage)"
                  :on-thread-toggle="(open) => handleThreadToggle(acceptanceCardMessage, open)"
                  :on-mention="mention"
                >
                  <AcceptanceCard :acceptance="acceptance" />
                </MessageBubble>
                <MessageBubble
                  v-for="message in acceptanceMessages"
                  :key="message.id"
                  :name="message.name"
                  :seed="message.from === 'boss' ? '你' : message.from === 'secretary' ? 'secretary' : leader.id"
                  :role="message.from === 'boss' ? 'Boss' : message.from === 'secretary' ? '幕僚长' : ''"
                  :text="message.text"
                  :html="message.html"
                  :images="message.images"
              :replies="repliesFor(message)"
              :at="message.at"
                :on-start-thread="() => startThread(message)"
                :on-thread-toggle="(open) => handleThreadToggle(message, open)"
                :on-mention="mention"
                  :tone="message.from"
                />
              </div>
            </div>
          </template>

          <template v-else>
            <div class="timeline">
              <MessageBubble
                v-for="message in messages"
                :key="message.id"
                :name="message.name"
                :seed="message.from === 'boss' ? '你' : message.from === 'secretary' ? 'secretary' : message.name === leader.name ? leader.id : message.name"
                :role="message.from === 'boss' ? 'Boss' : message.from === 'secretary' ? '幕僚长' : ''"
                :text="message.text"
                :html="message.html"
                :images="message.images"
              :replies="repliesFor(message)"
              :at="message.at"
                :on-start-thread="() => startThread(message)"
                :on-thread-toggle="(open) => handleThreadToggle(message, open)"
                :on-mention="mention"
                :tone="message.from"
              >
                <MessageCard
                  v-if="message.card"
                  :card="message.card"
                  :leaders="props.leaders"
                  :secretary-name="props.secretary.name"
                  :on-decide="props.onDecide"
                  :on-confirm-meeting="props.onConfirmMeeting"
                />
              </MessageBubble>
            </div>
          </template>
          </div>
        </div>

        <Composer
          v-if="!isConfig && room === 'direct'"
          :model-value="draft"
          :on-update="updateDraft"
          :on-send="send"
          :reply-to="threadTarget ? { name: threadTarget.name, excerpt: threadTarget.text, onCancel: cancelThread } : undefined"
          :token-sources="composerTokenSources"
          :skill-ids="leaderSkillIds"
          :token-request="tokenRequest || undefined"
        />
        <Composer
          v-else-if="!isConfig && room === 'acceptance'"
          :model-value="acceptanceDraft"
          :on-update="updateAcceptanceDraft"
          :on-send="sendAcceptance"
          :reply-to="threadTarget ? { name: threadTarget.name, excerpt: threadTarget.text, onCancel: cancelThread } : undefined"
          :token-sources="composerTokenSources"
          :skill-ids="leaderSkillIds"
          :token-request="tokenRequest || undefined"
        />
      </section>
    </SplitLayout>
    <CreateDialog
    v-if="showCreate"
    kind="leader"
    :on-close="() => showCreate = false"
    :on-submit="(value) => { props.onCreateLeader(value); showCreate = false }"
  />
  </section>
</template>
