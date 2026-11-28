// 平台底座：hub ↔ agent 的 unix socket JSONL 协议。
//
// 一条连接上双向收发，每行一个 JSON 帧。hub 端用 startSocketServer，
// agent 端用 connectToHub（自动重连 + requestId 匹配 + hello/ready/event 便捷方法）。
import fs from 'node:fs'
import net from 'node:net'

export type FrameType =
  | 'hello'
  | 'hello_result'
  | 'ready'
  | 'ready_result'
  | 'tool_call'
  | 'tool_result'
  | 'deliver'
  | 'deliver_result'
  | 'event'

export interface Frame {
  type: FrameType
  requestId?: string
  agentId?: string
  sessionId?: string
  tool?: string
  args?: unknown
  ok?: boolean
  result?: unknown
  error?: { code: string; message: string; hint?: string; retryable?: boolean }
  inputId?: string
  text?: string
  mode?: 'steer' | 'followup'
  applied?: 'steer' | 'followup'
  event?: string
  data?: unknown
  [key: string]: unknown
}

export type FrameHandler = (frame: Frame, reply: (frame: Frame) => void) => void

// ---------------------------------------------------------------------------
// 服务端（hub 侧）
// ---------------------------------------------------------------------------

export interface SocketServer {
  server: net.Server
  sockets: Set<net.Socket>
  close(): Promise<void>
}

export async function startSocketServer(socketPath: string, onFrame: FrameHandler): Promise<SocketServer> {
  try {
    fs.unlinkSync(socketPath)
  } catch {
    // 文件不存在即可
  }
  const sockets = new Set<net.Socket>()
  const server = net.createServer((socket) => {
    sockets.add(socket)
    socket.setEncoding('utf8')
    let buffer = ''
    const reply = (frame: Frame): void => {
      socket.write(JSON.stringify(frame) + '\n')
    }
    socket.on('data', (chunk: string) => {
      buffer += chunk
      let index = buffer.indexOf('\n')
      while (index >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (line) {
          try {
            onFrame(JSON.parse(line) as Frame, reply)
          } catch (error) {
            console.error('[runtime-client] bad frame', error)
          }
        }
        index = buffer.indexOf('\n')
      }
    })
    socket.on('close', () => sockets.delete(socket))
    socket.on('error', () => sockets.delete(socket))
  })
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject)
    server.listen(socketPath, () => resolve())
  })
  return {
    server,
    sockets,
    close: async () => {
      for (const socket of sockets) socket.destroy()
      await new Promise<void>((resolve) => server.close(() => resolve()))
    },
  }
}

// ---------------------------------------------------------------------------
// 客户端（agent 侧）
// ---------------------------------------------------------------------------

/** 结构化客户端错误；可重试的调用方可以按 retryable 决定是否重发。 */
export class HubClientError extends Error {
  code: string
  retryable: boolean

  constructor(code: string, message: string, retryable = false) {
    super(message)
    this.name = 'HubClientError'
    this.code = code
    this.retryable = retryable
  }
}

export interface DisconnectInfo {
  /** 断线原因（连接失败 / 对端关闭时可能有）。 */
  error?: Error
  /** 是否还会继续重连。 */
  willReconnect: boolean
  /** 第几次重连尝试（1 开始）；不重连时为 0。 */
  attempt: number
  /** 下次重连延迟（毫秒）；不重连时为 0。 */
  delayMs: number
}

export interface HubClientHandlers {
  /** 收到服务端主动发来的帧（已被 requestId 匹配消费的回复不会走到这里）。reply 自动带上 requestId。 */
  onFrame?: FrameHandler
  /** 每次连接建立（含重连）后调用；在这里发 hello 最稳。 */
  onConnect?: () => void
  /** 连接断开。主动 close() 不触发。 */
  onDisconnect?: (info: DisconnectInfo) => void
  /** 安排了一次重连（指数退避）。 */
  onReconnect?: (attempt: number, delayMs: number) => void
  /** socket / 处理器异常；连接错误同时也会触发 onDisconnect。 */
  onError?: (error: Error) => void
}

export interface HubClientOptions {
  /** 是否自动重连，默认 true。 */
  reconnect?: boolean
  /** 首次重连延迟，默认 200ms。 */
  reconnectBaseMs?: number
  /** 退避上限，默认 5000ms。 */
  reconnectMaxMs?: number
  /** 退避倍数，默认 2。 */
  reconnectFactor?: number
  /** 最大连续重连次数，默认不设上限。 */
  maxReconnectAttempts?: number
  /** request() 默认超时，默认 15000ms。 */
  requestTimeoutMs?: number
}

