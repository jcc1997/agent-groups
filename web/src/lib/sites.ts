import type { AgentSite } from '../api/types'
import type { SiteEntry } from '../types'

/**
 * site === currentRoomId. One active room per agent, always present.
 *
 * Labels come from the real hub `GET /sites` rows (room id + kind + optional
 * title): `siteLabelForSite()` / `buildSiteEntriesFromApi()` so the topbar and
 * panel share one label function.
 */
export const BOSS_SITE = 'boss'

export function leaderSiteId(leaderId: string): string {
  return `leader:${leaderId}`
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
 * Boss and cos share a site with the boss's actual room, so their rows
 * (agentId `boss` / `cos`) can sit in a leader room. Resolving by the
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
  // Leader rows (own leader room): the row's agent is the leader. Never use
  // this for a boss/cos row or an office room.
  if (own && (site.role === 'leader' || own.role === 'leader') && kind !== 'office') return own
  const candidates = leaders.filter(
    (item) => item.role !== 'niuma' && item.role !== 'cos' && item.name?.trim(),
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
 * "boss room": boss and cos follow the boss's current room (leader / office /
 * boss). The room title and the real leader list are the fallbacks for rows
 * that are not themselves a leader (boss/cos).
 */
export function siteLabelForSite(
  site: Pick<AgentSite, 'agentId' | 'role' | 'room'>,
  leaders: LeaderLike[] = [],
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

  // Legacy / unknown kind: only now may a bare boss role mean "boss room".
  if (site.role === 'boss' && !title) return 'boss room'
  return title || roomId || site.agentId || '—'
}

/**
 * Build panel entries from the real `GET /sites` payload.
 * Order: boss → cos → leaders → niuma (SitePanel filters out boss/niuma).
 * `site` is the human label, never the opaque room id.
 */
export function buildSiteEntriesFromApi(
  sites: AgentSite[],
  opts: {
    leaders?: LeaderLike[]
    cosName?: string
    cosStatus?: string
    onlineFor?: (agentId: string) => boolean | undefined
  } = {},
): SiteEntry[] {
  const leaders = opts.leaders ?? []
  const roleOrder: Record<string, number> = { boss: 0, cos: 1, leader: 2, niuma: 3 }
  const sorted = [...sites].sort((a, b) => {
    const ra = roleOrder[(a.role ?? '').toLowerCase()] ?? 9
    const rb = roleOrder[(b.role ?? '').toLowerCase()] ?? 9
    return ra - rb
  })
  const entries: SiteEntry[] = []
  for (const site of sorted) {
    const role = (site.role ?? '').toLowerCase()
    if (role !== 'boss' && role !== 'cos' && role !== 'leader' && role !== 'niuma') continue
    const name =
      role === 'boss'
        ? '你'
        : role === 'cos'
          ? (opts.cosName || site.displayName || 'CoS')
          : (site.displayName || site.agentId)
    const roleLabel =
      role === 'boss'
        ? 'Boss'
        : role === 'cos'
          ? 'CoS'
          : role === 'leader'
            ? 'Leader'
            : 'Niuma'
    entries.push({
      id: site.agentId,
      name,
      role,
      roleLabel,
      site: siteLabelForSite(site, leaders),
      online:
        opts.onlineFor?.(site.agentId) ??
        (role === 'cos' && opts.cosStatus ? opts.cosStatus !== 'stopped' && opts.cosStatus !== 'stalled' : true),
      seed: role === 'cos' ? 'cos' : site.agentId,
      currentRoomId: site.currentRoomId,
    })
  }
  return entries
}
