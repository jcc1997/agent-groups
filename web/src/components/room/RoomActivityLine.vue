<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { retryAgent } from '../../api/agents'
import { errorMessage } from '../../api/client'
import type { Agent } from '../../api/types'
import {
  agentErrorReason,
  computeAgentOffline,
  isAgentError,
  type AgentOfflineInfo,
} from '../../lib/cosStatus'
import {
  isBossRoomKind,
  isLeaderRoomKind,
  isTeamRoomKind,
  roomMemberDisplayName,
  roomMemberId,
  roomMemberRole,
} from '../../lib/roomIdentity'
import router, { routePath } from '../../router'
import { useAgentsStore } from '../../stores/agents'
import { useDeliveryFailuresStore } from '../../stores/deliveryFailures'
import { useNodesStore } from '../../stores/nodes'
import { useRoomsStore } from '../../stores/rooms'
import { useUiStore } from '../../stores/ui'
import { useWorkingStore } from '../../stores/working'
import Avatar from '../ui/Avatar.vue'

/**
 * One quiet status row at the bottom of the conversation (not a message):
 * who is working (merged into one line), who errored (with retry / change
 * model), who is offline and who has not replied (retry). Everything is read
 * from real stores; when there is nothing to report, nothing renders.
 */
const props = defineProps<{
  roomId: string
  /** Agent id of the room's Leader (fallback when the room summary lacks it). */
  leaderId?: string
  /** Explicit participant override (tests / special rooms); defaults to room members. */
  participantIds?: readonly string[]
  /** Navigation callback from the page contract; falls back to the router. */
  onNavigate?: (path: string) => void
}>()

const agents = useAgentsStore()
const nodes = useNodesStore()
const rooms = useRoomsStore()
const ui = useUiStore()
const working = useWorkingStore()
const deliveryFailures = useDeliveryFailuresStore()

const room = computed(() => rooms.roomsById[props.roomId])

const memberInfo = computed(() => {
  const info = new Map<string, { role: string; displayName: string }>()
  for (const member of room.value?.members ?? []) {
    const id = roomMemberId(member)
    if (!id) continue
    info.set(id, {
      role: roomMemberRole(member),
      displayName: roomMemberDisplayName(member),
    })
  }
  return info
})

const workingEntries = computed(() => {
  const entries = new Map<string, ReturnType<typeof working.agentsInRoom>[number]>()
  for (const entry of working.agentsInRoom(props.roomId)) {
    if (!entry.agentId) continue
    entries.set(entry.agentId, entry)
  }
  return entries
})

function isExcluded(id: string): boolean {
  const lower = id.toLowerCase()
  if (lower === 'boss' || lower === 'cos') return true
  const info = memberInfo.value.get(id)
  const role = (info?.role ?? '').toLowerCase()
  if (role === 'boss' || role === 'cos') return true
  const agent = agents.byId.get(id)
  const agentRole = (agent?.role ?? '').toLowerCase()
  if (agentRole === 'boss' || agentRole === 'cos') return true
  const entry = workingEntries.value.get(id)
  const entryRole = (entry?.role ?? '').toLowerCase()
  if (entryRole === 'boss' || entryRole === 'cos') return true
  return false
}

function inferredLeaderId(): string {
  const current = room.value
  if (current?.agentId) return current.agentId
  for (const [id, info] of memberInfo.value) {
    if (info.role === 'leader') return id
  }
  if (props.leaderId) return props.leaderId
  return (
    agents.agents.find(
      (agent) =>
        agent.role === 'leader' &&
        (agent.directRoomId === props.roomId ||
          agent.roomId === props.roomId ||
          agent.currentRoomId === props.roomId ||
          agent.workingRoomId === props.roomId),
    )?.id ?? ''
  )
}

function isAgentWorkingHere(agent: Agent | undefined): boolean {
  if (!agent) return false
  if (workingEntries.value.has(agent.id)) return true
  if (agent.working !== true) return false
  const where = agent.currentRoomId || agent.workingRoomId
  return !where || where === props.roomId
}

