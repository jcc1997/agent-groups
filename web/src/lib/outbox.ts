/**
 * Per-room outbox for optimistic messages that have not been confirmed by
 * the Hub (pending or failed sends).
 *
 * Stored in localStorage under `ag.outbox.<roomId>` as a versioned envelope:
 *   { v: 1, messages: [OutboxMessage] }
 * Storage failures degrade to an in-memory map so sending still works.
 * Malformed records are ignored (never thrown) so a corrupt cache cannot
 * break a room.
 */

import type { ChatMessage, MessageContent, MessageContentObject } from '../api/types'
import { parseChatImages, type ChatImage } from './chatImages'
import { parseReference, referenceData, type ReferenceCard } from './referenceCards'

export const OUTBOX_STORAGE_PREFIX = 'ag.outbox.'
export const OUTBOX_STORAGE_VERSION = 1
/** Reason shown for a message that was still pending when the page refreshed. */
export const OUTBOX_RESTORED_ERROR = '刷新前还没发出去，点重试'

export interface OutboxMessage {
  id: string
  kind: string
  content: MessageContent[]
  data: Record<string, unknown>
  images: ChatImage[]
  reference: ReferenceCard | null
  mentions: string[]
  threadRootId?: string
  clientRequestId: string
  ts: string
  errorText?: string
  failed: boolean
  pending: boolean
}

interface StoredOutbox {
  v: number
  messages: unknown[]
}

const memory = new Map<string, OutboxMessage[]>()
const memoryOnly = new Set<string>()

export function outboxStorageKey(roomId: string): string {
  return `${OUTBOX_STORAGE_PREFIX}${roomId}`
}

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {}
}

function pickString(record: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  return ''
}

function optionalString(record: Record<string, unknown>, ...keys: string[]): string | undefined {
  return pickString(record, ...keys) || undefined
}

/** Hub may suffix an echoed request id (`<id>#<n>`); treat those as the same send. */
export function sameClientRequestId(a: string | undefined, b: string | undefined): boolean {
  if (!a || !b) return false
  return a === b || a.startsWith(`${b}#`) || b.startsWith(`${a}#`)
}

function cloneMessages(messages: OutboxMessage[]): OutboxMessage[] {
  return messages.map((message) => ({
    ...message,
    content: [...message.content],
    data: { ...message.data },
    images: message.images.map((image) => ({ ...image })),
    reference: message.reference ? { ...message.reference } : null,
    mentions: [...message.mentions],
  }))
}

function normalizeContent(value: unknown): MessageContent[] {
  if (!Array.isArray(value)) return []
  const out: MessageContent[] = []
  for (const part of value) {
    if (typeof part === 'string') out.push(part)
    else if (part && typeof part === 'object' && !Array.isArray(part)) {
      const record = part as Record<string, unknown>
      if (typeof record.type === 'string') out.push({ ...(record as MessageContentObject) })
    }
  }
  return out
}

function normalizeStoredEntry(value: unknown): OutboxMessage | null {
  const record = asRecord(value)
  const clientRequestId = pickString(record, 'clientRequestId')
  const kind = pickString(record, 'kind')
  if (!clientRequestId || !kind) return null
  const data = asRecord(record.data)
  const images = parseChatImages(record.images ?? data.images)
  const reference =
    parseReference(record.reference) ?? parseReference(data.ref) ?? null
  const mentions = Array.isArray(record.mentions)
    ? record.mentions.filter((item): item is string => typeof item === 'string' && Boolean(item))
    : []
  return {
    id: pickString(record, 'id') || `local_${clientRequestId}`,
    kind,
    content: normalizeContent(record.content),
    data,
    images,
    reference,
    mentions,
    threadRootId: optionalString(record, 'threadRootId'),
    clientRequestId,
    ts: pickString(record, 'ts'),
    errorText: optionalString(record, 'errorText'),
    failed: Boolean(record.failed),
    pending: Boolean(record.pending),
  }
}

function parseStored(raw: string): OutboxMessage[] {
  try {
    const parsed = JSON.parse(raw) as unknown
    const envelope = asRecord(parsed) as unknown as StoredOutbox
    if (envelope.v !== OUTBOX_STORAGE_VERSION || !Array.isArray(envelope.messages)) return []
    const out: OutboxMessage[] = []
    for (const item of envelope.messages) {
      const entry = normalizeStoredEntry(item)
      if (entry) out.push(entry)
    }
    return out
  } catch {
    return []
  }
}

function serializeMessage(message: OutboxMessage): Record<string, unknown> {
  return {
    id: message.id,
    kind: message.kind,
    content: message.content,
    data: message.data,
    images: message.images,
    reference: message.reference ? referenceData(message.reference) : null,
    mentions: message.mentions,
    threadRootId: message.threadRootId,
    clientRequestId: message.clientRequestId,
    ts: message.ts,
    errorText: message.errorText,
    failed: message.failed,
    pending: message.pending,
  }
}

