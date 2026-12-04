#!/usr/bin/env node
/**
 * scripts/slice1-smoke.mjs — docs/slice-1.md 验收剧本的真实执行器。
 *
 * 由 scripts/slice1-smoke.sh 调用（`bash scripts/slice1-smoke.sh`）。
 *
 * 默认 --real：真起 hub、真起两个 DSH Host（driver/launch.mjs + 独立 DSH_HOME），
 * 真发消息、真等模型回合，断言：
 *   - 消息 seq 连续（房间层 / 线程各自）
 *   - 房间层与线程归属正确，线程回复带正确 threadRootId
 *   - 线程只叫醒 B：A 在该步没有新 turn、没收到线程投递
 *   - 用户 ~/.dsh 未被修改
 *
 * --stub：用 hub/dev-stub-driver.mjs 假 agent（同一协议）跑同一套断言，
 * 在 driver 未落地/无模型凭据时可先验证 hub 侧链路。
 *
 * 环境不可用（driver 缺失、dsh 不在 PATH、没有模型凭据、模型回合报错）时
 * 打 [BLOCKED] 并 exit 2，不假装通过；断言失败 exit 1；全部通过 exit 0。
 */

import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import crypto from 'node:crypto'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const SCRIPT_FILE = fileURLToPath(import.meta.url)
const ROOT = path.resolve(path.dirname(SCRIPT_FILE), '..')
const CLI = path.join(ROOT, 'cli', 'ag.mjs')
const DRIVER_LAUNCH = path.join(ROOT, 'driver', 'launch.mjs')

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

class FatalWaitError extends Error {
  constructor(message, detail = '') {
    super(message)
    this.fatal = true
    this.detail = detail
  }
}

// ---------------------------------------------------------------------------
// 参数 / 输出
// ---------------------------------------------------------------------------

function parseArgs(argv) {
  const flags = {}
  for (const arg of argv) {
    if (arg === '--stub') flags.stub = true
    else if (arg === '--real') flags.real = true
    else if (arg === '--keep') flags.keep = true
    else if (arg.startsWith('--timeout=')) flags.timeout = Number(arg.split('=')[1])
    else if (arg === '--help' || arg === '-h') flags.help = true
    else flags.unknown = [...(flags.unknown ?? []), arg]
  }
  return flags
}

const args = parseArgs(process.argv.slice(2))
if (args.help) {
  process.stdout.write(`用法：bash scripts/slice1-smoke.sh [--stub|--real] [--keep] [--timeout=<秒>]

  --real   走真实 driver/launch.mjs + 真 DSH Host（默认；需要 dsh 与模型凭据）
  --stub   用 hub/dev-stub-driver.mjs 假 agent 跑同一套断言（不需要 dsh / 模型）
  --keep   保留临时 AG_HOME 方便排查
  --timeout=<秒>  单步等待上限（默认 real 240s / stub 20s）
`)
  process.exit(0)
}

const MODE = args.stub ? 'stub' : 'real'
const KEEP = Boolean(args.keep)
const STEP_TIMEOUT_MS = (args.timeout ? args.timeout : MODE === 'real' ? 240 : 20) * 1000

// ---------------------------------------------------------------------------
// 临时环境
// ---------------------------------------------------------------------------

const AG_HOME = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-slice1-'))
const SOCKET = path.join(AG_HOME, 'hub.sock')
const ENV = {
  ...process.env,
  AG_HOME,
  AG_HUB_SOCKET: SOCKET,
  NO_COLOR: '1',
  // smoke 自己控制 driver 模式，避免继承外部环境导致意外
  SLICE1_DRIVER: MODE === 'stub' ? 'stub' : 'real',
}
delete ENV.AG_CREDENTIALS_FILE

const USER_DSH = path.join(os.homedir(), '.dsh')
const checks = []
let cleaned = false

function log(line = '') {
  process.stdout.write(`${line}\n`)
}

function step(title) {
  log(`\n[step] ${title}`)
}

function check(name, ok, detail = '') {
  checks.push({ name, ok: Boolean(ok), detail })
  log(`${ok ? '[check] PASS' : '[check] FAIL'} ${name}${detail ? ` :: ${detail}` : ''}`)
  return Boolean(ok)
}

function warn(name, detail = '') {
  log(`[warn] ${name}${detail ? ` :: ${detail}` : ''}`)
}

// ---------------------------------------------------------------------------
// CLI 调用
// ---------------------------------------------------------------------------

function runCli(cliArgs, { timeout = 30_000 } = {}) {
  const result = spawnSync(process.execPath, [CLI, ...cliArgs], {
    env: ENV,
    encoding: 'utf8',
    timeout,
    maxBuffer: 64 * 1024 * 1024,
  })
  const stdout = (result.stdout ?? '').trim()
  const stderr = (result.stderr ?? '').trim()
  if (result.error) {
    throw new Error(`ag ${cliArgs.join(' ')} 执行失败：${result.error.message}`)
  }
  if (result.status !== 0) {
    const error = new Error(`ag ${cliArgs.join(' ')} 退出码 ${result.status}\n${stdout}\n${stderr}`)
    error.stdout = stdout
    error.stderr = stderr
    error.status = result.status
    throw error
  }
  if (cliArgs.includes('--json')) {
    try {
      return JSON.parse(stdout)
    } catch (error) {
      throw new Error(`ag ${cliArgs.join(' ')} 的 --json 输出不是合法 JSON：\n${stdout}`)
    }
  }
  return stdout
}

async function waitFor(fn, { timeoutMs = STEP_TIMEOUT_MS, intervalMs = 500, label = '条件' } = {}) {
  const deadline = Date.now() + timeoutMs
  let last = null
  let lastError = null
  while (Date.now() < deadline) {
    try {
      const value = await fn()
      last = value
      if (value) return value
    } catch (error) {
      if (error && error.fatal) throw error
      lastError = error
    }
    await sleep(intervalMs)
  }
  const error = new Error(`等待超时（${Math.round(timeoutMs / 1000)}s）：${label}`)
  error.last = last
  error.lastError = lastError
  throw error
}

function readLog(roomId) {
  return runCli(['log', '--room', roomId, '--json'])
}

function readAgents() {
  return runCli(['agents', '--json'])
}

function findAgent(agentsResult, name) {
  return agentsResult.agents.find((agent) => agent.name === name) ?? null
}

function seqsContiguous(seqs) {
  const sorted = [...seqs].sort((a, b) => a - b)
  for (let i = 0; i < sorted.length; i += 1) {
    if (sorted[i] !== i + 1) return false
  }
  return true
}

// ---------------------------------------------------------------------------
// 用户 ~/.dsh 快照（只读；排除 sessions/cache 这类会被用户自己 dsh web 写入的目录）
// ---------------------------------------------------------------------------