const participantIds = computed<string[]>(() => {
  const out: string[] = []
  const seen = new Set<string>()
  const add = (rawId?: string): void => {
    const id = (rawId ?? '').trim()
    if (!id || seen.has(id) || isExcluded(id)) return
    seen.add(id)
    out.push(id)
  }

  const current = room.value
  const teamRoom = isTeamRoomKind(current, { includeLegacyTeam: true })

  if (props.participantIds?.length) {
    for (const id of props.participantIds) add(id)
  } else if (current) {
    for (const member of current.members ?? []) add(roomMemberId(member))
    if (teamRoom) {
      const leader = inferredLeaderId()
      add(leader)
      for (const agent of agents.agents) {
        if (agent.role !== 'niuma') continue
        if (!leader || agent.leaderId === leader) add(agent.id)
      }
    } else {
      if (isLeaderRoomKind(current) || isBossRoomKind(current)) {
        add(current.agentId)
        add(props.leaderId)
        for (const agent of agents.agents) {
          if (agent.role !== 'leader') continue
          if (
            agent.directRoomId === props.roomId ||
            agent.roomId === props.roomId ||
            agent.currentRoomId === props.roomId
          ) {
            add(agent.id)
          }
        }
      } else {
        add(current.agentId)
        add(props.leaderId)
      }
    }
  } else {
    add(props.leaderId)
    for (const agent of agents.agents) {
      if (!agent.id) continue
      if (
        agent.directRoomId === props.roomId ||
        agent.roomId === props.roomId ||
        agent.currentRoomId === props.roomId ||
        agent.workingRoomId === props.roomId
      ) {
        add(agent.id)
      }
    }
    const leader = inferredLeaderId()
    if (leader) {
      for (const agent of agents.agents) {
        if (agent.role === 'niuma' && agent.leaderId === leader) add(agent.id)
      }
    }
  }

  // Live working projections for this room may mention an agent whose room
  // membership has not arrived yet; add them as participants too.
  for (const entry of workingEntries.value.values()) add(entry.agentId)
  for (const agent of agents.agents) {
    if (isAgentWorkingHere(agent)) add(agent.id)
  }
  return out
})

function nameOf(id: string): string {
  return (
    agents.byId.get(id)?.name ||
    workingEntries.value.get(id)?.agentName ||
    memberInfo.value.get(id)?.displayName ||
    id
  )
}

function isUnreplied(agent: Agent): boolean {
  if (agent.status === 'unreplied') return true
  if ((agent.statusRaw ?? '').toLowerCase() === 'unreplied') return true
  // deliveredNoReply means the turn ended without a visible reply or an
  // explicit no_reply; an explicit no_reply is a deliberate silence, not
  // something to retry.
  const turn = (agent.lastTurn?.status ?? '').toLowerCase().replace(/[_\-\s]/g, '')
  return turn === 'deliverednoreply'
}

function offlineReasonText(info: AgentOfflineInfo): string {
  if (info.minutes === null) return info.reason
  const base = info.nodeName ? `机器 ${info.nodeName} 断开了` : '所在机器断开了'
  return `${base} ${info.minutes} 分钟`
}

function formatDuration(since: string | undefined, now: number): string {
  if (!since) return '刚刚'
  const started = Date.parse(since)
  if (!Number.isFinite(started)) return '刚刚'
  const minutes = Math.floor(Math.max(0, now - started) / 60_000)
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return `${minutes} 分钟`
  return `${Math.floor(minutes / 60)} 小时`
}

type ParticipantStatus = 'error' | 'offline' | 'working' | 'unreplied' | 'idle'
interface ParticipantState {
  id: string
  name: string
  status: ParticipantStatus
  reason?: string
  since?: string
}

const nowTick = ref(Date.now())
let tickTimer: ReturnType<typeof setInterval> | null = null
onMounted(() => {
  if (typeof window === 'undefined') return
  tickTimer = window.setInterval(() => {
    nowTick.value = Date.now()
  }, 30_000)
})
onBeforeUnmount(() => {
  if (tickTimer) clearInterval(tickTimer)
  tickTimer = null
})

const participantStates = computed<ParticipantState[]>(() => {
  const now = nowTick.value
  return participantIds.value.map((id) => {
    const name = nameOf(id)
    const agent = agents.byId.get(id)
    // Error outranks offline / working (same precedence as the CoS alert).
    if (agent && isAgentError(agent)) {
      return { id, name, status: 'error', reason: agentErrorReason(agent) || '出错了' }
    }
    if (agent) {
      const offline = computeAgentOffline(agent, nodes.nodes, now)
      if (offline.offline) {
        return { id, name, status: 'offline', reason: offlineReasonText(offline) }
      }
    }
    const entry = workingEntries.value.get(id)
    if (entry || isAgentWorkingHere(agent)) {
      return {
        id,
        name,
        status: 'working',
        since: entry?.since ?? agent?.workingSince,
      }
    }
    if (agent && isUnreplied(agent)) {
      return { id, name, status: 'unreplied' }
    }
    return { id, name, status: 'idle' }
  })
})

