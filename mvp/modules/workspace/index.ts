// 模块：workspace —— 项目仓库绑定、agent worktree / 分支、只读浏览与合并。
//
// 边界（docs/mvp.md 第三部分 5.1 / 5.5）：
//   - 只碰 worktrees 表与模块自己的 workspace_repos 表；
//   - 不 import 其他业务模块，不碰 hub / web；
//   - git 只通过参数数组调用（spawn / execFile，不经 shell）。
//
// 用法：hub 启动时 openStore 后调用 initWorkspace(store)；之后直接用导出的函数。
// 测试可用 initWorkspace(store, { rootDir }) 指向临时目录，结束时 disposeWorkspace()。
//
// 约定：
//   - 项目主工作副本（repo）始终只用于「浏览 + 合并」；agent 的改动只在 worktree 里。
//   - readFile / readTree / diff / log 默认看 HEAD；readFile 传 workingTree 才读工作区。
//   - merge 使用 --no-ff；冲突时默认 abort（保持仓库可用）并把冲突文件返回给调用方，
//     平台不自动解决冲突。需要人工留在冲突现场时传 abortOnConflict: false。

import { execFile, spawn } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { Worktree } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'workspace'

// ---------------------------------------------------------------------------
// 错误：结构化错误（code / message / hint / retryable），工具层可直接转成 MCP 错误体。
// ---------------------------------------------------------------------------

export type WorkspaceErrorCode =
  | 'NOT_INITIALIZED'
  | 'VALIDATION_ERROR'
  | 'GIT_UNAVAILABLE'
  | 'GIT_FAILED'
  | 'GIT_TIMEOUT'
  | 'REPO_NOT_BOUND'
  | 'REPO_ALREADY_BOUND'
  | 'NOT_A_GIT_REPO'
  | 'BARE_REPO_UNSUPPORTED'
  | 'REPO_DIRTY'
  | 'NO_COMMITS'
  | 'INVALID_REF'
  | 'BRANCH_IN_USE'
  | 'BRANCH_NOT_FOUND'
  | 'WORKTREE_EXISTS'
  | 'WORKTREE_NOT_FOUND'
  | 'WORKTREE_NOT_REGISTERED'
  | 'WORKTREE_CREATE_FAILED'
  | 'WORKTREE_REMOVE_FAILED'
  | 'PATH_NOT_FOUND'
  | 'NOT_A_FILE'
  | 'FILE_NOT_FOUND'
  | 'READ_FAILED'
  | 'SEARCH_FAILED'
  | 'DIFF_FAILED'
  | 'MERGE_IN_PROGRESS'
  | 'MERGE_FAILED'
  | 'CHECKOUT_FAILED'

export interface WorkspaceErrorPayload {
  ok: false
  error: {
    code: WorkspaceErrorCode
    message: string
    hint: string
    retryable: boolean
  }
}

export interface WorkspaceErrorOptions {
  hint?: string
  retryable?: boolean
  details?: Record<string, unknown>
  cause?: unknown
}

export class WorkspaceError extends Error {
  readonly code: WorkspaceErrorCode
  readonly hint: string
  readonly retryable: boolean
  readonly details: Record<string, unknown>

  constructor(code: WorkspaceErrorCode, message: string, options: WorkspaceErrorOptions = {}) {
    super(message, options.cause === undefined ? undefined : { cause: options.cause })
    this.name = 'WorkspaceError'
    this.code = code
    this.hint = options.hint ?? ''
    this.retryable = options.retryable ?? false
    this.details = options.details ?? {}
  }