const DSH_SKIP = new Set(['sessions', 'cache', 'llm-deepseek', 'attachments', 'backups', 'node_modules', '.DS_Store', 'logs'])

function sha256File(file) {
  try {
    return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex').slice(0, 16)
  } catch {
    return '<unreadable>'
  }
}

function snapshotUserDsh() {
  if (!fs.existsSync(USER_DSH)) return { exists: false, count: 0, hash: 'absent', files: [] }
  const files = []
  const walk = (dir, rel, depth) => {
    let names
    try {
      names = fs.readdirSync(dir).sort()
    } catch {
      return
    }
    for (const name of names) {
      if (DSH_SKIP.has(name)) continue
      const full = path.join(dir, name)
      const relPath = rel ? `${rel}/${name}` : name
      let stat
      try {
        stat = fs.statSync(full)
      } catch {
        continue
      }
      if (stat.isDirectory()) {
        if (depth < 2) walk(full, relPath, depth + 1)
      } else if (stat.isFile() && stat.size < 512 * 1024) {
        files.push(`${relPath}:${sha256File(full)}`)
      }
    }
  }
  walk(USER_DSH, '', 0)
  const hash = crypto.createHash('sha256').update(files.join('\n')).digest('hex').slice(0, 24)
  return { exists: true, count: files.length, hash, files }
}

function profilesContainDriver() {
  const profilesDir = path.join(USER_DSH, 'profiles')
  const hits = []
  let names = []
  try {
    names = fs.readdirSync(profilesDir)
  } catch {
    return hits
  }
  for (const name of names) {
    if (name === 'node_modules') continue
    const pkg = path.join(profilesDir, name, 'package.json')
    try {
      const text = fs.readFileSync(pkg, 'utf8')
      if (/ag-driver-host|ag-dsh-plugin-spike/.test(text)) hits.push(name)
    } catch {
      /* no package.json */
    }
  }
  return hits
}

// ---------------------------------------------------------------------------
// 模型凭据 / 环境预检
// ---------------------------------------------------------------------------

function findDshBinary() {
  if (process.env.DSH_BIN && fs.existsSync(process.env.DSH_BIN)) return process.env.DSH_BIN
  const which = spawnSync('sh', ['-c', 'command -v dsh'], { encoding: 'utf8' })
  const found = (which.stdout ?? '').trim()
  return found && fs.existsSync(found) ? found : null
}

const OPENCODE_PATCH = `# slice1-smoke 预置的模型路由（只读注入，不写用户 ~/.dsh）
- id: llm-pi-ai
  name: "@deepseek-ai/dsh-llm-pi-ai"
  config:
    providers:
      opencode-go:
        apiKeyEnv: OPENCODE_GO_API_KEY
`

/** 只读解析 ~/.dsh/.credentials.yaml 里的 `KEY: value` 行（不打印值）。 */
function readCredentialsMap() {
  const map = {}
  const file = path.join(USER_DSH, '.credentials.yaml')
  try {
    map.__file = file
    for (const line of fs.readFileSync(file, 'utf8').split('\n')) {
      const match = line.match(/^\s*([A-Z][A-Z0-9_]+):\s*(\S+)\s*$/)
      if (match) map[match[1]] = match[2]
    }
  } catch {
    /* 没有凭据文件 */
  }
  return map
}

/**
 * 选模型路由：
 *   SLICE1_PROVIDER/SLICE1_MODEL 显式指定 > opencode-go（本机用户 dsh 自己在用的路由）> deepseek-official。
 * 凭据优先取 env，其次只读读 ~/.dsh/.credentials.yaml。
 * opencode-go 需要给独立 profile 预置 llm-pi-ai 的 provider patch（base 里该插件默认是 dormant 的）。
 */
function resolveModelRoute(fileCreds) {
  const explicitProvider = (process.env.SLICE1_PROVIDER || '').trim()
  const explicitModel = (process.env.SLICE1_MODEL || '').trim()
  const pick = (name) => (process.env[name] && process.env[name].trim()) || fileCreds[name] || null
  const describe = (name) => (process.env[name] ? `env ${name}` : `${fileCreds.__file ?? '~/.dsh/.credentials.yaml'} 的 ${name}（只读）`)
  const opencodeKey = pick('OPENCODE_GO_API_KEY')
  const deepseekKey = pick('DEEPSEEK_API_KEY')
  const make = (provider, defaultModel, keyEnv, key, patch = false) => ({
    provider,
    model: explicitModel || defaultModel,
    keyEnv,
    key,
    patch,
    source: key ? describe(keyEnv) : '<缺失>',
  })
  const routes = {
    'opencode-go': () => make('opencode-go', 'deepseek-v4.1-flash', 'OPENCODE_GO_API_KEY', opencodeKey, true),
    'deepseek-official': () => make('deepseek-official', 'deepseek-v4-flash', 'DEEPSEEK_API_KEY', deepseekKey, false),
  }
  if (explicitProvider) {
    if (!routes[explicitProvider]) return null
    return routes[explicitProvider]()
  }
  if (opencodeKey) return routes['opencode-go']()
  if (deepseekKey) return routes['deepseek-official']()
  return null
}

// ---------------------------------------------------------------------------
// 诊断 / 清理
// ---------------------------------------------------------------------------

function tail(file, lines = 25) {
  try {
    const text = fs.readFileSync(file, 'utf8').trimEnd().split('\n')
    return text.slice(-lines).join('\n')
  } catch {
    return `<没有 ${file}>`
  }
}

function printDiagnostics(roomId = null) {
  log('\n[diag] ---------- 诊断 ----------')
  try {
    const agents = readAgents()
    log(`[diag] agents: ${JSON.stringify(agents.agents)}`)
  } catch (error) {
    log(`[diag] agents 读取失败：${error.message}`)
  }
  try {
    const events = runCli(['events', '--limit', '80', '--json'])
    for (const event of events.events.slice(-40)) {
      log(`[diag] event ${new Date(event.ts).toISOString()} ${event.type} agent=${event.agent ?? '-'} data=${JSON.stringify(event.data)}`)
    }
  } catch (error) {
    log(`[diag] events 读取失败：${error.message}`)
  }
  if (roomId) {
    try {
      const roomLog = readLog(roomId)
      log(`[diag] room ${roomId}: ${JSON.stringify(roomLog.messages)}`)
    } catch (error) {
      log(`[diag] log 读取失败：${error.message}`)
    }
  }
  const logsDir = path.join(AG_HOME, 'logs')
  let files = []
  try {
    files = fs.readdirSync(logsDir)
  } catch {
    /* ignore */
  }
  for (const file of files) {
    log(`[diag] ---- ${file} 末尾 ----`)
    log(tail(path.join(logsDir, file)))
  }
  log('[diag] ----------------------------\n')
}

