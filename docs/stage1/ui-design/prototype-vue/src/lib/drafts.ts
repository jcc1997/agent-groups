import { reactive } from 'vue'

/**
 * In-memory draft cache keyed by leader + room.
 * Prototype constraint: no localStorage/sessionStorage.
 */
const drafts = reactive<Record<string, string>>({})

export function getDraft(key: string): string {
  return drafts[key] || ''
}

export function setDraft(key: string, value: string) {
  if (value) drafts[key] = value
  else delete drafts[key]
}