const alerts = computed(() =>
  participantStates.value.filter(
    (item): item is ParticipantState & { status: 'error' | 'offline'; reason: string } =>
      (item.status === 'error' || item.status === 'offline') && Boolean(item.reason),
  ),
)
const workingItems = computed(() =>
  participantStates.value.filter(
    (item): item is ParticipantState & { status: 'working' } => item.status === 'working',
  ),
)
const unrepliedItems = computed(() =>
  participantStates.value.filter(
    (item): item is ParticipantState & { status: 'unreplied' } => item.status === 'unreplied',
  ),
)
// Non-CoS delivery failures (SSE delivery.failed) for this room's participants:
// shown inline instead of a global toast. CoS failures are never recorded here
// and are filtered out defensively if injected directly.
const deliveryFailureItems = computed(() => {
  const participants = new Set(participantIds.value)
  return deliveryFailures
    .failuresInRoom(props.roomId)
    .filter((item) => item.agentId && participants.has(item.agentId) && !isExcluded(item.agentId))
})
function deliveryFailureName(item: { agentId: string; agentName: string }): string {
  if (item.agentName && item.agentName !== item.agentId) return item.agentName
  return nameOf(item.agentId) || item.agentName || item.agentId
}
const hasContent = computed(
  () =>
    alerts.value.length > 0 ||
    deliveryFailureItems.value.length > 0 ||
    workingItems.value.length > 0 ||
    unrepliedItems.value.length > 0,
)

const workingNames = computed(() => workingItems.value.map((item) => item.name).join('、'))
const workingDuration = computed(() => {
  if (workingItems.value.length !== 1) return ''
  return formatDuration(workingItems.value[0]?.since, nowTick.value)
})

const UNREPLIED_HINT = '消息已送达，但这一轮没有产生回复，可点击重试'

const retryingIds = ref<Record<string, boolean>>({})
function isRetrying(id: string): boolean {
  return Boolean(retryingIds.value[id])
}
function setRetrying(id: string, value: boolean): void {
  const next = { ...retryingIds.value }
  if (value) next[id] = true
  else delete next[id]
  retryingIds.value = next
}

async function retryFor(id: string): Promise<void> {
  if (!id || isRetrying(id)) return
  setRetrying(id, true)
  try {
    const updated = await retryAgent(id)
    if (updated) {
      const patch: Partial<Agent> = { ...updated }
      // A retried unreplied turn is no longer unreplied once the runtime
      // accepted it; a partial response must not leave the old outcome behind.
      if (
        !('lastTurn' in updated) &&
        updated.status &&
        updated.status !== 'unreplied' &&
        updated.statusRaw !== 'unreplied'
      ) {
        patch.lastTurn = undefined
      }
      agents.upsert(patch as Agent)
    }
    ui.toast('已重试')
  } catch (cause) {
    ui.toast(`重试失败：${errorMessage(cause)}`, 'error')
  } finally {
    setRetrying(id, false)
  }
}

function changeModel(id: string): void {
  if (!id) return
  const path = `${routePath({ name: 'leader-config', leaderId: id })}#model`
  if (props.onNavigate) props.onNavigate(path)
  else void router.push(path)
}
</script>

