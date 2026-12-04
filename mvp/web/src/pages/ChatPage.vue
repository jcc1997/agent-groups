<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  ApiError,
  acceptanceIdOf,
  decideAcceptance,
  decorateMessages,
  findAcceptanceTodoForRoom,
  isAcceptanceMissing,
  loadAcceptance,
  loadAgents,
  loadRoomMembers,
  loadRoomMessages,
  loadRooms,
  loadTodos,
  mergeChatMessages,
  sendRoomMessage,
  toApiError,
} from '../api/client.ts'
import {
  AGENT_STATUS_LABEL,
  AGENT_STATUS_TONE,
  ROOM_KIND_LABEL,
  ROOM_STATUS_LABEL,
  avatarText,
  formatClock,
  formatTodoTime,
  roomTitleWithLeader,
} from '../api/format.ts'
import { startRoomEvents } from '../api/realtime.ts'
import type {
  Acceptance,
  AcceptanceDecision,
  AgentSummary,
  ChatMessage,
  RawRoomMessage,
  RealtimeTransport,
  RoomInfo,
  RoomMember,
  TodoItem,
} from '../api/types.ts'
import {
  clearRoomTarget,
  goToRoom,
  setChatTitle,
  useNavigation,
  type RoomIntent,
} from '../navigation.ts'

const { roomTarget } = useNavigation()

const rooms = ref<RoomInfo[]>([])
const membersByRoom = ref<Record<string, RoomMember[]>>({})
const agents = ref<AgentSummary[]>([])
const todos = ref<TodoItem[]>([])
const selectedRoomId = ref<string | null>(null)
const missingRoom = ref(false)
const loadingRooms = ref(true)
const loadingRoom = ref(false)
const refreshing = ref(false)
const listError = ref<ApiError | null>(null)
const roomError = ref<ApiError | null>(null)
const messages = ref<ChatMessage[]>([])
const draft = ref('')
const sending = ref(false)
const sendError = ref<ApiError | null>(null)
const transport = ref<RealtimeTransport | 'connecting'>('connecting')

// 验收房间卡片：验收记录 + 对应待办 + 裁决交互状态。
const acceptance = ref<Acceptance | null>(null)
const acceptanceTodo = ref<TodoItem | null>(null)
const acceptanceLoading = ref(false)
const acceptanceError = ref<ApiError | null>(null)
const acceptanceMissing = ref(false)
const deciding = ref<AcceptanceDecision | null>(null)
const decideError = ref<ApiError | null>(null)
const decisionNote = ref('')
const rejectOpen = ref(false)
const rejectReason = ref('')
let acceptanceToken = 0

/** bootstrap 完成后才能响应 hash 里的房间深链。 */
let ready = false
let roomToken = 0
let pulling = false
let stopRealtime: (() => void) | null = null

const directRooms = computed(() => rooms.value.filter((room) => room.kind === 'direct'))
const selectedRoom = computed(() =>
  selectedRoomId.value ? rooms.value.find((room) => room.id === selectedRoomId.value) ?? null : null,
)
const selectedMembers = computed(() =>
  selectedRoomId.value ? membersByRoom.value[selectedRoomId.value] ?? [] : [],
)
const leaderMember = computed(
  () => selectedMembers.value.find((member) => member.role === 'leader') ?? null,
)
const leaderName = computed(() => leaderMember.value?.displayName ?? '')
const leaderAgent = computed(() => {
  const agentId = leaderMember.value?.agentId
  return agentId ? agents.value.find((agent) => agent.id === agentId) ?? null : null
})
function agentIsStalled(agent: AgentSummary | null): boolean {
  return agent?.health?.state === 'stalled'
}

function agentStatusLabelOf(agent: AgentSummary | null): string {
  if (!agent) return '状态未知'
  return agentIsStalled(agent) ? '无响应' : AGENT_STATUS_LABEL[agent.status]
}

function agentToneOf(agent: AgentSummary | null): 'idle' | 'busy' | 'offline' {
  if (!agent) return 'offline'
  return agentIsStalled(agent) ? 'busy' : AGENT_STATUS_TONE[agent.status]
}

const leaderStatus = computed(() => agentStatusLabelOf(leaderAgent.value))
const leaderTodo = computed(() => {
  const leader = leaderMember.value
  if (!leader) return null
  return (
    todos.value.find(
      (todo) =>
        todo.status === 'pending' &&
        ((leader.agentId && todo.leaderId === leader.agentId) ||
          (!todo.leaderId && todo.leaderName === leader.displayName)),
    ) ?? null
  )
})
const leaderTone = computed(() => agentToneOf(leaderAgent.value))
const isDirectRoom = computed(() => selectedRoom.value?.kind === 'direct')
const kindLabel = computed(() => (selectedRoom.value ? ROOM_KIND_LABEL[selectedRoom.value.kind] : ''))
const statusLabel = computed(() => (selectedRoom.value ? ROOM_STATUS_LABEL[selectedRoom.value.status] : ''))
const roomTitle = computed(() => {
  const room = selectedRoom.value
  if (!room) return ''
  return room.kind === 'direct' ? roomTitleWithLeader(room.title, leaderName.value) : room.title
})
const missingIntent = computed<RoomIntent | null>(() => roomTarget.value)
const missingLabel = computed(() => missingIntent.value?.label ?? missingIntent.value?.id ?? '房间不可用')
const showBack = computed(
  () => missingRoom.value || (selectedRoom.value !== null && selectedRoom.value.kind !== 'direct'),
)
const headTitle = computed(() => {
  if (missingRoom.value) return missingLabel.value
  if (selectedRoom.value) return roomTitle.value
  return '直聊'
})
const headSub = computed(() => {
  if (missingRoom.value) {
    return `房间深链 · ${missingIntent.value?.id ?? '未知房间'} · 还没有在 hub 里创建`
  }
  if (selectedRoom.value) {
    const count = selectedMembers.value.length
    return isDirectRoom.value
      ? `直聊 · 常驻房间 · ${count} 位成员`
      : `${kindLabel.value}房间 · ${statusLabel.value} · ${count} 位成员`
  }
  if (loadingRooms.value) return '正在读取 GET /api/rooms…'
  if (listError.value) return '房间列表加载失败'
  return '还没有 leader 直聊；新增 leader 后 hub 会自动开房。'
})
const transportLabel = computed(() => {
  if (transport.value === 'sse') return '实时'
  if (transport.value === 'polling') return '轮询'
  return '连接中'
})
const sourceLabel = computed(() => {
  if (loadingRooms.value) return '加载中'
  if (listError.value) return '加载失败'
  return `接口数据 · ${transportLabel.value}`
})
const composerDisabled = computed(
  () =>
    !selectedRoom.value ||
    selectedRoom.value.status === 'closed' ||
    loadingRoom.value ||
    sending.value,
)
const canSend = computed(() => !composerDisabled.value && draft.value.trim().length > 0)
const composerPlaceholder = computed(() => {
  if (isDirectRoom.value) return `给${leaderName.value || '对方'}发消息…`
  return selectedRoom.value ? `在 ${roomTitle.value} 发言…` : '发送消息…'
})
const memberNames = computed(() => selectedMembers.value.map((member) => member.displayName).join(' · '))
const lastSeq = computed(() => {
  const last = messages.value[messages.value.length - 1]
  return last ? last.seq : 0
})

