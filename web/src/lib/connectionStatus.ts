import type { SseState } from '../api/sse'

/**
 * UI copy for the event-stream connection. Only `live` counts as connected:
 * idle/connecting must not look green before the SSE handshake succeeded.
 */
export type ConnectionPhase = 'connected' | 'connecting' | 'disconnected'

export interface TopbarConnectionView {
  /** data-state on the topbar chip (E2E/debug hook). */
  state: ConnectionPhase
  /** Dot modifier: '' green, 'busy' amber/pending, 'off' red. */
  dotClass: '' | 'busy' | 'off'
  label: string
  title: string
}

export function topbarConnection(status?: SseState, connected?: boolean): TopbarConnectionView {
  const effective: SseState =
    status ?? (connected === true ? 'live' : connected === false ? 'reconnecting' : 'idle')
  switch (effective) {
    case 'live':
      return { state: 'connected', dotClass: '', label: '已连接', title: '连接状态：已连接' }
    case 'connecting':
      return { state: 'connecting', dotClass: 'busy', label: '连接中…', title: '连接状态：连接中…' }
    case 'reconnecting':
      return { state: 'disconnected', dotClass: 'off', label: '重连中…', title: '连接状态：连接断开，正在重连' }
    case 'offline':
      return { state: 'disconnected', dotClass: 'off', label: '已离线', title: '连接状态：已离线' }
    case 'unauthorized':
      return { state: 'disconnected', dotClass: 'off', label: '鉴权失败', title: '连接状态：鉴权失败' }
    case 'idle':
    default:
      return { state: 'connecting', dotClass: 'busy', label: '连接中…', title: '连接状态：等待连接' }
  }
}

export type ConnectionBannerTone = 'reconnecting' | 'offline' | 'unauthorized'

export interface ConnectionBannerView {
  tone: ConnectionBannerTone
  text: string
}

/**
 * Non-blocking strip copy. `unauthorized` is terminal (the stream does not
 * auto-retry), so its copy never promises an automatic reconnect.
 */
export function connectionBannerCopy(status?: SseState): ConnectionBannerView | null {
  switch (status) {
    case 'reconnecting':
      return { tone: 'reconnecting', text: '连接断了，正在重连…' }
    case 'offline':
      return { tone: 'offline', text: '已离线，恢复网络后会自动重连；也可以手动重试。' }
    case 'unauthorized':
      return {
        tone: 'unauthorized',
        text: '访问鉴权失败，请使用新的访问链接（token）重新登录后重试。',
      }
    default:
      return null
  }
}
