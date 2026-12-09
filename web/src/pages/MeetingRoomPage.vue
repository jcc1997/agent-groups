<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { Agent, ChatMessage } from '../api/types'
import { isRoomClosed } from '../lib/agent'
import { readDraft, writeDraft } from '../lib/drafts'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useRoomsStore } from '../stores/rooms'
import { useUiStore } from '../stores/ui'
import Avatar from '../components/ui/Avatar.vue'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import Composer from '../components/room/Composer.vue'
import MessageItem from '../components/room/MessageItem.vue'

const route = useRoute()
const router = useRouter()
const agents = useAgentsStore()
const rooms = useRoomsStore()
const events = useEventsStore()
const ui = useUiStore()

const roomId = computed(() => String(route.params.id ?? ''))
const loading = ref(true)
const error = ref('')
const sendError = ref('')
const sending = ref(false)
const closing = ref(false)

const room = computed(() => rooms.roomsById[roomId.value])
const agent = computed<Agent | undefined>(() => {
  if (room.value?.agentId) return agents.byId.get(room.value.agentId)
  return agents.agents.find((item) => rooms.roomsOf(item.id).some((candidate) => candidate.id === roomId.value))
})
const messages = computed<ChatMessage[]>(() => rooms.messagesOf(roomId.value))
const decisions = computed(() => rooms.decisionsOf(roomId.value))
const closed = computed(
  () => isRoomClosed(room.value) || room.value?.meeting?.status === 'closed',
)
const title = computed(() => room.value?.title || room.value?.meeting?.title || '会议房间')
const headerSub = computed(() => {
  if (closed.value) return '会议已结束 · 只读'
  return agent.value ? `${agent.value.name} · 进行中` : '会议进行中'
})

const draftScope = `room:${roomId.value}:meeting`
const draft = ref(readDraft(draftScope))
watch(draft, (value) => writeDraft(draftScope, value))

const fallbackAgent = computed<Agent>(() => ({
  id: agent.value?.id ?? 'unknown',
  name: agent.value?.name ?? 'leader',
  role: 'leader',
  runtime: '—',
  status: 'unknown',
  statusRaw: 'unknown',
}))

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    await agents.load()
    const loaded = await rooms.loadRoom(roomId.value)
    if (!loaded) {
      error.value = rooms.roomError[roomId.value] || '会议房间加载失败。'
      return
    }
    await rooms.loadMessages(roomId.value, { limit: 100 })
    if (rooms.messagesError[roomId.value]) error.value = rooms.messagesError[roomId.value]
  } finally {
    loading.value = false
  }
}

onMounted(load)

let wasDisconnected = false
watch(
  () => events.status,
  async (status) => {
    if (status === 'reconnecting' || status === 'offline') wasDisconnected = true
    if (status === 'live' && wasDisconnected) {
      wasDisconnected = false
      await rooms.loadRoom(roomId.value)
      await rooms.syncMessages(roomId.value)
    }
  },
)

async function send(): Promise<void> {
  const text = draft.value.trim()
  if (!text || sending.value) return
  sending.value = true
  sendError.value = ''
  const result = await rooms.sendText(roomId.value, text)
  sending.value = false
  if (result) {
    sendError.value = result
    return
  }
  draft.value = ''
}

function retrySend(localId: string): void {
  void rooms.retry(roomId.value, localId).then((result) => {
    if (result) ui.toast(`重试失败：${result}`, 'error')
  })
}

async function closeMeeting(): Promise<void> {
  if (closing.value) return
  const result = await ui.confirm({
    title: '结束会议？',
    body: '结束后会议房间关闭，只能查看历史消息；leader 会收到关闭事件。',
    confirmLabel: '结束会议',
    danger: true,
  })
  if (!result.ok) return
  closing.value = true
  const failure = await rooms.closeRoom(roomId.value)
  closing.value = false
  if (failure) {
    ui.toast(`结束会议失败：${failure}`, 'error')
    return
  }
  ui.toast('会议已结束')
}

function goBack(): void {
  const query: Record<string, string> = {}
  if (agent.value?.id) query.leader = agent.value.id
  void router.push({ name: 'leaders', query })
}
</script>

<template>
  <section
    class="leader-page meeting-page"
    data-testid="meeting-page"
    :data-room-id="roomId"
    :data-room-status="room?.status ?? ''"
  >
    <PageHeader title="会议房间" :sub="headerSub">
      <template #actions>
        <Button size="sm" :on-click="goBack">返回直聊</Button>
        <Button
          v-if="!closed && room"
          variant="solid"
          size="sm"
          data-testid="meeting-close"
          :loading="closing"
          :on-click="closeMeeting"
        >结束会议</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="error"
      :message="error"
      hint="会议房间复用 /api/v1/rooms 与消息接口；请确认房间存在。"
      :on-retry="load"
    />

    <div class="room meeting-room" data-testid="meeting-room-panel" :data-room-id="roomId">
      <header class="room-head">
        <div class="room-head-inner">
          <div class="room-title-row">
            <Avatar :name="agent?.name || 'leader'" :seed="agent?.id || 'meeting'" size="md" />
            <div class="room-title-copy">
              <div class="room-name">{{ title }}</div>
              <div class="room-meta">
                <span>会议房间</span><span>·</span>
                <span>{{ closed ? '已结束' : '进行中' }}</span>
                <span v-if="room?.meeting?.id" class="mono">· {{ room.meeting.id }}</span>
                <span class="mono">· {{ roomId }}</span>
              </div>
            </div>
          </div>
        </div>
      </header>

      <div class="room-body">
        <div class="room-inner">
          <div v-if="closed" class="room-closed-note" data-testid="meeting-closed">
            会议已结束，只能查看历史消息。
          </div>

          <div v-if="loading && !messages.length" class="timeline-skeleton" aria-hidden="true">
            <div v-for="index in 3" :key="index" class="skeleton-msg">
              <span class="skeleton-avatar"></span>
              <span class="skeleton-lines">
                <span class="skeleton-line short"></span>
                <span class="skeleton-line"></span>
              </span>
            </div>
          </div>

          <EmptyState
            v-else-if="!loading && !messages.length && !error"
            title="会议还没有消息"
            description="会议房间用于讨论与白板协作；消息会实时出现在这里。"
          />

          <div v-else class="timeline">
            <MessageItem
              v-for="message in messages"
              :key="message.id"
              :message="message"
              :agent="agent ?? fallbackAgent"
              :decisions="decisions"
              :on-decide="() => {}"
              :on-retry-send="retrySend"
            />
          </div>
        </div>
      </div>

      <div v-if="sendError" class="composer-error" role="alert">{{ sendError }}</div>
      <Composer
        v-if="!closed && room"
        :model-value="draft"
        :disabled="closed || !room"
        :sending="sending"
        placeholder="在会议里发言；Enter 发送，Shift+Enter 换行"
        :on-update="(value) => (draft = value)"
        :on-send="send"
      />
      <div v-else-if="closed" class="acceptance-footer">
        <Button variant="solid" :on-click="goBack">返回直聊</Button>
      </div>
    </div>
  </section>
</template>
