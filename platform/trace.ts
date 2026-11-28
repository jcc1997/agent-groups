import fs from 'node:fs'

export type TraceData = Record<string, unknown> | unknown[] | string | number | boolean | null

const SECRET_KEYS = new Set(['token', 'hubToken', 'apiKey', 'authorization', 'credentials', 'api_key'])

function redact(value: unknown, depth = 0): unknown {
  if (depth > 6) return '[deep]'
  if (Array.isArray(value)) return value.map((item) => redact(item, depth + 1))
  if (value && typeof value === 'object') {
    const out: Record<string, unknown> = {}
    for (const [key, item] of Object.entries(value as Record<string, unknown>)) {
      out[key] = SECRET_KEYS.has(key) ? '[redacted]' : redact(item, depth + 1)
    }
    return out
  }
  return value
}

/**
 * 运行轨迹：把 hub 侧的关键动作按时间顺序追加到 trace.jsonl。
 * 用于复盘「boss第一句话 → 每次投递 → 每次工具调用 → 每次验收」的完整过程。
 */
export class Trace {
  readonly file: string
  private seq = 0

  constructor(file: string) {
    this.file = file
    fs.mkdirSync(new URL('.', `file://${file}`).pathname, { recursive: true })
  }

  write(kind: string, data: TraceData, actor?: string): void {
    const event = {
      seq: ++this.seq,
      ts: Date.now(),
      iso: new Date().toISOString(),
      kind,
      ...(actor ? { actor } : {}),
      data: redact(data),
    }
    fs.appendFileSync(this.file, JSON.stringify(event) + '\n')
  }
}
