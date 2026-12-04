/**
 * driver/launch.ts — 给平台 agent 拉起一个独立的 DSH Host。
 *
 * 一次 launch 做四件事：
 *   1. 物化该 agent 自己的 DSH_HOME（`<agentDir>/dsh-home/`）与独立 profile
 *      （默认 `ag` = dsh-base + ag-driver-host）。profile 用
 *      `dsh plugin --profile <name> list/add <driver/plugin>` 幂等创建/安装。
 *   2. 拼启动命令 `dsh --profile <name>`，注入插件读取的环境变量：
 *      DSH_HOME / DSH_AGENTS_HOME / AG_HUB_SOCKET / AG_AGENT_ID /
 *      AG_AGENT_TOKEN / AG_AGENT_DIR / AG_CWD / AG_SESSION_ID /
 *      AG_AGENT_ROLE / AG_PROVIDER / AG_MODEL 等。
 *   3. detached spawn，stdout/stderr 写 `<agentDir>/host.log`（0600），
 *      pid 写 `<agentDir>/host.pid`。
 *   4. 等插件在收到 hub 的 `ready_result {ok:true}` 后写出
 *      `<agentDir>/ready.json`，然后返回 pid 与 sessionId；超时或 Host 提前
 *      退出会杀掉进程并带 host.log 尾部抛结构化错误。
 *
 * 不碰用户 `~/.dsh`：所有写入都在 `<agentDir>` 下。凭据只进入子进程 env，
 * 不写日志、不放进返回值。
 *
 * 模块用法：
 *   const run = await launchAgent({ agent, hubSocket, token })
 *   console.log(run.pid, run.sessionId)
 *   await run.stop()
 *
 * CLI：
 *   node driver/launch.ts --agent-id <id> --agent-name <name> --role leader \
 *     --agent-dir <dir> --hub-socket <sock> --token <token> [--dry-run]
 *   node driver/launch.ts --stop-pid <pid>
 */
import fs from 'node:fs'
import path from 'node:path'
import { spawn, spawnSync, type ChildProcess } from 'node:child_process'
import { fileURLToPath, pathToFileURL } from 'node:url'
import type { Agent } from '../platform/contracts.ts'

export const HERE = path.dirname(fileURLToPath(import.meta.url))
export const PLUGIN_DIR = path.join(HERE, 'plugin')
export const DEFAULT_PROFILE = 'ag'
export const PROTOCOL = 1
export const READY_FILE = 'ready.json'
export const HOST_LOG_FILE = 'host.log'
export const HOST_PID_FILE = 'host.pid'

const PLUGIN_MANIFEST = readJson<{ name?: string }>(path.join(PLUGIN_DIR, 'package.json'))
export const BUNDLE_NAME = PLUGIN_MANIFEST?.name ?? 'ag-driver-host'

export type LaunchErrorCode =
  | 'AGENT_INVALID'
  | 'HUB_SOCKET_REQUIRED'
  | 'TOKEN_REQUIRED'
  | 'DSH_NOT_FOUND'
  | 'DSH_PROFILE_INIT_FAILED'
  | 'DSH_PLUGIN_INSTALL_FAILED'
  | 'PROFILE_PATCH_NOT_FOUND'
  | 'DSH_SPAWN_FAILED'
  | 'DSH_EXITED'
  | 'DSH_READY_TIMEOUT'

export class LaunchError extends Error {
  readonly code: LaunchErrorCode
  readonly hint?: string
  readonly retryable: boolean

  constructor(code: LaunchErrorCode, message: string, hint?: string, retryable = false) {
    super(message)
    this.name = 'LaunchError'
    this.code = code
    this.hint = hint
    this.retryable = retryable
  }

  toJSON(): { code: LaunchErrorCode; message: string; hint?: string; retryable: boolean } {
    return { code: this.code, message: this.message, hint: this.hint, retryable: this.retryable }
  }
}

/** launch 只需要 agent 记录里这几个字段，传完整 Agent 也可以。 */
export type LaunchAgentRecord = Pick<Agent, 'id' | 'name' | 'role' | 'agentDir'>

