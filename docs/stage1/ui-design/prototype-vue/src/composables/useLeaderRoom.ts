import { computed, ref, toRef, watch } from 'vue'
import type { ComposerPayload, Leader, Message, RoomKind, Route, ThreadReply } from '../types'
import { routePath } from '../router'
import { roomsForLeader } from '../lib/leader'
import { getDraft, setDraft } from '../lib/drafts'
import { leaderRoomStore } from '../lib/leaderRoomStore'

/**
 * Shared state for a leader workspace: direct ("Leader 房间") + acceptance.
 * Meetings are global now and live under #/meetings.
 */
export function useLeaderRoom(options: {
  route: () => Route
  leader: () => Leader | undefined
  navigate: (path: string) => void
  secretaryName?: string
  onBossSent?: (room: RoomKind) => void
}) {
  const { route, leader, navigate } = options

  const isConfig = computed(() => route().name === 'leader-config')
  const room = computed<RoomKind>(() => {
    const current = route()
    return current.name === 'leader' ? current.room : 'direct'
  })
  const rooms = computed<RoomKind[]>(() => {
    const current = leader()
    return current ? roomsForLeader(current) : ['direct']
  })

  const directKey = computed(() => (leader() ? `${leader()!.id}:direct` : ''))
  const acceptanceKey = computed(() => (leader() ? `${leader()!.id}:acceptance` : ''))
  const draft = computed({
    get: () => getDraft(directKey.value),
    set: (value: string) => setDraft(directKey.value, value),
  })
  const acceptanceDraft = computed({
    get: () => getDraft(acceptanceKey.value),
    set: (value: string) => setDraft(acceptanceKey.value, value),
  })
  const extraMessages = toRef(leaderRoomStore, 'extraMessages')
  const extraAcceptanceMessages = toRef(leaderRoomStore, 'extraAcceptanceMessages')
  const threadTarget = ref<Message | null>(null)
  const extraThreadReplies = toRef(leaderRoomStore, 'extraThreadReplies')

  watch(() => {
    const current = leader()
    return current ? `${current.id}:${room.value}` : ''
  }, () => { threadTarget.value = null })

  const messages = computed(() => {
    const current = leader()
    return current ? [...current.messages, ...(extraMessages.value[current.id] || [])] : []
  })
  const acceptanceMessages = computed(() => {
    const current = leader()
    return current ? extraAcceptanceMessages.value[current.id] || [] : []
  })

  function append(
    target: { value: Record<string, Message[]> },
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
          tokens: payload.tokens,
          at: '现在',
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
  function startThread(message: Message) {
    threadTarget.value = message
    draft.value = ''
  }
  function cancelThread() {
    threadTarget.value = null
  }
  function repliesFor(message: Message): ThreadReply[] {
    return [...(message.replies || []), ...(extraThreadReplies.value[message.id] || [])]
  }
  function appendThreadReply(current: Leader, payload: ComposerPayload) {
    const target = threadTarget.value
    if (!target) return false
    extraThreadReplies.value = {
      ...extraThreadReplies.value,
      [target.id]: [
        ...(extraThreadReplies.value[target.id] || []),
        {
          id: `${current.id}-${target.id}-${Date.now()}`,
          name: '你',
          role: 'Boss',
          text: payload.text.trim(),
          images: payload.images,
          tokens: payload.tokens,
          at: '现在',
        },
      ],
    }
    return true
  }
  function wantsSecretary(payload: ComposerPayload): boolean {
    return Boolean(payload.tokens?.some((token) => token.type === 'mention' && token.label === 'Secretary')) || payload.text.includes('Secretary')
  }
  function replyAsSecretary(current: Leader) {
    const text = '我在。已记下你在这条 Leader 房间消息里的要求；需要我继续跟进时直接 @ 我。'
    window.setTimeout(() => {
      extraMessages.value = {
        ...extraMessages.value,
        [current.id]: [
          ...(extraMessages.value[current.id] || []),
          {
            id: `${current.id}-secretary-${Date.now()}`,
            from: 'secretary',
            name: options.secretaryName || 'Old Humpy',
            text,
            at: '现在',
          },
        ],
      }
    }, 500)
  }
  function send(payload: ComposerPayload) {
    const current = leader()
    if (!current || (!payload.text.trim() && !payload.images.length)) return
    if (appendThreadReply(current, payload)) {
      threadTarget.value = null
      draft.value = ''
      options.onBossSent?.(room.value)
      return
    }
    append(extraMessages, current, '', payload)
    draft.value = ''
    options.onBossSent?.('direct')
    if (wantsSecretary(payload)) replyAsSecretary(current)
  }
  function sendAcceptance(payload: ComposerPayload) {
    const current = leader()
    if (!current || (!payload.text.trim() && !payload.images.length)) return
    if (appendThreadReply(current, payload)) {
      threadTarget.value = null
      acceptanceDraft.value = ''
      options.onBossSent?.(room.value)
      return
    }
    append(extraAcceptanceMessages, current, '-acceptance', payload)
    acceptanceDraft.value = ''
    options.onBossSent?.('acceptance')
    if (wantsSecretary(payload)) replyAsSecretary(current)
  }
  function injectMessage(current: Leader, message: Message) {
    extraMessages.value = {
      ...extraMessages.value,
      [current.id]: [...(extraMessages.value[current.id] || []), message],
    }
  }

  function navigateRoom(value: RoomKind) {
    const current = leader()
    if (current) navigate(routePath({ name: 'leader', leaderId: current.id, room: value }))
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
    rooms,
    draft,
    acceptanceDraft,
    messages,
    acceptanceMessages,
    threadTarget,
    startThread,
    cancelThread,
    repliesFor,
    updateDraft,
    updateAcceptanceDraft,
    send,
    sendAcceptance,
    navigateRoom,
    openConfig,
    backToDirect,
  }
}
