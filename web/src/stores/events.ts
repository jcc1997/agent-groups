import { ref } from 'vue'
import { defineStore } from 'pinia'
import { SseConnection, type SseState } from '../api/sse'
import { asRecord, asString, listOf, pick, pickString } from '../api/normalize'
import { normalizeBoardNode } from '../api/boards'
import { normalizeAgent } from '../api/agents'
import type { Agent, BoardNode, SseEvent } from '../api/types'
import { useAgentsStore } from './agents'
import { useNodesStore } from './nodes'
import { useRoomsStore } from './rooms'
import { useCoSStore } from './cos'
import { useProjectsStore } from './projects'
import { useSitesStore } from './sites'
import { useUiStore } from './ui'
import { useWorkingStore } from './working'
import { useDeliveryFailuresStore } from './deliveryFailures'
import { useViewContextStore } from './viewContext'
import { usePageRouterStore } from './pageRouter'

export interface BoardActivityEvent {
  projectId: string
  path: string
  changed: BoardNode[]
  changedIds: string[]
  action: string
  actorId: string
  href: string
  seq: number
}

/** True when a message payload carries a request or decision content part. */
function carriesApprovalCard(data: Record<string, unknown>): boolean {
  const message = asRecord(pick(data, 'message') ?? pick(data, 'msg'))
  const content = pick(message, 'content') ?? pick(data, 'content')
  if (!Array.isArray(content)) return false
  return content.some((part) => {
    if (!part || typeof part !== 'object') return false
    const type = (part as { type?: unknown }).type
    return type === 'request' || type === 'decision'
  })
}

export interface KnowledgeActivityEvent {
  projectId: string
  path: string
  action: string
  updatedAt: string
  seq: number
}

/**
 * Global event stream state (D3 §3.3, D6 §7.5).
 *
 * `site.changed` / `message.updated` and project events are handled here.
 * Every page still does
 * its own REST load + catch-up, so an SSE gap can never lose data permanently.
 */
