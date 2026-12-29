/**
 * Room-page sidebar preferences persisted in localStorage.
 *
 * The room list column (`.leader-index`) can be resized by dragging its
 * handle and expanded/collapsed into the icon rail. Both choices survive a
 * reload; missing or corrupt values fall back to the defaults so a bad store
 * can never break the layout.
 */

export const ROOM_SIDEBAR_WIDTH_KEY = 'ag.roomSidebarWidth'
export const ROOM_LIST_COLLAPSED_KEY = 'ag.roomListCollapsed'
export const NAV_SIDEBAR_WIDTH_KEY = 'ag.navSidebarWidth'

/** Matches the room list's current narrow width (`min(420px, 42%)`). */
export const ROOM_SIDEBAR_WIDTH_DEFAULT = 420
export const ROOM_SIDEBAR_WIDTH_MIN = 200
export const ROOM_SIDEBAR_WIDTH_MAX = 520

/** Matches DesktopShell's history: default 208, drag range 56–320. */
export const NAV_SIDEBAR_WIDTH_DEFAULT = 208
export const NAV_SIDEBAR_WIDTH_MIN = 56
export const NAV_SIDEBAR_WIDTH_MAX = 320

/** Clamp an arbitrary number into the allowed sidebar width range. */
export function clampRoomSidebarWidth(value: number): number {
  if (!Number.isFinite(value)) return ROOM_SIDEBAR_WIDTH_DEFAULT
  return Math.min(ROOM_SIDEBAR_WIDTH_MAX, Math.max(ROOM_SIDEBAR_WIDTH_MIN, Math.round(value)))
}

/**
 * Parse a stored width. Returns null for anything that is not a plain number
 * inside the allowed range, so callers fall back to the default.
 */
export function parseRoomSidebarWidth(raw: string | null | undefined): number | null {
  if (raw == null) return null
  const trimmed = String(raw).trim()
  if (!trimmed) return null
  const value = Number(trimmed)
  if (!Number.isFinite(value)) return null
  if (value < ROOM_SIDEBAR_WIDTH_MIN || value > ROOM_SIDEBAR_WIDTH_MAX) return null
  return Math.round(value)
}

/** Read the stored room sidebar width, or the default when unset/invalid. */
export function readRoomSidebarWidth(): number {
  try {
    if (typeof localStorage === 'undefined') return ROOM_SIDEBAR_WIDTH_DEFAULT
    return (
      parseRoomSidebarWidth(localStorage.getItem(ROOM_SIDEBAR_WIDTH_KEY)) ??
      ROOM_SIDEBAR_WIDTH_DEFAULT
    )
  } catch {
    return ROOM_SIDEBAR_WIDTH_DEFAULT
  }
}

/** Persist the room sidebar width (clamped) so it survives reloads. */
export function writeRoomSidebarWidth(value: number): void {
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.setItem(ROOM_SIDEBAR_WIDTH_KEY, String(clampRoomSidebarWidth(value)))
  } catch {
    /* Storage can be blocked (private mode); the layout still works. */
  }
}

/** Parse a stored expanded/collapsed flag; null when unset or unrecognised. */
export function parseRoomListCollapsed(raw: string | null | undefined): boolean | null {
  if (raw === '1' || raw === 'true') return true
  if (raw === '0' || raw === 'false') return false
  return null
}

/**
 * Read the last room-list expanded (`false`) / collapsed (`true`) choice.
 * null means nothing was stored yet, so the caller keeps its default.
 */
export function readRoomListCollapsed(): boolean | null {
  try {
    if (typeof localStorage === 'undefined') return null
    return parseRoomListCollapsed(localStorage.getItem(ROOM_LIST_COLLAPSED_KEY))
  } catch {
    return null
  }
}

/** Persist the room-list expanded (`false`) / collapsed (`true`) choice. */
export function writeRoomListCollapsed(collapsed: boolean): void {
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.setItem(ROOM_LIST_COLLAPSED_KEY, collapsed ? '1' : '0')
  } catch {
    /* Storage can be blocked (private mode); the layout still works. */
  }
}

/** Clamp an arbitrary number into the global nav width range. */
export function clampNavSidebarWidth(value: number): number {
  if (!Number.isFinite(value)) return NAV_SIDEBAR_WIDTH_DEFAULT
  return Math.min(NAV_SIDEBAR_WIDTH_MAX, Math.max(NAV_SIDEBAR_WIDTH_MIN, Math.round(value)))
}

/** Parse a stored global nav width; null when missing, invalid or out of range. */
export function parseNavSidebarWidth(raw: string | null | undefined): number | null {
  if (raw == null) return null
  const trimmed = String(raw).trim()
  if (!trimmed) return null
  const value = Number(trimmed)
  if (!Number.isFinite(value)) return null
  if (value < NAV_SIDEBAR_WIDTH_MIN || value > NAV_SIDEBAR_WIDTH_MAX) return null
  return Math.round(value)
}

/** Read the stored global nav width, or the default when unset/invalid. */
export function readNavSidebarWidth(): number {
  try {
    if (typeof localStorage === 'undefined') return NAV_SIDEBAR_WIDTH_DEFAULT
    return (
      parseNavSidebarWidth(localStorage.getItem(NAV_SIDEBAR_WIDTH_KEY)) ??
      NAV_SIDEBAR_WIDTH_DEFAULT
    )
  } catch {
    return NAV_SIDEBAR_WIDTH_DEFAULT
  }
}

/** Persist the global nav width (clamped) so it survives reloads. */
export function writeNavSidebarWidth(value: number): void {
  try {
    if (typeof localStorage === 'undefined') return
    localStorage.setItem(NAV_SIDEBAR_WIDTH_KEY, String(clampNavSidebarWidth(value)))
  } catch {
    /* Storage can be blocked (private mode); the layout still works. */
  }
}
