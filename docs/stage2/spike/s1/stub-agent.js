#!/usr/bin/env node
// S1 stub agent：连 hub 的 unix socket，发 hello/ready 后常驻，收到 deliver 回 deliver_result。
// 用法：node stub-agent.js --socket <path> --agent-id a1
import net from 'node:net'

const args = {}
process.argv.slice(2).forEach((token, i, arr) => {
  if (token.startsWith('--')) args[token.slice(2)] = arr[i + 1]?.startsWith('--') ? true : arr[i + 1]
})
const socketPath = args.socket
const agentId = args['agent-id'] || `stub-${process.pid}`
if (!socketPath) {
  console.error('usage: node stub-agent.js --socket <path> --agent-id <id>')
  process.exit(2)
}

let buffer = ''
let alive = true
function send(obj) {
  if (socket && !socket.destroyed) socket.write(`${JSON.stringify(obj)}\n`)
}
const socket = net.createConnection({ path: socketPath })
socket.setEncoding('utf8')
socket.on('connect', () => {
  send({ type: 'hello', agentId, protocol: 1 })
})
socket.on('data', (chunk) => {
  buffer += chunk
  let idx
  while ((idx = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, idx).trim()
    buffer = buffer.slice(idx + 1)
    if (!line) continue
    let frame
    try { frame = JSON.parse(line) } catch { continue }
    if (frame.type === 'hello_result' && frame.ok) send({ type: 'ready', agentId, sessionId: `s-${agentId}` })
    if (frame.type === 'ready_result' && frame.ok) send({ type: 'event', event: 'status', agentId, status: 'idle' })
    if (frame.type === 'deliver') send({ type: 'deliver_result', requestId: frame.requestId, ok: true, applied: 'followup' })
  }
})
socket.on('error', (err) => {
  console.error(`[stub ${agentId}] socket error: ${err.message}`)
  process.exit(1)
})
socket.on('close', () => { if (alive) process.exit(0) })

function shutdown() {
  alive = false
  socket.destroy()
  process.exit(0)
}
process.on('SIGTERM', shutdown)
process.on('SIGINT', shutdown)
