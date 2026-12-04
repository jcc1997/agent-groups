// Curator 自动触发：直聊静默 30 秒后，为对应项目跑一次 curator。
// 不常驻 agent；失败不阻塞主流程，按冷却时间重试。
import type { PlatformConfig } from '../../platform/config.ts'
import type { Services } from '../services.ts'
import type { Trace } from '../../platform/trace.ts'
import { runCurator } from './index.ts'
import { resolveProjectForLeader } from './brief.ts'

export interface CuratorWatcherOptions {
  services: Services
  config: PlatformConfig
  trace: Trace
  intervalMs?: number
  idleMs?: number
  cooldownMs?: number
}

export function startCuratorWatcher(options: CuratorWatcherOptions): () => void {
  const { services, config, trace } = options
  if (!config.curatorEnabled) return () => undefined
  const intervalMs = options.intervalMs ?? 5000
  const idleMs = options.idleMs ?? 30_000
  const cooldownMs = options.cooldownMs ?? 120_000
  const lastAttempt = new Map<string, number>()
  const running = new Set<string>()

  const scan = async (): Promise<void> => {
    const now = Date.now()
    for (const room of services.rooms.listRooms({ kind: 'direct' })) {
      const leaderMember = services.rooms
        .listMembers(room.id)
        .find((member) => member.role === 'leader' && member.agentId)
      if (!leaderMember?.agentId) continue
      const projectId = resolveProjectForLeader(services, leaderMember.agentId)
      if (!projectId) continue
      const scope = `room:${room.id}`
      const latest = services.rooms.latestSeq(scope)
      if (latest === 0) continue
      const lastMessage = services.rooms.getMessages({ roomId: room.id, limit: 1 })[0]
      if (!lastMessage) continue
      const lastTs = Date.parse(lastMessage.ts)
      if (!Number.isFinite(lastTs) || now - lastTs < idleMs) continue
      const job = services.store.db
        .prepare("SELECT input_cursor FROM curator_jobs WHERE project_id = ? AND room_id = ? AND status = 'ok' ORDER BY rowid DESC LIMIT 1")
        .get(projectId, room.id) as { input_cursor?: number } | undefined
      if (latest <= Number(job?.input_cursor ?? 0)) continue
      const key = `${projectId}:${room.id}`
      if (running.has(key)) continue
      if (now - (lastAttempt.get(key) ?? 0) < cooldownMs) continue
      lastAttempt.set(key, now)
      running.add(key)
      void runCurator(
        { services, config, trace },
        { projectId, roomId: room.id, trigger: 'direct-idle' },
      )
        .catch((error) => trace.write('curator.watcher_error', { projectId, roomId: room.id, error: String(error) }))
        .finally(() => running.delete(key))
    }
  }

  const timer = setInterval(() => {
    void scan().catch((error) => trace.write('curator.watcher_error', { error: String(error) }))
  }, intervalMs)
  timer.unref?.()
  return () => clearInterval(timer)
}