export interface HubClient {
  readonly socketPath: string
  /** 当前是否已建立连接。 */
  readonly connected: boolean
  /** 已关闭（close() 之后不可复用）。 */
  readonly closed: boolean
  /** 本次断线后已尝试的重连次数（连上后归零）。 */
  readonly reconnectAttempts: number
  /** 发起连接并保持。首次连上时 resolve；重连失败不会 reject（除非 attempts 用尽或 close()）。 */
  connect(): Promise<void>
  /** 主动关闭：停止重连、拒绝所有待回复请求。 */
  close(): void
  /** 发一帧；未连接时抛 NOT_CONNECTED。 */
  send(frame: Frame): void
  /** 发一帧并等待同 requestId 的回复。 */
  request(frame: Frame, timeoutMs?: number): Promise<Frame>
  hello(payload?: Partial<Frame>): Promise<Frame>
  ready(payload?: Partial<Frame>): Promise<Frame>
  /** 上报事件（不等待回复）。 */
  sendEvent(event: string, data?: unknown): void
}

interface PendingRequest {
  resolve: (frame: Frame) => void
  reject: (error: Error) => void
  timer: NodeJS.Timeout
}

const DEFAULT_RECONNECT_BASE_MS = 200
const DEFAULT_RECONNECT_MAX_MS = 5000
const DEFAULT_RECONNECT_FACTOR = 2
const DEFAULT_REQUEST_TIMEOUT_MS = 15000

