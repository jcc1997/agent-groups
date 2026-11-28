import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import type { Frame } from '../platform/runtime-client.ts'
import type { PlatformConfig } from '../platform/config.ts'
import type { Agent, AgentRole } from '../platform/contracts.ts'
import { launchAgent, type LaunchResult } from '../driver/launch.ts'
import type { Bus } from '../platform/bus.ts'
import type { Services } from './services.ts'
import type { Trace } from '../platform/trace.ts'
import { handleTool } from './tools.ts'

type Reply = (frame: Frame) => void

interface PendingRequest {
  resolve: (frame: Frame) => void
  reject: (error: Error) => void
  timer: NodeJS.Timeout
}

export class AgentManager {
  private replies = new Map<string, Reply>()
  private launches = new Map<string, LaunchResult>()
  /** 最近一次收到 agent 帧的时间；健康检查用。 */
  private lastFrameAt = new Map<string, number>()
  private pending = new Map<string, PendingRequest>()
  private fakeHosts = new Map<string, Frame[]>()
  private readonly services: Services
  private readonly config: PlatformConfig
  private readonly bus: Bus
  private readonly trace: Trace

  constructor(services: Services, config: PlatformConfig, bus: Bus, trace: Trace) {
    this.services = services
    this.config = config
    this.bus = bus
    this.trace = trace
  }

  // ---- hub socket 帧处理 ---------------------------------------------------

  handleFrame(frame: Frame, reply: Reply): void {
    const activityAgentId = String((frame as { agentId?: unknown }).agentId ?? '')
    if (activityAgentId) this.lastFrameAt.set(activityAgentId, Date.now())
    this.trace.write('frame.in', frame as unknown as Record<string, unknown>)
    const tracedReply: Reply = (out) => {
      this.trace.write('frame.out', out as unknown as Record<string, unknown>)
      reply(out)
    }
    switch (frame.type) {
      case 'hello':
        this.onHello(frame, tracedReply)
        return
      case 'ready':
        this.onReady(frame, tracedReply)
        return
      case 'deliver_result':
        this.settle(frame)
        return
      case 'tool_result':
        this.settle(frame)
        return
      case 'tool_call':
        void this.onToolCall(frame, tracedReply)
        return
      case 'event':
        this.onEvent(frame)
        return
      default:
        tracedReply({ type: 'hello_result', ok: false, error: { code: 'UNKNOWN_FRAME', message: `未知帧：${String(frame.type)}` } })
    }
  }

  private onHello(frame: Frame, reply: Reply): void {
    const agentId = String(frame.agentId ?? '')
    const token = String(frame.token ?? '')
    const agent = agentId ? this.services.agent.findAgent(this.services.store, agentId) : undefined
    const expected = agent ? (this.services.agent.getAgentConfig(this.services.store, agentId).hubToken as string | undefined) : undefined
    if (!agent || !expected || token !== expected) {
      reply({ type: 'hello_result', ok: false, error: { code: 'UNAUTHORIZED', message: 'agent 或 token 不匹配' } })
      return
    }
    this.replies.set(agentId, reply)
    reply({ type: 'hello_result', ok: true })
    this.services.store.db
      .prepare("INSERT INTO audits(actor_id, action, detail, ts) VALUES(?,?,?,?)")
      .run(agentId, 'agent.hello', JSON.stringify({ pid: frame.pid ?? null }), new Date().toISOString())
  }

  private onReady(frame: Frame, reply: Reply): void {
    const agentId = String(frame.agentId ?? '')
    const sessionId = typeof frame.sessionId === 'string' ? frame.sessionId : undefined
    if (!agentId) {
      reply({ type: 'ready_result', ok: false, error: { code: 'BAD_AGENT', message: 'ready 缺少 agentId' } })
      return
    }
    this.trace.write('agent.ready', { agentId, sessionId, resumed: frame.resumed ?? false })
    if (sessionId) this.services.agent.setAgentSession(this.services.store, agentId, sessionId)
    try {
      this.services.agent.setAgentStatus(this.services.store, agentId, 'idle')
    } catch {
      // 状态可能已是 idle（重连），忽略
    }
    reply({ type: 'ready_result', ok: true })
    this.services.store.db
      .prepare("INSERT INTO audits(actor_id, action, detail, ts) VALUES(?,?,?,?)")
      .run(agentId, 'agent.ready', JSON.stringify({ sessionId, resumed: frame.resumed ?? false }), new Date().toISOString())
  }

