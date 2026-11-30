<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { BoardViewKind, ComposerPayload, Leader, Message, RoomKind, Route } from '../types'
import { acceptance } from '../data'
import { useViewport } from '../composables/useViewport'
import type { MeetingState } from '../composables/useMeetingStore'
import BoardWorkspace from './BoardWorkspace.vue'
import Icon from './Icon.vue'
import LeaderConfig from './LeaderConfig.vue'
import MessageCard from './MessageCard.vue'
import Tabs from './ui/Tabs.vue'
import Avatar from './ui/Avatar.vue'
import LeaderIndex from './LeaderIndex.vue'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import IconButton from './ui/IconButton.vue'
import MessageBubble from './ui/MessageBubble.vue'
import PageHeader from './ui/PageHeader.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'
import StatusDot from './ui/StatusDot.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  meetingStates: Record<string, MeetingState>
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()

const draft = ref('')
const extraMessages = ref<Record<string, Message[]>>({})
const acceptanceDraft = ref('')
const extraAcceptanceMessages = ref<Record<string, Message[]>>({})

const { size } = useViewport()
const isDesktop = computed(() => size.value !== 'small')
const initialDesktop = isDesktop.value
const routeLeaderId = props.route.name === 'leader' || props.route.name === 'leader-config' ? props.route.leaderId : ''
const activeId = ref(routeLeaderId || (initialDesktop ? props.leaders[0]?.id || '' : ''))
const paneMode = ref<'closed' | 'narrow' | 'open'>(
  routeLeaderId ? 'open' : activeId.value ? 'narrow' : 'closed',
)
const selectedId = computed(() => activeId.value)
const leader = computed(() => props.leaders.find((l) => l.id === selectedId.value))
const isConfig = computed(() => props.route.name === 'leader-config')
const isSmall = computed(() => size.value === 'small')
const room = computed<RoomKind>(() => (props.route.name === 'leader' ? props.route.room : 'direct'))
const boardView = computed<BoardViewKind>(() => (props.route.name === 'leader' && props.route.room === 'meeting' ? props.route.boardView || 'board' : 'board'))
const paneOpen = computed(() => paneMode.value !== 'closed')
const paneState = computed<'closed' | 'narrow' | 'open'>(() => (leader.value ? paneMode.value : 'closed'))

watch(size, (next) => {
  if (next !== 'small' && !activeId.value) {
    activeId.value = props.leaders[0]?.id || ''
    paneMode.value = activeId.value ? 'narrow' : 'closed'
  }
  if (next === 'small' && props.route.name === 'leaders') {
    activeId.value = ''
    paneMode.value = 'closed'
  }
})

watch(() => props.route, (next) => {
  if (next.name === 'leader' || next.name === 'leader-config') {
    activeId.value = next.leaderId
    paneMode.value = 'open'
  } else if (next.name === 'leaders') {
    // Desktop keeps the selected room as a narrow pane. Mobile stays a list.
    if (isDesktop.value && activeId.value) {
      paneMode.value = 'narrow'
    } else {
      activeId.value = ''
      paneMode.value = 'closed'
    }
  }
})
const meetingState = computed(() => {
  if (!leader.value) return null
  return props.meetingStates[leader.value.id] ?? null
})
const messages = computed(() => {
  if (!leader.value) return []
  return [...leader.value.messages, ...(extraMessages.value[leader.value.id] || [])]
})
const acceptanceMessages = computed(() => {
  if (!leader.value) return []
  return [...leader.value.messages, ...(extraAcceptanceMessages.value[leader.value.id] || [])]
})