// ---------------------------------------------------------------------------
// 验收卡片
// ---------------------------------------------------------------------------

const isAcceptanceRoom = computed(() => selectedRoom.value?.kind === 'acceptance')

/** pending 判定以验收记录为准；记录还没拿到时退回待办状态。 */
const acceptancePending = computed(() => {
  if (!isAcceptanceRoom.value) return false
  const record = acceptance.value
  if (record) return record.status === 'submitted'
  return acceptanceTodo.value?.status === 'pending'
})

const acceptanceTone = computed<'pending' | 'accepted' | 'rejected'>(() => {
  const status = acceptance.value?.status
  if (status === 'accepted' || status === 'rejected') return status
  return 'pending'
})

const acceptanceStatusLabel = computed(() => {
  if (acceptanceTone.value === 'accepted') return '已通过'
  if (acceptanceTone.value === 'rejected') return '已打回'
  return '待裁决'
})

const acceptanceCreatedAt = computed(
  () => acceptance.value?.createdAt ?? acceptanceTodo.value?.createdAt ?? '',
)
const acceptanceTitle = computed(
  () => acceptance.value?.summary ?? acceptanceTodo.value?.title ?? '验收记录',
)
const acceptanceResultText = computed(() => {
  const record = acceptance.value
  if (!record) return ''
  const when = record.resolvedAt ? ` · ${formatTodoTime(record.resolvedAt)}` : ''
  if (record.status === 'accepted') {
    return `boss已通过${when}。结论不可逆，leader 已收到反馈。`
  }
  if (record.status === 'rejected') {
    return `boss已打回${when}。原因已发给 leader；重交会开新的验收房间。`
  }
  return ''
})
const rejectConfirmDisabled = computed(
  () => rejectReason.value.trim().length === 0 || deciding.value !== null,
)

// ---------------------------------------------------------------------------
// 数据加载
// ---------------------------------------------------------------------------

function leaderOf(room: RoomInfo): RoomMember | undefined {
  return (membersByRoom.value[room.id] ?? []).find((member) => member.role === 'leader')
}

function agentOf(room: RoomInfo): AgentSummary | null {
  const agentId = leaderOf(room)?.agentId
  return agentId ? agents.value.find((agent) => agent.id === agentId) ?? null : null
}

function roomLabel(room: RoomInfo): string {
  return roomTitleWithLeader(room.title, leaderOf(room)?.displayName)
}

function roomInitial(room: RoomInfo): string {
  return avatarText(leaderOf(room)?.displayName ?? room.title)
}

function roomTone(room: RoomInfo): 'idle' | 'busy' | 'offline' {
  return agentToneOf(agentOf(room))
}

function roomStatusText(room: RoomInfo): string {
  return agentOf(room) ? agentStatusLabelOf(agentOf(room)) : '直聊'
}

async function ensureMembers(roomId: string, force = false): Promise<RoomMember[]> {
  const cached = membersByRoom.value[roomId]
  if (!force && cached) return cached
  const members = await loadRoomMembers(roomId)
  membersByRoom.value = { ...membersByRoom.value, [roomId]: members }
  return members
}

function clearSelection(): void {
  selectedRoomId.value = null
  loadingRoom.value = false
  roomError.value = null
  messages.value = []
  resetAcceptance()
  setChatTitle(null)
}

function showMissing(intent: RoomIntent): void {
  showMissingState()
  missingRoom.value = true
  setChatTitle(intent.label ?? '房间不可用')
}

function showMissingState(): void {
  selectedRoomId.value = null
  loadingRoom.value = false
  roomError.value = null
  sendError.value = null
  messages.value = []
  resetAcceptance()
}

// ---------------------------------------------------------------------------
// 验收卡片：加载 + 裁决
// ---------------------------------------------------------------------------

function resetAcceptance(): void {
  acceptanceToken += 1
  acceptance.value = null
  acceptanceTodo.value = null
  acceptanceLoading.value = false
  acceptanceError.value = null
  acceptanceMissing.value = false
  deciding.value = null
  decideError.value = null
  decisionNote.value = ''
  rejectOpen.value = false
  rejectReason.value = ''
}

/**
 * 验收房间的卡片数据链：`GET /api/todos` 里按 kind=acceptance + context.roomId 命中待办，
 * 再用 context.acceptanceId 取验收详情。待办 done 也照样取，用来回看裁决结果。
 * 找不到（没有待办 / 验收被删）只标记空态，不抛错；其它失败才展示结构化错误。
 */
async function loadRoomAcceptance(roomId: string): Promise<void> {
  resetAcceptance()
  const token = acceptanceToken
  const todo = findAcceptanceTodoForRoom(todos.value, roomId)
  acceptanceTodo.value = todo
  if (!todo) {
    acceptanceMissing.value = true
    return
  }
  const acceptanceId = acceptanceIdOf(todo)
  if (!acceptanceId) {
    acceptanceMissing.value = true
    return
  }

  acceptanceLoading.value = true
  try {
    const record = await loadAcceptance(acceptanceId)
    if (token !== acceptanceToken) return
    acceptance.value = record
  } catch (error) {
    if (token !== acceptanceToken) return
    const apiError = toApiError(error)
    if (isAcceptanceMissing(apiError)) acceptanceMissing.value = true
    else acceptanceError.value = apiError
  } finally {
    if (token === acceptanceToken) acceptanceLoading.value = false
  }
}

function openReject(): void {
  decideError.value = null
  rejectReason.value = ''
  rejectOpen.value = true
}

function closeReject(): void {
  if (deciding.value !== null) return
  rejectOpen.value = false
  rejectReason.value = ''
}

function onRejectInput(event: Event): void {
  const target = event.target as HTMLTextAreaElement | null
  rejectReason.value = target?.value ?? ''
}

function confirmReject(): void {
  if (rejectConfirmDisabled.value) return
  void decideAcceptanceAction('rejected')
}

/**
 * boss裁决：POST /api/acceptances/:id/decide。
 * 成功后用返回的 acceptance 直接渲染结果，并刷新房间状态 / 消息（hub 会写一条boss反馈再关房）。
 */