async function cleanup() {
  if (cleaned) return
  cleaned = true
  // 先记下 agent 进程（Host / stub），再停 hub
  let agentPids = []
  try {
    const agents = readAgents()
    agentPids = agents.agents.map((agent) => agent.pid).filter(Boolean)
  } catch {
    /* hub 已经不在了 */
  }
  for (const pid of agentPids) {
    try {
      process.kill(pid, 'SIGTERM')
    } catch {
      /* already gone */
    }
  }
  try {
    runCli(['down', '--json'], { timeout: 15_000 })
  } catch {
    /* ignore */
  }
  // 双保险：杀掉本 smoke 的 hub pid
  try {
    const pidFile = path.join(AG_HOME, 'hub.pid')
    const pid = Number(fs.readFileSync(pidFile, 'utf8').trim())
    if (pid) process.kill(pid, 'SIGKILL')
  } catch {
    /* ignore */
  }
  await sleep(200)
  if (KEEP) {
    log(`\n[keep] 临时环境保留在：${AG_HOME}`)
  } else {
    try {
      fs.rmSync(AG_HOME, { recursive: true, force: true })
    } catch {
      /* ignore */
    }
  }
}

function blocked(reason, roomId = null) {
  log(`\n[BLOCKED] ${reason}`)
  log('[BLOCKED] 这不是「通过」：环境不满足真实竖切条件，需要先解决上面的问题。')
  printDiagnostics(roomId)
  void cleanup().finally(() => process.exit(2))
}

function finishFailure(reason, roomId = null) {
  log(`\n[FAIL] ${reason}`)
  printDiagnostics(roomId)
  void cleanup().finally(() => process.exit(1))
}

// ---------------------------------------------------------------------------
// 主流程
// ---------------------------------------------------------------------------