export interface LaunchOptions {
  agent: LaunchAgentRecord
  /** hub 监听的 unix socket 路径（插件主动连它）。 */
  hubSocket: string
  /** 每个 agent 一个 token，插件在 hello 帧里带上。 */
  token: string
  /** 上次 ready 里的 sessionId；有值则插件走 resume。 */
  sessionId?: string
  /** 显式覆盖 DSH_HOME；默认 `<agentDir>/dsh-home`。 */
  dshHome?: string
  /** 独立 profile 名；默认 `ag`。 */
  profile?: string
  /** 会话工作目录；默认 `<agentDir>/work`。 */
  cwd?: string
  provider?: string
  model?: string
  permissionMode?: string
  /** 显式凭据；默认读 `DEEPSEEK_API_KEY` 或 credentialsFile。 */
  apiKey?: string
  credentialsFile?: string
  /** 平台级 profile patch（YAML 文件路径），预置到 `<DSH_HOME>/profiles/<profile>/cordis.patch.yml`；已存在不覆盖。 */
  profilePatch?: string
  dshBin?: string
  /** 子进程环境的基础，默认 `process.env`（测试可注入最小环境）。 */
  env?: NodeJS.ProcessEnv
  timeoutMs?: number
  logger?: (line: string) => void
}

export interface ReadyRecord {
  protocol: number
  plugin: string
  agentId: string
  agentName?: string
  role: string
  sessionId: string
  resumed: boolean
  recovery?: { mode: string; sessionId?: string; error?: { code: string; message: string } }
  pid: number
  hubSocket: string
  agentDir: string
  dshHome?: string
  cwd: string
  ts: number
  [key: string]: unknown
}

export interface LaunchResult {
  pid: number
  agentId: string
  agentName: string
  role: LaunchAgentRecord['role']
  sessionId: string
  resumed: boolean
  recovery: ReadyRecord['recovery'] | null
  socketPath: string
  /** true = 插件已连上 hub、hello 通过、agent 就绪且 ready 已确认。 */
  socketReady: true
  dshHome: string
  profile: string
  profileDir: string
  ready: ReadyRecord
  readyFile: string
  hostLog: string
  hostPidFile: string
  command: string[]
  profilePatch: { seeded: boolean; target: string; source: string } | null
  stop(): Promise<'sigterm' | 'sigkill' | 'not-running'>
}

interface NormalizedOptions {
  agent: LaunchAgentRecord
  hubSocket: string
  token: string
  sessionId: string
  agentDir: string
  cwd: string
  dshHome: string
  profile: string
  provider: string
  model: string
  permissionMode: string
  apiKey: string
  profilePatchFile: string
  dshBin: string
  baseEnv: NodeJS.ProcessEnv
  timeoutMs: number
  logger: (line: string) => void
  readyFile: string
  hostLog: string
  hostPidFile: string
}

interface EnsureProfileResult {
  profile: string
  profileDir: string
  created: boolean
  installed: boolean
  bundles: string[]
  patch: { seeded: boolean; target: string; source: string } | null
}

const AGENT_ENV_KEYS = [
  'AG_HUB_SOCKET',
  'AG_AGENT_ID',
  'AG_AGENT_NAME',
  'AG_AGENT_ROLE',
  'AG_AGENT_TOKEN',
  'AG_SESSION_ID',
  'AG_AGENT_DIR',
  'AG_CWD',
  'AG_PLUGIN_LOG',
  'AG_READY_FILE',
  'AG_PROVIDER',
  'AG_MODEL',
  'AG_PROMPT_BASE',
  'AG_PROMPT_ROLE',
  'AG_RECONNECT_MIN_MS',
  'AG_RECONNECT_MAX_MS',
  'AG_HELLO_TIMEOUT_MS',
  'AG_READY_RETRY_MS',
  'AG_TOOL_TIMEOUT_MS',
  'AG_AGENT_RETRY_MS',
  'AG_AGENT_RETRY_INITIAL_MS',
  'AG_RESUME_FALLBACK',
  'AG_PLUGIN_QUIET',
]

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms))

// ---------------------------------------------------------------------------
// 小工具
// ---------------------------------------------------------------------------

function readJson<T>(file: string): T | null {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8')) as T
  } catch {
    return null
  }
}

function chmodQuiet(file: string, mode: number): void {
  try {
    fs.chmodSync(file, mode)
  } catch {
    /* 某些文件系统不支持 chmod */
  }
}

function atomicWriteJson(file: string, value: unknown, mode = 0o600): void {
  const tmp = `${file}.tmp-${process.pid}-${Date.now()}`
  fs.writeFileSync(tmp, `${JSON.stringify(value, null, 2)}\n`, { mode })
  fs.renameSync(tmp, file)
  chmodQuiet(file, mode)
}

