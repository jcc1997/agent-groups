import http from 'node:http'
import type { Bus } from '../platform/bus.ts'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'
import type { Trace } from '../platform/trace.ts'
import { dispatchPending } from './dispatch.ts'
import { flushNotices } from './notices.ts'
import { onAcceptanceAccepted } from './workflows.ts'
import { ensureOffice, handleTool } from './tools.ts'
import { createNameGenerator } from '../platform/names.ts'
import { getAgentHealth } from './health.ts'
import { runCurator } from './curator/index.ts'
import { buildMemoryBrief, resolveProjectForLeader } from './curator/brief.ts'
import type { PlatformConfig } from '../platform/config.ts'

export interface ApiContext {
  bus: Bus
  services: Services
  manager: AgentManager
  trace: Trace
  config: PlatformConfig
}

function send(res: http.ServerResponse, status: number, body: unknown): void {
  res.writeHead(status, { 'content-type': 'application/json; charset=utf-8' })
  res.end(JSON.stringify(body))
}

function ok(res: http.ServerResponse, body: unknown = {}): void {
  send(res, 200, { ok: true, ...(body as object) })
}

function fail(res: http.ServerResponse, status: number, error: { code?: string; message: string; hint?: string; retryable?: boolean }): void {
  send(res, status, {
    ok: false,
    error: { code: error.code ?? 'ERROR', message: error.message, hint: error.hint, retryable: error.retryable ?? false },
  })
}

async function readJson(req: http.IncomingMessage): Promise<Record<string, unknown>> {
  let body = ''
  for await (const chunk of req) body += chunk.toString('utf8')
  if (!body) return {}
  try {
    return JSON.parse(body) as Record<string, unknown>
  } catch {
    throw new Error('BAD_JSON')
  }
}

/** 读 body 并写一条 http.body 轨迹（事件日志只追加，不改请求语义）。 */
async function readJsonLogged(req: http.IncomingMessage, ctx: ApiContext): Promise<Record<string, unknown>> {
  const body = await readJson(req)
  const path = new URL(req.url ?? '/', 'http://localhost').pathname
  ctx.trace.write('http.body', { method: req.method, path, body })
  return body
}

function asString(value: unknown, name: string): string {
  if (typeof value !== 'string' || !value.trim()) throw new Error(`BAD_ARG:${name}`)
  return value
}

function asOptionalString(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value : undefined
}

function asOptionalStringArray(value: unknown): string[] | undefined {
  if (!Array.isArray(value)) return undefined
  return value.filter((item): item is string => typeof item === 'string')
}

function notImplemented(res: http.ServerResponse, feature: string): void {
  send(res, 501, {
    ok: false,
    error: { code: 'NOT_IMPLEMENTED', message: `${feature} 还没实现`, hint: '按 docs/mvp.md 的里程碑推进', retryable: false },
  })
}

function moduleErrorStatus(code: string): number {
  if (code.includes('NOT_FOUND')) return 404
  if (code.includes('CLOSED') || code.includes('OWNED') || code.includes('CONFLICT')) return 409
  if (code === 'BAD_JSON') return 400
  if (code.startsWith('BAD_ARG')) return 400
  return 400
}