  private onEvent(frame: Frame): void {
    const agentId = String(frame.agentId ?? '')
    if (!agentId) return
    if (frame.event === 'status' && typeof frame.status === 'string') {
      const status = frame.status === 'running' ? 'running' : frame.status === 'error' ? 'error' : frame.status === 'idle' ? 'idle' : undefined
      if (status) {
        this.trace.write('agent.status', { agentId, status })
        try {
          this.services.agent.setAgentStatus(this.services.store, agentId, status)
        } catch {
          // 非法状态迁移忽略
        }
      }
    }
    this.bus.publish('event', { topic: 'agent.event', agentId, event: frame.event, data: frame })
  }

  private async onToolCall(frame: Frame, reply: Reply): Promise<void> {
    const requestId = frame.requestId
    const agentId = String(frame.agentId ?? '')
    const tool = String(frame.tool ?? '')
    const args = (frame.args ?? {}) as Record<string, unknown>
    const startedAt = Date.now()
    this.trace.write('tool.call', { agentId, tool, args, requestId })
    try {
      const outcome = await handleTool(this.services, this, this.bus, agentId, tool, args)
      this.trace.write('tool.result', {
        agentId,
        tool,
        requestId,
        ok: outcome.ok,
        durationMs: Date.now() - startedAt,
        ...(outcome.ok ? { result: outcome.result } : { error: outcome.error }),
      })
      if (outcome.ok) {
        reply({ type: 'tool_result', requestId, agentId, ok: true, result: outcome.result })
      } else {
        reply({ type: 'tool_result', requestId, agentId, ok: false, error: outcome.error })
      }
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error)
      reply({ type: 'tool_result', requestId, agentId, ok: false, error: { code: 'TOOL_FAILED', message, retryable: false } })
    }
  }

  private settle(frame: Frame): void {
    const requestId = typeof frame.requestId === 'string' ? frame.requestId : ''
    const pending = this.pending.get(requestId)
    if (!pending) return
    this.pending.delete(requestId)
    clearTimeout(pending.timer)
    pending.resolve(frame)
  }

  // ---- 生命周期 -------------------------------------------------------------

  createRecord(input: { name: string; role: AgentRole; leaderId?: string }): Agent {
    const agent = this.services.agent.createAgent(this.services.store, {
      name: input.name,
      role: input.role,
      leaderId: input.leaderId,
    }, { home: this.config.home })
    const token = crypto.randomBytes(24).toString('hex')
    this.services.agent.updateAgentConfig(this.services.store, agent.id, { hubToken: token })
    this.installSkills(agent)
    return this.services.agent.getAgent(this.services.store, agent.id)
  }

  async spawn(input: { name: string; role: AgentRole; leaderId?: string }): Promise<Agent> {
    const agent = this.createRecord(input)
    // 测试与前端联调可用 AG_NO_SPAWN=1 跳过真实 DSH 拉起，只建记录。
    if (process.env.AG_NO_SPAWN !== '1') {
      await this.launch(agent.id)
    } else {
      this.services.agent.setAgentStatus(this.services.store, agent.id, 'idle')
    }
    return this.services.agent.getAgent(this.services.store, agent.id)
  }

  async launch(agentId: string, options: { cwd?: string } = {}): Promise<LaunchResult> {
    const agent = this.services.agent.getAgent(this.services.store, agentId)
    const config = this.services.agent.getAgentConfig(this.services.store, agentId)
    const token = typeof config.hubToken === 'string' ? config.hubToken : ''
    if (!token) throw new Error('agent 缺少 hubToken，重建 agent 或重新配置')
    this.services.agent.setAgentStatus(this.services.store, agentId, 'starting')
    const modelRoute = this.config.model.trim()
    const slash = modelRoute.indexOf('/')
    const provider = slash > 0 ? modelRoute.slice(0, slash) : undefined
    const model = slash > 0 ? modelRoute.slice(slash + 1) : undefined
    const env = { ...process.env }
    const apiKey = this.readCredential(this.config.apiKeyEnvName)
    if (apiKey) env[this.config.apiKeyEnvName] = apiKey
    const result = await launchAgent({
      agent: { id: agent.id, name: agent.name, role: agent.role, agentDir: agent.agentDir },
      hubSocket: this.config.socketPath,
      token,
      sessionId: agent.sessionId,
      cwd: options.cwd ?? agent.agentDir,
      credentialsFile: this.config.credentialsFile,
      dshBin: this.config.dshBin,
      provider,
      model,
      permissionMode: this.config.permissionMode || undefined,
      profilePatch: this.config.profilePatch || undefined,
      env,
    })
    this.launches.set(agentId, result)
    this.services.agent.setAgentSession(this.services.store, agentId, result.sessionId)
    return result
  }

  async stop(agentId: string): Promise<void> {
    const launch = this.launches.get(agentId)
    if (launch) {
      await launch.stop()
      this.launches.delete(agentId)
    }
    this.replies.delete(agentId)
    try {
      this.services.agent.setAgentStatus(this.services.store, agentId, 'offline')
    } catch {
      // 已离线
    }
  }

  /** 平台 skill 投放到 <agentDir>/.agents/skills/（DSH 的 project-agents 技能目录）；niuma 暂时不投。 */
  private installSkills(agent: Agent): void {
    const names = agent.role === 'leader'
      ? ['platform-model', 'boss-alignment', 'team-delivery', 'git-workflow', 'requirement-design', 'team-roles', 'review-practice']
      : ['platform-model', 'task-execution', 'git-workflow', 'requirement-design', 'team-roles', 'review-practice']
    for (const name of names) {
      const source = path.join(this.config.skillsDir, name)
      if (!fs.existsSync(source)) continue
      fs.cpSync(source, path.join(agent.agentDir, '.agents', 'skills', name), { recursive: true })
    }
  }

  private readCredential(name: string): string {
    if (!name || !this.config.credentialsFile) return ''
    try {
      const text = fs.readFileSync(this.config.credentialsFile, 'utf8')
      const match = text.match(new RegExp(`^\\s*${name}:\\s*(\\S+)\\s*$`, 'm'))
      return match ? match[1]! : ''
    } catch {
      return ''
    }
  }

  /** 给工具层补写一条语义轨迹（锁/解锁等）。 */
  traceEvent(kind: string, data: Record<string, unknown>): void {
    this.trace.write(kind, data)
  }

  /** 最近一次收到 agent 帧的时间（毫秒）；没有记录返回 0。 */
  lastActivityAt(agentId: string): number {
    return this.lastFrameAt.get(agentId) ?? 0
  }

  hasConnection(agentId: string): boolean {
    return this.replies.has(agentId)
  }

  /** 测试用：登记一个假 Host，捕获投递帧并自动回 deliver_result。 */
  attachFakeHost(agentId: string): void {
    const frames: Frame[] = []
    this.fakeHosts.set(agentId, frames)
    this.replies.set(agentId, (frame) => {
      frames.push(frame)
      if (frame.type === 'deliver' && typeof frame.requestId === 'string') {
        setTimeout(() => {
          this.settle({ type: 'deliver_result', requestId: frame.requestId, ok: true, applied: 'followup' })
        }, 0)
      }
    })
  }

  fakeFrames(agentId: string): Frame[] {
    return this.fakeHosts.get(agentId) ?? []
  }

  async deliver(
    agentId: string,
    text: string,
    mode: 'steer' | 'followup',
    timeoutMs = 30000,
    meta: { deliveryId?: string; roomId?: string; messageIds?: string[]; batchSize?: number } = {},
  ): Promise<{ applied?: string }> {
    const reply = this.replies.get(agentId)
    if (!reply) throw new Error(`AGENT_OFFLINE: ${agentId}`)
    const agent = this.services.agent.getAgent(this.services.store, agentId)
    const effectiveMode: 'steer' | 'followup' = agent.status === 'running' ? 'steer' : mode
    const requestId = crypto.randomUUID()
    const inputId = crypto.randomUUID()
    this.trace.write('agent.deliver', { agentId, mode: effectiveMode, text, requestId, inputId, ...meta })
    const result = await new Promise<Frame>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(requestId)
        reject(new Error('DELIVER_TIMEOUT'))
      }, timeoutMs)
      this.pending.set(requestId, { resolve, reject, timer })
      reply({ type: 'deliver', requestId, inputId, text, mode: effectiveMode })
    })
    this.trace.write('agent.deliver_result', {
      agentId,
      requestId,
      inputId,
      ok: result.ok !== false,
      ...(typeof result.applied === 'string' ? { applied: result.applied } : {}),
      ...(result.ok === false ? { error: result.error as Record<string, unknown> } : {}),
      ...meta,
    })
    if (result.ok === false) throw new Error((result.error as { message?: string } | undefined)?.message ?? 'DELIVER_FAILED')
    return { applied: typeof result.applied === 'string' ? result.applied : undefined }
  }
}