/** 日志脱敏：token 与 sk-* 不进错误输出。 */
export function redactSecrets(text: string): string {
  return String(text ?? '')
    .replace(/([?&]token=)[A-Za-z0-9_-]+/g, '$1<redacted>')
    .replace(/\bsk-[A-Za-z0-9_-]{10,}\b/g, 'sk-<redacted>')
}

function tail(file: string, lines = 60): string {
  try {
    const all = fs.readFileSync(file, 'utf8').trimEnd().split('\n')
    return redactSecrets(all.slice(-lines).join('\n'))
  } catch {
    return '<no log>'
  }
}

function isAlive(pid: number): boolean {
  if (!Number.isInteger(pid) || pid <= 0) return false
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === 'EPERM'
  }
}

function readCredentialFile(file: string): string {
  try {
    const text = fs.readFileSync(file, 'utf8')
    // `~/.dsh/.credentials.yaml` 是 `DEEPSEEK_API_KEY: sk-…`，也接受 JSON 形状。
    // key 只进入子进程 env，不落日志、不回显。
    const match = text.match(/DEEPSEEK_API_KEY["']?\s*[:=]\s*["']?([^\s"'#,]+)/)
    return match?.[1] ?? ''
  } catch {
    return ''
  }
}

/** 解析 dsh 二进制：显式参数 > DSH_BIN > PATH 上的 dsh。 */
export function resolveDshBin(dshBin?: string): string {
  if (dshBin) return dshBin
  if (process.env.DSH_BIN) return process.env.DSH_BIN
  const found = spawnSync('sh', ['-c', 'command -v dsh'], { encoding: 'utf8' })
  const resolved = (found.stdout ?? '').trim()
  return resolved || 'dsh'
}

function positiveInt(value: unknown, fallback: number): number {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : fallback
}

// ---------------------------------------------------------------------------
// 选项 / 环境 / 命令
// ---------------------------------------------------------------------------

export function normalizeOptions(options: LaunchOptions): NormalizedOptions {
  const agent = options.agent
  if (!agent || typeof agent !== 'object') {
    throw new LaunchError('AGENT_INVALID', 'launch 需要 agent 记录', '传 { id, name, role, agentDir }。')
  }
  if (!agent.id || !agent.name || (agent.role !== 'leader' && agent.role !== 'niuma') || !agent.agentDir) {
    throw new LaunchError('AGENT_INVALID', 'agent 记录不完整', '需要 id / name / role(leader|niuma) / agentDir。')
  }
  const hubSocket = String(options.hubSocket ?? '').trim()
  if (!hubSocket) {
    throw new LaunchError('HUB_SOCKET_REQUIRED', 'launch 需要 hubSocket', '先起 hub，再把 `AG_SOCKET` 路径传进来。')
  }
  const token = String(options.token ?? '').trim()
  if (!token) {
    throw new LaunchError('TOKEN_REQUIRED', 'launch 需要每个 agent 的 token', '由 hub 生成后传入，插件在 hello 帧里使用。')
  }
  const agentDir = path.resolve(agent.agentDir)
  const dshHome = path.resolve(options.dshHome ?? path.join(agentDir, 'dsh-home'))
  const profile = options.profile?.trim() || DEFAULT_PROFILE
  const credentialsFile = options.credentialsFile ?? process.env.AG_CREDENTIALS_FILE ?? ''
  const apiKey = options.apiKey ?? process.env.DEEPSEEK_API_KEY ?? (credentialsFile ? readCredentialFile(credentialsFile) : '')
  const logger = typeof options.logger === 'function' ? options.logger : () => {}
  return {
    agent: { id: agent.id, name: agent.name, role: agent.role, agentDir },
    hubSocket: path.resolve(hubSocket),
    token,
    sessionId: String(options.sessionId ?? '').trim(),
    agentDir,
    cwd: path.resolve(options.cwd ?? path.join(agentDir, 'work')),
    dshHome,
    profile,
    provider: String(options.provider ?? '').trim(),
    model: String(options.model ?? '').trim(),
    permissionMode: String(options.permissionMode ?? '').trim(),
    apiKey: String(apiKey ?? ''),
    profilePatchFile: options.profilePatch ? path.resolve(options.profilePatch) : '',
    dshBin: resolveDshBin(options.dshBin),
    baseEnv: options.env ?? process.env,
    timeoutMs: positiveInt(options.timeoutMs, 120000),
    logger,
    readyFile: path.join(agentDir, READY_FILE),
    hostLog: path.join(agentDir, HOST_LOG_FILE),
    hostPidFile: path.join(agentDir, HOST_PID_FILE),
  }
}

/** 构造 Host 子进程环境：隔离 DSH_HOME，并注入插件读取的 AG_*。 */
export function buildHostEnv(settings: NormalizedOptions): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...settings.baseEnv }
  for (const key of ['DSH_PROFILE', 'DSH_PROFILE_DIR', 'DSH_AGENT_PRESET', 'DSH_PERMISSION_MODE']) delete env[key]
  for (const key of AGENT_ENV_KEYS) delete env[key]
  env.DSH_HOME = settings.dshHome
  env.DSH_AGENTS_HOME = path.join(settings.dshHome, 'agents-home')
  env.AG_HUB_SOCKET = settings.hubSocket
  env.AG_AGENT_ID = settings.agent.id
  env.AG_AGENT_NAME = settings.agent.name
  env.AG_AGENT_ROLE = settings.agent.role
  env.AG_AGENT_TOKEN = settings.token
  env.AG_AGENT_DIR = settings.agentDir
  env.AG_CWD = settings.cwd
  env.AG_PLUGIN_LOG = path.join(settings.agentDir, 'plugin.jsonl')
  env.AG_READY_FILE = settings.readyFile
  if (settings.sessionId) env.AG_SESSION_ID = settings.sessionId
  if (settings.provider) env.AG_PROVIDER = settings.provider
  if (settings.model) env.AG_MODEL = settings.model
  if (settings.permissionMode) env.DSH_PERMISSION_MODE = settings.permissionMode
  if (settings.apiKey) env.DEEPSEEK_API_KEY = settings.apiKey
  return env
}

