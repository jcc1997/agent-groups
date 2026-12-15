import type { Leader, Message, RoomKind } from '../types'
import { leaderRoomStore } from './leaderRoomStore'

/** Shared leader list/room view helpers used by both shells. */

export function leaderStatusLabel(status: Leader['status']): string {
  return status === 'busy' ? '忙碌' : status === 'idle' ? '空闲' : status === 'stalled' ? '停滞' : '离线'
}

/** Compact presence shown in the leader row / room header. */
export type LeaderPresence = 'idle' | 'working' | 'meeting' | 'stopped'

/**
 * Presence is the agent's actual location/activity. `meeting` means the leader
 * is really in an open meeting room (site starts with `meeting:`), not just
 * that a meeting request card exists.
 */
export function leaderPresence(leader: Leader, site?: string): LeaderPresence {
  if (site?.startsWith('meeting:')) return 'meeting'
  if (leader.status === 'stalled') return 'stopped'
  return leader.status === 'busy' ? 'working' : 'idle'
}

export function roomLabel(room: RoomKind): string {
  return room === 'direct' ? 'Leader 房间' : '验收'
}

/**
 * Rooms a leader currently exposes inside the Leader workspace.
 * Meetings are global now (会议 space), never nested under a leader.
 */
export function roomsForLeader(leader: Leader): RoomKind[] {
  const rooms: RoomKind[] = ['direct']
  if (leader.pending?.type === 'acceptance') rooms.push('acceptance')
  return rooms
}

export function hasUnreadMessage(leader: Leader): boolean {
  return leader.messages.some((message) => message.unread)
}

function hasPendingApproval(leader: Leader): boolean {
  return leader.messages.some((message) => message.card?.kind === 'approval' && message.card.status === 'pending')
}

function hasUnreadNotice(leader: Leader): boolean {
  return leader.messages.some((message) => message.card?.kind === 'notice' && message.unread)
}

/** Label on the latest-message line; only special chat cards/requests get one. */
export function leaderLatestTag(leader: Leader): string {
  const list = allLeaderMessages(leader)
  const latest = list[list.length - 1]
  if (latest?.card?.kind === 'meeting_request') return '会议请求'
  if (latest?.card?.kind === 'notice') return '知会'
  if (latest?.card?.kind === 'approval') return '审批'
  if (leader.pending?.type === 'acceptance') return '验收请求'
  if (leader.pending?.type === 'meeting') return '会议请求'
  return ''
}

function allLeaderMessages(leader: Leader): Message[] {
  return [...leader.messages, ...(leaderRoomStore.extraMessages[leader.id] || [])]
}

export function leaderSummary(leader: Leader): string {
  const latest = allLeaderMessages(leader)[allLeaderMessages(leader).length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  return latest.text || (latest.card?.kind === 'approval' ? latest.card.title : latest.card?.kind === 'notice' ? latest.card.text : '')
}

/** The last line shown when no card needs attention. */
export function leaderLastMessage(leader: Leader): string {
  const list = allLeaderMessages(leader)
  const latest = list[list.length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  if (latest.card) {
    if (latest.card.kind === 'notice') return latest.card.text
    return latest.card.title || latest.text || ''
  }
  return (latest.text || '').trim() || ''
}
