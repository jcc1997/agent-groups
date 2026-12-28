import { describe, expect, it } from 'vitest'
import {
  directRoomOfLeader,
  isBossRoomKind,
  isLeaderRoomKind,
  isListedRoomKind,
  isTeamRoomKind,
  leaderIdForDirectRoom,
  listedRoomKind,
  normalizeRoomKind,
  resolveRoomLeader,
  roomKindOf,
  roomMemberDisplayName,
  roomMemberId,
  roomMemberIds,
  roomMemberRole,
} from '../../src/lib/roomIdentity'
import type { RoomKindInput, RoomLeaderRef, RoomLeaderSource } from '../../src/lib/roomIdentity'

function room(
  id: string,
  members: RoomLeaderSource['members'] = [],
  agentId?: string,
): RoomLeaderSource {
  return { id, members, ...(agentId !== undefined ? { agentId } : {}) }
}

describe('room kind classification', () => {
  const categories: Array<[string, RoomKindInput, ReturnType<typeof roomKindOf>]> = [
    ['leader room', { kind: 'leader' }, 'leader'],
    ['legacy direct room', { kind: 'direct' }, 'leader'],
    ['uppercase leader', { kind: 'LEADER' }, 'leader'],
    ['office team room', { kind: 'office' }, 'office'],
    ['legacy work team room', { kind: 'work' }, 'office'],
    ['uppercase office', { kind: 'OFFICE' }, 'office'],
    ['boss room', { kind: 'boss' }, 'boss'],
    ['raw leader string', 'leader', 'leader'],
    ['raw work string', 'work', 'office'],
    ['unknown room kind', { kind: 'meeting' }, null],
    ['empty kind', { kind: '' }, null],
    ['missing kind', { kind: undefined }, null],
    ['no room', undefined, null],
  ]

  it.each(categories)('classifies %s', (_label, input, expected) => {
    expect(roomKindOf(input)).toBe(expected)
  })

  const predicates: Array<
    [
      string,
      RoomKindInput,
      { leader: boolean; team: boolean; boss: boolean; listed: boolean },
    ]
  > = [
    ['leader', { kind: 'leader' }, { leader: true, team: false, boss: false, listed: true }],
    ['direct', { kind: 'direct' }, { leader: true, team: false, boss: false, listed: true }],
    ['office', { kind: 'office' }, { leader: false, team: true, boss: false, listed: true }],
    ['work', { kind: 'work' }, { leader: false, team: true, boss: false, listed: true }],
    ['boss', { kind: 'boss' }, { leader: false, team: false, boss: true, listed: false }],
    ['team', { kind: 'team' }, { leader: false, team: false, boss: false, listed: false }],
    ['meeting', { kind: 'meeting' }, { leader: false, team: false, boss: false, listed: false }],
  ]

  it.each(predicates)('classifies %s predicates', (_label, input, expected) => {
    expect(isLeaderRoomKind(input)).toBe(expected.leader)
    expect(isTeamRoomKind(input)).toBe(expected.team)
    expect(isBossRoomKind(input)).toBe(expected.boss)
    expect(isListedRoomKind(input)).toBe(expected.listed)
    expect(listedRoomKind(input)).toBe(
      expected.leader ? 'leader' : expected.team ? 'office' : null,
    )
  })

  it('treats legacy team kind as a team room only when requested', () => {
    expect(isTeamRoomKind({ kind: 'team' })).toBe(false)
    expect(isTeamRoomKind({ kind: 'team' }, { includeLegacyTeam: true })).toBe(true)
    expect(isTeamRoomKind({ kind: 'office' }, { includeLegacyTeam: true })).toBe(true)
    expect(isTeamRoomKind({ kind: 'leader' }, { includeLegacyTeam: true })).toBe(false)
  })

  const normalized: Array<[string, string]> = [
    ['boss', 'boss'],
    ['dm', 'boss'],
    ['direct', 'leader'],
    ['direct_room', 'leader'],
    ['leader', 'leader'],
    ['work', 'office'],
    ['office', 'office'],
    ['Office', 'office'],
    ['meeting', 'meeting'],
  ]

  it.each(normalized)('normalizes raw API kind %s to %s', (raw, expected) => {
    expect(normalizeRoomKind(raw)).toBe(expected)
  })
})

describe('room member helpers', () => {
  it('reads legacy string members and T7 member rows', () => {
    expect(roomMemberId('leader-1')).toBe('leader-1')
    expect(roomMemberId({ agentId: 'leader-1', id: 'row-1', role: 'leader' })).toBe('leader-1')
    expect(roomMemberId({ id: 'row-only' })).toBe('row-only')
    expect(roomMemberId({ id: 'boss-row', role: 'boss' })).toBe('boss-row')
    expect(roomMemberId({ role: 'boss' })).toBe('boss')
    expect(roomMemberRole({ agentId: 'a', role: 'Leader' })).toBe('leader')
    expect(roomMemberRole('leader-1')).toBe('')
    expect(roomMemberDisplayName({ agentId: 'a', displayName: '小周' })).toBe('小周')
    expect(roomMemberDisplayName('leader-1')).toBe('')
    expect(
      roomMemberIds({
        members: ['boss', { agentId: 'leader-1', role: 'leader' }, { agentId: '', id: 'row-2' }],
      }),
    ).toEqual(['boss', 'leader-1', 'row-2'])
    expect(roomMemberIds({ members: [] })).toEqual([])
  })
})

