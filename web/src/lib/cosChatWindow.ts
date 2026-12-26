import { COS_CHAT_DOCK_WIDTH } from '../stores/cosChatLayout'

/** Local-only floating window geometry for CoS Chat (PRD 6.2). */
export const COS_CHAT_WINDOW_STORAGE_KEY = 'ag.cosChat.window.v1'
export const COS_CHAT_MIN_WIDTH = 320
export const COS_CHAT_MIN_HEIGHT = 320
/** Space reserved below the window for the underlying room's composer. */
export const COS_CHAT_BOTTOM_RESERVE = 80
export const COS_CHAT_TOP_OFFSET = 64

export interface ChatWindowRect {
  x: number
  y: number
  width: number
  height: number
}

export interface ChatViewport {
  width: number
  height: number
}

export function currentViewport(): ChatViewport {
  if (typeof window === 'undefined') return { width: 1280, height: 800 }
  const width = Number(window.innerWidth) || 1280
  const height = Number(window.innerHeight) || 800
  return { width, height }
}

/** Default: docked to the right, 380px wide, leaving the bottom composer row. */
export function defaultChatWindowRect(viewport: ChatViewport = currentViewport()): ChatWindowRect {
  const vw = Math.max(1, Math.round(viewport.width))
  const vh = Math.max(1, Math.round(viewport.height))
  const width = Math.min(COS_CHAT_DOCK_WIDTH, vw)
  const top = Math.min(COS_CHAT_TOP_OFFSET, Math.max(0, vh - Math.min(COS_CHAT_MIN_HEIGHT, vh)))
  const availableHeight = Math.max(1, vh - top - COS_CHAT_BOTTOM_RESERVE)
  const height = Math.min(vh - top, Math.max(Math.min(COS_CHAT_MIN_HEIGHT, vh), availableHeight))
  return clampChatWindowRect(
    { x: vw - width, y: top, width, height },
    { width: vw, height: vh },
  )
}

/** Clamp a saved/dragged rect fully inside the viewport. */
export function clampChatWindowRect(rect: ChatWindowRect, viewport: ChatViewport = currentViewport()): ChatWindowRect {
  const vw = Math.max(1, Math.round(viewport.width))
  const vh = Math.max(1, Math.round(viewport.height))
  const minWidth = Math.min(COS_CHAT_MIN_WIDTH, vw)
  const minHeight = Math.min(COS_CHAT_MIN_HEIGHT, vh)
  const requestedWidth = Number.isFinite(rect.width) ? rect.width : COS_CHAT_DOCK_WIDTH
  const requestedHeight = Number.isFinite(rect.height) ? rect.height : minHeight
  const width = Math.min(vw, Math.max(minWidth, Math.round(requestedWidth)))
  const height = Math.min(vh, Math.max(minHeight, Math.round(requestedHeight)))
  const rawX = Number.isFinite(rect.x) ? rect.x : vw - width
  const rawY = Number.isFinite(rect.y) ? rect.y : 0
  const x = Math.min(Math.max(0, Math.round(rawX)), Math.max(0, vw - width))
  const y = Math.min(Math.max(0, Math.round(rawY)), Math.max(0, vh - height))
  return { x, y, width, height }
}

function parseStoredRect(raw: string): ChatWindowRect | null {
  try {
    const value = JSON.parse(raw) as Record<string, unknown>
    if (!value || typeof value !== 'object') return null
    const x = Number(value.x)
    const y = Number(value.y)
    const width = Number(value.width)
    const height = Number(value.height)
    if (![x, y, width, height].every((item) => Number.isFinite(item))) return null
    return { x, y, width, height }
  } catch {
    return null
  }
}

function defaultStorage(): Storage | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage : null
  } catch {
    return null
  }
}

/** Read saved geometry; unavailable/corrupt storage degrades to the default. */
export function readChatWindowRect(
  viewport: ChatViewport = currentViewport(),
  storage: Storage | null = defaultStorage(),
): ChatWindowRect {
  try {
    const raw = storage?.getItem(COS_CHAT_WINDOW_STORAGE_KEY)
    if (raw) {
      const parsed = parseStoredRect(raw)
      if (parsed) return clampChatWindowRect(parsed, viewport)
    }
  } catch {
    // localStorage can be blocked (privacy mode/iframe); use the default.
  }
  return defaultChatWindowRect(viewport)
}

/** Persist geometry; storage failures are ignored (the window still works). */
export function writeChatWindowRect(
  rect: ChatWindowRect,
  storage: Storage | null = defaultStorage(),
): boolean {
  try {
    if (!storage) return false
    storage.setItem(COS_CHAT_WINDOW_STORAGE_KEY, JSON.stringify(rect))
    return true
  } catch {
    return false
  }
}

export const loadChatWindowRect = readChatWindowRect
export const saveChatWindowRect = writeChatWindowRect
