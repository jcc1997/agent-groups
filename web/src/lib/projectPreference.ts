/**
 * Remembered project selections for the Dashboard project filter and the CoS
 * Chat project switcher (issue #134).
 *
 * Each selector owns an independent localStorage key holding its current value
 * verbatim. An empty string is a real, remembered choice ("全部项目" on the
 * Dashboard, "不指定项目" in CoS Chat), so it is stored explicitly and has to be
 * told apart from "never chosen" (`present: false`).
 *
 * Every access is wrapped: private mode / disabled storage silently falls back
 * to the caller's existing default and the selector keeps working in memory.
 */

export const DASHBOARD_PROJECT_STORAGE_KEY = 'ag.dashboard.projectId'
export const COS_CHAT_PROJECT_STORAGE_KEY = 'ag.cosChat.projectId'

export interface StoredProjectPreference {
  /** True when a value was stored at all; a stored empty string counts. */
  present: boolean
  /** Stored project id, or '' for "全部项目" / "不指定项目". */
  value: string
}

const MISSING: StoredProjectPreference = { present: false, value: '' }

export function readStoredProjectPreference(key: string): StoredProjectPreference {
  try {
    if (typeof localStorage === 'undefined') return MISSING
    const raw = localStorage.getItem(key)
    if (raw === null) return MISSING
    return { present: true, value: raw.trim() }
  } catch {
    return MISSING
  }
}

export function writeStoredProjectPreference(key: string, projectId: string): void {
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.setItem(key, projectId.trim())
  } catch {
    // Storage can be unavailable (private mode / tests); selection still works.
  }
}

export function clearStoredProjectPreference(key: string): void {
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.removeItem(key)
  } catch {
    // Storage can be unavailable; there is nothing to clean up.
  }
}
