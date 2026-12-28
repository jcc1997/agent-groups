import { formatMessageDayLabel } from './format'

/**
 * Shared message-stream presentation helpers (PRD 6.2 消息流):
 * - same author within 5 minutes forms one visual group (avatar/name/time only
 *   on the first message);
 * - a different author, a new local day, or a previous message with a thread
 *   starts a new group;
 * - a new local day renders a date separator before its first message;
 * - long messages collapse unless they are the latest message.
 *
 * Pure functions so CoS Chat, BossRoom and room/leader pages share one rule
 * set and can be unit-tested without real layout.
 */

/** Maximum gap between two messages of the same author's group (5 minutes). */
export const MESSAGE_GROUP_WINDOW_MS = 5 * 60 * 1000

/** Approximate visual line threshold for collapsing long messages (~20 lines). */
export const MESSAGE_COLLAPSE_LINES = 20

/** Average visual width budget for one wrapped line (≈ 40 CJK / 80 ASCII units). */
const LINE_WIDTH_UNITS = 80

export interface MessageStreamSource {
  id: string
  name?: string
  from?: string
  authorId?: string
  bossAuthored?: boolean
  /** Raw timestamp (ISO / RFC3339). `at` is display-only and cannot identify a day. */
  ts?: string
  /** Optional precomputed thread presence; options.hasThread takes precedence. */
  hasThread?: boolean
}

export interface MessageStreamEntry<T extends MessageStreamSource> {
  message: T
  /** Date separator label for this message, empty when it stays on the previous day. */
  dateLabel: string
  /** True when this message starts a group (show avatar + name/time header). */
  showHeader: boolean
  /** True when grouped with the previous message (avatar/name/time omitted). */
  continuation: boolean
  /** First message id of the visual group. */
  groupId: string
  /** True for the last visible message in the list; long messages never collapse. */
  isLatest: boolean
}

export interface MessageStreamOptions<T extends MessageStreamSource> {
  /** Current time for 今天/昨天 labels (tests pass a fixed date). */
  now?: Date
  groupWindowMs?: number
  /** Override thread detection (e.g. repliesFor(message).length > 0). */
  hasThread?: (message: T) => boolean
}

function parseTimestamp(ts?: string): number | null {
  if (!ts) return null
  const value = ts.trim()
  if (!value) return null
  const ms = Date.parse(value)
  return Number.isNaN(ms) ? null : ms
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

/** Local calendar day key (`YYYY-MM-DD`), or empty for an invalid/missing timestamp. */
export function messageDayKey(ts?: string): string {
  const ms = parseTimestamp(ts)
  if (ms === null) return ''
  const date = new Date(ms)
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}`
}

function isSystemMessage(message: MessageStreamSource): boolean {
  return (message.from ?? '') === 'system'
}

function authorKeyOf(message: MessageStreamSource): string {
  const from = message.from ?? ''
  const identity = message.authorId || message.name || ''
  const bossAuthored = message.bossAuthored ? 'boss-authored' : ''
  return `${from}\u0000${identity}\u0000${bossAuthored}`
}

export function buildMessageStream<T extends MessageStreamSource>(
  messages: readonly T[],
  options: MessageStreamOptions<T> = {},
): MessageStreamEntry<T>[] {
  const now = options.now ?? new Date()
  const windowMs = options.groupWindowMs ?? MESSAGE_GROUP_WINDOW_MS
  const hasThread = options.hasThread ?? ((message: T) => Boolean(message.hasThread))
  const entries: MessageStreamEntry<T>[] = []

  let prev: T | undefined
  let prevMs: number | null = null
  let prevDay = ''
  let prevAuthorKey = ''
  let groupId = ''

  for (let index = 0; index < messages.length; index += 1) {
    const message = messages[index]!
    const ms = parseTimestamp(message.ts)
    const day = messageDayKey(message.ts)
    const valid = ms !== null && day !== ''
    const authorKey = authorKeyOf(message)

    let showHeader = true
    if (prev && valid && prevMs !== null && prevDay !== '' && day === prevDay) {
      const gap = ms - prevMs
      const sameAuthor = authorKey === prevAuthorKey
      const withinWindow = gap >= 0 && gap <= windowMs
      const prevHasThread = hasThread(prev)
      if (
        sameAuthor &&
        withinWindow &&
        !prevHasThread &&
        !isSystemMessage(message) &&
        !isSystemMessage(prev)
      ) {
        showHeader = false
      }
    }

    const dateLabel = valid && day !== prevDay ? formatMessageDayLabel(message.ts, now) : ''
    if (showHeader) groupId = message.id
    entries.push({
      message,
      dateLabel,
      showHeader,
      continuation: !showHeader,
      groupId,
      isLatest: index === messages.length - 1,
    })

    prev = message
    prevMs = valid ? ms : null
    prevDay = valid ? day : ''
    prevAuthorKey = authorKey
  }

  return entries
}

function charWidthUnits(char: string): number {
  const code = char.codePointAt(0) ?? 0
  const wide =
    code >= 0x1100 &&
    (code <= 0x115f ||
      code === 0x2329 ||
      code === 0x232a ||
      (code >= 0x2e80 && code <= 0xa4cf && code !== 0x303f) ||
      (code >= 0xac00 && code <= 0xd7a3) ||
      (code >= 0xf900 && code <= 0xfaff) ||
      (code >= 0xfe30 && code <= 0xfe4f) ||
      (code >= 0xff00 && code <= 0xff60) ||
      (code >= 0xffe0 && code <= 0xffe6) ||
      (code >= 0x20000 && code <= 0x3fffd))
  return wide ? 2 : 1
}

/**
 * Estimate how many visual lines a message body occupies without relying on
 * browser layout (jsdom has none): explicit line breaks plus wrapped long
 * lines using CJK/ASCII display widths.
 */
export function estimateMessageLines(text?: string): number {
  if (!text) return 0
  let total = 0
  for (const line of text.split(/\r?\n/)) {
    if (!line) {
      total += 1
      continue
    }
    let units = 0
    for (const char of line) units += charWidthUnits(char)
    total += Math.max(1, Math.ceil(units / LINE_WIDTH_UNITS))
  }
  return total
}
