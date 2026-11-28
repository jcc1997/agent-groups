/**
 * fake-hub.mjs — a minimal stand-in for the Agent Groups hub used by
 * driver/test. It owns a real unix-domain socket, speaks the exact JSONL
 * protocol documented in driver/README.md (protocol v1), and lets a test
 * observe every frame and answer every frame the hub would answer.
 *
 * It is intentionally dumb: it does not implement rooms, connectors or
 * gates. Tests drive those answers explicitly so the driver contract is
 * verified byte-for-byte instead of through hub internals.
 */
import fs from 'node:fs'
import net from 'node:net'

const DEFAULT_TIMEOUT_MS = 5000

export class FakeHub {
  /**
   * @param {string} socketPath - unix socket path to listen on.
   * @param {object} [options]
   * @param {string|null} [options.token] - accepted hello token (null = accept any).
   * @param {boolean} [options.autoHello] - answer hello automatically.
   * @param {boolean} [options.autoReady] - answer ready automatically.
   * @param {(frame: object, conn: object) => object|undefined} [options.onToolCall]
   *   optional synchronous answer for a tool_call frame.
   */
  constructor(socketPath, options = {}) {
    this.socketPath = socketPath
    this.token = options.token === undefined ? null : options.token
    this.autoHello = options.autoHello !== false
    this.autoReady = options.autoReady !== false
    this.onToolCall = options.onToolCall || null
    this.server = null
    this.listening = false
    this.connections = []
    this.frames = [] // { index, at, conn, frame }
    this.waiters = new Set()
    this.hellos = []
    this.readies = []
    this.delivers = []
    this.toolCalls = []
    this.errors = []
    this.nextConnId = 1
  }

  /** Start listening. Any stale socket file is replaced. */
  async listen() {
    fs.mkdirSync(requireDirname(this.socketPath), { recursive: true })
    fs.rmSync(this.socketPath, { force: true })
    this.server = net.createServer((socket) => this.#onConnection(socket))
    await new Promise((resolve, reject) => {
      const onError = (error) => { this.server.removeListener('listening', onListening); reject(error) }
      const onListening = () => { this.server.removeListener('error', onError); resolve() }
      this.server.once('error', onError)
      this.server.once('listening', onListening)
      this.server.listen(this.socketPath)
    })
    this.listening = true
    return this
  }

  #onConnection(socket) {
    const conn = {
      id: this.nextConnId++,
      socket,
      buffer: '',
      closed: false,
      frames: [],
    }
    this.connections.push(conn)
    socket.setEncoding('utf8')
    socket.on('data', (chunk) => {
      conn.buffer += chunk
      let index
      while ((index = conn.buffer.indexOf('\n')) >= 0) {
        const line = conn.buffer.slice(0, index)
        conn.buffer = conn.buffer.slice(index + 1)
        if (!line.trim()) continue
        let frame
        try {
          frame = JSON.parse(line)
        } catch (error) {
          this.errors.push({ conn: conn.id, kind: 'bad-json', line: line.slice(0, 200), error: error.message })
          continue
        }
        this.#onFrame(conn, frame)
      }
    })
    socket.on('error', () => { /* close handler records it */ })
    socket.on('close', () => { conn.closed = true })
  }

