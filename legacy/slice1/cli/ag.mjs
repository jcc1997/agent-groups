#!/usr/bin/env node
/**
 * cli/ag.mjs — Agent Groups slice-1 boss 命令行。
 *
 *   ag up            起 hub（默认守护；--foreground 前台）
 *   ag down          停 hub
 *   ag status        hub / 房间 / agent 状态
 *   ag agent add --role leader|niuma --name <名字>   建 agent 目录并拉起 Host（--stub 用假 agent 自测）
 *   ag agent start --name <名字>                     用注册表里的 sessionId 重新拉起已有 agent
 *   ag agents        列出 agent
 *   ag room create --kind meeting|work --title <标题> --members A,B
 *   ag room close --room <id>
 *   ag rooms         列出房间
 *   ag say --room <id> --text <文本> [--mentions a,b] [--thread <rootMessageId>]
 *   ag log --room <id> [--json]
 *   ag events [--agent A] [--type deliver] [--since <ms>] [--limit N]
 *   ag ping
 *
 * 依赖：Node 18+，无第三方依赖。hub 走 unix socket JSONL（见 hub/INTEGRATION.md）。
 */

import net from 'node:net'
import fs from 'node:fs'
import path from 'node:path'
import os from 'node:os'
import { spawn, spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const CLI_FILE = fileURLToPath(import.meta.url)
const REPO_ROOT = path.resolve(path.dirname(CLI_FILE), '..')
const HUB_SERVER = path.join(REPO_ROOT, 'hub', 'server.mjs')
const STUB_DRIVER = path.join(REPO_ROOT, 'hub', 'dev-stub-driver.mjs')
const DRIVER_LAUNCH = process.env.AG_DRIVER_LAUNCH
  ? path.resolve(process.env.AG_DRIVER_LAUNCH)
  : path.join(REPO_ROOT, 'driver', 'launch.mjs')

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

// ---------------------------------------------------------------------------
// hub 进程必须用支持 node:sqlite 的 Node（≥ 22.5）：默认 PATH 上的 node 可能是 v20。
// ---------------------------------------------------------------------------

let cachedSqliteNode = null

function nodeSupportsSqlite(bin) {
  if (!bin) return false
  try {
    const result = spawnSync(bin, ['-e', 'require("node:sqlite")'], { stdio: 'ignore', timeout: 8_000 })
    return result.status === 0
  } catch {
    return false
  }
}

function sqliteNodeCandidates() {
  const candidates = []
  if (process.env.AG_NODE_BIN) candidates.push(path.resolve(process.env.AG_NODE_BIN))
  if (process.env.DSH_NODE_EXECUTABLE) candidates.push(path.resolve(process.env.DSH_NODE_EXECUTABLE))
  candidates.push(process.execPath)
  // fnm 安装的 Node 24（本机 PATH 上默认是 v20，没有 node:sqlite）
  const fnmRoot = path.join(os.homedir(), '.local', 'share', 'fnm', 'node-versions')
  try {
    const versions = fs
      .readdirSync(fnmRoot)
      .filter((name) => /^v(2[2-9]|[3-9]\d)\./.test(name))
      .sort()
      .reverse()
    for (const version of versions) candidates.push(path.join(fnmRoot, version, 'installation', 'bin', 'node'))
  } catch {
    /* 没装 fnm */
  }
  candidates.push('/opt/homebrew/bin/node', '/usr/local/bin/node')
  return candidates
}

/** 解析能跑 hub 的 Node（必须支持 node:sqlite）；找不到时给明确报错。 */
function resolveSqliteNode() {
  if (cachedSqliteNode) return cachedSqliteNode
  for (const candidate of sqliteNodeCandidates()) {
    if (candidate && fs.existsSync(candidate) && nodeSupportsSqlite(candidate)) {
      cachedSqliteNode = candidate
      return candidate
    }
  }
  throw new CliError(
    'NO_SQLITE_NODE',
    `hub 需要 SQLite 持久化（node:sqlite，Node ≥ 22.5），但没找到支持的 Node。当前 node=${process.version}（${process.execPath}）`,
    {
      hint:
        '设置 AG_NODE_BIN=/path/to/node24（或用 fnm 装 Node 24 / 设置 DSH_NODE_EXECUTABLE）后重跑；' +
        '本机可用：$HOME/.local/share/fnm/node-versions/v24.14.0/installation/bin/node',
      exitCode: 2,
    },
  )
}

// ---------------------------------------------------------------------------
// 参数 / 输出
// ---------------------------------------------------------------------------

function parseArgv(argv) {
  const flags = {}
  const positionals = []
  const setFlag = (key, value) => {
    flags[key] = value
    // 同时提供 camelCase 别名：--credentials-file / --session-id / --stub-delay 等
    if (key.includes('-')) {
      flags[key.replace(/-([a-z])/g, (_, char) => char.toUpperCase())] = value
    }
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg.startsWith('--')) {
      const eq = arg.indexOf('=')
      if (eq > 0) {
        setFlag(arg.slice(2, eq), arg.slice(eq + 1))
      } else {
        const key = arg.slice(2)
        const next = argv[i + 1]
        if (next != null && !next.startsWith('--')) {
          setFlag(key, next)
          i += 1
        } else {
          setFlag(key, true)
        }
      }
    } else {
      positionals.push(arg)
    }
  }
  return { flags, positionals }
}

function resolveHome(flags = {}) {
  const home = flags.home || process.env.AG_HOME || path.join(os.homedir(), '.ag')
  return path.resolve(String(home))
}

function resolveSocket(flags = {}, home = null) {
  if (flags.socket) return path.resolve(String(flags.socket))
  if (process.env.AG_HUB_SOCKET) return path.resolve(process.env.AG_HUB_SOCKET)
  return path.join(home ?? resolveHome(flags), 'hub.sock')
}

