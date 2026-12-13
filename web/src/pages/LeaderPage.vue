<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { Agent, ChatMessage, Room } from '../api/types'
import { errorMessage } from '../api/client'
import { findDirectRoom, leadersOf, todoLabel } from '../lib/agent'
import { useAgentsStore } from '../stores/agents'
import { useEventsStore } from '../stores/events'
import { useRoomsStore } from '../stores/rooms'
import { useTodosStore } from '../stores/todos'
import { useMetaStore } from '../stores/meta'
import { useUiStore } from '../stores/ui'
import { useViewport } from '../lib/useViewport'
import CreateLeaderDialog from '../components/leader/CreateLeaderDialog.vue'
import LeaderConfigPanel from '../components/leader/LeaderConfigPanel.vue'
import LeaderIndex from '../components/leader/LeaderIndex.vue'
import DirectRoom from '../components/room/DirectRoom.vue'
import Button from '../components/ui/Button.vue'
import EmptyState from '../components/ui/EmptyState.vue'
import ErrorBanner from '../components/ui/ErrorBanner.vue'
import PageHeader from '../components/ui/PageHeader.vue'
import SplitLayout from '../components/ui/SplitLayout.vue'

const route = useRoute()
const router = useRouter()
const agents = useAgentsStore()
const todos = useTodosStore()
const rooms = useRoomsStore()
const events = useEventsStore()
const ui = useUiStore()
const meta = useMetaStore()
const { isMobile } = useViewport()

const pageError = ref('')
const roomLoading = ref(false)
const createOpen = ref(false)
const createSubmitting = ref(false)
const createError = ref('')
const configOpen = ref(false)
const retryingUnreplied = ref(false)

const queryLeader = computed(() => {
  const value = route.query.leader
  return typeof value === 'string' ? value : ''
})

/** Leader rows only: niuma belong to a leader's team panel, not the top-level list. */
const leaderAgents = computed<Agent[]>(() => leadersOf(agents.agents))

const selectedId = computed(() => {
  if (queryLeader.value && agents.byId.has(queryLeader.value)) return queryLeader.value
  if (queryLeader.value && leaderAgents.value.some((agent) => agent.id === queryLeader.value)) return queryLeader.value
  return leaderAgents.value[0]?.id ?? ''
})

const selectedAgent = computed<Agent | undefined>(() => agents.byId.get(selectedId.value))

const agentRooms = computed<Room[]>(() => rooms.roomsOf(selectedId.value))

/** Pending meeting/acceptance todo → "需要你处理" shortcut (Stage 1 leaders.md). */
const pendingRoom = computed(() => {
  const agent = selectedAgent.value
  if (!agent) return null
  const todo = todos.pendingForAgent(agent.id)
  if (!todo || (todo.kind !== 'meeting' && todo.kind !== 'acceptance')) return null
  const roomId = todo.roomId
  if (!roomId) return null
  return { kind: todo.kind, roomId, title: todo.title || todoLabel(todo.kind) }
})

function openPendingRoom(): void {
  const pending = pendingRoom.value
  if (!pending) return
  if (pending.kind === 'meeting') void router.push({ name: 'meeting', params: { id: pending.roomId } })
  else void router.push({ name: 'acceptance', params: { id: pending.roomId } })
}

const directRoom = computed<Room | undefined>(() => {
  const agent = selectedAgent.value
  if (!agent) return undefined
  const found = findDirectRoom(agentRooms.value, agent)
  if (found) return found
  return agent.directRoomId ? rooms.roomsById[agent.directRoomId] : undefined
})

const roomId = computed(() => directRoom.value?.id ?? '')

const messages = computed<ChatMessage[]>(() => (roomId.value ? rooms.messagesOf(roomId.value) : []))
const decisions = computed(() => (roomId.value ? rooms.decisionsOf(roomId.value) : new Map()))
const messagesLoading = computed(() => (roomId.value ? Boolean(rooms.loadingMessages[roomId.value]) : false))
const messagesError = computed(() => (roomId.value ? rooms.messagesError[roomId.value] ?? '' : ''))
const roomWideError = computed(() => {
  const agent = selectedAgent.value
  if (!agent) return ''
  return (
    rooms.agentRoomsError[agent.id] ??
    (roomId.value ? rooms.roomError[roomId.value] : '') ??
    ''
  )
})

const paneState = computed<'closed' | 'narrow' | 'open' | undefined>(() => {
  // Desktop always shows the full list + room (the Stage 1 focus-collapse
  // states are mobile-only in this Stage 4 shell).
  if (!isMobile.value) return undefined
  if (!leaderAgents.value.length) return 'closed'
  return queryLeader.value ? 'open' : 'narrow'
})

