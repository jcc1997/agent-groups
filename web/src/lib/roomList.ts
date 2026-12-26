import type { Agent, Room, RoomLatestMessage } from '../api/types'
import { roomMemberDisplayName, roomMemberId, roomMemberIds, roomMemberRole } from '../api/rooms'
import { isArchivedAgent, type LeaderView } from './leaderView'

export type RoomListKind = 'leader' | 'office'
export type RoomDotState = 'working' | 'error' | 'none'

export interface RoomListMember {
  id: string
  name: string
}

export interface RoomListRow {
  roomId: string
  roomKind: RoomListKind
  leaderId: string
  leaderName: string
  name: string
  latestMessage: RoomLatestMessage | null
  /** Clock label (HH:MM) for the newest message; empty without one. */
  timeLabel: string
  /** Latest message preview (Office rows carry `author：`; thread replies `回复：`). */
  latestText: string
  /**
   * Second row line: Leader `node - runtime - model`, Office `subagent N`.
   */
  metaLine: string
  /** Office rooms: named subagent (niuma) members excluding the Leader. */
  subagentCount: number
  dotState: RoomDotState
  /** Soft-archived leaders stay hidden unless the archived filter is on. */
  archived: boolean
  hasLatest: boolean
  sortSeq: number
  sortTimeMs: number
  originalIndex: number
  memberIds: string[]
  /** Named members (up to 4) for the team avatar grid. */
  members: RoomListMember[]
}

export interface RoomListRowOptions {
  includeArchived?: boolean
  workingIds?: ReadonlySet<string>
  now?: number
}

/** Leader rooms and team rooms are the only rooms shown in the room list. */
export function roomListKind(room: Pick<Room, 'kind'>): RoomListKind | null {
  const kind = (room.kind ?? '').toLowerCase()
  if (kind === 'leader' || kind === 'direct') return 'leader'
  if (kind === 'office' || kind === 'work') return 'office'
  return null
}

export function isOpenListedRoom(room: Room): boolean {
  return roomListKind(room) !== null && (room.status ?? 'open').toLowerCase() !== 'closed'
}

/** Clock label (HH:MM, local time) for a room summary's newest message. */
export function formatRoomClockTime(iso: string | undefined): string {
  if (!iso) return ''
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return ''
  const date = new Date(ts)
  const hours = String(date.getHours()).padStart(2, '0')
  const minutes = String(date.getMinutes()).padStart(2, '0')
  return `${hours}:${minutes}`
}

/** Leader row second line: execution node - runtime - model (placeholders when missing). */
export function formatLeaderMetaLine(
  leader: Pick<LeaderView, 'nodeLabel' | 'nodeId' | 'runtime' | 'model'> | undefined,
  agent?: Agent,
): string {
  const node = (leader?.nodeLabel || agent?.nodeName || leader?.nodeId || '').trim() || '未分配'
  const runtime = (leader?.runtime || agent?.runtime || '').trim() || '未指定'
  const model = (leader?.model || agent?.model || '').trim() || 'runtime 默认'
  return `${node} - ${runtime} - ${model}`
}

function subagentCountFor(room: Room, leaderId: string): number {
  const ids = new Set<string>()
  for (const member of room.members ?? []) {
    const id = roomMemberId(member)
    if (!id || id === leaderId || id === 'boss' || id === 'cos') continue
    const role = roomMemberRole(member)
    if (role === 'leader' || role === 'boss' || role === 'cos') continue
    ids.add(id)
  }
  return ids.size
}

function resolveLeaderId(room: Room, leaders: LeaderView[]): string {
  const memberIds = roomMemberIds(room)
  // T7 member rows carry role=leader; prefer the row over string heuristics.
  for (const member of room.members ?? []) {
    if (roomMemberRole(member) === 'leader') {
      const id = roomMemberId(member)
      if (id) return id
    }
  }
  const byRoom = leaders.find(
    (leader) => leader.directRoomId === room.id || memberIds.includes(leader.id),
  )
  if (byRoom) return byRoom.id
  if (room.agentId) return room.agentId
  const firstMember = (room.members ?? []).find((member) => {
    const role = roomMemberRole(member)
    return role === 'leader' || (!role && roomMemberId(member) !== 'boss' && roomMemberId(member) !== 'cos')
  })
  return firstMember ? roomMemberId(firstMember) : ''
}

function leaderNameFor(room: Room, leaderId: string, leader: LeaderView | undefined, agents: Agent[]): string {
  if (leader?.name) return leader.name
  const agent = agents.find((item) => item.id === leaderId)
  if (agent?.name) return agent.name
  for (const member of room.members ?? []) {
    if (roomMemberRole(member) === 'leader' || roomMemberId(member) === leaderId) {
      const name = roomMemberDisplayName(member)
      if (name) return name
    }
  }
  return room.title?.trim() || leaderId || 'Leader'
}

function hasErrorStatus(agent: Agent | undefined): boolean {
  if (!agent) return false
  const raw = (agent.statusRaw ?? '').toLowerCase()
  return agent.status === 'error' || raw === 'error' || raw === 'failed' || raw === 'crashed'
}

function isWorkingAgent(agent: Agent | undefined, workingIds?: ReadonlySet<string>): boolean {
  if (!agent) return false
  if (agent.id && workingIds?.has(agent.id)) return true
  if (agent.working === true) return true
  const raw = (agent.statusRaw ?? '').toLowerCase()
  if (agent.status === 'busy' || agent.status === 'starting' || agent.status === 'unreplied') return true
  return raw === 'running' || raw === 'working' || raw === 'busy' || raw === 'starting' || raw === 'turn_running'
}