async function decideAcceptanceAction(decision: AcceptanceDecision): Promise<void> {
  if (deciding.value !== null) return
  const roomId = selectedRoomId.value
  const record = acceptance.value
  const acceptanceId = record?.id ?? (acceptanceTodo.value ? acceptanceIdOf(acceptanceTodo.value) : null)
  if (!roomId || !acceptanceId || !isAcceptanceRoom.value) return

  deciding.value = decision
  decideError.value = null
  decisionNote.value = ''
  try {
    const updated = await decideAcceptance(
      acceptanceId,
      decision,
      decision === 'rejected' ? rejectReason.value : undefined,
    )
    if (roomId !== selectedRoomId.value) return
    acceptance.value = updated
    if (acceptanceTodo.value) {
      acceptanceTodo.value = {
        ...acceptanceTodo.value,
        status: 'done',
        resolvedAt: updated.resolvedAt ?? acceptanceTodo.value.resolvedAt,
      }
    }
    rejectOpen.value = false
    rejectReason.value = ''
    decisionNote.value =
      decision === 'accepted'
        ? '已通过：验收结论已写回 hub，leader 已收到反馈。'
        : '已打回：打回原因已发给 leader。'
    await refreshRoomsQuietly()
    await pullNewMessages()
    scrollToBottom()
  } catch (error) {
    decideError.value = toApiError(error, '裁决失败，请稍后重试。')
  } finally {
    deciding.value = null
  }
}

async function openRoom(roomId: string): Promise<void> {
  const token = ++roomToken
  selectedRoomId.value = roomId
  missingRoom.value = false
  loadingRoom.value = true
  roomError.value = null
  sendError.value = null
  messages.value = []
  const opened = rooms.value.find((room) => room.id === roomId)
  setChatTitle(opened?.title ?? null)
  if (opened?.kind === 'acceptance') void loadRoomAcceptance(roomId)
  else resetAcceptance()

  try {
    const members = await ensureMembers(roomId, true)
    if (token !== roomToken) return
    const raw = await loadRoomMessages(roomId, 0)
    if (token !== roomToken) return
    const room = rooms.value.find((entry) => entry.id === roomId)
    const leader = members.find((member) => member.role === 'leader')?.displayName ?? room?.title ?? ''
    messages.value = decorateMessages(raw, members, leader)
    setChatTitle(room ? (room.kind === 'direct' ? roomTitleWithLeader(room.title, leader) : room.title) : roomId)
    scrollToBottom()
  } catch (error) {
    if (token !== roomToken) return
    roomError.value = toApiError(error)
    messages.value = []
  } finally {
    if (token === roomToken) loadingRoom.value = false
  }
}

async function applyTarget(target: RoomIntent | null): Promise<void> {
  if (!target) {
    missingRoom.value = false
    const first = directRooms.value[0]
    if (!first) {
      clearSelection()
      return
    }
    if (first.id !== selectedRoomId.value) await openRoom(first.id)
    return
  }
  const room = rooms.value.find((entry) => entry.id === target.id)
  if (!room) {
    showMissing(target)
    return
  }
  missingRoom.value = false
  if (room.id !== selectedRoomId.value) await openRoom(room.id)
}

async function bootstrap(): Promise<void> {
  loadingRooms.value = true
  listError.value = null
  try {
    const [roomList, agentList, todoResult] = await Promise.all([
      loadRooms(),
      loadAgents().catch(() => [] as AgentSummary[]),
      loadTodos().catch(() => null),
    ])
    rooms.value = roomList
    agents.value = agentList
    // 待办摘要用真实接口；接口 501 / 不可达时 loadTodos 会回退 mock，这里不把 mock 带进浮窗。
    if (todoResult && todoResult.source === 'api') {
      todos.value = [...todoResult.data.pending, ...todoResult.data.completed]
    }

    const direct = roomList.filter((room) => room.kind === 'direct')
    const entries = await Promise.all(
      direct.map(async (room): Promise<readonly [string, RoomMember[]]> => {
        try {
          return [room.id, await loadRoomMembers(room.id)] as const
        } catch {
          return [room.id, [] as RoomMember[]] as const
        }
      }),
    )
    const next: Record<string, RoomMember[]> = { ...membersByRoom.value }
    for (const [roomId, members] of entries) next[roomId] = members
    membersByRoom.value = next

    ready = true
    await applyTarget(roomTarget.value)
  } catch (error) {
    listError.value = toApiError(error)
  } finally {
    loadingRooms.value = false
  }
}

async function refresh(): Promise<void> {
  if (refreshing.value) return
  refreshing.value = true
  const current = selectedRoomId.value
  try {
    await bootstrap()
    if (current && selectedRoomId.value === current && !roomError.value) {
      await openRoom(current)
    }
  } finally {
    refreshing.value = false
  }
}

// ---------------------------------------------------------------------------
// 实时：SSE 优先，失败静默轮询
// ---------------------------------------------------------------------------

async function pullNewMessages(): Promise<void> {
  const roomId = selectedRoomId.value
  if (!roomId || pulling || loadingRoom.value) return
  pulling = true
  try {
    const raw = await loadRoomMessages(roomId, lastSeq.value)
    if (roomId !== selectedRoomId.value || raw.length === 0) return
    const decorated = decorateMessages(raw, membersByRoom.value[roomId] ?? [], leaderName.value)
    messages.value = mergeChatMessages(messages.value, decorated)
    scrollToBottom()
  } catch {
    // 增量拉取失败不打断当前会话；下一次 SSE / 轮询会再试。
  } finally {
    pulling = false
  }
}

async function refreshRoomsQuietly(): Promise<void> {
  try {
    const roomList = await loadRooms()
    rooms.value = roomList
    if (selectedRoomId.value && !roomList.some((room) => room.id === selectedRoomId.value)) {
      const intent = roomTarget.value ?? { id: selectedRoomId.value }
      showMissing(intent)
    }
  } catch {
    // 房间元信息刷新失败不影响消息流。
  }
}

function startRealtime(): void {
  stopRealtime = startRoomEvents({
    onMessage: (message: RawRoomMessage) => {
      if (message.roomId !== selectedRoomId.value) return
      void pullNewMessages()
    },
    onRoomsChanged: () => {
      void refreshRoomsQuietly()
    },
    onPoll: () => {
      void pullNewMessages()
    },
    onTransport: (next) => {
      transport.value = next
    },
  })
}

// ---------------------------------------------------------------------------
// 交互
// ---------------------------------------------------------------------------

function selectRoom(room: RoomInfo): void {
  if (room.id === selectedRoomId.value) return
  selectedRoomId.value = room.id
  missingRoom.value = false
  goToRoom({ id: room.id, label: room.title })
  void openRoom(room.id)
}

