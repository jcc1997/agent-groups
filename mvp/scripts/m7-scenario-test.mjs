// M7 端到端剧本：boss把 Todo App PRD 交给真实 leader → leader 带 niuma 建成并验收。
import { spawn, execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.homedir(), '.ag-m7-'))
const port = 5900 + Math.floor(Math.random() * 80)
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

async function waitHealth(timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 200))
  }
  return false
}
async function api(method, p, body, timeoutMs = 120000) {
  const ac = new AbortController()
  const timer = setTimeout(() => ac.abort(), timeoutMs)
  try {
    const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined, signal: ac.signal })
    return { status: res.status, json: await res.json() }
  } finally { clearTimeout(timer) }
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

const PRD = `# 待办清单应用 PRD（摘要）
单用户无登录的 Web 待办应用：
- F1 多清单：创建/重命名/删除清单，默认「我的任务」
- F2 任务 CRUD：添加/编辑/删除，标题非空且 ≤200 字
- F3 完成状态：勾选/取消，样式区分
- F4 筛选：全部/未完成/已完成
- F5 计数：当前清单未完成数量
- F6 持久化：重启服务数据不丢（SQLite 或 JSON 文件）
- F7 空状态引导
- F8 空标题提交提示
API：GET/POST /api/lists、PATCH/DELETE /api/lists/:id、GET/POST /api/lists/:id/tasks?filter=all|active|done、PATCH/DELETE /api/tasks/:id；错误统一 {error:{code,message}}。
工程要求：README 写安装/启动/测试；npm test 可跑；npm run e2e 可跑（HTTP 级 e2e 即可）；服务监听 AG_PORT；单文件 ≤300 行；不引入需要原生编译的重依赖。
验收：A1 默认清单与空状态；A2 添加任务计数+1；A3 空标题提示；A4 勾选后计数-1；A5 三态筛选正确；A6 编辑后刷新仍在；A7 删除后计数更新；A8 多清单数据隔离；A9 重启不丢；A10 删除清单不影响其他清单。`

const INSTRUCTION = `项目已经建好（名字「待办应用」）。请按下面 PRD 用 niuma 从零建成并提交验收。

要求：
1. 先 requirement_create 建需求（不带 projectId 也行），再 task_create 拆至少 2 个任务。
2. worker_spawn 建 2 个 niuma（小周、小林），各派一个任务；他们会在自己的 worktree 里干活。
3. 你在集成分支 main 上合并各人分支；用 repo_* 工具看代码和 diff。
4. 用 image_build 构建项目镜像，container_create(mount 仓库)+container_exec 在容器里跑 npm test 和 npm run e2e；结果贴进验收 summary/evidence。
5. 全部通过后 acceptance_submit 提交验收（branch 用 main，evidence 写测试输出摘要）。
6. 全程在办公室用 room_say 给下属派活和同步，不要自己写代码。
7. 做完在直聊用 room_say 回复我：需求 id、任务状态、验证结果。

${PRD}`

