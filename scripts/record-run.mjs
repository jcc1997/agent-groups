// M7 剧本的「保留现场」版本：真实 leader + 2 niuma 从 PRD 建成 Todo App 并验收。
//
// 与 m7-scenario-test.mjs 的区别：
//   1. AG_HOME 固定可寻址（默认 ~/.ag-runs/<runId>），跑完不删；
//   2. 全过程把里程碑写进 <AG_HOME>/run-meta.json，供 scripts/capture-run.mjs 使用；
//   3. 结束时显式停掉 hub 与本轮拉起的 DSH Host（只保留数据目录）。
//
// 用法：
//   node scripts/record-run.mjs                         # 自动生成 runId
//   node scripts/record-run.mjs --run-id m7-demo        # 指定 runId
//   node scripts/record-run.mjs --home /tmp/ag-home     # 指定 AG_HOME
//   node scripts/record-run.mjs --no-verify             # 跳过boss侧 npm/e2e 复核
//
// 结束后 stdout 最后几行一定是：
//   RUN_ID=<runId>
//   HOME=<AG_HOME>
//   RESULT: PASS|FAIL
import { spawn, execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { once } from 'node:events'

const root = path.resolve(import.meta.dirname, '..')
const startedAt = new Date()

// ---------------------------------------------------------------------------
// 参数
// ---------------------------------------------------------------------------
function parseArgs(argv) {
  const options = { runId: '', home: '', port: 0, verify: true }
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index]
    const next = () => {
      const value = argv[index + 1]
      if (!value || value.startsWith('--')) throw new Error(`${arg} 缺少值`)
      index += 1
      return value
    }
    if (arg === '--run-id') options.runId = next()
    else if (arg === '--home') options.home = next()
    else if (arg === '--port') options.port = Number(next())
    else if (arg === '--no-verify') options.verify = false
    else if (arg === '--help' || arg === '-h') options.help = true
    else throw new Error(`未知参数：${arg}`)
  }
  return options
}

function stamp(date) {
  const pad = (value) => String(value).padStart(2, '0')
  return `${date.getFullYear()}${pad(date.getMonth() + 1)}${pad(date.getDate())}-${pad(date.getHours())}${pad(date.getMinutes())}`
}

const options = parseArgs(process.argv.slice(2))
if (options.help) {
  console.log(fs.readFileSync(import.meta.filename, 'utf8').split('\n').slice(0, 22).join('\n'))
  process.exit(0)
}

const runId = options.runId || `m7-${stamp(startedAt)}`
const home = path.resolve(options.home || path.join(os.homedir(), '.ag-runs', runId))
if (fs.existsSync(home) && fs.readdirSync(home).length > 0) {
  console.error(`[record] AG_HOME 已存在且非空：${home}`)
  console.error('[record] 换一个 --run-id / --home，或先手动归档旧目录（脚本不会替你删）。')
  process.exit(2)
}
fs.mkdirSync(path.join(home, 'logs'), { recursive: true })
const port = options.port || 5900 + Math.floor(Math.random() * 180)
const base = `http://127.0.0.1:${port}`
const modelRoute = process.env.AG_MODEL || 'opencode-go/deepseek-v4.1-flash'
const env = {
  ...process.env,
  AG_HOME: home,
  AG_PORT: String(port),
  AG_CREDENTIALS_FILE: process.env.AG_CREDENTIALS_FILE || path.join(os.homedir(), '.dsh', '.credentials.yaml'),
  AG_PROFILE_PATCH: process.env.AG_PROFILE_PATCH || path.join(root, 'config', 'opencode-go.patch.yml'),
  AG_MODEL: modelRoute,
  AG_API_KEY_ENV: process.env.AG_API_KEY_ENV || 'OPENCODE_GO_API_KEY',
}

// ---------------------------------------------------------------------------
// 运行元数据（capture-run.mjs 的输入）
// ---------------------------------------------------------------------------
const meta = {
  runId,
  scenario: 'm7-todo-app',
  script: 'scripts/record-run.mjs',
  command: `node scripts/record-run.mjs ${process.argv.slice(2).join(' ')}`.trim(),
  argv: process.argv.slice(2),
  cwd: root,
  home,
  node: process.version,
  platform: `${process.platform}/${process.arch}`,
  model: {
    route: modelRoute,
    provider: modelRoute.includes('/') ? modelRoute.slice(0, modelRoute.indexOf('/')) : '',
    model: modelRoute.includes('/') ? modelRoute.slice(modelRoute.indexOf('/') + 1) : modelRoute,
  },
  port,
  baseUrl: base,
  startedAt: startedAt.toISOString(),
  endedAt: null,
  durationMs: null,
  git: readRepoGit(),
  checks: [],
  acceptances: [],
  decisions: [],
  workers: [],
  result: null,
}
const metaFile = path.join(home, 'run-meta.json')
function writeMeta() {
  fs.writeFileSync(metaFile, JSON.stringify(meta, null, 2) + '\n')
}
writeMeta()

