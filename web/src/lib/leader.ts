import type { Leader, MessageView } from '../types'

/**
 * Shared leader list / room view helpers (prototype contracts, adapted to the
 * real `Leader` view-model: `lastMessage` and `unreadCount` come from
 * GET /agents; `messages` stays the fallback shape).
 *
 * `presence` is the compact status icon shown in rows and room headers:
 * stopped covers stalled/stopped/error/offline; starting counts as working.
 */

export type LeaderPresence = 'idle' | 'working' | 'stopped'

export const LEADER_PRESENCE_LABEL: Record<LeaderPresence, string> = {
  idle: '空闲',
  working: '工作中',
  stopped: '已停止',
}

export const LEADER_PRESENCE_ICON: Record<LeaderPresence, string> = {
  idle: 'status-idle',
  working: 'status-working',
  stopped: 'status-stopped',
}

export function leaderPresence(status: Leader['status'] | undefined): LeaderPresence {
  if (status === 'busy' || status === 'starting' || status === 'unreplied') return 'working'
  if (status === 'stalled' || status === 'stopped' || status === 'error' || status === 'offline') return 'stopped'
  return 'idle'
}

export function leaderPresenceLabel(presence: LeaderPresence): string {
  return LEADER_PRESENCE_LABEL[presence]
}

export function hasUnreadMessage(leader: Leader): boolean {
  if (typeof leader.unreadCount === 'number') return leader.unreadCount > 0
  if (leader.unread) return true
  return leader.messages.some((message) => message.unread)
}

/** The last line shown in the leader row. */
export function leaderLastMessage(leader: Leader): string {
  const direct = (leader.lastMessage ?? '').trim()
  if (direct) return direct
  const list = leader.messages ?? []
  const latest = list[list.length - 1]
  return (latest?.text ?? '').trim() || '还没有消息'
}

/** Latest line for the cos pin (boss room last message). */
export function lastLineOfMessages(messages: MessageView[]): string {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const message = messages[i]
    if (message.text?.trim()) return message.text.trim()
  }
  return ''
}
