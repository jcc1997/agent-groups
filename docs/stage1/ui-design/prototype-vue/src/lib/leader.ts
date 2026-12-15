import type { Leader, RoomKind } from '../types'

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
  const latest = leader.messages[leader.messages.length - 1]
  if (latest?.card?.kind === 'meeting_request') return '会议请求'
  if (latest?.card?.kind === 'notice') return '知会'
  if (latest?.card?.kind === 'approval') return '审批'
  if (leader.pending?.type === 'acceptance') return '验收请求'
  if (leader.pending?.type === 'meeting') return '会议请求'
  return ''
}

export function leaderSummary(leader: Leader): string {
  const latest = leader.messages[leader.messages.length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  return latest.text || (latest.card?.kind === 'approval' ? latest.card.title : latest.card?.kind === 'notice' ? latest.card.text : '')
}

export interface LeaderOpenCard {
  id: string
  label: string
  text: string
}

/** All unresolved special-message cards in the leader's room, newest first. */
export function leaderOpenCards(leader: Leader): LeaderOpenCard[] {
  const cards: LeaderOpenCard[] = []
  for (const message of leader.messages) {
    if (message.card?.kind === 'meeting_request' && message.card.status === 'pending') {
      cards.push({ id: message.card.id, label: '会议请求', text: message.card.title })
    }
    if (message.card?.kind === 'approval' && message.card.status === 'pending') {
      cards.push({ id: message.card.id, label: '审批', text: message.card.title })
    }
  }
  if (leader.pending?.type === 'acceptance') {
    cards.push({ id: `acceptance-${leader.id}`, label: '验收请求', text: leader.pending.title })
  }
  if (leader.pending?.type === 'meeting' && !cards.some((card) => card.label === '会议请求')) {
    cards.push({ id: `meeting-${leader.id}`, label: '会议请求', text: leader.pending.title })
  }
  return cards.reverse()
}

/** The last line shown when no card needs attention. */
export function leaderLastMessage(leader: Leader): string {
  const latest = leader.messages[leader.messages.length - 1]
  if (!latest) return leader.pending?.summary || '还没有消息'
  const text = (latest.text || '').trim()
  if (text) return text
  if (latest.card?.kind === 'approval') return latest.card.title
  if (latest.card?.kind === 'notice') return latest.card.text
  return ''
}