function goBackToDirect(): void {
  clearRoomTarget()
  const first = directRooms.value[0]
  if (first) {
    void openRoom(first.id)
    return
  }
  showMissingState()
  missingRoom.value = false
}

function onDraftInput(event: Event): void {
  const target = event.target as HTMLTextAreaElement | null
  draft.value = target?.value ?? ''
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Enter' || event.shiftKey || event.isComposing) return
  event.preventDefault()
  void send()
}

async function send(): Promise<void> {
  const room = selectedRoom.value
  if (!room || composerDisabled.value) return
  const text = draft.value.trim()
  if (!text) return

  sending.value = true
  sendError.value = null
  try {
    const raw = await sendRoomMessage(room.id, text)
    if (room.id === selectedRoomId.value) {
      const decorated = decorateMessages([raw], selectedMembers.value, leaderName.value)
      messages.value = mergeChatMessages(messages.value, decorated)
      scrollToBottom()
    }
    draft.value = ''
  } catch (error) {
    sendError.value = toApiError(error)
  } finally {
    sending.value = false
  }
}

function scrollToBottom(): void {
  requestAnimationFrame(() => {
    const stream = document.querySelector<HTMLElement>('[data-message-stream]')
    if (stream) stream.scrollTop = stream.scrollHeight
  })
}

function avatarLabel(message: ChatMessage): string {
  return message.authorRole === 'boss' ? '你' : avatarText(message.authorName)
}

function onWindowKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && rejectOpen.value) closeReject()
}

watch(roomTarget, (target) => {
  if (!ready) return
  void applyTarget(target)
})

onMounted(() => {
  window.addEventListener('keydown', onWindowKeydown)
  void (async () => {
    await bootstrap()
    startRealtime()
  })()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown)
  stopRealtime?.()
  stopRealtime = null
})
</script>

