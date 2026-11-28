// M2 团队协作验收（无模型）：建项目/需求/任务 → leader 建 niuma → worktree → 办公室成员 → 任务授权。
// 通过 /api/debug/tool 以 agent 身份调用平台工具，模拟真实工具链路。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m2-'))
const port = 5200 + Math.floor(Math.random() * 120)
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
  const json = await res.json()
  return { status: res.status, json }
}
async function tool(agentId, name, args = {}) {
  return api('POST', '/api/debug/tool', { agentId, tool: name, args })
}

let exitCode = 0
try {
  check('hub 启动', await waitHealth())

  const project = await api('POST', '/api/projects', { name: '待办应用', description: 'M2 验收' })
  check('建项目并初始化仓库', project.status === 201 && !!project.json.repoPath && fs.existsSync(project.json.repoPath), project.json.repoPath ?? project.json.repoError)
  const projectId = project.json.project.id

  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  check('建 leader', leader.status === 201 && leader.json.agent?.id, leader.json.agent?.id)
  const leaderId = leader.json.agent.id

  const req = await tool(leaderId, 'requirement_create', { projectId, title: '跨零点对账', goal: '支持跨零点批处理', acceptance: '回放通过' })
  check('leader 建需求', req.status === 200 && req.json.result?.requirement?.id, JSON.stringify(req.json).slice(0, 120))
  const requirementId = req.json.result.requirement.id
  check('需求自动开办公室', !!req.json.result.roomId, req.json.result.roomId)
  const officeRoomId = req.json.result.roomId

  const task = await tool(leaderId, 'task_create', { requirementId, title: '实现批次切分', description: '按支付时间切分' })
  check('leader 建任务', task.status === 200 && task.json.result?.task?.id, task.json.result?.task?.id)
  const taskId = task.json.result.task.id

  const spawnRes = await tool(leaderId, 'worker_spawn', { name: '小周', taskId })
  check('leader 建 niuma', spawnRes.status === 200 && spawnRes.json.result?.agent?.role === 'niuma', JSON.stringify(spawnRes.json).slice(0, 160))
  const niumaId = spawnRes.json.result.agent.id
  const worktreePath = spawnRes.json.result.worktreePath
  check('niuma 有独立 worktree', !!worktreePath && fs.existsSync(worktreePath), worktreePath)

  const workers = await tool(leaderId, 'worker_list')
  check('worker_list 能看到下属', workers.json.result?.workers?.some((a) => a.id === niumaId))

  const members = await api('GET', `/api/rooms/${officeRoomId}/members`)
  check('办公室有 leader 与 niuma', members.json.members.some((m) => m.agentId === leaderId) && members.json.members.some((m) => m.agentId === niumaId))

  const tasks = await tool(leaderId, 'task_read', { requirementId })
  const updated = tasks.json.result.tasks.find((t) => t.id === taskId)
  check('任务已指派给 niuma', updated?.assigneeAgentId === niumaId, updated?.assigneeAgentId)

  const said = await tool(niumaId, 'room_say', { roomId: officeRoomId, text: '收到，开始实现' })
  check('niuma 能在办公室发言', said.status === 200 && said.json.result?.messageId, JSON.stringify(said.json).slice(0, 120))

  const forbidden = await tool(niumaId, 'worker_spawn', { name: '不应成功' })
  check('niuma 不能建人（FORBIDDEN）', forbidden.status === 400 && forbidden.json.error?.code === 'FORBIDDEN', JSON.stringify(forbidden.json).slice(0, 120))

  const ownNote = await tool(niumaId, 'task_note', { id: taskId, text: '已完成切分逻辑' })
  check('niuma 能给自己的任务写备注', ownNote.status === 200 && ownNote.json.result?.task?.notes?.length >= 1)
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