let exitCode = 0
try {
  check('hub 启动', await waitHealth())
  const project = await api('POST', '/api/projects', { name: '待办应用' })
  const projectId = project.json.project.id
  check('建项目', project.status === 201)
  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' }, 180000)
  const leaderId = leader.json.agent.id
  const directRoomId = leader.json.roomId
  check('真实 leader 拉起', leader.json.agent?.status === 'idle')

  await api('POST', `/api/rooms/${directRoomId}/messages`, { text: INSTRUCTION })
  console.log('[step] 已下发 PRD，等待 leader 拆需求/建人/干活（最长 30 分钟）')

  let acceptance = null
  let lastLine = ''
  const deadline = Date.now() + 30 * 60 * 1000
  while (Date.now() < deadline && !acceptance) {
    const reqs = await api('GET', `/api/requirements?projectId=${projectId}`)
    const requirement = reqs.json.requirements?.[0]
    if (requirement) {
      const accs = await api('GET', `/api/requirements/${requirement.id}/acceptances`)
      acceptance = accs.json.acceptances?.[0] ?? null
    }
    const status = []
    if (requirement) status.push(`需求 ${requirement.id.slice(0, 10)}`)
    const agents = await api('GET', '/api/agents')
    const niumas = (agents.json.agents ?? []).filter((a) => a.role === 'niuma')
    status.push(`niuma ${niumas.length}`)
    const rooms = await api('GET', '/api/rooms')
    const office = (rooms.json.rooms ?? []).find((r) => r.kind === 'work')
    if (office) {
      const msgs = await api('GET', `/api/rooms/${office.id}/messages?limit=200`)
      const list = msgs.json.messages ?? []
      if (list.length) lastLine = list[list.length - 1].text.replace(/\n/g, ' ').slice(0, 100)
      status.push(`办公室 ${list.length} 条`)
    }
    const line = status.join(' | ') + (lastLine ? ` | ${lastLine}` : '')
    if (line !== lastLine) console.log('[progress]', line)
    lastLine = lastLine
    if (acceptance) break
    await sleep(5000)
  }
  check('leader 提交了验收', !!acceptance, acceptance ? acceptance.id : '30 分钟内未提交')
  if (!acceptance) {
    const rooms = await api('GET', '/api/rooms')
    for (const room of rooms.json.rooms ?? []) {
      const msgs = await api('GET', `/api/rooms/${room.id}/messages?limit=50`)
      console.log(`[room ${room.kind}:${room.title}]`)
      for (const m of msgs.json.messages ?? []) console.log('  -', m.text.replace(/\n/g, ' ').slice(0, 200))
    }
    throw new Error('未提交验收，终止')
  }

  console.log('[step] 第一次验收打回，要求补充验证证据')
  const rejected = await api('POST', `/api/acceptances/${acceptance.id}/decide`, { decision: 'rejected', reason: '打回：请在 acceptance_submit 的 evidence 里贴出「容器内 npm test 与 npm run e2e 的完整结果摘要」，并确认 README 里的启动命令可以直接执行、无需额外参数。' })
  check('boss第一次打回', rejected.status === 200 && rejected.json.acceptance?.status === 'rejected')

  console.log('[step] 等待重新提交（最长 25 分钟）')
  let acceptance2 = null
  const deadline2 = Date.now() + 25 * 60 * 1000
  while (Date.now() < deadline2 && !acceptance2) {
    const reqs = await api('GET', `/api/requirements?projectId=${projectId}`)
    const requirement = reqs.json.requirements?.[0]
    if (requirement) {
      const accs = await api('GET', `/api/requirements/${requirement.id}/acceptances`)
      acceptance2 = (accs.json.acceptances ?? []).find((a) => a.status === 'submitted' && a.id !== acceptance.id) ?? null
    }
    await sleep(5000)
  }
  check('leader 重新提交验收', !!acceptance2, acceptance2?.id ?? '超时')
  if (!acceptance2) throw new Error('未重新提交')

  const accepted = await api('POST', `/api/acceptances/${acceptance2.id}/decide`, { decision: 'accepted' })
  check('boss通过验收', accepted.status === 200 && accepted.json.acceptance?.status === 'accepted')
  check('需求已关闭', accepted.json.workflow?.requirementClosed === true)
  const agentsAfter = await api('GET', '/api/agents')
  const niumasAfter = (agentsAfter.json.agents ?? []).filter((a) => a.role === 'niuma')
  check('niuma 已停止', niumasAfter.every((a) => a.status === 'offline'), niumasAfter.map((a) => a.status).join(','))

  // 知识库记录
  const kbDir = path.join(home, 'knowledge', projectId)
  const memoryFiles = fs.existsSync(kbDir) ? fs.readdirSync(path.join(kbDir, 'memory')).filter((f) => f.endsWith('.md')) : []
  check('知识库有验收记忆', memoryFiles.length >= 1, memoryFiles.join(','))

  // 代码与测试验证
  const repoPath = project.json.repoPath
  const branch = acceptance2.branch || 'main'
  try {
    execFileSync('git', ['checkout', branch], { cwd: repoPath, stdio: 'pipe' })
  } catch {}
  let npmOk = true
  try {
    execFileSync('npm', ['install', '--no-audit', '--no-fund'], { cwd: repoPath, stdio: 'pipe', timeout: 240000 })
    execFileSync('npm', ['test'], { cwd: repoPath, stdio: 'pipe', timeout: 120000 })
  } catch (error) {
    npmOk = false
    console.log('[verify] npm 验证失败：', error.message?.slice(0, 300))
  }
  check('集成分支 npm test 通过', npmOk)
  let e2eOk = true
  try {
    execFileSync('npm', ['run', 'e2e'], { cwd: repoPath, stdio: 'pipe', timeout: 180000 })
  } catch (error) {
    e2eOk = false
    console.log('[verify] e2e 失败：', error.message?.slice(0, 300))
  }
  check('集成分支 npm run e2e 通过', e2eOk)
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  const failed = checks.filter((c) => !c.ok)
  console.log('[home]', home)
  if (failed.length === 0) fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