<template>
  <section class="page chat-page">
    <header class="chat-head">
      <div>
        <div class="chat-title-row">
          <button v-if="showBack" class="back-link" type="button" @click="goBackToDirect">← 直聊</button>
          <h1 data-chat-title>{{ headTitle }}</h1>
          <span v-if="selectedRoom" class="room-kind" :class="selectedRoom.kind">{{ kindLabel }}</span>
          <span v-if="isDirectRoom" class="presence" :class="leaderTone">
            <span class="presence-dot" :class="leaderTone" aria-hidden="true"></span>
            {{ leaderStatus }}
          </span>
          <span v-if="selectedRoom && selectedRoom.status === 'closing'" class="room-closed">收尾中</span>
          <span v-else-if="selectedRoom && selectedRoom.status === 'closed'" class="room-closed">已结束</span>
        </div>
        <p class="sub">{{ headSub }}</p>
      </div>
      <div class="head-actions">
        <span
          class="source-pill"
          :class="!loadingRooms && !listError ? 'api' : ''"
          data-source-pill
          :data-transport="transport"
        >
          {{ sourceLabel }}
        </span>
        <button
          class="icon-button"
          :class="{ spinning: refreshing }"
          type="button"
          title="刷新房间与消息"
          aria-label="刷新房间与消息"
          :disabled="refreshing"
          @click="refresh"
        >
          ↻
        </button>
      </div>
    </header>

    <div v-if="listError" class="error-panel" role="alert" data-chat-error>
      <div>
        <strong>直聊加载失败</strong>
        <p>{{ listError.message }}</p>
        <p v-if="listError.hint" class="error-hint">{{ listError.hint }}</p>
      </div>
      <button class="link-button" type="button" @click="refresh">重试</button>
    </div>

    <div class="chat-body">
      <aside class="room-list" aria-label="leader 直聊">
        <div class="room-list-head">
          <h2>直聊</h2>
          <span class="count">{{ loadingRooms ? '…' : directRooms.length }}</span>
        </div>
        <p v-if="loadingRooms" class="room-list-note">加载中…</p>
        <p v-else-if="directRooms.length === 0" class="room-list-note" data-room-list-empty>暂无直聊</p>
        <ul v-else class="room-items">
          <li v-for="room in directRooms" :key="room.id">
            <button
              class="room-item"
              :class="{ active: room.id === selectedRoomId }"
              type="button"
              :data-room-id="room.id"
              @click="selectRoom(room)"
            >
              <span class="room-avatar" aria-hidden="true">{{ roomInitial(room) }}</span>
              <span class="room-copy">
                <span class="room-name">{{ roomLabel(room) }}</span>
                <span class="room-meta">
                  <span class="mini-dot" :class="roomTone(room)" aria-hidden="true"></span>
                  {{ roomStatusText(room) }}
                </span>
              </span>
            </button>
          </li>
        </ul>
        <p class="room-list-foot">GET /api/rooms · kind=direct</p>
      </aside>

      <div class="chat-main">
        <div v-if="roomError" class="error-panel room-error" role="alert" data-room-error>
          <div>
            <strong>消息加载失败</strong>
            <p>{{ roomError.message }}</p>
            <p v-if="roomError.hint" class="error-hint">{{ roomError.hint }}</p>
          </div>
          <button class="link-button" type="button" @click="selectedRoomId && openRoom(selectedRoomId)">
            重试
          </button>
        </div>

        <section
          v-if="isAcceptanceRoom"
          class="acceptance-card"
          :class="acceptanceTone"
          data-acceptance-card
          :data-acceptance-tone="acceptanceTone"
        >
          <div v-if="acceptanceLoading" class="acceptance-loading" data-acceptance-loading>
            正在读取验收记录…
          </div>

          <div v-else-if="acceptanceError" class="acceptance-load-error" role="alert" data-acceptance-load-error>
            <div>
              <div class="acceptance-error-head">
                <strong>验收信息加载失败</strong>
                <span v-if="acceptanceError.status" class="error-code">HTTP {{ acceptanceError.status }}</span>
                <span v-else-if="acceptanceError.code" class="error-code">{{ acceptanceError.code }}</span>
              </div>
              <p>{{ acceptanceError.message }}</p>
              <p v-if="acceptanceError.hint" class="error-hint">{{ acceptanceError.hint }}</p>
            </div>
            <button class="link-button" type="button" @click="refresh">重试</button>
          </div>

          <div v-else-if="acceptance" class="acceptance-body">
            <header class="acceptance-head">
              <span class="kind acceptance">验收</span>
              <h2 class="acceptance-summary" data-acceptance-summary>{{ acceptanceTitle }}</h2>
              <span class="acceptance-status" :class="acceptanceTone" data-acceptance-status>
                {{ acceptanceStatusLabel }}
              </span>
            </header>

            <dl class="acceptance-meta">
              <div>
                <dt>分支</dt>
                <dd class="mono" data-acceptance-branch>{{ acceptance.branch || '—' }}</dd>
              </div>
              <div v-if="acceptance.evidence">
                <dt>证据</dt>
                <dd data-acceptance-evidence>{{ acceptance.evidence }}</dd>
              </div>
              <div>
                <dt>提交时间</dt>
                <dd data-acceptance-created>{{ acceptanceCreatedAt ? formatTodoTime(acceptanceCreatedAt) : '—' }}</dd>
              </div>
            </dl>

            <p v-if="!acceptancePending" class="acceptance-result" data-acceptance-result>
              {{ acceptanceResultText }}
            </p>

            <div v-else class="acceptance-actions">
              <button
                class="acceptance-approve"
                type="button"
                :disabled="deciding !== null"
                data-acceptance-approve
                @click="decideAcceptanceAction('accepted')"
              >
                {{ deciding === 'accepted' ? '提交中…' : '通过' }}
              </button>
              <button
                class="acceptance-reject"
                type="button"
                :disabled="deciding !== null"
                data-acceptance-reject
                @click="openReject"
              >
                打回
              </button>
              <span v-if="deciding" class="acceptance-progress" role="status">正在提交裁决…</span>
            </div>

            <p v-if="decisionNote" class="acceptance-note" data-acceptance-note>{{ decisionNote }}</p>

            <div v-if="decideError" class="acceptance-decide-error" role="alert" data-acceptance-error>
              <div class="acceptance-error-head">
                <strong>裁决失败</strong>
                <span v-if="decideError.status" class="error-code">HTTP {{ decideError.status }}</span>
                <span v-else-if="decideError.code" class="error-code">{{ decideError.code }}</span>
              </div>
              <p>{{ decideError.message }}</p>
              <p v-if="decideError.hint" class="error-hint">{{ decideError.hint }}</p>
            </div>
          </div>

          <div v-else class="acceptance-empty" data-acceptance-empty>
            <p v-if="acceptanceMissing && acceptanceTodo">
              找到了验收待办（{{ acceptanceTodo.status === 'done' ? '已完成' : '待处理' }}），但验收详情暂时读不到
            </p>
            <p v-else>这个验收房间还没有可展示的验收记录</p>
            <p class="acceptance-empty-sub">
              待办里没有 context.roomId 指向本房间的验收项，或验收记录已被删除；验收提交后会自动出现。
            </p>
            <button class="link-button acceptance-empty-retry" type="button" @click="refresh">重新读取</button>
          </div>
        </section>

        <div class="stream" data-message-stream aria-live="polite">
          <p v-if="loadingRooms || loadingRoom" class="stream-placeholder">正在加载消息…</p>
          <p v-else-if="listError" class="stream-placeholder">直聊暂时不可用，修复后重试。</p>

          <div v-else-if="missingRoom" class="empty-state chat-empty" data-room-missing>
            <span class="empty-mark" aria-hidden="true">◌</span>
            <p>房间 {{ missingIntent?.id }} 还没有创建</p>
            <p v-if="missingIntent?.label" class="empty-sub">{{ missingIntent.label }}</p>
            <p class="empty-sub">这条待办指向的房间还没在 hub 里落地。</p>
            <button type="button" @click="goBackToDirect">返回直聊</button>
          </div>

          <div v-else-if="!selectedRoom" class="empty-state chat-empty" data-chat-empty>
            <span class="empty-mark" aria-hidden="true">◌</span>
            <p>还没有 leader 直聊</p>
            <p class="empty-sub">新增 leader 后 hub 会自动开一个直聊房间。</p>
          </div>

          <ol v-else-if="messages.length > 0" class="message-list" data-message-list>
            <li
              v-for="message in messages"
              :key="message.id"
              class="message"
              :class="message.authorRole"
              :data-message-id="message.id"
              :data-seq="message.seq"
              :data-author-role="message.authorRole"
            >
              <div v-if="message.authorRole === 'system'" class="system-line">
                {{ message.text }}
              </div>
              <div v-else class="message-row">
                <span class="avatar" :class="message.authorRole" aria-hidden="true">
                  {{ avatarLabel(message) }}
                </span>
                <div class="message-body">
                  <div class="message-meta">
                    <span class="message-author">{{ message.authorName }}</span>
                    <time :datetime="message.ts">{{ formatClock(message.ts) }}</time>
                  </div>
                  <div class="bubble">{{ message.text }}</div>
                </div>
              </div>
            </li>
          </ol>

          <div v-else class="empty-state chat-empty">
            <span class="empty-mark" aria-hidden="true">◌</span>
            <p>还没有消息，先打个招呼</p>
          </div>
        </div>

        <div v-if="selectedRoom && selectedRoom.status !== 'closed'" class="composer" :class="{ disabled: composerDisabled }">
          <div class="composer-box">
            <textarea
              :value="draft"
              rows="2"
              :placeholder="composerPlaceholder"
              :disabled="composerDisabled"
              data-composer
              @input="onDraftInput"
              @keydown="onKeydown"
            ></textarea>
            <div class="composer-actions">
              <span class="composer-hint">Enter 发送 · Shift + Enter 换行</span>
              <button
                class="send-button"
                type="button"
                :disabled="!canSend"
                data-send
                @click="send"
              >
                {{ sending ? '发送中' : '发送' }}
              </button>
            </div>
          </div>

          <div v-if="sendError" class="send-error" role="alert" data-send-error>
            <div>
              <div class="send-error-head">
                <strong>发送失败</strong>
                <span v-if="sendError.code" class="error-code">{{ sendError.code }}</span>
              </div>
              <p>{{ sendError.message }}</p>
              <p v-if="sendError.hint" class="error-hint">{{ sendError.hint }}</p>
            </div>
            <button class="link-button" type="button" @click="sendError = null">关闭</button>
          </div>

          <p class="composer-note">
            发送会写入 hub（POST /api/rooms/{{ selectedRoom.id }}/messages），成功后追加到消息流。
          </p>
        </div>

        <div v-else-if="selectedRoom" class="composer-readonly" data-composer-readonly>
          房间已结束，只读。
        </div>
      </div>

      <aside v-if="selectedRoom" class="chat-aside" aria-label="leader 状态">
        <div class="aside-head">
          <h2>{{ isDirectRoom ? leaderName || 'leader' : kindLabel }}</h2>
          <span class="aside-status" :class="leaderTone">
            <span class="presence-dot" :class="leaderTone" aria-hidden="true"></span>
            {{ isDirectRoom ? leaderStatus : statusLabel }}
          </span>
        </div>
        <dl class="aside-list">
          <div>
            <dt>当前房间</dt>
            <dd>{{ roomTitle }}</dd>
          </div>
          <div>
            <dt>成员</dt>
            <dd>{{ memberNames || '—' }}</dd>
          </div>
          <div>
            <dt>消息</dt>
            <dd>{{ messages.length }} 条 · 最新 #{{ lastSeq }}</dd>
          </div>
          <div>
            <dt>它给你的待办</dt>
            <dd>{{ leaderTodo ? leaderTodo.title : isDirectRoom ? '暂无待办' : '—' }}</dd>
          </div>
        </dl>
        <p class="aside-note">
          leader 状态来自 GET /api/agents；待办摘要取 GET /api/todos 里该 leader 的 pending 项。
        </p>
      </aside>
    </div>

    <div v-if="rejectOpen" class="modal-overlay" data-acceptance-reject-modal @click.self="closeReject">
      <div
        class="modal-card"
        role="dialog"
        aria-modal="true"
        aria-labelledby="acceptance-reject-title"
      >
        <header class="modal-head">
          <span class="kind acceptance">验收</span>
          <h2 id="acceptance-reject-title">打回验收</h2>
          <button class="modal-close" type="button" aria-label="关闭打回输入" @click="closeReject">×</button>
        </header>
        <p class="modal-summary">{{ acceptanceTitle }}</p>
        <label class="reject-label" for="acceptance-reject-reason">
          打回原因（必填，会直接发给 leader）
        </label>
        <textarea
          id="acceptance-reject-reason"
          class="reject-input"
          rows="4"
          :value="rejectReason"
          data-acceptance-reason
          placeholder="写明需要修改的点，例如：缺少回归测试，补完后重新提交。"
          @input="onRejectInput"
        ></textarea>
        <p class="modal-note">
          打回结论不可逆：验收房间会关闭，leader 收到原因后重新提交会开新的验收房间。
        </p>
        <div v-if="decideError" class="acceptance-decide-error" role="alert" data-acceptance-reject-error>
          <div class="acceptance-error-head">
            <strong>打回失败</strong>
            <span v-if="decideError.status" class="error-code">HTTP {{ decideError.status }}</span>
            <span v-else-if="decideError.code" class="error-code">{{ decideError.code }}</span>
          </div>
          <p>{{ decideError.message }}</p>
          <p v-if="decideError.hint" class="error-hint">{{ decideError.hint }}</p>
        </div>
        <footer class="modal-foot">
          <button class="ghost-button" type="button" :disabled="deciding !== null" @click="closeReject">
            取消
          </button>
          <button
            class="reject-confirm"
            type="button"
            :disabled="rejectConfirmDisabled"
            data-acceptance-reject-confirm
            @click="confirmReject"
          >
            {{ deciding === 'rejected' ? '提交中…' : '确认打回' }}
          </button>
        </footer>
      </div>
    </div>
  </section>