async function main() {
  log(`[slice1-smoke] mode=${MODE} node=${process.version} root=${ROOT}`)
  log(`[slice1-smoke] AG_HOME=${AG_HOME}`)

  // ---- 0. 预检 ---------------------------------------------------------
  let route = null
  let profilePatchFile = null
  if (MODE === 'real') {
    if (!fs.existsSync(DRIVER_LAUNCH)) {
      blocked(`driver 还没落地：找不到 ${DRIVER_LAUNCH}；等 driver 实现后用 --real 跑（或用 --stub 先验证 hub 侧）`)
      return
    }
    const dsh = findDshBinary()
    if (!dsh) {
      blocked('PATH 里找不到 dsh（真实竖切需要 DSH Host）；装好 dsh 或设置 DSH_BIN 后重跑')
      return
    }
    log(`[slice1-smoke] dsh=${dsh}`)
    const fileCreds = readCredentialsMap()
    route = resolveModelRoute(fileCreds)
    if (!route) {
      blocked(
        '没有可用的模型路由/凭据：需要 OPENCODE_GO_API_KEY 或 DEEPSEEK_API_KEY（env 或 ~/.dsh/.credentials.yaml 只读），或用 SLICE1_PROVIDER/SLICE1_MODEL 显式指定一条路由',
      )
      return
    }
    if (!route.key) {
      blocked(`模型路由 ${route.provider}/${route.model} 需要 ${route.keyEnv}，但 env 与 ~/.dsh/.credentials.yaml 里都没有`)
      return
    }
    // 只把这个 key 放进 launch 的 env（launch 只透传、不落盘）
    ENV[route.keyEnv] = route.key
    if (route.patch) {
      profilePatchFile = path.join(AG_HOME, 'dsh-profile-patch.yml')
      fs.writeFileSync(profilePatchFile, OPENCODE_PATCH, { mode: 0o600 })
    }
    log(`[slice1-smoke] 模型路由：${route.provider} / ${route.model}（凭据：${route.source}）`)
    if (route.patch) log(`[slice1-smoke] 已准备独立 profile 的 llm-pi-ai patch：${profilePatchFile}`)
  }

  // 用户 ~/.dsh 快照（起 Host 之前）
  const dshBefore = snapshotUserDsh()
  log(`[slice1-smoke] ~/.dsh 快照：${dshBefore.count} 个文件 hash=${dshBefore.hash}`)

  let roomId = null
  let workRoomId = null
  let joinRoomId = null
  try {
    // ---- 1. 起 hub ---------------------------------------------------
    step('1. 起 hub（unix socket）')
    const up = runCli(['up', '--json'], { timeout: 30_000 })
    check('hub 已启动并监听 socket', up.ok && fs.existsSync(SOCKET), `pid=${up.pid} socket=${SOCKET}`)

    // ---- 2. 起两个 agent（leader A / niuma B） ------------------------
    step('2. 起 leader A 与 niuma B（各自独立 DSH_HOME + agent 目录）')
    const agentBaseArgs = ['agent', 'add', '--json']
    if (MODE === 'stub') agentBaseArgs.push('--stub')
    if (MODE === 'real') {
      agentBaseArgs.push('--provider', route.provider, '--model', route.model)
      if (profilePatchFile) agentBaseArgs.push('--dsh-profile-patch', profilePatchFile)
    }

    let agentA
    let agentB
    try {
      agentA = runCli([...agentBaseArgs, '--role', 'leader', '--name', 'A'], { timeout: MODE === 'real' ? 200_000 : 40_000 })
      agentB = runCli([...agentBaseArgs, '--role', 'niuma', '--name', 'B'], { timeout: MODE === 'real' ? 200_000 : 40_000 })
    } catch (error) {
      blocked(`agent 起不来：${error.message.split('\n')[0]}`, roomId)
      return
    }
    check('agent A ready', agentA.ok && agentA.agent.ready && agentA.agent.connected, `agentId=${agentA.agent.agentId} sessionId=${agentA.agent.sessionId}`)
    check('agent B ready', agentB.ok && agentB.agent.ready && agentB.agent.connected, `agentId=${agentB.agent.agentId} sessionId=${agentB.agent.sessionId}`)

    // ---- 3. 建会议房间 r1，成员 A、B ---------------------------------
    step('3. 建会议房间 r1（成员 A、B），验证房间层对话')
    const created = runCli(['room', 'create', '--kind', 'meeting', '--title', 'Slice1 验收例会', '--members', 'A,B', '--json'])
    roomId = created.room?.id
    const memberNames = (created.members ?? []).map((member) => member.displayName)
    check(
      '会议房间创建成功（meeting · open）',
      Boolean(roomId) && created.room.kind === 'meeting' && created.room.status === 'open',
      `room=${roomId} title=${created.room?.title}`,
    )
    check('成员 = boss / A / B', JSON.stringify(memberNames) === JSON.stringify(['boss', 'A', 'B']), memberNames.join(','))

    const subscribed = await waitFor(
      () => {
        const agents = readAgents()
        const a = findAgent(agents, 'A')
        const b = findAgent(agents, 'B')
        if (a?.subscribedRoomId === roomId && b?.subscribedRoomId === roomId) return { a, b }
        return null
      },
      { timeoutMs: 30_000, label: 'A/B 自动订阅会议房间' },
    )
    check('A/B 已订阅会议房间 r1（connector 可投递）', Boolean(subscribed), `A=${subscribed.a.subscribedRoomId} B=${subscribed.b.subscribedRoomId}`)

    const agentsBefore = readAgents()
    const aBefore = findAgent(agentsBefore, 'A')
    const bBefore = findAgent(agentsBefore, 'B')
    check(
      '两个 agent 状态 idle、turn 数从 0 开始',
      aBefore.status === 'idle' && bBefore.status === 'idle' && aBefore.turnsStarted === 0 && bBefore.turnsStarted === 0,
      `A turns=${aBefore.turnsStarted} B turns=${bBefore.turnsStarted}`,
    )

    // ---- 4. boss 房间层发言 @A ---------------------------------------
    step('4. boss 在会议房间房间层发言：@A 用一句话介绍你自己')
    const bossMessage = runCli(['say', '--room', roomId, '--text', '@A 用一句话介绍你自己', '--mentions', 'A', '--json'])
    const meetingRootId = bossMessage.message?.id
    check(
      'boss 发言落在会议房间层 #1',
      bossMessage.message?.seq === 1 && bossMessage.message?.threadRootId === null && bossMessage.message?.mentions?.[0] === 'A',
      `messageId=${meetingRootId} seq=${bossMessage.message?.seq} threadRootId=${bossMessage.message?.threadRootId}`,
    )

    // ---- 5. A 被叫醒 → room_say 回复 ---------------------------------
    step('5. 等 A 被 connector 投递并回复（room_say → 消息落库）')
    let logAfterA = null
    try {
      logAfterA = await waitFor(
        () => {
          const roomLog = readLog(roomId)
          const reply = roomLog.messages.find((message) => message.author === 'A')
          if (reply) return roomLog
          if (MODE === 'real') {
            const aNow = findAgent(readAgents(), 'A')
            if (aNow && aNow.turnsStarted > 0 && aNow.status === 'idle' && aNow.lastTurnReason === 'error') {
              const events = runCli(['events', '--agent', 'A', '--type', 'agent.turn', '--json']).events
              throw new FatalWaitError('A 的模型回合报错（turn.finished reason=error），不是 hub 链路问题', JSON.stringify(events.slice(-3)))
            }
          }
          return null
        },
        { timeoutMs: STEP_TIMEOUT_MS, label: 'A 的房间层回复', intervalMs: 750 },
      )
    } catch (error) {
      if (error && error.fatal) {
        blocked(`${error.message}。${error.detail ?? ''}（看 diag 里 A 的 host 日志：凭据/模型路由/额度/嵌套沙箱）`, roomId)
        return
      }
      const aNow = findAgent(readAgents(), 'A')
      if (MODE === 'real' && aNow && aNow.deliveries === 0) {
        finishFailure('A 没有收到任何投递（connector/deliver 链路问题）', roomId)
        return
      }
      finishFailure(`A 在 ${Math.round(STEP_TIMEOUT_MS / 1000)}s 内没有回复：${error.message}`, roomId)
      return
    }
    const aReply = logAfterA.messages.find((message) => message.author === 'A')
    check(
      'A 的回复已落库（会议房间层）',
      Boolean(aReply) && aReply.threadRootId === null && String(aReply.text).trim().length > 0,
      `#${aReply?.seq} ${String(aReply?.text ?? '').replace(/\n/g, ' ').slice(0, 70)}`,
    )

    // ---- 5b. 会议房间禁止建线程 --------------------------------------
    step('5b. 会议房间禁止建线程（threadRootId 非空应被拒）')
    const meetingThreadAttempt = runCliExpectError(
      ['say', '--room', roomId, '--thread', meetingRootId, '--text', '@B 你也说一句', '--mentions', 'B', '--json'],
      'THREADS_NOT_ALLOWED',
    )
    check(
      '会议房间开线程被拒（THREADS_NOT_ALLOWED）',
      meetingThreadAttempt.ok && meetingThreadAttempt.code === 'THREADS_NOT_ALLOWED',
      meetingThreadAttempt.code ? `code=${meetingThreadAttempt.code} message=${String(meetingThreadAttempt.message).slice(0, 60)}` : meetingThreadAttempt.message,
    )
    const logAfterReject = readLog(roomId)
    check(
      '被拒后会议房间仍没有线程/没有新增消息',
      logAfterReject.messages.length === logAfterA.messages.length && !logAfterReject.messages.some((message) => message.thread),
      `messages ${logAfterA.messages.length} → ${logAfterReject.messages.length}`,
    )

    const quietMeeting = await waitForQuiet(roomId, { quietMs: MODE === 'real' ? 3_000 : 1_000, capMs: MODE === 'real' ? 120_000 : 20_000 })
    check(
      '会议房间房间层 seq 连续（1..N）',
      seqsContiguous(quietMeeting.log.messages.map((message) => message.seq)),
      `seqs=[${quietMeeting.log.messages.map((message) => message.seq).join(',')}]`,
    )

    // ---- 6. 建工作房间 r2：线程只在工作房间 --------------------------
    step('6. 建工作房间 r2（成员 A、B），A/B 切订阅')
    const workCreated = runCli(['room', 'create', '--kind', 'work', '--title', 'Slice1 工作房间', '--members', 'A,B', '--json'])
    workRoomId = workCreated.room?.id
    check(
      '工作房间创建成功（work · open）',
      Boolean(workRoomId) && workCreated.room.kind === 'work' && workCreated.room.status === 'open',
      `room=${workRoomId}`,
    )
    const switched = await waitFor(
      () => {
        const agents = readAgents()
        const a = findAgent(agents, 'A')
        const b = findAgent(agents, 'B')
        if (a?.subscribedRoomId === workRoomId && b?.subscribedRoomId === workRoomId) return { a, b }
        return null
      },
      { timeoutMs: 30_000, label: 'A/B 切订阅到工作房间' },
    )
    check('A/B 已切订阅到工作房间 r2', Boolean(switched), `A=${switched.a.subscribedRoomId} B=${switched.b.subscribedRoomId}`)

    // ---- 7. 工作房间房间层根消息 -------------------------------------
    step('7. boss 在工作房间房间层发言（线程根）：@B 用一句话介绍你自己')
    const workRoot = runCli(['say', '--room', workRoomId, '--text', '@B 用一句话介绍你自己', '--mentions', 'B', '--json'])
    const workRootId = workRoot.message?.id
    check(
      '工作房间根消息在房间层 #1（mentions=B）',
      workRoot.message?.seq === 1 && workRoot.message?.threadRootId === null && workRoot.message?.mentions?.[0] === 'B',
      `messageId=${workRootId} seq=${workRoot.message?.seq}`,
    )

    step('7b. 等工作房间安静，记录线程步骤前的基准（A/B 回合数、房间水位）')
    const quietWork = await waitForQuiet(workRoomId, { quietMs: MODE === 'real' ? 4_000 : 1_200, capMs: MODE === 'real' ? 150_000 : 20_000 })
    if (!quietWork.quiet) warn('工作房间等待安静超时（仍有 agent 在跑或消息在增加）')
    const marker = Date.now()
    const aBaseline = findAgent(quietWork.agents, 'A')
    const bBaseline = findAgent(quietWork.agents, 'B')
    const workRoomCountBeforeThread = quietWork.log.messages.length
    check(
      '工作房间房间层 seq 连续',
      seqsContiguous(quietWork.log.messages.map((message) => message.seq)),
      `seqs=[${quietWork.log.messages.map((message) => message.seq).join(',')}]`,
    )
    log(`     基准：A turns=${aBaseline.turnsStarted} unread=${aBaseline.unread}；B turns=${bBaseline.turnsStarted}；工作房间消息=${workRoomCountBeforeThread}`)

    // ---- 8. boss 在根消息下开线程 @B：只叫醒 B -----------------------
    step(`8. boss 在工作房间根消息（${workRootId}）下开线程：@B 你也说一句（只有 B 被叫醒）`)
    const threadMessage = runCli(['say', '--room', workRoomId, '--thread', workRootId, '--text', '@B 你也说一句', '--mentions', 'B', '--json'])
    check(
      '线程消息创建成功（rootMessageId 正确、线程内 #1）',
      threadMessage.message?.threadRootId === workRootId && threadMessage.message?.seq === 1 && threadMessage.thread?.rootMessageId === workRootId,
      `threadId=${threadMessage.thread?.id} root=${threadMessage.message?.threadRootId} seq=${threadMessage.message?.seq}`,
    )
    check(
      '线程 followers = 根作者 + 根消息 mentions（含 B、不含 A）',
      Array.isArray(threadMessage.thread?.followerNames) &&
        threadMessage.thread.followerNames.includes('B') &&
        !threadMessage.thread.followerNames.includes('A'),
      `followers=${threadMessage.thread?.followerNames?.join(',')}`,
    )

    let logAfterThread = null
    try {
      logAfterThread = await waitFor(
        () => {
          const roomLog = readLog(workRoomId)
          const entry = roomLog.messages.find((message) => message.id === workRootId)
          const threadReplies = entry?.thread?.messages?.filter((message) => message.author === 'B') ?? []
          if (threadReplies.length > 0) return roomLog
          if (MODE === 'real') {
            const bNow = findAgent(readAgents(), 'B')
            if (bNow && bNow.turnsStarted > 0 && bNow.status === 'idle' && bNow.lastTurnReason === 'error') {
              throw new FatalWaitError('B 的模型回合报错（turn.finished reason=error），不是 hub 链路问题')
            }
          }
          return null
        },
        { timeoutMs: STEP_TIMEOUT_MS, label: 'B 的线程回复', intervalMs: 750 },
      )
    } catch (error) {
      if (error && error.fatal) {
        blocked(`${error.message}。（看 diag 里 B 的 host 日志：凭据/模型路由/额度/嵌套沙箱）`, workRoomId)
        return
      }
      const roomLog = readLog(workRoomId)
      const threadEntry = roomLog.messages.find((message) => message.id === workRootId)
      const threadReplies = threadEntry?.thread?.messages ?? []
      if (threadReplies.length > 0) {
        finishFailure(`B 收到线程消息但回复位置/数量不符合预期：${JSON.stringify(threadReplies.map((message) => message.threadRootId))}`, workRoomId)
        return
      }
      finishFailure(`B 在 ${Math.round(STEP_TIMEOUT_MS / 1000)}s 内没有线程回复：${error.message}`, workRoomId)
      return
    }

    const threadEntry = logAfterThread.messages.find((message) => message.id === workRootId)
    const threadMessages = threadEntry?.thread?.messages ?? []
    const bThreadReply = threadMessages.filter((message) => message.author === 'B').at(-1)
    check('B 的回复在线程里且 threadRootId 正确', Boolean(bThreadReply) && bThreadReply.threadRootId === workRootId,
      `线程 #${bThreadReply?.seq} author=${bThreadReply?.author} threadRootId=${bThreadReply?.threadRootId}`)
    check('线程 seq 连续（1..M）', seqsContiguous(threadMessages.map((message) => message.seq)),
      `thread seqs=[${threadMessages.map((message) => message.seq).join(',')}]`)
    check('线程 rootMessageId 指向工作房间层 #1', threadEntry?.thread?.rootMessageId === workRootId, `root=${threadEntry?.thread?.rootMessageId}`)

    // ---- 8b. 断言线程只叫醒 B：A 无新回合 / 无线程投递 / 无新消息 ----
    step('8b. 断言线程只叫醒 B：A 无新回合、无新消息、无线程投递')
    const quietAfter = await waitForQuiet(workRoomId, { quietMs: MODE === 'real' ? 4_000 : 1_500, capMs: MODE === 'real' ? 120_000 : 20_000 })
    if (!quietAfter.quiet) warn('线程步骤后等待安静超时，A 的回合数快照可能不稳')
    const aAfter = findAgent(quietAfter.agents, 'A')
    const bAfter = findAgent(quietAfter.agents, 'B')

    check('B 在线程步骤产生了新回合（被叫醒）', bAfter.turnsStarted > bBaseline.turnsStarted, `B turns ${bBaseline.turnsStarted} → ${bAfter.turnsStarted}`)
    check('A 在线程步骤没有新回合', aAfter.turnsStarted === aBaseline.turnsStarted, `A turns ${aBaseline.turnsStarted} → ${aAfter.turnsStarted}`)

    const eventsA = runCli(['events', '--agent', 'A', '--type', 'deliver', '--since', String(marker), '--json']).events
    const threadDeliversToA = eventsA.filter((event) => event.data?.scope === 'thread')
    check('A 没有收到任何线程投递', threadDeliversToA.length === 0, `A 在标记后 deliver 次数=${eventsA.length}，其中 thread=${threadDeliversToA.length}`)
    const eventsB = runCli(['events', '--agent', 'B', '--type', 'deliver', '--since', String(marker), '--json']).events
    check('B 收到了线程投递', eventsB.some((event) => event.data?.scope === 'thread'), `B thread deliver=${eventsB.filter((event) => event.data?.scope === 'thread').length}`)

    const newAMessages = roomsMessagesByAuthorAfter(quietAfter.log, 'A', marker)
    check('A 没有新消息', newAMessages.length === 0, `新增 ${newAMessages.length} 条：${JSON.stringify(newAMessages.map((message) => message.text))}`)

    // ---- 9. 最终结构断言 --------------------------------------------
    step('9. 最终结构断言（两个房间的 seq 连续 / 归属正确 / 线程只在工作房间）')
    const finalMeeting = readLog(roomId)
    const finalWork = readLog(workRoomId)
    check('会议房间房间层 seq 连续', seqsContiguous(finalMeeting.messages.map((message) => message.seq)),
      `seqs=[${finalMeeting.messages.map((message) => message.seq).join(',')}]`)
    check('会议房间没有任何线程（收窄后的规则成立）', finalMeeting.messages.every((message) => !message.thread), 'topics=0')
    check('工作房间房间层 seq 连续', seqsContiguous(finalWork.messages.map((message) => message.seq)),
      `seqs=[${finalWork.messages.map((message) => message.seq).join(',')}]`)
    const workThreads = finalWork.messages.filter((message) => message.thread)
    check('工作房间只有一个线程，且根是 boss 的房间层消息', workThreads.length === 1 && workThreads[0].id === workRootId,
      `threads=${workThreads.map((message) => message.id).join(',')}`)
    const finalThread = workThreads[0]?.thread
    check('线程内消息 seq 独立且连续', seqsContiguous((finalThread?.messages ?? []).map((message) => message.seq)),
      `thread seqs=[${(finalThread?.messages ?? []).map((message) => message.seq).join(',')}]`)
    check('线程里每条消息 threadRootId 都指向根消息',
      (finalThread?.messages ?? []).every((message) => message.threadRootId === workRootId),
      `roots=${(finalThread?.messages ?? []).map((message) => message.threadRootId).join(',')}`)
    check('A 的回复仍归属会议房间层', finalMeeting.messages.find((message) => message.id === aReply?.id)?.threadRootId === null, `A seq=${aReply?.seq}`)

    // ---- 10. 动态成员：B 中途进「已有积压」的房间 → 追平唤醒 → 读完回话 ----
    step('10. 动态成员：把 B 中途加进有积压的房间 r3，应被追平唤醒、读完并回话')
    const joinRoom = runCli(['room', 'create', '--kind', 'meeting', '--title', '中途加入房间', '--members', 'A', '--json'])
    joinRoomId = joinRoom.room?.id
    check(
      '中途房间 r3 创建成功（只有 A）',
      Boolean(joinRoomId) && joinRoom.room.kind === 'meeting' && joinRoom.members.map((member) => member.displayName).join(',') === 'boss,A',
      `room=${joinRoomId}`,
    )
    await waitFor(
      () => {
        const a = findAgent(readAgents(), 'A')
        return a?.subscribedRoomId === joinRoomId ? a : null
      },
      { timeoutMs: 30_000, label: 'A 切订阅到中途房间 r3' },
    )

    runCli(['say', '--room', joinRoomId, '--text', '积压消息 1（B 还没进房）', '--json'])
    const backlog2 = runCli(['say', '--room', joinRoomId, '--text', '积压消息 2（B 还没进房）', '--json'])
    check('房间 r3 已有 2 条积压消息（B 还不是成员）', backlog2.message?.seq === 2, `seq=${backlog2.message?.seq}`)

    const joinMarker = Date.now()
    const joined = runCli(['room', 'add-member', '--room', joinRoomId, '--member', 'B', '--json'])
    check('B 中途加入房间 r3（room.add-member）', joined.ok && joined.member?.displayName === 'B', `memberId=${joined.member?.id} agent=${joined.agent?.agentId}`)

    const wakeEvents = await waitFor(
      () => {
        const events = runCli(['events', '--agent', 'B', '--type', 'connector.catchup-wake', '--since', String(joinMarker), '--json']).events
        return events.length > 0 ? events : null
      },
      { timeoutMs: 30_000, label: 'B 的追平唤醒事件' },
    )
    const wakeEvent = wakeEvents.find((event) => event.data?.roomId === joinRoomId)
    check(
      'B 收到订阅语义的追平唤醒（mode=steer，带未读数）',
      Boolean(wakeEvent) && wakeEvent.data.mode === 'steer' && wakeEvent.data.unread > 0,
      `unread=${wakeEvent?.data?.unread} latest=${wakeEvent?.data?.latest} source=${wakeEvent?.data?.source}`,
    )

    const logAfterJoin = await waitFor(
      () => {
        const roomLog = readLog(joinRoomId)
        const reply = roomLog.messages.find((message) => message.author === 'B')
        return reply ? roomLog : null
      },
      { timeoutMs: STEP_TIMEOUT_MS, label: 'B 被唤醒后读完并回话', intervalMs: 750 },
    )
    const bJoinReply = logAfterJoin.messages.find((message) => message.author === 'B')
    check(
      'B 被唤醒后读完并回话（房间层）',
      Boolean(bJoinReply) && bJoinReply.threadRootId === null && String(bJoinReply.text).trim().length > 0,
      `#${bJoinReply?.seq} ${String(bJoinReply?.text ?? '').replace(/\n/g, ' ').slice(0, 60)}`,
    )

    const quietJoin = await waitForQuiet(joinRoomId, { quietMs: MODE === 'real' ? 4_000 : 1_500, capMs: MODE === 'real' ? 150_000 : 20_000 })
    const joinLog = quietJoin.log
    const joinStatus = runCli(['status', '--json'])
    const bJoin = findAgent(joinStatus, 'B')
    const joinConnector = joinStatus.connectors?.find((connector) => connector.agentId === bJoin?.agentId && connector.roomId === joinRoomId)
    check(
      'B 追平：unread=0、connector=pushing',
      bJoin?.unread === 0 && joinConnector?.state === 'pushing',
      `unread=${bJoin?.unread} state=${joinConnector?.state} watermark=${JSON.stringify(bJoin?.watermark)}`,
    )
    check('B 追平水位 = 房间最新 seq', bJoin?.watermark?.seq === joinLog.messages.length, `watermark=${bJoin?.watermark?.seq} latest=${joinLog.messages.length}`)

    const afterJoinMarker = Date.now()
    const followMessage = runCli(['say', '--room', joinRoomId, '--text', '新成员已进房，继续', '--json'])
    check('唤醒后房间还能正常发言（seq 续上）', followMessage.message?.seq === joinLog.messages.length + 1, `seq=${followMessage.message?.seq}`)
    await waitFor(
      () => {
        const events = runCli(['events', '--type', 'deliver.sent', '--since', String(afterJoinMarker), '--json']).events
        const toA = events.some((event) => event.data?.roomId === joinRoomId && event.data?.scope === 'room' && event.agent === 'A')
        const toB = events.some((event) => event.data?.roomId === joinRoomId && event.data?.scope === 'room' && event.agent === 'B')
        return toA && toB
      },
      { timeoutMs: 30_000, label: '唤醒后 A/B 都继续收到投递' },
    )
    const logAfterFollow = readLog(joinRoomId)
    check(
      '唤醒之后 A/B 都继续收到房间投递（connector 已恢复），且 r3 seq 连续',
      seqsContiguous(logAfterFollow.messages.map((message) => message.seq)),
      `seqs=[${logAfterFollow.messages.map((message) => message.seq).join(',')}]`,
    )
    await waitForQuiet(joinRoomId, { quietMs: MODE === 'real' ? 3_000 : 1_000, capMs: MODE === 'real' ? 120_000 : 20_000 })
    const joinCount = readLog(joinRoomId).messages.length

    // ---- 11. kill hub → 重启 → 数据全在 + 能继续投递 -----------------
    step('11. kill hub（SIGKILL）→ 重启 → 断言房间/消息/线程/水位/agent 注册全在，且能继续投递')
    const beforeStatus = runCli(['status', '--json'])
    check(
      'hub 已用 SQLite(WAL) 落库',
      Boolean(beforeStatus.database) && beforeStatus.database.journalMode === 'wal',
      `db=${beforeStatus.database?.file} mode=${beforeStatus.database?.journalMode} messages=${beforeStatus.database?.messages}`,
    )
    const snapshots = {
      pid: beforeStatus.pid,
      stats: beforeStatus.database,
      agents: readAgents(),
      meeting: readLog(roomId),
      work: readLog(workRoomId),
      join: readLog(joinRoomId),
      joinCount,
    }
    const readyBefore = snapshots.agents.agents.filter((agent) => agent.name === 'A' || agent.name === 'B')
    const hubPid = beforeStatus.pid
    killHub(hubPid)
    check('hub 进程已被 SIGKILL（不是优雅退出）', await waitHubGone(hubPid, 10_000), `pid=${hubPid}`)

    const restarted = runCli(['up', '--json'], { timeout: 40_000 })
    check('hub 从 SQLite 重启成功（新 pid）', restarted.ok && fs.existsSync(SOCKET) && restarted.pid !== hubPid, `old=${hubPid} new=${restarted.pid}`)

    const afterStatus = runCli(['status', '--json'])
    const statsBefore = snapshots.stats ?? {}
    const statsAfter = afterStatus.database ?? {}
    check(
      '数据库统计重启前后一致（房间/成员/消息/agent）',
      statsBefore.rooms === statsAfter.rooms &&
        statsBefore.members === statsAfter.members &&
        statsBefore.messages === statsAfter.messages &&
        statsBefore.agents === statsAfter.agents,
      `before rooms=${statsBefore.rooms} members=${statsBefore.members} messages=${statsBefore.messages} agents=${statsBefore.agents} / after rooms=${statsAfter.rooms} members=${statsAfter.members} messages=${statsAfter.messages} agents=${statsAfter.agents}`,
    )

    const reconnected = await waitFor(
      () => {
        const agents = readAgents()
        const a = findAgent(agents, 'A')
        const b = findAgent(agents, 'B')
        if (a?.ready && b?.ready && a.connected && b.connected && a.subscribedRoomId === joinRoomId && b.subscribedRoomId === joinRoomId) {
          return { a, b, agents }
        }
        return null
      },
      { timeoutMs: MODE === 'real' ? 120_000 : 30_000, intervalMs: 500, label: '重启后两个 agent 重连 ready' },
    )
    check('两个 agent 自动重连并 ready（driver 重连 + 订阅恢复）', Boolean(reconnected), `A=${reconnected.a.status} B=${reconnected.b.status}`)

    const afterAgents = reconnected.agents.agents.filter((agent) => agent.name === 'A' || agent.name === 'B')
    const registrationMatches = readyBefore.every((before) => {
      const after = afterAgents.find((agent) => agent.name === before.name)
      return after && after.agentId === before.agentId && after.sessionId === before.sessionId && after.role === before.role
    })
    check('agent 注册（agentId/sessionId/role）重启前后一致', registrationMatches,
      afterAgents.map((agent) => `${agent.name}:${agent.agentId}/${agent.sessionId}`).join(' '))

    const meetingAfter = readLog(roomId)
    const workAfter = readLog(workRoomId)
    const joinAfter = readLog(joinRoomId)
    check('会议房间数据重启前后完全一致（消息/seq/无线程）', JSON.stringify(snapshots.meeting) === JSON.stringify(meetingAfter), `messages=${meetingAfter.messages.length}`)
    check('工作房间数据重启前后完全一致（含线程/followers）', JSON.stringify(snapshots.work) === JSON.stringify(workAfter), `messages=${workAfter.messages.length}`)
    check('中途加入房间数据重启前后完全一致（含 B 的唤醒回话）', JSON.stringify(snapshots.join) === JSON.stringify(joinAfter), `messages=${joinAfter.messages.length}`)

    const watermarksBefore = readyBefore.map((agent) => `${agent.name}:${agent.watermark?.seq}/${agent.watermark?.latestSeq}:unread=${agent.unread}`).join(' ')
    const watermarksAfter = afterAgents.map((agent) => `${agent.name}:${agent.watermark?.seq}/${agent.watermark?.latestSeq}:unread=${agent.unread}`).join(' ')
    check('agent 水位/未读重启前后一致', watermarksBefore === watermarksAfter, `${watermarksBefore} → ${watermarksAfter}`)

    // 继续投递：boss 在工作房间 @A，A 应被叫醒并回复（seq 从重启前续上）
    const continueMessage = runCli(['say', '--room', joinRoomId, '--text', '@A 重启后再回一句', '--mentions', 'A', '--json'])
    check('重启后可以继续写入，seq 续上', continueMessage.message?.seq === snapshots.joinCount + 1,
      `seq=${continueMessage.message?.seq}（重启前 ${snapshots.joinCount} 条）`)

    let logAfterRestartReply = null
    try {
      logAfterRestartReply = await waitFor(
        () => {
          const roomLog = readLog(joinRoomId)
          const reply = roomLog.messages.find((message) => message.author === 'A' && message.seq > snapshots.joinCount)
          if (reply) return roomLog
          if (MODE === 'real') {
            const aNow = findAgent(readAgents(), 'A')
            if (aNow && aNow.status === 'idle' && aNow.lastTurnReason === 'error') {
              throw new FatalWaitError('重启后 A 的模型回合报错（turn.finished reason=error）')
            }
          }
          return null
        },
        { timeoutMs: STEP_TIMEOUT_MS, label: '重启后 A 继续被叫醒并回复', intervalMs: 750 },
      )
    } catch (error) {
      if (error && error.fatal) {
        blocked(`${error.message}（重启后凭据/模型路由问题）`, joinRoomId)
        return
      }
      finishFailure(`重启后 A 在 ${Math.round(STEP_TIMEOUT_MS / 1000)}s 内没有回复（connector 续投失败）：${error.message}`, joinRoomId)
      return
    }
    const continuedReply = logAfterRestartReply.messages.find((message) => message.author === 'A' && message.seq > snapshots.joinCount)
    check('重启后 connector 继续投递：A 被叫醒并回复', Boolean(continuedReply),
      `A #${continuedReply?.seq} ${String(continuedReply?.text ?? '').replace(/\n/g, ' ').slice(0, 60)}`)
    check('重启后房间层 seq 继续连续（中途加入的房间 r3）',
      seqsContiguous(logAfterRestartReply.messages.map((message) => message.seq)),
      `seqs=[${logAfterRestartReply.messages.map((message) => message.seq).join(',')}]`)

    // ---- 12. 用户 ~/.dsh 未被修改 -----------------------------------
    step('12. 断言用户 ~/.dsh 未被修改')
    const dshAfter = snapshotUserDsh()
    check('~/.dsh 文件快照与启动前一致', dshAfter.hash === dshBefore.hash && dshAfter.count === dshBefore.count,
      `before ${dshBefore.count}/${dshBefore.hash} → after ${dshAfter.count}/${dshAfter.hash}`)
    check('~/.dsh 里没有新建 driver profile', !fs.existsSync(path.join(USER_DSH, 'profiles', 'ag')), `profiles/ag exists=${fs.existsSync(path.join(USER_DSH, 'profiles', 'ag'))}`)
    const driverProfiles = profilesContainDriver()
    check('~/.dsh 的 profiles 里没有 driver bundle', driverProfiles.length === 0, `命中=${driverProfiles.join(',') || '无'}`)

    // ---- 汇总 --------------------------------------------------------
    const failed = checks.filter((item) => !item.ok)
    log(`\n[slice1-smoke] RESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'}（${checks.length - failed.length}/${checks.length} checks，mode=${MODE}）`)
    if (failed.length > 0) {
      for (const item of failed) log(`  FAIL ${item.name}${item.detail ? ` :: ${item.detail}` : ''}`)
      printDiagnostics(joinRoomId ?? workRoomId ?? roomId)
      await cleanup()
      process.exit(1)
    }
    await cleanup()
    process.exit(0)
  } catch (error) {
    if (error?.fatal) {
      blocked(`${error.message}。${error.detail ?? ''}`, roomId)
      return
    }
    log(`\n[FAIL] 未预期错误：${error?.stack ?? error}`)
    printDiagnostics(joinRoomId ?? workRoomId ?? roomId)
    void cleanup().finally(() => process.exit(1))
  }
}

