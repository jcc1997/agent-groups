import type { Leader, RoomKind } from '../types'

/** Shared leader list/room view helpers used by both shells. */

export function leaderStatusLabel(status: Leader['status']): string {
  return status === 'busy' ? '忙碌' : status === 'idle' ? '空闲' : status === 'stalled' ? '停滞' : '离线'
}

/** Compact presence shown in the leader row / room header. */
export type LeaderPresence = 'idle' | 'working'

/**
 * Presence is the agent's actual activity, not the pending-room type.
 * "meeting" belongs to the attention tag (会议), not to agent status; keeping it
 * in both places produced duplicate "会议 meeting" rows.
 */
export function leaderPresence(leader: Leader): LeaderPresence {
  return leader.status === 'busy' ? 'working' : 'idle'
}

export function roomLabel(room: RoomKind): string {
  return room === 'direct' ? '直聊' : room === 'meeting' ? '会议' : '验收'
}

/** Rooms a leader currently exposes: direct chat plus any pending room. */
export function roomsForLeader(leader: Leader): RoomKind[] {
  const rooms: RoomKind[] = ['direct']
  if (leader.pending?.type === 'meeting') rooms.push('meeting')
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

/** Attention tag shown on a leader row: pending room first, then cards. */
export function leaderTag(leader: Leader): string {
  if (leader.pending) return leader.pending.type === 'meeting' ? '会议' : '验收'
  if (hasPendingApproval(leader)) return '审批'
  if (hasUnreadNotice(leader)) return '知会'
  return ''
}

export function leaderTagAlert(leader: Leader): boolean {
  return hasPendingApproval(leader) || hasUnreadNotice(leader)
}

export function leaderSummary(leader: Leader): string {
  const latest = leader.messages[leader.messages.length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  return latest.text || (latest.card?.kind === 'approval' ? latest.card.title : latest.card?.kind === 'notice' ? latest.card.text : '')
}

/** The last line shown in the leader list: latest chat message, truncated by CSS. */
export function leaderLastMessage(leader: Leader): string {
  const latest = leader.messages[leader.messages.length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  const text = (latest.text || '').trim()
  if (text) return text
  if (latest.card?.kind === 'approval') return latest.card.title
  if (latest.card?.kind === 'notice') return latest.card.text
  return ''
}