export function connectToHub(
  socketPath: string,
  handlers: HubClientHandlers = {},
  options: HubClientOptions = {},
): HubClient {
  const reconnectEnabled = options.reconnect ?? true
  const reconnectBaseMs = options.reconnectBaseMs ?? DEFAULT_RECONNECT_BASE_MS
  const reconnectMaxMs = options.reconnectMaxMs ?? DEFAULT_RECONNECT_MAX_MS
  const reconnectFactor = options.reconnectFactor ?? DEFAULT_RECONNECT_FACTOR
  const maxReconnectAttempts = options.maxReconnectAttempts ?? Infinity
  const requestTimeoutMs = options.requestTimeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS

  const pending = new Map<string, PendingRequest>()
  let socket: net.Socket | null = null
  let buffer = ''
  let connected = false
  let closed = false
  let attempts = 0
  let requestSeq = 0
  let lastError: Error | undefined
  let reconnectTimer: NodeJS.Timeout | null = null
  let connectPromise: Promise<void> | null = null
  let resolveConnect: (() => void) | null = null
  let rejectConnect: ((error: Error) => void) | null = null

  function settleConnectOk(): void {
    const resolve = resolveConnect
    resolveConnect = null
    rejectConnect = null
    connectPromise = null
    resolve?.()
  }

  function settleConnectError(error: Error): void {
    const reject = rejectConnect
    resolveConnect = null
    rejectConnect = null
    connectPromise = null
    reject?.(error)
  }

  function callHandler(fn: (() => void) | undefined): void {
    if (!fn) return
    try {
      fn()
    } catch (error) {
      console.error('[runtime-client] handler failed', error)
    }
  }

  function nextRequestId(): string {
    requestSeq += 1
    return `rq_${Date.now().toString(36)}_${requestSeq}`
  }

  function transmit(frame: Frame): void {
    const current = socket
    if (!current || !connected) {
      throw new HubClientError('NOT_CONNECTED', `未连接到 hub：${socketPath}`, true)
    }
    current.write(`${JSON.stringify(frame)}\n`)
  }

  function failPending(error: Error): void {
    for (const [requestId, entry] of [...pending]) {
      pending.delete(requestId)
      clearTimeout(entry.timer)
      entry.reject(error)
    }
  }

  function handleFrame(frame: Frame): void {
    const requestId = frame.requestId
    if (requestId !== undefined) {
      const entry = pending.get(requestId)
      if (entry) {
        pending.delete(requestId)
        clearTimeout(entry.timer)
        entry.resolve(frame)
        return
      }
    }
    if (!handlers.onFrame) return
    const reply = (out: Frame): void => {
      if (requestId !== undefined && out.requestId === undefined) out.requestId = requestId
      try {
        transmit(out)
      } catch (error) {
        handlers.onError?.(error as Error)
      }
    }
    try {
      handlers.onFrame(frame, reply)
    } catch (error) {
      console.error('[runtime-client] onFrame failed', error)
    }
  }

  function scheduleReconnect(): void {
    if (closed || reconnectTimer) return
    if (!reconnectEnabled) {
      callHandler(() => handlers.onDisconnect?.({ error: lastError, willReconnect: false, attempt: 0, delayMs: 0 }))
      settleConnectError(
        new HubClientError('CONNECT_FAILED', `连接 hub 失败且未开启重连：${socketPath}`, false),
      )
      return
    }
    if (attempts >= maxReconnectAttempts) {
      callHandler(() => handlers.onDisconnect?.({ error: lastError, willReconnect: false, attempt: 0, delayMs: 0 }))
      settleConnectError(
        new HubClientError('CONNECT_FAILED', `重连 hub 次数用尽（${attempts} 次）：${socketPath}`, true),
      )
      return
    }
    attempts += 1
    const delayMs = Math.min(reconnectBaseMs * reconnectFactor ** (attempts - 1), reconnectMaxMs)
    callHandler(() =>
      handlers.onDisconnect?.({ error: lastError, willReconnect: true, attempt: attempts, delayMs }),
    )
    callHandler(() => handlers.onReconnect?.(attempts, delayMs))
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      openSocket()
    }, delayMs)
  }

  function openSocket(): void {
    if (closed || socket) return
    buffer = ''
    const current = net.createConnection({ path: socketPath })
    socket = current
    current.setEncoding('utf8')
    current.setNoDelay(true)

    current.on('connect', () => {
      if (socket !== current) return
      connected = true
      attempts = 0
      lastError = undefined
      settleConnectOk()
      callHandler(handlers.onConnect)
    })

    current.on('data', (chunk: string) => {
      if (socket !== current) return
      buffer += chunk
      let index = buffer.indexOf('\n')
      while (index >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (line) {
          try {
            handleFrame(JSON.parse(line) as Frame)
          } catch (error) {
            console.error('[runtime-client] bad frame', error)
          }
        }
        index = buffer.indexOf('\n')
      }
    })

    current.on('error', (error: Error) => {
      if (socket !== current) return
      lastError = error
      callHandler(() => handlers.onError?.(error))
    })

    current.on('close', () => {
      if (socket !== current) return
      socket = null
      buffer = ''
      connected = false
      failPending(new HubClientError('DISCONNECTED', '与 hub 的连接已断开', true))
      if (closed) return
      scheduleReconnect()
    })
  }

  const client: HubClient = {
    socketPath,
    get connected(): boolean {
      return connected
    },
    get closed(): boolean {
      return closed
    },
    get reconnectAttempts(): number {
      return attempts
    },
    connect(): Promise<void> {
      if (closed) {
        return Promise.reject(new HubClientError('CLIENT_CLOSED', '客户端已关闭，不能重连', false))
      }
      if (connected) return Promise.resolve()
      if (connectPromise) return connectPromise
      connectPromise = new Promise<void>((resolve, reject) => {
        resolveConnect = resolve
        rejectConnect = reject
      })
      // 正在退避等待：复用已排队的重连，等下次连上时 resolve；否则立刻发起一次。
      if (!reconnectTimer) {
        attempts = 0
        openSocket()
      }
      return connectPromise
    },
    close(): void {
      if (closed) return
      closed = true
      if (reconnectTimer) {
        clearTimeout(reconnectTimer)
        reconnectTimer = null
      }
      settleConnectError(new HubClientError('CLIENT_CLOSED', '客户端已关闭', false))
      failPending(new HubClientError('CLIENT_CLOSED', '客户端已关闭', false))
      const current = socket
      socket = null
      connected = false
      buffer = ''
      if (current) current.destroy()
    },
    send(frame: Frame): void {
      transmit(frame)
    },
    request(frame: Frame, timeoutMs: number = requestTimeoutMs): Promise<Frame> {
      if (!connected || !socket) {
        return Promise.reject(new HubClientError('NOT_CONNECTED', `未连接到 hub：${socketPath}`, true))
      }
      const requestId = frame.requestId ?? nextRequestId()
      const out: Frame = { ...frame, requestId }
      return new Promise<Frame>((resolve, reject) => {
        if (pending.has(requestId)) {
          reject(new HubClientError('DUPLICATE_REQUEST_ID', `requestId 已被占用：${requestId}`, false))
          return
        }
        const timer = setTimeout(() => {
          pending.delete(requestId)
          reject(new HubClientError('REQUEST_TIMEOUT', `请求 ${out.type} 超时（${timeoutMs}ms）`, true))
        }, timeoutMs)
        timer.unref?.()
        pending.set(requestId, { resolve, reject, timer })
        try {
          transmit(out)
        } catch (error) {
          pending.delete(requestId)
          clearTimeout(timer)
          reject(error as Error)
        }
      })
    },
    hello(payload: Partial<Frame> = {}): Promise<Frame> {
      return client.request({ ...payload, type: 'hello' })
    },
    ready(payload: Partial<Frame> = {}): Promise<Frame> {
      return client.request({ ...payload, type: 'ready' })
    },
    sendEvent(event: string, data?: unknown): void {
      client.send({ type: 'event', event, data })
    },
  }

  return client
}
