import type { Leader, Message, RoomKind } from '../types'

/**
 * Shared leader list / room view helpers (prototype contracts, adapted to the
 * real `Leader` view-model: `lastMessage` / `lastMessageKind` / `lastCard` /
 * `unreadCount` come from GET /agents; `messages` stays the fallback shape).
 *
 * `presence` is the compact status icon shown in rows and room headers:
 * meeting is derived from site (starts with `meeting:`), never from a request
 * card; stopped covers stalled/stopped/error/offline; starting counts as working.
 */

export type LeaderPresence = 'idle' | 'working' | 'meeting' | 'stopped'

export const LEADER_PRESENCE_LABEL: Record<LeaderPresence, string> = {
  idle: '空闲',
  working: '工作中',
  meeting: '会议中',
  stopped: '已停止',
}

export const LEADER_PRESENCE_ICON: Record<LeaderPresence, string> = {
  idle: 'status-idle',
  working: 'status-working',
  meeting: 'status-meeting',
  stopped: 'status-stopped',
}

export function leaderPresence(status: Leader['status'] | undefined, site?: string): LeaderPresence {
  if (site?.startsWith('meeting:')) return 'meeting'
  if (status === 'busy' || status === 'starting' || status === 'unreplied') return 'working'
  if (status === 'stalled' || status === 'stopped' || status === 'error' || status === 'offline') return 'stopped'
  return 'idle'
}

export function leaderPresenceLabel(presence: LeaderPresence): string {
  return LEADER_PRESENCE_LABEL[presence]
}

export function roomLabel(room: RoomKind): string {
  return room === 'acceptance' ? '验收' : 'Leader 房间'
}

/**
 * Rooms a leader exposes inside the Leader workspace (meetings are global).
 * Acceptance rooms are legacy-only: the Boss works from `/acceptances`, so
 * the Leader workspace exposes a single direct room and no acceptance tab.
 */
export function roomsForLeader(_leader: Leader): RoomKind[] {
  return ['direct']
}

export function hasUnreadMessage(leader: Leader): boolean {
  if (typeof leader.unreadCount === 'number') return leader.unreadCount > 0
  if (leader.unread) return true
  return leader.messages.some((message) => message.unread)
}

const CARD_TAGS: Record<string, string> = {
  meeting_request: '会议请求',
  notice: '知会',
  approval: '审批',
  acceptance: '验收请求',
  approval_request: '审批',
}

/** Label on the latest-message line; only card messages get one. */
export function leaderLatestTag(leader: Leader): string {
  if (leader.lastCard?.kind) return CARD_TAGS[leader.lastCard.kind] ?? ''
  if (leader.lastMessageKind) return CARD_TAGS[leader.lastMessageKind] ?? ''
  if (leader.acceptance) return '验收请求'
  const latest = allLeaderMessages(leader)[allLeaderMessages(leader).length - 1]
  if (latest?.card?.kind) return CARD_TAGS[latest.card.kind] ?? ''
  return ''
}

function allLeaderMessages(leader: Leader): Message[] {
  return leader.messages ?? []
}

export function leaderSummary(leader: Leader): string {
  const list = allLeaderMessages(leader)
  const latest = list[list.length - 1]
  if (!latest) return leader.acceptance?.summary || leader.lastMessage || '还没有消息'
  return latest.text || latest.card?.title || ''
}

/** The last line shown in the leader row (card → title/notice text). */
export function leaderLastMessage(leader: Leader): string {
  const card = leader.lastCard
  if (card) {
    if (card.kind === 'notice') return card.text || leader.lastMessage || ''
    return card.title || leader.lastMessage || ''
  }
  const direct = (leader.lastMessage ?? '').trim()
  if (direct) return direct
  const list = allLeaderMessages(leader)
  const latest = list[list.length - 1]
  if (!latest) return leader.acceptance?.summary || '还没有消息'
  if (latest.card) {
    if (latest.card.kind === 'notice') return latest.card.text
    return latest.card.title || latest.text || ''
  }
  return (latest.text || '').trim() || '还没有消息'
}

/** Latest line for the secretary pin (boss room last message). */
export function lastLineOfMessages(messages: Message[]): string {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const message = messages[i]
    if (message.text?.trim()) return message.text.trim()
    if (message.card) {
      if (message.card.kind === 'notice') return message.card.text
      return message.card.title || ''
    }
  }
  return ''
}
