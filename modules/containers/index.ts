// 模块：containers —— 项目容器服务：镜像构建、容器生命周期、exec、日志、端口段。
//
// 边界（docs/mvp.md 第三部分 5.1、docs/design-runtime-env.md §2.5）：
//   - 只碰 images / containers 两张表与模块自己的 container_project_configs 表；
//   - 不 import 其他业务模块；docker 只通过参数数组调用（spawn / execFile，不经 shell）；
//   - 项目配置（镜像前缀、端口段、资源默认值、工作目录、clone 仓库地址）先存在模块表里，
//     等 work 模块的项目配置成型后迁移过去（这里是占位实现）。
//
// 用法：hub 启动时 openStore 后调用 initContainers(store)；之后直接用导出的函数。
// 测试可以注入 runner 来验证 docker 命令拼装，或用 detectDocker() 判断是否跳过真机测试。
//
// 两种代码来源：
//   - mount：把宿主机项目目录挂进容器；source 必须位于项目工作目录内；
//   - clone：容器启动后 clone 项目仓库到 workdir 并 checkout ref，需要配置 repoUrl。

import { execFile } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { Container, Image } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'containers'

// ---------------------------------------------------------------------------
// 错误
// ---------------------------------------------------------------------------

export type ContainerErrorCode =
  | 'NOT_INITIALIZED'
  | 'VALIDATION_ERROR'
  | 'PROJECT_DISABLED'
  | 'DOCKER_UNAVAILABLE'
  | 'DOCKER_FAILED'
  | 'DOCKER_TIMEOUT'
  | 'IMAGE_NOT_FOUND'
  | 'IMAGE_IN_USE'
  | 'DEFAULT_IMAGE_MISSING'
  | 'DOCKERFILE_MISSING'
  | 'CONTEXT_MISSING'
  | 'WORKSPACE_MISSING'
  | 'CONTAINER_NOT_FOUND'
  | 'PORT_RANGE_INVALID'
  | 'PORT_RANGE_EXHAUSTED'
  | 'PORT_NOT_AVAILABLE'
  | 'REPO_URL_MISSING'
  | 'MOUNT_NOT_ALLOWED'
  | 'UNSUPPORTED_MODE'

export interface ContainerErrorPayload {
  ok: false
  error: {
    code: ContainerErrorCode
    message: string
    hint: string
    retryable: boolean
  }
}

export interface ContainerErrorOptions {
  hint?: string
  retryable?: boolean
  details?: Record<string, unknown>
  cause?: unknown
}

export class ContainerError extends Error {
  readonly code: ContainerErrorCode
  readonly hint: string
  readonly retryable: boolean
  readonly details: Record<string, unknown>

  constructor(code: ContainerErrorCode, message: string, options: ContainerErrorOptions = {}) {
    super(message, options.cause === undefined ? undefined : { cause: options.cause })
    this.name = 'ContainerError'
    this.code = code
    this.hint = options.hint ?? ''
    this.retryable = options.retryable ?? false
    this.details = options.details ?? {}
  }

  toPayload(): ContainerErrorPayload {
    return {
      ok: false,
      error: {
        code: this.code,
        message: this.message,
        hint: this.hint,
        retryable: this.retryable,
      },
    }
  }
}

export function isContainerError(error: unknown): error is ContainerError {
  return error instanceof ContainerError
}

// ---------------------------------------------------------------------------
// 初始化与上下文
// ---------------------------------------------------------------------------

export interface CommandResult {
  code: number
  stdout: string
  stderr: string
  timedOut: boolean
  spawnError?: string
}

export type DockerRunner = (args: string[], options?: { timeoutMs?: number }) => Promise<CommandResult>

export interface ContainersInitOptions {
  /** 项目工作目录的父目录；默认 <AG_HOME 或 ~/.agent-groups>/workspaces。 */
  homeDir?: string
  dockerBin?: string
  /** 测试注入用；默认真实执行 docker。 */
  runner?: DockerRunner
}

interface ContainersContext {
  store: Store
  homeDir: string
  dockerBin: string
  runner: DockerRunner
}

let bound: ContainersContext | undefined

const SCHEMA = `
CREATE TABLE IF NOT EXISTS container_project_configs (
  project_id TEXT PRIMARY KEY,
  config TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`

const DEFAULT_PORT_START = 41000
const DEFAULT_PORT_END = 41099
const DEFAULT_CPUS = 2
const DEFAULT_MEMORY = '2g'

function defaultHomeDir(): string {
  const home = process.env.AG_HOME ? path.resolve(process.env.AG_HOME) : path.join(os.homedir(), '.agent-groups')
  return path.join(home, 'workspaces')
}

function runProcess(file: string, args: string[], timeoutMs: number): Promise<CommandResult> {
  return new Promise((resolve) => {
    const child = execFile(
      file,
      args,
      { timeout: timeoutMs, maxBuffer: 16 * 1024 * 1024, encoding: 'utf8', windowsHide: true },
      (error, stdout, stderr) => {
        if (!error) {
          resolve({ code: 0, stdout, stderr, timedOut: false })
          return
        }
        const execError = error as NodeJS.ErrnoException & {
          code?: string | number
          killed?: boolean
          signal?: NodeJS.Signals
        }
        const spawnError = typeof execError.code === 'string' ? execError.code : undefined
        const timedOut = execError.killed === true || execError.signal === 'SIGTERM' || execError.signal === 'SIGKILL'
        resolve({
          code: timedOut ? 124 : typeof execError.code === 'number' ? execError.code : 1,
          stdout: typeof stdout === 'string' ? stdout : '',
          stderr: typeof stderr === 'string' && stderr !== '' ? stderr : execError.message,
          timedOut,
          ...(spawnError === 'ENOENT' ? { spawnError: 'ENOENT' } : {}),
        })
      },
    )
    child.on('error', () => {
      // callback 会收到同一个错误，这里兜底避免未捕获异常。
    })
  })
}

/** 真实 docker runner（参数数组，不经 shell）。 */
export function createDockerRunner(dockerBin = 'docker'): DockerRunner {
  return (args, options) => runProcess(dockerBin, args, options?.timeoutMs ?? 120_000)
}

/** 绑定存储、工作目录与 docker runner。hub 启动时调用一次。 */
export function initContainers(store: Store, options: ContainersInitOptions = {}): void {
  const homeDir = path.resolve(options.homeDir ?? defaultHomeDir())
  fs.mkdirSync(homeDir, { recursive: true })
  store.db.exec(SCHEMA)
  const dockerBin = options.dockerBin ?? process.env.AG_DOCKER_BIN ?? 'docker'
  bound = {
    store,
    homeDir: fs.realpathSync(homeDir),
    dockerBin,
    runner: options.runner ?? createDockerRunner(dockerBin),
  }
}

export function disposeContainers(): void {
  bound = undefined
}

function ctx(): ContainersContext {
  if (!bound) {
    throw new ContainerError('NOT_INITIALIZED', '[containers] 未初始化', {
      hint: '先调用 initContainers(store, { homeDir? })',
    })
  }
  return bound
}

function now(): string {
  return new Date().toISOString()
}

function newId(prefix: string): string {
  return `${prefix}_${randomUUID().replace(/-/g, '').slice(0, 12)}`
}

