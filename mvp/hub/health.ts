// agent 健康检查：运行中的 agent 长时间无活动时，给它的 leader 推一条 notice。
// 这是服务性功能：只提醒，不替人做决定，也不中断 agent。
import fs from 'node:fs'
import path from 'node:path'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'
import type { Trace } from '../platform/trace.ts'

export interface HealthOptions {
  services: Services
  manager: AgentManager
  trace: Trace
  /** 检查间隔，默认 60s。 */
  intervalMs?: number
  /** 多久无活动算停滞，默认 15 分钟。 */
  stallMs?: number
  /** 同一 agent 两次提醒的最小间隔，默认 30 分钟。 */
  cooldownMs?: number
}

function latestSessionMtime(agentDir: string): number {
  const root = path.join(agentDir, 'dsh-home', 'sessions')
  let latest = 0
  const walk = (dir: string): void => {
    let entries: fs.Dirent[]
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true })
    } catch {
      return
    }
    for (const entry of entries) {
      const full = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        walk(full)
        continue
      }
      try {
        const stat = fs.statSync(full)
        if (stat.mtimeMs > latest) latest = stat.mtimeMs
      } catch {
        // 文件可能被写走，忽略
      }
    }
  }
  walk(root)
  return latest
}

/** 启动周期性健康检查；返回停止函数。 */
export function startHealthMonitor(options: HealthOptions): () => void {
  const { services, manager, trace } = options
  const intervalMs = options.intervalMs ?? 60_000
  const stallMs = options.stallMs ?? 15 * 60_000
  const cooldownMs = options.cooldownMs ?? 30 * 60_000
  const lastNotified = new Map<string, number>()

  const check = (): void => {
    const now = Date.now()
    for (const agent of services.agent.listAgents(services.store)) {
      if (agent.status !== 'running') continue
      const frameAt = manager.lastActivityAt(agent.id)
      const sessionAt = latestSessionMtime(agent.agentDir)
      const last = Math.max(frameAt, sessionAt)
      const stalled = last === 0 || now - last >= stallMs
      const nowIso = new Date(now).toISOString()
      if (!stalled) {
        setAgentHealth(services.store, agent.id, 'ok', nowIso)
        continue
      }
      setAgentHealth(services.store, agent.id, 'stalled', nowIso)
      if (!agent.leaderId) {
        // leader 自己卡住：没有上级 agent，状态通过 /api/agents 的 health 字段给界面标记。
        trace.write('agent.stalled', { agentId: agent.id, role: agent.role, minutes: Math.round((now - (last || now)) / 60_000) })
        continue
      }
      if (now - (lastNotified.get(agent.id) ?? 0) < cooldownMs) continue
      lastNotified.set(agent.id, now)
      const minutes = Math.round((now - last) / 60_000)
      try {
        services.inbox.push({
          agentId: agent.leaderId,
          kind: 'agent.stalled',
          priority: 6,
          payload: {
            title: `${agent.name} 可能卡住了`,
            text: `${agent.name}（${agent.role}）已经 ${minutes} 分钟没有活动记录，状态仍是 running。可以查看它的会话或让它汇报。`,
            agentId: agent.id,
            agentName: agent.name,
            minutes,
          },
        })
        trace.write('agent.stalled', { agentId: agent.id, leaderId: agent.leaderId, minutes })
      } catch {
        // 通知失败不影响主流程
      }
    }
  }

  const timer = setInterval(check, intervalMs)
  timer.unref?.()
  return () => clearInterval(timer)
}

export interface AgentHealth {
  state: 'ok' | 'stalled'
  since?: string
}

export function getAgentHealth(store: import('../platform/store.ts').Store, agentId: string): AgentHealth {
  const row = store.db.prepare('SELECT state, since FROM agent_health WHERE agent_id = ?').get(agentId) as
    | { state: string; since: string }
    | undefined
  if (!row) return { state: 'ok' }
  return { state: row.state === 'stalled' ? 'stalled' : 'ok', since: row.since }
}

function setAgentHealth(store: import('../platform/store.ts').Store, agentId: string, state: 'ok' | 'stalled', nowIso: string): void {
  if (state === 'ok') {
    store.db.prepare('DELETE FROM agent_health WHERE agent_id = ?').run(agentId)
    return
  }
  const existing = store.db.prepare('SELECT state, since FROM agent_health WHERE agent_id = ?').get(agentId) as
    | { state: string; since: string }
    | undefined
  const since = existing?.state === 'stalled' ? existing.since : nowIso
  store.db
    .prepare(
      `INSERT INTO agent_health (agent_id, state, since, updated_at) VALUES (?, ?, ?, ?)
       ON CONFLICT(agent_id) DO UPDATE SET state = excluded.state, since = excluded.since, updated_at = excluded.updated_at`,
    )
    .run(agentId, state, since, nowIso)
}