function storeMessages(roomId: string, messages: OutboxMessage[]): void {
  const key = outboxStorageKey(roomId)
  const copy = cloneMessages(messages)
  if (!copy.length) {
    memory.delete(roomId)
    memoryOnly.delete(roomId)
    try {
      localStorage.removeItem(key)
    } catch {
      // storage unavailable: nothing persisted
    }
    return
  }
  memory.set(roomId, copy)
  try {
    const envelope: StoredOutbox = {
      v: OUTBOX_STORAGE_VERSION,
      messages: copy.map(serializeMessage),
    }
    localStorage.setItem(key, JSON.stringify(envelope))
    memoryOnly.delete(roomId)
  } catch {
    memoryOnly.add(roomId)
  }
}

export function readOutbox(roomId: string): OutboxMessage[] {
  if (!roomId) return []
  if (memoryOnly.has(roomId)) return cloneMessages(memory.get(roomId) ?? [])
  try {
    const raw = localStorage.getItem(outboxStorageKey(roomId))
    if (raw === null) {
      memory.delete(roomId)
      return []
    }
    const parsed = parseStored(raw)
    if (parsed.length) memory.set(roomId, cloneMessages(parsed))
    return parsed
  } catch {
    return cloneMessages(memory.get(roomId) ?? [])
  }
}

function entryFromMessage(message: ChatMessage): OutboxMessage | null {
  const clientRequestId = message.clientRequestId?.trim()
  if (!clientRequestId) return null
  const data = asRecord(message.data)
  const images = parseChatImages(message.images ?? data.images)
  const reference = message.reference ?? null
  return {
    id: message.id || `local_${clientRequestId}`,
    kind: message.kind || 'text',
    content: normalizeContent(message.content),
    data: { ...data },
    images,
    reference: reference ? { ...reference } : null,
    mentions: (message.mentions ?? []).filter(Boolean),
    threadRootId: message.threadRootId,
    clientRequestId,
    ts: message.ts || new Date().toISOString(),
    errorText: message.errorText,
    failed: Boolean(message.failed),
    pending: Boolean(message.pending),
  }
}

/** Insert or replace one optimistic message in the room's outbox. */
export function putOutboxMessage(roomId: string, message: ChatMessage): void {
  if (!roomId) return
  const entry = entryFromMessage(message)
  if (!entry) return
  const list = readOutbox(roomId)
  const index = list.findIndex((item) => sameClientRequestId(item.clientRequestId, entry.clientRequestId))
  if (index >= 0) list.splice(index, 1, entry)
  else list.push(entry)
  storeMessages(roomId, list)
}

/** Patch the state/reason of one outbox entry (retry start / failure). */
export function updateOutboxMessage(
  roomId: string,
  clientRequestId: string,
  patch: { pending?: boolean; failed?: boolean; errorText?: string },
): void {
  if (!roomId) return
  const list = readOutbox(roomId)
  let changed = false
  for (const entry of list) {
    if (!sameClientRequestId(entry.clientRequestId, clientRequestId)) continue
    if ('pending' in patch) entry.pending = Boolean(patch.pending)
    if ('failed' in patch) entry.failed = Boolean(patch.failed)
    if ('errorText' in patch) entry.errorText = patch.errorText || undefined
    changed = true
  }
  if (changed) storeMessages(roomId, list)
}

/** Drop one outbox entry by its client request id (confirmed/echoed/deleted). */
export function removeOutboxMessage(roomId: string, clientRequestId: string): void {
  if (!roomId) return
  const list = readOutbox(roomId)
  const next = list.filter((item) => !sameClientRequestId(item.clientRequestId, clientRequestId))
  if (next.length !== list.length) storeMessages(roomId, next)
}

/** Drop one outbox entry by its local message id (fallback when no request id). */
export function removeOutboxEntryById(roomId: string, id: string): void {
  if (!roomId) return
  const list = readOutbox(roomId)
  const next = list.filter((item) => item.id !== id)
  if (next.length !== list.length) storeMessages(roomId, next)
}

export function clearOutbox(roomId: string): void {
  if (!roomId) return
  storeMessages(roomId, [])
}

/** Convert a stored outbox record back into a retryable optimistic ChatMessage. */
export function outboxMessageToChat(entry: OutboxMessage): ChatMessage {
  const errorText = entry.errorText || OUTBOX_RESTORED_ERROR
  return {
    id: entry.id || `local_${entry.clientRequestId}`,
    seq: 0,
    author: 'boss',
    authorName: '你',
    authorKind: 'boss',
    kind: entry.kind,
    content: entry.content,
    data: entry.data,
    ...(entry.images.length ? { images: entry.images } : {}),
    ...(entry.reference ? { reference: entry.reference } : {}),
    mentions: entry.mentions.length ? entry.mentions : undefined,
    threadRootId: entry.threadRootId,
    ts: entry.ts,
    clientRequestId: entry.clientRequestId,
    pending: false,
    failed: true,
    errorText,
  }
}

/** Force storage-backed reads even after a test stubs storage unavailable. */
export function resetOutboxCacheForTests(): void {
  memory.clear()
  memoryOnly.clear()
}