function roomDotState(
  kind: RoomListKind,
  agentByMember: (Agent | undefined)[],
  leaderAgent: Agent | undefined,
  workingIds?: ReadonlySet<string>,
): RoomDotState {
  const leader = leaderAgent ?? agentByMember[0]
  if (hasErrorStatus(leader)) return 'error'
  if (kind === 'leader') {
    return isWorkingAgent(leader, workingIds) ? 'working' : 'none'
  }
  // Team room: any member working turns the dot copper; the Leader erroring is red.
  if (agentByMember.some((agent) => isWorkingAgent(agent, workingIds))) return 'working'
  return 'none'
}

function latestTextFor(kind: RoomListKind, latest: RoomLatestMessage | null): string {
  const raw = (latest?.text ?? '').trim()
  if (!raw) return ''
  let text = raw
  if (latest?.threadRootId) text = `回复：${text}`
  if (kind === 'office') {
    const author = (latest?.authorName ?? '').trim()
    if (author) text = `${author}：${text}`
  }
  return text
}

/**
 * Build the room-list view model from GET /rooms summaries + agents.
 * Rows are only open leader rooms and team rooms; archived leaders follow the
 * existing archived filter; recency sorting is applied by `sortRoomRows`.
 */
export function buildRoomListRows(
  rooms: Room[],
  leaders: LeaderView[],
  agents: Agent[],
  options: RoomListRowOptions = {},
): RoomListRow[] {
  const leaderById = new Map(leaders.map((leader) => [leader.id, leader]))
  const agentById = new Map(agents.map((agent) => [agent.id, agent]))
  const rows: RoomListRow[] = []
  const seen = new Set<string>()
  rooms.forEach((room, index) => {
    if (!isOpenListedRoom(room) || !room.id || seen.has(room.id)) return
    seen.add(room.id)
    const kind = roomListKind(room)!
    const leaderId = resolveLeaderId(room, leaders)
    const leader = leaderById.get(leaderId)
    const leaderAgent = leader?.agent ?? agentById.get(leaderId)
    const archived = leader?.archived ?? (leaderAgent ? isArchivedAgent(leaderAgent) : false)
    if (archived && options.includeArchived !== true) return
    const leaderName = leaderNameFor(room, leaderId, leader, agents)
    const memberIds: string[] = []
    for (const id of roomMemberIds(room)) {
      if (id && !memberIds.includes(id)) memberIds.push(id)
    }
    if (leaderId && !memberIds.includes(leaderId)) memberIds.push(leaderId)
    const memberNames = new Map<string, string>()
    for (const member of room.members ?? []) {
      const id = roomMemberId(member)
      if (!id) continue
      const name =
        roomMemberDisplayName(member) ||
        agentById.get(id)?.name ||
        leaderById.get(id)?.name ||
        (id === leaderId ? leaderName : '')
      if (name) memberNames.set(id, name)
    }
    const members: RoomListMember[] = []
    for (const id of memberIds) {
      if (id === 'boss' || id === 'cos') continue
      const name = memberNames.get(id) || agentById.get(id)?.name || leaderById.get(id)?.name || ''
      if (!name) continue
      if (!members.some((item) => item.id === id)) members.push({ id, name })
    }
    if (!members.length && leaderId) members.push({ id: leaderId, name: leaderName })
    const agentByMember = memberIds.map((id) => agentById.get(id) ?? leaderById.get(id)?.agent)
    const latest = room.latestMessage ?? null
    const hasLatest = latest !== null && latest !== undefined
    const sortSeq = latest?.seq ?? -1
    const sortTimeMs = latest?.createdAt ? Date.parse(latest.createdAt) || 0 : 0
    const subagentCount = kind === 'office' ? subagentCountFor(room, leaderId) : 0
    const metaLine =
      kind === 'office' ? `subagent ${subagentCount}` : formatLeaderMetaLine(leader, leaderAgent)
    rows.push({
      roomId: room.id,
      roomKind: kind,
      leaderId,
      leaderName,
      name: kind === 'office' ? `${leaderName} 的 Office` : leaderName,
      latestMessage: latest,
      timeLabel: formatRoomClockTime(latest?.createdAt),
      latestText: latestTextFor(kind, latest),
      metaLine,
      subagentCount,
      dotState: roomDotState(kind, agentByMember, leaderAgent, options.workingIds),
      archived,
      hasLatest,
      sortSeq,
      sortTimeMs,
      originalIndex: index,
      memberIds,
      members: members.slice(0, 4),
    })
  })
  return rows
}

/** Newest activity first (latestMessage seq/createdAt), silent rooms last. */
export function sortRoomRows(rows: RoomListRow[]): RoomListRow[] {
  return [...rows].sort((a, b) => {
    if (a.hasLatest !== b.hasLatest) return a.hasLatest ? -1 : 1
    if (a.hasLatest && b.hasLatest) {
      if (b.sortSeq !== a.sortSeq) return b.sortSeq - a.sortSeq
      if (b.sortTimeMs !== a.sortTimeMs) return b.sortTimeMs - a.sortTimeMs
    }
    return a.originalIndex - b.originalIndex
  })
}

/**
 * Keep the active row at its previous slot while it stays active, and put the
 * remaining rows in recency order around it. Switching active rows re-sorts.
 */
export function anchorActiveRow(rows: RoomListRow[], activeRoomId: string, anchorIndex: number): RoomListRow[] {
  if (!activeRoomId) return rows
  const active = rows.find((row) => row.roomId === activeRoomId)
  if (!active) return rows
  const others = rows.filter((row) => row.roomId !== activeRoomId)
  const index = Math.max(0, Math.min(anchorIndex, others.length))
  return [...others.slice(0, index), active, ...others.slice(index)]
}
