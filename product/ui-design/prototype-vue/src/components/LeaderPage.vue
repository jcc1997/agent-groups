<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Leader, Message, RoomKind, Route } from '../types'
import { acceptance } from '../data'
import BoardWorkspace from './BoardWorkspace.vue'
import LeaderConfig from './LeaderConfig.vue'
import MessageCard from './MessageCard.vue'

const props = defineProps<{
  route: Route
  leaders: Leader[]
  onNavigate: (path: string) => void
  onDecide: (id: string, status: 'approved' | 'rejected') => void
}>()

const draft = ref('')
const extraMessages = ref<Record<string, Message[]>>({})

const selectedId = computed(() => {
  if (props.route.name === 'leader' || props.route.name === 'leader-config') return props.route.leaderId
  return ''
})
const leader = computed(() => props.leaders.find((l) => l.id === selectedId.value))
const isConfig = computed(() => props.route.name === 'leader-config')
const room = computed<RoomKind>(() => (props.route.name === 'leader' ? props.route.room : 'direct'))
const collapsed = computed(() => props.route.name === 'leader')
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
function selectLeader(leaderItem: Leader) {
  props.onNavigate(`#/leaders/${leaderItem.id}/direct`)
}
function roomLabel(value: RoomKind) {
  return value === 'direct' ? '直聊' : value === 'meeting' ? '会议' : '验收'
}
function send() {
  if (!leader.value || !draft.value.trim()) return
  const id = `${leader.value.id}-${Date.now()}`
  extraMessages.value = {
    ...extraMessages.value,
    [leader.value.id]: [...(extraMessages.value[leader.value.id] || []), { id, from: 'boss', name: '你', text: draft.value.trim() }],
  }
  draft.value = ''
}
function navigateRoom(value: RoomKind) {
  if (!leader.value) return
  props.onNavigate(`#/leaders/${leader.value.id}/${value}`)
}
function backToDirect() {
  if (leader.value) props.onNavigate(`#/leaders/${leader.value.id}/direct`)
  else props.onNavigate('#/leaders')
}
</script>

<template>
  <section class="leader-page">
    <div class="page-head">
      <div>
        <div class="kicker">工作区</div>
        <h1 class="page-title">Leader</h1>
        <p class="page-sub">{{ props.leaders.length }} 个 leader；房间是交互载体。</p>
      </div>
      <div class="page-actions"><button class="btn">＋ 创建 leader</button></div>
    </div>

    <div class="leader-layout" :class="{ collapsed }">
      <aside class="leader-index">
        <div class="index-head"><span>列表</span><span>{{ String(props.leaders.length).padStart(2, '0') }}</span></div>
        <button
          v-for="item in props.leaders"
          :key="item.id"
          class="leader-row"
          :class="{ active: item.id === selectedId }"
          @click="selectLeader(item)"
        >
          <span class="avatar">{{ item.name.slice(0, 1) }}</span>
          <span class="leader-main">
            <span class="leader-top">
              <span class="leader-name">{{ item.name }}</span>
              <span v-if="unread(item)" class="unread-dot"></span>
              <span v-if="tagOf(item)" class="tag" :class="{ alert: tagAlert(item) }">{{ tagOf(item) }}</span>
            </span>
            <span class="leader-desc">{{ summaryOf(item) }}</span>
            <span class="leader-meta">
              {{ item.runtime }} · <span class="dot" :class="item.status"></span>{{ item.status }}
            </span>
          </span>
        </button>
      </aside>

      <section v-if="!leader" class="room empty-room">
        <div class="room-body">
          <p class="muted">选择左侧一个 leader，进入它的房间。</p>
        </div>
      </section>

      <section v-else class="room">
        <header class="room-head">
          <div class="room-title-row">
            <button class="icon-btn" title="返回全部 leader" @click="props.onNavigate('#/leaders')">←</button>
            <div>
              <div class="room-name">{{ leader.name }}</div>
              <div class="room-meta">
                <span>{{ leader.runtime }}</span><span>·</span>
                <span class="dot" :class="leader.status"></span><span>{{ leader.status }}</span>
              </div>
            </div>
          </div>
          <div v-if="!isConfig" class="room-tabs">
            <button
              v-for="r in roomsFor(leader)"
              :key="r"
              class="room-tab"
              :class="{ active: room === r }"
              @click="navigateRoom(r)"
            >{{ roomLabel(r) }}</button>
          </div>
        </header>

        <div class="room-body">
          <LeaderConfig
            v-if="isConfig"
            :leader-name="leader.name"
            :on-back="backToDirect"
          />

          <template v-else-if="room === 'meeting'">
            <BoardWorkspace />
          </template>

          <template v-else-if="room === 'acceptance'">
            <div class="brief">
              <div class="kicker">验收 · 已自验</div>
              <div class="brief-title">{{ acceptance.title }}</div>
              <p class="brief-lede">{{ acceptance.summary }}</p>
              <div class="brief-label">怎么验证</div>
              <ol class="brief-list"><li v-for="step in acceptance.verify" :key="step">{{ step }}</li></ol>
              <div class="brief-label">证据</div>
              <ul class="brief-list"><li v-for="item in acceptance.evidence" :key="item">{{ item }}</li></ul>
              <div class="brief-label">已知限制</div>
              <p class="brief-lede">{{ acceptance.limits }}</p>
              <div class="brief-actions">
                <button class="btn">打回</button><button class="btn btn-solid">通过</button>
              </div>
            </div>
          </template>

          <template v-else>
            <div class="timeline">
              <div
                v-for="message in messages"
                :key="message.id"
                class="msg"
                :class="{ boss: message.from === 'boss' }"
              >
                <span class="msg-avatar">{{ message.name.slice(0, 1) }}</span>
                <div>
                  <div class="msg-meta"><span>{{ message.name }}</span><span>{{ message.from === 'boss' ? 'boss' : 'leader' }}</span></div>
                  <div class="msg-text">{{ message.text }}</div>
                  <MessageCard
                    v-if="message.card"
                    :card="message.card"
                    :on-decide="props.onDecide"
                  />
                </div>
              </div>
            </div>
          </template>
        </div>

        <div v-if="!isConfig && room === 'direct'" class="composer">
          <input v-model="draft" placeholder="说点什么…" @keydown.enter="send" />
          <button class="btn btn-solid" @click="send">发送</button>
        </div>
      </section>
    </div>
  </section>
</template>
