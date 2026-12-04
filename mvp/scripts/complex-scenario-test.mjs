// 复杂真实需求剧本：家庭账本（R1 共享账本 → R2 预算月报 → R3 搜索标签），含 4 次方向变更、2 次验收打回。
// 保留现场，便于事后 capture + transcript。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const runId = `complex-${new Date().toISOString().replace(/[-:T]/g, '').slice(0, 12)}`
const home = path.join(os.homedir(), '.ag-runs', runId)
fs.rmSync(home, { recursive: true, force: true })
fs.mkdirSync(home, { recursive: true })
const port = 6200 + Math.floor(Math.random() * 150)
const base = `http://127.0.0.1:${port}`
const env = {
  ...process.env,
  AG_HOME: home,
  AG_PORT: String(port),
  AG_CREDENTIALS_FILE: process.env.AG_CREDENTIALS_FILE || path.join(os.homedir(), '.dsh', '.credentials.yaml'),
  AG_PROFILE_PATCH: process.env.AG_PROFILE_PATCH || path.join(root, 'config', 'opencode-go.patch.yml'),
  AG_MODEL: process.env.AG_MODEL || 'opencode-go/deepseek-v4.1-flash',
  AG_API_KEY_ENV: process.env.AG_API_KEY_ENV || 'OPENCODE_GO_API_KEY',
}
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (c) => process.stderr.write(c))
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
async function api(method, p, body, timeoutMs = 180000) {
  const ac = new AbortController()
  const timer = setTimeout(() => ac.abort(), timeoutMs)
  try {
    const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined, signal: ac.signal })
    return { status: res.status, json: await res.json() }
  } finally { clearTimeout(timer) }
}
async function waitHealth(timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { if ((await fetch(base + '/api/health')).ok) return true } catch {}
    await sleep(200)
  }
  return false
}
async function poll(fn, timeoutMs, label, everyMs = 5000) {
  const startedAt = Date.now()
  const deadline = startedAt + timeoutMs
  let lastBeat = 0
  while (Date.now() < deadline) {
    try { const value = await fn(); if (value) return value; last = value } catch {}
    if (Date.now() - lastBeat > 60000) {
      lastBeat = Date.now()
      console.log(`[wait] ${label}（已等 ${Math.round((Date.now() - startedAt) / 60000)} 分钟）`)
    }
    await sleep(everyMs)
  }
  console.log(`[timeout] ${label}（${Math.round(timeoutMs / 60000)} 分钟）`)
  return null
}
let projectId = ''
let directRoomId = ''
let leaderId = ''

async function requirements() {
  if (!projectId) return []
  const res = await api('GET', `/api/requirements?projectId=${projectId}`)
  return res.json.requirements ?? []
}
async function acceptanceFor(requirementId) {
  const res = await api('GET', `/api/requirements/${requirementId}/acceptances`)
  return (res.json.acceptances ?? []).sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)))
}

const R1_PRD = `项目「家庭账本」。R1：家庭共享账本 MVP。
- 成员：创建家庭、邀请码加入、成员列表，至少 3 人
- 记账：收入/支出、金额（分）、分类、日期、备注、成员
- 视图：我的记录 / 家庭记录，按月筛选
- 汇总：本人月度收支结余；家庭月度收支结余
- 权限：成员只能删改自己的记录，能看家庭汇总
- 持久化：重启不丢（SQLite 或 JSON）
- 工程：README、npm test、npm run e2e（HTTP 级）、.ag/environments.toml、监听 AG_PORT、单文件 ≤300 行
验收：A1 首次引导；A2 邀请加入；A3 记账；A4 聊天式录入「午饭 35」；A5 解析失败兜底；A6 权限；A7 汇总；A8 越权接口；A9 持久化；A10 非法输入；A11 e2e；A12 跨月边界。`

const R1_CHANGE = `方向改一下：不要个人账本了，做家庭共享账本。我、我老婆、我妈三个人各自记账，各自只能改自己的，但都能看家庭总账和按月汇总；用邀请码加入家庭。已经写了的别扔，能留就留。改完需求口径、重排任务，然后继续。`

const R1_REJECT = `打回：移动端录入太麻烦。改成聊天式记账：输入框直接打「午饭 35」，要能识别金额 35、分类餐饮、备注午饭；识别不了的退回表单兜底。补 3 条 e2e，其他验收项不变。`

