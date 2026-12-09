#!/usr/bin/env node
// 原始验证：Claude Code stream-json 中，运行中的 user message 是 steer（下一步注入）还是排队到下一回合。
// 结论判据：工具跑满、同一回合只产生一个 result、最终文本为 STEERED（而不是 DONE）。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'claude-steer-raw-'))
const cmd = ['claude', '-p', '--input-format', 'stream-json', '--output-format', 'stream-json', '--verbose',
  '--model', 'haiku', '--permission-mode', 'dontAsk', '--dangerously-skip-permissions']
const child = spawn(cmd[0], cmd.slice(1), { stdio: ['pipe', 'pipe', 'pipe'], cwd })
const start = Date.now()
const events = []

function send(text) {
  child.stdin.write(JSON.stringify({ type: 'user', message: { role: 'user', content: [{ type: 'text', text }] } }) + '\n')
}

let buffer = ''
child.stdout.on('data', (chunk) => {
  buffer += chunk
  let idx
  while ((idx = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, idx).trim()
    buffer = buffer.slice(idx + 1)
    if (!line) continue
    try { events.push({ t: Date.now() - start, ev: JSON.parse(line) }) } catch { /* ignore */ }
  }
})
child.stderr.on('data', () => {})

setTimeout(() => send('Use the Bash tool to run `sleep 12`. After it finishes, reply with exactly DONE.'), 1000)
setTimeout(() => send('Stop and reply with exactly: STEERED'), 4000)

setTimeout(() => {
  try { child.kill('SIGTERM') } catch { /* ignore */ }
  const texts = []
  const results = []
  const toolResults = []
  for (const { t, ev } of events) {
    if (ev.type === 'assistant') {
      for (const c of ev.message?.content || []) if (c.type === 'text') texts.push({ t, text: c.text })
    }
    if (ev.type === 'result') results.push({ t, subtype: ev.subtype, result: ev.result })
    if (ev.type === 'user') {
      for (const c of ev.message?.content || []) if (c.type === 'tool_result') toolResults.push({ t })
    }
  }
  const joined = texts.map((x) => x.text).join('\n')
  const verdict = results.length === 1 && joined.includes('STEERED') && !joined.includes('DONE')
    ? 'STEER (same turn, injected at next step boundary)'
    : results.length > 1 ? 'QUEUED (separate turns)' : 'UNCLEAR'
  const out = { verdict, results, texts, toolResults, events: events.map((e) => ({ t: e.t, type: e.ev.type, subtype: e.ev.subtype })) }
  fs.mkdirSync(path.resolve(import.meta.dirname, '../artifacts'), { recursive: true })
  const file = path.resolve(import.meta.dirname, '../artifacts/claude-steer-raw.json')
  fs.writeFileSync(file, JSON.stringify(out, null, 2))
  console.log(JSON.stringify({ verdict, results, texts, toolResults, file }, null, 2))
  process.exit(verdict.startsWith('STEER') ? 0 : 1)
}, 22000)
