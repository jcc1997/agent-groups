import { parseBusEvent, readMessageFromEvent } from './client.ts'
import type { RawRoomMessage, RealtimeTransport } from './types.ts'

// 直聊实时更新：优先 SSE（/api/events），连不上就静默降级成轮询，不在页面上报错。
// hub/server.ts 的 SSE 每帧 data 是 { topic, data }；只有 topic=message 需要即时刷新。

export const POLL_INTERVAL_MS = 4000

export interface RealtimeHandlers {
  /** 收到一条房间消息（可能是本房间，也可能是别的房间，由调用方过滤）。 */
  onMessage(message: RawRoomMessage): void
  /** 房间元信息变化（创建 / 关闭），可以重拉房间列表。 */
  onRoomsChanged?(): void
  /** 轮询节拍；调用方拉一次增量消息。 */
  onPoll(): void
  onTransport(transport: RealtimeTransport): void
  pollIntervalMs?: number
}

export function startRoomEvents(handlers: RealtimeHandlers): () => void {
  let stopped = false
  let source: EventSource | null = null
  let pollTimer: ReturnType<typeof setInterval> | null = null
  const interval = handlers.pollIntervalMs ?? POLL_INTERVAL_MS

  function stopPolling(): void {
    if (pollTimer !== null) {
      clearInterval(pollTimer)
      pollTimer = null
    }
  }

  function startPolling(): void {
    if (stopped || pollTimer !== null) return
    handlers.onTransport('polling')
    pollTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return
      handlers.onPoll()
    }, interval)
  }

  function handleVisibility(): void {
    if (typeof document === 'undefined' || document.hidden) return
    if (pollTimer !== null) handlers.onPoll()
  }

  if (typeof document !== 'undefined') {
    document.addEventListener('visibilitychange', handleVisibility)
  }

  function closeSource(): void {
    source?.close()
    source = null
  }

  function connect(): void {
    if (stopped) return
    if (typeof EventSource === 'undefined') {
      startPolling()
      return
    }
    try {
      source = new EventSource('/api/events')
    } catch {
      startPolling()
      return
    }

    source.onopen = () => {
      if (stopped) return
      stopPolling()
      handlers.onTransport('sse')
    }

    source.onmessage = (event: MessageEvent) => {
      if (stopped) return
      const parsed = parseBusEvent(String(event.data))
      if (!parsed) return
      if (parsed.topic === 'message') {
        const message = readMessageFromEvent(parsed.data)
        if (message) handlers.onMessage(message)
        return
      }
      if (parsed.topic === 'room' || parsed.topic === 'room.created' || parsed.topic === 'room.closed') {
        handlers.onRoomsChanged?.()
      }
    }

    source.onerror = () => {
      if (stopped) return
      // 浏览器会自动重连；这里主动关掉并改用轮询，避免反复报错拖慢页面。
      closeSource()
      startPolling()
    }
  }

  connect()

  return () => {
    stopped = true
    if (typeof document !== 'undefined') {
      document.removeEventListener('visibilitychange', handleVisibility)
    }
    stopPolling()
    closeSource()
  }
}
