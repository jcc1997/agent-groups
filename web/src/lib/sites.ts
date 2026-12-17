import type { AgentSite } from '../api/types'
import type { Leader, Meeting, SiteEntry } from '../types'

/**
 * site === currentRoomId. One active room per agent, always present.
 *
 * The `leader:<id>` / `meeting:<id>` / `acceptance:<id>` ids below are the
 * prototype's display placeholders; the real hub exposes opaque room ids via
 * `GET /sites`. Both `siteLabel()` (prototype-shaped) and
 * `siteLabelForSite()` / `buildSiteEntriesFromApi()` (real `/sites` rows) live
 * here so the topbar, panel and room headers share one label function.
 */
export const BOSS_SITE = 'boss'

export function leaderSiteId(leaderId: string): string {
  return `leader:${leaderId}`
}

export function meetingSiteId(meetingId: string): string {
  return `meeting:${meetingId}`
}

export function acceptanceSiteId(leaderId: string): string {
  return `acceptance:${leaderId}`
}

export function officeSiteId(leaderId: string): string {
  return `office:${leaderId}`
}

type LeaderLike = {
  id: string
  name?: string
  role?: string
  /** The leader's own leader-room id (when the caller knows it). */
  roomId?: string
  directRoomId?: string
  /** For niuma rows: their leader's agent id (office room → leader name). */
  leaderId?: string
}
type MeetingLike = { id: string; title?: string; roomId?: string }

/** Human-facing `site: xxx` text shared by the topbar, panel and room headers. */
export function siteLabel(siteId: string, leaders: LeaderLike[], meetings: MeetingLike[]): string {
  if (!siteId || siteId === BOSS_SITE || siteId === 'boss') return 'boss room'
  const [kind, id = ''] = siteId.split(':')
  if (kind === 'leader') {
    const leader = leaders.find((item) => item.id === id)
    return `${leader?.name ?? id} room`
  }
  if (kind === 'office') {
    const leader = leaders.find((item) => item.id === id)
    return `${leader?.name ?? id} office room`
  }
  if (kind === 'meeting') {
    const meeting = meetings.find((item) => item.id === id)
    return `meeting room · ${meeting?.title ?? id}`
  }
  if (kind === 'acceptance') {
    const leader = leaders.find((item) => item.id === id)
    return `acceptance room · ${leader?.name ?? id}`
  }
  return siteId
}

/** "Brave Alice 直聊" → "Brave Alice"; "Brave Alice 的办公室" → "Brave Alice". */
function leaderNameFromRoomTitle(title: string | undefined): string {
  const value = (title ?? '').trim()
  if (!value) return ''
  const withoutRoom = value.replace(/\s*(?:的)?(?:直聊|房间|room)\s*$/iu, '').trim()
  return withoutRoom.replace(/\s*的办公室\s*$/u, '').trim() || value
}

/**
 * Resolve which leader owns a `/sites` room.
 *
 * Boss and secretary share a site with the boss's actual room, so their rows
 * (agentId `boss` / `secretary`) can sit in a leader room. Resolving by the
 * row's own agentId therefore fails for them: map the room itself (leader
 * room id from the agents list, then the `${leaderName} 直聊` room title).
 */
function leaderForRoom(
  site: Pick<AgentSite, 'agentId' | 'role' | 'room'>,
  leaders: LeaderLike[],
): LeaderLike | undefined {
  const kind = (site.room?.kind ?? '').toLowerCase()
  const roomId = site.room?.id ?? ''
  const title = site.room?.title?.trim() ?? ''
  const own = leaders.find((item) => item.id === site.agentId)
  // Leader rows (own leader room / acceptance room): the row's agent is the
  // leader. Never use this for a boss/secretary row or an office room.
  if (own && (site.role === 'leader' || own.role === 'leader') && kind !== 'office') return own
  const candidates = leaders.filter(
    (item) => item.role !== 'niuma' && item.role !== 'secretary' && item.name?.trim(),
  )
  // 1) Server-side room linkage: a leader's roomId/directRoomId is its leader room.
  if (roomId) {
    const byRoom = candidates.find((item) => item.roomId === roomId || item.directRoomId === roomId)
    if (byRoom) return byRoom
  }
  // 2) Title linkage: the hub titles leader rooms `${leaderName} 直聊`.
  if (title && kind === 'leader') {
    const byTitle = [...candidates]
      .filter((item) => {
        const name = item.name!.trim()
        return title === name || title.startsWith(`${name} `) || title.includes(name)
      })
      .sort((a, b) => (b.name?.trim().length ?? 0) - (a.name?.trim().length ?? 0))
    if (byTitle[0]) return byTitle[0]
  }
  return undefined
}

/**
 * Label for one real `GET /sites` row (room id + kind + optional title).
 *
 * `site.room.kind` is authoritative. `role === 'boss'` must NOT force
 * "boss room": boss and secretary follow the boss's current room (leader /
 * meeting / acceptance / boss). The room title and the real leader list are
 * the fallbacks for rows that are not themselves a leader (boss/secretary).
 */