function str(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function requireText(value: unknown, field: string, hint?: string): string {
  if (typeof value !== 'string' || value.trim() === '') {
    throw new ContainerError('VALIDATION_ERROR', `${field} 必须是非空字符串`, {
      hint: hint ?? `请传入非空的 ${field}`,
    })
  }
  return value.trim()
}

function optionalInteger(value: unknown, field: string, min: number, max: number, fallback: number): number {
  if (value === undefined || value === null) return fallback
  if (typeof value !== 'number' || !Number.isInteger(value) || value < min || value > max) {
    throw new ContainerError('VALIDATION_ERROR', `${field} 必须是 ${min}–${max} 的整数`, {
      hint: `请传入 ${min} 到 ${max} 之间的整数`,
    })
  }
  return value
}

function optionalBoolean(value: unknown, fallback: boolean): boolean {
  return typeof value === 'boolean' ? value : fallback
}

// ---------------------------------------------------------------------------
// 项目配置（占位：先存模块表，后续迁到 work 的项目配置）
// ---------------------------------------------------------------------------

export interface PortRange {
  start: number
  end: number
}

export interface ProjectContainerConfig {
  enabled: boolean
  imagePrefix: string
  portRange: PortRange
  cpus: number
  memory: string
  allowNetwork: boolean
  defaultImage?: string
  repoUrl?: string
  /** 项目工作目录；mount 的 source 必须在它下面，build 默认也用它作 context。 */
  rootDir: string
}

export interface ProjectContainerConfigPatch {
  enabled?: boolean
  imagePrefix?: string
  portRange?: PortRange
  cpus?: number
  memory?: string
  allowNetwork?: boolean
  defaultImage?: string
  repoUrl?: string
  rootDir?: string
}

interface ProjectConfigRow {
  project_id: string
  config: string
  updated_at: string
}

const PROJECT_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/
const TAG_RE = /^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/
// 允许 registry:port/namespace/name 形式的仓库名前缀。
const REPOSITORY_RE =
  /^(?:[a-z0-9][a-z0-9.-]*(?::[0-9]+)?\/)?(?:[a-z0-9]+(?:[._-][a-z0-9]+)*\/)*[a-z0-9]+(?:[._-][a-z0-9]+)*$/
const MEMORY_RE = /^\d+(?:\.\d+)?[bkmgBKMG]?$/
const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
const CLONE_REF_RE = /^[A-Za-z0-9][A-Za-z0-9._/-]{0,200}$/

function requireProjectId(value: unknown): string {
  if (typeof value !== 'string' || !PROJECT_ID_RE.test(value)) {
    throw new ContainerError('VALIDATION_ERROR', 'projectId 不合法', {
      hint: 'projectId 只能用字母数字开头，包含字母数字、点、下划线、连字符，最长 64',
    })
  }
  return value
}

function sanitizeImagePrefix(projectId: string): string {
  const cleaned = projectId
    .toLowerCase()
    .replace(/[^a-z0-9._/-]+/g, '-')
    .replace(/^[^a-z0-9]+/, '')
    .replace(/-{2,}/g, '-')
    .replace(/[-._]+$/, '')
  if (cleaned !== '' && REPOSITORY_RE.test(cleaned)) return cleaned
  return `project-${createHash('sha1').update(projectId).digest('hex').slice(0, 8)}`
}

function validateImageTag(value: unknown): string {
  const tag = requireText(value, 'tag')
  if (!TAG_RE.test(tag)) {
    throw new ContainerError('VALIDATION_ERROR', `不合法镜像标签：${tag}`, {
      hint: '标签只能包含字母数字、点、下划线、连字符，不能以 . 或 - 开头，最长 128',
    })
  }
  return tag
}

function validateImagePrefix(value: unknown): string {
  const prefix = requireText(value, 'imagePrefix').replace(/\/+$/, '')
  if (prefix.length > 200 || !REPOSITORY_RE.test(prefix)) {
    throw new ContainerError('VALIDATION_ERROR', `不合法镜像前缀：${prefix}`, {
      hint: '镜像仓库名只能小写，可带 registry[:port]/namespace，例如 demo 或 harbor.example/team/app',
    })
  }
  return prefix
}

function validatePortRange(value: unknown): PortRange {
  if (typeof value !== 'object' || value === null) {
    throw new ContainerError('PORT_RANGE_INVALID', 'portRange 必须是 { start, end }', {
      hint: '例如 { start: 41000, end: 41099 }',
    })
  }
  const record = value as Record<string, unknown>
  const start = record['start']
  const end = record['end']
  if (
    typeof start !== 'number' ||
    typeof end !== 'number' ||
    !Number.isInteger(start) ||
    !Number.isInteger(end) ||
    start < 1 ||
    end > 65535 ||
    start > end
  ) {
    throw new ContainerError('PORT_RANGE_INVALID', 'portRange 不合法', {
      hint: 'start/end 必须是 1–65535 的整数，且 start ≤ end',
    })
  }
  if (end - start + 1 > 1000) {
    throw new ContainerError('PORT_RANGE_INVALID', 'portRange 太大', {
      hint: '单个项目最多分配 1000 个端口（设计建议 10 个一段）',
    })
  }
  return { start, end }
}

function validateCpus(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value <= 0 || value > 64) {
    throw new ContainerError('VALIDATION_ERROR', 'cpus 必须是 (0, 64] 的数字', {
      hint: '例如 1、1.5、2；不要超过宿主机核数太多',
    })
  }
  return value
}

function validateMemory(value: unknown): string {
  const memory = requireText(value, 'memory')
  if (!MEMORY_RE.test(memory)) {
    throw new ContainerError('VALIDATION_ERROR', `不合法内存上限：${memory}`, {
      hint: "例如 '512m'、'2g'、'1073741824'",
    })
  }
  return memory
}

function validateRootDir(value: unknown): string {
  const rootDir = path.resolve(requireText(value, 'rootDir'))
  if (fs.existsSync(rootDir) && !fs.statSync(rootDir).isDirectory()) {
    throw new ContainerError('VALIDATION_ERROR', `rootDir 不是目录：${rootDir}`)
  }
  fs.mkdirSync(rootDir, { recursive: true })
  return fs.realpathSync(rootDir)
}

