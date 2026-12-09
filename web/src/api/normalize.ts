/**
 * Shape-tolerant readers for the hub JSON API.
 *
 * The Stage 4 backend lands in parallel with this app, so the exact JSON
 * casing/field names can drift slightly from D3 while milestones are wired.
 * The API layer normalizes once here and the rest of the app only sees the
 * camelCase view models in `types.ts`.
 */

export function asRecord(value: unknown): Record<string, unknown> {
  if (value && typeof value === 'object' && !Array.isArray(value)) {
    return value as Record<string, unknown>
  }
  return {}
}

/** First defined (non-null, non-undefined) value among candidate keys. */
export function pick(value: unknown, ...keys: string[]): unknown {
  const record = asRecord(value)
  for (const key of keys) {
    const next = record[key]
    if (next !== undefined && next !== null) return next
  }
  return undefined
}

export function pickRecord(value: unknown, ...keys: string[]): Record<string, unknown> {
  const found = pick(value, ...keys)
  if (typeof found === 'string') {
    const parsed = parseJson(found)
    return asRecord(parsed)
  }
  return asRecord(found)
}

export function parseJson(value: string): unknown {
  try {
    return JSON.parse(value) as unknown
  } catch {
    return undefined
  }
}

export function asString(value: unknown): string | undefined {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    return trimmed ? trimmed : undefined
  }
  if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  return undefined
}

export function pickString(value: unknown, ...keys: string[]): string | undefined {
  return asString(pick(value, ...keys))
}

export function asNumber(value: unknown): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value)) return value
  if (typeof value === 'string' && value.trim() !== '') {
    const parsed = Number(value)
    return Number.isFinite(parsed) ? parsed : undefined
  }
  return undefined
}

export function pickNumber(value: unknown, ...keys: string[]): number | undefined {
  return asNumber(pick(value, ...keys))
}

export function pickBool(value: unknown, ...keys: string[]): boolean | undefined {
  const found = pick(value, ...keys)
  if (typeof found === 'boolean') return found
  if (typeof found === 'string') {
    if (found === 'true' || found === '1') return true
    if (found === 'false' || found === '0') return false
  }
  return undefined
}

/** Arrays may be returned bare or under a wrapper key. */
export function listOf(value: unknown, ...keys: string[]): unknown[] {
  if (Array.isArray(value)) return value
  for (const key of keys) {
    const found = pick(value, key)
    if (Array.isArray(found)) return found
  }
  return []
}

export function omitEmpty<T extends Record<string, unknown>>(value: T): T {
  const next: Record<string, unknown> = {}
  for (const [key, item] of Object.entries(value)) {
    if (item === undefined || item === null) continue
    if (typeof item === 'string' && item.trim() === '') continue
    next[key] = item
  }
  return next as T
}