/** `dsh --profile <name>`。M1 不带 web / sdk 入口，是常驻 headless Host。 */
export function buildDshArgs(settings: Pick<NormalizedOptions, 'profile'>): string[] {
  return ['--profile', settings.profile]
}

function profileEnv(settings: NormalizedOptions): NodeJS.ProcessEnv {
  const env: NodeJS.ProcessEnv = { ...settings.baseEnv }
  for (const key of ['DSH_PROFILE', 'DSH_PROFILE_DIR', 'DSH_AGENT_PRESET', 'DSH_PERMISSION_MODE']) delete env[key]
  env.DSH_HOME = settings.dshHome
  env.DSH_AGENTS_HOME = path.join(settings.dshHome, 'agents-home')
  return env
}

function runDsh(settings: NormalizedOptions, args: string[]): { status: number | null; stdout: string; stderr: string } {
  const result = spawnSync(settings.dshBin, args, {
    env: profileEnv(settings),
    encoding: 'utf8',
    timeout: 180000,
    maxBuffer: 16 * 1024 * 1024,
  })
  if (result.error) {
    throw new LaunchError(
      'DSH_NOT_FOUND',
      `无法执行 dsh（${settings.dshBin}）：${result.error.message}`,
      '确认 dsh 已安装且在 PATH，或用 DSH_BIN / dshBin 指定路径。',
    )
  }
  return { status: result.status, stdout: result.stdout ?? '', stderr: result.stderr ?? '' }
}

/**
 * 把平台级 profile patch 预置到 `<DSH_HOME>/profiles/<profile>/cordis.patch.yml`。
 * 必须在 profile 初始化之前（初始化会生成默认 patch 占位）；已存在时不覆盖并
 * 在日志里说明跳过，避免覆盖 DSH 自己 reconcile 的结果。返回 null 表示没有配置 patch。
 */
function seedProfilePatch(settings: NormalizedOptions): { seeded: boolean; target: string; source: string } | null {
  const source = settings.profilePatchFile
  if (!source) return null
  if (!fs.existsSync(source)) {
    throw new LaunchError(
      'PROFILE_PATCH_NOT_FOUND',
      `profile patch 文件不存在：${source}`,
      '检查 --profile-patch / launchAgent({ profilePatch }) 的路径，或清空它。',
    )
  }
  const profileDir = path.join(settings.dshHome, 'profiles', settings.profile)
  fs.mkdirSync(profileDir, { recursive: true, mode: 0o700 })
  const target = path.join(profileDir, 'cordis.patch.yml')
  if (path.resolve(source) === path.resolve(target)) {
    settings.logger(`profile patch 已经是目标文件，跳过：${target}`)
    return { seeded: false, target, source }
  }
  if (fs.existsSync(target)) {
    settings.logger(`profile patch 已存在，跳过写入（不覆盖）：${target}`)
    return { seeded: false, target, source }
  }
  fs.copyFileSync(source, target)
  chmodQuiet(target, 0o600)
  settings.logger(`profile patch 已预置：${target} <- ${source}`)
  return { seeded: true, target, source }
}