function validateRepoUrl(value: unknown): string {
  const repoUrl = requireText(value, 'repoUrl')
  if (/[\s\0"'`$;&|<>]/.test(repoUrl)) {
    throw new ContainerError('VALIDATION_ERROR', 'repoUrl 包含不支持的字符', {
      hint: '支持 https://、ssh://、git@host:path 形式的地址',
    })
  }
  if (!/^(?:https?:\/\/|ssh:\/\/|git:\/\/|git@)/.test(repoUrl)) {
    throw new ContainerError('VALIDATION_ERROR', `repoUrl 格式不支持：${repoUrl}`, {
      hint: '支持 https://、ssh://、git://、git@host:path',
    })
  }
  if (repoUrl.length > 2000) {
    throw new ContainerError('VALIDATION_ERROR', 'repoUrl 太长')
  }
  return repoUrl
}

export function defaultProjectConfig(projectId: string): ProjectContainerConfig {
  const id = requireProjectId(projectId)
  const context = ctx()
  return {
    enabled: true,
    imagePrefix: sanitizeImagePrefix(id),
    portRange: { start: DEFAULT_PORT_START, end: DEFAULT_PORT_END },
    cpus: DEFAULT_CPUS,
    memory: DEFAULT_MEMORY,
    allowNetwork: true,
    rootDir: path.join(context.homeDir, id),
  }
}

function parseStoredConfig(projectId: string, raw: string): ProjectContainerConfig {
  const base = defaultProjectConfig(projectId)
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return base
  }
  if (typeof parsed !== 'object' || parsed === null) return base
  const record = parsed as Record<string, unknown>
  const merged: ProjectContainerConfig = {
    enabled: typeof record['enabled'] === 'boolean' ? record['enabled'] : base.enabled,
    imagePrefix: typeof record['imagePrefix'] === 'string' ? record['imagePrefix'] : base.imagePrefix,
    portRange:
      typeof record['portRange'] === 'object' && record['portRange'] !== null
        ? (record['portRange'] as PortRange)
        : base.portRange,
    cpus: typeof record['cpus'] === 'number' ? record['cpus'] : base.cpus,
    memory: typeof record['memory'] === 'string' ? record['memory'] : base.memory,
    allowNetwork: typeof record['allowNetwork'] === 'boolean' ? record['allowNetwork'] : base.allowNetwork,
    rootDir: typeof record['rootDir'] === 'string' ? record['rootDir'] : base.rootDir,
  }
  if (typeof record['defaultImage'] === 'string' && record['defaultImage'] !== '') {
    merged.defaultImage = record['defaultImage']
  }
  if (typeof record['repoUrl'] === 'string' && record['repoUrl'] !== '') {
    merged.repoUrl = record['repoUrl']
  }
  return merged
}

function persistConfig(projectId: string, config: ProjectContainerConfig): void {
  const context = ctx()
  context.store.db
    .prepare(
      `INSERT INTO container_project_configs (project_id, config, updated_at) VALUES (?, ?, ?)
       ON CONFLICT(project_id) DO UPDATE SET config = excluded.config, updated_at = excluded.updated_at`,
    )
    .run(projectId, JSON.stringify(config), now())
}

export function getProjectConfig(projectId: string): ProjectContainerConfig {
  const context = ctx()
  const id = requireProjectId(projectId)
  const row = context.store.db
    .prepare('SELECT project_id, config, updated_at FROM container_project_configs WHERE project_id = ?')
    .get(id) as unknown as ProjectConfigRow | undefined
  return row ? parseStoredConfig(id, row.config) : defaultProjectConfig(id)
}

/** 更新项目容器配置（部分字段）。 */
export function setProjectConfig(projectId: string, patch: ProjectContainerConfigPatch): ProjectContainerConfig {
  const id = requireProjectId(projectId)
  const current = getProjectConfig(id)
  const next: ProjectContainerConfig = { ...current }

  if (patch.enabled !== undefined) {
    if (typeof patch.enabled !== 'boolean') {
      throw new ContainerError('VALIDATION_ERROR', 'enabled 必须是布尔值')
    }
    next.enabled = patch.enabled
  }
  if (patch.imagePrefix !== undefined) next.imagePrefix = validateImagePrefix(patch.imagePrefix)
  if (patch.portRange !== undefined) next.portRange = validatePortRange(patch.portRange)
  if (patch.cpus !== undefined) next.cpus = validateCpus(patch.cpus)
  if (patch.memory !== undefined) next.memory = validateMemory(patch.memory)
  if (patch.allowNetwork !== undefined) {
    if (typeof patch.allowNetwork !== 'boolean') {
      throw new ContainerError('VALIDATION_ERROR', 'allowNetwork 必须是布尔值')
    }
    next.allowNetwork = patch.allowNetwork
  }
  if (patch.rootDir !== undefined) next.rootDir = validateRootDir(patch.rootDir)
  if (patch.defaultImage !== undefined) {
    if (patch.defaultImage === '') delete next.defaultImage
    else next.defaultImage = requireText(patch.defaultImage, 'defaultImage')
  }
  if (patch.repoUrl !== undefined) {
    if (patch.repoUrl === '') delete next.repoUrl
    else next.repoUrl = validateRepoUrl(patch.repoUrl)
  }

  persistConfig(id, next)
  // 配置里的 rootDir 就是项目工作目录；先建出来，mount/build 才有地方落。
  fs.mkdirSync(next.rootDir, { recursive: true })
  return next
}

// ---------------------------------------------------------------------------
// 端口分配
// ---------------------------------------------------------------------------

export interface PortMapping {
  containerPort: number
  hostPort: number
}

export interface PortRequest {
  containerPort: number
  hostPort?: number
}

function validatePortNumber(value: unknown, field: string): number {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < 1 || value > 65535) {
    throw new ContainerError('VALIDATION_ERROR', `${field} 必须是 1–65535 的整数`, {
      hint: '端口号范围 1–65535',
    })
  }
  return value
}

/** 纯函数：在 portRange 内为每个容器端口分配一个宿主端口。 */
export function allocateHostPorts(
  range: PortRange,
  used: Iterable<number>,
  requests: readonly PortRequest[],
): PortMapping[] {
  const normalizedRange = validatePortRange(range)
  const usedPorts = new Set<number>(used)
  const seenContainerPorts = new Set<number>()
  const mappings: PortMapping[] = []

  for (const request of requests) {
    const containerPort = validatePortNumber(request.containerPort, 'ports.containerPort')
    if (seenContainerPorts.has(containerPort)) {
      throw new ContainerError('VALIDATION_ERROR', `容器端口重复：${containerPort}`, {
        hint: '同一容器端口只声明一次',
      })
    }
    seenContainerPorts.add(containerPort)

    if (request.hostPort !== undefined) {
      const hostPort = validatePortNumber(request.hostPort, 'ports.hostPort')
      if (hostPort < normalizedRange.start || hostPort > normalizedRange.end) {
        throw new ContainerError('PORT_NOT_AVAILABLE', `宿主端口 ${hostPort} 不在项目端口段内`, {
          hint: `项目端口段：${normalizedRange.start}-${normalizedRange.end}`,
          details: { portRange: normalizedRange },
        })
      }
      if (usedPorts.has(hostPort)) {
        throw new ContainerError('PORT_NOT_AVAILABLE', `宿主端口 ${hostPort} 已被占用`, {
          hint: '让平台自动分配，或换一个端口',
          details: { port: hostPort },
        })
      }
      usedPorts.add(hostPort)
      mappings.push({ containerPort, hostPort })
      continue
    }

    let hostPort = normalizedRange.start
    while (hostPort <= normalizedRange.end && usedPorts.has(hostPort)) hostPort += 1
    if (hostPort > normalizedRange.end) {
      throw new ContainerError('PORT_RANGE_EXHAUSTED', `项目端口段已用尽：${normalizedRange.start}-${normalizedRange.end}`, {
        hint: '销毁不用的容器，或在项目配置里扩大端口段',
        details: { portRange: normalizedRange },
      })
    }
    usedPorts.add(hostPort)
    mappings.push({ containerPort, hostPort })
  }

  return mappings
}

