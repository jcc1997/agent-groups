#!/usr/bin/env node
// 假 hub：真的监听 unix socket，按 driver 协议 v1（JSONL）与插件握手。
//
// 它不是平台 hub 的实现，只提供测试需要的确定性行为：
//   - hello  → hello_result（默认 ok:true）
//   - ready  → ready_result（默认 ok:true）
//   - tool_call → tool_result（默认把 args 原样 echo 回来）
//   - deliver / event / pong 只记录，不主动回
//
// 用法见 driver/test/handshake.test.mjs。
import fs from 'node:fs'
import net from 'node:net'

const DEFAULT_TIMEOUT_MS = 5000

export class FakeHub {
  /**
   * @param {object} options
   * @param {string} options.socketPath          监听路径
   * @param {string} [options.agentId]           hello 期望的 agentId（空则不校验）
   * @param {string} [options.token]             hello 期望的 token（空则不校验）
   * @param {object|function} [options.helloResult]  hello_result（对象或 (frame)=>对象）
   * @param {object|function} [options.readyResult]  ready_result（对象或 (frame)=>对象）
   * @param {function} [options.onFrame]         (frame, hub, socket) 自定义处理，返回 true 表示不再走默认回复
   * @param {function} [options.onToolCall]      (frame, hub, socket) 自定义 tool_call 处理
   */
  constructor(options = {}) {
    this.options = options
    this.socketPath = options.socketPath
    this.frames = []
    this.connections = 0
    this.sockets = new Set()
    this.waiters = []
    this.server = null
    this.closed = false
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
    this.closed = true
    for (const waiter of this.waiters.splice(0)) {
      clearTimeout(waiter.timer)
      waiter.reject(new Error('fake hub stopped'))
    }
    for (const socket of this.sockets) socket.destroy()
    this.sockets.clear()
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
      let index
      while ((index = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (!line) continue
        let frame
        try {
          frame = JSON.parse(line)
        } catch (error) {
          this.record({ type: '__bad_json__', raw: line, error: String(error) })
          continue
        }
        this.handleFrame(frame, socket)
      }
    })
    socket.on('error', () => {})
    socket.on('close', () => this.sockets.delete(socket))
  }

  handleFrame(frame, socket) {
    const record = { frame, socket, at: Date.now() }
    this.frames.push(record)
    this.notifyWaiters(record)

    if (typeof this.options.onFrame === 'function') {
      if (this.options.onFrame(frame, this, socket) === true) return
    }

    switch (frame.type) {
      case 'hello': {
        const mismatch = []
        if (this.options.agentId && frame.agentId !== this.options.agentId) mismatch.push('agentId')
        if (this.options.token && frame.token !== this.options.token) mismatch.push('token')
        const result =
          mismatch.length > 0
            ? {
                type: 'hello_result',
                ok: false,
                error: {
                  code: 'UNAUTHORIZED',
                  message: `hello 不匹配：${mismatch.join(', ')}`,
                  retryable: true,
                },
              }
            : resolveOption(this.options.helloResult, frame, { type: 'hello_result', ok: true })
        socket.write(`${JSON.stringify(result)}\n`)
        return
      }
      case 'ready': {
        const result = resolveOption(this.options.readyResult, frame, { type: 'ready_result', ok: true })
        socket.write(`${JSON.stringify(result)}\n`)
        return
      }
      case 'tool_call': {
        if (typeof this.options.onToolCall === 'function') {
          this.options.onToolCall(frame, this, socket)
          return
        }
        if (frame.tool === 'echo') {
          socket.write(
            `${JSON.stringify({
              type: 'tool_result',
              requestId: frame.requestId,
              ok: true,
              result: {
                ok: true,
                tool: 'echo',
                echo: frame.args ?? null,
                agentId: frame.agentId ?? null,
                sessionId: frame.sessionId ?? null,
                ts: Date.now(),
              },
            })}\n`,
          )
          return
        }
        socket.write(
          `${JSON.stringify({
            type: 'tool_result',
            requestId: frame.requestId,
            ok: false,
            error: { code: 'UNKNOWN_TOOL', message: `hub 不认识工具 ${String(frame.tool)}`, retryable: false },
          })}\n`,
        )
        return
      }
      case 'ping':
        socket.write(`${JSON.stringify({ type: 'pong', ts: Date.now() })}\n`)
        return
      default:
        // deliver_result / event / pong 等只记录。
        return
    }
  }

  record(frame) {
    const record = { frame, socket: null, at: Date.now() }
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

  /** 等一帧；先查历史，避免测试与事件竞争。 */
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

  ofType(type) {
    return this.frames.filter((record) => record.frame.type === type).map((record) => record.frame)
  }

  /** 主动给所有连接发一帧（deliver 等）。 */
  broadcast(frame) {
    for (const socket of this.sockets) socket.write(`${JSON.stringify(frame)}\n`)
    return this
  }

  summary() {
    return this.frames.map((record) => record.frame.type).join(',') || '<none>'
  }
}

function resolveOption(value, frame, fallback) {
  if (typeof value === 'function') return { ...fallback, ...value(frame) }
  if (value && typeof value === 'object') return { ...fallback, ...value }
  return fallback
}

export default FakeHub