function statusLabel(status: Leader['status']) {
  return status === 'busy' ? '忙碌' : status === 'idle' ? '空闲' : status === 'stalled' ? '停滞' : '离线'
}
function roomsFor(leaderItem: Leader): RoomKind[] {
  const rooms: RoomKind[] = ['direct']
  if (leaderItem.pending?.type === 'meeting') rooms.push('meeting')
  if (leaderItem.pending?.type === 'acceptance') rooms.push('acceptance')
  return rooms
}
function focusList(event: FocusEvent) {
  if (paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function clickIndex(event: MouseEvent) {
  if (paneMode.value !== 'open') return
  const target = event.target as HTMLElement | null
  if (target?.closest('.leader-row')) return
  paneMode.value = 'narrow'
}
function focusRoom() {
  if (paneMode.value === 'closed') return
  paneMode.value = 'open'
  if (isDesktop.value && props.route.name === 'leaders') {
    props.onNavigate(`#/leaders/${activeId.value}/direct`)
  }
}
function selectLeader(leaderItem: Leader) {
  activeId.value = leaderItem.id
  if (isDesktop.value) {
    // Row click only selects; the pane opens when the room receives focus.
    paneMode.value = 'narrow'
    return
  }
  paneMode.value = 'open'
  props.onNavigate(`#/leaders/${leaderItem.id}/direct`)
}

function roomLabel(value: RoomKind) {
  return value === 'direct' ? '直聊' : value === 'meeting' ? '会议' : '验收'
}
function updateDraft(value: string) {
  draft.value = value
}
function updateAcceptanceDraft(value: string) {
  acceptanceDraft.value = value
}
function sendAcceptance(payload: ComposerPayload) {
  if (!leader.value || (!payload.text.trim() && !payload.images.length)) return
  const id = `${leader.value.id}-acceptance-${Date.now()}`
  extraAcceptanceMessages.value = {
    ...extraAcceptanceMessages.value,
    [leader.value.id]: [
      ...(extraAcceptanceMessages.value[leader.value.id] || []),
      { id, from: 'boss', name: '你', text: payload.text.trim(), html: payload.html, images: payload.images },
    ],
  }
  acceptanceDraft.value = ''
}
function send(payload: ComposerPayload) {
  if (!leader.value || (!payload.text.trim() && !payload.images.length)) return
  const id = `${leader.value.id}-${Date.now()}`
  extraMessages.value = {
    ...extraMessages.value,
    [leader.value.id]: [
      ...(extraMessages.value[leader.value.id] || []),
      { id, from: 'boss', name: '你', text: payload.text.trim(), html: payload.html, images: payload.images },
    ],
  }
  draft.value = ''
}
function navigateRoom(value: RoomKind) {
  if (!leader.value) return
  props.onNavigate(value === 'meeting'
    ? `#/leaders/${leader.value.id}/meeting/board`
    : `#/leaders/${leader.value.id}/${value}`)
}
function navigateBoardView(value: BoardViewKind) {
  if (leader.value) props.onNavigate(`#/leaders/${leader.value.id}/meeting/${value}`)
}
function openConfig() {
  if (leader.value) props.onNavigate(`#/leaders/${leader.value.id}/config`)
}
function backToDirect() {
  if (leader.value) props.onNavigate(`#/leaders/${leader.value.id}/direct`)
  else props.onNavigate('#/leaders')
}
</script>

<template>
  <section class="leader-page">
    <PageHeader title="Leader">
      <template #actions>
        <Button>＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <SplitLayout variant="leader" :state="paneState">
      <template #index>
        <LeaderIndex
          :leaders="props.leaders"
          :active-id="selectedId"
          :on-select="selectLeader"
          :on-focus-list="focusList"
          :on-click-index="clickIndex"
        />
      </template>

      <section v-if="leader && paneOpen" class="room" @focusin="focusRoom" @click="focusRoom">
        <header class="room-head">
          <div class="room-head-inner">
          <div class="room-title-row">
            <Avatar :name="leader.name" :seed="leader.id" size="md" />
            <div>
              <div class="room-name">{{ leader.name }}</div>
              <div class="room-meta">
                <span>{{ leader.runtime }}</span><span>·</span>
                <StatusDot :status="leader.status" /><span>{{ statusLabel(leader.status) }}</span>
              </div>
            </div>
          </div>
          <div v-if="!isConfig" class="room-tabs-row">
            <Tabs
              v-if="isSmall"
              variant="nested"
              :items="roomsFor(leader).map((r) => ({
                id: r,
                label: roomLabel(r),
                children: r === 'meeting'
                  ? [{ id: 'board', label: '白板' }, { id: 'chat', label: '讨论' }]
                  : undefined,
              }))"
              :model-value="room"
              :on-select="(id) => navigateRoom(id as RoomKind)"
              :sub-value="boardView"
              :on-sub-select="(id) => navigateBoardView(id as BoardViewKind)"
            />
            <Tabs
              v-else
              :items="roomsFor(leader).map((r) => ({ id: r, label: roomLabel(r) }))"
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
            :leader-name="leader.name"
            :on-back="backToDirect"
          />

          <template v-else-if="room === 'meeting'">
            <BoardWorkspace v-if="meetingState" :meeting-state="meetingState" :view="boardView" />
          </template>

          <template v-else-if="room === 'acceptance'">
            <div class="acceptance-room">
              <div class="brief acceptance-context">
                <SectionHeader
                  layout="stacked"
                  num="验收 · 已自验"
                  :title="acceptance.title"
                  :description="acceptance.summary"
                />
                <div class="brief-label">怎么验证</div>
                <ol class="brief-list"><li v-for="step in acceptance.verify" :key="step">{{ step }}</li></ol>
                <div class="brief-label">证据</div>
                <ul class="brief-list"><li v-for="item in acceptance.evidence" :key="item">{{ item }}</li></ul>
                <div class="brief-label">已知限制</div>
                <p class="brief-lede">{{ acceptance.limits }}</p>
                <div class="brief-actions">
                  <Button>打回</Button><Button variant="solid">通过</Button>
                </div>
              </div>
              <div class="timeline acceptance-timeline">
                <MessageBubble
                  v-for="message in acceptanceMessages"
                  :key="message.id"
                  :name="message.name"
                  :seed="message.from === 'boss' ? '你' : message.name === leader.name ? leader.id : message.name"
                  :role="message.from === 'boss' ? 'boss' : 'leader'"
                  :text="message.text"
                  :html="message.html"
                  :images="message.images"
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
                :seed="message.from === 'boss' ? '你' : message.name === leader.name ? leader.id : message.name"
                :role="message.from === 'boss' ? 'boss' : 'leader'"
                :text="message.text"
                :html="message.html"
                :images="message.images"
                :tone="message.from"
              >
                <MessageCard
                  v-if="message.card"
                  :card="message.card"
                  :on-decide="props.onDecide"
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
        />
        <Composer
          v-else-if="!isConfig && room === 'acceptance'"
          :model-value="acceptanceDraft"
          :on-update="updateAcceptanceDraft"
          :on-send="sendAcceptance"
        />
      </section>
    </SplitLayout>
  </section>
</template>