function normalizePortRequests(value: unknown): PortRequest[] {
  if (value === undefined || value === null) return []
  if (!Array.isArray(value)) {
    throw new ContainerError('VALIDATION_ERROR', 'ports 必须是数组', {
      hint: '例如 [3000] 或 [{ containerPort: 3000, hostPort: 41000 }]',
    })
  }
  const requests: PortRequest[] = []
  for (const item of value) {
    if (typeof item === 'number') {
      requests.push({ containerPort: validatePortNumber(item, 'ports') })
      continue
    }
    if (typeof item !== 'object' || item === null) {
      throw new ContainerError('VALIDATION_ERROR', 'ports 的元素必须是数字或 { containerPort, hostPort? }')
    }
    const record = item as Record<string, unknown>
    const request: PortRequest = { containerPort: validatePortNumber(record['containerPort'], 'ports.containerPort') }
    if (record['hostPort'] !== undefined && record['hostPort'] !== null) {
      request.hostPort = validatePortNumber(record['hostPort'], 'ports.hostPort')
    }
    requests.push(request)
  }
  return requests
}

interface ContainerRow {
  id: string
  project_id: string
  image_id: string
  mode: string
  ref: string | null
  status: string
  ports: string
  created_by: string
  created_at: string
}

function parsePortMappings(raw: unknown): PortMapping[] {
  if (typeof raw !== 'string' || raw === '') return []
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return []
  }
  if (!Array.isArray(parsed)) return []
  const mappings: PortMapping[] = []
  for (const item of parsed) {
    if (typeof item !== 'object' || item === null) continue
    const record = item as Record<string, unknown>
    if (typeof record['containerPort'] !== 'number' || typeof record['hostPort'] !== 'number') continue
    mappings.push({ containerPort: record['containerPort'], hostPort: record['hostPort'] })
  }
  return mappings
}

function usedHostPorts(projectId: string): number[] {
  const context = ctx()
  const rows = context.store.db
    .prepare(`SELECT ports FROM containers WHERE project_id = ? AND status <> 'removed'`)
    .all(projectId) as unknown as Array<{ ports: string }>
  const used: number[] = []
  for (const row of rows) {
    for (const mapping of parsePortMappings(row.ports)) used.push(mapping.hostPort)
  }
  return used
}

// ---------------------------------------------------------------------------
// docker 调用
// ---------------------------------------------------------------------------

function dockerUnavailable(result: CommandResult): ContainerError {
  return new ContainerError('DOCKER_UNAVAILABLE', 'docker 不可用', {
    hint: '确认 docker 已安装并启动（本机用 colima start）；也可以用 detectDocker() 先探测',
    details: { stderr: (result.stderr || result.stdout).trim().slice(-500) },
  })
}

function isDaemonUnavailable(message: string): boolean {
  return /cannot connect to the docker daemon|is the docker daemon running|docker daemon is not running|error during connect/i.test(
    message,
  )
}

async function runDocker(context: ContainersContext, args: string[], timeoutMs = 120_000): Promise<CommandResult> {
  let result: CommandResult
  try {
    result = await context.runner(args, { timeoutMs })
  } catch (error) {
    throw new ContainerError('DOCKER_FAILED', `调用 docker 失败：${error instanceof Error ? error.message : String(error)}`, {
      hint: '确认 docker 可用；稍后重试',
      retryable: true,
      cause: error,
    })
  }
  if (result.spawnError === 'ENOENT') {
    throw new ContainerError('DOCKER_UNAVAILABLE', '找不到 docker 可执行文件', {
      hint: '安装 docker，或用 initContainers(store, { dockerBin }) 指定路径',
    })
  }
  if (result.timedOut) {
    throw new ContainerError('DOCKER_TIMEOUT', `docker ${args[0] ?? ''} 执行超时`, {
      hint: '命令可能卡在拉镜像 / 构建；稍后重试或加长超时',
      retryable: true,
      details: { args },
    })
  }
  if (result.code !== 0 && isDaemonUnavailable(result.stderr)) {
    throw dockerUnavailable(result)
  }
  return result
}

function dockerFailure(result: CommandResult, action: string): ContainerError {
  const detail = (result.stderr || result.stdout).trim()
  return new ContainerError('DOCKER_FAILED', detail ? `${action}失败：${detail.slice(-2000)}` : `${action}失败`, {
    hint: '看 docker 输出定位问题；镜像构建失败通常是 Dockerfile 或网络',
    details: { exitCode: result.code },
  })
}

function dockerName(containerId: string): string {
  return `ag_${containerId}`
}

// ---------------------------------------------------------------------------
// 镜像
// ---------------------------------------------------------------------------

export interface ImageInfo extends Image {
  /** 完整镜像引用（tag 列存的就是它）。 */
  reference: string
}

interface ImageRow {
  id: string
  project_id: string
  tag: string
  ref: string | null
  created_at: string
}

const IMAGE_COLUMNS = 'id, project_id, tag, ref, created_at'

function rowToImage(row: ImageRow): ImageInfo {
  const image: ImageInfo = {
    id: row.id,
    projectId: row.project_id,
    tag: row.tag,
    reference: row.tag,
    createdAt: row.created_at,
  }
  if (row.ref) image.ref = row.ref
  return image
}

function findImageRow(projectId: string, config: ProjectContainerConfig, reference: string): ImageRow | undefined {
  const context = ctx()
  const byId = context.store.db
    .prepare(`SELECT ${IMAGE_COLUMNS} FROM images WHERE id = ? AND project_id = ?`)
    .get(reference, projectId) as unknown as ImageRow | undefined
  if (byId) return byId

  const rows = context.store.db
    .prepare(`SELECT ${IMAGE_COLUMNS} FROM images WHERE project_id = ? ORDER BY created_at DESC`)
    .all(projectId) as unknown as ImageRow[]
  const full = reference.includes(':') ? reference : `${config.imagePrefix}:${reference}`
  return rows.find((row) => row.tag === reference || row.tag === full)
}

function resolveImage(projectId: string, config: ProjectContainerConfig, requested: unknown): ImageRow {
  const reference = requested === undefined || requested === null || requested === '' ? config.defaultImage : requested
  if (reference === undefined || reference === null || reference === '') {
    throw new ContainerError('DEFAULT_IMAGE_MISSING', '没有指定镜像，项目也没有默认镜像', {
      hint: '先 image_build 构建镜像，或 setProjectConfig 设置 defaultImage',
    })
  }
  const row = findImageRow(projectId, config, requireText(reference, 'image'))
  if (!row) {
    throw new ContainerError('IMAGE_NOT_FOUND', `找不到镜像：${String(reference)}`, {
      hint: '先用 image_build 构建；也可以用 listImages 查镜像 id',
    })
  }
  return row
}

export interface BuildImageInput {
  projectId: string
  tag: string
  /** 构建上下文；默认项目 rootDir，必须在项目工作目录内。 */
  context?: string
  /** Dockerfile 路径；默认 <context>/Dockerfile。 */
  dockerfile?: string
  /** 只作标签记录（当前不自动 checkout；调用方应先把代码放到 context）。 */
  ref?: string
  buildArgs?: Record<string, string>
  noCache?: boolean
  platform?: string
}

export interface BuildCommandInput {
  projectId: string
  reference: string
  context: string
  dockerfile: string
  ref?: string
  buildArgs?: Record<string, string>
  noCache?: boolean
  platform?: string
}