describe('resolveRoomLeader', () => {
  const leaders: RoomLeaderRef[] = [
    { id: 'leader-a', directRoomId: 'room-direct-a' },
    { id: 'leader-b', directRoomId: 'room-direct-b' },
  ]

  it('prefers a member row with role=leader in both profiles', () => {
    const source = room(
      'room-direct-a',
      [{ agentId: 'member-leader', role: 'leader' }, { agentId: 'niuma-1', role: 'niuma' }],
      'leader-b',
    )
    const withMemberLeader = [...leaders, { id: 'member-leader', directRoomId: 'room-other' }]
    expect(resolveRoomLeader(source, withMemberLeader)).toBe('member-leader')
    expect(resolveRoomLeader(source, withMemberLeader, { profile: 'route' })).toBe('member-leader')
  })

  it('list profile: matches leaders by directRoomId or membership in one scan', () => {
    expect(resolveRoomLeader(room('room-direct-a'), leaders)).toBe('leader-a')
    expect(resolveRoomLeader(room('room-1', ['leader-b']), leaders)).toBe('leader-b')
  })

  it('list profile: preserves the combined leaders scan order', () => {
    const ordered: RoomLeaderRef[] = [
      { id: 'member-first', directRoomId: 'room-other' },
      { id: 'direct-second', directRoomId: 'room-1' },
    ]
    expect(resolveRoomLeader(room('room-1', ['member-first']), ordered)).toBe('member-first')
  })

  it('list profile: falls back to room.agentId and then a loose member', () => {
    expect(resolveRoomLeader(room('room-x', ['someone'], 'agent-only'), leaders)).toBe('agent-only')
    expect(
      resolveRoomLeader(room('room-x', ['boss', 'cos', { agentId: 'niuma-1', role: 'niuma' }, 'loose-leader']), []),
    ).toBe('loose-leader')
    expect(resolveRoomLeader(room('room-x', ['boss', 'cos', { agentId: 'niuma-1', role: 'niuma' }]), [])).toBe('')
    expect(resolveRoomLeader(undefined, leaders)).toBe('')
  })

  it('route profile: prefers a known room.agentId before direct/member matches', () => {
    const source = room('room-direct-a', ['leader-b'], 'leader-b')
    expect(resolveRoomLeader(source, leaders)).toBe('leader-a')
    expect(resolveRoomLeader(source, leaders, { profile: 'route' })).toBe('leader-b')
  })

  it('route profile: skips an unknown room.agentId and matches direct before member', () => {
    const ordered: RoomLeaderRef[] = [
      { id: 'member-first', directRoomId: 'room-other' },
      { id: 'direct-second', directRoomId: 'room-1' },
    ]
    expect(resolveRoomLeader(room('room-1', ['member-first'], 'ghost'), ordered)).toBe('member-first')
    expect(resolveRoomLeader(room('room-1', ['member-first'], 'ghost'), ordered, { profile: 'route' })).toBe(
      'direct-second',
    )
  })

  it('route profile: member match, roomIdsByAgent match, then room.agentId', () => {
    expect(resolveRoomLeader(room('room-1', ['leader-b']), leaders, { profile: 'route' })).toBe('leader-b')
    expect(
      resolveRoomLeader(room('room-owned', [], 'ghost'), [{ id: 'cached-leader' }], {
        profile: 'route',
        roomIdsByAgent: { 'cached-leader': ['room-owned'] },
      }),
    ).toBe('cached-leader')
    expect(resolveRoomLeader(room('room-1', [], 'ghost'), leaders, { profile: 'route' })).toBe('ghost')
    expect(resolveRoomLeader(room('room-1'), leaders, { profile: 'route' })).toBe('')
    expect(resolveRoomLeader(undefined, leaders, { profile: 'route' })).toBe('')
  })
})

describe('direct room resolution', () => {
  it('finds the first leader/direct kind room and ignores other kinds', () => {
    const rooms = [
      { id: 'room-boss', kind: 'boss' },
      { id: 'room-office', kind: 'office' },
      { id: 'room-direct', kind: 'direct' },
      { id: 'room-leader', kind: 'leader' },
    ]
    expect(directRoomOfLeader(rooms, { directRoomId: 'field-room' })).toBe('room-direct')
    expect(directRoomOfLeader([{ id: 'room-leader', kind: 'leader' }], { directRoomId: 'field-room' })).toBe(
      'room-leader',
    )
  })

  it('falls back to leader.directRoomId unless field fallback is disabled', () => {
    const rooms = [
      { id: 'room-boss', kind: 'boss' },
      { id: 'room-office', kind: 'office' },
      { id: 'room-meeting', kind: 'meeting' },
    ]
    expect(directRoomOfLeader(rooms, { directRoomId: 'field-room' })).toBe('field-room')
    expect(
      directRoomOfLeader(rooms, { directRoomId: 'field-room' }, { allowLeaderFieldFallback: false }),
    ).toBe('')
    expect(directRoomOfLeader([], { directRoomId: undefined })).toBe('')
    expect(directRoomOfLeader([{ id: 'room-leader', kind: 'leader' }], undefined)).toBe('')
  })

  it('maps a direct-room route segment back to its leader id', () => {
    const mapped = { 'leader-map': 'room-map' }
    const leaderList: RoomLeaderRef[] = [{ id: 'leader-view', directRoomId: 'room-view' }]
    expect(leaderIdForDirectRoom(mapped, leaderList, 'room-map')).toBe('leader-map')
    expect(leaderIdForDirectRoom(mapped, leaderList, 'room-view')).toBe('leader-view')
    expect(leaderIdForDirectRoom(mapped, leaderList, 'room-unknown')).toBeNull()
    expect(leaderIdForDirectRoom(mapped, leaderList, '')).toBeNull()
  })
})