/**
 * 幂等准备 agent 的独立 profile：不存在则用 `dsh plugin --profile <p> list`
 * 初始化；缺 bundle 则 `dsh plugin --profile <p> add driver/plugin`。
 * 有 profilePatch 时先把 patch 预置到 profile，再初始化。
 */
export function ensureProfile(settings: NormalizedOptions): EnsureProfileResult {
  const profileDir = path.join(settings.dshHome, 'profiles', settings.profile)
  const manifestPath = path.join(profileDir, 'package.json')
  fs.mkdirSync(path.join(settings.dshHome, 'agents-home'), { recursive: true })
  const patch = seedProfilePatch(settings)

  const bundlesOf = (manifest: unknown): string[] => {
    if (!manifest || typeof manifest !== 'object') return []
    const dsh = (manifest as { dsh?: { profile?: { bundles?: unknown } } }).dsh
    const bundles = dsh?.profile?.bundles
    return Array.isArray(bundles) ? bundles.filter((item): item is string => typeof item === 'string') : []
  }

  let created = false
  let manifest = readJson<unknown>(manifestPath)
  if (!manifest) {
    settings.logger(`profile ${settings.profile} 不存在，初始化：${profileDir}`)
    const init = runDsh(settings, ['plugin', '--profile', settings.profile, 'list'])
    if (init.status !== 0) {
      throw new LaunchError(
        'DSH_PROFILE_INIT_FAILED',
        `初始化 profile ${settings.profile} 失败（exit ${String(init.status)}）：${redactSecrets(init.stderr || init.stdout).slice(0, 2000)}`,
        '检查 dsh 版本与 DSH_HOME 权限。',
      )
    }
    created = true
    manifest = readJson<unknown>(manifestPath)
    if (!manifest) {
      throw new LaunchError(
        'DSH_PROFILE_INIT_FAILED',
        `profile ${settings.profile} 初始化后仍没有 ${manifestPath}`,
        '删掉该 DSH_HOME 重试，或确认 dsh 版本。',
      )
    }
  }

  let installed = false
  if (!bundlesOf(manifest).includes(BUNDLE_NAME)) {
    settings.logger(`安装 ${BUNDLE_NAME} 到 profile ${settings.profile}`)
    const add = runDsh(settings, ['plugin', '--profile', settings.profile, 'add', PLUGIN_DIR])
    if (add.status !== 0) {
      throw new LaunchError(
        'DSH_PLUGIN_INSTALL_FAILED',
        `安装 driver bundle 失败（exit ${String(add.status)}）：${redactSecrets(add.stderr || add.stdout).slice(0, 2000)}`,
        '确认 driver/plugin 的 package.json、cordis.patch.yml、index.js 存在且 dsh 可读。',
      )
    }
    installed = true
    manifest = readJson<unknown>(manifestPath)
  }

  const bundles = bundlesOf(manifest)
  if (!bundles.includes(BUNDLE_NAME)) {
    throw new LaunchError(
      'DSH_PLUGIN_INSTALL_FAILED',
      `profile ${settings.profile} 的 bundles 里仍没有 ${BUNDLE_NAME}：${JSON.stringify(bundles)}`,
      '检查 dsh plugin add 的输出与 profile 权限。',
    )
  }
  return { profile: settings.profile, profileDir, created, installed, bundles, patch }
}

// ---------------------------------------------------------------------------
// 启动 / 停止
// ---------------------------------------------------------------------------

