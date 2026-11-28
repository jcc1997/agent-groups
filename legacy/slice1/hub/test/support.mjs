/**
 * hub/test/support.mjs — hub 测试共用的假 driver / CLI 客户端 / hub 进程管理。
 * 不是测试文件本身（文件名不以 .test.js 结尾，node --test 不会单独跑它）。
 */

import net from 'node:net'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawn } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { Hub } from '../server.mjs'

export const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
export const HUB_SERVER = path.join(ROOT, 'hub', 'server.mjs')
export const TOKEN = 'test-token-0123456789abcdef'

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

/** 当前 node 是否支持 node:sqlite（不支持时相关测试 skip）。 */
export async function sqliteAvailable() {
  try {
    await import('node:sqlite')
    return true
  } catch {
    return false
  }
}

export async function waitUntil(check, { timeoutMs = 8_000, intervalMs = 25, label = 'condition' } = {}) {
  const deadline = Date.now() + timeoutMs
  let lastError = null
  while (Date.now() < deadline) {
    try {
      const value = await check()
      if (value) return value
    } catch (error) {
      lastError = error
    }
    await sleep(intervalMs)
  }
  throw new Error(`等待超时：${label}${lastError ? `（最后错误：${lastError.message}）` : ''}`)
}

/** 一个遵守 hub↔driver 协议的最小客户端（模拟 driver/ 插件）。 */
export class FakeDriver {
  constructor({ socketPath, agentId, token, sessionId = null }) {
    this.socketPath = socketPath
    this.agentId = agentId
    this.token = token
    this.sessionId = sessionId ?? `sess-${agentId}`
    this.socket = null
    this.buffer = ''
    this.frames = []
    this.waiters = []
    this.delivers = []
    this.toolResults = new Map()
    this.requestCounter = 0
    this.deliverHandler = null
  }

  async connect() {
    this.socket = await new Promise((resolve, reject) => {
      const socket = net.connect(this.socketPath)
      socket.setEncoding('utf8')
      socket.once('connect', () => resolve(socket))
      socket.once('error', reject)
    })
    this.socket.on('data', (chunk) => this._onData(chunk))
    this.socket.on('error', () => {})
    return this
  }

  _onData(chunk) {
    this.buffer += chunk
    let index
    while ((index = this.buffer.indexOf('\n')) >= 0) {
      const line = this.buffer.slice(0, index).trim()
      this.buffer = this.buffer.slice(index + 1)
      if (!line) continue
      let frame
      try {
        frame = JSON.parse(line)
      } catch {
        continue
      }
      if (frame.type === 'deliver') {
        this.delivers.push(frame)
        if (this.deliverHandler) this.deliverHandler(frame)
        continue
      }
      if (frame.type === 'tool_result') {
        const waiter = this.toolResults.get(frame.requestId)
        if (waiter) {
          this.toolResults.delete(frame.requestId)
          waiter(frame)
        }
        continue
      }
      this.frames.push(frame)
      for (const waiter of [...this.waiters]) {
        if (waiter.predicate(frame)) {
          this.waiters.splice(this.waiters.indexOf(waiter), 1)
          clearTimeout(waiter.timer)
          waiter.resolve(frame)
        }
      }
    }
  }

  waitFor(predicate, { timeoutMs = 8_000, label = 'frame' } = {}) {
    const existing = this.frames.find(predicate)
    if (existing) return Promise.resolve(existing)
    return new Promise((resolve, reject) => {
      const waiter = { predicate, resolve, reject }
      const timer = setTimeout(() => {
        const index = this.waiters.indexOf(waiter)
        if (index >= 0) this.waiters.splice(index, 1)
        reject(new Error(`等待 ${label} 超时`))
      }, timeoutMs)
      if (typeof timer.unref === 'function') timer.unref()
      waiter.timer = timer
      this.waiters.push(waiter)
    })
  }

  send(frame) {
    this.socket.write(`${JSON.stringify(frame)}\n`)
  }

  async hello({ token = this.token, agentId = this.agentId } = {}) {
    this.send({ type: 'hello', protocol: 1, agentId, token, pid: process.pid, agentDir: `/tmp/${agentId}` })
    return this.waitFor((frame) => frame.type === 'hello_result', { label: 'hello_result' })
  }

  async ready(extra = {}) {
    this.send({ type: 'ready', agentId: this.agentId, sessionId: this.sessionId, resumed: false, cwd: '/tmp/work', pid: process.pid, ...extra })
    return this.waitFor((frame) => frame.type === 'ready_result', { label: 'ready_result' })
  }

  async toolCall(tool, args = {}, { timeoutMs = 8_000 } = {}) {
    const requestId = `tc-${++this.requestCounter}`
    const response = new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.toolResults.delete(requestId)
        reject(new Error(`tool_call ${tool} 超时`))
      }, timeoutMs)
      if (typeof timer.unref === 'function') timer.unref()
      this.toolResults.set(requestId, (frame) => {
        clearTimeout(timer)
        resolve(frame)
      })
    })
    this.send({ type: 'tool_call', requestId, agentId: this.agentId, sessionId: this.sessionId, tool, args })
    return response
  }

  sendEvent(event, extra = {}) {
    this.send({ type: 'event', event, agentId: this.agentId, sessionId: this.sessionId, ts: Date.now(), ...extra })
  }

  /** 自动回 deliver_result（默认 applied 同 mode）。 */
  autoAckDelivers() {
    this.deliverHandler = (frame) => this.send({ type: 'deliver_result', inputId: frame.inputId, ok: true, applied: frame.mode })
  }

  close() {
    try {
      this.socket.destroy()
    } catch {
      /* ignore */
    }
  }
}

