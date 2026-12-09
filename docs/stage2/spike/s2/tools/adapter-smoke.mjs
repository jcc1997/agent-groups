#!/usr/bin/env node
// S2 adapter 冒烟：模拟 hub，spawn 一个 adapter，发一次 send，等 turn.end 并检查文本。
// 用法：node adapter-smoke.mjs --adapter <bin> --runtime <rt> --model <m> [--provider <p>] [--text "..."]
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
const text = args.text || 'Reply with exactly: PONG'
const timeoutMs = Number(args.timeout || 180000)
if (!adapter || !runtime || !model) {
  console.error('usage: node adapter-smoke.mjs --adapter <bin> --runtime <rt> --model <m> [--provider <p>] [--text "..."]')
  process.exit(2)
}

const agentId = `smoke-${Date.now().toString(36)}`
const cwd = path.join(os.tmpdir(), `ag-s2-${agentId}`)
fs.mkdirSync(cwd, { recursive: true })
const configPath = path.join(cwd, 'config.json')
fs.writeFileSync(configPath, JSON.stringify({ agentId, runtime, provider, model, cwd, sessionId: null }, null, 2))

const startedAt = Date.now()
const child = spawn(adapter, ['--config', configPath], { stdio: ['pipe', 'pipe', 'pipe'], env: process.env })
let buffer = ''
const messages = []
let ready = null
let sendResult = null
let sawPong = false
let turnEnded = false
let failed = null

function finish(code, reason) {
  if (child.exitCode === null) { try { child.kill('SIGTERM') } catch { /* ignore */ } }
  console.log(JSON.stringify({ ok: code === 0, reason, runtime, model, provider, adapter, agentId, elapsedMs: Date.now() - startedAt, ready, sendResult, sawPong, turnEnded, failed, messages }, null, 2))
  process.exit(code)
}

child.on('error', (error) => finish(1, `adapter spawn error: ${error.message}`))
child.stderr.on('data', (chunk) => process.stderr.write(chunk))
child.stdout.on('data', (chunk) => {
  buffer += chunk
  let idx
  while ((idx = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, idx).trim()
    buffer = buffer.slice(idx + 1)
    if (!line) continue
    let msg
    try { msg = JSON.parse(line) } catch { messages.push({ raw: line }); continue }
    messages.push(msg)
    if (msg.type === 'ready') {
      ready = msg
      child.stdin.write(`${JSON.stringify({ type: 'send', requestId: 'r1', text, mode: 'followup' })}\n`)
    } else if (msg.type === 'send_result') {
      sendResult = msg
      if (msg.ok === false) failed = msg.error || { code: 'SEND_FAILED' }
    } else if (msg.type === 'fatal') {
      failed = msg.error || { code: 'FATAL' }
      finish(1, 'adapter fatal')
    } else if (msg.type === 'event') {
      if (msg.event === 'text' && typeof msg.data?.text === 'string' && msg.data.text.includes('PONG')) sawPong = true
      if (msg.event === 'error') failed = msg.data || { code: 'EVENT_ERROR' }
      if (msg.event === 'turn.end') {
        turnEnded = true
        finish(sawPong && !failed ? 0 : 1, sawPong ? 'turn.end + PONG' : 'turn.end without PONG')
      }
    }
  }
})
child.on('exit', (code, signal) => {
  if (!turnEnded) finish(1, `adapter exited before turn.end code=${code} signal=${signal}`)
})

setTimeout(() => finish(1, `timeout after ${timeoutMs}ms`), timeoutMs).unref?.()
