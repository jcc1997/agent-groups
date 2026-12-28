import type { Room, RoomKind, RoomMemberLike } from '../api/types'

/**
 * Room ↔ Leader identity rules.
 *
 * Single owner for:
 * - room kind normalization/classification (`leader|direct`, `office|work`, `boss`);
 * - room member identity helpers;
 * - resolving the Leader of a room (with the existing per-entry fallback orders);
 * - finding a Leader's direct room and the reverse direct-room lookup.
 *
 * Pure functions only (no Vue/Pinia/store imports) so the rules can be
 * table-tested without mounting a page or creating stores.
 */

/** Room categories the UI branches on. Legacy `direct`/`work` normalize into these. */
export type RoomCategory = 'leader' | 'office' | 'boss'

/** Room kinds listed in the room index: Leader room + team (Office) room. */
export type ListedRoomKind = 'leader' | 'office'

export type RoomKindInput = { kind?: string | null } | string | null | undefined

export interface RoomLeaderRef {
  id: string
  directRoomId?: string
}

export interface RoomLeaderSource {
  id: string
  agentId?: string
  members: RoomMemberLike[]
}

export interface TeamRoomKindOptions {
  /** Legacy alias `kind === 'team'` (kept for the activity line only). */
  includeLegacyTeam?: boolean
}

/* -------------------------------------------------------------------------- */
/* Room member rows (legacy string ids + T7 member rows)                      */
/* -------------------------------------------------------------------------- */

/** Agent id (or legacy string id) for a room member row. */
export function roomMemberId(member: RoomMemberLike): string {
  if (typeof member === 'string') return member
  const role = (member.role ?? '').toLowerCase()
  if (role === 'boss' && !member.agentId) return member.id ?? 'boss'
  if (member.agentId) return member.agentId
  return member.id ?? ''
}

export function roomMemberRole(member: RoomMemberLike): string {
  return typeof member === 'string' ? '' : (member.role ?? '').toLowerCase()
}

export function roomMemberDisplayName(member: RoomMemberLike): string {
  return typeof member === 'string' ? '' : (member.displayName ?? '')
}

export function roomMemberIds(room: Pick<Room, 'members'> | undefined): string[] {
  return (room?.members ?? []).map(roomMemberId).filter(Boolean)
}

/* -------------------------------------------------------------------------- */
/* Room kind rules                                                            */
/* -------------------------------------------------------------------------- */

/**
 * Normalize a raw API room kind. Stage 4 v7 renamed direct→leader and
 * work→office; tolerate both spellings (and older `dm`/`*direct*` forms).
 */
export function normalizeRoomKind(raw: string): RoomKind {
  const kind = raw.toLowerCase()
  if (kind === 'boss' || kind === 'dm') return 'boss'
  if (kind.includes('direct') || kind === 'leader') return 'leader'
  if (kind === 'work' || kind === 'office') return 'office'
  return kind
}

function rawRoomKind(value: RoomKindInput): string {
  if (typeof value === 'string') return value.toLowerCase()
  return (value?.kind ?? '').toLowerCase()
}

/**
 * Category of a room (or raw room kind). Unknown kinds (meeting/acceptance/…)
 * return null so callers never silently list or route them.
 */
export function roomKindOf(value: RoomKindInput): RoomCategory | null {
  const kind = rawRoomKind(value)
  if (kind === 'leader' || kind === 'direct') return 'leader'
  if (kind === 'office' || kind === 'work') return 'office'
  if (kind === 'boss') return 'boss'
  return null
}

export function isLeaderRoomKind(value: RoomKindInput): boolean {
  return roomKindOf(value) === 'leader'
}

export function isTeamRoomKind(
  value: RoomKindInput,
  options: TeamRoomKindOptions = {},
): boolean {
  if (roomKindOf(value) === 'office') return true
  return options.includeLegacyTeam === true && rawRoomKind(value) === 'team'
}

export function isBossRoomKind(value: RoomKindInput): boolean {
  return roomKindOf(value) === 'boss'
}

/** Listed room type for the room list (`leader` room or `office` team room). */
export function listedRoomKind(value: RoomKindInput): ListedRoomKind | null {
  const category = roomKindOf(value)
  return category === 'leader' || category === 'office' ? category : null
}

export function isListedRoomKind(value: RoomKindInput): boolean {
  return listedRoomKind(value) !== null
}

/* -------------------------------------------------------------------------- */
/* Room ↔ Leader resolution                                                   */
/* -------------------------------------------------------------------------- */

