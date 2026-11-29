import { reactive } from 'vue'

export interface MeetingState {
  pageId: string
  messages: { id: string; name: string; text: string }[]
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
