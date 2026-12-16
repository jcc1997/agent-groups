/**
 * Per-room composer drafts.
 *
 * Prototype API (`getDraft` / `setDraft`) and the existing web API
 * (`readDraft` / `writeDraft`) both map to the same localStorage-backed cache.
 * Drafts survive route changes and refreshes; storage failures degrade to
 * in-memory only.
 */

const PREFIX = 'ag.draft.'
const memory = new Map<string, string>()

function storageKey(scope: string): string {
  return `${PREFIX}${scope}`
}

export function getDraft(scope: string): string {
  try {
    const stored = localStorage.getItem(storageKey(scope))
    if (stored !== null) return stored
  } catch {
    // storage unavailable: fall through to memory
  }
  return memory.get(scope) ?? ''
}

export function setDraft(scope: string, value: string): void {
  if (value) memory.set(scope, value)
  else memory.delete(scope)
  try {
    if (value) localStorage.setItem(storageKey(scope), value)
    else localStorage.removeItem(storageKey(scope))
  } catch {
    // storage unavailable: drafts stay in memory only
  }
}

/** Existing web callers (A–F pages) use read/write naming. */
export const readDraft = getDraft
export const writeDraft = setDraft