function readToken(home, socket) {
  const candidates = [path.join(home, 'token')]
  // 支持「socket 在别处」但 token 仍在默认 home 的情况
  if (socket) candidates.push(path.join(path.dirname(socket), 'token'))
  for (const file of candidates) {
    try {
      const token = fs.readFileSync(file, 'utf8').trim()
      if (token) return token
    } catch {
      /* try next */
    }
  }
  return null
}

const COLOR = process.stdout.isTTY && !process.env.NO_COLOR
const paint = (code, text) => (COLOR ? `\u001b[${code}m${text}\u001b[0m` : text)
const dim = (text) => paint('2', text)
const bold = (text) => paint('1', text)
const red = (text) => paint('31', text)
const green = (text) => paint('32', text)
const yellow = (text) => paint('33', text)
const cyan = (text) => paint('36', text)

function printJson(value) {
  process.stdout.write(`${JSON.stringify(value, null, 2)}\n`)
}

class CliError extends Error {
  constructor(code, message, { hint = null, exitCode = 1 } = {}) {
    super(message)
    this.code = code
    this.hint = hint
    this.exitCode = exitCode
  }
}

function failFromResult(result, fallbackCode = 'ERROR') {
  const error = result?.error ?? {}
  return new CliError(error.code ?? fallbackCode, error.message ?? '命令失败', { hint: error.hint ?? null })
}

// ---------------------------------------------------------------------------
// web 模式（driver/launch.mjs --web，ADR-0006）与日志脱敏
// ---------------------------------------------------------------------------

/**
 * 把 launcher 输出里的秘密脱敏后再落盘：
 *   - webToken / token 字段
 *   - URL 里的 ?token=…
 *   - sk-* / oc_sk_* API key
 * launcher 的 ready 事件含明文 webToken，CLI 日志必须脱敏（driver 要求）。
 */
