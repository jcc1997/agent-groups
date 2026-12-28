/** Time/text formatting helpers shared by timeline and list rows. */

const clockFormatter = new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })

export function formatClock(ts?: string): string {
  if (!ts) return ''
  const date = new Date(ts)
  if (Number.isNaN(date.getTime())) return ts
  return clockFormatter.format(date)
}

export function formatDateTime(ts?: string): string {
  if (!ts) return ''
  const date = new Date(ts)
  if (Number.isNaN(date.getTime())) return ts
  return date.toLocaleString('zh-CN', { hour12: false })
}

/** Full local date and time for message-time tooltips: `YYYY-MM-DD HH:mm`. */
export function formatFullDateTime(ts?: string): string {
  if (!ts) return ''
  const value = ts.trim()
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}`
}

export function excerpt(text: string, max = 60): string {
  const flat = text.replace(/\s+/g, ' ').trim()
  if (flat.length <= max) return flat
  return `${flat.slice(0, max)}…`
}

export function plural(count: number, noun: string): string {
  return `${count} ${noun}`
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function startOfDay(date: Date): number {
  return new Date(date.getFullYear(), date.getMonth(), date.getDate()).getTime()
}

/**
 * Conversation time label: same-day → `HH:mm`, yesterday → `昨天 HH:mm`,
 * earlier → `MM-DD HH:mm` (local time). Invalid or empty timestamps are
 * returned untouched so a server label is never lost.
 */
export function formatMeetingTime(ts?: string, now: Date = new Date()): string {
  if (!ts) return ''
  const value = ts.trim()
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const clock = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`
  const diffDays = Math.round((startOfDay(now) - startOfDay(date)) / 86_400_000)
  if (diffDays === 0) return clock
  if (diffDays === 1) return `昨天 ${clock}`
  return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${clock}`
}

/**
 * Day separator label for the message stream: today → `今天`, yesterday →
 * `昨天`, earlier this year → `M月D日`, older → `YYYY年M月D日`.
 */
export function formatMessageDayLabel(ts?: string, now: Date = new Date()): string {
  if (!ts) return ''
  const value = ts.trim()
  if (!value) return ''
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  const diffDays = Math.round((startOfDay(now) - startOfDay(date)) / 86_400_000)
  if (diffDays === 0) return '今天'
  if (diffDays === 1) return '昨天'
  if (date.getFullYear() === now.getFullYear()) {
    return `${date.getMonth() + 1}月${date.getDate()}日`
  }
  return `${date.getFullYear()}年${date.getMonth() + 1}月${date.getDate()}日`
}