  toPayload(): WorkspaceErrorPayload {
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

export function isWorkspaceError(error: unknown): error is WorkspaceError {
  return error instanceof WorkspaceError
}

// ---------------------------------------------------------------------------
// 初始化与上下文
// ---------------------------------------------------------------------------

export interface WorkspaceInitOptions {
  /** worktree 根目录；默认 <AG_HOME 或 ~/.agent-groups>/workspaces。 */
  rootDir?: string
  gitBin?: string
}

interface WorkspaceContext {
  store: Store
  rootDir: string
  gitBin: string
}

let bound: WorkspaceContext | undefined

const SCHEMA = `
CREATE TABLE IF NOT EXISTS workspace_repos (
  project_id TEXT PRIMARY KEY,
  repo_path TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspace_repos_path ON workspace_repos(repo_path);
`

function defaultRootDir(): string {
  const home = process.env.AG_HOME ? path.resolve(process.env.AG_HOME) : path.join(os.homedir(), '.agent-groups')
  return path.join(home, 'workspaces')
}

/**
 * 绑定存储与 worktree 根目录。hub 启动时调用一次；测试可对每个临时库重复调用。
 */
export function initWorkspace(store: Store, options: WorkspaceInitOptions = {}): void {
  const rootDir = path.resolve(options.rootDir ?? defaultRootDir())
  fs.mkdirSync(rootDir, { recursive: true })
  const realRoot = fs.realpathSync(rootDir)
  store.db.exec(SCHEMA)
  bound = {
    store,
    rootDir: realRoot,
    gitBin: options.gitBin ?? process.env.AG_GIT_BIN ?? 'git',
  }
}

/** 解绑（主要给测试收尾用）。 */
export function disposeWorkspace(): void {
  bound = undefined
}

function ctx(): WorkspaceContext {
  if (!bound) {
    throw new WorkspaceError('NOT_INITIALIZED', '[workspace] 未初始化', {
      hint: '先调用 initWorkspace(store, { rootDir? })',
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
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 必须是非空字符串`, {
      hint: hint ?? `请传入非空的 ${field}`,
    })
  }
  return value.trim()
}

function optionalNumber(value: unknown, field: string, min: number, max: number, fallback: number): number {
  if (value === undefined || value === null) return fallback
  if (typeof value !== 'number' || !Number.isInteger(value) || value < min || value > max) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 必须是 ${min}–${max} 的整数`, {
      hint: `请传入 ${min} 到 ${max} 之间的整数`,
    })
  }
  return value
}

function optionalBoolean(value: unknown, fallback: boolean): boolean {
  return typeof value === 'boolean' ? value : fallback
}

// ---------------------------------------------------------------------------
// 进程执行（git 只走参数数组，不拼 shell）
// ---------------------------------------------------------------------------

interface ProcOptions {
  cwd?: string
  timeoutMs?: number
  maxBuffer?: number
}

interface ProcResult {
  code: number
  stdout: string
  stderr: string
  timedOut: boolean
  spawnError?: string
}

interface ExecFileError extends Error {
  code?: string | number
  killed?: boolean
  signal?: NodeJS.Signals
  stdout?: string
  stderr?: string
}

function runProcess(file: string, args: string[], options: ProcOptions = {}): Promise<ProcResult> {
  const timeoutMs = options.timeoutMs ?? 30_000
  const maxBuffer = options.maxBuffer ?? 64 * 1024 * 1024
  return new Promise((resolve) => {
    const child = execFile(
      file,
      args,
      { cwd: options.cwd, timeout: timeoutMs, maxBuffer, encoding: 'utf8', windowsHide: true },
      (error, stdout, stderr) => {
        if (!error) {
          resolve({ code: 0, stdout, stderr, timedOut: false })
          return
        }
        const execError = error as ExecFileError
        const spawnError = typeof execError.code === 'string' ? execError.code : undefined
        const timedOut = execError.killed === true || execError.signal === 'SIGTERM' || execError.signal === 'SIGKILL'
        const rawCode = typeof execError.code === 'number' ? execError.code : 1
        resolve({
          code: timedOut ? 124 : rawCode,
          stdout: typeof stdout === 'string' ? stdout : '',
          stderr: typeof stderr === 'string' && stderr !== '' ? stderr : execError.message,
          timedOut,
          ...(spawnError === 'ENOENT' ? { spawnError: 'ENOENT' } : {}),
        })
      },
    )
    child.on('error', () => {
      // execFile 的 callback 也会收到错误；这里只是兜底，避免未捕获异常。
    })
  })
}

interface BufferResult {
  code: number
  stdout: Buffer
  stderr: string
  truncated: boolean
  timedOut: boolean
  spawnError?: string
}

/** 读取命令前 maxBytes 字节（超出即 kill），用于二进制安全的文件读取。 */
function runProcessBuffer(
  file: string,
  args: string[],
  options: { cwd?: string; maxBytes: number; timeoutMs?: number },
): Promise<BufferResult> {
  const timeoutMs = options.timeoutMs ?? 30_000
  return new Promise((resolve) => {
    let settled = false
    const finish = (result: BufferResult): void => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      resolve(result)
    }

    const child = spawn(file, args, { cwd: options.cwd, stdio: ['ignore', 'pipe', 'pipe'], windowsHide: true })
    const chunks: Buffer[] = []
    let total = 0
    let truncated = false
    let stderr = ''

    const timer = setTimeout(() => {
      child.kill('SIGKILL')
      finish({ code: 124, stdout: Buffer.concat(chunks), stderr, truncated, timedOut: true })
    }, timeoutMs)

    child.stdout.on('data', (chunk: Buffer) => {
      if (truncated) return
      const remain = options.maxBytes - total
      if (chunk.length >= remain) {
        if (remain > 0) {
          chunks.push(chunk.subarray(0, remain))
          total += remain
        }
        truncated = true
        child.kill('SIGKILL')
        return
      }
      chunks.push(chunk)
      total += chunk.length
    })
    child.stderr.on('data', (chunk: Buffer) => {
      if (stderr.length < 64_000) stderr += chunk.toString('utf8')
    })
    child.on('error', (error: NodeJS.ErrnoException) => {
      finish({
        code: error.code === 'ENOENT' ? 127 : 1,
        stdout: Buffer.concat(chunks),
        stderr: error.message,
        truncated,
        timedOut: false,
        ...(error.code === 'ENOENT' ? { spawnError: 'ENOENT' } : {}),
      })
    })
    child.on('close', (code) => {
      finish({
        code: truncated ? 0 : (code ?? 1),
        stdout: Buffer.concat(chunks),
        stderr,
        truncated,
        timedOut: false,
      })
    })
  })
}

async function git(
  context: WorkspaceContext,
  cwd: string,
  args: string[],
  options: ProcOptions = {},
): Promise<ProcResult> {
  const result = await runProcess(context.gitBin, args, { ...options, cwd })
  if (result.spawnError === 'ENOENT') {
    throw new WorkspaceError('GIT_UNAVAILABLE', '找不到 git 可执行文件', {
      hint: '确认本机已安装 git，或用 initWorkspace(store, { gitBin }) 指定路径',
    })
  }
  if (result.timedOut) {
    throw new WorkspaceError('GIT_TIMEOUT', `git ${args[0] ?? ''} 执行超时`, {
      hint: '仓库过大或 git 卡住；稍后重试',
      retryable: true,
      details: { args },
    })
  }
  return result
}

function gitFailure(result: ProcResult, message: string, hint: string): WorkspaceError {
  const detail = (result.stderr || result.stdout).trim()
  return new WorkspaceError('GIT_FAILED', detail ? `${message}：${detail.slice(-800)}` : message, {
    hint,
    details: { exitCode: result.code },
  })
}

// ---------------------------------------------------------------------------
// 输入校验
// ---------------------------------------------------------------------------

const PROJECT_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/
const AGENT_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/
// ref / branch 允许的字符；真正的合法性交给 git check-ref-format / rev-parse。
// 允许 HEAD~1 / HEAD^ / HEAD@{1} 这类 revision 表达式；首字符必须是字母数字，避免被当成选项。
const REF_RE = /^[A-Za-z0-9][A-Za-z0-9._/~^@{}-]{0,200}$/

function requireProjectId(value: unknown): string {
  if (typeof value !== 'string' || !PROJECT_ID_RE.test(value)) {
    throw new WorkspaceError('VALIDATION_ERROR', 'projectId 不合法', {
      hint: 'projectId 只能用字母数字开头，包含字母数字、点、下划线、连字符，最长 64',
    })
  }
  return value
}

function requireAgentId(value: unknown): string {
  if (typeof value !== 'string' || !AGENT_ID_RE.test(value)) {
    throw new WorkspaceError('VALIDATION_ERROR', 'agentId 不合法', {
      hint: 'agentId 只能用字母数字开头，包含字母数字、点、下划线、连字符、冒号，最长 128',
    })
  }
  return value
}

function requireRefSyntax(value: unknown, field: string): string {
  const ref = requireText(value, field)
  if (!REF_RE.test(ref) || ref.includes('..') || ref.endsWith('/') || ref.endsWith('.lock')) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 不是合法的 git ref`, {
      hint: '只支持分支名 / tag / commit sha，不要以 - 开头或包含空格',
    })
  }
  return ref
}

async function assertBranchName(context: WorkspaceContext, branch: string): Promise<string> {
  requireRefSyntax(branch, 'branch')
  // check-ref-format --branch 不需要在仓库里执行。
  const check = await git(context, context.rootDir, ['check-ref-format', '--branch', branch])
  if (check.code !== 0) {
    throw new WorkspaceError('VALIDATION_ERROR', `branch 不是合法的 git 分支名：${branch}`, {
      hint: '分支名不能包含空格、..、~、^、:、?、*、[、\\，不能以 - 或 / 开头',
    })
  }
  return branch
}

/** 仓库内相对路径：拒绝绝对路径、.. 段、NUL、以 - 开头（避免被当成选项）。 */
function requireRepoRelPath(value: unknown, field = 'path', allowRoot = false): string {
  if (typeof value !== 'string' || value.trim() === '') {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 必须是非空字符串`, {
      hint: `传入仓库内相对路径，例如 src/index.ts`,
    })
  }
  let rel = value.trim()
  if (rel === '.') {
    if (allowRoot) return '.'
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 必须是文件路径，不能是仓库根目录`)
  }
  if (rel.startsWith('/') || /^[A-Za-z]:[\\/]/.test(rel) || rel.startsWith('\\')) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 必须是仓库内相对路径`, {
      hint: '不要传绝对路径',
    })
  }
  if (rel.includes('\0')) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 不能包含 NUL 字符`)
  }
  while (rel.endsWith('/')) rel = rel.slice(0, -1)
  const segments = rel.split('/')
  if (segments.some((segment) => segment === '' || segment === '.' || segment === '..')) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 不能包含空段、. 或 ..`, {
      hint: '只传仓库内的普通相对路径',
    })
  }
  if (rel.startsWith('-')) {
    throw new WorkspaceError('VALIDATION_ERROR', `${field} 不能以 - 开头`)
  }
  return rel
}

function isInside(root: string, target: string): boolean {
  const relative = path.relative(root, target)
  return relative === '' || (!relative.startsWith('..') && !path.isAbsolute(relative))
}

function realOrResolved(target: string): string {
  try {
    return fs.realpathSync(target)
  } catch {
    return path.resolve(target)
  }
}

function samePath(a: string, b: string): boolean {
  return realOrResolved(a) === realOrResolved(b)
}

// ---------------------------------------------------------------------------
// 行映射与落库
// ---------------------------------------------------------------------------

interface RepoRow {
  project_id: string
  repo_path: string
  created_at: string
}

interface WorktreeRow {
  id: string
  project_id: string
  agent_id: string
  branch: string
  path: string
  created_at: string
}

export interface WorkspaceRepo {
  projectId: string
  /** 项目主工作副本的绝对路径。 */
  path: string
  createdAt: string
}

export interface WorktreeInfo extends Worktree {
  /** 目录还在不在（可能被手工删掉）。 */
  exists: boolean
  /** worktree 当前 HEAD 短 sha。 */
  head?: string
}