  #onFrame(conn, frame) {
    const record = { index: this.frames.length, at: Date.now(), conn, frame }
    this.frames.push(record)
    conn.frames.push(record)
    for (const waiter of [...this.waiters]) {
      if (!waiter.predicate(record)) continue
      this.waiters.delete(waiter)
      clearTimeout(waiter.timer)
      waiter.resolve(record)
    }
    switch (frame.type) {
      case 'hello': {
        this.hellos.push({ conn: conn.id, frame, at: Date.now() })
        if (!this.autoHello) return
        const accepted = this.token === null || frame.token === this.token
        this.send(conn, accepted
          ? { type: 'hello_result', ok: true }
          : { type: 'hello_result', ok: false, error: { code: 'UNAUTHORIZED', message: 'bad agent token' } })
        return
      }
      case 'ready': {
        this.readies.push({ conn: conn.id, frame, at: Date.now() })
        if (this.autoReady) this.send(conn, { type: 'ready_result', ok: true })
        return
      }
      case 'tool_call': {
        this.toolCalls.push({ conn: conn.id, frame, at: Date.now() })
        if (this.onToolCall) {
          const answer = this.onToolCall(frame, conn)
          if (answer) this.send(conn, answer)
        }
        return
      }
      case 'deliver_result': {
        this.delivers.push({ conn: conn.id, frame, at: Date.now() })
        return
      }
      case 'ping':
        this.send(conn, { type: 'pong', ts: Date.now() })
        return
      default:
        return
    }
  }

  // ---- sending --------------------------------------------------------------

  /** Write one frame to the given connection. */
  send(conn, frame) {
    if (!conn || conn.closed) return false
    try {
      conn.socket.write(`${JSON.stringify(frame)}\n`)
      return true
    } catch {
      return false
    }
  }

  /** Write one frame to the most recent live connection. */
  sendLatest(frame) {
    const conn = this.latestConnection()
    return conn ? this.send(conn, frame) : false
  }

  latestConnection() {
    for (let i = this.connections.length - 1; i >= 0; i -= 1) {
      if (!this.connections[i].closed) return this.connections[i]
    }
    return null
  }

  /** Answer a tool_call record (from waitForFrame / hub.toolCalls). */
  replyTool(callRecordOrFrame, payload) {
    const record = callRecordOrFrame && callRecordOrFrame.frame ? callRecordOrFrame : null
    const frame = record ? record.frame : callRecordOrFrame
    const conn = record ? record.conn : this.latestConnection()
    if (!frame || !frame.requestId) throw new Error('replyTool: not a tool_call frame')
    return this.send(conn, { type: 'tool_result', requestId: frame.requestId, ...payload })
  }

  /** Send a delivery and wait for the driver's deliver_result. */
  async deliver(inputId, text, mode, timeoutMs = DEFAULT_TIMEOUT_MS) {
    const from = this.frames.length
    const conn = this.latestConnection()
    if (!conn) throw new Error('deliver: no live driver connection')
    this.send(conn, { type: 'deliver', inputId, text, mode })
    const record = await this.waitForFrame(
      (item) => item.frame.type === 'deliver_result' && item.frame.inputId === inputId,
      { timeoutMs, from, label: `deliver_result(${inputId})` },
    )
    return record.frame
  }

  // ---- observation ----------------------------------------------------------

  /** Current frame count; pass as `from` to waitForFrame to scope a stage. */
  mark() {
    return this.frames.length
  }

  /**
   * Resolve with the first recorded frame matching `predicate`, scanning from
   * `from` and waiting for future frames.
   * @param {(item: {index:number,at:number,conn:object,frame:object}) => boolean} predicate
   * @param {object} [options] - { timeoutMs, from, label }
   */
  waitForFrame(predicate, options = {}) {
    const timeoutMs = options.timeoutMs === undefined ? DEFAULT_TIMEOUT_MS : options.timeoutMs
    const from = options.from === undefined ? 0 : options.from
    const label = options.label || 'frame'
    for (let index = from; index < this.frames.length; index += 1) {
      if (predicate(this.frames[index])) return Promise.resolve(this.frames[index])
    }
    return new Promise((resolve, reject) => {
      const waiter = {
        predicate: (record) => record.index >= from && predicate(record),
        resolve,
      }
      waiter.timer = setTimeout(() => {
        this.waiters.delete(waiter)
        reject(new Error(`timed out after ${timeoutMs}ms waiting for ${label}; frames=${this.frames.length}`))
      }, timeoutMs)
      if (typeof waiter.timer.unref === 'function') waiter.timer.unref()
      this.waiters.add(waiter)
    })
  }

  /** Wait for a frame of one type (optionally matching extra predicate). */
  waitForType(type, options = {}) {
    const extra = options.extra || (() => true)
    return this.waitForFrame((item) => item.frame.type === type && extra(item.frame), {
      ...options,
      label: options.label || type,
    })
  }

  /** Wait until the hub has seen at least `count` driver connections. */
  async waitForConnections(count, timeoutMs = DEFAULT_TIMEOUT_MS) {
    const deadline = Date.now() + timeoutMs
    while (Date.now() < deadline) {
      if (this.connections.length >= count) return this.connections[count - 1]
      await sleep(10)
    }
    throw new Error(`timed out waiting for ${count} hub connections; saw ${this.connections.length}`)
  }

  /** Frames with a given type (whole history). */
  framesOfType(type) {
    return this.frames.filter((item) => item.frame.type === type)
  }

  // ---- lifecycle ------------------------------------------------------------

  /**
   * Close the server.
   * @param {object} [options] - { unlink } whether to remove the socket file.
   */
  async close(options = {}) {
    const unlink = options.unlink !== false
    for (const conn of this.connections) {
      if (conn.closed) continue
      try {
        conn.socket.destroy()
      } catch {
        /* ignore */
      }
      conn.closed = true
    }
    this.connections = []
    if (this.server) {
      const server = this.server
      this.server = null
      await new Promise((resolve) => {
        server.close(() => resolve())
      })
    }
    this.listening = false
    if (unlink) fs.rmSync(this.socketPath, { force: true })
  }
}

function requireDirname(file) {
  const index = file.lastIndexOf('/')
  return index <= 0 ? '.' : file.slice(0, index)
}

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