const headerSub = computed(() => {
  const count = leaderAgents.value.length
  if (!count) return '还没有 leader，先创建一个开始协作。'
  const pending = todos.pending.length
  return pending ? `${count} 个 leader · ${pending} 件待处理` : `${count} 个 leader · 暂时不需要你处理`
})

async function ensureRoom(agentId: string, forceMessages = false): Promise<void> {
  const agent = agents.byId.get(agentId)
  if (!agent) return
  roomLoading.value = true
  pageError.value = ''
  try {
    await rooms.loadAgentRooms(agentId)
    const room = findDirectRoom(rooms.roomsOf(agentId), agent) ??
      (agent.directRoomId ? rooms.roomsById[agent.directRoomId] : undefined)
    if (!room) {
      // Agent created but its direct room is not listed yet: try the declared id.
      if (agent.directRoomId) {
        await rooms.loadRoom(agent.directRoomId)
        const declared = rooms.roomsById[agent.directRoomId]
        if (declared) {
          await rooms.loadMessages(declared.id, { limit: 100 })
        }
      }
      return
    }
    await rooms.loadRoom(room.id)
    if (forceMessages || !rooms.messagesOf(room.id).length) {
      await rooms.loadMessages(room.id, { limit: 100 })
    } else {
      await rooms.syncMessages(room.id)
    }
  } catch (cause) {
    pageError.value = errorMessage(cause)
  } finally {
    roomLoading.value = false
  }
}

async function loadPage(): Promise<void> {
  pageError.value = ''
  const list = await agents.load()
  if (agents.error) pageError.value = agents.error
  void todos.load()
  if (!list.length) return
  const leaders = leaderAgents.value
  await Promise.all(leaders.map((agent) => rooms.loadAgentRooms(agent.id)))
  const target = selectedId.value || leaders[0]?.id
  if (target) await ensureRoom(target, true)
}

onMounted(async () => {
  await loadPage()
  if (leaderAgents.value.length && !queryLeader.value && !isMobile.value) {
    await router.replace({ query: { ...route.query, leader: selectedId.value } })
  }
})

watch(selectedId, async (next, previous) => {
  if (!next || next === previous) return
  configOpen.value = false
  await ensureRoom(next, true)
})

function openConfig(): void {
  if (!selectedAgent.value) return
  configOpen.value = true
}

function closeConfig(): void {
  configOpen.value = false
}

/**
 * D2 §8.1 boss manual retry = resend the last boss message through the normal
 * message API (lead ruling Q6); the platform then re-delivers a turn.
 */
async function retryUnreplied(): Promise<void> {
  const agent = selectedAgent.value
  const room = directRoom.value
  if (!agent || !room || retryingUnreplied.value) return
  retryingUnreplied.value = true
  try {
    await rooms.loadMessages(room.id, { limit: 100 })
    const list = rooms.messagesOf(room.id)
    const lastBoss = [...list]
      .reverse()
      .find((message) => (message.author === 'boss' || message.authorName === '你') && message.kind === 'text' && message.text.trim())
    if (!lastBoss) {
      ui.toast('没有可重发的上一条消息。', 'error')
      return
    }
    const sendError = await rooms.sendText(room.id, lastBoss.text)
    if (sendError) ui.toast(`重试失败：${sendError}`, 'error')
    else ui.toast('已重新发送上一条消息，等待 leader 回复')
  } finally {
    retryingUnreplied.value = false
  }
}

// SSE resync hook (D6 §7.5): after a reconnect, REST catch-up for list/todos/room.
watch(
  () => events.resyncEpoch,
  async () => {
    await agents.load(true)
    void todos.load()
    if (roomId.value) await rooms.syncMessages(roomId.value)
  },
)

function selectAgent(agent: Agent): void {
  void router.replace({ query: { ...route.query, leader: agent.id } })
}

function backToList(): void {
  const query = { ...route.query }
  delete query.leader
  void router.replace({ query })
}

function openRoom(room: Room): void {
  if (room.kind === 'acceptance') {
    void router.push({ name: 'acceptance', params: { id: room.id } })
    return
  }
  if (room.kind === 'meeting') {
    void router.push({ name: 'meeting', params: { id: room.id } })
  }
}

async function sendText(text: string): Promise<string | null> {
  if (!roomId.value) return '直聊房间还没有准备好，稍后再试。'
  return rooms.sendText(roomId.value, text)
}

function retrySend(localId: string): void {
  if (!roomId.value) return
  void rooms.retry(roomId.value, localId).then((error) => {
    if (error) ui.toast(`重试失败：${error}`, 'error')
  })
}