function redactSecrets(text) {
  return String(text)
    .replace(/("webToken"\s*:\s*")[^"]*(")/g, '$1<redacted>$2')
    .replace(/([?&]token=)[A-Za-z0-9._~%+-]+/g, '$1<redacted>')
    .replace(/("token"\s*:\s*")[^"]*(")/g, '$1<redacted>$2')
    .replace(/\b(sk-[A-Za-z0-9]{4})[A-Za-z0-9_-]{6,}/g, '$1...')
    .replace(/\b(oc_sk_[A-Za-z0-9]{4})[A-Za-z0-9_-]{6,}/g, '$1...')
}

/** 读 <agentDir>/ready.json（driver 在 hub 回 ready 后写，0600）。 */
function readReadyInfo(agentDir) {
  try {
    return JSON.parse(fs.readFileSync(path.join(agentDir, 'ready.json'), 'utf8'))
  } catch {
    return null
  }
}

/**
 * web 模式下从 <agentDir>/ready.json 取 web 信息（不读 launcher stdout 日志）。
 * 不返回 webToken：访问凭证已经包含在 webUrl 的 ?token= 里；需要时让用户用 webUrl 换 cookie。
 */
function readWebInfo(agentDir) {
  const ready = readReadyInfo(agentDir)
  if (!ready || ready.web !== true || !ready.webUrl) return null
  return {
    url: ready.webUrl,
    port: ready.webPort ?? null,
    profile: ready.webProfile ?? null,
    portSource: ready.webPortSource ?? null,
  }
}

function wantsWeb(flags) {
  return flags.web === true || process.env.AG_WEB === '1' || process.env.AG_WEB === 'true'
}

// ---------------------------------------------------------------------------
// hub 客户端：一个命令一个新连接，发 cli 帧等 cli_result
// ---------------------------------------------------------------------------

async function callHub(flags, cmd, params = {}, { timeoutMs = 10_000 } = {}) {
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  if (!fs.existsSync(socketPath)) {
    throw new CliError('HUB_OFFLINE', `hub 没在跑：找不到 socket ${socketPath}`, {
      hint: '先 `ag up`（或 `ag up --foreground`）。',
    })
  }
  const token = readToken(home, socketPath)
  if (!token) {
    throw new CliError('NO_TOKEN', `读不到 hub token（${path.join(home, 'token')}）`, {
      hint: '确认 AG_HOME 指向 hub 的 home。',
    })
  }
  return new Promise((resolve, reject) => {
    const socket = net.connect(socketPath)
    socket.setEncoding('utf8')
    let buffer = ''
    let settled = false
    const timer = setTimeout(() => {
      finish(new CliError('TIMEOUT', `等待 hub 响应超时（${timeoutMs}ms，命令 ${cmd}）`))
    }, timeoutMs)
    if (typeof timer.unref === 'function') timer.unref()

    const finish = (error, result) => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      try {
        socket.destroy()
      } catch {
        /* ignore */
      }
      if (error) reject(error)
      else resolve(result)
    }

    socket.on('error', (error) => {
      finish(new CliError('HUB_IO', `连 hub 失败：${error.message}`, { hint: 'hub 可能刚退出；`ag status` 看看。' }))
    })
    socket.on('close', () => {
      if (!settled) finish(new CliError('HUB_CLOSED', 'hub 在应答前断开连接'))
    })
    socket.on('data', (chunk) => {
      buffer += chunk
      let index
      while ((index = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0, index).trim()
        buffer = buffer.slice(index + 1)
        if (!line) continue
        let frame
        try {
          frame = JSON.parse(line)
        } catch {
          continue
        }
        if (frame.type !== 'cli_result' || frame.id !== 1) continue
        if (frame.ok) finish(null, frame.result)
        else finish(failFromResult(frame))
      }
    })
    socket.on('connect', () => {
      socket.write(`${JSON.stringify({ type: 'cli', id: 1, token, cmd, params })}\n`)
    })
  })
}

function hubLogTail(home, lines = 20) {
  try {
    const text = fs.readFileSync(path.join(home, 'logs', 'hub.log'), 'utf8')
    return text.trimEnd().split('\n').slice(-lines).join('\n')
  } catch {
    return '<没有 hub.log>'
  }
}

function fileTail(file, lines = 20) {
  try {
    const text = fs.readFileSync(file, 'utf8')
    return text.trimEnd().split('\n').slice(-lines).join('\n')
  } catch {
    return `<没有 ${file}>`
  }
}

// ---------------------------------------------------------------------------
// ag up / down / status / ping
// ---------------------------------------------------------------------------

async function waitHubReady(flags, timeoutMs) {
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  const deadline = Date.now() + timeoutMs
  let lastError = null
  while (Date.now() < deadline) {
    if (fs.existsSync(socketPath)) {
      try {
        const status = await callHub(flags, 'ping', {}, { timeoutMs: 2_000 })
        if (status?.pong) return { ...status, socket: socketPath, homeDir: home }
      } catch (error) {
        lastError = error
      }
    }
    await sleep(200)
  }
  throw new CliError('HUB_START_FAILED', `hub 在 ${timeoutMs}ms 内没有就绪`, {
    hint: `socket=${socketPath}\n--- hub.log ---\n${hubLogTail(home)}${lastError ? `\nlast error: ${lastError.message}` : ''}`,
  })
}

async function cmdUp(flags) {
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  const foreground = Boolean(flags.foreground || flags.fg)

  // 已经在跑：幂等
  if (fs.existsSync(socketPath)) {
    try {
      const ping = await callHub(flags, 'ping', {}, { timeoutMs: 2_000 })
      if (ping?.pong) {
        if (flags.json) printJson({ ok: true, alreadyRunning: true, pid: ping.pid, socket: socketPath, homeDir: home })
        else process.stdout.write(`${green('hub 已在运行')} pid=${ping.pid} socket=${socketPath} home=${home}\n`)
        return
      }
    } catch {
      // 残留 socket：清掉再起
      try {
        fs.rmSync(socketPath, { force: true })
      } catch {
        /* ignore */
      }
    }
  }

  fs.mkdirSync(path.join(home, 'logs'), { recursive: true, mode: 0o700 })

  const env = { ...process.env, AG_HOME: home, AG_HUB_SOCKET: socketPath }
  const hubNode = resolveSqliteNode()
  const hubArgs = ['--disable-warning=ExperimentalWarning', HUB_SERVER]
  if (foreground) {
    process.stdout.write(`${dim(`[ag] hub 前台运行（node ${hubNode}），Ctrl-C 退出`)}` + '\n')
    const child = spawn(hubNode, hubArgs, { stdio: 'inherit', env })
    const code = await new Promise((resolve) => child.on('exit', (exitCode) => resolve(exitCode ?? 0)))
    process.exitCode = code
    return
  }

  const logFile = path.join(home, 'logs', 'hub.log')
  const logFd = fs.openSync(logFile, 'a')
  const child = spawn(hubNode, hubArgs, {
    detached: true,
    stdio: ['ignore', logFd, logFd],
    env,
  })
  child.unref()
  fs.closeSync(logFd)

  const ping = await waitHubReady(flags, 20_000)
  if (flags.json) {
    printJson({ ok: true, pid: ping.pid, socket: socketPath, homeDir: home, logFile, node: hubNode })
  } else {
    process.stdout.write(
      `${green('hub 已启动')} pid=${ping.pid}\n  socket: ${socketPath}\n  home:   ${home}\n  log:    ${logFile}\n  node:   ${hubNode}\n`,
    )
  }
}

async function cmdDown(flags) {
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  let pid = null
  try {
    const status = await callHub(flags, 'status', {}, { timeoutMs: 2_000 })
    pid = status?.pid ?? null
  } catch {
    /* not running via socket */
  }
  if (!pid) {
    try {
      pid = Number(fs.readFileSync(path.join(home, 'hub.pid'), 'utf8').trim()) || null
    } catch {
      pid = null
    }
  }
  if (!pid) {
    if (fs.existsSync(socketPath)) fs.rmSync(socketPath, { force: true })
    if (flags.json) printJson({ ok: true, alreadyStopped: true })
    else process.stdout.write(`${yellow('hub 没在跑')}\n`)
    return
  }
  try {
    process.kill(pid, 'SIGTERM')
  } catch (error) {
    if (error.code === 'ESRCH') {
      // 进程已经不在了（比如被 SIGKILL 过）：清掉残留文件，按已停止处理。
      for (const file of [socketPath, path.join(home, 'hub.pid')]) {
        try {
          fs.rmSync(file, { force: true })
        } catch {
          /* ignore */
        }
      }
      if (flags.json) printJson({ ok: true, pid, stopped: true, alreadyGone: true })
      else process.stdout.write(`${yellow('hub 进程已经不在了')}（清理残留 socket/pid）\n`)
      return
    }
    throw new CliError('KILL_FAILED', `发 SIGTERM 失败：${error.message}`)
  }
  const deadline = Date.now() + 8_000
  while (Date.now() < deadline) {
    if (!fs.existsSync(socketPath) && !fs.existsSync(path.join(home, 'hub.pid'))) break
    await sleep(100)
  }
  if (fs.existsSync(socketPath)) {
    try {
      process.kill(pid, 'SIGKILL')
    } catch {
      /* ignore */
    }
    try {
      fs.rmSync(socketPath, { force: true })
    } catch {
      /* ignore */
    }
    try {
      fs.rmSync(path.join(home, 'hub.pid'), { force: true })
    } catch {
      /* ignore */
    }
  }
  if (flags.json) printJson({ ok: true, pid, stopped: true })
  else process.stdout.write(`${green('hub 已停')} pid=${pid}\n`)
}

async function cmdStatus(flags) {
  const status = await callHub(flags, 'status')
  if (flags.json) {
    printJson(status)
    return
  }
  process.stdout.write(`${bold('hub')} pid=${status.pid} socket=${status.socket}\n`)
  process.stdout.write(`home=${status.homeDir}  boss=${status.bossName}\n`)
  if (status.database) {
    const db = status.database
    process.stdout.write(
      `db=${db.file ?? '-'} (${db.journalMode ?? '?'}) 房间=${db.rooms} 成员=${db.members} 消息=${db.messages} agent=${db.agents} 事件=${db.events} 未确认通知=${db.undeliveredNotices}\n`,
    )
  }
  process.stdout.write(`${bold('房间')} ${status.rooms.length} 个\n`)
  for (const room of status.rooms) {
    process.stdout.write(`  ${room.id} ${room.kindLabel} ${room.status} ${room.title}（${room.memberCount} 人）\n`)
  }
  process.stdout.write(`${bold('agent')} ${status.agents.length} 个\n`)
  for (const agent of status.agents) {
    process.stdout.write(
      `  ${agent.name.padEnd(8)} ${agent.role.padEnd(7)} ${agent.status.padEnd(8)} ready=${agent.ready} room=${agent.subscribedRoomId ?? '-'} turns=${agent.turnsStarted} deliveries=${agent.deliveries} pid=${agent.pid ?? '-'}\n`,
    )
  }
}

async function cmdPing(flags) {
  const result = await callHub(flags, 'ping')
  if (flags.json) printJson(result)
  else process.stdout.write(`${green('pong')} pid=${result.pid} socket=${result.socket}\n`)
}

// ---------------------------------------------------------------------------
// agent
// ---------------------------------------------------------------------------

function agentLaunchPlan(agent, flags, home, socketPath) {
  const stub = Boolean(flags.stub) || process.env.SLICE1_DRIVER === 'stub'
  const web = wantsWeb(flags)
  const webPortRaw = flags.webPort ?? process.env.AG_WEB_PORT ?? null
  const sessionId = flags.sessionId || agent.sessionId || null
  const credentialsFile = flags.credentialsFile || process.env.AG_CREDENTIALS_FILE || null
  if (stub && web) {
    throw new CliError('WEB_UNSUPPORTED', '--web 只支持真实 driver（stub 假 agent 没有 dsh web UI）', {
      hint: '去掉 --web，或不要用 --stub。',
    })
  }
  if (stub) {
    return {
      mode: 'stub',
      command: process.execPath,
      args: [STUB_DRIVER],
      env: {
        AG_HUB_SOCKET: socketPath,
        AG_AGENT_ID: agent.agentId,
        AG_AGENT_TOKEN: agent.token ?? flags.__token,
        AG_AGENT_NAME: agent.name,
        AG_STUB_LOG: path.join(home, 'logs', `${agent.agentId}.stub.jsonl`),
        AG_STUB_DELAY_MS: String(flags.stubDelay ?? 120),
      },
      waitMs: 20_000,
    }
  }
  if (!fs.existsSync(DRIVER_LAUNCH)) {
    throw new CliError('DRIVER_MISSING', `driver 还没落地：找不到 ${DRIVER_LAUNCH}`, {
      hint: '等 driver 落地，或加 --stub 用 hub/dev-stub-driver.mjs 先自测 hub 侧。',
      exitCode: 3,
    })
  }
  const args = [
    DRIVER_LAUNCH,
    '--agent-id',
    agent.agentId,
    '--agent-name',
    agent.name,
    '--agent-dir',
    agent.agentDir,
    '--hub-socket',
    socketPath,
    '--token',
    agent.token ?? flags.__token,
  ]
  if (sessionId) args.push('--session-id', String(sessionId))
  if (credentialsFile) args.push('--credentials-file', path.resolve(String(credentialsFile)))
  if (flags.model) args.push('--model', String(flags.model))
  if (flags.provider) args.push('--provider', String(flags.provider))
  if (flags.permissionMode) args.push('--permission-mode', String(flags.permissionMode))
  let webPort = null
  if (web) {
    args.push('--web')
    if (webPortRaw !== null && webPortRaw !== undefined && webPortRaw !== true) {
      const parsedPort = Number(webPortRaw)
      if (!Number.isInteger(parsedPort) || parsedPort < 0 || parsedPort > 65535) {
        throw new CliError('BAD_ARG', `--web-port 需要 0-65535 的整数，收到 ${String(webPortRaw)}`)
      }
      webPort = parsedPort
      args.push('--web-port', String(parsedPort))
    }
    if (flags.webProfile) args.push('--web-profile', String(flags.webProfile))
  }
  const profilePatch = flags.dshProfilePatch || process.env.AG_DSH_PROFILE_PATCH || null
  return {
    mode: 'real',
    command: process.execPath,
    args,
    env: {},
    waitMs: 120_000,
    web,
    webPort,
    profilePatch: profilePatch ? path.resolve(String(profilePatch)) : null,
  }
}

/**
 * 把 --dsh-profile-patch 的文件预置成 <agentDir>/dsh-home/profiles/ag/cordis.patch.yml。
 * driver/launch.mjs 的 profile 初始化不会覆盖已存在的 patch 文件，所以 Host 起来时就能用上
 * 预置的 provider 路由（例如 llm-pi-ai 的 opencode-go）。已存在时不覆盖，避免盖掉 agent 自己的配置。
 */
function seedProfilePatch(agent, plan) {
  if (!plan.profilePatch) return null
  const source = plan.profilePatch
  if (!fs.existsSync(source)) {
    throw new CliError('BAD_PATCH', `--dsh-profile-patch 文件不存在：${source}`)
  }
  const profileDir = path.join(agent.agentDir, 'dsh-home', 'profiles', 'ag')
  const target = path.join(profileDir, 'cordis.patch.yml')
  fs.mkdirSync(profileDir, { recursive: true, mode: 0o700 })
  if (fs.existsSync(target)) {
    process.stderr.write(`[ag] 注意：${target} 已存在，保留原文件（不覆盖预置 patch）\n`)
    return target
  }
  fs.copyFileSync(source, target)
  return target
}

async function launchAgentProcess(agent, flags, home, socketPath) {
  const plan = agentLaunchPlan(agent, flags, home, socketPath)
  seedProfilePatch(agent, plan)
  fs.mkdirSync(path.join(home, 'logs'), { recursive: true, mode: 0o700 })
  const logFile = path.join(home, 'logs', `${agent.agentId}.${plan.mode}.log`)
  // launcher 的 ready 事件含明文 webToken：日志文件 0600；默认（等 ready）路径还会逐块脱敏。
  const logFd = fs.openSync(logFile, 'a', 0o600)
  try {
    fs.chmodSync(logFile, 0o600)
  } catch {
    /* 某些文件系统不支持 chmod */
  }
  let child
  let returnFinishLog = null
  const stdioEnv = { ...process.env, ...plan.env }
  if (plan.mode === 'stub' || flags['no-wait']) {
    // stub 常驻 / --no-wait 提前退出：父进程不陪着读管道，沿用继承的 fd（文件已 0600）。
    child = spawn(plan.command, plan.args, { detached: true, stdio: ['ignore', logFd, logFd], env: stdioEnv })
    child.unref()
    fs.closeSync(logFd)
  } else {
    // 真实 launcher ready 后 exit 0（Host detached）：边收边脱敏，避免 webToken 落进日志。
    child = spawn(plan.command, plan.args, { detached: true, stdio: ['ignore', 'pipe', 'pipe'], env: stdioEnv })
    const writeRedacted = (chunk) => {
      try {
        fs.writeSync(logFd, redactSecrets(String(chunk)))
      } catch {
        /* 日志写失败不致命 */
      }
    }
    child.stdout.setEncoding('utf8')
    child.stderr.setEncoding('utf8')
    child.stdout.on('data', writeRedacted)
    child.stderr.on('data', writeRedacted)
    let logFinished = false
    const finishLog = () => {
      if (logFinished) return
      logFinished = true
      try {
        child.stdout.removeAllListeners('data')
        child.stderr.removeAllListeners('data')
        // 暂停并 unref 管道：launcher 若还没退出（--web 冷启较慢），CLI 也能正常退出；
        // 之后 launcher 的 stdout 只会进管道缓冲区，不再需要父进程读取。
        child.stdout.pause()
        child.stderr.pause()
        child.stdout.unref?.()
        child.stderr.unref?.()
        child.unref()
      } catch {
        /* ignore */
      }
      try {
        fs.closeSync(logFd)
      } catch {
        /* ignore */
      }
    }
    child.on('close', () => {
      if (!logFinished) {
        logFinished = true
        try {
          fs.closeSync(logFd)
        } catch {
          /* ignore */
        }
      }
    })
    returnFinishLog = finishLog
  }
  return { ...plan, pid: child.pid, logFile, finishLog: returnFinishLog }
}

async function waitAgentReady(flags, agentId, timeoutMs, logFile) {
  const deadline = Date.now() + timeoutMs
  let last = null
  while (Date.now() < deadline) {
    try {
      const result = await callHub(flags, 'agent.get', { ref: agentId }, { timeoutMs: 3_000 })
      last = result.agent
      if (last && last.ready && last.connected) return last
    } catch (error) {
      last = null
    }
    await sleep(300)
  }
  throw new CliError('AGENT_NOT_READY', `agent ${agentId} 在 ${Math.round(timeoutMs / 1000)}s 内没有 ready`, {
    hint: `--- ${logFile} 末尾 ---\n${fileTail(logFile)}`,
    exitCode: 4,
  })
}

async function cmdAgentAdd(flags) {
  const name = flags.name
  const role = flags.role
  if (!name) throw new CliError('USAGE', '缺 --name')
  if (!role) throw new CliError('USAGE', '缺 --role（leader / niuma）')
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  const added = await callHub(flags, 'agent.add', { name: String(name), role: String(role) })
  const agent = { ...added.agent, token: added.token, agentDir: added.agentDir }
  let launch
  try {
    launch = await launchAgentProcess(agent, flags, home, socketPath)
  } catch (error) {
    // agent 已注册但没起来：把目录和状态留着方便排查，报错给用户。
    throw error
  }
  try {
    await callHub(flags, 'agent.setPid', { agentId: agent.agentId, pid: launch.pid })
  } catch {
    /* 不致命 */
  }
  if (flags['no-wait']) {
    const hint = launch.web
      ? '；--web 的 webUrl 会在 ready 后写入 <agentDir>/ready.json，稍后用 `ag agent show --name <名字> --with-token` 查看'
      : ''
    if (flags.json) printJson({ ok: true, agent: { ...agent, pid: launch.pid }, logFile: launch.logFile, webPending: Boolean(launch.web) })
    else process.stdout.write(`${yellow('agent 已拉起（未等待 ready）')} ${agent.name} pid=${launch.pid} log=${launch.logFile}${hint}\n`)
    return
  }
  let ready
  let webInfo
  try {
    ready = await waitAgentReady(flags, agent.agentId, launch.waitMs, launch.logFile)
    webInfo = await persistWebInfo(flags, agent, launch)
  } finally {
    launch.finishLog?.()
  }
  if (flags.json) {
    const outputAgent = { ...agent, ...ready, token: undefined }
    if (webInfo?.url) outputAgent.web = { ...webInfo, enabled: true, available: true }
    printJson({ ok: true, agent: outputAgent, logFile: launch.logFile, mode: launch.mode, web: webInfo })
  } else {
    process.stdout.write(
      `${green('agent ready')} ${ready.name}（${ready.role}）agentId=${ready.agentId} pid=${ready.pid ?? launch.pid} sessionId=${ready.sessionId ?? '-'}\n  dir: ${ready.agentDir}\n  log: ${launch.logFile}\n`,
    )
    printWebInfo(webInfo)
  }
}

/** 从 <agentDir>/ready.json 取 web 信息并写回 hub 记录；--web 但拿不到就报错。 */
async function persistWebInfo(flags, agent, launch, { clearIfNotWeb = false } = {}) {
  let webInfo = null
  if (launch.web) {
    webInfo = readWebInfo(agent.agentDir)
    if (!webInfo?.url) {
      throw new CliError('WEB_NOT_READY', `已请求 --web，但读不到 ${agent.agentDir}/ready.json 里的 web 信息`, {
        hint: '确认 driver/launch.mjs 支持 --web（ADR-0006）；ready.json 里应有 webUrl/webPort。',
        exitCode: 4,
      })
    }
  }
  if (webInfo?.url) {
    await callHub(flags, 'agent.setWeb', {
      agentId: agent.agentId,
      webUrl: webInfo.url,
      webPort: webInfo.port,
      webProfile: webInfo.profile,
      webPortSource: webInfo.portSource,
    })
    return webInfo
  }
  if (clearIfNotWeb) {
    try {
      await callHub(flags, 'agent.setWeb', { agentId: agent.agentId, enabled: false })
    } catch {
      /* 清 web 信息失败不致命 */
    }
  }
  return null
}

function printWebInfo(webInfo) {
  if (!webInfo?.url) return
  process.stdout.write(`  web:    ${webInfo.url}\n`)
  process.stdout.write(`           （首次访问即换 30 天 cookie；服务只绑 127.0.0.1）\n`)
}

async function cmdAgentRemove(flags) {
  const name = flags.name || flags.agent
  if (!name) throw new CliError('USAGE', '缺 --name <名字>（或 --agent <agentId>）')
  const result = await callHub(flags, 'agent.remove', {
    ref: String(name),
    killHost: !flags['no-kill'],
  })
  if (flags.json) {
    printJson(result)
    return
  }
  process.stdout.write(
    `${green('agent 已删除')} ${result.agentId}（DB 行删除=${result.dbRemoved}，Host pid=${result.pid ?? '-'} ${result.pid ? '已 SIGTERM' : ''}）\n`,
  )
}

async function cmdRoomAddMember(flags) {
  const roomId = flags.room
  const member = flags.member || flags.name
  if (!roomId) throw new CliError('USAGE', '缺 --room <id>')
  if (!member) throw new CliError('USAGE', '缺 --member <agent 名字>')
  const result = await callHub(flags, 'room.add-member', { roomId: String(roomId), ref: String(member) })
  if (flags.json) {
    printJson(result)
    return
  }
  process.stdout.write(
    `${green('成员已加入')} ${result.member.displayName}（${result.member.role}）→ ${result.room.id}\n` +
      `  agent: ${result.agent.name} subscribedRoomId=${result.agent.subscribedRoomId ?? '-'}\n`,
  )
}

async function cmdAgentStart(flags) {
  const name = flags.name
  if (!name) throw new CliError('USAGE', '缺 --name')
  const home = resolveHome(flags)
  const socketPath = resolveSocket(flags, home)
  const got = await callHub(flags, 'agent.get', { ref: String(name) })
  if (got.agent.connected && got.agent.ready) {
    if (flags.json) printJson({ ok: true, agent: got.agent, alreadyRunning: true })
    else process.stdout.write(`${yellow('agent 已在跑')} ${got.agent.name} pid=${got.agent.pid}\n`)
    return
  }
  // 注意：这里必须是「该 agent 自己的 token」，不是 hub 的 CLI token（后者会让 driver hello 收到 UNAUTHORIZED）。
  const credentials = await callHub(flags, 'agent.token', { ref: got.agent.agentId })
  const agent = { ...got.agent, token: credentials.token }
  const launch = await launchAgentProcess(agent, flags, home, socketPath)
  try {
    await callHub(flags, 'agent.setPid', { agentId: agent.agentId, pid: launch.pid })
  } catch {
    /* ignore */
  }
  let ready
  let webInfo
  try {
    ready = await waitAgentReady(flags, agent.agentId, launch.waitMs, launch.logFile)
    webInfo = await persistWebInfo(flags, agent, launch, { clearIfNotWeb: true })
  } finally {
    launch.finishLog?.()
  }
  if (flags.json) {
    printJson({ ok: true, agent: { ...ready, token: undefined }, logFile: launch.logFile, mode: launch.mode, resumed: ready.resumed, web: webInfo })
  } else {
    process.stdout.write(
      `${green('agent ready')} ${ready.name} agentId=${ready.agentId} pid=${ready.pid ?? launch.pid} sessionId=${ready.sessionId ?? '-'} resumed=${ready.resumed}\n`,
    )
    printWebInfo(webInfo)
  }
}

async function cmdAgents(flags) {
  const result = await callHub(flags, 'agent.list')
  if (flags.json) {
    printJson(result)
    return
  }
  if (result.agents.length === 0) {
    process.stdout.write(`${dim('还没有 agent。ag agent add --role leader --name A')}\n`)
    return
  }
  process.stdout.write(
    `${bold('名字'.padEnd(10))}${bold('角色'.padEnd(8))}${bold('状态'.padEnd(10))}${bold('ready'.padEnd(7))}${bold('room'.padEnd(6))}${bold('turns'.padEnd(7))}${bold('deliveries'.padEnd(12))}${bold('web')}\n`,
  )
  for (const agent of result.agents) {
    const web = agent.web ?? {}
    // 只显示端口/可用状态，绝不显示含 token 的 URL
    const webLabel = web.enabled ? `:${web.port ?? '?'}${web.available ? '' : ' (down)'}` : '-'
    process.stdout.write(
      `${String(agent.name).padEnd(10)}${String(agent.role).padEnd(8)}${String(agent.status).padEnd(10)}${String(agent.ready).padEnd(7)}${String(agent.subscribedRoomId ?? '-').padEnd(6)}${String(agent.turnsStarted).padEnd(7)}${String(agent.deliveries).padEnd(12)}${webLabel}\n`,
    )
  }
}

async function cmdAgentShow(flags) {
  const name = flags.name || flags.agent
  if (!name) throw new CliError('USAGE', '缺 --name <名字>')
  const withToken = flags['with-token'] === true || flags.withToken === true
  const result = await callHub(flags, 'agent.get', { ref: String(name), withToken })
  const agent = result.agent
  if (flags.json) {
    printJson(agent)
    return
  }
  const lines = []
  lines.push(`${bold(agent.name)}（${agent.agentId}）· ${agent.role} · ${agent.status} · ready=${agent.ready} connected=${agent.connected}`)
  lines.push(`  dir:     ${agent.agentDir}`)
  lines.push(`  session: ${agent.sessionId ?? '-'}${agent.resumed ? '（resumed）' : ''}`)
  lines.push(`  room:    ${agent.subscribedRoomId ?? '-'}    unread=${agent.unread ?? '-'}    watermark=${JSON.stringify(agent.watermark ?? null)}`)
  lines.push(`  turns:   started=${agent.turnsStarted} finished=${agent.turnsFinished} deliveries=${agent.deliveries}`)
  if (agent.web?.enabled) {
    lines.push(`  web:     port=${agent.web.port ?? '?'} profile=${agent.web.profile ?? '-'} portSource=${agent.web.portSource ?? '-'} available=${agent.web.available}`)
    if (withToken && agent.web.url) {
      lines.push(`  webUrl:  ${agent.web.url}`)
      lines.push(`           （含 token；首次访问换 30 天 cookie，之后可只收藏 host:port）`)
    } else {
      lines.push('  webUrl:  <hidden>（含 token，加 --with-token 才显示）')
    }
  } else {
    lines.push('  web:     未启用（ag agent add --web 才有）')
  }
  process.stdout.write(`${lines.join('\n')}\n`)
}

// ---------------------------------------------------------------------------
// room / say / log
// ---------------------------------------------------------------------------

function parseList(value) {
  if (value == null || value === true) return []
  if (Array.isArray(value)) return value
  return String(value)
    .split(',')
    .map((item) => item.trim())
    .filter(Boolean)
}

function printRoomLine(room) {
  return `${cyan(room.id)} ${room.kindLabel} ${room.status} ${room.title}（${room.memberCount} 人）`
}

async function cmdRoomCreate(flags) {
  if (!flags.title) throw new CliError('USAGE', '缺 --title')
  const members = parseList(flags.members)
  const result = await callHub(flags, 'room.create', {
    kind: flags.kind || 'meeting',
    title: String(flags.title),
    members,
    requirementId: flags.requirement ?? null,
  })
  if (flags.json) {
    printJson(result)
    return
  }
  process.stdout.write(`${green('房间已创建')} ${printRoomLine(result.room)}\n`)
  process.stdout.write(`  成员：${result.members.map((member) => `${member.displayName}(${member.role}${member.agentId ? `/${member.agentId}` : ''})`).join(', ')}\n`)
}

async function cmdRoomClose(flags) {
  const roomId = flags.room || flags._3?.[0]
  if (!roomId) throw new CliError('USAGE', '缺 --room <id>')
  const result = await callHub(flags, 'room.close', { roomId: String(roomId) })
  if (flags.json) printJson(result)
  else process.stdout.write(`${green('房间已关闭')} ${printRoomLine(result.room)}\n`)
}

async function cmdRooms(flags) {
  const result = await callHub(flags, 'room.list')
  if (flags.json) {
    printJson(result)
    return
  }
  if (result.rooms.length === 0) {
    process.stdout.write(`${dim('还没有房间。ag room create --kind meeting --title 例会 --members A,B')}\n`)
    return
  }
  for (const room of result.rooms) process.stdout.write(`${printRoomLine(room)}\n`)
}

async function cmdSay(flags) {
  const roomId = flags.room
  const text = flags.text
  if (!roomId) throw new CliError('USAGE', '缺 --room <id>')
  if (text == null || text === true) throw new CliError('USAGE', '缺 --text <文本>')
  const params = {
    roomId: String(roomId),
    text: String(text),
    mentions: parseList(flags.mentions),
    threadRootId: flags.thread ? String(flags.thread) : null,
    authorName: flags.as ? String(flags.as) : null,
  }
  const result = await callHub(flags, 'say', params)
  if (flags.json) {
    printJson(result)
    return
  }
  const where = result.message.threadRootId
    ? `线程（根 ${result.message.threadRootId}）第 #${result.message.seq} 条`
    : `房间层 #${result.message.seq}`
  process.stdout.write(`${green('已发送')} ${where} messageId=${result.message.id}${params.mentions.length > 0 ? ` mentions=${params.mentions.join(',')}` : ''}\n`)
}

function formatMessageLine(message, indent) {
  const pad = ' '.repeat(indent)
  const mentionMark = message.mentions?.length ? ` · ${message.mentions.map((name) => `@${name}`).join(' ')}` : ''
  const lines = [`${pad}${dim(`#${message.seq}`)} · ${dim(formatTs(message.ts))} · ${bold(message.author)}${mentionMark}`]
  for (const textLine of String(message.text).split('\n')) lines.push(`${pad}  ${textLine}`)
  return lines.join('\n')
}

function formatTs(ts) {
  const date = new Date(ts)
  const pad = (value) => String(value).padStart(2, '0')
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`
}

async function cmdLog(flags) {
  const roomId = flags.room || flags._3?.[0]
  if (!roomId) throw new CliError('USAGE', '缺 --room <id>')
  const result = await callHub(flags, 'room.log', { roomId: String(roomId) })
  if (flags.json) {
    printJson(result)
    return
  }
  process.stdout.write(`${bold(`房间 ${result.room.id}`)} ${result.room.kindLabel} · ${result.room.status} · ${result.room.title}\n`)
  process.stdout.write(
    `成员：${result.members.map((member) => `${member.displayName}(${member.role}${member.agentId ? `/${member.agentId}` : ''})`).join(', ')}\n\n`,
  )
  if (result.messages.length === 0) {
    process.stdout.write(`${dim('（还没有消息）')}\n`)
    return
  }
  for (const message of result.messages) {
    process.stdout.write(`${formatMessageLine(message, 0)}\n`)
    if (message.thread) {
      process.stdout.write(
        `  ${dim(`└ 线程 ${message.thread.id}（根 ${message.thread.rootMessageId}；followers: ${message.thread.followerNames.join(', ')}）`)}\n`,
      )
      for (const threadMessage of message.thread.messages) {
        process.stdout.write(`${formatMessageLine(threadMessage, 4)}\n`)
      }
    }
    process.stdout.write('\n')
  }
}

async function cmdEvents(flags) {
  const result = await callHub(flags, 'events.list', {
    agent: flags.agent ? String(flags.agent) : null,
    type: flags.type ? String(flags.type) : null,
    since: flags.since != null ? Number(flags.since) : null,
    limit: flags.limit != null ? Number(flags.limit) : 200,
  })
  if (flags.json) {
    printJson(result)
    return
  }
  for (const event of result.events) {
    const time = new Date(event.ts).toISOString().slice(11, 23)
    const agent = event.agent ? ` ${event.agent}` : ''
    const room = event.data?.roomId ? ` room=${event.data.roomId}` : ''
    const seq = event.data?.seq != null ? ` seq=${event.data.seq}` : ''
    const input = event.data?.inputId ? ` ${event.data.inputId}` : ''
    const mode = event.data?.mode ? ` ${event.data.mode}` : ''
    process.stdout.write(`${dim(time)} ${event.type}${agent}${room}${seq}${input}${mode}\n`)
  }
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

const USAGE = `ag — Agent Groups slice-1 boss 命令行

用法：
  ag up [--foreground] [--home <dir>] [--socket <path>]
  ag down [--home <dir>] [--socket <path>]
  ag status
  ag ping
  ag agent add --role leader|niuma --name <名字> [--stub] [--web [--web-port <n>]] [--credentials-file <f>]
               [--dsh-profile-patch <f>] [--provider <id>] [--model <m>] [--permission-mode <m>] [--no-wait]
  ag agent show --name <名字> [--with-token]   # --with-token 才显示含 token 的 webUrl
  ag agent start --name <名字> [--stub] [--web] [--web-port <n>]          # 用注册表里的 agent token/sessionId 重新拉起
  ag agent rm --name <名字> [--no-kill]          # 删除 agent 注册（内存+DB），默认杀 Host
  ag agents
  ag room create --kind meeting|work --title <标题> --members A,B [--requirement <id>]
  ag room add-member --room <id> --member <名字>  # 中途把 agent 加进已有房间（触发订阅 + 追平唤醒）
  ag room close --room <id>
  ag rooms
  ag say --room <id> --text <文本> [--mentions a,b] [--thread <rootMessageId>] [--as <成员名>]
  ag log --room <id>
  ag events [--agent <名字>] [--type deliver] [--since <ms>] [--limit <n>]

环境变量：
  AG_HOME               hub 的 home（默认 ~/.ag；socket=hub.sock、token=token）
  AG_HUB_SOCKET         显式指定 hub socket
  SLICE1_DRIVER=stub    没有 driver 时用 hub/dev-stub-driver.mjs 假 agent 自测
  AG_CREDENTIALS_FILE   driver launch 用的凭据文件（默认不传，driver 只认 env DEEPSEEK_API_KEY）
  AG_DSH_PROFILE_PATCH  预置到 <agentDir>/dsh-home/profiles/ag/cordis.patch.yml 的 patch 层文件
`

async function main(argv) {
  const { flags, positionals } = parseArgv(argv)
  const [command, subcommand, ...rest] = positionals
  flags._3 = [subcommand, ...rest].filter(Boolean)

  if (!command || command === 'help' || flags.help) {
    process.stdout.write(USAGE)
    return
  }
  if (flags.json) flags._json = true

  switch (command) {
    case 'up':
      return cmdUp(flags)
    case 'down':
      return cmdDown(flags)
    case 'status':
      return cmdStatus(flags)
    case 'ping':
      return cmdPing(flags)
    case 'agents':
      return cmdAgents(flags)
    case 'rooms':
      return cmdRooms(flags)
    case 'agent': {
      if (subcommand === 'add') return cmdAgentAdd(flags)
      if (subcommand === 'start') return cmdAgentStart(flags)
      if (subcommand === 'show') return cmdAgentShow(flags)
      if (subcommand === 'rm' || subcommand === 'remove') return cmdAgentRemove(flags)
      if (subcommand === 'list') return cmdAgents(flags)
      throw new CliError('USAGE', `agent 子命令不认识：${String(subcommand)}（add / start / rm / list）`)
    }
    case 'room': {
      if (subcommand === 'create') return cmdRoomCreate(flags)
      if (subcommand === 'close') return cmdRoomClose(flags)
      if (subcommand === 'list') return cmdRooms(flags)
      if (subcommand === 'log') return cmdLog(flags)
      if (subcommand === 'add-member') return cmdRoomAddMember(flags)
      throw new CliError('USAGE', `room 子命令不认识：${String(subcommand)}（create / close / list / log / add-member）`)
    }
    case 'say':
      return cmdSay(flags)
    case 'log':
      return cmdLog(flags)
    case 'events':
      return cmdEvents(flags)
    default:
      throw new CliError('USAGE', `命令不认识：${command}\n\n${USAGE}`)
  }
}

const isMain = Boolean(process.argv[1]) && path.resolve(process.argv[1]) === path.resolve(CLI_FILE)

if (isMain) {
  main(process.argv.slice(2)).catch((error) => {
    const isCli = error instanceof CliError
    const code = isCli ? error.code : 'INTERNAL'
    const exitCode = isCli ? error.exitCode : 1
    if (process.argv.includes('--json')) {
      process.stderr.write(`${JSON.stringify({ ok: false, error: { code, message: error.message, hint: error.hint ?? null } })}\n`)
    } else {
      process.stderr.write(`${red(`错误 [${code}]`)} ${error.message}\n`)
      if (isCli && error.hint) process.stderr.write(`${dim(error.hint)}\n`)
      else if (!isCli) process.stderr.write(`${dim(error.stack ?? '')}\n`)
    }
    process.exit(exitCode)
  })
}

export { redactSecrets, readReadyInfo, readWebInfo, parseArgv, agentLaunchPlan, wantsWeb, CliError }
export { main as runAgMain }