/** 纯函数：拼 docker build 参数（不含 docker 本身）。 */
export function composeDockerBuildArgs(input: BuildCommandInput): string[] {
  const args = [
    'build',
    '-f',
    input.dockerfile,
    '-t',
    input.reference,
    '--label',
    'ag.manager=agent-groups',
    '--label',
    `ag.project=${input.projectId}`,
    '--label',
    `ag.image=${input.reference}`,
  ]
  if (input.ref !== undefined) args.push('--label', `ag.ref=${input.ref}`)
  for (const [key, value] of Object.entries(input.buildArgs ?? {})) {
    args.push('--build-arg', `${key}=${value}`)
  }
  if (input.noCache === true) args.push('--no-cache')
  if (input.platform !== undefined) args.push('--platform', input.platform)
  args.push(input.context)
  return args
}

function validateBuildArgs(value: unknown): Record<string, string> {
  if (value === undefined || value === null) return {}
  if (typeof value !== 'object' || Array.isArray(value)) {
    throw new ContainerError('VALIDATION_ERROR', 'buildArgs 必须是对象', {
      hint: '例如 { NODE_ENV: "production" }',
    })
  }
  const result: Record<string, string> = {}
  for (const [key, raw] of Object.entries(value as Record<string, unknown>)) {
    if (!/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(key)) {
      throw new ContainerError('VALIDATION_ERROR', `buildArgs 的键不合法：${key}`)
    }
    if (typeof raw !== 'string' && typeof raw !== 'number' && typeof raw !== 'boolean') {
      throw new ContainerError('VALIDATION_ERROR', `buildArgs.${key} 必须是字符串、数字或布尔值`)
    }
    result[key] = String(raw)
  }
  return result
}

function ensureInsideProject(context: ContainersContext, config: ProjectContainerConfig, target: string, what: string): string {
  const root = validateRootDir(config.rootDir)
  const real = fs.realpathSync(target)
  const relative = path.relative(root, real)
  if (relative.startsWith('..') || path.isAbsolute(relative)) {
    throw new ContainerError('VALIDATION_ERROR', `${what} 必须位于项目工作目录内`, {
      hint: `项目工作目录：${root}`,
      details: { rootDir: root },
    })
  }
  return real
}

/** 默认构建上下文：项目工作目录下的 repo/（workspace 模块的默认布局），没有就用项目根目录。 */
function defaultBuildContext(config: ProjectContainerConfig): string {
  const repo = path.join(config.rootDir, 'repo')
  return fs.existsSync(repo) && fs.statSync(repo).isDirectory() ? repo : config.rootDir
}

/** 用项目代码构建镜像并打标签（docker build）。 */
export async function buildImage(input: BuildImageInput): Promise<ImageInfo> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const config = getProjectConfig(projectId)
  if (!config.enabled) {
    throw new ContainerError('PROJECT_DISABLED', `项目 ${projectId} 没有启用容器服务`, {
      hint: '先 setProjectConfig(projectId, { enabled: true })',
    })
  }

  const tag = validateImageTag(input.tag)
  const prefix = validateImagePrefix(config.imagePrefix)
  const reference = `${prefix}:${tag}`
  if (reference.length > 255) {
    throw new ContainerError('VALIDATION_ERROR', '镜像引用太长（上限 255 字符）')
  }

  const ref = input.ref === undefined ? undefined : requireText(input.ref, 'ref')
  if (ref !== undefined && !CLONE_REF_RE.test(ref)) {
    throw new ContainerError('VALIDATION_ERROR', `ref 不合法：${ref}`, { hint: '分支名 / tag / commit sha' })
  }
  const buildArgs = validateBuildArgs(input.buildArgs)
  const noCache = optionalBoolean(input.noCache, false)
  const platform = input.platform === undefined ? undefined : requireText(input.platform, 'platform')
  if (platform !== undefined && !/^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$/.test(platform)) {
    throw new ContainerError('VALIDATION_ERROR', `platform 不合法：${platform}`, { hint: "例如 'linux/arm64'" })
  }

  const requestedContext = input.context === undefined ? defaultBuildContext(config) : requireText(input.context, 'context')
  const absoluteContext = path.resolve(requestedContext)
  if (!fs.existsSync(absoluteContext) || !fs.statSync(absoluteContext).isDirectory()) {
    throw new ContainerError('CONTEXT_MISSING', `构建上下文不存在或不是目录：${absoluteContext}`, {
      hint: '先把代码放到项目工作目录，或显式传 context',
    })
  }
  const buildContext = ensureInsideProject(context, config, absoluteContext, '构建上下文')

  const dockerfileInput = input.dockerfile === undefined ? 'Dockerfile' : requireText(input.dockerfile, 'dockerfile')
  const dockerfile = path.resolve(buildContext, dockerfileInput)
  if (!fs.existsSync(dockerfile) || !fs.statSync(dockerfile).isFile()) {
    throw new ContainerError('DOCKERFILE_MISSING', `找不到 Dockerfile：${dockerfile}`, {
      hint: '在项目里写 Dockerfile，或用 dockerfile 参数指定路径',
    })
  }

  const args = composeDockerBuildArgs({
    projectId,
    reference,
    context: buildContext,
    dockerfile,
    ...(ref === undefined ? {} : { ref }),
    buildArgs,
    noCache,
    ...(platform === undefined ? {} : { platform }),
  })
  const result = await runDocker(context, args, 10 * 60_000)
  if (result.code !== 0) throw dockerFailure(result, '镜像构建')

  const row: ImageRow = {
    id: newId('img'),
    project_id: projectId,
    tag: reference,
    ref: ref ?? null,
    created_at: now(),
  }
  context.store.db
    .prepare('INSERT INTO images (id, project_id, tag, ref, created_at) VALUES (?, ?, ?, ?, ?)')
    .run(row.id, row.project_id, row.tag, row.ref, row.created_at)
  return rowToImage(row)
}

export function listImages(projectId: string): ImageInfo[] {
  const context = ctx()
  const id = requireProjectId(projectId)
  const rows = context.store.db
    .prepare(`SELECT ${IMAGE_COLUMNS} FROM images WHERE project_id = ? ORDER BY created_at DESC`)
    .all(id) as unknown as ImageRow[]
  return rows.map(rowToImage)
}

/** 删除镜像：容器还在用（未 removed）时拒绝。 */
export async function removeImage(imageId: string): Promise<void> {
  const context = ctx()
  const id = requireText(imageId, 'imageId')
  const row = context.store.db
    .prepare(`SELECT ${IMAGE_COLUMNS} FROM images WHERE id = ?`)
    .get(id) as unknown as ImageRow | undefined
  if (!row) {
    throw new ContainerError('IMAGE_NOT_FOUND', `找不到镜像记录：${id}`, {
      hint: '用 listImages(projectId) 查镜像 id',
    })
  }

  const inUse = context.store.db
    .prepare(`SELECT COUNT(*) AS n FROM containers WHERE image_id = ? AND status <> 'removed'`)
    .get(id) as unknown as { n: number }
  if (Number(inUse.n) > 0) {
    throw new ContainerError('IMAGE_IN_USE', `镜像还被 ${Number(inUse.n)} 个容器使用`, {
      hint: '先 removeContainer 销毁这些容器',
      details: { containers: Number(inUse.n) },
    })
  }

  const result = await runDocker(context, ['rmi', '-f', row.tag], 120_000)
  if (result.code !== 0 && !/no such image/i.test(result.stderr)) {
    throw dockerFailure(result, '删除镜像')
  }
  context.store.db.prepare('DELETE FROM images WHERE id = ?').run(id)
}