const R2_PRD = `项目「家庭账本」。R2：预算与月报。
- 预算：家庭月度总预算、分类预算；仅家庭管理员可改
- 提醒：80% 提示、100% 超支提示（页面内）
- 月报：收入/支出/结余、分类占比、成员占比，按月切换
- 导出：按月导出数据（初始 CSV）
验收：B1 设置预算；B2 非管理员被拒；B3 80% 提醒；B4 超支提醒；B5 月报数字；B6 导出；B7 移动端不溢出；B8 e2e。`

const R2_CHANGE = `导出别用 CSV 了，用 JSON；图表不要引任何第三方库，用内置 SVG 画。预算只有创建家庭的人能改。之前验收项保留。`

const R2_REJECT = `打回：375px 宽度下月报图表和表单溢出了，修移动端布局，补一条 375px 的 e2e，其他不变。`

const R3_PRD = `项目「家庭账本」。R3：搜索与标签。
- 搜索：备注/分类关键词，按月与成员过滤
- 标签：手动给记录打标签，按标签筛选
- 批量：选中多条记录批量打标签
验收：C1 搜索；C2 手动标签；C3 自动建议；C4 批量；C5 组合过滤；C6 e2e。`

const R3_CHANGE = `手动打标签太麻烦，改成自动建议：按分类和备注关键词给建议标签，我点确认才生效；规则写在代码里，不用 AI。批量操作保留。`

