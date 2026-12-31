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
  normalizeRequestState,
  sendMessage as apiSendMessage,
  sendRequestDecision as apiSendRequestDecision,
  type MessagePage,
} from '../api/rooms'
import { errorMessage, newClientRequestId } from '../api/client'
import { asRecord, pick, pickString } from '../api/normalize'
import type { ChatMessage, Message, RequestActor, RequestState, Room } from '../api/types'
import type { ComposerIssueRef } from '../types'
import type { ChatImage } from '../lib/chatImages'
import { referenceData, type ReferenceCard } from '../lib/referenceCards'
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

export interface DecideRequestInput {
  request: string
  approve: boolean
  reason?: string
  clientRequestId?: string
}

export interface DecideRequestOutcome {
  error?: string
  code?: string
  status?: number
  /** 409 details.actual projected as a request state (others just decided it). */
  actual?: RequestState
  /** Server-derived state returned on success for immediate request rendering. */
  state?: RequestState
  /** Returned decision message merged into the room timeline. */
  message?: Message
}

/** Messages loaded when a room opens on its newest page (T7 default 50). */
const INITIAL_MESSAGES = 50
/** Messages loaded per scroll-up / catch-up page. */
const EARLIER_MESSAGES = 50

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
  // Newer history beyond the loaded window (true for an around/deep-link window
  // or a reconnect page that did not reach latestSeq).
  const hasLaterByRoom = ref<Record<string, boolean>>({})
  // First unread seq from an unpositioned newest-page response (CoS Chat).
  const unreadFromSeqByRoom = ref<Record<string, number>>({})
  // Thread replies fetched for a deep-linked thread whose root/replies sit
  // outside the loaded room window. Kept as a view overlay so the main
  // window bounds/cursors stay untouched; mergeMessage removes an entry once
  // the same reply arrives through a room page or SSE.
  const threadExtrasByRoom = ref<Record<string, Record<string, ChatMessage>>>({})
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

  /** Messages for conversation views: the room window plus thread deep-link extras. */
  function messagesForView(roomId: string): ChatMessage[] {
    const base = messagesOf(roomId)
    const extras = threadExtrasByRoom.value[roomId]
    if (!extras) return base
    const seen = new Set(base.map((message) => message.id))
    const extra = Object.values(extras).filter((message) => message.id && !seen.has(message.id))
    if (!extra.length) return base
    return [...base, ...extra].sort((a, b) =>
      a.seq > 0 && b.seq > 0 ? a.seq - b.seq : 0,
    )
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

  function hasLaterMessages(roomId: string): boolean {
    return hasLaterByRoom.value[roomId] === true
  }

  function unreadFromSeqOf(roomId: string | undefined): number {
    if (!roomId) return 0
    return unreadFromSeqByRoom.value[roomId] ?? 0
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
    if (threadExtrasByRoom.value[roomId]?.[message.id]) {
      delete threadExtrasByRoom.value[roomId][message.id]
    }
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
   * Open a room on its newest page (T7 first-screen contract): an unpositioned
   * GET returns the latest page and advances the boss cursor, surfacing
   * `unreadFromSeq` for CoS Chat's unread divider. Explicit `afterSeq` stays
   * incremental (one page, merge only) for callers that need the old shape.
   */
  async function loadMessages(
    roomId: string,
    options: { afterSeq?: number; limit?: number } = {},
  ): Promise<MessagePage | undefined> {
    if (options.afterSeq !== undefined) {
      return loadAfter(roomId, { afterSeq: options.afterSeq, limit: options.limit })
    }
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    restoreOutbox(roomId)
    try {
      const limit = options.limit ?? INITIAL_MESSAGES
      const page = await listMessages(roomId, { limit })
      for (const message of page.messages) mergeMessage(roomId, message)
      if (page.room) upsertRoom(page.room)
      const earliest = earliestSeqOf(roomId)
      const loadedMax = latestSeqOf(roomId)
      historySettledByRoom.value[roomId] =
        page.messages.length < limit || earliest <= 1 || page.messages.length === 0
      hasLaterByRoom.value[roomId] = page.latestSeq > loadedMax
      unreadFromSeqByRoom.value[roomId] =
        page.unreadFromSeq !== undefined ? Math.max(0, page.unreadFromSeq) : 0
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

  /**
   * Load the next page after the highest loaded seq (`afterSeq`), merging new
   * messages without replacing the window or clearing optimistic tail entries.
   * Used for reconnect catch-up and for scrolling down from an around window.
   */
  async function loadAfter(
    roomId: string,
    options: { limit?: number; afterSeq?: number } = {},
  ): Promise<MessagePage | undefined> {
    const limit = options.limit ?? EARLIER_MESSAGES
    const cursor = options.afterSeq ?? latestSeqOf(roomId)
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      const page = await listMessages(roomId, {
        ...(cursor > 0 ? { afterSeq: cursor } : {}),
        limit,
      })
      for (const message of page.messages) mergeMessage(roomId, message)
      if (page.room) upsertRoom(page.room)
      const loadedMax = latestSeqOf(roomId)
      const roomLatest = Math.max(page.latestSeq, roomsById.value[roomId]?.latestSeq ?? 0)
      const progressed = cursor <= 0 || loadedMax > cursor
      hasLaterByRoom.value[roomId] =
        page.messages.length >= limit && progressed && loadedMax < roomLatest
      return page
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
      return undefined
    } finally {
      loadingMessages.value[roomId] = false
    }
  }

  /** Incremental refresh used by SSE reconnect catch-up (never a full reload). */
  async function syncMessages(roomId: string, limit = EARLIER_MESSAGES): Promise<void> {
    await loadAfter(roomId, { limit })
  }

  /**
   * Load one earlier page before the loaded window (`beforeSeq` = earliest loaded
   * seq). Pages merge into the existing list and never move the newest cursor.
   */
  async function loadEarlier(
    roomId: string,
    options: { limit?: number } = {},
  ): Promise<MessagePage | undefined> {
    if (loadingEarlier.value[roomId] || !hasEarlierMessages(roomId)) return undefined
    loadingEarlier.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      const limit = options.limit ?? EARLIER_MESSAGES
      const before = earliestSeqOf(roomId)
      if (before <= 1) {
        historySettledByRoom.value[roomId] = true
        return undefined
      }
      const page = await listMessages(roomId, { beforeSeq: before, limit })
      for (const message of page.messages) mergeMessage(roomId, message)
      if (page.room) upsertRoom(page.room)
      const after = earliestSeqOf(roomId)
      // Short page, reached seq 1, or no progress: nothing earlier remains.
      if (page.messages.length < limit || after <= 1 || after >= before) {
        historySettledByRoom.value[roomId] = true
      }
      return page
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
      return undefined
    } finally {
      loadingEarlier.value[roomId] = false
    }
  }

  /**
   * Replace the loaded window with an around window centred on a message id or
   * seq (limit 51 by default: 25 before + anchor + 25 after). Returns false
   * when the anchor cannot be found (empty response) so the page can hint and
   * return to the newest window. Local pending/failed optimistic messages are
   * kept; the window bounds drive both earlier and later pagination.
   */
  function applyWindowPage(roomId: string, page: MessagePage): void {
    const previous = messagesByRoom.value[roomId] ?? []
    const localPending = previous.filter(
      (message) => (message.pending || message.failed) && message.seq === 0,
    )
    const list: ChatMessage[] = page.messages.map((message) => ({ ...message }))
    for (const local of localPending) {
      const alreadyReturned = list.some(
        (message) =>
          message.id === local.id ||
          (local.clientRequestId !== undefined &&
            message.clientRequestId !== undefined &&
            (message.clientRequestId === local.clientRequestId ||
              message.clientRequestId.startsWith(`${local.clientRequestId}#`))),
      )
      if (!alreadyReturned) list.push(local)
    }
    sortMessages(list)
    messagesByRoom.value[roomId] = list
    if (page.room) upsertRoom(page.room)
    const seqs = page.messages.map((message) => message.seq).filter((seq) => seq > 0)
    const minSeq = seqs.length ? Math.min(...seqs) : 0
    const maxSeq = seqs.length ? Math.max(...seqs) : 0
    earliestSeqByRoom.value[roomId] = minSeq
    latestSeqByRoom.value[roomId] = maxSeq
    historySettledByRoom.value[roomId] = minSeq <= 1
    const roomLatest = Math.max(page.latestSeq, roomsById.value[roomId]?.latestSeq ?? 0)
    hasLaterByRoom.value[roomId] = maxSeq > 0 && maxSeq < roomLatest
  }

  async function loadAround(
    roomId: string,
    options: { messageId?: string; aroundSeq?: number; limit?: number } = {},
  ): Promise<boolean> {
    const hasAnchor =
      Boolean(options.messageId) ||
      (typeof options.aroundSeq === 'number' && options.aroundSeq > 0)
    if (!hasAnchor) return false
    const limit = options.limit ?? 51
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      const page = await listMessages(roomId, {
        ...(options.messageId ? { aroundMessageId: options.messageId } : {}),
        ...(options.aroundSeq && options.aroundSeq > 0 ? { aroundSeq: options.aroundSeq } : {}),
        limit,
      })
      if (!page.messages.length) return false
      applyWindowPage(roomId, page)
      return true
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
      return false
    } finally {
      loadingMessages.value[roomId] = false
    }
  }

  /**
   * Load a deep-linked thread whose root/replies are outside the current room
   * window (for example `/rooms/{room}?thread={reply-id}` after a refresh):
   * fetch that thread's replies, centre the room window on the root message,
   * and keep the replies as a view overlay (deduped against room pages).
   * Returns false when the root cannot be loaded.
   */
  async function loadThread(roomId: string, threadId: string): Promise<boolean> {
    if (!threadId) return false
    loadingMessages.value[roomId] = true
    messagesError.value[roomId] = ''
    try {
      let threadPage = await listMessages(roomId, { threadRootId: threadId, limit: 200 })
      let replies = threadPage.messages.filter((message) => Boolean(message.threadRootId))
      if (replies.length >= 200 && !replies.some((message) => message.id === threadId)) {
        // Very long thread and the deep link points at an older reply: fetch
        // the reply's own neighbourhood inside the thread.
        threadPage = await listMessages(roomId, {
          threadRootId: threadId,
          aroundMessageId: threadId,
          limit: 51,
        })
        replies = threadPage.messages.filter((message) => Boolean(message.threadRootId))
      }
      const rootId = replies[0]?.threadRootId || threadId
      const rootPage = await listMessages(roomId, { aroundMessageId: rootId, limit: 51 })
      if (!rootPage.messages.length) return false
      applyWindowPage(roomId, rootPage)
      if (replies.length) {
        const extra = threadExtrasByRoom.value[roomId] ?? (threadExtrasByRoom.value[roomId] = {})
        for (const reply of replies) {
          if (reply.id) extra[reply.id] = { ...reply }
        }
      }
      return true
    } catch (cause) {
      messagesError.value[roomId] = errorMessage(cause)
      return false
    } finally {
      loadingMessages.value[roomId] = false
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
    // locally yet: an outcome update must not raise the room unread counter.
    if (options.countUnread === false) return
    // The boss's own messages advance the boss cursor server-side; everything
    // else raises the room entry counter until the room is read.
    if (!isNew || message.author === 'boss' || message.authorKind === 'boss') return
    // Closed rooms are historical: a late message update must not light an
    // unread dot for a room the Boss can no longer open from the UI.
    if (roomsById.value[roomId]?.status === 'closed') return
    setUnread(roomId, unreadOf(roomId) + 1)
  }

  function applyRoomUpdate(data: Record<string, unknown>): void {
    const rawRoom = pick(data, 'room') ?? data
    const room = normalizeRoom(rawRoom)
    if (room.id) upsertRoom(room)
  }

  function applyRoomClosed(data: Record<string, unknown>): void {
    const rawRoom = pick(data, 'room')
    if (rawRoom && typeof rawRoom === 'object') {
      const room = normalizeRoom(rawRoom)
      if (room.id) {
        upsertRoom({ ...room, status: 'closed' })
        return
      }
    }
    const roomId = pickString(data, 'roomId', 'room_id', 'id')
    if (!roomId) return
    const existing = roomsById.value[roomId]
    if (existing) {
      roomsById.value[roomId] = { ...existing, status: 'closed' }
    }
  }

  async function sendText(
    roomId: string,
    text: string,
    options: {
      mentions?: string[]
      issueRefs?: ComposerIssueRef[]
      threadRootId?: string
      images?: ChatImage[]
      reference?: ReferenceCard
      /** Additive structured message data (e.g. CoS project context). */
      data?: Record<string, unknown>
      viewId?: string
      viewUrl?: string
    } = {},
  ): Promise<string | null> {
    const trimmed = text.trim()
    // Messages store references only: id + url (the hub re-validates the url).
    const images: ChatImage[] = (options.images ?? []).map((image) => ({ id: image.id, url: image.url }))
    const reference = options.reference
    if (!trimmed && !images.length && !reference) return null
    const clientRequestId = newClientRequestId()
    const data: Record<string, unknown> = { ...(options.data ?? {}) }
    if (images.length) data.images = images
    if (reference) data.ref = referenceData(reference)
    if (options.issueRefs?.length) {
      data.issueRefs = options.issueRefs.map((ref) => ({
        number: ref.number,
        projectId: ref.projectId,
        issueId: ref.issueId,
        ...(ref.title ? { title: ref.title } : {}),
        ...(ref.status ? { status: ref.status } : {}),
      }))
    }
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
      ...(options.viewId ? { viewId: options.viewId } : {}),
      ...(options.viewUrl ? { viewUrl: options.viewUrl } : {}),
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
        ...(options.viewId ? { viewId: options.viewId } : {}),
        ...(options.viewUrl ? { viewUrl: options.viewUrl } : {}),
      })
      confirmLocal(roomId, clientRequestId, message)
      return null
    } catch (cause) {
      failLocal(roomId, clientRequestId, errorMessage(cause))
      return errorMessage(cause)
    }
  }

  function requestDecisionText(message: Message | undefined): string {
    if (!message) return ''
    let out = ''
    for (const part of message.content ?? []) {
      if (typeof part === 'string') out += part
    }
    return out.trim()
  }

  /** Replace the server-derived request projection on a loaded request message. */
  function updateRequestProjection(roomId: string, requestId: string, next: RequestState): void {
    const list = messagesByRoom.value[roomId]
    if (!list) return
    const index = list.findIndex((item) => item.id === requestId)
    if (index < 0) return
    const current = list[index]!
    const existing = current.requests ?? []
    let updated: RequestState[]
    if (existing.length) {
      updated = existing.map((state) => {
        const merged: RequestState = { ...state, ...next }
        delete merged.pendingWith
        return merged
      })
    } else {
      const requestParts = (current.content ?? []).filter(
        (part) => Boolean(part) && typeof part === 'object' && (part as { type?: string }).type === 'request',
      ).length
      updated = Array.from({ length: Math.max(1, requestParts) }, () => {
        const state: RequestState = { ...next }
        delete state.pendingWith
        return state
      })
    }
    list.splice(index, 1, { ...current, requests: updated })
  }

  /**
   * Boss approve/reject a request via the T5 decision content message. The
   * returned decision message is merged into the timeline and the request
   * message's server projection is updated (also authoritative `message.updated`
   * updates replace it later). 409 CONFLICT returns `details.actual` so the card
   * can show who already decided.
   */
  async function decideRequest(roomId: string, input: DecideRequestInput): Promise<DecideRequestOutcome> {
    const clientRequestId = input.clientRequestId || newClientRequestId()
    const request = input.request.trim()
    const reason = input.reason?.trim() ?? ''
    try {
      const message = await apiSendRequestDecision(roomId, {
        request,
        approve: input.approve,
        ...(input.approve ? {} : { reason }),
        clientRequestId,
      })
      if (message) mergeMessage(roomId, message)
      const summary =
        message?.decisions?.find((item) => item.request === request) ?? message?.decisions?.[0]
      const existing = messagesOf(roomId).find((item) => item.id === request)?.requests?.[0]
      const fallbackActor: RequestActor = { id: 'boss', name: 'Boss', role: 'boss', isBoss: true }
      const decidedBy = summary?.decidedBy ?? existing?.decidedBy ?? fallbackActor
      const decidedAt = message?.ts ?? new Date().toISOString()
      const decisionReason = reason || requestDecisionText(message)
      const state: RequestState = {
        status: input.approve ? 'approved' : 'rejected',
        decidedBy,
        decidedAt,
        ...(message?.id ? { decisionMessageId: message.id } : {}),
        ...(decisionReason ? { reason: decisionReason } : {}),
        ...(existing?.result ? { result: existing.result } : {}),
      }
      updateRequestProjection(roomId, request, state)
      return { ...(message ? { message } : {}), state }
    } catch (cause) {
      const error = cause as { code?: unknown; status?: unknown; details?: unknown }
      const details = asRecord(error.details)
      const rawActual = asRecord(details.actual)
      const actual =
        Object.keys(rawActual).length > 0 ? normalizeRequestState(rawActual) : undefined
      const status = typeof error.status === 'number' ? error.status : undefined
      const code = typeof error.code === 'string' ? error.code : undefined
      if (actual) {
        if (typeof rawActual.approve === 'boolean') {
          ;(actual as RequestState & { approve?: boolean }).approve = rawActual.approve
        }
        updateRequestProjection(roomId, request, actual)
      }
      return {
        error: errorMessage(cause),
        ...(code ? { code } : {}),
        ...(status !== undefined ? { status } : {}),
        ...(actual ? { actual } : {}),
      }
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
        kind: 'text',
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
    threadExtrasByRoom.value = {}
    latestSeqByRoom.value = {}
    earliestSeqByRoom.value = {}
    historySettledByRoom.value = {}
    loadingEarlier.value = {}
    hasLaterByRoom.value = {}
    unreadFromSeqByRoom.value = {}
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
    hasLaterByRoom,
    unreadFromSeqByRoom,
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
    messagesForView,
    latestSeqOf,
    earliestSeqOf,
    hasEarlierMessages,
    hasLaterMessages,
    loadingEarlier,
    unreadFromSeqOf,
    unreadOf,
    setUnread,
    roomsOf,
    upsertRoom,
    loadAllRooms,
    loadAgentRooms,
    loadRoom,
    loadMessages,
    loadAfter,
    loadAround,
    loadThread,
    syncMessages,
    loadEarlier,
    applyIncomingMessage,
    applyRoomUpdate,
    applyRoomClosed,
    restoreOutbox,
    sendText,
    decideRequest,
    retry,
    deleteLocal,
    closeRoom,
    reset,
  }
})