export const useEventsStore = defineStore('events', () => {
  const status = ref<SseState>('idle')
  const attempt = ref(0)
  const lastEventId = ref<string | undefined>(undefined)
  const liveCount = ref(0)
  const resyncEpoch = ref(0)
  const boardActivity = ref<BoardActivityEvent | null>(null)
  const knowledgeActivity = ref<KnowledgeActivityEvent | null>(null)
  // Dashboard refresh counters, one per kind so two kinds raised in the same tick
  // both reach watchers: `agents` = agent status/working changed (summary, leaders);
  // `approvals` = a request or decision card arrived (pending list).
  const dashboardAgentsSeq = ref(0)
  const dashboardApprovalsSeq = ref(0)
  const lastError = ref('')
  let boardActivitySeq = 0
  let knowledgeActivitySeq = 0
  let wasDisconnected = false

  let connection: SseConnection | null = null
  let bound = false

  function onWindowOnline(): void {
    restart()
  }

  function onWindowOffline(): void {
    // An offline event need not close an already-open fetch stream.
    // Keep the connection object (and its cursor) for the online restart.
    connection?.stop()
    wasDisconnected = true
    useWorkingStore().clearAll()
    lastError.value = '已离线，恢复网络后会自动重连。'
    status.value = 'offline'
  }

  function bindWindow(): void {
    if (bound) return
    bound = true
    window.addEventListener('online', onWindowOnline)
    window.addEventListener('offline', onWindowOffline)
  }

  function unbindWindow(): void {
    if (!bound) return
    bound = false
    window.removeEventListener('online', onWindowOnline)
    window.removeEventListener('offline', onWindowOffline)
  }

  function start(): void {
    if (connection) return
    connection = new SseConnection({
      viewId: useViewContextStore().viewId,
      onEvent: handleEvent,
      onState: (next, retryAttempt) => {
        status.value = next
        attempt.value = retryAttempt
        if (next === 'reconnecting' || next === 'offline' || next === 'unauthorized') {
          wasDisconnected = true
          lastError.value =
            next === 'unauthorized'
              ? '访问鉴权失败，请使用新的访问链接（token）重新登录后重试。'
              : next === 'offline'
                ? '已离线，恢复网络后会自动重连。'
                : '连接断开，正在重连…'
          // No stale "working" pill while the event stream is down; the
          // reconnect catch-up reconciles the authoritative projection.
          useWorkingStore().clearAll()
        }
        if (next === 'live') {
          liveCount.value += 1
          lastError.value = ''
          if (wasDisconnected) {
            wasDisconnected = false
            resyncEpoch.value += 1
            void refreshGlobalState()
            useUiStore().toast('连接已恢复，正在补齐消息…', 'info')
          }
        }
      },
    })
    connection.start()
    bindWindow()
  }

  /** Catch-up after reconnect: refetch the global projections pages derive from. */
  async function refreshGlobalState(): Promise<void> {
    const agents = useAgentsStore()
    const sites = useSitesStore()
    const cos = useCoSStore()
    const rooms = useRoomsStore()
    const projects = useProjectsStore()
    await Promise.allSettled([
      agents.load(true),
      sites.load(true),
      cos.load(true),
      rooms.loadAllRooms(true),
      projects.loadProjects(true),
    ])
    // The stream may have dropped again while these REST loads were in flight;
    // their working=true snapshot must not leave a stale pill behind.
    if (status.value !== 'live') useWorkingStore().clearAll()
  }

  function stop(): void {
    useWorkingStore().clearAll()
    connection?.stop()
    connection = null
    unbindWindow()
    status.value = 'idle'
  }

  /** Manual retry from the connection banner. */
  function restart(): void {
    if (connection) connection.restart()
    else start()
  }

  /** Parse SSE `board.updated` (does not reload the page/tree globally). */
  function applyBoardActivity(raw: unknown): BoardActivityEvent | undefined {
    const data = asRecord(raw)
    const projectId = pickString(data, 'projectId', 'project_id') ?? ''
    const path = pickString(data, 'path') ?? ''
    if (!projectId || !path) return undefined
    const changed = listOf(data, 'changed', 'nodes')
      .map(normalizeBoardNode)
      .filter((node): node is BoardNode => Boolean(node))
    const ids = listOf(data, 'changedIds', 'changed_ids')
      .map((value) => asString(value))
      .filter((value): value is string => Boolean(value))
    const changedIds = Array.from(new Set([...ids, ...changed.map((node) => node.id)]))
    const event: BoardActivityEvent = {
      projectId,
      path,
      changed,
      changedIds,
      action: pickString(data, 'action') ?? 'edit',
      actorId: pickString(data, 'actorId', 'actor_id') ?? '',
      href: pickString(data, 'href') ?? '',
      seq: ++boardActivitySeq,
    }
    boardActivity.value = event
    return event
  }

  /** Parse SSE `knowledge.updated` (tree/current document decide what to reload). */
  function applyKnowledgeActivity(raw: unknown): KnowledgeActivityEvent | undefined {
    const data = asRecord(raw)
    const projectId = pickString(data, 'projectId', 'project_id') ?? ''
    const path = pickString(data, 'path') ?? ''
    if (!projectId) return undefined
    const event: KnowledgeActivityEvent = {
      projectId,
      path,
      action: pickString(data, 'action') ?? 'write',
      updatedAt: pickString(data, 'updatedAt', 'updated_at') ?? '',
      seq: ++knowledgeActivitySeq,
    }
    knowledgeActivity.value = event
    return event
  }

  function markDashboardActivity(kind: 'agents' | 'approvals'): void {
    if (kind === 'agents') dashboardAgentsSeq.value += 1
    else dashboardApprovalsSeq.value += 1
  }

  function handleEvent(event: SseEvent): void {
    const agents = useAgentsStore()
    const rooms = useRoomsStore()
    const sites = useSitesStore()
    const cos = useCoSStore()
    const nodes = useNodesStore()
    const projects = useProjectsStore()
    const ui = useUiStore()
    const working = useWorkingStore()
    const deliveryFailures = useDeliveryFailuresStore()

    // Directed page commands are not part of the global event bus: they do not
    // touch the shared cursor/state and go straight to the FIFO executor.
    if (event.type === 'ui.navigate') {
      usePageRouterStore().enqueue(event.data)
      return
    }

    lastEventId.value = event.id ?? lastEventId.value

    switch (event.type) {
      case 'message.created': {
        if (carriesApprovalCard(asRecord(event.data))) markDashboardActivity('approvals')
        rooms.applyIncomingMessage(event.data)
        // Refresh list previews / unread counts (leader list derives from agents).
        void agents.load(true)
        // The CoS row derives from GET /cos; mirror the room unread
        // projection so the boss-room entry updates live without a refetch.
        const roomId =
          pickString(event.data, 'roomId', 'room_id') ??
          pickString(asRecord(pick(event.data, 'message')), 'roomId', 'room_id')
        if (roomId && roomId === cos.roomId) cos.setUnreadCount(rooms.unreadOf(roomId))
        break
      }
      case 'message.updated':
        if (carriesApprovalCard(asRecord(event.data))) markDashboardActivity('approvals')
        rooms.applyIncomingMessage(event.data, { countUnread: false })
        break
      case 'room.updated':
        rooms.applyRoomUpdate(event.data)
        break
      case 'room.closed': {
        rooms.applyRoomClosed(event.data)
        rooms.applyRoomUpdate(event.data)
        void sites.load(true)
        break
      }
      case 'agent.status': {
        markDashboardActivity('agents')
        agents.applyStatusEvent(event.data)
        // CoS is not part of GET /agents (default); patch its status/error
        // projection directly (T5a fields included when the hub sends them).
        const candidate = pick(event.data, 'agent')
        const agentRecord = candidate && typeof candidate === 'object' ? asRecord(candidate) : asRecord(event.data)
        const agentId = pickString(agentRecord, 'id', 'agentId', 'agent_id') ?? pickString(event.data, 'agentId', 'agent_id')
        const statusRaw = pickString(agentRecord, 'status', 'state') ?? pickString(event.data, 'status', 'state') ?? ''
        if (agentId && cos.id && agentId === cos.id) {
          const patch: Partial<Agent> = {}
          const statusText = statusRaw.toLowerCase()
          if (statusRaw) {
            const normalized = normalizeAgent({ status: statusRaw, statusRaw })
            patch.status = normalized.status
            patch.statusRaw = statusRaw
            const isErrorStatus =
              normalized.status === 'error' ||
              statusText === 'error' ||
              statusText === 'failed' ||
              statusText === 'crashed'
            if (!isErrorStatus) {
              patch.lastError = undefined
              patch.lastErrorKind = undefined
              patch.lastErrorCode = undefined
              patch.lastErrorAt = undefined
            }
          }
          const lastError = pickString(agentRecord, 'lastError', 'last_error')
          if (lastError !== undefined) patch.lastError = lastError || undefined
          const kind = pickString(agentRecord, 'lastErrorKind', 'last_error_kind')
          if (kind !== undefined) patch.lastErrorKind = kind || undefined
          const code = pickString(agentRecord, 'lastErrorCode', 'last_error_code')
          if (code !== undefined) patch.lastErrorCode = code || undefined
          const at = pickString(agentRecord, 'lastErrorAt', 'last_error_at')
          if (at !== undefined) patch.lastErrorAt = at || undefined
          const model = pickString(agentRecord, 'model')
          if (model !== undefined) patch.model = model || undefined
          const nodeId = pickString(agentRecord, 'nodeId', 'node_id')
          if (nodeId !== undefined) patch.nodeId = nodeId || undefined
          const nodeStatus = pickString(agentRecord, 'nodeStatus', 'node_status')
          if (nodeStatus !== undefined) patch.nodeStatus = nodeStatus || undefined
          const nodeName = pickString(agentRecord, 'nodeName', 'node_name')
          if (nodeName !== undefined) patch.nodeName = nodeName || undefined
          cos.applyAgentPatch(patch)
        }
        // Fallback clear: any non-running status clears the working pill even
        // if its agent.working clear event was missed (reply/end/error/stop).
        if (agentId && statusRaw) {
          const raw = statusRaw.toLowerCase()
          if (!['running', 'working', 'busy', 'active', 'turn_running'].includes(raw)) working.clearAgent(agentId)
          // A non-error status means the target recovered/moved on; a stale
          // inline delivery failure must not stay on the activity line.
          const normalizedStatus = normalizeAgent({ status: statusRaw, statusRaw }).status
          const isErrorStatus =
            normalizedStatus === 'error' || raw === 'error' || raw === 'failed' || raw === 'crashed'
          if (!isErrorStatus) deliveryFailures.clearAgent(agentId)
        }
        break
      }
      case 'agent.working': {
        markDashboardActivity('agents')
        working.handleSseData(event.data)
        // The agent started a turn: its earlier delivery failure is stale.
        const rawWorking = asRecord(event.data)
        const innerWorking = pick(rawWorking, 'data')
        const workingData = innerWorking && typeof innerWorking === 'object' ? asRecord(innerWorking) : rawWorking
        const workingAgentId = pickString(workingData, 'agentId', 'agent_id', 'id') ?? ''
        const isWorking =
          typeof workingData.working === 'boolean'
            ? workingData.working
            : pickString(workingData, 'state', 'status') === 'working'
        if (workingAgentId && isWorking === true) deliveryFailures.clearAgent(workingAgentId)
        break
      }
      case 'node.health': {
        // Online/offline transitions patch the node projection in place; the
        // footer counts follow reactively.
        nodes.applyHealthEvent(event.data)
        break
      }
      case 'project.updated': {
        projects.applyProjectUpdated(event.data)
        break
      }
      case 'playbook.updated': {
        projects.applyPlaybookUpdated(event.data)
        break
      }
      case 'issue.updated': {
        // The active project workspace watches issueActivity and coalesces the
        // forced reload so rapid updates never stack concurrent fetches.
        projects.applyIssueActivity(event.data, 'issue')
        break
      }
      case 'task.updated': {
        projects.applyIssueActivity(event.data, 'task')
        break
      }
      case 'board.updated': {
        applyBoardActivity(event.data)
        break
      }
      case 'knowledge.updated': {
        applyKnowledgeActivity(event.data)
        break
      }
      case 'site.changed': {
        const data = asRecord(event.data)
        working.applySiteChange(
          pickString(data, 'agentId', 'agent_id') ?? '',
          pickString(data, 'currentRoomId', 'current_room_id') ?? undefined,
        )
        void sites.applySiteChanged()
        break
      }
      case 'delivery.failed': {
        const data = asRecord(event.data)
        const agentId = pickString(data, 'agentId', 'agent_id') ?? ''
        const roomId = pickString(data, 'roomId', 'room_id') ?? ''
        const reason = pickString(data, 'message', 'reason', 'error') ?? '消息投递失败。'
        // Only CoS keeps the global error popup; every target (CoS included)
        // is recorded for the inline room activity line and the message bubble.
        const roleHint = (pickString(data, 'role', 'agentRole', 'agent_role') ?? '').toLowerCase()
        const isCoS =
          roleHint === 'cos' ||
          Boolean(agentId && cos.id && agentId === cos.id) ||
          (agents.byId.get(agentId)?.role ?? '').toLowerCase() === 'cos'
        if (isCoS) {
          ui.toast(`投递失败：${reason}`, 'error')
        }
        // Every target is recorded, CoS included: the CoS toast is kept, but
        // the message bubble must still mark the undelivered message and the
        // hint must survive a refresh (Boss -> CoS is the common case).
        if (agentId) {
          const messageIds = listOf(data, 'messageIds', 'message_ids')
            .map((item) => (typeof item === 'string' ? item.trim() : ''))
            .filter((item) => item !== '')
          deliveryFailures.record({
            deliveryId: pickString(data, 'deliveryId', 'delivery_id') ?? undefined,
            agentId,
            agentName:
              pickString(data, 'agentName', 'agent_name', 'name') ||
              agents.byId.get(agentId)?.name ||
              agentId,
            roomId,
            threadRootId: pickString(data, 'threadRootId', 'thread_root_id') ?? undefined,
            messageId: pickString(data, 'messageId', 'message_id') ?? undefined,
            messageIds,
            agentStatus: pickString(data, 'agentStatus', 'agent_status') ?? undefined,
            role: pickString(data, 'role', 'agentRole', 'agent_role') ?? undefined,
            failureClass: pickString(data, 'failureClass', 'failure_class') ?? undefined,
            hint: pickString(data, 'hint') ?? undefined,
            error: reason,
            reason: pickString(data, 'reason') ?? undefined,
          })
        }
        break
      }
      case 'system.notice': {
        const text = pickString(event.data, 'message', 'text', 'summary') ?? '系统通知'
        ui.toast(text, 'info')
        break
      }
      default:
        break
    }
  }

  function reset(): void {
    stop()
    useWorkingStore().reset()
    useDeliveryFailuresStore().clear()
    liveCount.value = 0
    resyncEpoch.value = 0
    boardActivity.value = null
    knowledgeActivity.value = null
    dashboardAgentsSeq.value = 0
    dashboardApprovalsSeq.value = 0
    lastError.value = ''
    wasDisconnected = false
  }

  return {
    status,
    attempt,
    lastEventId,
    liveCount,
    resyncEpoch,
    boardActivity,
    knowledgeActivity,
    dashboardAgentsSeq,
    dashboardApprovalsSeq,
    lastError,
    start,
    stop,
    restart,
    reset,
    applyBoardActivity,
    applyKnowledgeActivity,
  }
})
