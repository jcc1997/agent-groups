#!/usr/bin/env node
// S2 steer 冒烟：起 adapter，先发一条会跑工具的长回合，中途发 steer，验证是否在下一步边界生效。
// 用法：node tools/steer-smoke.mjs --adapter <bin> --runtime <rt> --model <m> [--provider p]
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import os from 'node:os'

const args = {}
const argv = process.argv.slice(2)
for (let i = 0; i < argv.length; i += 1) {
  if (!argv[i].startsWith('--')) continue
  const key = argv[i].slice(2)
  const next = argv[i + 1]
  if (next !== undefined && !next.startsWith('--')) { args[key] = next; i += 1 } else { args[key] = true }
}
const adapter = args.adapter
const runtime = args.runtime
const model = args.model
const provider = args.provider || ''
const steerAfterMs = Number(args['steer-after'] || 4000)
const timeoutMs = Number(args.timeout || 180000)
if (!adapter || !runtime || !model) {
  console.error('usage: node steer-smoke.mjs --adapter <bin> --runtime <rt> --model <m> [--provider p]')
  process.exit(2)
}

const agentId = `steer-${Date.now().toString(36)}`
const cwd = path.join(os.tmpdir(), `ag-s2-${agentId}`)
fs.mkdirSync(cwd, { recursive: true })
const configPath = path.join(cwd, 'config.json')
const cfg = { agentId, runtime, provider, model, cwd, sessionId: null }
if (runtime === 'claude') { cfg.tools = ['Bash']; cfg.allowedTools = ['Bash']; cfg.permissionMode = 'dontAsk' }
fs.writeFileSync(configPath, JSON.stringify(cfg, null, 2))

const startedAt = Date.now()
const child = spawn(adapter, ['--config', configPath], { stdio: ['pipe', 'pipe', 'pipe'], env: process.env })
let buffer = ''
const events = []
let ready = false
let result = null
let text = []
let turnEnds = 0
let steered = false
let failed = null

function finish(code, reason) {
  try { child.kill('SIGTERM') } catch { /* ignore */ }
  console.log(JSON.stringify({ ok: code === 0, reason, runtime, model, adapter, elapsedMs: Date.now() - startedAt, ready, result, text, turnEnds, steered, failed, events }, null, 2))
  process.exit(code)
}

child.on('error', (e) => finish(1, `spawn error: ${e.message}`))
child.stderr.on('data', (d) => process.stderr.write(d))
child.stdout.on('data', (chunk) => {
  buffer += chunk
  let idx
  while ((idx = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, idx).trim()
    buffer = buffer.slice(idx + 1)
    if (!line) continue
    let msg
    try { msg = JSON.parse(line) } catch { continue }
    events.push(msg.type === 'event' ? { event: msg.event, data: msg.data } : msg)
    if (msg.type === 'ready') {
      ready = msg
      const longRun = runtime === 'claude'
        ? 'Use the Bash tool to run `sleep 10`. After it finishes, reply with exactly DONE.'
        : 'Run the shell command `sleep 10` (use your bash/shell tool), then reply with exactly DONE.'
      child.stdin.write(`${JSON.stringify({ type: 'send', requestId: 'r1', text: longRun, mode: 'followup' })}\n`)
      setTimeout(() => {
        child.stdin.write(`${JSON.stringify({ type: 'send', requestId: 'r2', text: 'Stop and reply with exactly: STEERED', mode: 'steer' })}\n`)
      }, steerAfterMs)
    } else if (msg.type === 'send_result' && msg.requestId === 'r2') {
      result = msg
    } else if (msg.type === 'send_result' && msg.requestId === 'r1' && msg.ok === false) {
      failed = msg.error
    } else if (msg.type === 'fatal') {
      failed = msg.error
      finish(1, 'fatal')
    } else if (msg.type === 'event') {
      if (msg.event === 'text' && typeof msg.data?.text === 'string') text.push(msg.data.text)
      if (msg.event === 'error') failed = msg.data
      if (msg.event === 'turn.end') {
        turnEnds += 1
        const joined = text.join('\n')
        if (joined.includes('STEERED')) steered = true
        finish(steered && !failed ? 0 : 1, steered ? 'steer applied in next step' : `no STEERED (turnEnds=${turnEnds})`)
      }
    }
  }
})
setTimeout(() => finish(1, `timeout after ${timeoutMs}ms`), timeoutMs).unref?.()
