import type { Message, Requirement, Room } from '../platform/contracts.ts'
import type { Bus } from '../platform/bus.ts'
import type { AgentManager } from './agent-manager.ts'
import type { Services } from './services.ts'
import { flushNotices } from './notices.ts'
import * as bossMemoryModule from '../modules/boss-memory/index.ts'
import { createNameGenerator } from '../platform/names.ts'
import { buildMemoryBrief } from './curator/brief.ts'

export interface ToolError {
  code: string
  message: string
  hint?: string
  retryable: boolean
}

export type ToolOutcome = { ok: true; result: unknown } | { ok: false; error: ToolError }

function fail(code: string, message: string, hint?: string, retryable = false): ToolOutcome {
  return { ok: false, error: { code, message, hint, retryable } }
}

function asString(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function asNumber(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

async function attempt(fn: () => Promise<unknown> | unknown): Promise<ToolOutcome> {
  try {
    return { ok: true, result: await fn() }
  } catch (error) {
    const shaped = error as { code?: string; message?: string; hint?: string; retryable?: boolean }
    return fail(shaped.code ?? 'TOOL_FAILED', shaped.message ?? String(error), shaped.hint, shaped.retryable ?? false)
  }
}

function requireLeader(agent: { role: string }): ToolOutcome | null {
  return agent.role === 'leader' ? null : fail('FORBIDDEN', '只有 leader 能调用这个工具')
}

/** 找到 agent 在某个房间里的成员记录。 */
function memberInRoom(services: Services, roomId: string, agentId: string) {
  return services.rooms.listMembers(roomId).find((member) => member.agentId === agentId)
}

/** 找出 agent 当前所在的房间（M2 只支持一个）。 */
function roomsOfAgent(services: Services, agentId: string): Room[] {
  const result: Room[] = []
  for (const room of services.rooms.listRooms()) {
    if (services.rooms.listMembers(room.id).some((member) => member.agentId === agentId)) result.push(room)
  }
  return result
}

/** 确保需求的办公室（work 房间）存在，leader 已入座。 */
export function ensureOffice(services: Services, requirement: Requirement): Room {
  const existing = services.rooms.listRooms({ kind: 'work' }).find((room) => room.requirementId === requirement.id)
  if (existing) return existing
  const created = services.rooms.createRoom({ kind: 'work', title: requirement.title, requirementId: requirement.id })
  if (!created.ok) throw new Error(`创建办公室失败：${created.message}`)
  const leader = services.agent.getAgent(services.store, requirement.ownerAgentId)
  services.rooms.addMember(created.room.id, { role: 'leader', displayName: leader.name, agentId: leader.id })
  return created.room
}

/** 服务 agent：把项目最近的决策放到需求/任务读取结果里，不用额外调用。 */
function relatedKnowledge(services: Services, projectId: string): { decisions: Array<{ title: string; summary: string; path: string }> } {
  try {
    const entries = services.knowledge.kbIndex(projectId)
    const decisions = entries
      .filter((entry) => entry.type === 'memory' && entry.kind === 'decision')
      .slice(0, 5)
      .map((entry) => ({ title: entry.title, summary: entry.summary, path: entry.path }))
    return { decisions }
  } catch {
    return { decisions: [] }
  }
}

/** 解析 boss memory 的项目：显式 projectId → leader 当前负责的项目 → 只有一个项目时兜底。 */
function resolveBossProject(services: Services, agentId: string, explicit?: string): string | null {
  if (explicit) {
    const exists = services.work.listProjects().some((project) => project.id === explicit)
    return exists ? explicit : null
  }
  for (const project of services.work.listProjects()) {
    const requirements = services.work.listRequirements(project.id)
    if (requirements.some((requirement) => requirement.ownerAgentId === agentId && requirement.status === 'open')) return project.id
  }
  const projects = services.work.listProjects()
  return projects.length === 1 ? projects[0]!.id : null
}

/** leader 是否有「已提交、待boss裁决」的验收；有则返回它。 */
export function pendingAcceptanceFor(services: Services, agentId: string) {
  const todo = services.todos.list({ leaderId: agentId, kind: 'acceptance', status: 'pending' })[0]
  if (!todo?.refId) return null
  const acceptance = services.todos.getAcceptance(todo.refId)
  return acceptance && acceptance.status === 'submitted' ? acceptance : null
}

/** 对话流锁：delivery 模块负责状态与权限，这里只做拒绝提示。 */
function conversationLockAllow(services: Services, agentId: string, roomId: string): ToolOutcome | null {
  const lock = services.delivery.lockState(agentId)
  if (!lock || lock.roomId === roomId) return null
  return fail(
    'LOCKED',
    `对话流已锁定：只能在房间 ${lock.roomId} 内活动`,
    `原因：${lock.reason}；只有boss在验收卡片上裁决后才能解除`,
    false,
  )
}

/** 确保 agent 在房间里有成员记录，没有就补一个。 */
function ensureMember(services: Services, roomId: string, agentId: string): { ok: true; memberId: string } | { ok: false } {
  const member = memberInRoom(services, roomId, agentId)
  if (member) return { ok: true, memberId: member.id }
  const agent = services.agent.findAgent(services.store, agentId)
  if (!agent) return { ok: false }
  const role = agent.role === 'leader' ? 'leader' : 'niuma'
  const added = services.rooms.addMember(roomId, { role, displayName: agent.name, agentId })
  if (!added.ok) return { ok: false }
  return { ok: true, memberId: added.member.id }
}

async function say(services: Services, manager: AgentManager, bus: Bus, agentId: string, roomId: string, text: string, mentions?: string[], threadRootId?: string): Promise<ToolOutcome> {
  const lock = conversationLockAllow(services, agentId, roomId)
  if (lock) return lock
  let memberId = memberInRoom(services, roomId, agentId)?.id
  if (!memberId) {
    const added = ensureMember(services, roomId, agentId)
    if (!added.ok) return fail('NOT_MEMBER', '你不在这个房间', '先调用 room_enter')
    memberId = added.memberId
  }
  if (threadRootId) {
    // 线程内发言只要求该线程追平；线程还没创建时（第一次 thread_say 建线程）不拦。
    const thread = services.rooms.getThreadByRoot(threadRootId)
    if (thread) {
      const gate = services.rooms.checkGate({ roomId, memberId, threadId: thread.id })
      if (!gate.ok) {
        return fail('GATE_NOT_CAUGHT_UP', '线程还有未读消息，先读线程再发言', gate.hint ?? '先 room_read 读该线程', true)
      }
    }
  } else {
    const gate = services.rooms.checkGate({ roomId, memberId })
    if (!gate.ok) {
      return fail('GATE_NOT_CAUGHT_UP', '还有未读消息，先读房间再发言', gate.hint ?? '先调用 room_read 追平', true)
    }
  }
  const result = services.rooms.say({ roomId, authorId: memberId, text, mentions, threadRootId })
  if (!result.ok) return fail(result.code, result.message, result.hint)
  services.delivery.notify(roomId, result.message)
  const { dispatchPending } = await import('./dispatch.ts')
  void dispatchPending(services, manager, bus)
  return { ok: true, result: { ok: true, messageId: result.message.id, seq: result.message.seq } }
}

export async function handleTool(
  services: Services,
  manager: AgentManager,
  bus: Bus,
  agentId: string,
  tool: string,
  args: Record<string, unknown>,
): Promise<ToolOutcome> {
  const agent = services.agent.findAgent(services.store, agentId)
  if (!agent) return fail('UNKNOWN_AGENT', '平台不认识这个 agent')

  switch (tool) {
    case 'echo':
      return { ok: true, result: { ok: true, echo: args } }

    case 'whoami': {
      const rooms = roomsOfAgent(services, agentId).map((room) => ({ id: room.id, kind: room.kind, title: room.title }))
      const pendingNotices = services.inbox.list({ agentId, status: 'pending', limit: 5 })
      return {
        ok: true,
        result: {
          ok: true,
          agentId: agent.id,
          name: agent.name,
          role: agent.role,
          leaderId: agent.leaderId ?? null,
          rooms,
          notices: { pendingCount: pendingNotices.length, latest: pendingNotices.slice(0, 3) },
        },
      }
    }

    case 'room_say': {
      const roomId = asString(args.roomId)
      const text = asString(args.text)
      if (!roomId || !text) return fail('BAD_ARG', 'roomId 与 text 必填')
      return say(services, manager, bus, agentId, roomId, text, Array.isArray(args.mentions) ? (args.mentions as string[]) : undefined)
    }

    case 'thread_say': {
      const rootMessageId = asString(args.rootMessageId)
      const text = asString(args.text)
      if (!rootMessageId || !text) return fail('BAD_ARG', 'rootMessageId 与 text 必填')
      const root = services.rooms.getMessage(rootMessageId)
      if (!root) return fail('UNKNOWN_MESSAGE', '根消息不存在')
      return say(services, manager, bus, agentId, root.roomId, text, Array.isArray(args.mentions) ? (args.mentions as string[]) : undefined, rootMessageId)
    }

    case 'room_read': {
      const roomId = asString(args.roomId)
      if (!roomId) return fail('BAD_ARG', 'roomId 必填')
      let memberId = memberInRoom(services, roomId, agentId)?.id
      if (!memberId) {
        const added = ensureMember(services, roomId, agentId)
        if (!added.ok) return fail('NOT_MEMBER', '你不在这个房间', '先调用 room_enter')
        memberId = added.memberId
      }
      const limit = Math.min(Math.max(asNumber(args.limit, 10), 1), 10)
      const threadRootId = asString(args.threadRootId)
      const read = services.rooms.read({
        roomId,
        memberId,
        afterSeq: asNumber(args.afterSeq, 0),
        limit,
        ...(threadRootId ? { rootMessageId: threadRootId } : {}),
      })
      if (!read.ok) return fail(read.code, read.message, read.hint)
      if (read.scope === 'thread' && read.threadId) {
        services.rooms.setCursor(`thread:${read.threadId}`, memberId, read.nextAfterSeq)
        return { ok: true, result: { ...read } }
      }
      services.rooms.setCursor(`room:${roomId}`, memberId, read.nextAfterSeq)
      const subscription = services.delivery.current(agentId)
      if (subscription && subscription.roomId === roomId) {
        const latest = services.rooms.latestSeq(`room:${roomId}`)
        if (services.rooms.getCursor(`room:${roomId}`, memberId) >= latest) services.delivery.markCaughtUp(agentId)
      }
      return { ok: true, result: { ...read } }
    }

    case 'room_enter': {
      const roomId = asString(args.roomId)
      const room = services.rooms.getRoom(roomId)
      if (!room) return fail('UNKNOWN_ROOM', '房间不存在')
      const lock = conversationLockAllow(services, agentId, roomId)
      if (lock) return lock
      const member = ensureMember(services, roomId, agentId)
      if (!member.ok) return fail('NOT_MEMBER', '无法加入这个房间')
      const subscription = services.delivery.subscribe({ agentId, memberId: member.memberId, roomId })
      services.delivery.discardStale(agentId)
      void flushNotices(services, manager, agentId)
      return { ok: true, result: { ok: true, room, subscription } }
    }

    case 'requirement_read': {
      const id = asString(args.id)
      if (id) {
        const requirement = services.work.getRequirement(id)
        ensureOffice(services, requirement)
        return {
          ok: true,
          result: {
            ok: true,
            requirement,
            tasks: services.work.listTasks(id),
            knowledge: relatedKnowledge(services, requirement.projectId),
            memoryBrief: buildMemoryBrief(services, requirement.projectId),
          },
        }
      }
      return fail('BAD_ARG', 'id 必填', 'M2 暂不支持按负责人列出全部需求；请传需求 id')
    }

    case 'requirement_create': {
      let projectId = asString(args.projectId)
      if (!projectId) {
        const projects = services.work.listProjects()
        if (projects.length === 0) return fail('NO_PROJECT', '还没有项目', '先让boss创建项目')
        projectId = projects[0]!.id
      }
      const requirement = services.work.createRequirement({
        projectId,
        ownerAgentId: agentId,
        title: asString(args.title),
        description: asString(args.description) || undefined,
        goal: asString(args.goal) || undefined,
        acceptance: asString(args.acceptance) || undefined,
        constraints: asString(args.constraints) || undefined,
      })
      const room = ensureOffice(services, requirement)
      const leaderMember = services.rooms.listMembers(room.id).find((m) => m.agentId === agentId)
      if (leaderMember) services.delivery.subscribe({ agentId, memberId: leaderMember.id, roomId: room.id })
      return { ok: true, result: { ok: true, requirement, roomId: room.id } }
    }

    case 'requirement_update': {
      const guard = requireLeader(agent)
      if (guard) return guard
      const requirement = services.work.getRequirement(asString(args.id))
      if (requirement.ownerAgentId !== agentId) return fail('FORBIDDEN', '只能改自己负责的需求')
      const patch: Record<string, string> = {}
      for (const key of ['title', 'description', 'goal', 'acceptance', 'constraints']) {
        if (args[key] !== undefined) patch[key] = asString(args[key])
      }
      return { ok: true, result: { ok: true, requirement: services.work.updateRequirement(requirement.id, patch) } }
    }

    case 'task_update': {
      const guard = requireLeader(agent)
      if (guard) return guard
      const task = services.work.getTask(asString(args.taskId))
      const requirement = services.work.getRequirement(task.requirementId)
      if (requirement.ownerAgentId !== agentId) return fail('FORBIDDEN', '只能改自己需求下的任务')
      const patch: { title?: string; description?: string } = {}
      if (args.title !== undefined) patch.title = asString(args.title)
      if (args.description !== undefined) patch.description = asString(args.description)
      return { ok: true, result: { ok: true, task: services.work.updateTask(task.id, patch) } }
    }

    case 'task_create': {
      const task = services.work.createTask({
        requirementId: asString(args.requirementId),
        title: asString(args.title),
        description: asString(args.description) || undefined,
        assigneeAgentId: asString(args.assignee) || undefined,
      })
      return { ok: true, result: { ok: true, task } }
    }

    case 'task_read': {
      const requirementId = asString(args.requirementId)
      const tasks = services.work.listTasks(requirementId)
      let knowledge: ReturnType<typeof relatedKnowledge> = { decisions: [] }
      if (requirementId) {
        try {
          const requirement = services.work.getRequirement(requirementId)
          knowledge = relatedKnowledge(services, requirement.projectId)
        } catch {
          // 需求可能不存在；返回空知识即可
        }
      }
      let memoryBrief = ''
      if (requirementId) {
        try {
          memoryBrief = buildMemoryBrief(services, services.work.getRequirement(requirementId).projectId)
        } catch {
          // 需求不存在时保持空
        }
      }
      return { ok: true, result: { ok: true, tasks, knowledge, memoryBrief } }
    }

    case 'task_assign': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能指派任务')
      const task = services.work.getTask(asString(args.taskId))
      const requirement = services.work.getRequirement(task.requirementId)
      if (requirement.ownerAgentId !== agentId) return fail('FORBIDDEN', '只能指派自己需求下的任务')
      const assignee = asString(args.agentId)
      if (assignee) {
        const target = services.agent.getAgent(services.store, assignee)
        if (target.leaderId !== agentId) return fail('FORBIDDEN', '只能指派给自己的下属')
      }
      const updated = services.work.updateTaskAssignee(task.id, assignee || null)
      // 服务 agent：指派给离线的人时自动拉起，并把任务背景送到它手里。
      if (assignee && process.env.AG_NO_SPAWN !== '1') {
        const target = services.agent.getAgent(services.store, assignee)
        if (target && target.status !== 'running') {
          try {
            const worktrees = await services.workspace.listWorktrees({ agentId: target.id })
            const worktree = worktrees.find((item) => item.exists)
            void manager.launch(target.id, { cwd: worktree?.path ?? target.agentDir })
            manager.traceEvent('agent.autostart', { agentId: target.id, reason: 'task_assign' })
          } catch (error) {
            manager.traceEvent('agent.autostart_failed', { agentId: target.id, error: String(error) })
          }
          if (target.id !== agentId) {
            const knowledge = relatedKnowledge(services, requirement.projectId)
            const lines = [
              `leader 把任务「${updated.title}」（task ${updated.id}）指派给你。`,
              `需求：${requirement.title}（requirementId ${requirement.id}）`,
              `先 task_read（requirementId ${requirement.id}）看任务和背景${
                knowledge.decisions.length > 0 ? `，项目相关决策：${knowledge.decisions.map((item) => item.title).join('；')}` : ''
              }。`,
            ]
            void manager.deliver(target.id, lines.join('\n'), 'followup').catch(() => undefined)
          }
        }
      }
      return { ok: true, result: { ok: true, task: updated } }
    }

    case 'task_status': {
      const status = asString(args.status)
      if (!services.work.isTaskStatus(status)) return fail('INVALID_TASK_STATUS', `非法状态：${status}`)
      const task = services.work.getTask(asString(args.id))
      if (agent.role === 'niuma' && task.assigneeAgentId !== agentId) return fail('FORBIDDEN', '只能改自己负责的任务')
      return { ok: true, result: { ok: true, task: services.work.updateTaskStatus(task.id, status) } }
    }

    case 'task_note': {
      const task = services.work.getTask(asString(args.id))
      if (agent.role === 'niuma' && task.assigneeAgentId !== agentId) return fail('FORBIDDEN', '只能给自己的任务写备注')
      return { ok: true, result: { ok: true, task: services.work.addTaskNote(task.id, agentId, asString(args.text)) } }
    }

    case 'worker_spawn': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能创建下属')
      let name = asString(args.name)
      if (!name) {
        name = createNameGenerator(() => services.agent.listAgents(services.store).map((item) => item.name)).next()
      }
      const taskId = asString(args.taskId)
      let task
      let requirement: Requirement | undefined
      if (taskId) {
        task = services.work.getTask(taskId)
        requirement = services.work.getRequirement(task.requirementId)
      }
      // 没带 taskId 时，挂到 leader 当前 open 的需求上（仍然要进办公室、拿 worktree）。
      if (!requirement) {
        for (const project of services.work.listProjects()) {
          const open = services.work.listRequirements(project.id).find((item) => item.ownerAgentId === agentId && item.status === 'open')
          if (open) { requirement = open; break }
        }
      }
      const created = manager.createRecord({ name, role: 'niuma', leaderId: agentId })
      let worktreePath = ''
      if (requirement) {
        const repo = services.workspace.getRepo(requirement.projectId)
        if (!repo) return fail('NO_REPO', '项目还没有绑定仓库', '先为项目初始化仓库')
        const branch = `agent/${created.id}`
        const worktree = await services.workspace.createWorktree({ projectId: requirement.projectId, agentId: created.id, branch })
        worktreePath = worktree.path
        if (task) services.work.updateTaskAssignee(task.id, created.id)
        const room = ensureOffice(services, requirement)
        const member = ensureMember(services, room.id, created.id)
        if (member.ok) services.delivery.subscribe({ agentId: created.id, memberId: member.memberId, roomId: room.id })
      }
      if (process.env.AG_NO_SPAWN !== '1') {
        await manager.launch(created.id, { cwd: worktreePath || created.agentDir })
      } else {
        services.agent.setAgentStatus(services.store, created.id, 'idle')
      }
      const launched = services.agent.getAgent(services.store, created.id)
      if (worktreePath) {
        try {
          await manager.deliver(created.id, `你是 ${created.name}（niuma）。任务：${task?.title ?? requirement?.title}\n需求：${requirement?.title}\n工作目录：${worktreePath}\n完成后用 room_say 汇报。`, 'followup')
        } catch {
          // 测试模式或无连接时忽略
        }
      }
      return { ok: true, result: { ok: true, agent: launched, worktreePath } }
    }

    case 'worker_list': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 有下属')
      return { ok: true, result: { ok: true, workers: services.agent.listSubordinates(services.store, agentId) } }
    }

    case 'worker_stop': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能停止下属')
      const target = services.agent.getAgent(services.store, asString(args.agentId))
      if (target.leaderId !== agentId) return fail('FORBIDDEN', '不是你的下属')
      await manager.stop(target.id)
      return { ok: true, result: { ok: true } }
    }

    case 'worker_config': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能改下属配置')
      const target = services.agent.getAgent(services.store, asString(args.agentId))
      if (target.leaderId !== agentId) return fail('FORBIDDEN', '不是你的下属')
      const patch: Record<string, unknown> = {}
      for (const key of ['model', 'promptAppend', 'skills']) if (args[key] !== undefined) patch[key] = args[key]
      return { ok: true, result: { ok: true, config: services.agent.updateAgentConfig(services.store, target.id, patch) } }
    }

    // ---- 通知与私人待办（所有 agent） ----
    case 'notice_list': {
      const status = args.status === 'pending' || args.status === 'delivered' ? args.status : undefined
      const notices = services.inbox.list({ agentId, ...(status ? { status } : {}), limit: args.limit === undefined ? undefined : asNumber(args.limit, 20) })
      return { ok: true, result: { ok: true, notices } }
    }

    case 'notice_read': {
      const notice = services.inbox.get(asString(args.id))
      if (!notice) return fail('NOTICE_NOT_FOUND', '通知不存在')
      if (notice.agentId !== agentId) return fail('FORBIDDEN', '不能读别人的通知')
      if (notice.status === 'pending') {
        services.inbox.markDelivered([notice.id])
        return { ok: true, result: { ok: true, notice: { ...notice, status: 'delivered' } } }
      }
      return { ok: true, result: { ok: true, notice } }
    }

    // ---- boss memory（项目级；只有 leader 可读写） ----
    case 'boss_memory_read': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能读boss记忆')
      const projectId = resolveBossProject(services, agentId, asString(args.projectId) || undefined)
      if (!projectId) return fail('NO_PROJECT', '无法确定项目', '请传 projectId，或先建需求')
      const memories = bossMemoryModule.listBossMemories(services.store, projectId)
      const rendered = bossMemoryModule.renderBossMemories(memories)
      const summary = bossMemoryModule.summarizeBossMemories(memories)
      return {
        ok: true,
        result: {
          ok: true,
          projectId,
          summary: summary.summary,
          conflicts: summary.conflicts,
          memories,
          text: rendered.text,
          included: rendered.included,
          truncated: rendered.truncated,
        },
      }
    }

    case 'boss_memory_add': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能写boss记忆')
      const projectId = resolveBossProject(services, agentId, asString(args.projectId) || undefined)
      if (!projectId) return fail('NO_PROJECT', '无法确定项目', '请传 projectId，或先建需求')
      const category = asString(args.category)
      const memory = bossMemoryModule.addBossMemory(services.store, {
        projectId,
        category,
        text: asString(args.text),
        source: asString(args.source) || undefined,
        evidence: Array.isArray(args.evidence) ? (args.evidence as string[]) : undefined,
        importance: args.importance === undefined ? undefined : asNumber(args.importance, 0),
        updatedBy: agentId,
      })
      const related = bossMemoryModule
        .listBossMemories(services.store, projectId)
        .filter((item) => item.id !== memory.id && item.category === category)
        .slice(0, 3)
      return { ok: true, result: { ok: true, memory, related } }
    }

    case 'boss_memory_update': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能改boss记忆')
      const memoryId = asString(args.id)
      if (!memoryId && !asString(args.category)) return fail('BAD_ARG', 'id 或 category 至少给一个')
      const outcome = bossMemoryModule.updateBossMemory(services.store, {
        ...(memoryId ? { id: memoryId } : { projectId: resolveBossProject(services, agentId, asString(args.projectId) || undefined) ?? '' }),
        projectId: resolveBossProject(services, agentId, asString(args.projectId) || undefined) ?? undefined,
        category: args.category === undefined ? undefined : asString(args.category),
        text: args.text === undefined ? undefined : asString(args.text),
        delete: args.delete === true,
        supersede: args.supersede === true,
        evidence: Array.isArray(args.evidence) ? (args.evidence as string[]) : undefined,
        importance: args.importance === undefined ? undefined : asNumber(args.importance, 0),
        updatedBy: agentId,
      } as never)
      return { ok: true, result: { ok: true, ...outcome } }
    }

    // ---- 知识库（项目级；leader 写，niuma 只读） ----
    case 'kb_index':
      return attempt(() => services.work.kbIndex(asString(args.projectId)))
    case 'kb_read':
      return attempt(() => services.work.kbRead(asString(args.projectId), asString(args.id), args.range as never))
    case 'kb_search':
      return attempt(() => services.work.kbSearch(asString(args.projectId), asString(args.query), {
        limit: args.limit === undefined ? undefined : asNumber(args.limit, 8),
        kind: asString(args.kind) || undefined,
      }))
    case 'kb_context':
      return attempt(() => services.work.kbContext(asString(args.projectId), asString(args.requirementId) || undefined))
    case 'memory_capture': {
      const guard = requireLeader(agent)
      if (guard) return guard
      const projectId = asString(args.projectId)
      const text = asString(args.text)
      const kind = asString(args.kind)
      const scope = asString(args.scope)
      // 写前查重：同 scope + kind + 相同文本视为已存在，返回旧条目而不是重复写。
      let related: Array<{ id: string; title: string; path: string }> = []
      let duplicate: { id: string; path: string } | null = null
      try {
        const entries = services.knowledge
          .kbIndex(projectId)
          .filter((entry) => entry.type === 'memory' && entry.kind === kind && entry.scope === scope && entry.status !== 'superseded')
        const normalized = text.trim()
        const existing = entries.find((entry) => entry.title.trim() === normalized || entry.summary.trim() === normalized)
        if (existing) duplicate = { id: existing.id, path: existing.path }
        related = entries
          .filter((entry) => entry.id !== duplicate?.id)
          .slice(0, 3)
          .map((entry) => ({ id: entry.id, title: entry.title, path: entry.path }))
      } catch {
        // 知识库未初始化时按普通写入处理
      }
      if (duplicate) {
        return { ok: true, result: { ok: true, duplicate: true, existing: duplicate, related } }
      }
      return attempt(() => {
        const result = services.work.memoryCapture({
          projectId,
          agentId,
          text,
          kind: kind as never,
          scope,
          refs: Array.isArray(args.refs) ? (args.refs as string[]) : undefined,
          supersedes: asString(args.supersedes) || undefined,
        })
        return { ...result, related }
      })
    }

    // ---- M5 待办四类（会议 / 审批 / 验收 / 知会） ----
    case 'meeting_request': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能发起会议')
      const title = asString(args.title) || '临时会议'
      const members: { role: 'boss' | 'leader' | 'niuma'; displayName: string; agentId?: string }[] = [
        { role: 'leader', displayName: agent.name, agentId: agent.id },
        { role: 'boss', displayName: 'boss' },
      ]
      for (const inviteeId of Array.isArray(args.inviteAgentIds) ? (args.inviteAgentIds as string[]) : []) {
        const invitee = services.agent.findAgent(services.store, inviteeId)
        if (invitee) members.push({ role: invitee.role, displayName: invitee.name, agentId: invitee.id })
      }
      const result = services.todos.requestMeeting({ leaderId: agentId, title, requirementId: asString(args.requirementId) || undefined, members })
      const leaderMember = services.rooms.listMembers(result.room.id).find((m) => m.agentId === agentId)
      if (leaderMember) services.delivery.subscribe({ agentId, memberId: leaderMember.id, roomId: result.room.id })
      return { ok: true, result: { ok: true, ...result } }
    }

    case 'meeting_close': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能收会议')
      const pending = services.todos.list({ leaderId: agentId, kind: 'meeting', status: 'pending' })[0]
      const meetingId = asString(args.meetingId) || pending?.refId || ''
      if (!meetingId) return fail('MEETING_NOT_FOUND', '没有可关闭的会议')
      const result = services.todos.closeMeeting(meetingId)
      for (const member of services.rooms.listMembers(result.room.id)) {
        if (!member.agentId) continue
        const subscription = services.delivery.current(member.agentId)
        if (subscription?.roomId === result.room.id) {
          services.delivery.leave(member.agentId)
          void flushNotices(services, manager, member.agentId)
        }
      }
      return { ok: true, result: { ok: true, ...result } }
    }

    case 'acceptance_submit': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能提交验收')
      const result = services.todos.submitAcceptance({
        requirementId: asString(args.requirementId),
        leaderId: agentId,
        summary: asString(args.summary),
        branch: asString(args.branch),
        evidence: Array.isArray(args.evidence) ? JSON.stringify(args.evidence) : asString(args.evidence),
        members: [
          { role: 'leader', displayName: agent.name, agentId: agent.id },
          { role: 'boss', displayName: 'boss' },
        ],
      })
      const leaderMember = services.rooms.listMembers(result.room.id).find((m) => m.agentId === agentId)
      if (leaderMember) {
        services.delivery.subscribe({ agentId, memberId: leaderMember.id, roomId: result.room.id })
        services.delivery.lock({
          agentId,
          roomId: result.room.id,
          reason: `acceptance:${result.acceptance.id} 待boss裁决`,
        })
        manager.traceEvent('delivery.lock', { agentId, roomId: result.room.id, reason: 'acceptance' })
      }
      return { ok: true, result: { ok: true, ...result } }
    }

    case 'notice_to_boss': {
      if (agent.role !== 'leader') return fail('FORBIDDEN', '只有 leader 能给boss发知会')
      const directRooms = services.rooms.listRooms({ kind: 'direct' })
      const directRoom = directRooms.find((room) => services.rooms.listMembers(room.id).some((m) => m.agentId === agentId))
      if (!directRoom) return fail('NO_DIRECT_ROOM', '还没有和boss的直聊房间', '等平台创建直聊后再发')
      const lock = conversationLockAllow(services, agentId, directRoom.id)
      if (lock) return lock
      const leaderMember = services.rooms.listMembers(directRoom.id).find((m) => m.agentId === agentId)
      if (!leaderMember) return fail('NOT_MEMBER', '你不在直聊房间里')
      const title = asString(args.title)
      const text = asString(args.text)
      const result = services.rooms.say({
        roomId: directRoom.id,
        authorId: leaderMember.id,
        text: `【知会】${title}${text ? `\n${text}` : ''}`,
      })
      if (!result.ok) return fail(result.code, result.message, result.hint)
      services.delivery.notify(directRoom.id, result.message)
      return { ok: true, result: { ok: true, roomId: directRoom.id, messageId: result.message.id } }
    }

    case 'approval_request': {
      const kind = asString(args.kind) || 'generic'
      if (agent.role === 'niuma') {
        if (!agent.leaderId) return fail('NO_LEADER', '没有 leader，无法发起审批')
        const leader = services.agent.getAgent(services.store, agent.leaderId)
        const approval = services.todos.requestApproval({
          requesterAgentId: agentId,
          deciderAgentId: agent.leaderId,
          leaderId: agent.leaderId,
          kind,
          payload: args.payload ?? {},
        })
        // niuma 的审批由 leader 处理，不属于boss 待办：立刻 resolve 掉关联 todo，只保留审批记录。
        services.todos.resolve(approval.todo.id)
        try {
          await manager.deliver(agent.leaderId, `下属 ${agent.name} 发起审批（${kind}），approvalId=${approval.approval.id}\n${JSON.stringify(args.payload ?? {})}`, 'followup')
        } catch {
          // leader 离线时留待待办
        }
        services.inbox.push({ agentId: agent.leaderId, kind: 'approval.request', priority: 5, payload: { approvalId: approval.approval.id, requester: agentId, kind } })
        return { ok: true, result: { ok: true, ...approval } }
      }
      const approval = services.todos.requestApproval({
        requesterAgentId: agentId,
        leaderId: agentId,
        kind,
        payload: args.payload ?? {},
      })
      return { ok: true, result: { ok: true, ...approval } }
    }

    case 'approval_decide': {
      const decision = args.decision === 'approved' ? 'approved' : args.decision === 'rejected' ? 'rejected' : null
      if (!decision) return fail('BAD_ARG', 'decision 必须是 approved 或 rejected')
      const result = services.todos.decideApproval(asString(args.approvalId), decision, agentId)
      try {
        await manager.deliver(result.approval.requesterAgentId, `审批结果：${decision}（${result.approval.kind}）`, 'followup')
      } catch {
        // 请求方离线
      }
      return { ok: true, result: { ok: true, ...result } }
    }

    // ---- M4 仓库只读与合并（leader） ----
    case 'repo_tree': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.readTree({ projectId: asString(args.projectId), path: asString(args.path) || '.', depth: asNumber(args.depth, 2) }))
    }
    case 'repo_read': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.readFile({
        projectId: asString(args.projectId),
        path: asString(args.path),
        startLine: args.startLine === undefined ? undefined : asNumber(args.startLine, 1),
        endLine: args.endLine === undefined ? undefined : asNumber(args.endLine, 0),
      }))
    }
    case 'repo_search': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.search({ projectId: asString(args.projectId), query: asString(args.query), glob: asString(args.glob) || undefined, limit: asNumber(args.limit, 20) }))
    }
    case 'repo_diff': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.diff({ projectId: asString(args.projectId), base: asString(args.base), head: asString(args.head) }))
    }
    case 'repo_log': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.log({ projectId: asString(args.projectId), branch: asString(args.branch) || undefined, limit: asNumber(args.limit, 20) }))
    }
    case 'repo_merge': {
      const guard = requireLeader(agent)
      if (guard) return guard
      return attempt(() => services.workspace.merge({ projectId: asString(args.projectId), from: asString(args.from), into: asString(args.into), message: asString(args.message) || undefined }))
    }

    // ---- M4 容器服务（两者都可用） ----
    case 'image_build':
      return attempt(() => services.containers.buildImage({ projectId: asString(args.projectId), tag: asString(args.tag), dockerfile: asString(args.dockerfile) || undefined, context: asString(args.context) || undefined, ref: asString(args.ref) || undefined }))
    case 'image_list':
      return { ok: true, result: { ok: true, images: services.containers.listImages(asString(args.projectId)) } }
    case 'container_create':
      return attempt(() => services.containers.createContainer({
        projectId: asString(args.projectId),
        createdBy: agentId,
        image: asString(args.image) || undefined,
        mode: args.mode === 'clone' ? 'clone' : 'mount',
        mounts: Array.isArray(args.mounts) ? (args.mounts as never) : undefined,
        ref: asString(args.ref) || undefined,
        env: args.env as never,
        ports: args.ports as never,
        cpus: args.cpus === undefined ? undefined : asNumber(args.cpus, 2),
        memory: asString(args.memory) || undefined,
        workdir: asString(args.workdir) || undefined,
        command: args.command as never,
        start: args.start === undefined ? true : Boolean(args.start),
      }))
    case 'container_exec':
      return attempt(() => services.containers.execInContainer({ containerId: asString(args.containerId), command: asString(args.command), timeoutMs: args.timeoutMs === undefined ? undefined : asNumber(args.timeoutMs, 60000) }))
    case 'container_logs':
      return attempt(() => services.containers.containerLogs({ containerId: asString(args.containerId), tail: asNumber(args.tail, 100) }))
    case 'container_list':
      return { ok: true, result: { ok: true, containers: services.containers.listContainers({ projectId: asString(args.projectId) || undefined }) } }
    case 'container_start':
      return attempt(() => services.containers.startContainer(asString(args.containerId)))
    case 'container_stop':
      return attempt(() => services.containers.stopContainer(asString(args.containerId)))
    case 'container_remove':
      return attempt(() => services.containers.removeContainer(asString(args.containerId)))

    default:
      return fail('UNKNOWN_TOOL', `平台不认这个工具：${tool}`)
  }
}

export function messageAuthorName(services: Services, message: Message): string {
  const member = services.rooms.getMember(message.authorId)
  return member?.displayName ?? message.authorId
}
