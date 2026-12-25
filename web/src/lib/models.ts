/**
 * Model list helpers shared by the create-leader model picker.
 *
 * The raw model id (e.g. `opencode-go/hy4-flash`) is always the submit value;
 * the friendly label is derived for display only, so picking never rewrites
 * what the hub receives.
 */

/** Where a runtime's model list came from (node capabilities contract):
 * `probe` = measured on the node, `catalog` = curated candidates. */
export type ModelSource = 'probe' | 'catalog'

/** One selectable model row: raw submit id + friendly label. */
export interface ModelOption {
  /** Raw submit value, e.g. `opencode-go/hy4-flash`. */
  id: string
  /** Friendly display label, e.g. `HY4 Flash`. */
  label: string
}

/**
 * Friendly label for a model id: `opencode-go/hy4-flash` → `HY4 Flash`,
 * `sonnet` → `Sonnet`, `deepseek-v4.1-flash-free` → `Deepseek V4.1 Flash Free`.
 * Consecutive pure-number segments read as a version (`sonnet-4-5` →
 * `Sonnet 4.5`). Odd shapes fall back to the raw id.
 */
export function modelLabel(id: string): string {
  const tail = id.includes('/') ? id.slice(id.lastIndexOf('/') + 1) : id
  if (!tail) return id
  const words: string[] = []
  for (const word of tail.split(/[-_]+/)) {
    if (!word) continue
    const last = words[words.length - 1]
    if (/^\d+$/.test(word) && last !== undefined && /^\d+(\.\d+)*$/.test(last)) {
      words[words.length - 1] = `${last}.${word}`
      continue
    }
    words.push(/^[a-z]+\d+$/i.test(word) ? word.toUpperCase() : word.charAt(0).toUpperCase() + word.slice(1))
  }
  return words.join(' ') || id
}

/**
 * Case-insensitive multi-token match over both the raw id and its label:
 * `hy4` matches `opencode-go/hy4-flash` / `HY4 Flash`; `sonnet 4` matches
 * `claude/sonnet-4-5` / `Claude Sonnet 4.5`.
 */
export function matchesModelQuery(id: string, label: string, query: string): boolean {
  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (!tokens.length) return true
  const haystack = `${id} ${label}`.toLowerCase()
  return tokens.every((token) => haystack.includes(token))
}

/** Badge copy for a runtime-level models source; empty when unknown. */
export function modelSourceBadge(source: ModelSource | undefined): string {
  return source === 'probe' ? '节点实测' : source === 'catalog' ? '候选' : ''
}
