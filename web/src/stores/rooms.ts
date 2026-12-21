import { ref } from 'vue'
import { defineStore } from 'pinia'
import {
  BOSS_AUTHOR,
  closeRoom as apiCloseRoom,
  getRoom,
  listMessages,
  listRooms,
  normalizeMessage,
  normalizeRoom,
  sendDecision as apiSendDecision,
  sendMessage as apiSendMessage,
  type DecisionInput,
  type MessagePage,
} from '../api/rooms'
import { errorMessage, newClientRequestId } from '../api/client'
import { asRecord, pick, pickString } from '../api/normalize'
import type { ChatMessage, Message, Room } from '../api/types'
import type { ChatImage } from '../lib/chatImages'
import { decisionsForRoom } from '../lib/cards'

function sortMessages(list: ChatMessage[]): void {
  // Stable sort: confirmed messages order by seq, optimistic (seq 0) keep arrival order.
  list.sort((a, b) => (a.seq > 0 && b.seq > 0 ? a.seq - b.seq : 0))
}

export const useRoomsStore = defineStore('rooms', () => {
  const roomsById = ref<Record<string, Room>>({})
  const roomIdsByAgent = ref<Record<string, string[]>>({})
  const messagesByRoom = ref<Record<string, ChatMessage[]>>({})
  const latestSeqByRoom = ref<Record<string, number>>({})
  // Boss unread per room. Seeded from the room summary projection and kept
  // live from SSE; reading a room (GET messages advances the boss cursor) clears it.
  const unreadByRoom = ref<Record<string, number>>({})
  const allRoomsLoaded = ref(false)
  const allRoomsLoading = ref(false)
  const allRoomsError = ref('')
  const loadingRoom = ref<Record<string, boolean>>({})
  const loadingMessages = ref<Record<string, boolean>>({})
  const roomError = ref<Record<string, string>>({})
  const messagesError = ref<Record<string, string>>({})
  const agentRoomsLoading = ref<Record<string, boolean>>({})
  const agentRoomsError = ref<Record<string, string>>({})

  function messagesOf(roomId: string): ChatMessage[] {
    return messagesByRoom.value[roomId] ?? []
  }

  function latestSeqOf(roomId: string): number {
    return latestSeqByRoom.value[roomId] ?? 0
  }

  /** Unread count for a room entry: local live value, else the API summary. */
  function unreadOf(roomId: string | undefined): number {
    if (!roomId) return 0
    const local = unreadByRoom.value[roomId]
    if (typeof local === 'number') return local
    return roomsById.value[roomId]?.unreadCount ?? 0
  }

  function setUnread(roomId: string, count: number): void {
    if (!roomId) return
    unreadByRoom.value[roomId] = Math.max(0, count)
  }

  function upsertRoom(room: Room): void {
    if (!room.id) return
    const existing = roomsById.value[room.id]
    roomsById.value[room.id] = existing ? { ...existing, ...room } : room
    // Seed the live unread entry once; local reads/SSE deltas win afterwards.
    if (typeof room.unreadCount === 'number' && unreadByRoom.value[room.id] === undefined) {
      unreadByRoom.value[room.id] = Math.max(0, room.unreadCount)
    }
    const owner = room.agentId
    if (owner) {
      const ids = roomIdsByAgent.value[owner] ?? (roomIdsByAgent.value[owner] = [])
      if (!ids.includes(room.id)) ids.push(room.id)
    }
  }

  function roomsOf(agentId: string | undefined): Room[] {
    if (!agentId) return []
    const ids = roomIdsByAgent.value[agentId] ?? []
    return ids.map((id) => roomsById.value[id]).filter((room): room is Room => Boolean(room))
  }

  function noteLatestSeq(roomId: string, seq: number): void {
    if (!seq) return
    if (seq > latestSeqOf(roomId)) latestSeqByRoom.value[roomId] = seq
  }

  /** Merge one message; returns true only when it appended a new room entry. */
  function mergeMessage(roomId: string, message: Message): boolean {
    const list = messagesByRoom.value[roomId] ?? (messagesByRoom.value[roomId] = [])
    const idIndex = list.findIndex((item) => item.id === message.id && !item.pending && !item.failed)
    if (idIndex >= 0) {
      list.splice(idIndex, 1, { ...list[idIndex], ...message, pending: false, failed: false, errorText: undefined })
      noteLatestSeq(roomId, message.seq)
      return false
    }
    const incomingClientRequestId = message.clientRequestId
    const pendingIndex = incomingClientRequestId
      ? list.findIndex(
          (item) =>
            (item.pending || item.failed) &&
            item.clientRequestId !== undefined &&
            (incomingClientRequestId === item.clientRequestId ||
              incomingClientRequestId.startsWith(`${item.clientRequestId}#`)),
        )
      : -1
    if (pendingIndex >= 0) {
      list.splice(pendingIndex, 1, { ...message, clientRequestId: message.clientRequestId })
      noteLatestSeq(roomId, message.seq)
      return false
    }
    if (!message.id) return false
    list.push({ ...message })
    sortMessages(list)
    noteLatestSeq(roomId, message.seq)
    return true
  }

  async function loadAgentRooms(agentId: string, force = false): Promise<Room[]> {
    const cached = roomIdsByAgent.value[agentId]
    if (!force && cached && !agentRoomsError.value[agentId]) return roomsOf(agentId)
    agentRoomsLoading.value[agentId] = true
    agentRoomsError.value[agentId] = ''
    try {
      const rooms = await listRooms(agentId)
      for (const room of rooms) upsertRoom(room.agentId ? room : { ...room, agentId })
      // Keep the id list authoritative for this agent.
      roomIdsByAgent.value[agentId] = rooms.filter((room) => Boolean(room.id)).map((room) => room.id)
      return rooms
    } catch (cause) {
      agentRoomsError.value[agentId] = errorMessage(cause)
      return roomsOf(agentId)
    } finally {
      agentRoomsLoading.value[agentId] = false
    }
  }

  async function loadAllRooms(force = false): Promise<Room[]> {
    if (allRoomsLoaded.value && !force) return Object.values(roomsById.value)
    allRoomsLoading.value = true
    allRoomsError.value = ''
    try {
      const list = await listRooms()
      for (const room of list) upsertRoom(room)
      allRoomsLoaded.value = true
      return list
    } catch (cause) {
      allRoomsError.value = errorMessage(cause)
      return Object.values(roomsById.value)
    } finally {
      allRoomsLoading.value = false
    }
  }

  async function loadRoom(roomId: string): Promise<Room | undefined> {
    loadingRoom.value[roomId] = true
    roomError.value[roomId] = ''
    try {
      const room = await getRoom(roomId)
      upsertRoom(room)
      return room
    } catch (cause) {
      roomError.value[roomId] = errorMessage(cause)
      return undefined
    } finally {
      loadingRoom.value[roomId] = false
    }
  }

  /** REST catch-up. `afterSeq` keeps the page incremental after first load. */
  async function loadMessages(
    roomId: string,
    options: { afterSeq?: number; limit?: number } = {},
  ): Promise<MessagePage | undefined> {
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      const page = await listMessages(roomId, options)
      const locals = messagesOf(roomId).filter((message) => message.pending || message.failed)
      const merged: ChatMessage[] = [...page.messages, ...locals]
      sortMessages(merged)
      messagesByRoom.value[roomId] = merged
      if (page.room) upsertRoom(page.room)
      latestSeqByRoom.value[roomId] = Math.max(
        latestSeqOf(roomId),
        page.latestSeq,
        ...page.messages.map((message) => message.seq),
      )
      // GET messages advanced the boss read cursor to the room's latest seq.
      setUnread(roomId, 0)
      return page
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
      return undefined
    } finally {
      loadingMessages.value[roomId] = false
    }
  }

  /** Incremental refresh used by SSE reconnect catch-up. */
  async function syncMessages(roomId: string, limit = 100): Promise<void> {
    await loadMessages(roomId, { afterSeq: latestSeqOf(roomId), limit })
  }

  function applyIncomingMessage(data: Record<string, unknown>): void {
    const roomId =
      pickString(data, 'roomId', 'room_id') ?? pickString(pick(data, 'message') as Record<string, unknown>, 'roomId', 'room_id')
    const rawMessage = pick(data, 'message') ?? pick(data, 'msg')
    if (!roomId || !rawMessage) return
    const message = normalizeMessage(rawMessage)
    const isNew = mergeMessage(roomId, message)
    // The boss's own messages advance the boss cursor server-side; everything
    // else raises the room entry counter until the room is read.
    if (!isNew || message.author === 'boss' || message.authorKind === 'boss') return
    // Closed rooms are historical: a late card/message update (e.g. the
    // acceptance card `message.updated` after `room.closed`) must not light an
    // unread dot for a room the Boss can no longer open from the UI.
    if (roomsById.value[roomId]?.status === 'closed') return
    setUnread(roomId, unreadOf(roomId) + 1)
  }

  function applyRoomUpdate(data: Record<string, unknown>): void {
    const rawRoom = pick(data, 'room') ?? data
    const room = normalizeRoom(rawRoom)
    if (room.id) upsertRoom(room)
  }

  /**
   * Legacy acceptance rooms are never opened from the UI any more (Boss works
   * from `/acceptances`, old room routes redirect to direct). Closing one must
   * therefore clear its local unread entry too — otherwise the unread dot in
   * the Leader nav would stay lit until a reload even after the server cursor
   * advanced. Other room kinds keep their existing unread semantics.
   */
  function clearClosedAcceptanceUnread(roomId: string): void {
    if (roomsById.value[roomId]?.kind === 'acceptance') setUnread(roomId, 0)
  }

  function applyRoomClosed(data: Record<string, unknown>): void {
    const rawRoom = pick(data, 'room')
    if (rawRoom && typeof rawRoom === 'object') {
      const room = normalizeRoom(rawRoom)
      if (room.id) {
        upsertRoom({ ...room, status: 'closed' })
        clearClosedAcceptanceUnread(room.id)
        return
      }
    }
    const roomId = pickString(data, 'roomId', 'room_id', 'id')
    if (!roomId) return
    const existing = roomsById.value[roomId]
    if (existing) {
      roomsById.value[roomId] = { ...existing, status: 'closed' }
      clearClosedAcceptanceUnread(roomId)
    }
  }

  async function sendText(
    roomId: string,
    text: string,
    options: { mentions?: string[]; threadRootId?: string; images?: ChatImage[] } = {},
  ): Promise<string | null> {
    const trimmed = text.trim()
    // Messages store references only: id + url (the hub re-validates the url).
    const images: ChatImage[] = (options.images ?? []).map((image) => ({ id: image.id, url: image.url }))
    if (!trimmed && !images.length) return null
    const clientRequestId = newClientRequestId()
    const data = images.length ? { images } : {}
    const optimistic: ChatMessage = {
      id: `local_${clientRequestId}`,
      seq: 0,
      author: BOSS_AUTHOR,
      authorName: '你',
      authorKind: 'boss',
      kind: 'text',
      text: trimmed,
      data,
      images: images.length ? images : undefined,
      mentions: options.mentions?.length ? options.mentions : undefined,
      threadRootId: options.threadRootId,
      ts: new Date().toISOString(),
      clientRequestId,
      pending: true,
    }
    messagesByRoom.value[roomId] = [...messagesOf(roomId), optimistic]
    try {
      const message = await apiSendMessage(roomId, {
        kind: 'text',
        text: trimmed,
        data: images.length ? data : undefined,
        mentions: options.mentions,
        threadRootId: options.threadRootId,
        clientRequestId,
      })
      confirmLocal(roomId, clientRequestId, message)
      return null
    } catch (cause) {
      failLocal(roomId, clientRequestId, errorMessage(cause))
      return errorMessage(cause)
    }
  }

  async function sendDecision(roomId: string, input: Omit<DecisionInput, 'clientRequestId'>): Promise<string | null> {
    const clientRequestId = newClientRequestId()
    const optimistic: ChatMessage = {
      id: `local_${clientRequestId}`,
      seq: 0,
      author: BOSS_AUTHOR,
      authorName: '你',
      kind: 'decision',
      text: input.note ?? '',
      data: {
        refMessageId: input.refMessageId,
        decision: input.decision,
        ...(input.note ? { note: input.note } : {}),
      },
      ts: new Date().toISOString(),
      clientRequestId,
      pending: true,
    }
    messagesByRoom.value[roomId] = [...messagesOf(roomId), optimistic]
    try {
      const message = await apiSendDecision(roomId, { ...input, clientRequestId })
      confirmLocal(roomId, clientRequestId, message)
      return null
    } catch (cause) {
      failLocal(roomId, clientRequestId, errorMessage(cause))
      return errorMessage(cause)
    }
  }

  /** Retry a failed optimistic message with the SAME clientRequestId. */
  async function retry(roomId: string, localId: string): Promise<string | null> {
    const list = messagesOf(roomId)
    const target = list.find((message) => message.id === localId)
    if (!target?.clientRequestId) return '这条消息没有可重试的请求标识。'
    target.pending = true
    target.failed = false
    target.errorText = undefined
    try {
      const message = await apiSendMessage(roomId, {
        kind: target.kind === 'decision' ? 'decision' : 'text',
        text: target.text,
        data: asRecord(target.data),
        mentions: target.mentions,
        threadRootId: target.threadRootId,
        clientRequestId: target.clientRequestId,
      })
      confirmLocal(roomId, target.clientRequestId, message)
      return null
    } catch (cause) {
      failLocal(roomId, target.clientRequestId, errorMessage(cause))
      return errorMessage(cause)
    }
  }

  function confirmLocal(roomId: string, clientRequestId: string, message?: Message): void {
    const list = messagesOf(roomId)
    const index = list.findIndex(
      (item) =>
        (item.pending || item.failed) &&
        item.clientRequestId !== undefined &&
        (item.clientRequestId === clientRequestId || item.clientRequestId.startsWith(`${clientRequestId}#`)),
    )
    if (index < 0) {
      if (message) mergeMessage(roomId, message)
      return
    }
    if (message) {
      // Keep the locally known image references if the echo omits them.
      const local = list[index]
      list.splice(index, 1, {
        ...message,
        images: message.images ?? local?.images,
        clientRequestId: message.clientRequestId ?? clientRequestId,
      })
      sortMessages(list)
      noteLatestSeq(roomId, message.seq)
      // A room-level send advances the boss cursor server-side: the entry is
      // read up to this message, so the room unread projection clears too.
      if (!message.threadRootId) setUnread(roomId, 0)
      return
    }
    const local = list[index]
    list.splice(index, 1, { ...local, pending: false, failed: false, errorText: undefined })
  }

  function failLocal(roomId: string, clientRequestId: string, errorText: string): void {
    const list = messagesOf(roomId)
    const target = list.find(
      (item) =>
        item.clientRequestId !== undefined &&
        (item.clientRequestId === clientRequestId || item.clientRequestId.startsWith(`${clientRequestId}#`)),
    )
    if (!target) return
    target.pending = false
    target.failed = true
    target.errorText = errorText
  }

  function decisionsOf(roomId: string): ReturnType<typeof decisionsForRoom> {
    return decisionsForRoom(messagesOf(roomId))
  }

  async function closeRoom(roomId: string): Promise<string | null> {
    try {
      await apiCloseRoom(roomId)
      const existing = roomsById.value[roomId]
      if (existing) roomsById.value[roomId] = { ...existing, status: 'closed' }
      return null
    } catch (cause) {
      return errorMessage(cause)
    }
  }

  function reset(): void {
    roomsById.value = {}
    roomIdsByAgent.value = {}
    messagesByRoom.value = {}
    latestSeqByRoom.value = {}
    unreadByRoom.value = {}
    allRoomsLoaded.value = false
    allRoomsLoading.value = false
    allRoomsError.value = ''
    roomError.value = {}
    messagesError.value = {}
    agentRoomsError.value = {}
  }

  return {
    roomsById,
    roomIdsByAgent,
    messagesByRoom,
    latestSeqByRoom,
    unreadByRoom,
    allRoomsLoaded,
    allRoomsLoading,
    allRoomsError,
    loadingRoom,
    loadingMessages,
    roomError,
    messagesError,
    agentRoomsLoading,
    agentRoomsError,
    messagesOf,
    latestSeqOf,
    unreadOf,
    setUnread,
    roomsOf,
    upsertRoom,
    loadAllRooms,
    loadAgentRooms,
    loadRoom,
    loadMessages,
    syncMessages,
    applyIncomingMessage,
    applyRoomUpdate,
    applyRoomClosed,
    sendText,
    sendDecision,
    retry,
    decisionsOf,
    closeRoom,
    reset,
  }
})