export async function cliCall(socketPath, token, cmd, params = {}, { timeoutMs = 8_000 } = {}) {
  return new Promise((resolve, reject) => {
    const socket = net.connect(socketPath)
    socket.setEncoding('utf8')
    let buffer = ''
    const timer = setTimeout(() => {
      socket.destroy()
      reject(new Error(`CLI ${cmd} 超时`))
    }, timeoutMs)
    socket.on('connect', () => socket.write(`${JSON.stringify({ type: 'cli', id: 1, token, cmd, params })}\n`))
    socket.on('error', reject)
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
        } catch {
          continue
        }
        if (frame.type !== 'cli_result') continue
        clearTimeout(timer)
        socket.destroy()
        if (frame.ok) resolve(frame.result)
        else reject(Object.assign(new Error(frame.error?.message ?? 'cli 失败'), { code: frame.error?.code }))
      }
    })
  })
}

/** 起一个进程内 Hub（同一进程里的 SQLite）。 */
export async function setupHub({ token = TOKEN, homeDir = null, databaseFile = null } = {}) {
  const resolvedHome = homeDir ?? fs.mkdtempSync(path.join(os.tmpdir(), 'ag-hub-test-'))
  const socketPath = path.join(resolvedHome, 'hub.sock')
  const hub = new Hub({ homeDir: resolvedHome, socketPath, token, tickMs: 10, deliveryTimeoutMs: 800, databaseFile })
  await hub.start()
  return {
    hub,
    homeDir: resolvedHome,
    socketPath,
    token,
    cleanup: async ({ removeHome = true } = {}) => {
      try {
        await hub.stop({ reason: 'test' })
      } catch {
        /* already stopped */
      }
      if (removeHome) fs.rmSync(resolvedHome, { recursive: true, force: true })
    },
  }
}

export function readTokenFile(homeDir) {
  return fs.readFileSync(path.join(homeDir, 'token'), 'utf8').trim()
}

/**
 * 起一个独立的 hub 子进程（SIGKILL/重启测试用）。
 * @returns {{pid:number, proc:import('node:child_process').ChildProcess, socketPath:string, homeDir:string, token:string, logs:()=>string, stop:()=>Promise<void>, kill:()=>Promise<void>}}
 */
export async function spawnHubProcess({ homeDir, socketPath = null, token = null } = {}) {
  const resolvedHome = homeDir ?? fs.mkdtempSync(path.join(os.tmpdir(), 'ag-hub-proc-'))
  const resolvedSocket = socketPath ?? path.join(resolvedHome, 'hub.sock')
  let stdout = ''
  let stderr = ''
  const proc = spawn(process.execPath, ['--disable-warning=ExperimentalWarning', HUB_SERVER], {
    env: { ...process.env, AG_HOME: resolvedHome, AG_HUB_SOCKET: resolvedSocket },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  proc.stdout.setEncoding('utf8')
  proc.stderr.setEncoding('utf8')
  proc.stdout.on('data', (chunk) => {
    stdout += chunk
  })
  proc.stderr.on('data', (chunk) => {
    stderr += chunk
  })
  const handle = {
    pid: proc.pid,
    proc,
    homeDir: resolvedHome,
    socketPath: resolvedSocket,
    token: token ?? null,
    logs: () => `stdout:\n${stdout}\nstderr:\n${stderr}`,
    async stop() {
      if (proc.exitCode !== null || proc.signalCode !== null) return
      proc.kill('SIGTERM')
      await new Promise((resolve) => {
        const timer = setTimeout(() => {
          try {
            proc.kill('SIGKILL')
          } catch {
            /* ignore */
          }
          resolve()
        }, 5_000)
        proc.once('exit', () => {
          clearTimeout(timer)
          resolve()
        })
      })
    },
    async kill() {
      if (proc.exitCode !== null || proc.signalCode !== null) return
      proc.kill('SIGKILL')
      await new Promise((resolve) => proc.once('exit', () => resolve()))
    },
  }
  // 等 socket 就绪（token 文件由 hub start() 创建，可能有毫秒级延迟）
  const deadline = Date.now() + 15_000
  for (;;) {
    try {
      if (fs.existsSync(path.join(resolvedHome, 'token'))) {
        handle.token = readTokenFile(resolvedHome)
        await cliCall(resolvedSocket, handle.token, 'ping', {}, { timeoutMs: 1_000 })
        break
      }
    } catch {
      /* retry */
    }
    if (proc.exitCode !== null) throw new Error(`hub 子进程提前退出（code=${proc.exitCode}）：${handle.logs()}`)
    if (Date.now() > deadline) throw new Error(`hub 子进程 15s 内没就绪：${handle.logs()}`)
    await sleep(100)
  }
  return handle
}
