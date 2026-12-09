// Fake hub for the plugin protocol tests: a real unix socket server speaking
// the protocol-1 JSONL frames, with deterministic replies and frame history.
// It is NOT the product hub; it only mimics the hub side of D2 §3.1.
import fs from 'node:fs'
import net from 'node:net'

const DEFAULT_TIMEOUT_MS = 5000

function resolveReply(entry, fallback) {
  if (typeof entry === 'function') return { ...fallback, ...entry() }
  if (entry && typeof entry === 'object') return { ...fallback, ...entry }
  return fallback
}

export class FakeHub {
  /**
   * @param {object} options
   * @param {string} options.socketPath
   * @param {string} [options.agentId] Expected hello.agentId (empty = don't check).
   * @param {string} [options.token] Expected hello.token (empty = don't check).
   * @param {object[]} [options.helloResults] Sequential hello_result overrides.
   * @param {object[]} [options.readyResults] Sequential ready_result overrides.
   * @param {(frame: object, hub: FakeHub, socket: net.Socket) => boolean} [options.onFrame]
   */
  constructor(options = {}) {
    this.options = options
    this.socketPath = options.socketPath
    /** @type {Array<{frame: object, socket: net.Socket|null, at: number}>} */
    this.frames = []
    this.connections = 0
    /** @type {Set<net.Socket>} */
    this.sockets = new Set()
    this.waiters = []
    /** @type {net.Server | null} */
    this.server = null
    this.helloQueue = [...(options.helloResults ?? [])]
    this.readyQueue = [...(options.readyResults ?? [])]
  }

  async start() {
    fs.rmSync(this.socketPath, { force: true })
    this.server = net.createServer((socket) => this.handleConnection(socket))
    await new Promise((resolve, reject) => {
      this.server.once('error', reject)
      this.server.listen(this.socketPath, () => resolve())
    })
    return this
  }

  async stop() {
    for (const waiter of this.waiters.splice(0)) {
      clearTimeout(waiter.timer)
      waiter.reject(new Error('fake hub stopped'))
    }
    this.destroyConnection()
    if (this.server) {
      await new Promise((resolve) => this.server.close(() => resolve()))
      this.server = null
    }
    fs.rmSync(this.socketPath, { force: true })
  }

  handleConnection(socket) {
    this.connections += 1
    this.sockets.add(socket)
    socket.setEncoding('utf8')
    let buffer = ''
    socket.on('data', (chunk) => {
      buffer += chunk
      let index = buffer.indexOf('\n')
      while (index >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (line) {
          let frame
          try {
            frame = JSON.parse(line)
          } catch (error) {
            this.record({ type: '__bad_json__', raw: line, error: String(error) }, socket)
            index = buffer.indexOf('\n')
            continue
          }
          this.handleFrame(frame, socket)
        }
        index = buffer.indexOf('\n')
      }
    })
    socket.on('error', () => {})
    socket.on('close', () => this.sockets.delete(socket))
  }

  handleFrame(frame, socket) {
    this.record(frame, socket)
    if (typeof this.options.onFrame === 'function') {
      try {
        if (this.options.onFrame(frame, this, socket) === true) return
      } catch {
        /* ignore */
      }
    }
    if (frame.type === 'hello') {
      const mismatch = []
      if (this.options.agentId && frame.agentId !== this.options.agentId) mismatch.push('agentId')
      if (this.options.token && frame.token !== this.options.token) mismatch.push('token')
      const reply =
        mismatch.length > 0
          ? {
              type: 'hello_result',
              ok: false,
              error: { code: 'UNAUTHORIZED', message: `hello 不匹配：${mismatch.join(', ')}`, retryable: true },
            }
          : resolveReply(this.helloQueue.shift(), { type: 'hello_result', ok: true, agentId: frame.agentId })
      socket.write(`${JSON.stringify(reply)}\n`)
      return
    }
    if (frame.type === 'ready') {
      const reply = resolveReply(this.readyQueue.shift(), {
        type: 'ready_result',
        ok: true,
        agentId: frame.agentId,
        sessionId: frame.sessionId,
      })
      socket.write(`${JSON.stringify(reply)}\n`)
      return
    }
    if (frame.type === 'ping') {
      socket.write(`${JSON.stringify({ type: 'pong', ts: Date.now() })}\n`)
    }
    // deliver_result / event / pong: recorded only.
  }

  record(frame, socket) {
    const record = { frame, socket: socket ?? null, at: Date.now() }
    this.frames.push(record)
    this.notifyWaiters(record)
    return record
  }

  notifyWaiters(record) {
    for (const waiter of [...this.waiters]) {
      let matched = false
      try {
        matched = waiter.predicate(record.frame, record)
      } catch {
        matched = false
      }
      if (!matched) continue
      const index = this.waiters.indexOf(waiter)
      if (index >= 0) this.waiters.splice(index, 1)
      clearTimeout(waiter.timer)
      waiter.resolve(record.frame)
    }
  }

  /** Wait for a frame; checks history first so tests never race the server. */
  waitFor(predicate, timeoutMs = DEFAULT_TIMEOUT_MS) {
    const history = this.frames.find((record) => {
      try {
        return predicate(record.frame, record)
      } catch {
        return false
      }
    })
    if (history) return Promise.resolve(history.frame)
    return new Promise((resolve, reject) => {
      const waiter = { predicate, resolve, reject, timer: null }
      waiter.timer = setTimeout(() => {
        const index = this.waiters.indexOf(waiter)
        if (index >= 0) this.waiters.splice(index, 1)
        reject(new Error(`fake hub 等待帧超时（${timeoutMs}ms）；已收到：${this.summary()}`))
      }, timeoutMs)
      this.waiters.push(waiter)
    })
  }

  waitForType(type, timeoutMs = DEFAULT_TIMEOUT_MS) {
    return this.waitFor((frame) => frame.type === type, timeoutMs)
  }

  /** Wait for the n-th frame matching a predicate (1-based). */
  async waitForCount(predicate, count, timeoutMs = DEFAULT_TIMEOUT_MS) {
    const ready = this.frames.filter((record) => {
      try {
        return predicate(record.frame, record)
      } catch {
        return false
      }
    })
    if (ready.length >= count) return ready[count - 1].frame
    const deadline = Date.now() + timeoutMs
    while (Date.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 10))
      const matches = this.frames.filter((record) => {
        try {
          return predicate(record.frame, record)
        } catch {
          return false
        }
      })
      if (matches.length >= count) return matches[count - 1].frame
    }
    throw new Error(`fake hub 等待第 ${count} 帧超时；已收到：${this.summary()}`)
  }

  ofType(type) {
    return this.frames.filter((record) => record.frame.type === type).map((record) => record.frame)
  }

  /** Push one frame to every connected socket (deliver / ping / etc.). */
  send(frame) {
    for (const socket of this.sockets) socket.write(`${JSON.stringify(frame)}\n`)
    return this
  }

  /** Drop all sockets without stopping the server (forces a reconnect). */
  destroyConnection() {
    for (const socket of this.sockets) {
      this.sockets.delete(socket)
      socket.destroy()
    }
  }

  summary() {
    return this.frames.map((record) => record.frame.type).join(',') || '<none>'
  }
}