function readRepoGit() {
  try {
    const commit = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
    const branch = execFileSync('git', ['rev-parse', '--abbrev-ref', 'HEAD'], { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim()
    const dirty = execFileSync('git', ['status', '--porcelain'], { cwd: root, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim().length > 0
    return { commit, branch, dirty }
  } catch {
    return { commit: null, branch: null, dirty: null, note: 'workspace 不是 git 仓库（没有 .git）' }
  }
}

// ---------------------------------------------------------------------------
// hub 子进程与 API 辅助
// ---------------------------------------------------------------------------
const hubLogPath = path.join(home, 'logs', 'hub.console.log')
const hubLog = fs.createWriteStream(hubLogPath, { flags: 'a' })
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] })
child.stdout.on('data', (chunk) => hubLog.write(chunk))
child.stderr.on('data', (chunk) => {
  process.stderr.write(chunk)
  hubLog.write(chunk)
})
child.on('exit', (code, signal) => {
  hubLog.write(`\n[record] hub exited code=${code} signal=${signal}\n`)
})

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function waitHealth(timeoutMs = 60000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (child.exitCode !== null) throw new Error(`hub 提前退出（code=${child.exitCode}）`)
    try {
      const response = await fetch(base + '/api/health')
      if (response.ok) return true
    } catch {
      // 还没起来
    }
    await sleep(250)
  }
  throw new Error(`hub ${timeoutMs}ms 内没有健康响应`)
}