</template>

<style scoped>
.chat-page {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  max-width: 1280px;
}

.chat-head {
  display: flex;
  flex-shrink: 0;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 14px;
}

.chat-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.chat-head h1 {
  font-size: 22px;
  font-weight: 680;
  letter-spacing: -0.02em;
  line-height: 1.2;
}

.chat-head .sub {
  margin-top: 5px;
  color: var(--muted);
  font-size: 11.5px;
  line-height: 1.5;
}

.back-link {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--brand);
  font-size: 11.5px;
  font-weight: 600;
}

.back-link:hover {
  text-decoration: underline;
}

.room-kind {
  display: inline-flex;
  align-items: center;
  height: 21px;
  padding: 0 8px;
  border-radius: 999px;
  background: var(--panel-soft);
  color: var(--muted);
  font-size: 10.5px;
  font-weight: 600;
}

.room-kind.meeting {
  background: var(--violet-soft);
  color: var(--violet);
}

.room-kind.acceptance {
  background: var(--green-soft);
  color: var(--green);
}

.room-kind.multi_leader {
  background: var(--amber-soft);
  color: var(--amber);
}

.room-kind.work {
  background: var(--slate-soft);
  color: var(--slate);
}

.presence {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 21px;
  padding: 0 8px;
  border: 1px solid #d6eadf;
  border-radius: 999px;
  background: #f2fbf6;
  color: #0d6b45;
  font-size: 10.5px;
  font-weight: 550;
}

.presence.busy {
  border-color: #f0dfbc;
  background: #fffaf0;
  color: var(--amber);
}

.presence.offline {
  border-color: var(--line);
  background: var(--panel-soft);
  color: var(--muted);
}

.presence-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #22a06b;
}

.presence-dot.busy {
  background: #d69e2e;
}

.presence-dot.offline {
  background: #c1c7d2;
}

.room-closed {
  height: 21px;
  padding: 0 8px;
  border-radius: 999px;
  background: #f0f1f4;
  color: var(--muted);
  font-size: 10.5px;
  line-height: 21px;
}

.chat-body {
  display: grid;
  flex: 1;
  grid-template-columns: 212px minmax(0, 1fr) 248px;
  gap: 14px;
  min-height: 0;
}

.error-hint {
  margin-top: 3px;
  color: #8a5a00;
  font-size: 10.5px;
}

.error-code {
  flex-shrink: 0;
  padding: 1px 5px;
  border-radius: 4px;
  background: #f4d9d5;
  color: var(--danger);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 9.5px;
  font-weight: 650;
}

/* ---- 左侧房间列表 ---- */

.room-list {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--line);
  border-radius: var(--radius);
  background: var(--panel);
  box-shadow: var(--shadow);
}

.room-list-head {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 13px 14px;
  border-bottom: 1px solid var(--line);
}

.room-list-head h2 {
  font-size: 12.5px;
  font-weight: 650;
}

.room-list-note {
  padding: 18px 14px;
  color: var(--muted);
  font-size: 11px;
  line-height: 1.5;
}

.room-items {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 7px;
  scrollbar-color: #d9dee8 transparent;
  scrollbar-width: thin;
}

.room-item {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  padding: 9px 9px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  text-align: left;
  transition: background 0.14s ease;
}

.room-item:hover {
  background: var(--panel-soft);
}

.room-item.active {
  background: var(--brand-soft);
}

.room-avatar {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 27px;
  height: 27px;
  border-radius: 8px;
  background: #eef1f6;
  color: var(--slate);
  font-size: 11px;
  font-weight: 650;
}

.room-item.active .room-avatar {
  background: #dfe7fb;
  color: var(--brand-strong);
}

.room-copy {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.room-name {
  overflow: hidden;
  color: var(--ink);
  font-size: 12px;
  font-weight: 620;
  line-height: 1.35;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.room-meta {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--muted);
  font-size: 10px;
}

.mini-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: #c1c7d2;
}

.mini-dot.idle {
  background: #22a06b;
}

.mini-dot.busy {
  background: #d69e2e;
}

.room-list-foot {
  padding: 8px 14px;
  border-top: 1px solid var(--line);
  color: #a3aab7;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 9px;
  white-space: nowrap;
}