export type ResolveRoomLeaderProfile = 'list' | 'route'

export interface ResolveRoomLeaderOptions {
  /**
   * Historical fallback orders, preserved per entry point:
   * - `list` (default, room list row): role=leader member → leaders scan for
   *   (directRoomId === room.id || member id) → room.agentId → loose member.
   * - `route` (leader page route): role=leader member → known room.agentId
   *   (present in leaders) → directRoomId match → member id match →
   *   rooms owned by the leader (`roomIdsByAgent`) → room.agentId.
   */
  profile?: ResolveRoomLeaderProfile
  /** Agent → owned room ids (`rooms.roomIdsByAgent`); used by the route profile. */
  roomIdsByAgent?: Readonly<Record<string, readonly string[]>>
}

function roleLeaderMemberId(room: RoomLeaderSource): string {
  for (const member of room.members ?? []) {
    if (roomMemberRole(member) === 'leader') {
      const id = roomMemberId(member)
      if (id) return id
    }
  }
  return ''
}

function looseMemberLeaderId(room: RoomLeaderSource): string {
  const firstMember = (room.members ?? []).find((member) => {
    const role = roomMemberRole(member)
    const id = roomMemberId(member)
    return role === 'leader' || (!role && id !== 'boss' && id !== 'cos')
  })
  return firstMember ? roomMemberId(firstMember) : ''
}

/**
 * Resolve the Leader agent id that owns a room.
 *
 * Callers differ in their historical fallback order; pass `profile` to keep
 * each entry point's exact result. `list` is the default (room-list rows).
 */
export function resolveRoomLeader(
  room: RoomLeaderSource | undefined,
  leaders: readonly RoomLeaderRef[],
  options: ResolveRoomLeaderOptions = {},
): string {
  if (!room) return ''
  const byRoleMember = roleLeaderMemberId(room)
  if (byRoleMember) return byRoleMember

  if (options.profile === 'route') {
    if (room.agentId && leaders.some((leader) => leader.id === room.agentId)) return room.agentId
    const byDirect = leaders.find((leader) => leader.directRoomId === room.id)
    if (byDirect) return byDirect.id
    const memberIds = roomMemberIds(room)
    const byMember = leaders.find((leader) => memberIds.includes(leader.id))
    if (byMember) return byMember.id
    const roomIdsByAgent = options.roomIdsByAgent ?? {}
    const byAgentRooms = leaders.find((leader) =>
      (roomIdsByAgent[leader.id] ?? []).includes(room.id),
    )
    if (byAgentRooms) return byAgentRooms.id
    return room.agentId ?? ''
  }

  const memberIds = roomMemberIds(room)
  const byRoom = leaders.find(
    (leader) => leader.directRoomId === room.id || memberIds.includes(leader.id),
  )
  if (byRoom) return byRoom.id
  if (room.agentId) return room.agentId
  return looseMemberLeaderId(room)
}

export interface DirectRoomOfLeaderOptions {
  /**
   * Fall back to `leader.directRoomId` when no matching room is loaded.
   * Default true (Leader workspace); the room-index map passes false.
   */
  allowLeaderFieldFallback?: boolean
}

/**
 * Direct (Leader) room id for a leader, searching the leader's loaded rooms
 * for a leader-kind room. Callers pass rooms already scoped to the leader
 * (`rooms.roomsOf(leaderId)`).
 */
export function directRoomOfLeader(
  rooms: readonly { id: string; kind?: string }[],
  leader: { directRoomId?: string } | null | undefined,
  options: DirectRoomOfLeaderOptions = {},
): string {
  if (!leader) return ''
  const direct = rooms.find((room) => isLeaderRoomKind(room))
  if (direct) return direct.id
  if (options.allowLeaderFieldFallback === false) return ''
  return leader.directRoomId ?? ''
}

/**
 * Resolve a direct-room id route segment back to its Leader id.
 *
 * First checks the page's agent → direct-room map (which might know a room the
 * leader view hasn't refreshed yet), then the leader views' `directRoomId`.
 * Returns null when the segment matches no known direct room.
 */
export function leaderIdForDirectRoom(
  directRoomIds: Readonly<Record<string, string>>,
  leaders: readonly RoomLeaderRef[],
  directRoomId: string,
): string | null {
  if (!directRoomId) return null
  for (const [leaderId, roomId] of Object.entries(directRoomIds)) {
    if (roomId === directRoomId) return leaderId
  }
  const match = leaders.find((leader) => leader.directRoomId === directRoomId)
  return match ? match.id : null
}
