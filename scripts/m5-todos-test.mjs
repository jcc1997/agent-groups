// M5/M6 待办闭环验收（无模型）：会议、审批、验收（打回→通过→关需求→停人）、任务指派、知会（直聊）。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m5-'))
const port = 5700 + Math.floor(Math.random() * 100)
const base = `http://127.0.0.1:${port}`
const env = { ...process.env, AG_HOME: home, AG_PORT: String(port), AG_NO_SPAWN: '1' }
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (c) => process.stderr.write(c))

async function waitHealth(timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 150))
  }
  return false
}
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  return { status: res.status, json: await res.json() }
}
async function tool(agentId, name, args = {}) {
  return api('POST', '/api/debug/tool', { agentId, tool: name, args })
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

let exitCode = 0
try {
  check('hub 启动', await waitHealth())
  const project = await api('POST', '/api/projects', { name: '待办应用' })
  const projectId = project.json.project.id
  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  const leaderId = leader.json.agent.id
  const directRoomId = leader.json.roomId
  await api('POST', '/api/debug/fake-host', { agentId: leaderId })

  const req = await tool(leaderId, 'requirement_create', { projectId, title: '加筛选功能', goal: '支持三态筛选', acceptance: 'e2e 通过' })
  const requirementId = req.json.result.requirement.id
  const roomIdFromRequirement = req.json.result.roomId
  const task = await tool(leaderId, 'task_create', { requirementId, title: '实现筛选' })
  const taskId = task.json.result.task.id
  const spawnRes = await tool(leaderId, 'worker_spawn', { name: '小周', taskId })
  const niumaId = spawnRes.json.result.agent.id
  await api('POST', '/api/debug/fake-host', { agentId: niumaId })
  check('前置：需求/任务/niuma 就绪', !!requirementId && !!taskId && !!niumaId)

  // ---- 记忆写前查重 ----
  const cap1 = await tool(leaderId, 'memory_capture', { projectId, text: '老板要求先简单点', kind: 'decision', scope: 'project' })
  const cap2 = await tool(leaderId, 'memory_capture', { projectId, text: '老板要求先简单点', kind: 'decision', scope: 'project' })
  check('memory_capture 第一次写入成功', cap1.status === 200 && !!cap1.json.result.id)
  check('memory_capture 重复写入返回旧条目', cap2.status === 200 && cap2.json.result.duplicate === true && cap2.json.result.existing.id === cap1.json.result.id)

  // ---- 通知 ----
  await api('POST', '/api/debug/notice', { agentId: leaderId, kind: 'test.notice', payload: { text: '看一眼' }, priority: 3 })
  const notices = await tool(leaderId, 'notice_list', { status: 'pending' })
  check('通知可主动拉取', notices.status === 200 && notices.json.result.notices?.length >= 1)
  const noticeId = notices.json.result.notices[0].id
  const readNotice = await tool(leaderId, 'notice_read', { id: noticeId })
  check('通知读取后标记已投递', readNotice.status === 200 && readNotice.json.result.notice?.status === 'delivered')

  // ---- 任务指派闭环：未指派任务指派给 niuma 后，niuma 才能更新状态 ----
  const unassigned = await tool(leaderId, 'task_create', { requirementId, title: '补 README' })
  const unassignedId = unassigned.json.result.task.id
  const denied = await tool(niumaId, 'task_status', { id: unassignedId, status: 'in_progress' })
  check('未指派时 niuma 改状态被拒', denied.status === 400 && denied.json.error?.code === 'FORBIDDEN', JSON.stringify(denied.json).slice(0, 100))
  const assigned = await tool(leaderId, 'task_assign', { taskId: unassignedId, agentId: niumaId })
  check('leader 指派任务给 niuma', assigned.status === 200 && assigned.json.result.task?.assigneeAgentId === niumaId)
  const allowed = await tool(niumaId, 'task_status', { id: unassignedId, status: 'in_progress' })
  check('指派后 niuma 可更新状态', allowed.status === 200 && allowed.json.result.task?.status === 'in_progress')

  // ---- 会议 ----
  const meeting = await tool(leaderId, 'meeting_request', { title: '筛选方案对齐', requirementId, inviteAgentIds: [niumaId] })
  check('meeting_request 建房间与待办', meeting.status === 200 && !!meeting.json.result.meeting?.roomId, JSON.stringify(meeting.json).slice(0, 120))
  const meetingRoomId = meeting.json.result.meeting.roomId
  const meetingTodo = meeting.json.result.todo
  check('会议挂需求', meeting.json.result.meeting?.requirementId === requirementId)
  const apiTodos = (await api('GET', '/api/todos?status=pending')).json.todos
  const apiMeetingTodo = apiTodos.find((t) => t.id === meetingTodo.id)
  check('API 返回的待办 context 是对象', apiMeetingTodo?.context?.roomId === meetingRoomId && typeof apiMeetingTodo?.context === 'object', JSON.stringify(apiMeetingTodo?.context))
  const meetingContext = JSON.parse(meetingTodo.context ?? '{}')
  check('待办带直达上下文', meetingContext.roomId === meetingRoomId && meetingContext.requirementId === requirementId, JSON.stringify(meetingContext))
  let todos = await api('GET', '/api/todos?status=pending')
  check('boss 待办出现会议', todos.json.todos.some((t) => t.id === meetingTodo.id && t.kind === 'meeting' && t.leaderName === 'ada'), JSON.stringify(todos.json.todos?.map((t) => t.kind)))
  const meetingRoom = await api('GET', `/api/rooms/${meetingRoomId}/messages`)
  check('会议房间存在且 boss 在内', (await api('GET', `/api/rooms/${meetingRoomId}/members`)).json.members.some((m) => m.role === 'boss'))
  const closed = await tool(leaderId, 'meeting_close', { meetingId: meetingTodo.refId })
  check('meeting_close 关房并完成待办', closed.status === 200 && (await api('GET', '/api/todos?status=pending')).json.todos.length === 0)
  void meetingRoom

  // ---- 验收：打回 → 重交 → 通过 → 关需求 → 停 niuma ----
  const submit1 = await tool(leaderId, 'acceptance_submit', { requirementId, summary: '第一版', branch: 'feature/filter', evidence: ['e2e.log'] })
  check('提交验收建验收房间与待办', submit1.status === 200 && !!submit1.json.result.room?.id, JSON.stringify(submit1.json).slice(0, 140))
  const acceptanceId1 = submit1.json.result.acceptance.id
  const acceptanceRoomId = submit1.json.result.room.id
  const roomMembers = await api('GET', `/api/rooms/${acceptanceRoomId}/members`)
  check('验收房间有 boss 与 leader', roomMembers.json.members.some((m) => m.role === 'boss') && roomMembers.json.members.some((m) => m.role === 'leader'))
  // 验收期间 leader 不允许离开验收房间。
  const tryLeave = await tool(leaderId, 'room_enter', { roomId: roomIdFromRequirement })
  check('验收期间禁止切房间', tryLeave.status === 400 && tryLeave.json.error?.code === 'LOCKED', JSON.stringify(tryLeave.json).slice(0, 120))
  const trySayElsewhere = await tool(leaderId, 'room_say', { roomId: roomIdFromRequirement, text: '想溜去办公室' })
  check('验收期间禁止在别的房间发言', trySayElsewhere.status === 400 && trySayElsewhere.json.error?.code === 'LOCKED')
  const rejected = await api('POST', `/api/acceptances/${acceptanceId1}/decide`, { decision: 'rejected', reason: '补测试证据' })
  check('boss打回且反馈已送达', rejected.status === 200 && rejected.json.acceptance?.status === 'rejected' && rejected.json.feedbackSent === true)
  await sleep(1600)
  const frames = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  check('验收房间内收到打回投递', frames.some((f) => f.text?.includes('打回')), `frames=${frames.length}`)
  const afterDecision = await tool(leaderId, 'room_enter', { roomId: roomIdFromRequirement })
  check('裁决后允许离开验收房间', afterDecision.status === 200, JSON.stringify(afterDecision.json).slice(0, 120))
  check('打回后需求未关闭', (await api('GET', `/api/requirements/${requirementId}`)).json.requirement.status === 'open')

  const submit2 = await tool(leaderId, 'acceptance_submit', { requirementId, summary: '第二版', branch: 'feature/filter' })
  const acceptanceId2 = submit2.json.result.acceptance.id
  const accepted = await api('POST', `/api/acceptances/${acceptanceId2}/decide`, { decision: 'accepted' })
  check('boss通过', accepted.status === 200 && accepted.json.acceptance?.status === 'accepted')
  check('通过后需求关闭', (await api('GET', `/api/requirements/${requirementId}`)).json.requirement.status === 'closed')
  const agents = await api('GET', '/api/agents')
  check('niuma 已被停止', agents.json.agents.find((a) => a.id === niumaId)?.status === 'offline', agents.json.agents.find((a) => a.id === niumaId)?.status)
  check('待办全部完成', (await api('GET', '/api/todos?status=pending')).json.todos.length === 0)
  const kbDir = path.join(home, 'knowledge', projectId, 'memory')
  const memories = fs.existsSync(kbDir) ? fs.readdirSync(kbDir).filter((f) => f.endsWith('.md')) : []
  check('验收通过写入了知识库记忆', memories.length >= 1, memories.join(','))
  const kbIndex = await tool(leaderId, 'kb_index', { projectId })
  check('kb_index 能读到记忆', kbIndex.status === 200 && (kbIndex.json.result?.length ?? 0) >= 1, JSON.stringify(kbIndex.json).slice(0, 120))

  // ---- 知会：走直聊，不占待办 ----
  const notice = await tool(leaderId, 'notice_to_boss', { title: '本周进度知会', text: '筛选已上线' })
  check('知会发到直聊', notice.status === 200 && notice.json.result.roomId === directRoomId && !!notice.json.result.messageId, JSON.stringify(notice.json).slice(0, 120))
  const directMessages = await api('GET', `/api/rooms/${directRoomId}/messages`)
  check('直聊里能看到知会', directMessages.json.messages.some((m) => m.text.includes('本周进度知会') && m.text.includes('筛选已上线')))
  check('知会不占boss 待办', (await api('GET', '/api/todos?status=pending')).json.todos.length === 0)

  // ---- 审批：niuma → leader ----
  const approvalReq = await tool(niumaId, 'approval_request', { kind: 'network', payload: { host: 'example.com' } })
  check('niuma 发起审批', approvalReq.status === 200 && !!approvalReq.json.result.approval?.id, JSON.stringify(approvalReq.json).slice(0, 120))
  check('niuma 审批不占boss 待办', (await api('GET', '/api/todos?status=pending')).json.todos.length === 0)
  const decided = await tool(leaderId, 'approval_decide', { approvalId: approvalReq.json.result.approval.id, decision: 'approved' })
  check('leader 审批通过', decided.status === 200 && decided.json.result.approval?.status === 'approved', JSON.stringify(decided.json).slice(0, 120))

  // ---- 审批：leader → boss ----
  const leaderApproval = await tool(leaderId, 'approval_request', { kind: 'deploy', payload: { env: 'prod' } })
  check('leader 审批进入boss 待办', leaderApproval.status === 200 && (await api('GET', '/api/todos?status=pending')).json.todos.some((t) => t.kind === 'approval'))
  const bossDecision = await api('POST', `/api/approvals/${leaderApproval.json.result.approval.id}/decide`, { decision: 'rejected' })
  check('boss驳回 leader 审批', bossDecision.status === 200 && bossDecision.json.approval?.status === 'rejected')
  check('审批待办完成', (await api('GET', '/api/todos?status=pending')).json.todos.length === 0)
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