async function waitForReady(
  settings: NormalizedOptions,
  child: ChildProcess,
): Promise<ReadyRecord> {
  const deadline = Date.now() + settings.timeoutMs
  for (;;) {
    if (child.exitCode !== null || child.signalCode !== null) {
      throw new LaunchError(
        'DSH_EXITED',
        `dsh Host 在 ready 之前退出（code=${String(child.exitCode)}, signal=${String(child.signalCode)}）；host.log 尾部：\n${tail(settings.hostLog)}`,
        '看 host.log 里的插件报错；常见原因是 profile 未装好或 dsh 版本不匹配。',
      )
    }
    const record = readJson<ReadyRecord>(settings.readyFile)
    if (
      record &&
      record.agentId === settings.agent.id &&
      (record.pid === child.pid || record.pid === undefined) &&
      typeof record.sessionId === 'string' &&
      record.sessionId
    ) {
      return record
    }
    if (Date.now() > deadline) {
      throw new LaunchError(
        'DSH_READY_TIMEOUT',
        `等待 ${settings.readyFile} 超时（${settings.timeoutMs}ms）；host.log 尾部：\n${tail(settings.hostLog)}`,
        `确认 hub 正在监听 ${settings.hubSocket} 且会回 hello_result / ready_result。`,
      )
    }
    await sleep(50)
  }
}

/**
 * 停止一个 Host：SIGTERM，超时升级 SIGKILL。
 * @returns 'sigterm' | 'sigkill' | 'not-running'
 */
export async function stopAgentHost(
  pid: number,
  options: { timeoutMs?: number; logger?: (line: string) => void } = {},
): Promise<'sigterm' | 'sigkill' | 'not-running'> {
  const timeoutMs = positiveInt(options.timeoutMs, 10000)
  const logger = options.logger ?? (() => {})
  if (!isAlive(pid)) return 'not-running'
  try {
    process.kill(pid, 'SIGTERM')
  } catch {
    return 'not-running'
  }
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (!isAlive(pid)) return 'sigterm'
    await sleep(50)
  }
  logger(`host pid=${pid} 在 SIGTERM 后 ${timeoutMs}ms 未退出，发送 SIGKILL`)
  try {
    process.kill(pid, 'SIGKILL')
  } catch {
    return 'sigterm'
  }
  const hardDeadline = Date.now() + 3000
  while (Date.now() < hardDeadline) {
    if (!isAlive(pid)) break
    await sleep(50)
  }
  return 'sigkill'
}

/**
 * 拉起一个 agent 的 DSH Host，等它接上 hub 并写出 ready.json。
 * 成功返回 pid / sessionId；失败会杀掉子进程并抛 LaunchError。
 */
export async function launchAgent(options: LaunchOptions): Promise<LaunchResult> {
  const settings = normalizeOptions(options)
  if (settings.hubSocket.length > 103) {
    settings.logger(`warning: unix socket 路径 ${settings.hubSocket.length} 字节，接近 macOS 104 上限`)
  }
  fs.mkdirSync(settings.agentDir, { recursive: true, mode: 0o700 })
  chmodQuiet(settings.agentDir, 0o700)
  fs.mkdirSync(settings.cwd, { recursive: true, mode: 0o700 })
  fs.mkdirSync(settings.dshHome, { recursive: true, mode: 0o700 })
  // 上一次 Host 的 ready 标记不能骗过本次启动。
  fs.rmSync(settings.readyFile, { force: true })

  const profile = ensureProfile(settings)
  const env = buildHostEnv(settings)
  const args = buildDshArgs(settings)
  const command = [settings.dshBin, ...args]
  const outFd = fs.openSync(settings.hostLog, 'a', 0o600)
  chmodQuiet(settings.hostLog, 0o600)
  let child: ChildProcess
  try {
    child = spawn(settings.dshBin, args, {
      cwd: settings.agentDir,
      env,
      // Host 必须比 launcher 活得久：hub/CLI 起 launcher 后会退出。
      detached: true,
      stdio: ['ignore', outFd, outFd],
    })
  } catch (error) {
    throw new LaunchError(
      'DSH_SPAWN_FAILED',
      `spawn dsh 失败：${(error as Error).message}`,
      '确认 dsh 可执行，且 agentDir/host.log 可写。',
    )
  } finally {
    fs.closeSync(outFd)
  }
  const pid = child.pid
  if (!pid) {
    throw new LaunchError('DSH_SPAWN_FAILED', `spawn ${settings.dshBin} ${args.join(' ')} 没有 pid`)
  }
  child.unref()
  fs.writeFileSync(settings.hostPidFile, `${pid}\n`, { mode: 0o600 })
  chmodQuiet(settings.hostPidFile, 0o600)
  settings.logger(`spawned dsh ${args.join(' ')} pid=${pid} dshHome=${settings.dshHome}`)

  let ready: ReadyRecord
  try {
    ready = await waitForReady(settings, child)
  } catch (error) {
    const stopped = await stopAgentHost(pid, { logger: settings.logger })
    const message = error instanceof Error ? error.message : String(error)
    if (error instanceof LaunchError) {
      error.message = `${message}\ncleanup: stopped host pid=${pid} (${stopped})`
      throw error
    }
    throw new LaunchError('DSH_READY_TIMEOUT', `${message}\ncleanup: stopped host pid=${pid} (${stopped})`)
  }

  settings.logger(`ready pid=${pid} session=${ready.sessionId} resumed=${ready.resumed === true}`)
  return {
    pid,
    agentId: settings.agent.id,
    agentName: settings.agent.name,
    role: settings.agent.role,
    sessionId: ready.sessionId,
    resumed: ready.resumed === true,
    recovery: ready.recovery ?? null,
    socketPath: settings.hubSocket,
    socketReady: true,
    dshHome: settings.dshHome,
    profile: profile.profile,
    profileDir: profile.profileDir,
    ready,
    readyFile: settings.readyFile,
    hostLog: settings.hostLog,
    hostPidFile: settings.hostPidFile,
    command,
    profilePatch: profile.patch,
    stop: () => stopAgentHost(pid, { logger: settings.logger }),
  }
}

