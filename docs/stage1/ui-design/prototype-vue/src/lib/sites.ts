import type { Leader, Meeting, SiteEntry } from '../types'
import type { NiumaMember } from './skills'

/** site === currentRoomId. One active room per agent, always present. */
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

/** Human-facing `site: xxx` text shared by the topbar, panel and room headers. */
export function siteLabel(siteId: string, leaders: Leader[], meetings: Meeting[]): string {
  if (!siteId || siteId === BOSS_SITE) return 'boss room'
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

export function buildSiteEntries(opts: {
  bossSite: string
  leaderSites: Record<string, string>
  leaders: Leader[]
  meetings: Meeting[]
  niuma: NiumaMember[]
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
      id: 'secretary', name: opts.secretaryName ?? 'Secretary', role: 'secretary', roleLabel: '幕僚长',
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