// ---------------------------------------------------------------------------
// 容器
// ---------------------------------------------------------------------------

export interface MountSpec {
  source: string
  target: string
}

export interface CreateContainerInput {
  projectId: string
  createdBy: string
  image?: string
  mode: 'mount' | 'clone'
  mounts?: MountSpec[]
  /** clone 模式的 git ref；mount 模式仅作标签。 */
  ref?: string
  env?: Record<string, string>
  ports?: Array<number | { containerPort: number; hostPort?: number }>
  cpus?: number
  memory?: string
  workdir?: string
  command?: string[]
  /** 创建后是否立即启动，默认 true（设计：创建即启动）。 */
  start?: boolean
}

export interface ContainerInfo extends Container {
  dockerName: string
  portMappings: PortMapping[]
}

export interface CreateCommandInput {
  projectId: string
  containerId: string
  imageReference: string
  mode: Container['mode']
  createdBy: string
  mounts?: MountSpec[]
  env?: Record<string, string>
  portMappings?: PortMapping[]
  cpus?: number
  memory?: string
  workdir?: string
  allowNetwork: boolean
  ref?: string
  command?: string[]
}

/** 纯函数：拼 docker create 参数（不含 docker 本身）。 */
export function composeDockerCreateArgs(input: CreateCommandInput): string[] {
  const name = dockerName(input.containerId)
  const args = [
    'create',
    '--name',
    name,
    '--label',
    'ag.manager=agent-groups',
    '--label',
    `ag.project=${input.projectId}`,
    '--label',
    `ag.container=${input.containerId}`,
    '--label',
    `ag.mode=${input.mode}`,
    '--label',
    `ag.created_by=${input.createdBy}`,
  ]
  if (input.ref !== undefined) args.push('--label', `ag.ref=${input.ref}`)
  for (const mount of input.mounts ?? []) {
    args.push('-v', `${mount.source}:${mount.target}`)
  }
  for (const [key, value] of Object.entries(input.env ?? {})) {
    args.push('-e', `${key}=${value}`)
  }
  for (const mapping of input.portMappings ?? []) {
    args.push('-p', `${mapping.hostPort}:${mapping.containerPort}`)
  }
  if (input.cpus !== undefined) args.push('--cpus', String(input.cpus))
  if (input.memory !== undefined) args.push('--memory', input.memory)
  if (input.workdir !== undefined) args.push('--workdir', input.workdir)
  if (!input.allowNetwork) args.push('--network', 'none')
  args.push(input.imageReference)
  if (input.command !== undefined && input.command.length > 0) args.push(...input.command)
  return args
}

function validateContainerPath(value: unknown, field: string): string {
  const target = requireText(value, field)
  if (!target.startsWith('/')) {
    throw new ContainerError('VALIDATION_ERROR', `${field} 必须是容器内绝对路径`, {
      hint: "例如 '/workspace' 或 '/data'",
    })
  }
  const segments = target.split('/')
  if (segments.some((segment) => segment === '..') || target.includes('\0')) {
    throw new ContainerError('VALIDATION_ERROR', `${field} 不能包含 .. 或 NUL`)
  }
  return target
}

function normalizeMounts(config: ProjectContainerConfig, value: unknown): MountSpec[] {
  if (!Array.isArray(value) || value.length === 0) {
    throw new ContainerError('MOUNT_NOT_ALLOWED', 'mount 模式必须提供 mounts', {
      hint: '例如 [{ source: "repo", target: "/workspace" }]；source 必须在项目工作目录内',
    })
  }
  const root = validateRootDir(config.rootDir)
  const mounts: MountSpec[] = []
  const targets = new Set<string>()
  for (const item of value) {
    if (typeof item !== 'object' || item === null) {
      throw new ContainerError('VALIDATION_ERROR', 'mounts 的元素必须是 { source, target }')
    }
    const record = item as Record<string, unknown>
    const sourceInput = requireText(record['source'], 'mounts.source')
    const target = validateContainerPath(record['target'], 'mounts.target')
    if (targets.has(target)) {
      throw new ContainerError('VALIDATION_ERROR', `容器内挂载点重复：${target}`)
    }
    targets.add(target)

    const absoluteSource = path.isAbsolute(sourceInput) ? sourceInput : path.resolve(root, sourceInput)
    if (!fs.existsSync(absoluteSource)) {
      throw new ContainerError('VALIDATION_ERROR', `挂载源不存在：${absoluteSource}`, {
        hint: 'source 必须是项目工作目录里已存在的文件/目录',
      })
    }
    const realSource = fs.realpathSync(absoluteSource)
    const relative = path.relative(root, realSource)
    if (relative.startsWith('..') || path.isAbsolute(relative)) {
      throw new ContainerError('MOUNT_NOT_ALLOWED', `挂载源不在项目工作目录内：${realSource}`, {
        hint: `允许的根目录：${root}`,
        details: { rootDir: root },
      })
    }
    mounts.push({ source: realSource, target })
  }
  return mounts
}

function normalizeEnv(value: unknown, reserved: readonly string[] = []): Record<string, string> {
  if (value === undefined || value === null) return {}
  if (typeof value !== 'object' || Array.isArray(value)) {
    throw new ContainerError('VALIDATION_ERROR', 'env 必须是对象', {
      hint: '例如 { NODE_ENV: "test" }',
    })
  }
  const env: Record<string, string> = {}
  for (const [key, raw] of Object.entries(value as Record<string, unknown>)) {
    if (!ENV_KEY_RE.test(key)) {
      throw new ContainerError('VALIDATION_ERROR', `环境变量名不合法：${key}`, {
        hint: '只能用字母、数字、下划线，且不能以数字开头',
      })
    }
    if (reserved.includes(key)) {
      throw new ContainerError('VALIDATION_ERROR', `环境变量 ${key} 由平台保留`, {
        hint: `不要传 ${reserved.join(', ')}`,
      })
    }
    if (raw === null || typeof raw === 'object') {
      throw new ContainerError('VALIDATION_ERROR', `环境变量 ${key} 的值必须是字符串、数字或布尔值`)
    }
    const text = String(raw)
    if (text.includes('\0') || text.length > 8192) {
      throw new ContainerError('VALIDATION_ERROR', `环境变量 ${key} 的值不合法`)
    }
    env[key] = text
  }
  return env
}

function validateCommand(value: unknown): string[] | undefined {
  if (value === undefined || value === null) return undefined
  if (!Array.isArray(value) || value.length === 0 || value.length > 64) {
    throw new ContainerError('VALIDATION_ERROR', 'command 必须是非空字符串数组', {
      hint: '例如 ["node", "server.js"]',
    })
  }
  const command: string[] = []
  for (const item of value) {
    if (typeof item !== 'string' || item === '' || item.includes('\0') || item.length > 4096) {
      throw new ContainerError('VALIDATION_ERROR', 'command 的元素必须是非空字符串')
    }
    command.push(item)
  }
  return command
}

