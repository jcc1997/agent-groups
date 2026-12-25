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
import { referenceData, type ReferenceCard } from '../lib/referenceCards'
import { decisionsForRoom } from '../lib/cards'
import {
  outboxMessageToChat,
  putOutboxMessage,
  readOutbox,
  removeOutboxEntryById,
  removeOutboxMessage,
  sameClientRequestId,
  updateOutboxMessage,
} from '../lib/outbox'

function sortMessages(list: ChatMessage[]): void {
  // Stable sort: confirmed messages order by seq, optimistic (seq 0) keep arrival order.
  list.sort((a, b) => (a.seq > 0 && b.seq > 0 ? a.seq - b.seq : 0))
}

/** Upper bound for one initial load's forward catch-up (messages). */
const MAX_INITIAL_MESSAGES = 2000
/** Messages loaded when a room opens on its newest page. */
const INITIAL_MESSAGES = 20
/** Messages loaded per "load earlier" (scroll-up) page. */
const EARLIER_MESSAGES = 10

export const useRoomsStore = defineStore('rooms', () => {
  const roomsById = ref<Record<string, Room>>({})
  const roomIdsByAgent = ref<Record<string, string[]>>({})
  const messagesByRoom = ref<Record<string, ChatMessage[]>>({})
  // Highest message seq loaded locally: the resume cursor for catch-up. The
  // room's own latestSeq is a projection and must never be used as a cursor --
  // it can point past a page that was never loaded.
  const latestSeqByRoom = ref<Record<string, number>>({})
  // Lowest seq loaded locally, used to describe how much history is present.
  const earliestSeqByRoom = ref<Record<string, number>>({})
  // Older-history loading: once a backwards page comes back short (or reaches
  // seq 1) there is nothing earlier left, so the UI stops asking.
  const historySettledByRoom = ref<Record<string, boolean>>({})
  const loadingEarlier = ref<Record<string, boolean>>({})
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

  function earliestSeqOf(roomId: string): number {
    return earliestSeqByRoom.value[roomId] ?? 0
  }

  /**
   * True while the history before the loaded window may still exist. A room
   * that was fully loaded from seq 0 settles immediately; one that opened on a
   * newer window stays "earlier available" until a backwards page runs out.
   */
  function hasEarlierMessages(roomId: string): boolean {
    if (historySettledByRoom.value[roomId]) return false
    return earliestSeqOf(roomId) > 1
  }

  function noteEarliestSeq(roomId: string, seq: number): void {
    if (!seq) return
    const current = earliestSeqByRoom.value[roomId]
    if (current === undefined || seq < current) earliestSeqByRoom.value[roomId] = seq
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
    noteEarliestSeq(roomId, message.seq)
    // A Hub echo carrying the same clientRequestId confirms the send: its
    // outbox record is no longer pending.
    if (message.clientRequestId) removeOutboxMessage(roomId, message.clientRequestId)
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
      list.splice(pendingIndex, 1, {
        ...message,
        clientRequestId: message.clientRequestId,
        pending: false,
        failed: false,
        errorText: undefined,
      })
      noteLatestSeq(roomId, message.seq)
      return false
    }
    if (!message.id) return false
    list.push({ ...message })
    sortMessages(list)
    noteLatestSeq(roomId, message.seq)
    return true
  }

  /**
   * Merge this room's persisted outbox (pending/failed local sends) back into
   * the message list. Pending entries from before a refresh become retryable
   * failures with a reason; entries already confirmed by the Hub are cleared.
   */
  function restoreOutbox(roomId: string): void {
    const entries = readOutbox(roomId)
    if (!entries.length) return
    const list = messagesByRoom.value[roomId] ?? (messagesByRoom.value[roomId] = [])
    let changed = false
    for (const entry of entries) {
      const existing = list.find(
        (item) =>
          item.clientRequestId !== undefined &&
          sameClientRequestId(item.clientRequestId, entry.clientRequestId),
      )
      if (existing) {
        if (!existing.pending && !existing.failed) {
          removeOutboxMessage(roomId, entry.clientRequestId)
        }
        continue
      }
      const restored = outboxMessageToChat(entry)
      list.push(restored)
      changed = true
      // A pending record can never finish after a refresh: mark it failed so
      // the user can retry/delete it instead of watching a spinner forever.
      if (entry.pending || !entry.failed || !entry.errorText) {
        updateOutboxMessage(roomId, entry.clientRequestId, {
          pending: false,
          failed: true,
          errorText: restored.errorText,
        })
      }
    }
    if (changed) sortMessages(list)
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

  /**
   * REST catch-up. An explicit `afterSeq` keeps the call incremental; without
   * one the room opens on its newest page (starting at seq 0 would leave a long
   * room stuck on its oldest page forever) and then catches up to latest.
   * Pages are merged into the room list, never swapped in: messages that SSE
   * delivered while the request was in flight must survive the response.
   */
  async function loadMessages(
    roomId: string,
    options: { afterSeq?: number; limit?: number } = {},
  ): Promise<MessagePage | undefined> {
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    restoreOutbox(roomId)
    try {
      const limit = options.limit ?? INITIAL_MESSAGES
      const incremental = options.afterSeq !== undefined
      let cursor = options.afterSeq
      if (cursor === undefined) {
        // Resume after what is already loaded, else jump to the newest window
        // using the room projection (top-level seqs are contiguous).
        const loaded = latestSeqOf(roomId)
        const roomLatest = roomsById.value[roomId]?.latestSeq ?? 0
        cursor = loaded > 0 ? loaded : roomLatest > limit ? roomLatest - limit : 0
      }
      const startedAtZero = cursor === 0
      let page: MessagePage | undefined
      // Incremental syncs stay one page; an initial open may catch up a bounded
      // number of messages when the room projection was stale.
      const maxPages = incremental ? 1 : Math.ceil(MAX_INITIAL_MESSAGES / limit)
      for (let fetched = 0; fetched < maxPages; fetched += 1) {
        // afterSeq=0 is the server default; omit it to keep the first-page URL clean.
        page = await listMessages(roomId, { afterSeq: cursor || undefined, limit })
        for (const message of page.messages) mergeMessage(roomId, message)
        if (page.room) upsertRoom(page.room)
        const loaded = latestSeqOf(roomId)
        if (page.messages.length < limit || loaded >= page.latestSeq) break
        cursor = loaded
      }
      if (startedAtZero) {
        // Forward from the very first message with a short page: fully loaded.
        if (page && page.messages.length < limit) historySettledByRoom.value[roomId] = true
      }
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

  /**
   * Load one earlier page (10 messages by default) above the loaded window.
   * The API has no `beforeSeq`, but top-level seqs are contiguous, so asking
   * for `limit` messages after `earliest-limit-1` returns exactly the page just
   * above what is loaded. Pages merge into the existing list (SSE messages
   * included) and never move the catch-up cursor, which stays at the highest
   * loaded seq.
   */
  async function loadEarlier(roomId: string, options: { limit?: number } = {}): Promise<void> {
    if (loadingEarlier.value[roomId] || !hasEarlierMessages(roomId)) return
    loadingEarlier.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      const limit = options.limit ?? EARLIER_MESSAGES
      const before = earliestSeqOf(roomId)
      if (before <= 1) {
        historySettledByRoom.value[roomId] = true
        return
      }
      const afterSeq = before - limit - 1
      const page = await listMessages(roomId, { afterSeq: afterSeq > 0 ? afterSeq : undefined, limit })
      for (const message of page.messages) mergeMessage(roomId, message)
      if (page.room) upsertRoom(page.room)
      const after = earliestSeqOf(roomId)
      // Short page, reached seq 1, or no progress (a seq gap): nothing earlier.
      if (page.messages.length < limit || after <= 1 || after >= before) {
        historySettledByRoom.value[roomId] = true
      }
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
    } finally {
      loadingEarlier.value[roomId] = false
    }
  }

  function applyIncomingMessage(data: Record<string, unknown>, options: { countUnread?: boolean } = {}): void {
    const roomId =
      pickString(data, 'roomId', 'room_id') ?? pickString(pick(data, 'message') as Record<string, unknown>, 'roomId', 'room_id')
    const rawMessage = pick(data, 'message') ?? pick(data, 'msg')
    if (!roomId || !rawMessage) return
    const message = normalizeMessage(rawMessage)
    const isNew = mergeMessage(roomId, message)
    // message.updated is never a new message, even when the row was not loaded
    // locally yet: a card outcome must not raise the room unread counter.
    if (options.countUnread === false) return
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
    options: { mentions?: string[]; threadRootId?: string; images?: ChatImage[]; reference?: ReferenceCard } = {},
  ): Promise<string | null> {
    const trimmed = text.trim()
    // Messages store references only: id + url (the hub re-validates the url).
    const images: ChatImage[] = (options.images ?? []).map((image) => ({ id: image.id, url: image.url }))
    const reference = options.reference
    if (!trimmed && !images.length && !reference) return null
    const clientRequestId = newClientRequestId()
    const data: Record<string, unknown> = {}
    if (images.length) data.images = images
    if (reference) data.ref = referenceData(reference)
    const optimistic: ChatMessage = {
      id: `local_${clientRequestId}`,
      seq: 0,
      author: BOSS_AUTHOR,
      authorName: '你',
      authorKind: 'boss',
      kind: 'text',
      content: trimmed ? [trimmed] : [],
      data,
      images: images.length ? images : undefined,
      reference,
      mentions: options.mentions?.length ? options.mentions : undefined,
      threadRootId: options.threadRootId,
      ts: new Date().toISOString(),
      clientRequestId,
      pending: true,
    }
    messagesByRoom.value[roomId] = [...messagesOf(roomId), optimistic]
    putOutboxMessage(roomId, optimistic)
    try {
      const message = await apiSendMessage(roomId, {
        kind: 'text',
        content: trimmed ? [trimmed] : undefined,
        data: Object.keys(data).length ? data : undefined,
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
      content: input.note ? [input.note] : [],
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
    putOutboxMessage(roomId, optimistic)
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
    updateOutboxMessage(roomId, target.clientRequestId, { pending: true, failed: false, errorText: undefined })
    try {
      const message = await apiSendMessage(roomId, {
        kind: target.kind === 'decision' ? 'decision' : 'text',
        content: target.content,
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
      removeOutboxMessage(roomId, clientRequestId)
      if (message) mergeMessage(roomId, message)
      return
    }
    // Confirmed (with or without a Hub echo): the outbox record is done.
    removeOutboxMessage(roomId, clientRequestId)
    if (message) {
      // Keep the locally known image references if the echo omits them.
      const local = list[index]
      list.splice(index, 1, {
        ...message,
        images: message.images ?? local?.images,
        clientRequestId: message.clientRequestId ?? clientRequestId,
        pending: false,
        failed: false,
        errorText: undefined,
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
    updateOutboxMessage(roomId, clientRequestId, { pending: false, failed: true, errorText })
  }

  /** Remove a failed/pending local message and its outbox record (Hub untouched). */
  function deleteLocal(roomId: string, localId: string): boolean {
    const list = messagesOf(roomId)
    const index = list.findIndex((item) => item.id === localId && (item.pending || item.failed))
    if (index < 0) return false
    const [removed] = list.splice(index, 1)
    if (removed?.clientRequestId) removeOutboxMessage(roomId, removed.clientRequestId)
    removeOutboxEntryById(roomId, localId)
    return true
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
    earliestSeqByRoom.value = {}
    historySettledByRoom.value = {}
    loadingEarlier.value = {}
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
    earliestSeqOf,
    hasEarlierMessages,
    loadingEarlier,
    unreadOf,
    setUnread,
    roomsOf,
    upsertRoom,
    loadAllRooms,
    loadAgentRooms,
    loadRoom,
    loadMessages,
    syncMessages,
    loadEarlier,
    applyIncomingMessage,
    applyRoomUpdate,
    applyRoomClosed,
    restoreOutbox,
    sendText,
    sendDecision,
    retry,
    deleteLocal,
    decisionsOf,
    closeRoom,
    reset,
  }
})