function rowToRepo(row: RepoRow): WorkspaceRepo {
  return { projectId: row.project_id, path: row.repo_path, createdAt: row.created_at }
}

function rowToWorktree(row: WorktreeRow): Worktree {
  return {
    id: row.id,
    projectId: row.project_id,
    agentId: row.agent_id,
    branch: row.branch,
    path: row.path,
    createdAt: row.created_at,
  }
}

function getRepoRow(context: WorkspaceContext, projectId: string): RepoRow | undefined {
  return context.store.db
    .prepare('SELECT project_id, repo_path, created_at FROM workspace_repos WHERE project_id = ?')
    .get(projectId) as unknown as RepoRow | undefined
}

function getWorktreeRow(context: WorkspaceContext, worktreeId: string): WorktreeRow | undefined {
  return context.store.db
    .prepare('SELECT id, project_id, agent_id, branch, path, created_at FROM worktrees WHERE id = ?')
    .get(worktreeId) as unknown as WorktreeRow | undefined
}

function requireRepo(context: WorkspaceContext, projectId: string): WorkspaceRepo {
  const row = getRepoRow(context, projectId)
  if (!row) {
    throw new WorkspaceError('REPO_NOT_BOUND', `项目 ${projectId} 还没有绑定仓库`, {
      hint: '先调用 initRepo({ projectId }) 或 bindRepo({ projectId, repoPath })',
    })
  }
  return rowToRepo(row)
}

function recordRepo(context: WorkspaceContext, projectId: string, repoPath: string): WorkspaceRepo {
  const existing = getRepoRow(context, projectId)
  if (existing && existing.repo_path === repoPath) {
    return rowToRepo(existing)
  }
  const other = context.store.db
    .prepare('SELECT project_id FROM workspace_repos WHERE repo_path = ? AND project_id <> ?')
    .get(repoPath, projectId) as unknown as { project_id: string } | undefined
  if (other) {
    throw new WorkspaceError('REPO_ALREADY_BOUND', `仓库已被项目 ${other.project_id} 绑定`, {
      hint: '一个仓库只能绑定一个项目；换一个仓库或先解绑',
    })
  }
  const createdAt = existing?.created_at ?? now()
  context.store.db
    .prepare(
      `INSERT INTO workspace_repos (project_id, repo_path, created_at) VALUES (?, ?, ?)
       ON CONFLICT(project_id) DO UPDATE SET repo_path = excluded.repo_path`,
    )
    .run(projectId, repoPath, createdAt)
  return { projectId, path: repoPath, createdAt }
}

// ---------------------------------------------------------------------------
// 仓库初始化 / 绑定
// ---------------------------------------------------------------------------

export interface InitRepoInput {
  projectId: string
  /** 默认 <rootDir>/<projectId>/repo（与其他项目的 worktree 目录同层，便于容器挂载）。 */
  repoPath?: string
  initialBranch?: string
  /** 空仓库是否创建一条空提交（默认 true），否则 worktree 无法从 HEAD 建。 */
  initialCommit?: boolean
}

export interface BindRepoInput {
  projectId: string
  repoPath: string
}

/** 初始化一个新仓库并绑定到项目。幂等：已是 git 仓库时只补提交与绑定。 */
export async function initRepo(input: InitRepoInput): Promise<WorkspaceRepo> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repoPath = path.resolve(input.repoPath ?? path.join(context.rootDir, projectId, 'repo'))
  const initialBranch = input.initialBranch === undefined ? 'main' : await assertBranchName(context, input.initialBranch)

  if (fs.existsSync(repoPath) && !fs.statSync(repoPath).isDirectory()) {
    throw new WorkspaceError('VALIDATION_ERROR', `repoPath 不是目录：${repoPath}`)
  }
  fs.mkdirSync(repoPath, { recursive: true })

  if (!fs.existsSync(path.join(repoPath, '.git'))) {
    const init = await git(context, context.rootDir, ['init', '-b', initialBranch, repoPath])
    if (init.code !== 0) {
      throw gitFailure(init, 'git init 失败', '确认目录可写；系统 git 版本需要支持 git init -b（≥ 2.28）')
    }
  }

  const topLevel = await git(context, repoPath, ['rev-parse', '--show-toplevel'])
  if (topLevel.code !== 0) {
    throw gitFailure(topLevel, '初始化后仍不是 git 仓库', '检查 repoPath 是否在另一个仓库内部')
  }
  const realRepo = fs.realpathSync(topLevel.stdout.trim())
  const realExpected = fs.realpathSync(repoPath)
  if (!samePath(realRepo, realExpected)) {
    throw new WorkspaceError('VALIDATION_ERROR', `repoPath 落在另一个仓库内部：${realRepo}`, {
      hint: '换一个空的目录，不要嵌套在已有仓库里',
    })
  }

  // 没有配置 git 身份时补一个仓库级身份，保证平台能提交（不会覆盖全局配置）。
  const email = await git(context, realRepo, ['config', 'user.email'])
  if (email.code !== 0 || email.stdout.trim() === '') {
    await git(context, realRepo, ['config', 'user.email', 'agent-groups@localhost'])
    await git(context, realRepo, ['config', 'user.name', 'Agent Groups'])
  }

  const head = await git(context, realRepo, ['rev-parse', '--verify', '--quiet', 'HEAD'])
  if (head.code !== 0) {
    if (optionalBoolean(input.initialCommit, true)) {
      const commit = await git(context, realRepo, ['commit', '--allow-empty', '-m', 'chore: 初始化仓库'])
      if (commit.code !== 0) {
        throw gitFailure(commit, '创建初始提交失败', '检查仓库 git 身份配置')
      }
    } else {
      throw new WorkspaceError('NO_COMMITS', '仓库还没有任何提交', {
        hint: '先提交一次，或用 initRepo({ initialCommit: true }) 自动建空提交',
      })
    }
  }

  return recordRepo(context, projectId, realRepo)
}

/** 绑定一个已存在的 git 仓库（取仓库根目录）。 */
export async function bindRepo(input: BindRepoInput): Promise<WorkspaceRepo> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const requested = path.resolve(requireText(input.repoPath, 'repoPath'))
  if (!fs.existsSync(requested) || !fs.statSync(requested).isDirectory()) {
    throw new WorkspaceError('VALIDATION_ERROR', `repoPath 不存在或不是目录：${requested}`, {
      hint: '先 clone / 初始化仓库，再绑定',
    })
  }

  const topLevel = await git(context, requested, ['rev-parse', '--show-toplevel'])
  if (topLevel.code !== 0) {
    throw new WorkspaceError('NOT_A_GIT_REPO', `不是 git 仓库：${requested}`, {
      hint: '用 initRepo 新建，或传一个已有仓库的路径',
    })
  }
  const realRepo = fs.realpathSync(topLevel.stdout.trim())

  const bare = await git(context, realRepo, ['rev-parse', '--is-bare-repository'])
  if (bare.code === 0 && bare.stdout.trim() === 'true') {
    throw new WorkspaceError('BARE_REPO_UNSUPPORTED', '不支持绑定 bare 仓库', {
      hint: '绑定带工作副本的仓库，worktree 和只读浏览都需要它',
    })
  }

  return recordRepo(context, projectId, realRepo)
}

export function getRepo(projectId: string): WorkspaceRepo | undefined {
  const context = ctx()
  const row = getRepoRow(context, requireProjectId(projectId))
  return row ? rowToRepo(row) : undefined
}

export function listRepos(): WorkspaceRepo[] {
  const context = ctx()
  const rows = context.store.db
    .prepare('SELECT project_id, repo_path, created_at FROM workspace_repos ORDER BY created_at ASC')
    .all() as unknown as RepoRow[]
  return rows.map(rowToRepo)
}

// ---------------------------------------------------------------------------
// worktree / 分支
// ---------------------------------------------------------------------------