/** clone 模式在容器里拉起仓库：用环境变量传地址与 ref，避免 shell 拼接。 */
export function cloneBootstrapCommand(): string[] {
  return [
    '/bin/sh',
    '-c',
    'git clone "$AG_CLONE_URL" . && if [ -n "$AG_CLONE_REF" ]; then git checkout "$AG_CLONE_REF"; fi && exec sleep 2147483647',
  ]
}

async function startExistingContainer(context: ContainersContext, row: ContainerRow): Promise<void> {
  const result = await runDocker(context, ['start', dockerName(row.id)], 60_000)
  if (result.code !== 0) {
    throw new ContainerError('DOCKER_FAILED', `启动容器失败：${(result.stderr || result.stdout).trim().slice(-800)}`, {
      hint: '容器已创建但没启动；可重试 startContainer 或 removeContainer 清理',
      retryable: true,
      details: { containerId: row.id },
    })
  }
  context.store.db.prepare(`UPDATE containers SET status = 'running' WHERE id = ?`).run(row.id)
}

/** 创建容器（mount / clone）。默认创建后即启动。 */
export async function createContainer(input: CreateContainerInput): Promise<ContainerInfo> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const createdBy = requireText(input.createdBy, 'createdBy')
  const config = getProjectConfig(projectId)
  if (!config.enabled) {
    throw new ContainerError('PROJECT_DISABLED', `项目 ${projectId} 没有启用容器服务`, {
      hint: '先 setProjectConfig(projectId, { enabled: true })',
    })
  }

  const mode = input.mode
  if (mode !== 'mount' && mode !== 'clone') {
    throw new ContainerError('UNSUPPORTED_MODE', `不支持的容器模式：${String(mode)}`, {
      hint: "mode 只能是 'mount' 或 'clone'",
    })
  }

  const image = resolveImage(projectId, config, input.image)
  const ref = input.ref === undefined ? undefined : requireText(input.ref, 'ref')
  if (ref !== undefined && (!CLONE_REF_RE.test(ref) || ref.includes('..'))) {
    throw new ContainerError('VALIDATION_ERROR', `ref 不合法：${ref}`, { hint: '分支名 / tag / commit sha' })
  }

  let mounts: MountSpec[] | undefined
  let command = validateCommand(input.command)
  let env: Record<string, string>
  if (mode === 'mount') {
    mounts = normalizeMounts(config, input.mounts)
    env = normalizeEnv(input.env)
  } else {
    if (Array.isArray(input.mounts) && input.mounts.length > 0) {
      throw new ContainerError('VALIDATION_ERROR', 'clone 模式不支持 mounts', {
        hint: 'clone 模式由平台在容器里 clone 仓库；要挂载请用 mount 模式',
      })
    }
    if (!config.repoUrl) {
      throw new ContainerError('REPO_URL_MISSING', `项目 ${projectId} 没有配置 clone 仓库地址`, {
        hint: 'setProjectConfig(projectId, { repoUrl: "https://..." })',
      })
    }
    const repoUrl = validateRepoUrl(config.repoUrl)
    env = normalizeEnv(input.env, ['AG_CLONE_URL', 'AG_CLONE_REF'])
    env = { ...env, AG_CLONE_URL: repoUrl, AG_CLONE_REF: ref ?? '' }
    command = command ?? cloneBootstrapCommand()
  }

  const portRequests = normalizePortRequests(input.ports)
  const portMappings = allocateHostPorts(config.portRange, usedHostPorts(projectId), portRequests)
  const cpus = input.cpus === undefined ? config.cpus : validateCpus(input.cpus)
  const memory = input.memory === undefined ? config.memory : validateMemory(input.memory)
  const workdir = input.workdir === undefined ? '/workspace' : validateContainerPath(input.workdir, 'workdir')

  const containerId = newId('c')
  const args = composeDockerCreateArgs({
    projectId,
    containerId,
    imageReference: image.tag,
    mode,
    createdBy,
    ...(mounts === undefined ? {} : { mounts }),
    env,
    portMappings,
    cpus,
    memory,
    workdir,
    allowNetwork: config.allowNetwork,
    ...(ref === undefined ? {} : { ref }),
    ...(command === undefined ? {} : { command }),
  })

  const row: ContainerRow = {
    id: containerId,
    project_id: projectId,
    image_id: image.id,
    mode,
    ref: ref ?? null,
    status: 'created',
    ports: JSON.stringify(portMappings),
    created_by: createdBy,
    created_at: now(),
  }
  // 先登记再调 docker：端口分配读的就是 containers 表，先落库才能让并发 create 看到端口已占。
  context.store.db
    .prepare(
      'INSERT INTO containers (id, project_id, image_id, mode, ref, status, ports, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)',
    )
    .run(row.id, row.project_id, row.image_id, row.mode, row.ref, row.status, row.ports, row.created_by, row.created_at)

  let created: CommandResult
  try {
    created = await runDocker(context, args, 120_000)
  } catch (error) {
    // docker 调用本身失败（不可用 / 超时）：撤销占位，释放端口。
    context.store.db.prepare('DELETE FROM containers WHERE id = ?').run(row.id)
    throw error
  }
  if (created.code !== 0) {
    context.store.db.prepare('DELETE FROM containers WHERE id = ?').run(row.id)
    throw dockerFailure(created, '创建容器')
  }

  if (optionalBoolean(input.start, true)) {
    await startExistingContainer(context, row)
    row.status = 'running'
  }
  return rowToContainer(row)
}

function rowToContainer(row: ContainerRow): ContainerInfo {
  const info: ContainerInfo = {
    id: row.id,
    projectId: row.project_id,
    imageId: row.image_id,
    mode: row.mode === 'clone' ? 'clone' : 'mount',
    status: row.status === 'running' || row.status === 'stopped' || row.status === 'removed' ? row.status : 'created',
    ports: row.ports,
    createdBy: row.created_by,
    createdAt: row.created_at,
    dockerName: dockerName(row.id),
    portMappings: parsePortMappings(row.ports),
  }
  if (row.ref) info.ref = row.ref
  return info
}

function requireContainerRow(containerId: string): ContainerRow {
  const context = ctx()
  const id = requireText(containerId, 'containerId')
  const row = context.store.db
    .prepare(
      'SELECT id, project_id, image_id, mode, ref, status, ports, created_by, created_at FROM containers WHERE id = ?',
    )
    .get(id) as unknown as ContainerRow | undefined
  if (!row || row.status === 'removed') {
    throw new ContainerError('CONTAINER_NOT_FOUND', `找不到容器：${id}`, {
      hint: '用 listContainers(projectId) 查容器 id',
    })
  }
  return row
}

export interface ListContainersFilter {
  projectId?: string
  status?: Container['status']
}

export function listContainers(filter: ListContainersFilter = {}): ContainerInfo[] {
  const context = ctx()
  const where: string[] = []
  const params: string[] = []
  if (filter.projectId !== undefined) {
    where.push('project_id = ?')
    params.push(requireProjectId(filter.projectId))
  }
  if (filter.status !== undefined) {
    where.push('status = ?')
    params.push(filter.status)
  }
  const sql = `SELECT id, project_id, image_id, mode, ref, status, ports, created_by, created_at FROM containers${
    where.length ? ` WHERE ${where.join(' AND ')}` : ''
  } ORDER BY created_at ASC`
  const rows = context.store.db.prepare(sql).all(...params) as unknown as ContainerRow[]
  return rows.map(rowToContainer)
}

