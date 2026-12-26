import { routePath } from '../router'

export interface PlaybookSection {
  slug: PlaybookSectionSlug
  label: string
}

export type PlaybookSectionSlug = 'track' | 'frame' | 'brief' | 'handback' | 'rollup' | 'proposal'

export type PlaybookSectionMap = Record<PlaybookSectionSlug, string>

export interface ParsedPlaybook {
  /** Raw Markdown before the first `## <Term>` section (e.g. `# 记账本 Playbook`). */
  preamble: string
  sections: PlaybookSectionMap
}

export interface PlaybookPreambleParts {
  /** Leading `# 标题` heading, if any (kept in the stored Markdown, not shown twice). */
  title: string
  /** Remaining preamble Markdown, if any. */
  extra: string
}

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

function maxHeadingLevel(line: string): { level: number; text: string } | null {
  const match = /^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$/.exec(line)
  return match ? { level: match[1]!.length, text: match[2]!.trim() } : null
}

export function emptyPlaybookSections(): PlaybookSectionMap {
  const sections = {} as PlaybookSectionMap
  for (const section of PLAYBOOK_SECTIONS) sections[section.slug] = ''
  return sections
}

/**
 * Split stored Playbook Markdown into its preamble and the six canonical
 * sections. Recognises `# Track` / `## 轨道 / Track` style headings (level 1-2,
 * case-insensitive) outside fenced code blocks; unrecognised headings stay in
 * the current section (or the preamble) so no content is lost.
 */
export function parsePlaybookSections(content: string): ParsedPlaybook {
  const lines = (content ?? '').replace(/\r\n?/g, '\n').split('\n')
  const chunks: Record<PlaybookSectionSlug, string[]> = {
    track: [],
    frame: [],
    brief: [],
    handback: [],
    rollup: [],
    proposal: [],
  }
  const preambleChunks: string[] = []
  let current: PlaybookSectionSlug | '' = ''
  let buffer: string[] = []
  let fence: string | null = null
  const flush = (): void => {
    const text = buffer.join('\n').trim()
    buffer = []
    if (!text) return
    if (current) chunks[current].push(text)
    else preambleChunks.push(text)
  }
  for (const line of lines) {
    const fenceMatch = /^\s{0,3}(`{3,}|~{3,})/.exec(line)
    if (fenceMatch) {
      const marker = fenceMatch[1]![0]!
      if (fence === null) fence = marker
      else if (fence === marker) fence = null
    }
    if (fence === null && !fenceMatch) {
      const heading = maxHeadingLevel(line)
      if (heading && heading.level <= 2) {
        const slug = playbookSectionSlug(heading.text)
        if (slug) {
          // A repeated section heading continues the same slot without losing text.
          flush()
          current = slug
          continue
        }
      }
    }
    buffer.push(line)
  }
  flush()
  const sections = emptyPlaybookSections()
  for (const section of PLAYBOOK_SECTIONS) {
    sections[section.slug] = chunks[section.slug].join('\n\n')
  }
  return { preamble: preambleChunks.join('\n\n'), sections }
}

/**
 * Write the six sections back as canonical Playbook Markdown (`## Track`,
 * `## Frame`, ... in fixed order), keeping any preamble (title / intro) intact.
 */
export function serializePlaybookSections(sections: PlaybookSectionMap, preamble = ''): string {
  const blocks: string[] = []
  const head = (preamble ?? '').trim()
  if (head) blocks.push(head)
  for (const section of PLAYBOOK_SECTIONS) {
    const body = (sections[section.slug] ?? '').trim()
    if (!body) continue
    blocks.push(`## ${section.label}\n\n${body}`)
  }
  return blocks.length ? `${blocks.join('\n\n')}\n` : ''
}

/** Separate a leading `# 标题` from the rest of the preamble for display. */
export function splitPlaybookPreamble(preamble: string): PlaybookPreambleParts {
  const lines = (preamble ?? '').replace(/\r\n?/g, '\n').split('\n')
  let index = 0
  while (index < lines.length && !lines[index]!.trim()) index += 1
  const match = /^\s{0,3}#{1,2}\s+(.+?)\s*#*\s*$/.exec(lines[index] ?? '')
  if (!match) return { title: '', extra: (preamble ?? '').trim() }
  return {
    title: match[1]!.trim(),
    extra: lines.slice(index + 1).join('\n').trim(),
  }
}

/** Extract Track items from the `## Track` section (case-insensitive heading variants). */
export function parsePlaybookTracks(content: string, projectId = ''): PlaybookTrack[] {
  const { sections } = parsePlaybookSections(content)
  const items: PlaybookTrack[] = []
  const seen = new Set<string>()
  for (const line of sections.track.split('\n')) {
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
