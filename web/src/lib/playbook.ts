import { routePath } from '../router'

export interface PlaybookSection {
  slug: PlaybookSectionSlug
  label: string
}

export type PlaybookSectionSlug = 'track' | 'frame' | 'brief' | 'handback' | 'rollup' | 'proposal'

/** Fixed TOC order (PRD 6.2 Playbook). */
export const PLAYBOOK_SECTIONS: readonly PlaybookSection[] = [
  { slug: 'track', label: 'Track' },
  { slug: 'frame', label: 'Frame' },
  { slug: 'brief', label: 'Brief' },
  { slug: 'handback', label: 'Handback' },
  { slug: 'rollup', label: 'Rollup' },
  { slug: 'proposal', label: 'Proposal' },
] as const

export interface PlaybookTrack {
  name: string
  responsibility: string
  href: string
}

/** Match a heading's text against the six English section names (case-insensitive). */
export function playbookSectionSlug(text: string): PlaybookSectionSlug | '' {
  const lower = (text ?? '').toLowerCase()
  for (const section of PLAYBOOK_SECTIONS) {
    const pattern = new RegExp(`(^|[^a-z])${section.slug}([^a-z]|$)`)
    if (pattern.test(lower)) return section.slug
  }
  return ''
}

/** Parse one `- 名称：负责什么` Track line; placeholders and malformed lines return null. */
export function parseTrackLine(line: string): { name: string; responsibility: string } | null {
  const trimmed = (line ?? '').trim().replace(/^[-*+]\s+/, '')
  if (!trimmed || trimmed.includes('负责什么')) return null
  const match = /^(.+?)\s*[:：]\s*(.+?)\s*$/.exec(trimmed)
  if (!match) return null
  const name = match[1]!.trim()
  const responsibility = match[2]!.trim()
  if (!name || !responsibility) return null
  if (name === '名称' && responsibility.includes('负责什么')) return null
  return { name, responsibility }
}

function headingText(line: string): string | null {
  const match = /^\s{0,3}#{1,6}\s+(.+?)\s*#*\s*$/.exec(line)
  return match ? match[1]!.trim() : null
}

/** Extract Track items from the `## Track` section (case-insensitive heading variants). */
export function parsePlaybookTracks(content: string, projectId = ''): PlaybookTrack[] {
  const lines = (content ?? '').replace(/\r\n?/g, '\n').split('\n')
  const items: PlaybookTrack[] = []
  const seen = new Set<string>()
  let inTrack = false
  for (const line of lines) {
    const title = headingText(line)
    if (title !== null) {
      const slug = playbookSectionSlug(title)
      if (slug === 'track') {
        inTrack = true
        continue
      }
      if (inTrack) break
      continue
    }
    if (!inTrack) continue
    if (!/^\s{0,3}[-*+]\s+/.test(line)) continue
    const parsed = parseTrackLine(line)
    if (!parsed) continue
    const key = parsed.name.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    items.push({
      ...parsed,
      href: projectId ? playbookTrackHref(projectId, parsed.name) : `?track=${encodeURIComponent(parsed.name)}`,
    })
  }
  return items
}

/** `/projects/{projectId}/issues?track=<encoded name>` (T6b reads the URL track filter). */
export function playbookTrackHref(projectId: string, name: string): string {
  const base = routePath({ name: 'project', projectId })
  return `${base}?track=${encodeURIComponent(name)}`
}

export function playbookTracksFor(projectId: string, content: string): PlaybookTrack[] {
  return parsePlaybookTracks(content, projectId)
}