async function decide(message: ChatMessage, decision: 'approved' | 'rejected'): Promise<void> {
  if (!roomId.value) return
  const approved = decision === 'approved'
  const result = await ui.confirm({
    title: approved ? '同意这次审批？' : '拒绝这次审批？',
    body: approved ? '同意后 leader 会继续执行。' : '拒绝会立即回传给 leader，请说明原因。',
    confirmLabel: approved ? '同意' : '拒绝',
    danger: !approved,
    note: {
      label: approved ? '说明（可选）' : '拒绝原因',
      placeholder: approved ? '可以补充一句给 leader 的说明' : '例如：先不要改工作区外的文件',
      required: !approved,
    },
  })
  if (!result.ok) return
  const error = await rooms.sendDecision(roomId.value, {
    refMessageId: message.id,
    decision,
    note: result.note,
  })
  if (error) ui.toast(`裁决发送失败：${error}`, 'error')
  else ui.toast(approved ? '已同意，leader 会继续执行' : '已拒绝，leader 会收到原因')
}

function openCreate(): void {
  createError.value = ''
  createOpen.value = true
}

async function submitCreate(value: { name: string; runtime: string; model?: string; skills?: string[] }): Promise<void> {
  createError.value = ''
  createSubmitting.value = true
  try {
    const agent = await agents.createLeader(value)
    try {
      await agents.start(agent.id)
      ui.toast(`leader「${agent.name}」已创建并启动（id: ${agent.id}）`)
    } catch (cause) {
      ui.toast(`leader 已创建，但启动失败：${errorMessage(cause)}`, 'error')
    }
    createOpen.value = false
    await loadPage()
    void router.replace({ query: { ...route.query, leader: agent.id } })
  } catch (cause) {
    createError.value = errorMessage(cause)
  } finally {
    createSubmitting.value = false
  }
}

async function retryLoad(): Promise<void> {
  if (selectedId.value) await ensureRoom(selectedId.value, true)
  else await loadPage()
}

</script>

<template>
  <section class="leader-page">
    <PageHeader title="Leader" :sub="headerSub">
      <template #actions>
        <Button size="sm" data-testid="leader-config" :disabled="!selectedAgent" :on-click="openConfig">配置 / 团队</Button>
        <Button data-testid="create-leader" :on-click="openCreate">＋ 创建 leader</Button>
      </template>
    </PageHeader>

    <ErrorBanner
      v-if="pageError"
      :message="pageError"
      hint="请确认 hub 正在运行，并检查 /api/v1/agents 是否可用。"
      :on-retry="loadPage"
      class="page-error"
    />
    <ErrorBanner
      v-else-if="roomWideError"
      :message="roomWideError"
      :on-retry="retryLoad"
      class="page-error"
    />

    <div v-if="pendingRoom" class="pending-room-banner" data-testid="pending-room-banner">
      <span class="pending-room-copy">
        <span class="pending-room-kicker">待处理</span>
        {{ todoLabel(pendingRoom.kind) }} · {{ pendingRoom.title }}
      </span>
      <Button size="sm" data-testid="pending-room-link" :on-click="openPendingRoom">前往处理</Button>
    </div>

    <SplitLayout variant="leader" :state="paneState">
      <template #index>
        <LeaderIndex
          :agents="leaderAgents"
          :selected-id="selectedId"
          :todos="todos.todos"
          :loading="agents.loading"
          :on-create="openCreate"
          :on-select="selectAgent"
        />
      </template>

      <LeaderConfigPanel
        v-if="configOpen && selectedAgent"
        :key="`config-${selectedAgent.id}`"
        :leader="selectedAgent"
        :on-back="closeConfig"
      />

      <DirectRoom
        v-else-if="selectedAgent"
        :key="selectedAgent.id"
        :agent="selectedAgent"
        :room="directRoom"
        :rooms="agentRooms"
        :messages="messages"
        :loading="messagesLoading || roomLoading"
        :error="messagesError"
        :decisions="decisions"
        :on-send="sendText"
        :on-retry-send="retrySend"
        :on-decide="decide"
        :on-retry-load="retryLoad"
        :on-open-room="openRoom"
        :on-back="isMobile ? backToList : undefined"
        :on-open-config="openConfig"
        :on-retry-unreplied="retryUnreplied"
        :retrying-unreplied="retryingUnreplied"
      />

      <div v-else class="leader-room-empty">
        <EmptyState
          title="先创建一个 leader"
          description="创建后会启动 leader，并自动打开直聊房间；也可以从左上角「＋ 创建 leader」开始。"
        />
      </div>
    </SplitLayout>

    <CreateLeaderDialog
      v-if="createOpen"
      :runtimes="meta.runtimes"
      :submitting="createSubmitting"
      :error="createError"
      :on-close="() => (createOpen = false)"
      :on-submit="submitCreate"
    />
  </section>
</template>

<style scoped>
.leader-room-empty {
  flex: 1;
  min-height: 0;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 1px dashed var(--hair-strong);
  border-radius: 12px;
  background: var(--sheet);
}
.leader-room-empty :deep(.empty-state) { margin: 0; max-width: 340px; }
</style>
