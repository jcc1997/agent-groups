import { computed, ref, watch, type ComputedRef, type Ref } from 'vue'
import {
  emptyRoomDraft,
  clearRoomDraft,
  isRoomDraftEmpty,
  readRoomDraft,
  writeRoomDraft,
  type RoomDraft,
} from '../lib/drafts'

export interface RoomDraftController {
  draft: Ref<RoomDraft>
  draftKey: ComputedRef<string>
  updateDraftHtml: (html: string) => void
  updateDraft: (draft: RoomDraft) => void
  clearDraft: () => void
}

/**
 * Load/persist one room's structured draft (text + images + reference).
 * Switching the key reads the new room's draft; edits write back per change.
 */
export function useRoomDraft(keySource: () => string): RoomDraftController {
  const draftKey = computed(keySource)
  const draft = ref<RoomDraft>(emptyRoomDraft())
  let readyKey = ''

  watch(
    draftKey,
    (key) => {
      readyKey = key
      draft.value = key ? readRoomDraft(key) : emptyRoomDraft()
    },
    { immediate: true },
  )

  function persist(next: RoomDraft): void {
    draft.value = next
    if (!readyKey || readyKey !== draftKey.value) return
    if (isRoomDraftEmpty(next)) {
      clearRoomDraft(readyKey)
      return
    }
    writeRoomDraft(readyKey, next)
  }

  function updateDraftHtml(html: string): void {
    persist({ ...draft.value, html })
  }

  function updateDraft(next: RoomDraft): void {
    persist(next)
  }

  function clearDraft(): void {
    persist(emptyRoomDraft())
  }

  return { draft, draftKey, updateDraftHtml, updateDraft, clearDraft }
}
