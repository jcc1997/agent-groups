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
import NestedTabs from './ui/NestedTabs.vue'
import Avatar from './ui/Avatar.vue'
import Button from './ui/Button.vue'
import Composer from './ui/Composer.vue'
import IconButton from './ui/IconButton.vue'
import ListRow from './ui/ListRow.vue'
import MessageBubble from './ui/MessageBubble.vue'
import PageHeader from './ui/PageHeader.vue'
import SectionHeader from './ui/SectionHeader.vue'
import SplitLayout from './ui/SplitLayout.vue'
import StatusDot from './ui/StatusDot.vue'
import Tag from './ui/Tag.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  meetingStates: Record<string, MeetingState>
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()

const draft = ref('')
const extraMessages = ref<Record<string, Message[]>>({})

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

function unread(leaderItem: Leader) {
  return leaderItem.messages.some((m) => m.unread)
}
function approvalPending(leaderItem: Leader) {
  return leaderItem.messages.some((m) => m.card?.kind === 'approval' && m.card.status === 'pending')
}
function noticeUnread(leaderItem: Leader) {
  return leaderItem.messages.some((m) => m.card?.kind === 'notice' && m.unread)
}
function statusLabel(status: Leader['status']) {
  return status === 'busy' ? '忙碌' : status === 'idle' ? '空闲' : status === 'stalled' ? '停滞' : '离线'
}
function tagOf(leaderItem: Leader) {
  if (leaderItem.pending) return leaderItem.pending.type === 'meeting' ? '会议' : '验收'
  if (approvalPending(leaderItem)) return '审批'
  if (noticeUnread(leaderItem)) return '知会'
  return ''
}
function tagAlert(leaderItem: Leader) {
  return approvalPending(leaderItem) || noticeUnread(leaderItem)
}
function summaryOf(leaderItem: Leader) {
  if (leaderItem.pending) return leaderItem.pending.summary
  const card = leaderItem.messages.find((m) => m.card)?.card
  if (card?.kind === 'approval') return card.title
  if (card?.kind === 'notice') return card.text
  return '直接消息'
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
  if (paneMode.value !== 'closed') paneMode.value = 'open'
}
function selectLeader(leaderItem: Leader) {
  activeId.value = leaderItem.id
  paneMode.value = 'open'
  props.onNavigate(`#/leaders/${leaderItem.id}/direct`)
}

function roomLabel(value: RoomKind) {
  return value === 'direct' ? '直聊' : value === 'meeting' ? '会议' : '验收'
}
function updateDraft(value: string) {
  draft.value = value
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
        <div class="leader-index-inner" tabindex="0" @focusin="focusList" @click="clickIndex">
        <div class="index-head"><span>列表</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span></div>
        <ListRow
          v-for="item in props.leaders"
          :key="item.id"
          variant="leader"
          :active="item.id === selectedId"
          :on-click="() => selectLeader(item)"
        >
          <template #leading><Avatar :name="item.name" :seed="item.id" /></template>
          <span class="leader-top">
            <span class="leader-name">{{ item.name }}</span>
            <span v-if="unread(item)" class="unread-dot"></span>
            <Tag v-if="tagOf(item)" :alert="tagAlert(item)">{{ tagOf(item) }}</Tag>
          </span>
          <span class="leader-desc">{{ summaryOf(item) }}</span>
          <span class="leader-meta">
            {{ item.runtime }} · <StatusDot :status="item.status" />{{ item.status }}
          </span>
        </ListRow>
        </div>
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
            <NestedTabs
              v-if="isSmall"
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
            <div class="brief">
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
      </section>
    </SplitLayout>
  </section>
</template>