/* ---- 中间消息流 ---- */

.chat-main {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
  border: 1px solid var(--line);
  border-radius: var(--radius);
  background: var(--panel);
  box-shadow: var(--shadow);
}

.room-error {
  margin: 10px 14px 0;
}

/* ---- 验收卡片 ---- */

.acceptance-card {
  flex-shrink: 0;
  margin: 10px 14px 0;
  padding: 12px 14px;
  border: 1px solid #dfe7f2;
  border-left: 3px solid #c8d0dd;
  border-radius: 11px;
  background: var(--panel-soft);
}

.acceptance-card.pending {
  border-color: #f0dfbc;
  border-left-color: #d69e2e;
  background: #fffdf7;
}

.acceptance-card.accepted {
  border-color: #cfe9da;
  border-left-color: #22a06b;
  background: #f8fdfb;
}

.acceptance-card.rejected {
  border-color: #f3c9c4;
  border-left-color: #d92d20;
  background: #fff9f8;
}

.acceptance-loading {
  color: var(--muted);
  font-size: 11.5px;
}

.acceptance-head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.acceptance-summary {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  font-size: 13px;
  font-weight: 650;
  line-height: 1.4;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.acceptance-status {
  flex-shrink: 0;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--panel-soft);
  color: var(--muted);
  font-size: 10.5px;
  font-weight: 650;
}

.acceptance-status.pending {
  background: var(--amber-soft);
  color: var(--amber);
}

.acceptance-status.accepted {
  background: var(--green-soft);
  color: var(--green);
}

.acceptance-status.rejected {
  background: var(--danger-soft);
  color: var(--danger);
}

.acceptance-meta {
  display: grid;
  gap: 3px;
  margin-top: 8px;
}

.acceptance-meta div {
  display: grid;
  grid-template-columns: 58px minmax(0, 1fr);
  gap: 8px;
}

.acceptance-meta dt {
  color: var(--muted);
  font-size: 10px;
  line-height: 1.6;
}

.acceptance-meta dd {
  color: var(--ink-soft);
  font-size: 11.5px;
  line-height: 1.55;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.acceptance-meta .mono,
.acceptance-meta dd.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
}

.acceptance-result {
  margin-top: 9px;
  padding-top: 8px;
  border-top: 1px dashed var(--line);
  color: var(--ink-soft);
  font-size: 11px;
  line-height: 1.55;
}

.acceptance-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
}

.acceptance-approve,
.acceptance-reject,
.reject-confirm {
  height: 29px;
  padding: 0 16px;
  border-radius: 8px;
  font-size: 11.5px;
  font-weight: 600;
  transition: background 0.15s ease, opacity 0.15s ease;
}

.acceptance-approve {
  border: 0;
  background: #17875f;
  color: #fff;
}

.acceptance-approve:hover:not(:disabled) {
  background: #0f6f4c;
}

.acceptance-reject {
  border: 1px solid #efbdb7;
  background: #fff;
  color: var(--danger);
}

.acceptance-reject:hover:not(:disabled) {
  background: var(--danger-soft);
}

.acceptance-approve:disabled,
.acceptance-reject:disabled,
.reject-confirm:disabled {
  opacity: 0.45;
}

.reject-confirm {
  border: 0;
  background: var(--danger);
  color: #fff;
}

.reject-confirm:hover:not(:disabled) {
  background: #941e14;
}

.acceptance-progress {
  color: var(--muted);
  font-size: 10.5px;
}

.acceptance-note {
  margin-top: 8px;
  padding: 6px 9px;
  border-radius: 7px;
  background: var(--green-soft);
  color: var(--green);
  font-size: 10.5px;
  line-height: 1.5;
}

.acceptance-decide-error,
.acceptance-load-error {
  margin-top: 9px;
  padding: 8px 10px;
  border: 1px solid #f3c9c4;
  border-radius: 8px;
  background: var(--danger-soft);
}

.acceptance-decide-error p,
.acceptance-load-error p {
  color: #7a2e26;
  font-size: 10.5px;
  line-height: 1.5;
}

.acceptance-decide-error .error-hint,
.acceptance-load-error .error-hint {
  color: #8a5a00;
}

.acceptance-error-head {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 3px;
}

.acceptance-error-head strong {
  color: var(--danger);
  font-size: 11.5px;
}

.acceptance-load-error {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

.acceptance-empty {
  color: var(--ink-soft);
  font-size: 11.5px;
  line-height: 1.55;
}

.acceptance-empty-sub {
  margin-top: 3px;
  color: var(--muted);
  font-size: 10.5px;
}

.acceptance-empty-retry {
  margin-top: 6px;
}

/* ---- 打回输入弹窗 ---- */

.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  background: rgb(16 24 40 / 32%);
  backdrop-filter: blur(2px);
}

.modal-card {
  width: min(440px, 100%);
  padding: 16px 18px 14px;
  border: 1px solid var(--line);
  border-radius: 16px;
  background: var(--panel);
  box-shadow: 0 24px 60px rgb(16 24 40 / 18%);
}

.modal-head {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}

.modal-head h2 {
  flex: 1;
  min-width: 0;
  font-size: 14px;
  font-weight: 650;
  line-height: 1.45;
}

.modal-close {
  flex-shrink: 0;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--muted);
  font-size: 16px;
  line-height: 1;
}

.modal-close:hover {
  background: var(--panel-soft);
  color: var(--ink-soft);
}

.modal-summary {
  margin-top: 9px;
  color: var(--ink-soft);
  font-size: 11.5px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.reject-label {
  display: block;
  margin-top: 11px;
  color: var(--muted);
  font-size: 10.5px;
}

.reject-input {
  display: block;
  width: 100%;
  margin-top: 5px;
  padding: 8px 10px;
  border: 1px solid var(--line);
  border-radius: 9px;
  background: var(--panel-soft);
  color: var(--ink);
  font-size: 12px;
  line-height: 1.55;
  resize: vertical;
}

.reject-input:focus {
  border-color: #b9c8ef;
  outline: 0;
  box-shadow: 0 0 0 3px rgb(47 91 219 / 8%);
}

.modal-note {
  margin-top: 9px;
  padding: 7px 9px;
  border-radius: 8px;
  background: var(--panel-soft);
  color: var(--muted);
  font-size: 10.5px;
  line-height: 1.5;
}

.modal-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 12px;
}

.ghost-button {
  height: 29px;
  padding: 0 14px;
  border: 1px solid var(--line-strong);
  border-radius: 8px;
  background: var(--panel);
  color: var(--ink-soft);
  font-size: 11.5px;
  font-weight: 550;
}

.ghost-button:hover:not(:disabled) {
  background: var(--panel-soft);
}