export type ExecResult = {
  code: number
  stdout: string
  stderr: string
  timedOut: boolean
}

export interface ExecInput {
  containerId: string
  /** 字符串会通过 /bin/sh -c 执行；数组直接作为命令。 */
  command: string | string[]
  timeoutMs?: number
}

/** 在容器里执行命令（docker exec）。返回退出码与输出，不抛非零退出。 */
export async function execInContainer(input: ExecInput): Promise<ExecResult> {
  const context = ctx()
  const row = requireContainerRow(input.containerId)
  const timeoutMs = optionalInteger(input.timeoutMs, 'timeoutMs', 1, 600_000, 120_000)

  const args = ['exec', dockerName(row.id)]
  if (typeof input.command === 'string') {
    const command = requireText(input.command, 'command')
    args.push('/bin/sh', '-c', command)
  } else {
    const command = validateCommand(input.command)
    if (!command) {
      throw new ContainerError('VALIDATION_ERROR', 'command 必须是非空字符串或字符串数组')
    }
    args.push(...command)
  }

  const result = await runDocker(context, args, timeoutMs)
  return {
    code: result.timedOut ? 124 : result.code,
    stdout: result.stdout,
    stderr: result.timedOut ? `${result.stderr}\n[containers] docker exec 客户端超时（容器内进程可能仍在跑）` : result.stderr,
    timedOut: result.timedOut,
  }
}

export interface LogsInput {
  containerId: string
  tail?: number
}

/** 容器日志（docker logs --tail），返回合并后的文本。 */
export async function containerLogs(input: LogsInput): Promise<string> {
  const context = ctx()
  const row = requireContainerRow(input.containerId)
  const tail = optionalInteger(input.tail, 'tail', 1, 10_000, 200)
  const result = await runDocker(context, ['logs', '--tail', String(tail), dockerName(row.id)], 60_000)
  if (result.code !== 0 && result.stdout === '') {
    if (/no such container/i.test(result.stderr)) {
      throw new ContainerError('CONTAINER_NOT_FOUND', `docker 里找不到容器：${row.id}`, {
        hint: '平台有登记但 docker 里已不存在；可直接 removeContainer 清理登记',
      })
    }
    throw dockerFailure(result, '读取容器日志')
  }
  return result.stdout + result.stderr
}

export async function startContainer(containerId: string): Promise<ContainerInfo> {
  const context = ctx()
  const row = requireContainerRow(containerId)
  const result = await runDocker(context, ['start', dockerName(row.id)], 60_000)
  if (result.code !== 0) {
    if (/no such container/i.test(result.stderr)) {
      throw new ContainerError('CONTAINER_NOT_FOUND', `docker 里找不到容器：${row.id}`, {
        hint: '可直接 removeContainer 清理平台登记',
      })
    }
    throw dockerFailure(result, '启动容器')
  }
  context.store.db.prepare(`UPDATE containers SET status = 'running' WHERE id = ?`).run(row.id)
  return rowToContainer({ ...row, status: 'running' })
}

export async function stopContainer(containerId: string): Promise<ContainerInfo> {
  const context = ctx()
  const row = requireContainerRow(containerId)
  const result = await runDocker(context, ['stop', dockerName(row.id)], 60_000)
  if (result.code !== 0) {
    if (/no such container/i.test(result.stderr)) {
      throw new ContainerError('CONTAINER_NOT_FOUND', `docker 里找不到容器：${row.id}`, {
        hint: '可直接 removeContainer 清理平台登记',
      })
    }
    throw dockerFailure(result, '停止容器')
  }
  context.store.db.prepare(`UPDATE containers SET status = 'stopped' WHERE id = ?`).run(row.id)
  return rowToContainer({ ...row, status: 'stopped' })
}

/** 销毁容器（docker rm -f），登记标记 removed；幂等。 */
export async function removeContainer(containerId: string): Promise<ContainerInfo> {
  const context = ctx()
  const id = requireText(containerId, 'containerId')
  const row = context.store.db
    .prepare(
      'SELECT id, project_id, image_id, mode, ref, status, ports, created_by, created_at FROM containers WHERE id = ?',
    )
    .get(id) as unknown as ContainerRow | undefined
  if (!row) {
    throw new ContainerError('CONTAINER_NOT_FOUND', `找不到容器：${id}`, {
      hint: '用 listContainers(projectId) 查容器 id',
    })
  }
  if (row.status === 'removed') return rowToContainer(row)

  const result = await runDocker(context, ['rm', '-f', dockerName(row.id)], 120_000)
  if (result.code !== 0 && !/no such container|no such object/i.test(result.stderr)) {
    throw dockerFailure(result, '销毁容器')
  }
  context.store.db.prepare(`UPDATE containers SET status = 'removed' WHERE id = ?`).run(row.id)
  return rowToContainer({ ...row, status: 'removed' })
}

export interface InspectResult {
  container: ContainerInfo
  docker: unknown
  exists: boolean
}

/** 查看平台登记 + docker inspect 的原始状态。 */
export async function inspectContainer(containerId: string): Promise<InspectResult> {
  const context = ctx()
  const row = requireContainerRow(containerId)
  const result = await runDocker(context, ['inspect', dockerName(row.id)], 30_000)
  if (result.code !== 0) {
    if (/no such object|no such container/i.test(result.stderr)) {
      return { container: rowToContainer(row), docker: null, exists: false }
    }
    throw dockerFailure(result, 'inspect 容器')
  }
  let parsed: unknown = null
  try {
    const json = JSON.parse(result.stdout) as unknown
    parsed = Array.isArray(json) ? (json[0] ?? null) : json
  } catch {
    parsed = null
  }
  return { container: rowToContainer(row), docker: parsed, exists: true }
}

// ---------------------------------------------------------------------------
// docker 可用性探测
// ---------------------------------------------------------------------------

export interface DockerAvailability {
  available: boolean
  version?: string
  error?: string
}

/** 探测 docker 守护进程是否可用（用于测试 skip 与启动自检）。 */
export async function detectDocker(
  options: { dockerBin?: string; timeoutMs?: number } = {},
): Promise<DockerAvailability> {
  const dockerBin = options.dockerBin ?? bound?.dockerBin ?? process.env.AG_DOCKER_BIN ?? 'docker'
  let result: CommandResult
  try {
    result = await createDockerRunner(dockerBin)(['version', '--format', '{{.Server.Version}}'], {
      timeoutMs: options.timeoutMs ?? 8000,
    })
  } catch (error) {
    return { available: false, error: error instanceof Error ? error.message : String(error) }
  }
  if (result.code === 0) {
    const version = result.stdout.trim()
    return { available: true, ...(version === '' ? {} : { version }) }
  }
  return {
    available: false,
    error:
      result.spawnError === 'ENOENT'
        ? '找不到 docker 可执行文件'
        : (result.stderr || result.stdout).trim().slice(-500) || `docker version 退出码 ${result.code}`,
  }
}
