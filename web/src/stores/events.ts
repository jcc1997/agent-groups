import { ref } from 'vue'
import { defineStore } from 'pinia'
import { SseConnection, type SseState } from '../api/sse'
import { pickString } from '../api/normalize'
import type { SseEvent } from '../api/types'
import { useAgentsStore } from './agents'
import { useRoomsStore } from './rooms'
import { useTodosStore } from './todos'
import { useUiStore } from './ui'

/**
 * Global event stream state (D3 §3.3, D6 §7.5).
 *
 * The stream is incremental; every page still does its own REST load and
 * catch-up, so an SSE gap can never lose data permanently.
 */
export const useEventsStore = defineStore('events', () => {
  const status = ref<SseState>('idle')
  const attempt = ref(0)
  const lastEventId = ref<string | undefined>(undefined)
  const liveCount = ref(0)
  const resyncEpoch = ref(0)
  const lastError = ref('')
  let wasDisconnected = false

  let connection: SseConnection | null = null
  let bound = false

  function onWindowOnline(): void {
    restart()
  }

  function onWindowOffline(): void {
    status.value = 'offline'
  }

  function bindWindow(): void {
    if (bound) return
    bound = true
    window.addEventListener('online', onWindowOnline)
    window.addEventListener('offline', onWindowOffline)
  }

  function unbindWindow(): void {
    if (!bound) return
    bound = false
    window.removeEventListener('online', onWindowOnline)
    window.removeEventListener('offline', onWindowOffline)
  }

  function start(): void {
    if (connection) return
    connection = new SseConnection({
      onEvent: handleEvent,
      onState: (next, retryAttempt) => {
        status.value = next
        attempt.value = retryAttempt
        if (next === 'reconnecting' || next === 'offline') {
          wasDisconnected = true
          lastError.value = '连接断开，正在重连…'
        }
        if (next === 'live') {
          liveCount.value += 1
          lastError.value = ''
          if (wasDisconnected) {
            wasDisconnected = false
            resyncEpoch.value += 1
            useUiStore().toast('连接已恢复，正在补齐消息…', 'info')
          }
        }
      },
    })
    connection.start()
    bindWindow()
  }

  function stop(): void {
    connection?.stop()
    connection = null
    unbindWindow()
    status.value = 'idle'
  }

  /** Manual retry from the connection banner. */
  function restart(): void {
    if (connection) connection.restart()
    else start()
  }

  function handleEvent(event: SseEvent): void {
    const agents = useAgentsStore()
    const rooms = useRoomsStore()
    const todos = useTodosStore()
    const ui = useUiStore()

    lastEventId.value = event.id ?? lastEventId.value

    switch (event.type) {
      case 'message.created':
      case 'message.updated':
        rooms.applyIncomingMessage(event.data)
        break
      case 'room.updated':
        rooms.applyRoomUpdate(event.data)
        break
      case 'room.closed':
        rooms.applyRoomClosed(event.data)
        rooms.applyRoomUpdate(event.data)
        break
      case 'agent.status':
        agents.applyStatusEvent(event.data)
        break
      case 'todo.created':
      case 'todo.updated':
        todos.applyEvent(event.data)
        break
      case 'delivery.failed': {
        const reason = pickString(event.data, 'message', 'reason', 'error') ?? '消息投递失败。'
        ui.toast(`投递失败：${reason}`, 'error')
        break
      }
      case 'system.notice': {
        const text = pickString(event.data, 'message', 'text', 'summary') ?? '系统通知'
        ui.toast(text, 'info')
        break
      }
      default:
        break
    }
  }

  function reset(): void {
    stop()
    liveCount.value = 0
    resyncEpoch.value = 0
    lastError.value = ''
    wasDisconnected = false
  }

  return { status, attempt, lastEventId, liveCount, resyncEpoch, lastError, start, stop, restart, reset }
})
