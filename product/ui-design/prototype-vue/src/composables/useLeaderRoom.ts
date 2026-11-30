import { computed, ref } from 'vue'
import type { BoardViewKind, ComposerPayload, Leader, MeetingState, Message, RoomKind, Route } from '../types'
import { routePath } from '../router'
import { roomsForLeader } from '../lib/leader'

/**
 * Room state shared by the desktop and mobile leader pages: the active room,
 * its meeting state, the composer drafts and the messages appended locally in
 * this session. Selection (desktop split pane) and the page stack (mobile)
 * stay in the pages themselves.
 */
type MessageBuckets = Record<string, Message[]>

export function useLeaderRoom(options: {
  route: () => Route
  leader: () => Leader | undefined
  meetingStates: Record<string, MeetingState>
  navigate: (path: string) => void
}) {
  const { route, leader, meetingStates, navigate } = options

  const isConfig = computed(() => route().name === 'leader-config')
  const room = computed<RoomKind>(() => {
    const current = route()
    return current.name === 'leader' ? current.room : 'direct'
  })
  const boardView = computed<BoardViewKind>(() => {
    const current = route()
    return current.name === 'leader' && current.room === 'meeting' ? current.boardView || 'board' : 'board'
  })
  const meetingState = computed(() => {
    const current = leader()
    return current ? meetingStates[current.id] ?? null : null
  })
  const rooms = computed<RoomKind[]>(() => {
    const current = leader()
    return current ? roomsForLeader(current) : ['direct']
  })

  const draft = ref('')
  const acceptanceDraft = ref('')
  const extraMessages = ref<Record<string, Message[]>>({})
  const extraAcceptanceMessages = ref<Record<string, Message[]>>({})

  const messages = computed(() => {
    const current = leader()
    return current ? [...current.messages, ...(extraMessages.value[current.id] || [])] : []
  })
  const acceptanceMessages = computed(() => {
    const current = leader()
    return current ? extraAcceptanceMessages.value[current.id] || [] : []
  })

  function append(
    target: { value: MessageBuckets },
    current: Leader,
    idSuffix: string,
    payload: ComposerPayload,
  ) {
    target.value = {
      ...target.value,
      [current.id]: [
        ...(target.value[current.id] || []),
        {
          id: `${current.id}${idSuffix}-${Date.now()}`,
          from: 'boss',
          name: '你',
          text: payload.text.trim(),
          html: payload.html,
          images: payload.images,
        },
      ],
    }
  }
  function updateDraft(value: string) {
    draft.value = value
  }
  function updateAcceptanceDraft(value: string) {
    acceptanceDraft.value = value
  }
  function send(payload: ComposerPayload) {
    const current = leader()
    if (!current || (!payload.text.trim() && !payload.images.length)) return
    append(extraMessages, current, '', payload)
    draft.value = ''
  }
  function sendAcceptance(payload: ComposerPayload) {
    const current = leader()
    if (!current || (!payload.text.trim() && !payload.images.length)) return
    append(extraAcceptanceMessages, current, '-acceptance', payload)
    acceptanceDraft.value = ''
  }

  function navigateRoom(value: RoomKind) {
    const current = leader()
    if (current) navigate(routePath({ name: 'leader', leaderId: current.id, room: value }))
  }
  function navigateBoardView(value: BoardViewKind) {
    const current = leader()
    if (current) navigate(routePath({ name: 'leader', leaderId: current.id, room: 'meeting', boardView: value }))
  }
  function openConfig() {
    const current = leader()
    if (current) navigate(routePath({ name: 'leader-config', leaderId: current.id }))
  }
  function backToDirect() {
    const current = leader()
    navigate(current ? routePath({ name: 'leader', leaderId: current.id, room: 'direct' }) : routePath({ name: 'leaders' }))
  }

  return {
    isConfig,
    room,
    boardView,
    meetingState,
    rooms,
    draft,
    acceptanceDraft,
    messages,
    acceptanceMessages,
    updateDraft,
    updateAcceptanceDraft,
    send,
    sendAcceptance,
    navigateRoom,
    navigateBoardView,
    openConfig,
    backToDirect,
  }
}