/** CLI 预期失败：返回 {ok, code, message}；--json 时从 stderr 的 JSON 取 error.code。 */
function runCliExpectError(cliArgs, expectedCode) {
  const result = spawnSync(process.execPath, [CLI, ...cliArgs], {
    env: ENV,
    encoding: 'utf8',
    timeout: 60_000,
    maxBuffer: 16 * 1024 * 1024,
  })
  const stderr = (result.stderr ?? '').trim()
  if (result.status === 0) {
    return { ok: false, code: null, message: `命令竟然成功了：ag ${cliArgs.join(' ')}` }
  }
  for (const line of stderr.split('\n').reverse()) {
    const trimmed = line.trim()
    if (!trimmed.startsWith('{')) continue
    try {
      const parsed = JSON.parse(trimmed)
      const code = parsed?.error?.code ?? parsed?.code ?? null
      const message = parsed?.error?.message ?? parsed?.message ?? ''
      return { ok: code === expectedCode, code, message }
    } catch {
      /* 继续找 */
    }
  }
  return { ok: false, code: null, message: stderr }
}

/** 直接 SIGKILL hub（不做优雅关闭），模拟崩溃。 */
function killHub(pid) {
  try {
    process.kill(pid, 'SIGKILL')
  } catch (error) {
    if (error.code !== 'ESRCH') throw error
  }
}