// ---------------------------------------------------------------------------
// CLI（可选，便于手工验证与 hub/CLI 子进程调用）
// ---------------------------------------------------------------------------

function parseArgs(argv: string[]): Record<string, string | boolean> {
  const flags = new Set(['help', 'dry-run'])
  const args: Record<string, string | boolean> = {}
  for (let index = 0; index < argv.length; index += 1) {
    const token = argv[index]
    if (!token?.startsWith('--')) continue
    const eq = token.indexOf('=')
    const key = eq >= 0 ? token.slice(2, eq) : token.slice(2)
    if (eq >= 0) {
      args[key] = token.slice(eq + 1)
      continue
    }
    if (flags.has(key)) {
      args[key] = true
      continue
    }
    const next = argv[index + 1]
    if (next !== undefined && !next.startsWith('--')) {
      args[key] = next
      index += 1
    } else {
      args[key] = true
    }
  }
  return args
}

const USAGE = `用法：
  node driver/launch.ts --agent-id <id> --agent-name <name> --role leader|niuma \\
    --agent-dir <dir> --hub-socket <sock> --token <token> [选项]
  node driver/launch.ts --stop-pid <pid>

选项：
  --session-id <id>       恢复这个 DSH 会话，而不是新建
  --cwd <dir>             会话工作目录（默认 <agent-dir>/work）
  --dsh-home <dir>        独立 DSH_HOME（默认 <agent-dir>/dsh-home）
  --profile <name>        独立 profile（默认 ag）
  --provider <id>         模型 provider route
  --model <id>            模型 id
  --permission-mode <m>   DSH_PERMISSION_MODE
  --profile-patch <file>  预置到 profile 的 cordis.patch.yml（平台级模型路由等）
  --dsh-bin <path>        dsh 二进制（默认 DSH_BIN 或 PATH）
  --credentials-file <f>  从这里读 DEEPSEEK_API_KEY
  --timeout-ms <ms>       ready 超时（默认 120000）
  --dry-run               打印解析后的命令与环境（secret 脱敏）后退出
  --help                  本说明

环境回退：AG_HUB_SOCKET AG_AGENT_ID AG_AGENT_NAME AG_AGENT_TOKEN AG_AGENT_ROLE
AG_AGENT_DIR AG_SESSION_ID AG_CWD AG_PROVIDER AG_MODEL DSH_BIN DEEPSEEK_API_KEY
`