export function siteLabelForSite(
  site: Pick<AgentSite, 'agentId' | 'role' | 'room'>,
  leaders: LeaderLike[] = [],
  meetings: MeetingLike[] = [],
): string {
  const kind = (site.room?.kind ?? '').toLowerCase()
  const title = site.room?.title?.trim() ?? ''
  const roomId = site.room?.id ?? ''

  if (kind === 'boss') return 'boss room'

  if (kind === 'leader') {
    const leader = leaderForRoom(site, leaders)
    const name =
      leader?.name?.trim() ||
      leaderNameFromRoomTitle(title) ||
      (site.role === 'leader' ? site.agentId : '') ||
      'leader'
    return `${name} room`
  }

  if (kind === 'office') {
    const self = leaders.find((item) => item.id === site.agentId)
    const owner =
      (self?.leaderId ? leaders.find((item) => item.id === self.leaderId) : undefined) ??
      (self && self.role !== 'niuma' ? self : undefined)
    const name =
      owner?.name?.trim() ||
      leaderNameFromRoomTitle(title) ||
      self?.name?.trim() ||
      title ||
      site.agentId ||
      'leader'
    return `${name} office room`
  }

  if (kind === 'meeting') {
    const meeting = meetings.find(
      (item) => (item.roomId && item.roomId === roomId) || item.id === roomId,
    )
    return `meeting room · ${meeting?.title || title || roomId || ''}`
  }

  if (kind === 'acceptance') {
    // A leader's own acceptance room is labelled by the leader name; boss and
    // secretary rows fall back to the requirement title (`验收：<title>`).
    const leader =
      site.role === 'leader' ? leaders.find((item) => item.id === site.agentId) : undefined
    const cleanTitle = title.replace(/^验收\s*[：:]\s*/u, '').trim()
    return `acceptance room · ${leader?.name?.trim() || cleanTitle || title || site.agentId}`
  }

  // Legacy / unknown kind: only now may a bare boss role mean "boss room".
  if (site.role === 'boss' && !title) return 'boss room'
  return title || roomId || site.agentId || '—'
}

export function buildSiteEntries(opts: {
  bossSite: string
  leaderSites: Record<string, string>
  leaders: Leader[]
  meetings: Meeting[]
  niuma: { id: string; name: string; leaderId: string; role: string; status?: string }[]
  secretaryName?: string
  secretaryOnline?: boolean
}): SiteEntry[] {
  const { bossSite, leaderSites, leaders, meetings, niuma } = opts
  const entries: SiteEntry[] = [
    {
      id: 'boss', name: '你', role: 'boss', roleLabel: 'Boss',
      site: siteLabel(bossSite, leaders, meetings), online: true, seed: '你',
    },
    {
      id: 'secretary', name: opts.secretaryName ?? 'Secretary', role: 'secretary', roleLabel: 'Secretary',
      site: siteLabel(bossSite, leaders, meetings), online: opts.secretaryOnline ?? true, seed: 'secretary',
    },
  ]
  for (const leader of leaders) {
    entries.push({
      id: leader.id,
      name: leader.name,
      role: 'leader',
      roleLabel: 'Leader',
      site: siteLabel(leaderSites[leader.id] ?? leaderSiteId(leader.id), leaders, meetings),
      online: leader.status !== 'stalled',
      seed: leader.id,
    })
  }
  for (const member of niuma) {
    entries.push({
      id: member.id,
      name: member.name,
      role: 'niuma',
      roleLabel: `Niuma · ${member.role}`,
      site: siteLabel(officeSiteId(member.leaderId), leaders, meetings),
      online: member.status !== 'stalled' && member.status !== 'sleeping',
      seed: member.id,
    })
  }
  return entries
}

/**
 * Build panel entries from the real `GET /sites` payload.
 * Order: boss → secretary → leaders → niuma (SitePanel filters out boss/niuma).
 * `site` is the human label, never the opaque room id.
 */
export function buildSiteEntriesFromApi(
  sites: AgentSite[],
  opts: {
    leaders?: LeaderLike[]
    meetings?: MeetingLike[]
    secretaryName?: string
    secretaryStatus?: string
    onlineFor?: (agentId: string) => boolean | undefined
  } = {},
): SiteEntry[] {
  const leaders = opts.leaders ?? []
  const meetings = opts.meetings ?? []
  const roleOrder: Record<string, number> = { boss: 0, secretary: 1, leader: 2, niuma: 3 }
  const sorted = [...sites].sort((a, b) => {
    const ra = roleOrder[(a.role ?? '').toLowerCase()] ?? 9
    const rb = roleOrder[(b.role ?? '').toLowerCase()] ?? 9
    return ra - rb
  })
  const entries: SiteEntry[] = []
  for (const site of sorted) {
    const role = (site.role ?? '').toLowerCase()
    if (role !== 'boss' && role !== 'secretary' && role !== 'leader' && role !== 'niuma') continue
    const name =
      role === 'boss'
        ? '你'
        : role === 'secretary'
          ? (opts.secretaryName || site.displayName || 'Secretary')
          : (site.displayName || site.agentId)
    const roleLabel =
      role === 'boss'
        ? 'Boss'
        : role === 'secretary'
          ? 'Secretary'
          : role === 'leader'
            ? 'Leader'
            : 'Niuma'
    entries.push({
      id: site.agentId,
      name,
      role,
      roleLabel,
      site: siteLabelForSite(site, leaders, meetings),
      online:
        opts.onlineFor?.(site.agentId) ??
        (role === 'secretary' && opts.secretaryStatus ? opts.secretaryStatus !== 'stopped' && opts.secretaryStatus !== 'stalled' : true),
      seed: role === 'secretary' ? 'secretary' : site.agentId,
      currentRoomId: site.currentRoomId,
    })
  }
  return entries
}