let exitCode = 0
try {
  check('hub 启动', await waitHealth())
  const project = await api('POST', '/api/projects', { name: '家庭账本' })
  projectId = project.json.project.id
  const leader = await api('POST', '/api/agents', { name: '林姐', role: 'leader' }, 180000)
  leaderId = leader.json.agent.id
  directRoomId = leader.json.roomId
  check('项目与真实 leader 就绪', !!projectId && leader.json.agent?.status === 'idle', leaderId)

  async function bossSays(text) {
    const res = await api('POST', `/api/rooms/${directRoomId}/messages`, { text })
    check(`boss发言：${text.slice(0, 18)}…`, res.status === 201)
  }

  async function waitRequirement(count, label) {
    return poll(async () => {
      const list = await requirements()
      return list.length >= count ? list.sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)))[count - 1] : null
    }, 30 * 60 * 1000, label)
  }

  async function waitAcceptance(requirementId, label, timeoutMs = 60 * 60 * 1000) {
    return poll(async () => (await acceptanceFor(requirementId)).find((a) => a.status === 'submitted') ?? null, timeoutMs, label)
  }

  async function accept(acceptanceId, note = '验收通过。') {
    return api('POST', `/api/acceptances/${acceptanceId}/decide`, { decision: 'accepted', reason: note })
  }
  async function reject(acceptanceId, reason) {
    return api('POST', `/api/acceptances/${acceptanceId}/decide`, { decision: 'rejected', reason })
  }

  // ---------------- R1 ----------------
  await bossSays(`R1 需求如下，请按流程拆需求、建人、开发并提交验收；中途我可能改方向。\n\n${R1_PRD}`)
  const r1 = await waitRequirement(1, 'R1 需求创建')
  check('R1 需求已创建', !!r1, r1?.id)
  const r1Id = r1.id

  // 开发中改方向
  await poll(async () => {
    const rooms = await api('GET', '/api/rooms')
    const office = (rooms.json.rooms ?? []).find((r) => r.kind === 'work' && r.requirementId === r1Id)
    if (!office) return null
    const msgs = await api('GET', `/api/rooms/${office.id}/messages?limit=50`)
    return (msgs.json.messages?.length ?? 0) >= 2 ? true : null
  }, 10 * 60 * 1000, 'R1 开工')
  await bossSays(R1_CHANGE)
  const r1Updated = await poll(async () => {
    const current = (await requirements()).find((r) => r.id === r1Id)
    return current && /家庭|成员|共享/.test(String(current.acceptance) + String(current.description)) ? current : null
  }, 10 * 60 * 1000, 'R1 方向变更被写入需求')
  check('R1 方向变更写进需求口径', !!r1Updated, r1Updated ? String(r1Updated.acceptance).slice(0, 80) : '未更新')

  const r1Acceptance1 = await waitAcceptance(r1Id, 'R1 第一次验收提交')
  check('R1 第一次提交验收', !!r1Acceptance1, r1Acceptance1?.id)
  if (r1Acceptance1) {
    await reject(r1Acceptance1.id, R1_REJECT)
    check('R1 打回（聊天式记账）', true)
    const r1Acceptance2 = await waitAcceptance(r1Id, 'R1 重新提交')
    check('R1 重新提交', !!r1Acceptance2, r1Acceptance2?.id)
    if (!r1Acceptance2) throw new Error('R1 未重新提交验收')
    await accept(r1Acceptance2.id)
    const closed = await poll(async () => (await requirements()).find((r) => r.id === r1Id && r.status === 'closed'), 300000, 'R1 关闭')
    check('R1 通过并关闭', !!closed)
    if (!closed) throw new Error('R1 未关闭，停止剧本')
  }

  // ---------------- R2 ----------------
  await bossSays(`R1 已通过。现在做 R2，同样新建需求。\n\n${R2_PRD}`)
  const r2 = await waitRequirement(2, 'R2 需求创建')
  check('R2 需求已创建', !!r2, r2?.id)
  const r2Id = r2.id
  await sleep(90 * 1000)
  await bossSays(R2_CHANGE)
  const r2Updated = await poll(async () => {
    const current = (await requirements()).find((r) => r.id === r2Id)
    return current && /JSON|SVG|管理员/.test(String(current.acceptance) + String(current.description)) ? current : null
  }, 10 * 60 * 1000, 'R2 方向变更被写入需求')
  check('R2 方向变更写进需求口径', !!r2Updated)
  const r2Acceptance1 = await waitAcceptance(r2Id, 'R2 第一次验收提交')
  check('R2 第一次提交验收', !!r2Acceptance1, r2Acceptance1?.id)
  if (r2Acceptance1) {
    await reject(r2Acceptance1.id, R2_REJECT)
    check('R2 打回（移动端溢出）', true)
    const r2Acceptance2 = await waitAcceptance(r2Id, 'R2 重新提交')
    check('R2 重新提交', !!r2Acceptance2, r2Acceptance2?.id)
    if (!r2Acceptance2) throw new Error('R2 未重新提交验收，不开始 R3')
    await accept(r2Acceptance2.id)
    const closed = await poll(async () => (await requirements()).find((r) => r.id === r2Id && r.status === 'closed'), 300000, 'R2 关闭')
    check('R2 通过并关闭', !!closed)
    if (!closed) throw new Error('R2 未关闭，不开始 R3')
  }

  // ---------------- R3 ----------------
  await bossSays(`R2 已通过。做 R3。\n\n${R3_PRD}`)
  const r3 = await waitRequirement(3, 'R3 需求创建')
  check('R3 需求已创建', !!r3, r3?.id)
  const r3Id = r3.id
  await sleep(90 * 1000)
  await bossSays(R3_CHANGE)
  const r3Updated = await poll(async () => {
    const current = (await requirements()).find((r) => r.id === r3Id)
    return current && /建议|确认/.test(String(current.acceptance) + String(current.description)) ? current : null
  }, 10 * 60 * 1000, 'R3 方向变更被写入需求')
  check('R3 方向变更写进需求口径', !!r3Updated)
  const r3Acceptance = await waitAcceptance(r3Id, 'R3 验收提交')
  check('R3 提交验收', !!r3Acceptance, r3Acceptance?.id)
  if (!r3Acceptance) throw new Error('R3 未提交验收')
  await accept(r3Acceptance.id)
  const r3Closed = await poll(async () => (await requirements()).find((r) => r.id === r3Id && r.status === 'closed'), 300000, 'R3 关闭')
  check('R3 通过并关闭', !!r3Closed)

  // ---------------- 最终检查 ----------------
  const finalReqs = await requirements()
  check('三个需求全部关闭', finalReqs.length === 3 && finalReqs.every((r) => r.status === 'closed'), finalReqs.map((r) => r.status).join(','))
  const agents = await api('GET', '/api/agents')
  const niumas = (agents.json.agents ?? []).filter((a) => a.role === 'niuma')
  check('所有 niuma 已停止', niumas.every((a) => a.status === 'offline'), niumas.map((a) => a.status).join(','))
  const kbDir = path.join(home, 'knowledge', projectId, 'memory')
  const memories = fs.existsSync(kbDir) ? fs.readdirSync(kbDir).filter((f) => f.endsWith('.md')) : []
  check('知识库有每个需求的验收记忆', memories.length >= 3, memories.join(','))
} catch (error) {
  console.error(error)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  console.log(`[home] ${home}`)
  console.log(`[runId] ${runId}`)
  const failed = checks.filter((c) => !c.ok)
  console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
  process.exit(failed.length === 0 ? exitCode : 1)
}