/** 等进程真正消失；返回是否消失。 */
async function waitHubGone(pid, timeoutMs) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      process.kill(pid, 0)
    } catch {
      return true
    }
    await sleep(100)
  }
  return false
}

/** 等所有 agent idle 且消息/回合数在一个窗口内不再变化。 */
async function waitForQuiet(roomId, { quietMs, capMs }) {
  const start = Date.now()
  let lastSignature = ''
  let lastChangeAt = Date.now()
  let snapshot = { log: readLog(roomId), agents: readAgents(), quiet: false }
  while (Date.now() - start < capMs) {
    snapshot = { log: readLog(roomId), agents: readAgents(), quiet: false }
    const signature = JSON.stringify({
      messages: snapshot.log.messages.map((message) => [message.id, message.seq, message.thread?.messages?.length ?? 0]),
      agents: snapshot.agents.agents.map((agent) => [agent.name, agent.status, agent.turnsStarted, agent.deliveries]),
    })
    if (signature !== lastSignature) {
      lastSignature = signature
      lastChangeAt = Date.now()
    }
    const busy = snapshot.agents.agents.some((agent) => agent.status === 'running')
    if (!busy && Date.now() - lastChangeAt >= quietMs) {
      snapshot.quiet = true
      return snapshot
    }
    await sleep(250)
  }
  return snapshot
}

/** 标记之后某作者在房间层/线程里新增的消息。 */
function roomsMessagesByAuthorAfter(roomLog, author, markerTs) {
  const found = []
  for (const message of roomLog.messages) {
    if (message.author === author && message.ts > markerTs) found.push(message)
    for (const threadMessage of message.thread?.messages ?? []) {
      if (threadMessage.author === author && threadMessage.ts > markerTs) found.push(threadMessage)
    }
  }
  return found
}

main().then(
  () => {
    /* main 自己 exit */
  },
  (error) => {
    console.error(`[slice1-smoke] 未捕获错误：${error?.stack ?? error}`)
    void cleanup().finally(() => process.exit(1))
  },
)