/** 供 CLI/手工验证使用；成功时 stdout 一行一个 JSON。 */
export async function main(argv = process.argv.slice(2)): Promise<number> {
  const args = parseArgs(argv)
  if (args.help) {
    process.stdout.write(`${USAGE}\n`)
    return 0
  }
  const emit = (payload: unknown): void => {
    process.stdout.write(`${JSON.stringify(payload)}\n`)
  }
  const logger = (line: string): void => {
    process.stderr.write(`[launch] ${redactSecrets(line)}\n`)
  }
  if (args['stop-pid'] !== undefined) {
    const pid = Number(args['stop-pid'])
    if (!Number.isInteger(pid) || pid <= 0) {
      emit({ event: 'error', message: `非法 --stop-pid：${String(args['stop-pid'])}` })
      return 2
    }
    const result = await stopAgentHost(pid, { logger })
    emit({ event: 'stopped', pid, result })
    return 0
  }

  const agent: LaunchAgentRecord = {
    id: String(args['agent-id'] ?? process.env.AG_AGENT_ID ?? ''),
    name: String(args['agent-name'] ?? process.env.AG_AGENT_NAME ?? args['agent-id'] ?? ''),
    role: (args.role ?? process.env.AG_AGENT_ROLE ?? 'leader') === 'niuma' ? 'niuma' : 'leader',
    agentDir: String(args['agent-dir'] ?? process.env.AG_AGENT_DIR ?? ''),
  }
  const options: LaunchOptions = {
    agent,
    hubSocket: String(args['hub-socket'] ?? process.env.AG_HUB_SOCKET ?? ''),
    token: String(args.token ?? process.env.AG_AGENT_TOKEN ?? ''),
    sessionId: args['session-id'] !== undefined ? String(args['session-id']) : undefined,
    cwd: args.cwd !== undefined ? String(args.cwd) : undefined,
    dshHome: args['dsh-home'] !== undefined ? String(args['dsh-home']) : undefined,
    profile: args.profile !== undefined ? String(args.profile) : undefined,
    provider: args.provider !== undefined ? String(args.provider) : undefined,
    model: args.model !== undefined ? String(args.model) : undefined,
    permissionMode: args['permission-mode'] !== undefined ? String(args['permission-mode']) : undefined,
    profilePatch: args['profile-patch'] !== undefined ? String(args['profile-patch']) : undefined,
    dshBin: args['dsh-bin'] !== undefined ? String(args['dsh-bin']) : undefined,
    credentialsFile: args['credentials-file'] !== undefined ? String(args['credentials-file']) : undefined,
    timeoutMs: args['timeout-ms'] !== undefined ? Number(args['timeout-ms']) : undefined,
    logger,
  }

  try {
    const settings = normalizeOptions(options)
    if (args['dry-run'] === true) {
      const env = buildHostEnv(settings)
      const redacted = { ...env, AG_AGENT_TOKEN: '<redacted>', DEEPSEEK_API_KEY: env.DEEPSEEK_API_KEY ? '<redacted>' : undefined }
      emit({
        event: 'dry-run',
        command: [settings.dshBin, ...buildDshArgs(settings)],
        cwd: settings.agentDir,
        dshHome: settings.dshHome,
        profile: settings.profile,
        profileDir: path.join(settings.dshHome, 'profiles', settings.profile),
        profilePatch: settings.profilePatchFile || null,
        pluginDir: PLUGIN_DIR,
        env: redacted,
      })
      return 0
    }
    const started = await launchAgent(options)
    emit({
      event: 'ready',
      agentId: started.agentId,
      agentName: started.agentName,
      role: started.role,
      pid: started.pid,
      sessionId: started.sessionId,
      resumed: started.resumed,
      recovery: started.recovery,
      socketPath: started.socketPath,
      socketReady: started.socketReady,
      dshHome: started.dshHome,
      profile: started.profile,
      profileDir: started.profileDir,
      profilePatch: started.profilePatch,
      readyFile: started.readyFile,
      hostLog: started.hostLog,
    })
    return 0
  } catch (error) {
    const message = redactSecrets(error instanceof Error ? error.message : String(error))
    const payload: Record<string, unknown> = { event: 'error', agentId: agent.id || null, message }
    if (error instanceof LaunchError) payload.error = error.toJSON()
    emit(payload)
    logger(message)
    return 1
  }
}

const isMain = process.argv[1] !== undefined && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url
if (isMain) {
  main()
    .then((code) => {
      process.exitCode = code
    })
    .catch((error: unknown) => {
      console.error(`[launch] fatal: ${error instanceof Error ? (error.stack ?? error.message) : String(error)}`)
      process.exitCode = 1
    })
}

/** 供测试使用：ready 标记路径。 */
export function readyFileFor(agentDir: string): string {
  return path.join(path.resolve(agentDir), READY_FILE)
}

/** 供测试使用：检查 ready 标记（不做 hub 握手）。 */
export function readReadyRecord(agentDir: string): ReadyRecord | null {
  return readJson<ReadyRecord>(readyFileFor(agentDir))
}
