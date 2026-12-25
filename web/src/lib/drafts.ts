/**
 * Per-room composer drafts.
 *
 * Two storage layers share this module:
 * - Legacy plain-text drafts (`getDraft` / `setDraft`, aliases `readDraft` /
 *   `writeDraft`) stay under `ag.draft.<scope>` for old textarea callers.
 * - Structured room drafts live under `ag.draft.v2.<scope>` (scope = roomId)
 *   as a versioned envelope:
 *     { v: 1, html, images: ChatImage[], reference: ReferenceCard|null, mentions? }
 *
 * Structured drafts are validated on read: bad JSON, unknown versions and
 * malformed images/references are discarded without throwing. Drafts survive
 * route changes and refreshes; storage failures degrade to an in-memory map.
 */

import { parseChatImages, type ChatImage } from './chatImages'
import { parseReference, referenceData, type ReferenceCard } from './referenceCards'

const PREFIX = 'ag.draft.'
const ROOM_PREFIX = 'ag.draft.v2.'
export const DRAFT_STORAGE_VERSION = 1

export interface RoomDraft {
  html: string
  images: ChatImage[]
  reference: ReferenceCard | null
  mentions?: string[]
}

const memory = new Map<string, string>()
const roomMemory = new Map<string, RoomDraft>()
const roomMemoryOnly = new Set<string>()

function storageKey(scope: string): string {
  return `${PREFIX}${scope}`
}

export function roomDraftStorageKey(scope: string): string {
  return `${ROOM_PREFIX}${scope}`
}

/* ------------------------------ legacy text ------------------------------ */

export function getDraft(scope: string): string {
  try {
    const stored = localStorage.getItem(storageKey(scope))
    if (stored !== null) return stored
  } catch {
    // storage unavailable: fall through to memory
  }
  return memory.get(scope) ?? ''
}

export function setDraft(scope: string, value: string): void {
  if (value) memory.set(scope, value)
  else memory.delete(scope)
  try {
    if (value) localStorage.setItem(storageKey(scope), value)
    else localStorage.removeItem(storageKey(scope))
  } catch {
    // storage unavailable: drafts stay in memory only
  }
}

/** Existing web callers (A–F pages) use read/write naming. */
export const readDraft = getDraft
export const writeDraft = setDraft

/* --------------------------- structured room draft ----------------------- */

export function emptyRoomDraft(): RoomDraft {
  return { html: '', images: [], reference: null }
}

export function isRoomDraftEmpty(draft: RoomDraft): boolean {
  return draft.html === '' && draft.images.length === 0 && draft.reference === null
}

function cloneImage(image: ChatImage): ChatImage {
  const copy: ChatImage = { url: image.url }
  if (image.id) copy.id = image.id
  if (image.sha256) copy.sha256 = image.sha256
  if (typeof image.size === 'number') copy.size = image.size
  if (image.contentType) copy.contentType = image.contentType
  return copy
}

function cloneDraft(draft: RoomDraft): RoomDraft {
  const copy: RoomDraft = {
    html: typeof draft.html === 'string' ? draft.html : '',
    images: (draft.images ?? []).map(cloneImage),
    reference: draft.reference ? { ...draft.reference } : null,
  }
  const mentions = (draft.mentions ?? []).filter((item): item is string => typeof item === 'string' && Boolean(item))
  if (mentions.length) copy.mentions = mentions
  return copy
}

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : {}
}

function parseRoomDraft(raw: string): RoomDraft | null {
  try {
    const parsed = JSON.parse(raw) as unknown
    const record = asRecord(parsed)
    if (record.v !== DRAFT_STORAGE_VERSION) return null
    if (typeof record.html !== 'string') return null
    const images = parseChatImages(record.images)
    const reference = parseReference(record.reference) ?? null
    const mentions = Array.isArray(record.mentions)
      ? record.mentions.filter((item): item is string => typeof item === 'string' && Boolean(item))
      : []
    const draft: RoomDraft = { html: record.html, images, reference }
    if (mentions.length) draft.mentions = mentions
    return draft
  } catch {
    return null
  }
}

function serializeRoomDraft(draft: RoomDraft): Record<string, unknown> {
  return {
    v: DRAFT_STORAGE_VERSION,
    html: draft.html,
    images: draft.images.map(cloneImage),
    reference: draft.reference ? referenceData(draft.reference) : null,
    ...(draft.mentions?.length ? { mentions: draft.mentions } : {}),
  }
}

export function readRoomDraft(scope: string): RoomDraft {
  if (!scope) return emptyRoomDraft()
  const key = roomDraftStorageKey(scope)
  if (roomMemoryOnly.has(scope)) return cloneDraft(roomMemory.get(scope) ?? emptyRoomDraft())
  try {
    const raw = localStorage.getItem(key)
    if (raw === null) {
      roomMemory.delete(scope)
      return emptyRoomDraft()
    }
    const draft = parseRoomDraft(raw)
    if (!draft) {
      // Corrupt/incompatible data: drop it instead of breaking the room.
      try {
        localStorage.removeItem(key)
      } catch {
        // ignore cleanup failure
      }
      roomMemory.delete(scope)
      return emptyRoomDraft()
    }
    return cloneDraft(draft)
  } catch {
    return cloneDraft(roomMemory.get(scope) ?? emptyRoomDraft())
  }
}

export function writeRoomDraft(scope: string, draft: RoomDraft): void {
  if (!scope) return
  const key = roomDraftStorageKey(scope)
  const clean = cloneDraft({
    ...draft,
    images: parseChatImages(draft.images ?? []),
    reference: draft.reference ? parseReference(referenceData(draft.reference)) ?? null : null,
  })
  if (isRoomDraftEmpty(clean)) {
    roomMemory.delete(scope)
    roomMemoryOnly.delete(scope)
    try {
      localStorage.removeItem(key)
    } catch {
      // storage unavailable: nothing to clear
    }
    return
  }
  roomMemory.set(scope, clean)
  try {
    localStorage.setItem(key, JSON.stringify(serializeRoomDraft(clean)))
    roomMemoryOnly.delete(scope)
  } catch {
    roomMemoryOnly.add(scope)
  }
}

export function clearRoomDraft(scope: string): void {
  writeRoomDraft(scope, emptyRoomDraft())
}

export function resetDraftCacheForTests(): void {
  memory.clear()
  roomMemory.clear()
  roomMemoryOnly.clear()
}
