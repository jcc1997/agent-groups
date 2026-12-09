<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { ChatMessage } from '../api/types'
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

const room = computed(() => rooms.roomsById[roomId.value])
const agent = computed(() => {
  const agentId = room.value?.agentId
  if (agentId) return agents.byId.get(agentId)
  return agents.agents.find((item) => rooms.roomsOf(item.id).some((candidate) => candidate.id === roomId.value))
})
const agentName = computed(() => agent.value?.name ?? 'leader')

const messages = computed<ChatMessage[]>(() => rooms.messagesOf(roomId.value))
const decisions = computed(() => rooms.decisionsOf(roomId.value))
const acceptanceMessage = computed<ChatMessage | undefined>(() =>
  [...messages.value].reverse().find((message) => message.kind === 'acceptance'),
)
const acceptanceDecision = computed(() =>
  acceptanceMessage.value ? decisions.value.get(acceptanceMessage.value.id) : undefined,
)
const decided = computed(() => acceptanceDecision.value?.status === 'decided')
const closed = computed(() => isRoomClosed(room.value) || decided.value)

const draftScope = `room:${roomId.value}:acceptance`
const draft = ref(readDraft(draftScope))
watch(draft, (value) => writeDraft(draftScope, value))

const headerSub = computed(() => {
  if (closed.value) return `${agentName.value} · 验收已裁决`
  if (!room.value && !loading.value) return `${agentName.value} · 房间加载失败`
  return `${agentName.value} · 等待你验收`
})

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    await agents.load()
    const loaded = await rooms.loadRoom(roomId.value)
    if (!loaded) {
      error.value = rooms.roomError[roomId.value] || '验收房间加载失败。'
      return
    }
    await rooms.loadMessages(roomId.value, { limit: 100 })
    if (rooms.messagesError[roomId.value]) error.value = rooms.messagesError[roomId.value]
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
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

async function decide(message: ChatMessage, decision: 'approved' | 'rejected'): Promise<void> {
  const approved = decision === 'approved'
  const result = await ui.confirm({
    title: approved ? '验收通过？' : '打回这次验收？',
    body: approved
      ? '验收通过后需求将关闭，leader 的团队会停止。'
      : '请说明需要修改什么，leader 会收到。',
    confirmLabel: approved ? '通过' : '打回',
    danger: !approved,
    note: {
      label: approved ? '说明（可选）' : '需要修改什么',
      placeholder: approved ? '可以补充一句给 leader 的说明' : '例如：登录页在移动端仍然溢出',
      required: !approved,
    },
  })
  if (!result.ok) return
  const sendResult = await rooms.sendDecision(roomId.value, {
    refMessageId: message.id,
    decision,
    note: result.note,
  })
  if (sendResult) {
    ui.toast(`裁决发送失败：${sendResult}`, 'error')
    return
  }
  ui.toast(approved ? '验收已通过，房间将关闭' : '已打回，leader 会收到说明')
  await rooms.loadRoom(roomId.value)
}

function retrySend(localId: string): void {
  void rooms.retry(roomId.value, localId).then((result) => {
    if (result) ui.toast(`重试失败：${result}`, 'error')
  })
}

async function sendFollowUp(): Promise<void> {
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

function goBack(): void {
  const query: Record<string, string> = {}
  if (agent.value?.id) query.leader = agent.value.id
  void router.push({ name: 'leaders', query })
}
</script>

<template>
  <section class="leader-page acceptance-page" data-testid="acceptance-page">
    <PageHeader title="验收房间" :sub="headerSub">
      <template #actions>
        <Button :on-click="goBack">返回直聊</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="error"
      :message="error"
      hint="验收房间依赖 /api/v1/rooms 与消息接口；如果 M3 接口尚未就绪，请稍后重试。"
      :on-retry="load"
    />

    <div class="room acceptance-room" data-testid="acceptance-room-panel" :data-room-id="roomId" :data-status="room?.status ?? ''">
      <header class="room-head">
        <div class="room-head-inner">
          <div class="room-title-row">
            <Avatar :name="agentName" :seed="agent?.id || agentName" size="md" />
            <div class="room-title-copy">
              <div class="room-name">{{ agentName }} · 验收</div>
              <div class="room-meta">
                <span>验收房间</span><span>·</span>
                <span>{{ closed ? '已裁决' : '等待你验收' }}</span>
                <span v-if="room">· <span class="mono">{{ room.id }}</span></span>
              </div>
            </div>
          </div>
        </div>
      </header>

      <div class="room-body">
        <div class="room-inner">
          <div v-if="closed" class="room-closed-note" data-testid="acceptance-closed">
            验收已裁决，房间已关闭；如需继续请在直聊里追问 leader。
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
            title="还没有验收消息"
            description="验收卡由 leader 的 acceptance_submit 工具提交后出现在这里。"
          >
            <Button size="sm" :on-click="goBack">返回直聊</Button>
          </EmptyState>

          <div v-else class="timeline acceptance-timeline">
            <MessageItem
              v-for="message in messages"
              :key="message.id"
              :message="message"
              :agent="agent ?? { id: 'unknown', name: agentName, role: 'leader', runtime: '—', status: 'unknown', statusRaw: 'unknown' }"
              :decisions="decisions"
              :on-decide="decide"
              :on-retry-send="retrySend"
            />
          </div>
        </div>
      </div>

      <div v-if="!closed && room" class="acceptance-composer">
        <div v-if="sendError" class="composer-error" role="alert">{{ sendError }}</div>
        <Composer
          :model-value="draft"
          :disabled="!room"
          :sending="sending"
          placeholder="追问 leader；Enter 发送，Shift+Enter 换行"
          :on-update="(value) => (draft = value)"
          :on-send="sendFollowUp"
        />
      </div>
      <div v-else-if="closed" class="acceptance-footer">
        <Button variant="solid" :on-click="goBack">返回直聊</Button>
      </div>
    </div>
  </section>
</template>
