import { reactive } from 'vue'
import type { ChatMessage } from '../types'

export interface MeetingState {
  pageId: string
  messages: ChatMessage[]
  draft: string
  chatOpen: boolean
}

const store = new Map<string, MeetingState>()

export function useMeetingState(key: string): MeetingState {
  let state = store.get(key)
  if (!state) {
    state = reactive<MeetingState>({
      pageId: 'p1',
      messages: [],
      draft: '',
      chatOpen: false,
    })
    store.set(key, state)
  }
  return state
}
