#!/usr/bin/env node
// Test double for the DSH Host + Node plugin, used by the runtime manager's
// cross-language protocol test. It is not part of the product plugin
// (plugins/dsh); it exercises the same hub-side unix socket JSONL contract from
// a real Node client so JSON shape / framing problems surface in `go test`.
//
// Env (injected by the manager): AG_HUB_SOCKET, AG_AGENT_ID, AG_AGENT_TOKEN,
// AG_SESSION_ID, AG_READY_FILE.
import net from 'node:net'
import fs from 'node:fs'
import path from 'node:path'

const socketPath = process.env.AG_HUB_SOCKET
const agentId = process.env.AG_AGENT_ID || 'node-agent'
const token = process.env.AG_AGENT_TOKEN || ''
const resumeId = process.env.AG_SESSION_ID || ''
const readyFile = process.env.AG_READY_FILE || ''

if (!socketPath) {
  console.error('[node-fake-plugin] AG_HUB_SOCKET is required')
  process.exit(2)
}

const sessionId = resumeId || `node-sess-${agentId}`
let buffer = ''
let turn = 0
let running = false
let socket

function send(frame) {
  if (!socket || socket.destroyed) return
  socket.write(`${JSON.stringify(frame)}\n`)
}

function writeReadyFile() {
  if (!readyFile) return
  try {
    fs.mkdirSync(path.dirname(readyFile), { recursive: true, mode: 0o700 })
    fs.writeFileSync(
      readyFile,
      JSON.stringify({ agentId, sessionId, resumed: Boolean(resumeId), status: 'idle', pid: process.pid }),
      { mode: 0o600 },
    )
  } catch (error) {
    console.error(`[node-fake-plugin] ready file: ${error?.message ?? error}`)
  }
}

function emitEvent(name, data) {
  send({ type: 'event', event: name, agentId, sessionId, data })
}

function onFrame(frame) {
  switch (frame.type) {
    case 'hello_result':
      if (frame.ok === false) {
        console.error('[node-fake-plugin] hello rejected')
        process.exit(1)
      }
      send({ type: 'ready', protocol: 1, runtime: 'dsh', sessionId, resumed: Boolean(resumeId), status: 'idle' })
      break
    case 'ready_result':
      if (frame.ok === false) {
        console.error('[node-fake-plugin] ready rejected')
        process.exit(1)
      }
      writeReadyFile()
      break
    case 'deliver': {
      const mode = frame.mode === 'steer' ? 'steer' : 'followup'
      let applied = mode
      if (mode === 'steer' && !running) applied = 'followup'
      send({
        type: 'deliver_result',
        requestId: frame.requestId,
        ok: true,
        appliedMode: applied,
        applied,
        ...(applied !== mode ? { degraded: true, degradeReason: 'agent-idle' } : {}),
      })
      turn += 1
      if (running) break
      running = true
      emitEvent('turn.started', { turn })
      emitEvent('status', { status: 'running' })
      // deterministic reply text is irrelevant here (text events are debug-only)
      emitEvent('turn.finished', { turn, reason: 'completed', durationMs: 1 })
      emitEvent('status', { status: 'idle' })
      running = false
      break
    }
    case 'cancel': {
      const cancelled = running
      send({ type: 'cancel_result', requestId: frame.requestId, ok: true, cancelled })
      if (cancelled) {
        emitEvent('turn.finished', { turn, reason: 'aborted', durationMs: 1 })
        emitEvent('status', { status: 'idle' })
        running = false
      }
      break
    }
    case 'ping':
      send({ type: 'pong' })
      break
    default:
      break
  }
}

socket = net.createConnection({ path: socketPath })
socket.setEncoding('utf8')
socket.setNoDelay(true)

socket.once('connect', () => {
  console.error('[node-fake-plugin] connected')
  send({ type: 'hello', protocol: 1, agentId, token, pid: process.pid, plugin: 'node-fake-plugin', pluginVersion: '0.0.1' })
})

socket.on('data', (chunk) => {
  buffer += chunk
  let index = buffer.indexOf('\n')
  while (index >= 0) {
    const line = buffer.slice(0, index).trim()
    buffer = buffer.slice(index + 1)
    index = buffer.indexOf('\n')
    if (!line) continue
    try {
      onFrame(JSON.parse(line))
    } catch (error) {
      console.error(`[node-fake-plugin] bad frame: ${error?.message ?? error}`)
    }
  }
})

socket.on('error', (error) => {
  console.error(`[node-fake-plugin] socket error: ${error?.message ?? error}`)
})

socket.on('close', () => {
  console.error('[node-fake-plugin] socket closed')
  process.exit(0)
})

for (const signal of ['SIGTERM', 'SIGINT']) {
  process.on(signal, () => {
    try {
      socket?.destroy()
    } catch {
      /* ignore */
    }
    process.exit(0)
  })
}