<template>
  <div
    v-if="hasContent"
    class="room-activity"
    role="status"
    aria-live="polite"
    data-testid="activity-line"
    :data-room-id="props.roomId"
  >
    <template v-for="item in alerts" :key="`${item.status}:${item.id}`">
      <div
        v-if="item.status === 'error'"
        class="activity-row activity-row--error"
        data-testid="activity-error"
        :data-agent-id="item.id"
      >
        <Avatar :name="item.name" :seed="item.id" size="sm" class="activity-avatar" />
        <span class="activity-copy"><b class="activity-name">{{ item.name }}</b> 这一轮出错了：{{ item.reason }}</span>
        <span class="activity-actions">
          <button
            type="button"
            class="activity-action"
            data-testid="activity-retry"
            :disabled="isRetrying(item.id)"
            @click="retryFor(item.id)"
          >{{ isRetrying(item.id) ? '重试中…' : '重试' }}</button>
          <button
            type="button"
            class="activity-action"
            data-testid="activity-change-model"
            @click="changeModel(item.id)"
          >换模型</button>
        </span>
      </div>
      <div
        v-else
        class="activity-row activity-row--offline"
        data-testid="activity-offline"
        :data-agent-id="item.id"
      >
        <Avatar :name="item.name" :seed="item.id" size="sm" class="activity-avatar" />
        <span class="activity-copy"><b class="activity-name">{{ item.name }}</b> 离线：{{ item.reason }}</span>
      </div>
    </template>

    <div
      v-for="item in deliveryFailureItems"
      :key="`delivery:${item.agentId}`"
      class="activity-row activity-row--error activity-row--delivery-failed"
      data-testid="activity-delivery-failed"
      :data-agent-id="item.agentId"
    >
      <Avatar :name="deliveryFailureName(item)" :seed="item.agentId" size="sm" class="activity-avatar" />
      <span class="activity-copy"><b class="activity-name">{{ deliveryFailureName(item) }}</b> 投递失败：{{ item.error }}</span>
    </div>

    <div
      v-if="workingItems.length"
      class="activity-row activity-row--working"
      data-testid="activity-working"
      :data-count="workingItems.length"
      :data-agent-id="workingItems.length === 1 ? workingItems[0]?.id : undefined"
    >
      <span class="activity-avatars">
        <Avatar
          v-for="item in workingItems"
          :key="item.id"
          :name="item.name"
          :seed="item.id"
          size="sm"
          class="activity-avatar"
        />
      </span>
      <span class="activity-copy"><b class="activity-name">{{ workingNames }}</b> 在工作<span v-if="workingItems.length === 1 && workingDuration" class="activity-duration"> · {{ workingDuration }}</span></span>
    </div>

    <div
      v-for="item in unrepliedItems"
      :key="`unreplied:${item.id}`"
      class="activity-row activity-row--unreplied"
      data-testid="activity-unreplied"
      :data-agent-id="item.id"
      :title="UNREPLIED_HINT"
    >
      <Avatar :name="item.name" :seed="item.id" size="sm" class="activity-avatar" />
      <span class="activity-copy"><b class="activity-name">{{ item.name }}</b> 上一条没有回复</span>
      <button
        type="button"
        class="activity-action"
        data-testid="unreplied-retry"
        :title="UNREPLIED_HINT"
        :disabled="isRetrying(item.id)"
        @click="retryFor(item.id)"
      >{{ isRetrying(item.id) ? '重试中…' : '重试' }}</button>
    </div>
  </div>
</template>

<style scoped>
.room-activity {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  width: 100%;
  max-width: 760px;
  margin-top: var(--space-2);
  padding-top: var(--space-1);
  color: var(--muted);
  font-size: 11px;
  line-height: 1.5;
}
.activity-row {
  display: flex;
  align-items: center;
  gap: var(--space-1-5);
  min-width: 0;
}
.activity-avatars {
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
}
.activity-avatars .activity-avatar + .activity-avatar {
  margin-left: -4px;
}
.activity-avatar {
  width: 18px;
  height: 18px;
  flex: 0 0 auto;
}
.activity-copy {
  min-width: 0;
  overflow-wrap: anywhere;
}
.activity-name {
  color: var(--ink-2);
  font-weight: 600;
}
.activity-duration {
  color: var(--muted);
  white-space: nowrap;
}
.activity-actions {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  flex: 0 0 auto;
}
.activity-action {
  border: 1px solid var(--hair-strong);
  border-radius: 4px;
  background: var(--sheet);
  color: var(--ink-2);
  padding: 0 var(--space-1-5);
  font-size: 10px;
  line-height: 1.55;
  white-space: nowrap;
  cursor: pointer;
}
.activity-action:hover:not(:disabled) {
  border-color: var(--copper);
  color: var(--copper-ink);
}
.activity-row--unreplied {
  color: var(--muted);
}
.activity-row--unreplied .activity-name {
  font-weight: 500;
  color: var(--ink-2);
}
.activity-row--unreplied .activity-action {
  border-style: dashed;
  border-color: var(--hair-strong);
  background: transparent;
  color: var(--muted);
}
.activity-row--unreplied .activity-action:hover:not(:disabled) {
  border-style: solid;
  border-color: var(--copper);
  color: var(--copper-ink);
}
.activity-action:disabled {
  opacity: 0.55;
  cursor: default;
}
@media (max-width: 720px) {
  .activity-row {
    flex-wrap: wrap;
  }
}
</style>
