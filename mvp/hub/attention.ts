// 注意力服务：leader 空闲超过阈值时，如果别的房间有未读，推一条 notice 提醒它。
// 不改变订阅、不切房间；leader 自己决定回不回去。
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'
import type { Trace } from '../platform/trace.ts'

export interface AttentionOptions {
  services: Services
  manager: AgentManager
  trace: Trace
  /** 扫描间隔，默认 10s。 */
  intervalMs?: number
  /** 空闲多久提醒，默认 60s。 */
  idleMs?: number
  /** 同一 leader 再次提醒的最小间隔，默认 10 分钟。 */
  cooldownMs?: number
}

function roomScope(roomId: string): string {
  return `room:${roomId}`
}

/** 启动空闲注意力提醒；返回停止函数。 */
export function startAttentionMonitor(options: AttentionOptions): () => void {
  const { services, manager, trace } = options
  const intervalMs = options.intervalMs ?? 10_000
  const idleMs = options.idleMs ?? 60_000
  const cooldownMs = options.cooldownMs ?? 10 * 60_000
  const idleSince = new Map<string, number>()
  const lastNotified = new Map<string, { at: number; count: number }>()

  const scan = (): void => {
    const now = Date.now()
    for (const agent of services.agent.listAgents(services.store)) {
      if (agent.role !== 'leader') continue
      if (agent.status !== 'idle') {
        idleSince.delete(agent.id)
        continue
      }
      if (!idleSince.has(agent.id)) {
        idleSince.set(agent.id, now)
        continue
      }
      if (now - (idleSince.get(agent.id) ?? now) < idleMs) continue

      const subscription = services.delivery.current(agent.id)
      let count = 0
      for (const room of services.rooms.listRooms({ kind: 'work' })) {
        if (room.id === subscription?.roomId) continue
        const member = services.rooms.listMembers(room.id).find((item) => item.agentId === agent.id)
        if (!member) continue
        const latest = services.rooms.latestSeq(roomScope(room.id))
        const cursor = services.rooms.getCursor(roomScope(room.id), member.id)
        if (latest > cursor) count += latest - cursor
      }
      if (count <= 0) {
        lastNotified.delete(agent.id)
        continue
      }
      const previous = lastNotified.get(agent.id)
      if (previous && now - previous.at < cooldownMs) continue
      lastNotified.set(agent.id, { at: now, count })
      try {
        services.inbox.push({
          agentId: agent.id,
          kind: 'attention.backlog',
          priority: 3,
          payload: {
            title: '办公室有新消息',
            text: `办公室有 ${count} 条新消息`,
            count,
          },
        })
        trace.write('attention.backlog', { agentId: agent.id, count })
        void import('./notices.ts')
          .then(({ flushNotices }) => flushNotices(services, manager, agent.id))
          .catch(() => undefined)
      } catch {
        // 提醒失败不影响主流程
      }
    }
  }

  const timer = setInterval(scan, intervalMs)
  timer.unref?.()
  return () => clearInterval(timer)
}