export interface CreateWorktreeInput {
  projectId: string
  agentId: string
  branch: string
  /** 新分支的起点；分支已存在时忽略。默认 HEAD。 */
  base?: string
  /** 自定义 worktree 目录（必须在 worktree 根目录内）。 */
  path?: string
}

export interface ListWorktreesFilter {
  projectId?: string
  agentId?: string
}

export interface DeleteWorktreeInput {
  worktreeId?: string
  projectId?: string
  path?: string
  /** 同时删掉本地分支（默认保留，等 leader 合并后再删）。 */
  deleteBranch?: boolean
}

export interface DeleteWorktreeResult {
  worktree: Worktree
  branchDeleted: boolean
  warnings: string[]
}

function slugForBranch(branch: string): string {
  const readable = branch
    .replace(/[^A-Za-z0-9._-]+/g, '-')
    .replace(/^[-.]+/, '')
    .replace(/[-.]+$/, '')
    .slice(0, 48)
  const digest = createHash('sha1').update(branch).digest('hex').slice(0, 8)
  return `${readable || 'branch'}-${digest}`
}

interface GitWorktreeEntry {
  path: string
  branch?: string
  detached: boolean
}

async function gitWorktrees(context: WorkspaceContext, repoPath: string): Promise<GitWorktreeEntry[]> {
  const result = await git(context, repoPath, ['worktree', 'list', '--porcelain'])
  if (result.code !== 0) {
    throw gitFailure(result, '读取 git worktree 列表失败', '确认仓库完整、没有残留的 worktree 锁')
  }
  const entries: GitWorktreeEntry[] = []
  let current: GitWorktreeEntry | undefined
  for (const line of result.stdout.split('\n')) {
    if (line === '') {
      if (current) entries.push(current)
      current = undefined
      continue
    }
    if (line.startsWith('worktree ')) {
      if (current) entries.push(current)
      current = { path: line.slice('worktree '.length), detached: false }
    } else if (line.startsWith('branch ') && current) {
      current.branch = line.slice('branch '.length).replace(/^refs\/heads\//, '')
    } else if (line === 'detached' && current) {
      current.detached = true
    }
  }
  if (current) entries.push(current)
  return entries
}

async function branchExists(context: WorkspaceContext, repoPath: string, branch: string): Promise<boolean> {
  const result = await git(context, repoPath, ['show-ref', '--verify', '--quiet', `refs/heads/${branch}`])
  return result.code === 0
}

async function resolveCommit(context: WorkspaceContext, repoPath: string, ref: string): Promise<string> {
  const result = await git(context, repoPath, ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`])
  if (result.code !== 0) {
    throw new WorkspaceError('INVALID_REF', `找不到 ref：${ref}`, {
      hint: '传分支名、tag 或 commit sha；确认它已经提交到仓库',
    })
  }
  return result.stdout.trim()
}

async function worktreeInfo(context: WorkspaceContext, row: WorktreeRow): Promise<WorktreeInfo> {
  const worktree = rowToWorktree(row)
  const exists = fs.existsSync(row.path) && fs.existsSync(path.join(row.path, '.git'))
  if (!exists) return { ...worktree, exists: false }
  const head = await git(context, row.path, ['rev-parse', '--short', 'HEAD'])
  return {
    ...worktree,
    exists: true,
    ...(head.code === 0 ? { head: head.stdout.trim() } : {}),
  }
}

/** 为 agent 创建 worktree + 分支（git worktree add）。分支已存在时直接检出。 */
export async function createWorktree(input: CreateWorktreeInput): Promise<WorktreeInfo> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const agentId = requireAgentId(input.agentId)
  const branch = await assertBranchName(context, input.branch)
  const base = input.base === undefined ? undefined : requireRefSyntax(input.base, 'base')
  const repo = requireRepo(context, projectId)

  const head = await git(context, repo.path, ['rev-parse', '--verify', '--quiet', 'HEAD'])
  if (head.code !== 0) {
    throw new WorkspaceError('NO_COMMITS', `项目 ${projectId} 的仓库还没有提交`, {
      hint: '先在主工作副本提交一次，再建 worktree',
    })
  }

  let target: string
  if (input.path !== undefined) {
    target = path.resolve(requireText(input.path, 'path'))
    if (!isInside(context.rootDir, target)) {
      throw new WorkspaceError('VALIDATION_ERROR', 'worktree 路径必须在 worktree 根目录内', {
        hint: `默认根目录：${context.rootDir}`,
        details: { rootDir: context.rootDir },
      })
    }
  } else {
    target = path.join(context.rootDir, projectId, slugForBranch(branch))
  }

  if (fs.existsSync(target)) {
    throw new WorkspaceError('WORKTREE_EXISTS', `worktree 目录已存在：${target}`, {
      hint: '换一个分支，或先 deleteWorktree 清理旧目录',
    })
  }
  fs.mkdirSync(path.dirname(target), { recursive: true })

  const exists = await branchExists(context, repo.path, branch)
  let args: string[]
  if (exists) {
    const usedBy = (await gitWorktrees(context, repo.path)).find((entry) => entry.branch === branch)
    if (usedBy) {
      throw new WorkspaceError('BRANCH_IN_USE', `分支 ${branch} 已经检出在 ${usedBy.path}`, {
        hint: '一个分支同时只能在一个 worktree 里；换分支或先清理旧 worktree',
        details: { path: usedBy.path },
      })
    }
    args = ['worktree', 'add', target, branch]
  } else {
    if (base !== undefined) await resolveCommit(context, repo.path, base)
    args = ['worktree', 'add', '-b', branch, target, base ?? 'HEAD']
  }

  const added = await git(context, repo.path, args)
  if (added.code !== 0) {
    const detail = (added.stderr || added.stdout).trim()
    if (/already checked out/i.test(detail)) {
      throw new WorkspaceError('BRANCH_IN_USE', `分支 ${branch} 已被其他 worktree 检出`, {
        hint: '换分支，或删除占用它的 worktree',
      })
    }
    if (/already exists/i.test(detail)) {
      throw new WorkspaceError('WORKTREE_EXISTS', `worktree 目录已存在：${target}`, {
        hint: '先 deleteWorktree 清理旧目录',
      })
    }
    throw new WorkspaceError('WORKTREE_CREATE_FAILED', `git worktree add 失败：${detail.slice(-800)}`, {
      hint: '检查分支名、base 是否存在，以及目录权限',
      details: { branch, base: base ?? 'HEAD' },
    })
  }

  const actualPath = fs.realpathSync(target)
  const headSha = await git(context, actualPath, ['rev-parse', '--short', 'HEAD'])
  const row: WorktreeRow = {
    id: newId('wt'),
    project_id: projectId,
    agent_id: agentId,
    branch,
    path: actualPath,
    created_at: now(),
  }
  context.store.db
    .prepare(
      'INSERT INTO worktrees (id, project_id, agent_id, branch, path, created_at) VALUES (?, ?, ?, ?, ?, ?)',
    )
    .run(row.id, row.project_id, row.agent_id, row.branch, row.path, row.created_at)

  return {
    ...rowToWorktree(row),
    exists: true,
    ...(headSha.code === 0 ? { head: headSha.stdout.trim() } : {}),
  }
}

const WORKTREE_COLUMNS = 'id, project_id, agent_id, branch, path, created_at'

/** 列出 worktree；可按项目 / agent 过滤。数据库为准，附带目录是否存在。 */
export async function listWorktrees(filter: ListWorktreesFilter = {}): Promise<WorktreeInfo[]> {
  const context = ctx()
  const where: string[] = []
  const params: string[] = []
  if (filter.projectId !== undefined) {
    where.push('project_id = ?')
    params.push(requireProjectId(filter.projectId))
  }
  if (filter.agentId !== undefined) {
    where.push('agent_id = ?')
    params.push(requireAgentId(filter.agentId))
  }
  const sql = `SELECT ${WORKTREE_COLUMNS} FROM worktrees${where.length ? ` WHERE ${where.join(' AND ')}` : ''} ORDER BY created_at ASC`
  const rows = context.store.db.prepare(sql).all(...params) as unknown as WorktreeRow[]
  return Promise.all(rows.map((row) => worktreeInfo(context, row)))
}

export async function getWorktree(worktreeId: string): Promise<WorktreeInfo | undefined> {
  const context = ctx()
  const row = getWorktreeRow(context, requireText(worktreeId, 'worktreeId'))
  return row ? worktreeInfo(context, row) : undefined
}

/** 删除 worktree（git worktree remove --force + prune），可选删除分支。 */
export async function deleteWorktree(input: DeleteWorktreeInput): Promise<DeleteWorktreeResult> {
  const context = ctx()
  let row: WorktreeRow | undefined
  if (input.worktreeId !== undefined) {
    row = getWorktreeRow(context, requireText(input.worktreeId, 'worktreeId'))
  } else {
    const projectId = requireProjectId(input.projectId)
    const wanted = requireText(input.path, 'path')
    const rows = context.store.db
      .prepare(`SELECT ${WORKTREE_COLUMNS} FROM worktrees WHERE project_id = ?`)
      .all(projectId) as unknown as WorktreeRow[]
    row = rows.find((candidate) => samePath(candidate.path, wanted) || candidate.path === path.resolve(wanted))
  }
  if (!row) {
    throw new WorkspaceError('WORKTREE_NOT_FOUND', '找不到这个 worktree 登记', {
      hint: '先用 listWorktrees 查 worktreeId',
    })
  }

  const repo = requireRepo(context, row.project_id)
  const warnings: string[] = []
  const entries = await gitWorktrees(context, repo.path)
  const registered = entries.find((entry) => samePath(entry.path, row.path))

  if (registered || fs.existsSync(row.path)) {
    if (!registered) {
      throw new WorkspaceError('WORKTREE_NOT_REGISTERED', `目录存在但不在 git worktree 列表里：${row.path}`, {
        hint: '可能被手工改过；请人工确认后再清理，平台不删未登记的目录',
      })
    }
    const removed = await git(context, repo.path, ['worktree', 'remove', '--force', row.path])
    if (removed.code !== 0) {
      throw new WorkspaceError('WORKTREE_REMOVE_FAILED', `git worktree remove 失败：${(removed.stderr || removed.stdout).trim().slice(-800)}`, {
        hint: '目录里可能有未提交改动或文件被占用；手动处理后再删',
      })
    }
  } else {
    warnings.push('目录已经不存在，只清理登记与 git 元数据')
  }

  await git(context, repo.path, ['worktree', 'prune'])
  context.store.db.prepare('DELETE FROM worktrees WHERE id = ?').run(row.id)

  let branchDeleted = false
  if (input.deleteBranch === true) {
    if (row.branch === 'main' || row.branch === 'master') {
      warnings.push(`主分支 ${row.branch} 不删除`)
    } else {
      const after = await gitWorktrees(context, repo.path)
      const stillUsed = after.find((entry) => entry.branch === row.branch)
      if (stillUsed) {
        warnings.push(`分支 ${row.branch} 仍检出在 ${stillUsed.path}，未删除`)
      } else {
        const deleted = await git(context, repo.path, ['branch', '-D', row.branch])
        if (deleted.code === 0) branchDeleted = true
        else warnings.push(`分支 ${row.branch} 删除失败：${(deleted.stderr || deleted.stdout).trim().slice(-400)}`)
      }
    }
  }

  return { worktree: rowToWorktree(row), branchDeleted, warnings }
}

// ---------------------------------------------------------------------------
// 只读：目录树
// ---------------------------------------------------------------------------

export interface ReadTreeInput {
  projectId: string
  path?: string
  /** 相对返回根往下展开几层，默认 2，范围 1–20。 */
  depth?: number
  ref?: string
  maxEntries?: number
}

export type TreeNodeType = 'dir' | 'file' | 'symlink' | 'submodule'

export interface TreeNode {
  name: string
  path: string
  type: TreeNodeType
  size?: number
  children?: TreeNode[]
}

export interface TreeResult {
  projectId: string
  ref: string
  /** 请求的子树路径；根为空字符串。 */
  path: string
  entries: TreeNode[]
  totalEntries: number
  truncated: boolean
}

function sortTree(nodes: TreeNode[]): void {
  nodes.sort((a, b) => {
    const aDir = a.type === 'dir' ? 0 : 1
    const bDir = b.type === 'dir' ? 0 : 1
    if (aDir !== bDir) return aDir - bDir
    return a.name < b.name ? -1 : a.name > b.name ? 1 : 0
  })
  for (const node of nodes) {
    if (node.children) sortTree(node.children)
  }
}

function pruneDepth(nodes: TreeNode[], level: number, depth: number): void {
  for (const node of nodes) {
    if (!node.children) continue
    if (level >= depth) {
      delete node.children
    } else {
      pruneDepth(node.children, level + 1, depth)
    }
  }
}

async function ensureTreeish(context: WorkspaceContext, repoPath: string, ref: string): Promise<void> {
  const result = await git(context, repoPath, ['rev-parse', '--verify', '--quiet', `${ref}^{tree}`])
  if (result.code !== 0) {
    throw new WorkspaceError('INVALID_REF', `找不到 ref 或它不是 tree-ish：${ref}`, {
      hint: '传分支名 / tag / commit sha；空仓库需要先提交',
    })
  }
}

/** 目录树（git ls-tree）：按 git 对象看，不含未提交文件。 */
export async function readTree(input: ReadTreeInput): Promise<TreeResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const ref = input.ref === undefined ? 'HEAD' : requireRefSyntax(input.ref, 'ref')
  const depth = optionalNumber(input.depth, 'depth', 1, 20, 2)
  const maxEntries = optionalNumber(input.maxEntries, 'maxEntries', 1, 20_000, 5_000)
  const rel = input.path === undefined || input.path === '' ? undefined : requireRepoRelPath(input.path, 'path', true)

  await ensureTreeish(context, repo.path, ref)
  const args = ['ls-tree', '-r', '-t', '-z', '--long', ref]
  if (rel && rel !== '.') args.push('--', rel)
  const result = await git(context, repo.path, args, { maxBuffer: 128 * 1024 * 1024 })
  if (result.code !== 0) {
    throw new WorkspaceError('READ_FAILED', `读取目录树失败：${(result.stderr || result.stdout).trim().slice(-800)}`, {
      hint: '确认 path 在 ref 中存在',
    })
  }

  const byPath = new Map<string, TreeNode>()
  const roots: TreeNode[] = []
  let totalEntries = 0
  let truncated = false

  for (const record of result.stdout.split('\0')) {
    if (record === '') continue
    const tab = record.indexOf('\t')
    if (tab < 0) continue
    totalEntries += 1
    if (byPath.size >= maxEntries) {
      truncated = true
      continue
    }
    // --long 的 meta 形如：`100644 blob <sha> 14`，目录的 size 是 `-`。
    const meta = record.slice(0, tab).trim().split(/\s+/)
    const mode = meta[0] ?? ''
    const gitType = meta[1] ?? ''
    const sizeText = meta[3] ?? '-'
    const entryPath = record.slice(tab + 1)
    if (entryPath === '') continue

    let type: TreeNodeType
    if (gitType === 'tree') type = 'dir'
    else if (gitType === 'commit') type = 'submodule'
    else if (mode === '120000') type = 'symlink'
    else type = 'file'

    const node: TreeNode = {
      name: entryPath.slice(entryPath.lastIndexOf('/') + 1),
      path: entryPath,
      type,
    }
    if (type === 'file' && /^\d+$/.test(sizeText)) node.size = Number(sizeText)
    byPath.set(entryPath, node)

    const slash = entryPath.lastIndexOf('/')
    if (slash < 0) {
      roots.push(node)
    } else {
      const parentPath = entryPath.slice(0, slash)
      const parent = byPath.get(parentPath)
      if (parent) {
        parent.children = parent.children ?? []
        parent.children.push(node)
      } else {
        // 父目录被 maxEntries 截断时，孤儿节点先挂在返回根上。
        roots.push(node)
      }
    }
  }

  sortTree(roots)

  let entries = roots
  let rootPath = ''
  if (rel && rel !== '.') {
    const node = byPath.get(rel)
    if (!node) {
      throw new WorkspaceError('PATH_NOT_FOUND', `在 ${ref} 中找不到路径：${rel}`, {
        hint: '先用 readTree 不带 path 看根目录',
      })
    }
    rootPath = rel
    entries = node.type === 'dir' ? (node.children ?? []) : [node]
  }

  pruneDepth(entries, 1, depth)
  return { projectId, ref, path: rootPath, entries, totalEntries, truncated }
}

// ---------------------------------------------------------------------------
// 只读：文件
// ---------------------------------------------------------------------------

export interface ReadFileInput {
  projectId: string
  path: string
  /** 默认 HEAD；workingTree 为 true 时忽略。 */
  ref?: string
  /** 读主工作副本 / 指定 worktree 的工作区（含未提交改动）。 */
  workingTree?: boolean
  worktreeId?: string
  startLine?: number
  endLine?: number
  maxBytes?: number
}

export interface FileReadResult {
  projectId: string
  path: string
  ref: string
  content: string
  size: number
  binary: boolean
  truncated: boolean
  totalLines?: number
  lineStart?: number
  lineEnd?: number
}

function readFileHead(absolutePath: string, maxBytes: number): { buffer: Buffer; size: number; truncated: boolean } {
  let stat: fs.Stats
  try {
    stat = fs.statSync(absolutePath)
  } catch {
    throw new WorkspaceError('FILE_NOT_FOUND', `文件不存在：${absolutePath}`, {
      hint: '确认路径在项目工作区内',
    })
  }
  if (!stat.isFile()) {
    throw new WorkspaceError('NOT_A_FILE', `不是普通文件：${absolutePath}`, {
      hint: '目录请用 readTree',
    })
  }
  const length = Math.min(stat.size, maxBytes)
  const buffer = Buffer.alloc(length)
  if (length > 0) {
    const fd = fs.openSync(absolutePath, 'r')
    try {
      let offset = 0
      while (offset < length) {
        const read = fs.readSync(fd, buffer, offset, length - offset, offset)
        if (read <= 0) break
        offset += read
      }
    } finally {
      fs.closeSync(fd)
    }
  }
  return { buffer, size: stat.size, truncated: stat.size > length }
}

async function resolveWorktreeDir(context: WorkspaceContext, projectId: string, worktreeId: string): Promise<string> {
  const row = getWorktreeRow(context, requireText(worktreeId, 'worktreeId'))
  if (!row || row.project_id !== projectId) {
    throw new WorkspaceError('WORKTREE_NOT_FOUND', `项目 ${projectId} 下没有 worktree ${worktreeId}`, {
      hint: '先用 listWorktrees 查 worktreeId',
    })
  }
  if (!fs.existsSync(row.path)) {
    throw new WorkspaceError('WORKTREE_NOT_FOUND', `worktree 目录不存在：${row.path}`, {
      hint: '可能已被删除；用 listWorktrees 确认',
    })
  }
  return row.path
}

/** 读文件：默认读 ref 里的 blob；workingTree 时读工作区（含未提交改动）。 */
export async function readFile(input: ReadFileInput): Promise<FileReadResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const rel = requireRepoRelPath(input.path, 'path')
  const maxBytes = optionalNumber(input.maxBytes, 'maxBytes', 1, 4 * 1024 * 1024, 256 * 1024)

  let buffer: Buffer
  let size: number
  let truncated: boolean
  let refLabel: string

  if (input.workingTree === true) {
    const baseDir = input.worktreeId === undefined ? repo.path : await resolveWorktreeDir(context, projectId, input.worktreeId)
    const absolute = path.resolve(baseDir, ...rel.split('/'))
    if (!isInside(baseDir, absolute)) {
      throw new WorkspaceError('VALIDATION_ERROR', '文件路径越出工作区', { hint: '只允许项目工作区内的路径' })
    }
    let real: string
    try {
      real = fs.realpathSync(absolute)
    } catch {
      throw new WorkspaceError('FILE_NOT_FOUND', `文件不存在：${rel}`, {
        hint: '确认路径在项目工作区内；符号链接指向的目标也要存在',
      })
    }
    if (!isInside(fs.realpathSync(baseDir), real)) {
      throw new WorkspaceError('VALIDATION_ERROR', '文件路径通过符号链接越出工作区', {
        hint: '只允许读项目工作区内的真实文件',
      })
    }
    const head = readFileHead(real, maxBytes)
    buffer = head.buffer
    size = head.size
    truncated = head.truncated
    refLabel = input.worktreeId === undefined ? 'worktree' : `worktree:${input.worktreeId}`
  } else {
    const ref = input.ref === undefined ? 'HEAD' : requireRefSyntax(input.ref, 'ref')
    const objectType = await git(context, repo.path, ['cat-file', '-t', `${ref}:${rel}`])
    if (objectType.code !== 0) {
      throw new WorkspaceError('FILE_NOT_FOUND', `在 ${ref} 中找不到文件：${rel}`, {
        hint: '确认 path 与 ref；目录请用 readTree',
      })
    }
    if (objectType.stdout.trim() !== 'blob') {
      throw new WorkspaceError('NOT_A_FILE', `${rel} 在 ${ref} 里不是普通文件（${objectType.stdout.trim()}）`, {
        hint: '目录 / submodule 请用 readTree',
      })
    }
    const exists = await git(context, repo.path, ['cat-file', '-s', `${ref}:${rel}`])
    if (exists.code !== 0) {
      throw new WorkspaceError('FILE_NOT_FOUND', `在 ${ref} 中找不到文件：${rel}`, {
        hint: '确认 path 与 ref；目录请用 readTree',
      })
    }
    size = Number.parseInt(exists.stdout.trim(), 10)
    if (!Number.isFinite(size)) size = 0
    const read = await runProcessBuffer(context.gitBin, ['cat-file', 'blob', `${ref}:${rel}`], {
      cwd: repo.path,
      maxBytes,
    })
    if (read.spawnError === 'ENOENT') {
      throw new WorkspaceError('GIT_UNAVAILABLE', '找不到 git 可执行文件', { hint: '确认本机已安装 git' })
    }
    if (read.code !== 0 && !read.truncated) {
      throw new WorkspaceError('READ_FAILED', `读取 blob 失败：${read.stderr.trim().slice(-800)}`, {
        hint: '确认 ref 与 path 组合存在',
      })
    }
    buffer = read.stdout
    truncated = read.truncated || size > buffer.length
    refLabel = ref
  }

  const sample = buffer.subarray(0, Math.min(buffer.length, 8192))
  const binary = sample.includes(0)
  const content = binary ? '' : buffer.toString('utf8')
  const lines = binary ? [] : content.split('\n')

  let lineStart: number | undefined
  let lineEnd: number | undefined
  let selected = content
  if (input.startLine !== undefined || input.endLine !== undefined) {
    const total = lines.length
    lineStart = optionalNumber(input.startLine, 'startLine', 1, Number.MAX_SAFE_INTEGER, 1)
    lineEnd = optionalNumber(input.endLine, 'endLine', 1, Number.MAX_SAFE_INTEGER, total)
    if (lineEnd < lineStart) {
      throw new WorkspaceError('VALIDATION_ERROR', 'endLine 不能小于 startLine')
    }
    selected = lines.slice(lineStart - 1, lineEnd).join('\n')
  }

  const result: FileReadResult = {
    projectId,
    path: rel,
    ref: refLabel,
    content: selected,
    size,
    binary,
    truncated,
  }
  if (!truncated && !binary) result.totalLines = lines.length
  if (lineStart !== undefined && lineEnd !== undefined) {
    result.lineStart = lineStart
    result.lineEnd = lineEnd
  }
  return result
}

// ---------------------------------------------------------------------------
// 只读：搜索
// ---------------------------------------------------------------------------

export interface SearchInput {
  projectId: string
  query: string
  /** pathspec，例如 '*.ts' 或 'src/**'。 */
  glob?: string
  /** 指定后搜该 ref 的树，否则搜主工作副本的已跟踪文件。 */
  ref?: string
  limit?: number
  caseSensitive?: boolean
  /** 默认按字面量搜索；true 时按 git grep 正则。 */
  regex?: boolean
}

export interface SearchMatch {
  path: string
  line: number
  text: string
}

export interface SearchResult {
  projectId: string
  query: string
  ref?: string
  matches: SearchMatch[]
  total: number
  truncated: boolean
}

function parseGrepLine(line: string): SearchMatch | undefined {
  // path:line:text —— 文件名里可能有冒号，从左往右找第一个“:数字:”当分隔符。
  let searchFrom = 0
  let colon = line.indexOf(':', searchFrom)
  while (colon > 0) {
    const after = line.indexOf(':', colon + 1)
    if (after < 0) return undefined
    const maybeLine = line.slice(colon + 1, after)
    if (/^\d+$/.test(maybeLine)) {
      return {
        path: line.slice(0, colon),
        line: Number.parseInt(maybeLine, 10),
        text: line.slice(after + 1),
      }
    }
    colon = line.indexOf(':', colon + 1)
  }
  return undefined
}

/** 文本搜索（git grep）。默认搜工作区已跟踪文件；传 ref 搜历史树。 */
export async function search(input: SearchInput): Promise<SearchResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const query = requireText(input.query, 'query')
  if (query.length > 500 || query.includes('\0')) {
    throw new WorkspaceError('VALIDATION_ERROR', 'query 过长或包含 NUL 字符', { hint: '控制在 500 字符以内' })
  }
  const limit = optionalNumber(input.limit, 'limit', 1, 200, 50)
  const ref = input.ref === undefined ? undefined : requireRefSyntax(input.ref, 'ref')
  const glob = input.glob === undefined ? undefined : requireText(input.glob, 'glob')
  if (glob !== undefined && (glob.includes('\0') || glob.startsWith('-'))) {
    throw new WorkspaceError('VALIDATION_ERROR', 'glob 不合法', { hint: "例如 '*.ts'、'src/**'" })
  }
  if (ref !== undefined) await ensureTreeish(context, repo.path, ref)

  const args = ['grep', '-n', '-I', '--no-color']
  if (input.regex !== true) args.push('-F')
  if (optionalBoolean(input.caseSensitive, false) === false) args.push('-i')
  args.push('-e', query)
  if (ref !== undefined) args.push(ref)
  if (glob !== undefined) args.push('--', glob)

  const result = await git(context, repo.path, args, { timeoutMs: 60_000 })
  if (result.code === 1) {
    return { projectId, query, ...(ref === undefined ? {} : { ref }), matches: [], total: 0, truncated: false }
  }
  if (result.code !== 0) {
    throw new WorkspaceError('SEARCH_FAILED', `git grep 失败：${(result.stderr || result.stdout).trim().slice(-800)}`, {
      hint: '检查查询串或 ref；搜索快照时确认路径存在',
    })
  }

  const matches: SearchMatch[] = []
  for (const line of result.stdout.split('\n')) {
    if (line === '') continue
    const match = parseGrepLine(line)
    if (match) matches.push(match)
  }
  return {
    projectId,
    query,
    ...(ref === undefined ? {} : { ref }),
    matches: matches.slice(0, limit),
    total: matches.length,
    truncated: matches.length > limit,
  }
}

// ---------------------------------------------------------------------------
// 只读：diff
// ---------------------------------------------------------------------------

export type DiffFileStatus = 'added' | 'modified' | 'deleted' | 'renamed' | 'copied' | 'typechanged'

export interface DiffFile {
  path: string
  oldPath?: string
  status: DiffFileStatus
  additions: number
  deletions: number
  binary: boolean
}

export interface DiffInput {
  projectId: string
  base: string
  head: string
  contextLines?: number
  maxPatchBytes?: number
}

export interface DiffResult {
  projectId: string
  base: string
  head: string
  files: DiffFile[]
  patch: string
  stat: string
  truncated: boolean
}

function statusFromLetter(letter: string): DiffFileStatus {
  switch (letter.charAt(0)) {
    case 'A':
      return 'added'
    case 'D':
      return 'deleted'
    case 'R':
      return 'renamed'
    case 'C':
      return 'copied'
    case 'T':
      return 'typechanged'
    default:
      return 'modified'
  }
}

/** 分支/提交间 diff：默认 base...head（从 merge base 算），返回文件清单 + patch。 */
export async function diff(input: DiffInput): Promise<DiffResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const base = requireRefSyntax(input.base, 'base')
  const head = requireRefSyntax(input.head, 'head')
  const contextLines = optionalNumber(input.contextLines, 'contextLines', 0, 100, 3)
  const maxPatchBytes = optionalNumber(input.maxPatchBytes, 'maxPatchBytes', 1024, 8 * 1024 * 1024, 512 * 1024)

  await resolveCommit(context, repo.path, base)
  await resolveCommit(context, repo.path, head)
  const range = `${base}...${head}`

  const [nameStatus, numstat, patch, stat] = await Promise.all([
    git(context, repo.path, ['diff', '--name-status', '-M', '--no-color', range], { timeoutMs: 60_000 }),
    git(context, repo.path, ['diff', '--numstat', '-M', '--no-color', range], { timeoutMs: 60_000 }),
    git(context, repo.path, ['diff', '-M', '--no-color', '--no-ext-diff', `-U${contextLines}`, range], {
      timeoutMs: 60_000,
      maxBuffer: 128 * 1024 * 1024,
    }),
    git(context, repo.path, ['diff', '--stat', '-M', '--no-color', range], { timeoutMs: 60_000 }),
  ])

  if (nameStatus.code !== 0) {
    throw new WorkspaceError('DIFF_FAILED', `diff 失败：${(nameStatus.stderr || nameStatus.stdout).trim().slice(-800)}`, {
      hint: '确认两个 ref 都有共同祖先、且都已提交',
    })
  }
  if (patch.code !== 0) {
    throw new WorkspaceError('DIFF_FAILED', `生成 patch 失败：${(patch.stderr || patch.stdout).trim().slice(-800)}`, {
      hint: '稍后重试；大仓库可调大 maxPatchBytes',
    })
  }

  const numstatLines = numstat.code === 0 ? numstat.stdout.split('\n').filter((line) => line !== '') : []
  const statusLines = nameStatus.stdout.split('\n').filter((line) => line !== '')
  const files: DiffFile[] = []

  statusLines.forEach((line, index) => {
    const tab = line.indexOf('\t')
    if (tab < 0) return
    const statusText = line.slice(0, tab)
    const rest = line.slice(tab + 1)
    const renamed = statusText.startsWith('R') || statusText.startsWith('C')
    let filePath: string
    let oldPath: string | undefined
    if (renamed) {
      const parts = rest.split('\t')
      oldPath = parts[0]
      filePath = parts[1] ?? parts[0] ?? ''
    } else {
      filePath = rest
    }
    if (!filePath) return

    const counts = numstatLines[index]?.split('\t')
    const additions = counts?.[0] !== undefined && /^\d+$/.test(counts[0]) ? Number.parseInt(counts[0], 10) : 0
    const deletions = counts?.[1] !== undefined && /^\d+$/.test(counts[1]) ? Number.parseInt(counts[1], 10) : 0
    const binary = counts?.[0] === '-'
    const file: DiffFile = {
      path: filePath,
      status: statusFromLetter(statusText),
      additions,
      deletions,
      binary,
    }
    if (oldPath !== undefined) file.oldPath = oldPath
    files.push(file)
  })

  let patchText = patch.stdout
  let truncated = false
  if (Buffer.byteLength(patchText, 'utf8') > maxPatchBytes) {
    patchText = patchText.slice(0, maxPatchBytes)
    const lastNewline = patchText.lastIndexOf('\n')
    if (lastNewline > 0) patchText = patchText.slice(0, lastNewline + 1)
    truncated = true
  }

  return {
    projectId,
    base,
    head,
    files,
    patch: patchText,
    stat: stat.code === 0 ? stat.stdout.trimEnd() : '',
    truncated,
  }
}

// ---------------------------------------------------------------------------
// 只读：log
// ---------------------------------------------------------------------------

export interface LogInput {
  projectId: string
  branch?: string
  limit?: number
  path?: string
}

export interface LogCommit {
  sha: string
  shortSha: string
  parents: string[]
  author: string
  authorEmail: string
  date: string
  subject: string
}

export interface LogResult {
  projectId: string
  ref: string
  commits: LogCommit[]
  truncated: boolean
}

/** 提交历史（git log），可按分支与路径过滤。 */
export async function log(input: LogInput): Promise<LogResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const limit = optionalNumber(input.limit, 'limit', 1, 200, 20)
  const ref = input.branch === undefined ? 'HEAD' : requireRefSyntax(input.branch, 'branch')
  const rel = input.path === undefined ? undefined : requireRepoRelPath(input.path, 'path', true)

  await resolveCommit(context, repo.path, ref)
  const args = [
    'log',
    ref,
    `--max-count=${limit + 1}`,
    '--no-color',
    '--pretty=format:%H%x1f%P%x1f%an%x1f%ae%x1f%aI%x1f%s%x1e',
  ]
  if (rel && rel !== '.') args.push('--', rel)
  const result = await git(context, repo.path, args, { timeoutMs: 60_000 })
  if (result.code !== 0) {
    throw gitFailure(result, 'git log 失败', '确认分支存在')
  }

  const commits: LogCommit[] = []
  for (const record of result.stdout.split('\x1e')) {
    const trimmed = record.trim()
    if (trimmed === '') continue
    const parts = trimmed.split('\x1f')
    const sha = parts[0] ?? ''
    if (sha === '') continue
    commits.push({
      sha,
      shortSha: sha.slice(0, 7),
      parents: (parts[1] ?? '').split(' ').filter((parent) => parent !== ''),
      author: parts[2] ?? '',
      authorEmail: parts[3] ?? '',
      date: parts[4] ?? '',
      subject: parts.slice(5).join('\x1f'),
    })
  }

  return { projectId, ref, commits: commits.slice(0, limit), truncated: commits.length > limit }
}

// ---------------------------------------------------------------------------
// 合并
// ---------------------------------------------------------------------------

export interface MergeInput {
  projectId: string
  from: string
  into: string
  message?: string
  /** 冲突时是否 abort（默认 true）：平台不自动解冲突，abort 后仓库保持可用。 */
  abortOnConflict?: boolean
}

export interface MergeResult {
  ok: boolean
  projectId: string
  from: string
  into: string
  conflictFiles: string[]
  aborted: boolean
  upToDate: boolean
  commit?: string
  summary: string
}

function summarize(result: ProcResult): string {
  return (result.stdout || result.stderr).trim().slice(-2000)
}

/**
 * 合并：把 from 合进 into（git merge --no-ff）。
 * 冲突时默认 abort，返回冲突文件；abortOnConflict: false 时留在冲突现场由调用方处理。
 */
export async function merge(input: MergeInput): Promise<MergeResult> {
  const context = ctx()
  const projectId = requireProjectId(input.projectId)
  const repo = requireRepo(context, projectId)
  const from = requireRefSyntax(input.from, 'from')
  const into = await assertBranchName(context, input.into)
  const abortOnConflict = optionalBoolean(input.abortOnConflict, true)
  if (from === into) {
    throw new WorkspaceError('VALIDATION_ERROR', 'from 与 into 不能是同一个分支')
  }

  await resolveCommit(context, repo.path, from)
  const isLocalBranch = await git(context, repo.path, ['show-ref', '--verify', '--quiet', `refs/heads/${into}`])
  if (isLocalBranch.code !== 0) {
    throw new WorkspaceError('BRANCH_NOT_FOUND', `目标分支不存在：${into}`, {
      hint: '本地分支才能接收合并；先从集成分支创建它',
    })
  }

  const mergeHead = await git(context, repo.path, ['rev-parse', '--quiet', '--verify', 'MERGE_HEAD'])
  if (mergeHead.code === 0) {
    throw new WorkspaceError('MERGE_IN_PROGRESS', '仓库正处于一次未完成的合并中', {
      hint: '先 git merge --abort 或解决冲突并 commit',
    })
  }

  const status = await git(context, repo.path, ['status', '--porcelain'])
  if (status.code !== 0) {
    throw gitFailure(status, '读取仓库状态失败', '确认仓库可用')
  }
  if (status.stdout.trim() !== '') {
    const lines = status.stdout.trim().split('\n').slice(0, 10)
    throw new WorkspaceError('REPO_DIRTY', '主工作副本有未提交改动，不能合并', {
      hint: '先提交或 stash 主工作副本里的改动；agent 的改动应该在各自 worktree 里',
      details: { changes: lines },
    })
  }

  const current = await git(context, repo.path, ['rev-parse', '--abbrev-ref', 'HEAD'])
  if (current.code !== 0) {
    throw gitFailure(current, '读取当前分支失败', '确认仓库 HEAD 正常')
  }
  if (current.stdout.trim() !== into) {
    const checkout = await git(context, repo.path, ['checkout', into])
    if (checkout.code !== 0) {
      throw new WorkspaceError('CHECKOUT_FAILED', `切到分支 ${into} 失败：${(checkout.stderr || checkout.stdout).trim().slice(-800)}`, {
        hint: '分支可能被其他 worktree 占用，或存在冲突的未跟踪文件',
      })
    }
  }

  const message = input.message ?? `merge: ${from} into ${into}`
  const merged = await git(context, repo.path, ['merge', '--no-ff', from, '-m', message], { timeoutMs: 120_000 })
  if (merged.code === 0) {
    const head = await git(context, repo.path, ['rev-parse', 'HEAD'])
    const summary = summarize(merged)
    return {
      ok: true,
      projectId,
      from,
      into,
      conflictFiles: [],
      aborted: false,
      upToDate: /already up[- ]to[- ]date/i.test(summary),
      ...(head.code === 0 ? { commit: head.stdout.trim() } : {}),
      summary,
    }
  }

  const unmerged = await git(context, repo.path, ['diff', '--name-only', '--diff-filter=U'])
  const conflictFiles = unmerged.stdout
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line !== '')
    .sort()

  if (conflictFiles.length === 0) {
    throw new WorkspaceError('MERGE_FAILED', `合并失败：${summarize(merged) || '(无输出)'}`, {
      hint: '检查两个分支是否有共同祖先、或 from 是否被 git 拒绝',
    })
  }

  let aborted = false
  let summary = summarize(merged)
  if (abortOnConflict) {
    const abort = await git(context, repo.path, ['merge', '--abort'])
    aborted = abort.code === 0
    if (!aborted) summary += `\n[workspace] merge --abort 失败：${summarize(abort)}`
  }

  return { ok: false, projectId, from, into, conflictFiles, aborted, upToDate: false, summary }
}