export async function handleApi(req: http.IncomingMessage, res: http.ServerResponse, ctx: ApiContext): Promise<boolean> {
  const url = new URL(req.url ?? '/', 'http://localhost')
  const path = url.pathname
  if (!path.startsWith('/api/')) return false

  try {
    if (path === '/api/health' && req.method === 'GET') {
      ok(res, { ts: new Date().toISOString() })
      return true
    }

    if (path === '/api/debug/event' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      ctx.bus.publish('event', { topic: body.topic ?? 'debug', data: body.data ?? null })
      ok(res)
      return true
    }

    if (path === '/api/projects' && req.method === 'GET') {
      ok(res, { projects: ctx.services.work.listProjects() })
      return true
    }

    if (path === '/api/projects' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const project = ctx.services.work.createProject({
        name: asString(body.name, 'name'),
        description: asOptionalString(body.description),
      })
      let repoPath: string | null = null
      let repoError: string | null = null
      try {
        const repo = await ctx.services.workspace.initRepo({ projectId: project.id, initialCommit: true })
        repoPath = repo.path
      } catch (error) {
        repoError = error instanceof Error ? error.message : String(error)
      }
      ctx.bus.publish('event', { topic: 'project.created', data: project })
      send(res, 201, { ok: true, project, repoPath, repoError })
      return true
    }

    if (path === '/api/requirements' && req.method === 'GET') {
      const projectId = asOptionalString(url.searchParams.get('projectId'))
      if (!projectId) return fail(res, 400, { code: 'BAD_ARG', message: 'projectId 必填' }), true
      ok(res, { requirements: ctx.services.work.listRequirements(projectId) })
      return true
    }

    if (path === '/api/requirements' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const requirement = ctx.services.work.createRequirement({
        projectId: asString(body.projectId, 'projectId'),
        ownerAgentId: asString(body.ownerAgentId, 'ownerAgentId'),
        title: asString(body.title, 'title'),
        description: asOptionalString(body.description),
        goal: asOptionalString(body.goal),
        acceptance: asOptionalString(body.acceptance),
        constraints: asOptionalString(body.constraints),
      })
      const office = ensureOffice(ctx.services, requirement)
      ctx.bus.publish('event', { topic: 'requirement.created', data: requirement })
      send(res, 201, { ok: true, requirement, officeRoomId: office.id })
      return true
    }

    const requirementGet = path.match(/^\/api\/requirements\/([^/]+)$/)
    if (requirementGet && req.method === 'GET') {
      ok(res, { requirement: ctx.services.work.getRequirement(requirementGet[1]!) })
      return true
    }

    const requirementTasks = path.match(/^\/api\/requirements\/([^/]+)\/tasks$/)
    if (requirementTasks && req.method === 'GET') {
      ok(res, { tasks: ctx.services.work.listTasks(requirementTasks[1]!) })
      return true
    }

    if (path === '/api/rooms' && req.method === 'GET') {
      ok(res, { rooms: ctx.services.rooms.listRooms() })
      return true
    }

    if (path === '/api/rooms' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const result = ctx.services.rooms.createRoom({
        kind: (body.kind as never) ?? 'direct',
        title: asString(body.title, 'title'),
        requirementId: asOptionalString(body.requirementId),
      })
      if (!result.ok) return fail(res, moduleErrorStatus(result.code), { code: result.code, message: result.message, hint: result.hint }), true
      ctx.bus.publish('event', { topic: 'room.created', data: result.room })
      send(res, 201, { ok: true, room: result.room })
      return true
    }

    const roomMembers = path.match(/^\/api\/rooms\/([^/]+)\/members$/)
    if (roomMembers && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const result = ctx.services.rooms.addMember(roomMembers[1]!, {
        role: (body.role as never) ?? 'leader',
        displayName: asString(body.displayName, 'displayName'),
        agentId: asOptionalString(body.agentId),
      })
      if (!result.ok) return fail(res, moduleErrorStatus(result.code), { code: result.code, message: result.message, hint: result.hint }), true
      ok(res, { member: result.member })
      return true
    }

    if (roomMembers && req.method === 'GET') {
      ok(res, { members: ctx.services.rooms.listMembers(roomMembers[1]!) })
      return true
    }

    const roomMessages = path.match(/^\/api\/rooms\/([^/]+)\/messages$/)
    if (roomMessages && req.method === 'GET') {
      const messages = ctx.services.rooms.getMessages({
        roomId: roomMessages[1]!,
        afterSeq: Number(url.searchParams.get('after') ?? 0),
        limit: Math.min(Number(url.searchParams.get('limit') ?? 50), 200),
      })
      ok(res, { messages })
      return true
    }

    if (roomMessages && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const roomId = roomMessages[1]!
      const authorId = asOptionalString(body.authorId) ?? findBossMember(ctx, roomId)
      if (!authorId) return fail(res, 400, { code: 'BAD_ARG', message: '房间里没有 boss 成员，无法以boss身份发言' }), true
      const result = ctx.services.rooms.say({
        roomId,
        authorId,
        text: asString(body.text, 'text'),
        mentions: asOptionalStringArray(body.mentions),
        reference: asOptionalString(body.reference),
        threadRootId: asOptionalString(body.threadRootId),
      })
      if (!result.ok) return fail(res, moduleErrorStatus(result.code), { code: result.code, message: result.message, hint: result.hint }), true
      ctx.services.delivery.notify(roomId, result.message)
      ctx.bus.publish('event', { topic: 'message', data: result.message })
      // boss在直聊发言，但 leader 正专注别的房间：通知它回直聊处理。
      const room = ctx.services.rooms.getRoom(roomId)
      const authorMember = ctx.services.rooms.getMember(result.message.authorId)
      if (room?.kind === 'direct' && authorMember?.role === 'boss') {
        for (const member of ctx.services.rooms.listMembers(roomId)) {
          if (!member.agentId) continue
          const current = ctx.services.delivery.current(member.agentId)
          if (current?.roomId === roomId) continue
          ctx.services.inbox.push({ agentId: member.agentId, kind: 'boss.message', priority: 10, payload: { roomId, messageId: result.message.id, text: result.message.text.slice(0, 200) } })
          const projectId = resolveProjectForLeader(ctx.services, member.agentId)
          const brief = projectId ? buildMemoryBrief(ctx.services, projectId, 1600) : ''
          const hint = `boss在直聊里发了新消息（${result.message.text.slice(0, 120)}）。请 room_enter ${roomId} 后 room_read 处理。${brief ? `\n\n${brief}` : ''}`
          void ctx.manager.deliver(member.agentId, hint, 'followup').catch(() => {})
        }
      }
      send(res, 201, { ok: true, message: result.message })
      return true
    }

    if (path === '/api/curator/run' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      try {
        const result = await runCurator(
          { services: ctx.services, config: ctx.config, trace: ctx.trace },
          {
            ...(asOptionalString(body.projectId) ? { projectId: asOptionalString(body.projectId)! } : {}),
            ...(asOptionalString(body.trigger) ? { trigger: asOptionalString(body.trigger)! } : {}),
            force: body.force === true,
            consolidate: body.consolidate === true,
          },
        )
        ok(res, { result })
      } catch (error) {
        fail(res, 400, { code: 'CURATOR_FAILED', message: error instanceof Error ? error.message : String(error), retryable: false })
      }
      return true
    }

    if (path === '/api/curator/jobs' && req.method === 'GET') {
      const url = new URL(req.url ?? '/', 'http://localhost')
      const projectId = url.searchParams.get('projectId')
      const jobs = projectId
        ? ctx.services.store.db.prepare('SELECT * FROM curator_jobs WHERE project_id = ? ORDER BY rowid DESC LIMIT 50').all(projectId)
        : ctx.services.store.db.prepare('SELECT * FROM curator_jobs ORDER BY rowid DESC LIMIT 50').all()
      ok(res, { jobs })
      return true
    }

    if (path === '/api/agents' && req.method === 'GET') {
      const agents = ctx.services.agent
        .listAgents(ctx.services.store)
        .map((agent) => ({ ...agent, health: getAgentHealth(ctx.services.store, agent.id) }))
      ok(res, { agents })
      return true
    }

    const agentLaunch = path.match(/^\/api\/agents\/([^/]+)\/launch$/)
    if (agentLaunch && req.method === 'POST') {
      const agentId = decodeURIComponent(agentLaunch[1]!)
      const agent = ctx.services.agent.getAgent(ctx.services.store, agentId)
      if (agent.status === 'running') {
        send(res, 200, { ok: true, launch: null, alreadyRunning: true })
        return true
      }
      const worktrees = await ctx.services.workspace.listWorktrees({ agentId })
      const worktree = worktrees.find((item) => item.exists)
      const result = await ctx.manager.launch(agentId, { cwd: worktree?.path })
      send(res, 200, { ok: true, launch: { sessionId: result.sessionId, cwd: worktree?.path ?? null } })
      return true
    }

    if (path === '/api/agents' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const providedName = asOptionalString(body.name)
      const name = providedName ?? createNameGenerator(() => ctx.services.agent.listAgents(ctx.services.store).map((item) => item.name)).next()
      const role = body.role === 'niuma' ? 'niuma' : 'leader'
      const agent = await ctx.manager.spawn({ name, role, leaderId: asOptionalString(body.leaderId) })
      let roomId: string | undefined
      if (role === 'leader') {
        const created = ctx.services.rooms.createRoom({ kind: 'direct', title: `boss ↔ ${name}` })
        if (created.ok) {
          roomId = created.room.id
          ctx.services.rooms.addMember(roomId, { role: 'boss', displayName: 'boss' })
          const leaderMember = ctx.services.rooms.addMember(roomId, { role: 'leader', displayName: name, agentId: agent.id })
          if (leaderMember.ok) ctx.services.delivery.subscribe({ agentId: agent.id, memberId: leaderMember.member.id, roomId })
        }
      }
      ctx.bus.publish('event', { topic: 'agent.created', data: agent })
      send(res, 201, { ok: true, agent, roomId })
      return true
    }

    if (path === '/api/debug/tool' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const agentId = asString(body.agentId, 'agentId')
      const tool = asString(body.tool, 'tool')
      const args = (body.args ?? {}) as Record<string, unknown>
      const outcome = await handleTool(ctx.services, ctx.manager, ctx.bus, agentId, tool, args)
      send(res, outcome.ok ? 200 : 400, outcome)
      return true
    }

    if (path === '/api/debug/deliver' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const agentId = asString(body.agentId, 'agentId')
      const text = asString(body.text, 'text')
      const mode = body.mode === 'steer' ? 'steer' : 'followup'
      const result = await ctx.manager.deliver(agentId, text, mode)
      ok(res, { result })
      return true
    }

    if (path === '/api/debug/fake-host' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      ctx.manager.attachFakeHost(asString(body.agentId, 'agentId'))
      ok(res)
      return true
    }

    if (path === '/api/debug/frames' && req.method === 'GET') {
      const agentId = asString(url.searchParams.get('agentId'), 'agentId')
      ok(res, { frames: ctx.manager.fakeFrames(agentId) })
      return true
    }

    if (path === '/api/debug/subscription' && req.method === 'GET') {
      const agentId = asString(url.searchParams.get('agentId'), 'agentId')
      ok(res, { subscription: ctx.services.delivery.current(agentId) })
      return true
    }

    if (path === '/api/debug/notice' && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const notice = ctx.services.inbox.push({
        agentId: asString(body.agentId, 'agentId'),
        kind: asString(body.kind, 'kind'),
        payload: body.payload ?? {},
        priority: typeof body.priority === 'number' ? body.priority : 0,
      })
      ok(res, { notice })
      return true
    }

    if (path === '/api/debug/tick' && req.method === 'POST') {
      const delivered = await dispatchPending(ctx.services, ctx.manager, ctx.bus)
      const flushed: string[] = []
      for (const item of ctx.services.agent.listAgents(ctx.services.store)) {
        if (await flushNotices(ctx.services, ctx.manager, item.id)) flushed.push(item.id)
      }
      ok(res, { delivered, flushedNotices: flushed })
      return true
    }

    if (path === '/api/notices' && req.method === 'GET') {
      ok(res, { notices: ctx.services.inbox.list() })
      return true
    }

    if (path === '/api/todos' && req.method === 'GET') {
      const status = url.searchParams.get('status')
      const todos = ctx.services.todos.list(status === 'pending' || status === 'done' ? { status } : {}).map((todo) => ({
        ...todo,
        context: (() => {
          try {
            return JSON.parse(todo.context ?? '{}')
          } catch {
            return {}
          }
        })(),
        leaderName: ctx.services.agent.findAgent(ctx.services.store, todo.leaderId)?.name ?? todo.leaderId,
      }))
      ok(res, { todos })
      return true
    }

    const meetingGet = path.match(/^\/api\/meetings\/([^/]+)$/)
    if (meetingGet && req.method === 'GET') {
      ok(res, { meeting: ctx.services.todos.getMeeting(meetingGet[1]!) })
      return true
    }

    const meetingClose = path.match(/^\/api\/meetings\/([^/]+)\/close$/)
    if (meetingClose && req.method === 'POST') {
      const result = ctx.services.todos.closeMeeting(meetingClose[1]!)
      ctx.bus.publish('event', { topic: 'meeting.closed', data: result.meeting })
      ok(res, result)
      return true
    }

    const acceptanceGet = path.match(/^\/api\/acceptances\/([^/]+)$/)
    if (acceptanceGet && req.method === 'GET') {
      ok(res, { acceptance: ctx.services.todos.getAcceptance(acceptanceGet[1]!) })
      return true
    }

    const acceptanceDecide = path.match(/^\/api\/acceptances\/([^/]+)\/decide$/)
    if (acceptanceDecide && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const decision = body.decision === 'accepted' ? 'accepted' : body.decision === 'rejected' ? 'rejected' : null
      if (!decision) return fail(res, 400, { code: 'BAD_ARG', message: 'decision 必须是 accepted 或 rejected' }), true
      const reason = asOptionalString(body.reason)
      const feedbackText = decision === 'accepted' ? '验收通过。' : `打回：${reason ?? '请按验收标准修改后重新提交。'}`

      // 先送反馈：房间还开着时发消息；发不出去就直接投递给 leader。
      const acceptanceBefore = ctx.services.todos.getAcceptance(acceptanceDecide[1]!)
      let feedbackSent = false
      if (acceptanceBefore?.roomId) {
        const room = ctx.services.rooms.getRoom(acceptanceBefore.roomId)
        const bossMember = room ? ctx.services.rooms.listMembers(room.id).find((m) => m.role === 'boss') : undefined
        if (room?.status === 'open' && bossMember) {
          const said = ctx.services.rooms.say({ roomId: room.id, authorId: bossMember.id, text: feedbackText })
          if (said.ok) {
            // 只记房间消息（给界面/记录）；通知走下面的直接投递，避免窗口内房间已关闭导致丢失。
            ctx.bus.publish('event', { topic: 'message', data: said.message })
            feedbackSent = true
          }
        }
      }
      if (acceptanceBefore) {
        // 验收期间 leader 被钉在验收房间；决定时房间马上关闭，所以结论一律直接投递一次。
        try {
          await ctx.manager.deliver(acceptanceBefore.leaderId, feedbackText, 'followup')
          feedbackSent = true
        } catch {
          // leader 离线时靠 inbox 留痕
        }
        ctx.services.inbox.push({
          agentId: acceptanceBefore.leaderId,
          kind: 'acceptance.feedback',
          priority: 9,
          payload: { acceptanceId: acceptanceBefore.id, decision, reason: reason ?? null },
        })
      }

      // 验收结束：只有 boss 能解除对话流锁（这里由裁决接口代表 boss 调用）。
      if (acceptanceBefore) {
        try {
          const unlocked = ctx.services.delivery.unlock({ agentId: acceptanceBefore.leaderId, actor: 'boss' })
          if (unlocked.unlocked) ctx.trace.write('delivery.unlock', { agentId: acceptanceBefore.leaderId, roomId: acceptanceBefore.roomId, actor: 'boss' })
        } catch {
          // 没锁（旧数据/已解）不阻塞裁决
        }
      }
      const result = ctx.services.todos.decideAcceptance(acceptanceDecide[1]!, decision)
      // 验收结束，解除「必须留在验收房间」的约束：切回进入验收前的房间。
      const subscription = ctx.services.delivery.current(acceptanceBefore?.leaderId ?? '')
      if (acceptanceBefore?.roomId && subscription?.roomId === acceptanceBefore.roomId) {
        const left = ctx.services.delivery.leave(acceptanceBefore.leaderId)
        if (left.subscription) {
          void ctx.manager.deliver(acceptanceBefore.leaderId, '验收已结束，已切回原房间；先 room_read 追平再继续。', 'followup').catch(() => {})
        }
      }
      let workflow: { requirementClosed: boolean; stoppedAgents: string[]; kbWritten: boolean } | null = null
      if (decision === 'accepted') workflow = await onAcceptanceAccepted(ctx.services, ctx.manager, result.acceptance)
      // 验收/关闭后让 curator 整理一次 boss memory 与 profile（异步，不阻塞裁决）。
      try {
        const requirement = ctx.services.work.getRequirement(result.acceptance.requirementId)
        const trigger = workflow?.requirementClosed ? 'requirement-close' : `acceptance:${decision}`
        void runCurator(
          { services: ctx.services, config: ctx.config, trace: ctx.trace },
          { projectId: requirement.projectId, trigger, force: true },
        ).catch((error) => ctx.trace.write('curator.trigger_error', { trigger, error: String(error) }))
      } catch {
        // 需求不存在时跳过
      }
      ctx.bus.publish('event', { topic: 'acceptance.decided', data: { acceptance: result.acceptance, workflow, feedbackSent } })
      ok(res, { ...result, workflow, feedbackSent })
      return true
    }

    const approvalDecide = path.match(/^\/api\/approvals\/([^/]+)\/decide$/)
    if (approvalDecide && req.method === 'POST') {
      const body = await readJsonLogged(req, ctx)
      const decision = body.decision === 'approved' ? 'approved' : body.decision === 'rejected' ? 'rejected' : null
      if (!decision) return fail(res, 400, { code: 'BAD_ARG', message: 'decision 必须是 approved 或 rejected' }), true
      const result = ctx.services.todos.decideApproval(approvalDecide[1]!, decision)
      ok(res, result)
      return true
    }

    const requirementAcceptances = path.match(/^\/api\/requirements\/([^/]+)\/acceptances$/)
    if (requirementAcceptances && req.method === 'GET') {
      ok(res, { acceptances: ctx.services.todos.listAcceptances({ requirementId: requirementAcceptances[1]! }) })
      return true
    }

    notImplemented(res, `${req.method} ${path}`)
    return true
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    if (message === 'BAD_JSON') return fail(res, 400, { code: 'BAD_JSON', message: '请求体不是合法 JSON' }), true
    if (message.startsWith('BAD_ARG:')) return fail(res, 400, { code: 'BAD_ARG', message: `${message.slice(8)} 必填` }), true
    const payload = (error as { toPayload?: () => { error: { code: string; message: string; hint?: string; retryable: boolean } } }).toPayload?.()
    if (payload) return fail(res, moduleErrorStatus(payload.error.code), payload.error), true
    const code = (error as { code?: string }).code
    const hint = (error as { hint?: string }).hint
    const retryable = (error as { retryable?: boolean }).retryable
    if (typeof code === 'string') return fail(res, moduleErrorStatus(code), { code, message, hint, retryable }), true
    console.error('[hub] api error', error)
    return fail(res, 500, { code: 'INTERNAL', message: '服务内部错误' }), true
  }
}

function findBossMember(ctx: ApiContext, roomId: string): string | undefined {
  return ctx.services.rooms.listMembers(roomId).find((member) => member.role === 'boss')?.id
}
