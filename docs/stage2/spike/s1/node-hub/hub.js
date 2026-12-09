#!/usr/bin/env node
'use strict'
// S1 最小 hub（Node 版）：HTTP + SSE + node:sqlite + unix socket + 嵌入静态资源。
// 行为契约见 ../CONTRACT.md；同时支持普通 node 运行和 Node SEA 单二进制。
const http = require('node:http')
const net = require('node:net')
const fs = require('node:fs')
const path = require('node:path')
const { DatabaseSync } = require('node:sqlite')

function parseArgs(argv) {
  const args = {}
  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i]
    if (!token.startsWith('--')) continue
    const key = token.slice(2)
    const next = argv[i + 1]
    if (next !== undefined && !next.startsWith('--')) {
      args[key] = next
      i += 1
    } else {
      args[key] = true
    }
  }
  return args
}

const args = parseArgs(process.argv.slice(2))
const dataDir = path.resolve(String(args['data-dir'] || './spike-data'))
const port = Number(args['http-port'] || 18080)
const socketPath = path.resolve(String(args.socket || path.join(dataDir, 'hub.sock')))

fs.mkdirSync(dataDir, { recursive: true })
try { fs.unlinkSync(socketPath) } catch { /* 不存在即可 */ }

const db = new DatabaseSync(path.join(dataDir, 'spike.db'))
db.exec('PRAGMA journal_mode=WAL')
db.exec('CREATE TABLE IF NOT EXISTS messages(id INTEGER PRIMARY KEY AUTOINCREMENT, text TEXT NOT NULL, ts TEXT NOT NULL)')
const insertStmt = db.prepare('INSERT INTO messages(text, ts) VALUES(?, ?)')
const listStmt = db.prepare('SELECT id, text, ts FROM messages ORDER BY id ASC LIMIT ?')

function readAsset(name) {
  try {
    const sea = require('node:sea')
    if (typeof sea.isSea === 'function' && sea.isSea()) {
      return Buffer.from(sea.getAsset(name))
    }
  } catch { /* 非 SEA 环境 */ }
  return fs.readFileSync(path.join(__dirname, 'assets', name))
}
const INDEX_HTML = readAsset('index.html')
const APP_JS = readAsset('app.js')

const sseClients = new Set()
function broadcast(id) {
  const payload = `data: ${JSON.stringify({ topic: 'message', id })}\n\n`
  for (const res of sseClients) {
    try { res.write(payload) } catch { sseClients.delete(res) }
  }
}

function sendJson(res, status, value) {
  const body = JSON.stringify(value)
  res.writeHead(status, { 'content-type': 'application/json; charset=utf-8' })
  res.end(body)
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url || '/', 'http://localhost')
  const pathname = url.pathname

  if (pathname === '/api/health') return sendJson(res, 200, { ok: true })

  if (pathname === '/api/messages' && req.method === 'GET') {
    const raw = Number(url.searchParams.get('limit') || 100)
    const limit = Math.min(Math.max(Number.isFinite(raw) ? raw : 100, 1), 1000)
    return sendJson(res, 200, { messages: listStmt.all(limit) })
  }

  if (pathname === '/api/messages' && req.method === 'POST') {
    let body = ''
    req.on('data', (chunk) => { body += chunk })
    req.on('end', () => {
      let text = ''
      try { text = String(JSON.parse(body || '{}').text ?? '') } catch { /* 空文本 */ }
      const ts = new Date().toISOString()
      const info = insertStmt.run(text, ts)
      const id = Number(info.lastInsertRowid)
      broadcast(id)
      sendJson(res, 201, { ok: true, id })
    })
    return
  }

  if (pathname === '/api/events') {
    res.writeHead(200, {
      'content-type': 'text/event-stream; charset=utf-8',
      'cache-control': 'no-cache',
      connection: 'keep-alive',
    })
    res.write(': connected\n\n')
    sseClients.add(res)
    req.on('close', () => sseClients.delete(res))
    return
  }

  if (pathname === '/') {
    res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' })
    res.end(INDEX_HTML)
    return
  }

  if (pathname === '/assets/app.js') {
    res.writeHead(200, { 'content-type': 'text/javascript; charset=utf-8' })
    res.end(APP_JS)
    return
  }

  sendJson(res, 404, { ok: false })
})

const agentSockets = new Set()
const socketServer = net.createServer((socket) => {
  agentSockets.add(socket)
  socket.setEncoding('utf8')
  let buffer = ''
  const reply = (frame) => {
    if (!socket.destroyed) socket.write(`${JSON.stringify(frame)}\n`)
  }
  socket.on('data', (chunk) => {
    buffer += chunk
    let index
    while ((index = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, index).trim()
      buffer = buffer.slice(index + 1)
      if (!line) continue
      let frame
      try { frame = JSON.parse(line) } catch { continue }
      if (frame.type === 'hello') reply({ type: 'hello_result', ok: true })
      else if (frame.type === 'ready') reply({ type: 'ready_result', ok: true })
    }
  })
  socket.on('close', () => agentSockets.delete(socket))
  socket.on('error', () => agentSockets.delete(socket))
})

const pingTimer = setInterval(() => {
  for (const res of sseClients) {
    try { res.write(': ping\n\n') } catch { sseClients.delete(res) }
  }
}, 15000)
pingTimer.unref()

let shuttingDown = false
function shutdown() {
  if (shuttingDown) return
  shuttingDown = true
  clearInterval(pingTimer)
  for (const res of sseClients) { try { res.end() } catch { /* ignore */ } }
  sseClients.clear()
  for (const socket of agentSockets) { try { socket.destroy() } catch { /* ignore */ } }
  agentSockets.clear()
  server.close()
  socketServer.close(() => {
    try { db.close() } catch { /* ignore */ }
    try { fs.unlinkSync(socketPath) } catch { /* ignore */ }
    process.exit(0)
  })
  setTimeout(() => process.exit(0), 1500).unref()
}
process.on('SIGTERM', shutdown)
process.on('SIGINT', shutdown)

server.listen(port, '127.0.0.1', () => {
  socketServer.listen(socketPath, () => {
    process.stdout.write(`READY http://127.0.0.1:${port}\n`)
  })
})
