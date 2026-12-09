/**
 * Per leader + room composer drafts, persisted across route changes and
 * refreshes (Stage 1 leaders.md: 草稿按 leader + 房间独立保存).
 */

const PREFIX = 'ag.draft.'

function keyOf(scope: string): string {
  return `${PREFIX}${scope}`
}

export function readDraft(scope: string): string {
  try {
    return localStorage.getItem(keyOf(scope)) ?? ''
  } catch {
    return ''
  }
}

export function writeDraft(scope: string, value: string): void {
  try {
    if (value) localStorage.setItem(keyOf(scope), value)
    else localStorage.removeItem(keyOf(scope))
  } catch {
    // storage unavailable: drafts stay in memory only
  }
}