async function api(method, endpoint, body, timeoutMs = 120000) {
  const controller = new AbortController()
  const timer = setTimeout(() => controller.abort(), timeoutMs)
  try {
    const response = await fetch(base + endpoint, {
      method,
      headers: { 'content-type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
      signal: controller.signal,
    })
    return { status: response.status, json: await response.json() }
  } finally {
    clearTimeout(timer)
  }
}

function check(name, ok, detail = '') {
  const entry = { name, ok: Boolean(ok), detail: String(detail ?? ''), at: new Date().toISOString() }
  meta.checks.push(entry)
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
  writeMeta()
  return entry
}

// ---------------------------------------------------------------------------
// 剧本
// ---------------------------------------------------------------------------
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

meta.prd = PRD
meta.instruction = INSTRUCTION
writeMeta()

const REJECTION_REASON = '打回：请在 acceptance_submit 的 evidence 里贴出「容器内 npm test 与 npm run e2e 的完整结果摘要」，并确认 README 里的启动命令可以直接执行、无需额外参数。'

let exitCode = 0
let projectId = ''
let leaderId = ''
let directRoomId = ''

/** 拉取当前需求/验收/房间概览，供日志和失败现场使用。 */
async function snapshot(tag) {
  const agents = await api('GET', '/api/agents')
  const rooms = await api('GET', '/api/rooms')
  const requirements = projectId ? await api('GET', `/api/requirements?projectId=${projectId}`) : { json: { requirements: [] } }
  return {
    tag,
    at: new Date().toISOString(),
    agents: (agents.json.agents ?? []).map((agent) => ({ id: agent.id, name: agent.name, role: agent.role, status: agent.status })),
    rooms: (rooms.json.rooms ?? []).map((room) => ({ id: room.id, kind: room.kind, title: room.title, status: room.status })),
    requirements: (requirements.json.requirements ?? []).map((requirement) => ({ id: requirement.id, title: requirement.title, status: requirement.status })),
  }
}

async function stopAgentHosts() {
  // 只处理本轮 AG_HOME 下的 host.pid，避免误杀别的会话/测试。
  const agentsDir = path.join(home, 'agents')
  if (!fs.existsSync(agentsDir)) return
  const pids = []
  for (const name of fs.readdirSync(agentsDir)) {
    const pidFile = path.join(agentsDir, name, 'host.pid')
    try {
      const pid = Number(fs.readFileSync(pidFile, 'utf8').trim())
      if (Number.isInteger(pid) && pid > 1) pids.push({ name, pid })
    } catch {
      // 没有 pid 文件
    }
  }
  for (const { name, pid } of pids) {
    try {
      process.kill(pid, 0)
    } catch {
      continue
    }
    try {
      process.kill(pid, 'SIGTERM')
      console.log(`[cleanup] SIGTERM ${name} host pid=${pid}`)
    } catch (error) {
      console.log(`[cleanup] SIGTERM ${name} pid=${pid} 失败：${error.message}`)
    }
  }
  await sleep(1500)
  for (const { name, pid } of pids) {
    try {
      process.kill(pid, 0)
      process.kill(pid, 'SIGKILL')
      console.log(`[cleanup] SIGKILL ${name} host pid=${pid}`)
    } catch {
      // 已退出
    }
  }
}

try {
  check('hub 启动', await waitHealth(), base)
  const project = await api('POST', '/api/projects', { name: '待办应用' })
  projectId = project.json.project.id
  check('建项目', project.status === 201, `${projectId} / repo=${project.json.repoPath ?? ''}`)
  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' }, 240000)
  leaderId = leader.json.agent.id
  directRoomId = leader.json.roomId
  check('真实 leader 拉起', leader.json.agent?.status === 'idle', `${leaderId} / room=${directRoomId}`)

  const posted = await api('POST', `/api/rooms/${directRoomId}/messages`, { text: INSTRUCTION })
  check('boss下发 PRD', posted.status === 201, `message=${posted.json.message?.id ?? ''}`)
  console.log('[step] 已下发 PRD，等待 leader 拆需求/建人/干活（最长 30 分钟）')

  let acceptance = null
  let lastStatusLine = ''
  const deadline = Date.now() + 30 * 60 * 1000
  while (Date.now() < deadline && !acceptance) {
    try {
      const requirements = await api('GET', `/api/requirements?projectId=${projectId}`)
      const requirement = requirements.json.requirements?.[0]
      if (requirement) {
        const acceptances = await api('GET', `/api/requirements/${requirement.id}/acceptances`)
        acceptance = acceptances.json.acceptances?.[0] ?? null
      }
      const agents = await api('GET', '/api/agents')
      const niumas = (agents.json.agents ?? []).filter((agent) => agent.role === 'niuma')
      meta.workers = niumas.map((agent) => ({ id: agent.id, name: agent.name, status: agent.status }))
      const status = [`需求 ${requirement ? requirement.id.slice(0, 10) : '-'}`, `niuma ${niumas.length}`]
      const rooms = await api('GET', '/api/rooms')
      const office = (rooms.json.rooms ?? []).find((room) => room.kind === 'work')
      if (office) {
        const messages = await api('GET', `/api/rooms/${office.id}/messages?limit=200`)
        status.push(`办公室 ${messages.json.messages?.length ?? 0} 条`)
      }
      const line = status.join(' | ')
      if (line !== lastStatusLine) {
        console.log('[progress]', line)
        lastStatusLine = line
      }
    } catch (error) {
      console.log('[progress] 轮询失败（继续）：', error.message)
    }
    if (acceptance) break
    await sleep(5000)
  }
  check('leader 提交了验收', Boolean(acceptance), acceptance ? acceptance.id : '30 分钟内未提交')

  if (acceptance) {
    meta.acceptances.push({ ...acceptance, capturedAt: new Date().toISOString() })
    writeMeta()

    console.log('[step] boss第一次打回，要求补充验证证据')
    const rejected = await api('POST', `/api/acceptances/${acceptance.id}/decide`, { decision: 'rejected', reason: REJECTION_REASON })
    meta.decisions.push({
      acceptanceId: acceptance.id,
      decision: 'rejected',
      reason: REJECTION_REASON,
      status: rejected.status,
      acceptanceStatus: rejected.json.acceptance?.status ?? null,
      at: new Date().toISOString(),
    })
    writeMeta()
    check('boss第一次打回', rejected.status === 200 && rejected.json.acceptance?.status === 'rejected')

    console.log('[step] 等待重新提交（最长 25 分钟）')
    let acceptance2 = null
    const deadline2 = Date.now() + 25 * 60 * 1000
    while (Date.now() < deadline2 && !acceptance2) {
      try {
        const requirements = await api('GET', `/api/requirements?projectId=${projectId}`)
        const requirement = requirements.json.requirements?.[0]
        if (requirement) {
          const acceptances = await api('GET', `/api/requirements/${requirement.id}/acceptances`)
          acceptance2 = (acceptances.json.acceptances ?? []).find((item) => item.status === 'submitted' && item.id !== acceptance.id) ?? null
        }
      } catch (error) {
        console.log('[progress] 轮询失败（继续）：', error.message)
      }
      await sleep(5000)
    }
    check('leader 重新提交验收', Boolean(acceptance2), acceptance2?.id ?? '超时')
    if (acceptance2) {
      meta.acceptances.push({ ...acceptance2, capturedAt: new Date().toISOString() })
      writeMeta()
      const accepted = await api('POST', `/api/acceptances/${acceptance2.id}/decide`, { decision: 'accepted' })
      meta.decisions.push({
        acceptanceId: acceptance2.id,
        decision: 'accepted',
        status: accepted.status,
        acceptanceStatus: accepted.json.acceptance?.status ?? null,
        requirementClosed: accepted.json.workflow?.requirementClosed ?? null,
        at: new Date().toISOString(),
      })
      writeMeta()
      check('boss通过验收', accepted.status === 200 && accepted.json.acceptance?.status === 'accepted')
      check('需求已关闭', accepted.json.workflow?.requirementClosed === true)

      const agentsAfter = await api('GET', '/api/agents')
      const niumasAfter = (agentsAfter.json.agents ?? []).filter((agent) => agent.role === 'niuma')
      check('niuma 已停止', niumasAfter.every((agent) => agent.status === 'offline'), niumasAfter.map((agent) => `${agent.name}:${agent.status}`).join(','))

      // 知识库记录
      const kbDir = path.join(home, 'knowledge', projectId)
      const memoryFiles = fs.existsSync(path.join(kbDir, 'memory'))
        ? fs.readdirSync(path.join(kbDir, 'memory')).filter((file) => file.endsWith('.md'))
        : []
      check('知识库有验收记忆', memoryFiles.length >= 1, memoryFiles.join(','))

      // boss侧独立复核（不依赖 leader 自述）
      if (options.verify) {
        const repoPath = project.json.repoPath
        const branch = acceptance2.branch || 'main'
        try {
          execFileSync('git', ['checkout', branch], { cwd: repoPath, stdio: 'pipe' })
        } catch {
          // 已经是该分支
        }
        let npmOk = true
        try {
          execFileSync('npm', ['install', '--no-audit', '--no-fund'], { cwd: repoPath, stdio: 'pipe', timeout: 300000 })
          execFileSync('npm', ['test'], { cwd: repoPath, stdio: 'pipe', timeout: 180000 })
        } catch (error) {
          npmOk = false
          console.log('[verify] npm 验证失败：', error.message?.slice(0, 300))
        }
        check('集成分支 npm test 通过', npmOk)
        let e2eOk = true
        try {
          execFileSync('npm', ['run', 'e2e'], { cwd: repoPath, stdio: 'pipe', timeout: 240000 })
        } catch (error) {
          e2eOk = false
          console.log('[verify] e2e 失败：', error.message?.slice(0, 300))
        }
        check('集成分支 npm run e2e 通过', e2eOk)
      }
    }
  }
  meta.snapshot = await snapshot('final').catch(() => null)
} catch (error) {
  console.error('[record] 剧本失败：', error)
  meta.error = { message: error instanceof Error ? error.message : String(error), stack: error instanceof Error ? error.stack : null, at: new Date().toISOString() }
  exitCode = 1
  try {
    meta.snapshot = await snapshot('failure')
  } catch {
    // hub 可能已经挂了
  }
} finally {
  try {
    child.kill('SIGTERM')
    await Promise.race([once(child, 'exit'), sleep(20000)])
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGKILL')
  } catch {
    // 已退出
  }
  await stopAgentHosts()
  hubLog.end()
  meta.endedAt = new Date().toISOString()
  meta.durationMs = Date.parse(meta.endedAt) - Date.parse(meta.startedAt)
  const failed = meta.checks.filter((item) => !item.ok)
  meta.result = {
    status: failed.length === 0 && !meta.error ? 'PASS' : 'FAIL',
    checks: meta.checks.length,
    passed: meta.checks.length - failed.length,
    failed: failed.map((item) => item.name),
    acceptanceRounds: meta.acceptances.length,
    home,
  }
  writeMeta()
  const failedChecks = meta.checks.filter((item) => !item.ok)
  console.log('[home]', home)
  console.log('[meta]', metaFile)
  console.log(`\nRESULT: ${failedChecks.length === 0 && !meta.error && exitCode === 0 ? 'PASS' : 'FAIL'} (${meta.checks.length - failedChecks.length}/${meta.checks.length})`)
  console.log(`RUN_ID=${runId}`)
  console.log(`HOME=${home}`)
}

process.exit(meta.result?.status === 'PASS' ? 0 : 1)