.stream {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 9px 22px 22px;
  scrollbar-color: #d9dee8 transparent;
  scrollbar-width: thin;
}

.stream-placeholder {
  padding: 36px 0;
  color: var(--muted);
  font-size: 11.5px;
  text-align: center;
}

.message-list {
  padding-top: 6px;
}

.message {
  margin-top: 16px;
}

.message:first-child {
  margin-top: 9px;
}

.system-line {
  display: flex;
  align-items: center;
  gap: 10px;
  color: var(--muted);
  font-size: 10.5px;
  text-align: center;
}

.system-line::before,
.system-line::after {
  flex: 1;
  height: 1px;
  background: var(--line);
  content: "";
}

.message-row {
  display: flex;
  align-items: flex-start;
  gap: 9px;
}

.avatar {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: #eef1f6;
  color: var(--slate);
  font-size: 11px;
  font-weight: 650;
}

.avatar.boss {
  background: #e5ecff;
  color: var(--brand);
}

.message-body {
  max-width: min(76%, 620px);
}

.message-meta {
  display: flex;
  align-items: center;
  gap: 7px;
  margin-bottom: 4px;
}

.message-author {
  color: var(--ink-soft);
  font-size: 11px;
  font-weight: 650;
}

.message-meta time {
  color: var(--muted);
  font-size: 10px;
  font-variant-numeric: tabular-nums;
}

.bubble {
  padding: 9px 12px;
  border-radius: 3px 11px 11px 11px;
  background: #f5f6fa;
  color: var(--ink-soft);
  font-size: 12.5px;
  line-height: 1.62;
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.message.boss .message-row {
  flex-direction: row-reverse;
}

.message.boss .message-meta {
  justify-content: flex-end;
}

.message.boss .bubble {
  border-radius: 11px 3px 11px 11px;
  background: var(--brand);
  color: #fff;
}

.chat-empty {
  padding: 90px 24px 70px;
}

.chat-empty .empty-sub {
  color: var(--muted);
  font-size: 10.5px;
}

.chat-empty button {
  margin-top: 4px;
}

/* ---- 输入区 ---- */

.composer {
  flex-shrink: 0;
  padding: 11px 16px 12px;
  border-top: 1px solid var(--line);
  background: #fdfefe;
}

.composer-box {
  padding: 5px 7px 4px;
  border: 1px solid var(--line);
  border-radius: 11px;
  background: var(--panel-soft);
  transition: border-color 0.15s ease, box-shadow 0.15s ease;
}

.composer-box:focus-within {
  border-color: #b9c8ef;
  box-shadow: 0 0 0 3px rgb(47 91 219 / 7%);
}

.composer textarea {
  display: block;
  width: 100%;
  min-height: 40px;
  max-height: 120px;
  padding: 5px 4px;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--ink);
  font-size: 12.5px;
  line-height: 1.55;
  resize: none;
}

.composer textarea::placeholder {
  color: #a5acb9;
}

.composer-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 2px;
}

.composer-hint {
  color: #9aa2b0;
  font-size: 9.5px;
}

.send-button {
  height: 27px;
  padding: 0 14px;
  border: 0;
  border-radius: 7px;
  background: var(--brand);
  color: #fff;
  font-size: 11px;
  font-weight: 600;
  transition: background 0.15s ease, opacity 0.15s ease;
}

.send-button:hover:not(:disabled) {
  background: var(--brand-strong);
}

.send-button:disabled {
  opacity: 0.42;
}

.send-error {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  margin-top: 8px;
  padding: 9px 11px;
  border: 1px solid #f3c9c4;
  border-radius: 9px;
  background: var(--danger-soft);
}

.send-error-head {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 3px;
}

.send-error strong {
  color: var(--danger);
  font-size: 11.5px;
}

.send-error p {
  color: #7a2e26;
  font-size: 10.5px;
  line-height: 1.5;
}

.send-error .error-hint {
  color: #8a5a00;
}

.composer-note {
  margin-top: 6px;
  color: #a3aab7;
  font-size: 9.5px;
}

.composer-readonly {
  flex-shrink: 0;
  padding: 14px 16px;
  border-top: 1px solid var(--line);
  background: var(--panel-soft);
  color: var(--muted);
  font-size: 11px;
  text-align: center;
}

/* ---- 右侧浮窗 ---- */

.chat-aside {
  align-self: start;
  padding: 15px 16px;
  border: 1px solid var(--line);
  border-radius: var(--radius);
  background: var(--panel);
  box-shadow: var(--shadow);
}

.aside-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.aside-head h2 {
  font-size: 13px;
  font-weight: 650;
}

.aside-status {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--green);
  font-size: 10px;
}

.aside-status.busy {
  color: var(--amber);
}

.aside-status.offline {
  color: var(--muted);
}

.aside-list {
  margin-top: 4px;
}

.aside-list div {
  padding: 11px 0;
  border-top: 1px solid var(--line);
}

.aside-list div:first-child {
  margin-top: 7px;
}

.aside-list dt {
  margin-bottom: 3px;
  color: var(--muted);
  font-size: 9.5px;
}

.aside-list dd {
  color: var(--ink-soft);
  font-size: 11.5px;
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.aside-note {
  margin-top: 3px;
  padding: 7px 8px;
  border-radius: 7px;
  background: var(--panel-soft);
  color: #9aa2b0;
  font-size: 9.5px;
  line-height: 1.45;
}

@media (max-width: 1180px) {
  .chat-body {
    grid-template-columns: 200px minmax(0, 1fr);
  }

  .chat-aside {
    display: none;
  }

  .message-body {
    max-width: 82%;
  }
}

@media (max-width: 760px) {
  .chat-page {
    height: auto;
    min-height: 0;
  }

  .chat-head {
    flex-direction: column;
    gap: 6px;
  }

  .chat-body {
    display: flex;
    flex-direction: column;
  }

  .room-list {
    flex-direction: row;
    align-items: center;
    overflow-x: auto;
    padding: 5px;
  }

  .room-list-head,
  .room-list-foot {
    display: none;
  }

  .room-list-note {
    padding: 6px 10px;
    white-space: nowrap;
  }

  .room-items {
    display: flex;
    flex: 1;
    gap: 4px;
    padding: 0;
    overflow: visible;
  }

  .room-items li {
    flex-shrink: 0;
  }

  .room-item {
    width: auto;
    padding: 6px 9px;
  }

  .room-meta {
    display: none;
  }

  .chat-main {
    min-height: 66vh;
  }

  .stream {
    max-height: 52vh;
    padding: 8px 14px 16px;
  }

  .message-body {
    max-width: 84%;
  }

  .composer {
    padding: 9px 12px 10px;
  }

  .chat-empty {
    padding: 64px 18px 48px;
  }
}
</style>
