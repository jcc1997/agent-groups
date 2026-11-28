// 模块：work 的知识库子模块 —— 一个项目一个 git 仓库的 markdown 知识库。
//
// 规则来源：docs/design-knowledge.md、docs/kb-mcp-tools.md、docs/mvp.md §5.1 / W5。
//
// 边界：
//   - 只读写 <root>/<projectId>/{memory,notes,maps} 下的 markdown 与 git；
//   - git 只通过 spawnSync('git', args) 调用（参数数组，不经 shell），不依赖网络；
//   - 文件是真相，git 是版本；记忆一条一个文件，只追加 / 作废（status），不删除；
//   - 作者、时间、id 由平台生成，调用方不能伪造；
//   - kbContext 从文件 + tasks 表组装 ≤8KB 注入包，超限按优先级裁剪并置 truncated。
//
// 用法：hub 启动时 initWork(store) 后调用 initKnowledge(store, { rootDir? })；
// 测试用 initKnowledge(store, { rootDir: 临时目录 })，结束时 disposeKnowledge()。
//
// 根目录约定：initKnowledge 的 rootDir 是「项目知识库的父目录」，默认
// <AG_HOME>/knowledge；每个项目落在 <rootDir>/<projectId>/。所以默认完整路径即
// <AG_HOME>/knowledge/<projectId>。

import { randomBytes } from 'node:crypto'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'work.knowledge'

/** 注入包总预算（硬上限）。 */
export const KB_INJECTION_BUDGET_BYTES = 8 * 1024
/** MEMORY.md 注入上限。 */
export const KB_MEMORY_INDEX_MAX_BYTES = 2 * 1024
/** 最近记忆条数。 */
export const KB_RECENT_MEMORY_LIMIT = 8
/** 未完成任务条数。 */
export const KB_OPEN_TASK_LIMIT = 10
/** 单次 kbRead 最多返回的行数（docs/mcp-conventions.md）。 */
export const KB_READ_MAX_LINES = 200
/** kbSearch 默认 / 最大条数。 */
export const KB_SEARCH_DEFAULT_LIMIT = 8
export const KB_SEARCH_MAX_LIMIT = 20
/** 单条搜索片段上限（字符）。 */
export const KB_SNIPPET_MAX_CHARS = 200

// ---------------------------------------------------------------------------
// 错误：结构化错误（code / message / hint / retryable），工具层可直接转成 MCP 错误体。
// ---------------------------------------------------------------------------

export type KnowledgeErrorCode =
  | 'KB_NOT_INITIALIZED'
  | 'KB_NOT_FOUND'
  | 'KB_WRITE_FAILED'
  | 'GIT_FAILED'
  | 'INVALID_ARG'

export interface KnowledgeErrorPayload {
  ok: false
  error: {
    code: KnowledgeErrorCode
    message: string
    hint: string
    retryable: boolean
  }
}

export interface KnowledgeErrorOptions {
  hint?: string
  retryable?: boolean
  cause?: unknown
}

export class KnowledgeError extends Error {
  readonly code: KnowledgeErrorCode
  readonly hint: string
  readonly retryable: boolean

  constructor(code: KnowledgeErrorCode, message: string, options: KnowledgeErrorOptions = {}) {
    super(message, options.cause === undefined ? undefined : { cause: options.cause })
    this.name = 'KnowledgeError'
    this.code = code
    this.hint = options.hint ?? ''
    this.retryable = options.retryable ?? false
  }

  toPayload(): KnowledgeErrorPayload {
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

export function isKnowledgeError(error: unknown): error is KnowledgeError {
  return error instanceof KnowledgeError
}

function invalidArg(message: string, hint?: string): KnowledgeError {
  return new KnowledgeError('INVALID_ARG', message, { hint: hint ?? '', retryable: false })
}

// ---------------------------------------------------------------------------
// 通用工具
// ---------------------------------------------------------------------------

function byteLength(text: string): number {
  return Buffer.byteLength(text, 'utf8')
}

/** 按 UTF-8 字节截断，不切断代理对；超限时补省略号。 */
function truncateUtf8(text: string, maxBytes: number, ellipsis = '…'): string {
  if (maxBytes <= 0) return ''
  if (byteLength(text) <= maxBytes) return text
  const reserve = byteLength(ellipsis)
  const limit = Math.max(0, maxBytes - reserve)
  let used = 0
  let result = ''
  for (const char of text) {
    const size = byteLength(char)
    if (used + size > limit) break
    result += char
    used += size
  }
  return `${result}${ellipsis}`
}

function truncateChars(text: string, maxChars: number): string {
  if (text.length <= maxChars) return text
  return `${text.slice(0, Math.max(0, maxChars - 1))}…`
}

function collapseSpace(text: string): string {
  return text.replace(/\s+/g, ' ').trim()
}

function optionalString(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function requireText(value: unknown, field: string, hint?: string): string {
  if (typeof value !== 'string') {
    throw invalidArg(`${field} 必须是字符串`, hint ?? `请传入非空的 ${field}`)
  }
  const text = value.trim()
  if (!text) throw invalidArg(`${field} 不能为空`, hint ?? `请传入非空的 ${field}`)
  return text
}

const SAFE_ID_RE = /^[\p{L}\p{N}_:.-]+$/u

/**
 * id / scope / projectId 只允许字母数字与 _ : . -，且不能含路径分隔符或 `..`。
 * 这是路径穿越的第一道门：替换、读取、搜索都不会把外部路径拼进来。
 */
function requireSafeId(value: unknown, field: string): string {
  const text = requireText(value, field)
  if (
    text.length > 200 ||
    text === '.' ||
    text.startsWith('.') ||
    text.includes('..') ||
    text.includes('/') ||
    text.includes('\\') ||
    text.includes('\0') ||
    /[\r\n]/.test(text) ||
    !SAFE_ID_RE.test(text)
  ) {
    throw invalidArg(`${field} 非法：${JSON.stringify(text)}`, `${field} 只能包含字母、数字、_ : . -，不能含路径分隔符或 ..`)
  }
  return text
}

function validateProjectId(value: unknown): string {
  return requireSafeId(value, 'projectId')
}

// ---------------------------------------------------------------------------
// 初始化与上下文
// ---------------------------------------------------------------------------

export interface KnowledgeInitOptions {
  /**
   * 项目知识库的父目录；每个项目落在 <rootDir>/<projectId>/。
   * 默认 <AG_HOME>/knowledge，所以完整默认路径是 <AG_HOME>/knowledge/<projectId>。
   */
  rootDir?: string
  /** git 可执行文件；默认 git。测试可注入不存在的路径验证 GIT_FAILED。 */
  gitBin?: string
  /** 时间源；默认 new Date()。测试可固定时间。 */
  now?: () => string | Date
}

interface KnowledgeContext {
  store?: Store
  rootDir: string
  gitBin: string
  now: () => string | Date
}

let bound: KnowledgeContext | undefined

function defaultRootDir(): string {
  const envHome = process.env.AG_HOME
  if (envHome && envHome.trim()) return path.join(path.resolve(envHome.trim()), 'knowledge')
  return path.join(os.homedir(), '.agent-groups', 'knowledge')
}

/** 绑定存储与知识库根目录。hub 启动时调用一次；测试可对每个临时库重复调用。 */
export function initKnowledge(store: Store, options: KnowledgeInitOptions = {}): void {
  if (!store || typeof store !== 'object') {
    throw invalidArg('initKnowledge 需要 store', '先调用 openStore，再 initKnowledge(store)')
  }
  bound = {
    store,
    rootDir: path.resolve(options.rootDir ?? defaultRootDir()),
    gitBin: options.gitBin ?? 'git',
    now: options.now ?? (() => new Date()),
  }
}

/** 解绑（主要给测试收尾用）。 */
export function disposeKnowledge(): void {
  bound = undefined
}

function effectiveRootDir(): string {
  return bound ? bound.rootDir : defaultRootDir()
}

/** 当前知识库根目录（不含 projectId）。 */
export function knowledgeRootDir(): string {
  return effectiveRootDir()
}

/** 某个项目的知识库目录（只拼接，不创建、不检查存在性）。 */
export function knowledgeDirFor(projectId: string): string {
  const id = validateProjectId(projectId)
  const root = effectiveRootDir()
  const dir = path.resolve(root, id)
  if (dir !== root && !dir.startsWith(`${root}${path.sep}`)) {
    throw invalidArg(`projectId 越出知识库根目录：${id}`, 'projectId 不允许包含路径分隔符或 ..')
  }
  return dir
}

function projectDirFor(projectId: string): string {
  return knowledgeDirFor(projectId)
}

function currentTimestamp(): string {
  const value = bound ? bound.now() : new Date()
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? new Date().toISOString() : date.toISOString()
}

// ---------------------------------------------------------------------------
// frontmatter（只解析平台自己生成的 YAML 子集，不引依赖）
// ---------------------------------------------------------------------------

type FrontmatterValue = string | string[]
type FrontmatterData = Record<string, FrontmatterValue>

interface ParsedDocument {
  data: FrontmatterData
  body: string
}

function unquoteScalar(value: string): string {
  const text = value.trim()
  if (text.startsWith('"') && text.endsWith('"') && text.length >= 2) {
    try {
      const parsed: unknown = JSON.parse(text)
      if (typeof parsed === 'string') return parsed
    } catch {
      return text.slice(1, -1)
    }
  }
  if (text.startsWith("'") && text.endsWith("'") && text.length >= 2) {
    return text.slice(1, -1).replace(/''/g, "'")
  }
  return text
}

function splitInlineList(text: string): string[] {
  const items: string[] = []
  let current = ''
  let quote = ''
  for (const char of text) {
    if (quote) {
      current += char
      if (char === quote) quote = ''
      continue
    }
    if (char === '"' || char === "'") {
      quote = char
      current += char
      continue
    }
    if (char === ',') {
      if (current.trim()) items.push(unquoteScalar(current))
      current = ''
      continue
    }
    current += char
  }
  if (current.trim()) items.push(unquoteScalar(current))
  return items
}

function parseDocument(raw: string): ParsedDocument {
  const lines = raw.replace(/^\uFEFF/, '').replace(/\r\n/g, '\n').split('\n')
  if (lines.length === 0 || (lines[0] ?? '').trim() !== '---') {
    return { data: {}, body: raw.trim() }
  }
  let end = -1
  for (let index = 1; index < lines.length; index += 1) {
    if ((lines[index] ?? '').trim() === '---') {
      end = index
      break
    }
  }
  if (end < 0) return { data: {}, body: raw.trim() }

  const data: FrontmatterData = {}
  let currentKey = ''
  for (let index = 1; index < end; index += 1) {
    const line = lines[index] ?? ''
    if (!line.trim() || line.trim().startsWith('#')) continue
    const indented = /^[\t ]+/.test(line)
    const trimmed = line.trim()
    if (indented && trimmed.startsWith('- ') && currentKey) {
      const existing = data[currentKey]
      const list = Array.isArray(existing) ? existing : []
      list.push(unquoteScalar(trimmed.slice(2)))
      data[currentKey] = list
      continue
    }
    const colon = line.indexOf(':')
    if (colon <= 0) continue
    const key = line.slice(0, colon).trim()
    if (!key) continue
    currentKey = key
    const rest = line.slice(colon + 1).trim()
    if (!rest || rest === '-') {
      data[key] = ''
      continue
    }
    if (rest.startsWith('[') && rest.endsWith(']')) {
      const inner = rest.slice(1, -1).trim()
      data[key] = inner ? splitInlineList(inner) : []
      continue
    }
    data[key] = unquoteScalar(rest)
  }

  const body = lines
    .slice(end + 1)
    .join('\n')
    .replace(/^\n+/, '')
    .replace(/\s+$/, '')
  return { data, body }
}

function scalarOf(value: FrontmatterValue | undefined): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value)) return value.join(', ')
  return ''
}

function formatScalar(value: string): string {
  if (value === '') return '-'
  if (/^[A-Za-z0-9_./:@+-]+$/.test(value)) return value
  return JSON.stringify(value)
}

function serializeFrontmatter(data: FrontmatterData): string {
  const lines: string[] = ['---']
  for (const [key, value] of Object.entries(data)) {
    if (Array.isArray(value)) {
      lines.push(`${key}: [${value.map((item) => formatScalar(item)).join(', ')}]`)
    } else {
      lines.push(`${key}: ${formatScalar(value)}`)
    }
  }
  lines.push('---')
  return lines.join('\n')
}

// ---------------------------------------------------------------------------
// 目录扫描与条目映射
// ---------------------------------------------------------------------------

export type KnowledgeEntryType = 'memory' | 'note' | 'map'

export interface KnowledgeEntry {
  id: string
  title: string
  kind: string
  scope: string
  status: string
  /** 相对项目知识库根目录的 posix 路径，例：memory/m-7f2a-搜索先用-grep.md */
  path: string
  summary: string
  type: KnowledgeEntryType
  createdAt: string
}

interface ScannedEntry extends KnowledgeEntry {
  absolutePath: string
  body: string
  raw: string
  frontmatter: FrontmatterData
  mtimeMs: number
}

const ENTRY_DIRS: readonly { dir: string; type: KnowledgeEntryType }[] = [
  { dir: 'memory', type: 'memory' },
  { dir: 'notes', type: 'note' },
  { dir: 'maps', type: 'map' },
]

function walkMarkdown(dir: string): string[] {
  let dirents: fs.Dirent[]
  try {
    dirents = fs.readdirSync(dir, { withFileTypes: true })
  } catch {
    return []
  }
  const files: string[] = []
  for (const dirent of dirents) {
    if (dirent.name.startsWith('.')) continue
    const absolute = path.join(dir, dirent.name)
    if (dirent.isDirectory()) {
      files.push(...walkMarkdown(absolute))
    } else if (dirent.isFile() && dirent.name.toLowerCase().endsWith('.md')) {
      files.push(absolute)
    }
  }
  return files.sort()
}

function toRelative(kbDir: string, absolutePath: string): string {
  return path.relative(kbDir, absolutePath).split(path.sep).join('/')
}

function firstHeading(body: string): string {
  for (const line of body.split('\n')) {
    const text = line.trim()
    if (text.startsWith('#')) return text.replace(/^#+\s*/, '').trim()
  }
  return ''
}

function firstContentLine(body: string): string {
  for (const line of body.split('\n')) {
    const text = line.trim()
    if (!text || text.startsWith('#')) continue
    return text.replace(/^[-*>]\s*/, '').replace(/[`*_]/g, '').trim()
  }
  return ''
}

function defaultKind(type: KnowledgeEntryType): string {
  if (type === 'memory') return 'fact'
  if (type === 'note') return 'note'
  return 'map'
}

function buildEntry(kbDir: string, type: KnowledgeEntryType, absolutePath: string, raw: string): ScannedEntry {
  const { data, body } = parseDocument(raw)
  const fallbackId = path.basename(absolutePath, path.extname(absolutePath))
  const id = scalarOf(data['id']) || fallbackId
  const kind = scalarOf(data['kind']) || scalarOf(data['type']) || defaultKind(type)
  const scope = scalarOf(data['scope']) || 'project'
  const status = scalarOf(data['status']) || 'active'
  const heading = firstHeading(body)
  const contentLine = firstContentLine(body)
  const title = scalarOf(data['title']) || heading || contentLine || id
  const summarySource = scalarOf(data['summary']) || contentLine || heading || title
  const summary = truncateChars(collapseSpace(summarySource), 160)
  const createdAt =
    scalarOf(data['created_at']) ||
    scalarOf(data['created']) ||
    scalarOf(data['ts']) ||
    fileMtimeIso(absolutePath)
  let mtimeMs = 0
  try {
    mtimeMs = fs.statSync(absolutePath).mtimeMs
  } catch {
    mtimeMs = 0
  }
  return {
    id,
    title: truncateChars(collapseSpace(title), 160),
    kind,
    scope,
    status,
    path: toRelative(kbDir, absolutePath),
    summary,
    type,
    createdAt,
    absolutePath,
    body,
    raw,
    frontmatter: data,
    mtimeMs,
  }
}

function fileMtimeIso(absolutePath: string): string {
  try {
    return new Date(fs.statSync(absolutePath).mtimeMs).toISOString()
  } catch {
    return new Date(0).toISOString()
  }
}

function byNewest(a: ScannedEntry, b: ScannedEntry): number {
  const created = b.createdAt.localeCompare(a.createdAt)
  if (created !== 0) return created
  if (b.mtimeMs !== a.mtimeMs) return b.mtimeMs - a.mtimeMs
  return a.path.localeCompare(b.path)
}

function scanEntries(projectId: string): ScannedEntry[] {
  const kbDir = projectDirFor(projectId)
  const entries: ScannedEntry[] = []
  for (const { dir, type } of ENTRY_DIRS) {
    for (const absolute of walkMarkdown(path.join(kbDir, dir))) {
      let raw = ''
      try {
        raw = fs.readFileSync(absolute, 'utf8')
      } catch {
        continue
      }
      entries.push(buildEntry(kbDir, type, absolute, raw))
    }
  }
  return entries.sort(byNewest)
}

function toPublicEntry(entry: ScannedEntry): KnowledgeEntry {
  return {
    id: entry.id,
    title: entry.title,
    kind: entry.kind,
    scope: entry.scope,
    status: entry.status,
    path: entry.path,
    summary: entry.summary,
    type: entry.type,
    createdAt: entry.createdAt,
  }
}

// ---------------------------------------------------------------------------
// git：懒初始化 + 每次写一 commit
// ---------------------------------------------------------------------------

interface GitResult {
  status: number
  stdout: string
  stderr: string
}

function runGit(cwd: string, args: string[], extraEnv: NodeJS.ProcessEnv = {}): GitResult {
  const gitBin = bound?.gitBin ?? 'git'
  const result = spawnSync(gitBin, args, {
    cwd,
    encoding: 'utf8',
    maxBuffer: 8 * 1024 * 1024,
    env: { ...process.env, GIT_TERMINAL_PROMPT: '0', ...extraEnv },
  })
  if (result.error) {
    throw new KnowledgeError('GIT_FAILED', `无法执行 git（${gitBin}）：${result.error.message}`, {
      hint: '确认已安装 git，或通过 initKnowledge({ gitBin }) 指定可执行文件',
      retryable: true,
      cause: result.error,
    })
  }
  return {
    status: result.status ?? -1,
    stdout: typeof result.stdout === 'string' ? result.stdout : '',
    stderr: typeof result.stderr === 'string' ? result.stderr : '',
  }
}

function gitFailure(action: string, result: GitResult): KnowledgeError {
  const detail = collapseSpace(result.stderr || result.stdout).slice(0, 500)
  return new KnowledgeError('GIT_FAILED', `${action} 失败（exit ${result.status}）${detail ? `：${detail}` : ''}`, {
    hint: '知识库文件已写盘但未提交；检查 git 配置后重试同一操作（文件不会丢）',
    retryable: true,
  })
}

function gitIdentity(agentId: string): NodeJS.ProcessEnv {
  const name = agentId.replace(/[\r\n<>]/g, ' ').trim() || 'agent'
  const emailName = agentId.replace(/[^A-Za-z0-9._-]/g, '-') || 'agent'
  return {
    GIT_AUTHOR_NAME: name,
    GIT_AUTHOR_EMAIL: `${emailName}@agent-groups.local`,
    GIT_COMMITTER_NAME: name,
    GIT_COMMITTER_EMAIL: `${emailName}@agent-groups.local`,
  }
}

function headCommit(cwd: string): string {
  const result = runGit(cwd, ['rev-parse', 'HEAD'])
  return result.status === 0 ? result.stdout.trim() : ''
}

function commitAll(cwd: string, message: string, agentId: string): string {
  const add = runGit(cwd, ['add', '-A'])
  if (add.status !== 0) throw gitFailure('git add', add)
  const staged = runGit(cwd, ['diff', '--cached', '--quiet'])
  if (staged.status === 0) return headCommit(cwd)
  if (staged.status !== 1) throw gitFailure('git diff --cached', staged)
  const commit = runGit(cwd, ['-c', 'commit.gpgsign=false', 'commit', '-q', '-m', message], gitIdentity(agentId))
  if (commit.status !== 0) throw gitFailure('git commit', commit)
  const commitId = headCommit(cwd)
  if (!commitId) {
    throw new KnowledgeError('GIT_FAILED', 'git commit 成功但读不到 HEAD', {
      hint: '检查知识库仓库是否被外部工具破坏；重试写操作',
      retryable: true,
    })
  }
  return commitId
}

function ensureRepo(projectId: string): string {
  const kbDir = projectDirFor(projectId)
  try {
    if (fs.existsSync(kbDir) && !fs.statSync(kbDir).isDirectory()) {
      throw new KnowledgeError('KB_WRITE_FAILED', `知识库路径不是目录：${kbDir}`, {
        hint: '检查 rootDir 与 projectId；该路径被同名文件占用',
      })
    }
    for (const { dir } of ENTRY_DIRS) {
      fs.mkdirSync(path.join(kbDir, dir), { recursive: true })
    }
    if (!fs.existsSync(path.join(kbDir, '.git'))) {
      const init = runGit(kbDir, ['init', '-q'])
      if (init.status !== 0) throw gitFailure('git init', init)
    }
    return kbDir
  } catch (error) {
    if (error instanceof KnowledgeError) throw error
    throw new KnowledgeError('KB_WRITE_FAILED', `创建知识库目录失败：${kbDir}：${(error as Error).message}`, {
      hint: '检查 rootDir 权限与磁盘空间；rootDir 可用 initKnowledge 指定',
      retryable: false,
      cause: error,
    })
  }
}

function writeTextFile(absolutePath: string, text: string): void {
  try {
    fs.mkdirSync(path.dirname(absolutePath), { recursive: true })
    fs.writeFileSync(absolutePath, text, 'utf8')
  } catch (error) {
    throw new KnowledgeError('KB_WRITE_FAILED', `写入知识库文件失败：${absolutePath}：${(error as Error).message}`, {
      hint: '检查知识库目录权限与磁盘空间；rootDir 可用 initKnowledge 指定',
      retryable: false,
      cause: error,
    })
  }
}

function readTextFile(absolutePath: string): string {
  try {
    return fs.readFileSync(absolutePath, 'utf8')
  } catch (error) {
    throw new KnowledgeError('KB_NOT_FOUND', `读取知识库文件失败：${absolutePath}：${(error as Error).message}`, {
      hint: '文件可能被外部改动；先用 kb_index 或 kb_search 重新确认 id',
      retryable: false,
      cause: error,
    })
  }
}

// ---------------------------------------------------------------------------
// 记忆：一条记忆一个文件
// ---------------------------------------------------------------------------

export const MEMORY_KINDS = ['decision', 'fact', 'constraint', 'preference', 'question', 'handoff'] as const

export type MemoryKind = (typeof MEMORY_KINDS)[number]

const MEMORY_KIND_SET: ReadonlySet<string> = new Set(MEMORY_KINDS)

export interface MemoryCaptureInput {
  projectId: string
  /** 写入 author 的 agent id，由工具层从会话身份注入，agent 不能伪造。 */
  agentId: string
  /** 一句话记忆；超过两行应改写成 note_write。平台不强制行数，注入包只取前 600 字节。 */
  text: string
  kind: MemoryKind
  /** project / req_xxx / task:xxx */
  scope: string
  refs?: string[]
  /** 要作废的旧记忆 id；旧文件 status 改为 superseded，文件保留。 */
  supersedes?: string
}

export interface MemoryCaptureResult {
  id: string
  /** 相对项目知识库根目录的 posix 路径。 */
  path: string
  /** 本次写入产生的 commit；无变更时为空串。 */
  commit: string
}

function requireMemoryKind(value: unknown): MemoryKind {
  if (typeof value !== 'string' || !MEMORY_KIND_SET.has(value)) {
    throw invalidArg(`kind 非法：${String(value)}`, `可用值：${MEMORY_KINDS.join(' / ')}`)
  }
  return value as MemoryKind
}

function requireAgentId(value: unknown): string {
  const text = requireText(value, 'agentId', '写记忆必须带 agent 身份')
  if (text.length > 200 || text.includes('/') || text.includes('\\') || text.includes('..') || /[\r\n]/.test(text)) {
    throw invalidArg(`agentId 非法：${JSON.stringify(text)}`, 'agentId 不能含路径分隔符、.. 或换行')
  }
  return text
}

function requireScope(value: unknown): string {
  const text = requireSafeId(value, 'scope')
  return text
}

function normalizeRefs(value: unknown): string[] {
  if (value === undefined || value === null) return []
  const list = Array.isArray(value) ? value : [value]
  const refs: string[] = []
  for (const item of list) {
    const ref = requireSafeId(item, 'refs')
    if (!refs.includes(ref)) refs.push(ref)
  }
  return refs
}

function deriveTitle(text: string): string {
  const firstLine = text.split(/\r?\n/).find((line) => line.trim()) ?? text
  const cleaned = firstLine
    .replace(/^#+\s*/, '')
    .replace(/[`*_>]/g, '')
    .trim()
  return truncateChars(cleaned || '未命名记忆', 120)
}

function slugify(title: string, fallback: string): string {
  const slug = title
    .normalize('NFKC')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
  return slug || fallback
}

function allocateMemoryId(existing: ReadonlySet<string>): string {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    const id = `m-${randomBytes(4).toString('hex')}`
    if (!existing.has(id)) return id
  }
  throw new KnowledgeError('KB_WRITE_FAILED', '无法分配唯一的记忆 id', {
    hint: '知识库记忆过多或随机源异常；重试写操作',
    retryable: true,
  })
}

function markSuperseded(entry: ScannedEntry): boolean {
  const parsed = parseDocument(entry.raw)
  if (scalarOf(parsed.data['status']).toLowerCase() === 'superseded') return false
  parsed.data['status'] = 'superseded'
  const content = `${serializeFrontmatter(parsed.data)}\n${parsed.body ? `${parsed.body}\n` : ''}`
  writeTextFile(entry.absolutePath, content)
  return true
}

/**
 * 写一条原子记忆：新建 memory/<可读文件名>.md + git commit。
 * 传 supersedes 时，旧文件 frontmatter status 改为 superseded（文件不删），与新文件同一个 commit。
 */
export function memoryCapture(input: MemoryCaptureInput): MemoryCaptureResult {
  if (!bound) {
    throw new KnowledgeError('KB_NOT_INITIALIZED', '知识库未初始化，拒绝写文件', {
      hint: '先调用 initKnowledge(store, { rootDir? }) 绑定知识库根目录；避免误写到默认 ~/.agent-groups',
      retryable: false,
    })
  }
  const projectId = validateProjectId(input?.projectId)
  const agentId = requireAgentId(input?.agentId)
  const text = requireText(input?.text, 'text', '记忆正文不能为空；一句话写「是什么」，不写过程')
  const kind = requireMemoryKind(input?.kind)
  const scope = requireScope(input?.scope)
  const refs = normalizeRefs(input?.refs)
  const supersedes =
    input?.supersedes === undefined || input.supersedes === null || input.supersedes === ''
      ? undefined
      : requireSafeId(input.supersedes, 'supersedes')

  const existing = scanEntries(projectId)
  let target: ScannedEntry | undefined
  if (supersedes) {
    target = existing.find((entry) => entry.id === supersedes)
    if (!target) {
      throw new KnowledgeError('KB_NOT_FOUND', `要取代的记忆不存在：${supersedes}`, {
        hint: '先用 kb_search / kb_index 找到旧记忆 id，再填 supersedes；不要凭空作废',
        retryable: false,
      })
    }
  }

  const kbDir = ensureRepo(projectId)
  const id = allocateMemoryId(new Set(existing.map((entry) => entry.id)))
  const title = deriveTitle(text)
  const filename = `${id}-${slugify(title, kind)}.md`
  const relativePath = `memory/${filename}`
  const absolutePath = path.join(kbDir, 'memory', filename)
  const createdAt = currentTimestamp()

  const frontmatter: FrontmatterData = {
    id,
    title,
    kind,
    scope,
    agent: agentId,
    created_at: createdAt,
    refs,
    supersedes: supersedes ?? '',
    status: 'active',
  }
  const content = `${serializeFrontmatter(frontmatter)}\n${text}\n`
  writeTextFile(absolutePath, content)

  if (target) markSuperseded(target)

  const suffix = supersedes ? ` (supersedes ${supersedes})` : ''
  const commit = commitAll(kbDir, `write(memory_capture): ${scope} ${title}${suffix}`, agentId)
  return { id, path: relativePath, commit }
}

// ---------------------------------------------------------------------------
// 读取：索引 / 按 id 读 / 搜索
// ---------------------------------------------------------------------------

/** 条目列表；project 知识库尚未创建时返回空数组（读操作不创建目录）。 */
export function kbIndex(projectId: string): KnowledgeEntry[] {
  const id = validateProjectId(projectId)
  return scanEntries(id).map(toPublicEntry)
}

export type KbReadRange = string | { start: number; end?: number } | [number, number]

export interface KbReadResult {
  id: string
  title: string
  kind: string
  scope: string
  status: string
  path: string
  /** 文件内容（含 frontmatter）；超出单次上限时截断。 */
  content: string
  totalLines: number
  range?: { start: number; end: number }
  truncated: boolean
  frontmatter: Record<string, string | string[]>
}

function parseRange(range: KbReadRange | undefined): { start: number; end: number } | undefined {
  if (range === undefined || range === null) return undefined
  let start = 0
  let end = 0
  if (typeof range === 'string') {
    const match = /^\s*(\d+)\s*(?:-\s*(\d+))?\s*$/.exec(range)
    if (!match) {
      throw invalidArg(`range 非法：${JSON.stringify(range)}`, 'range 形如 "24-60" 或 "24"（1 起始）')
    }
    start = Number(match[1] ?? '')
    end = match[2] === undefined ? start : Number(match[2])
  } else if (Array.isArray(range)) {
    start = Number(range[0])
    end = range[1] === undefined ? start : Number(range[1])
  } else if (typeof range === 'object') {
    start = Number(range.start)
    end = range.end === undefined ? start : Number(range.end)
  } else {
    throw invalidArg('range 必须是字符串或 { start, end }', '例："24-60" 或 { start: 24, end: 60 }')
  }
  if (!Number.isInteger(start) || start < 1) {
    throw invalidArg(`range 起始行非法：${String(start)}`, '行号从 1 开始')
  }
  if (!Number.isInteger(end) || end < start) {
    throw invalidArg(`range 结束行非法：${String(end)}`, '结束行必须大于等于起始行')
  }
  return { start, end }
}

function splitFileLines(raw: string): string[] {
  const lines = raw.replace(/\r\n/g, '\n').split('\n')
  if (lines.length > 1 && lines[lines.length - 1] === '') lines.pop()
  return lines
}

/**
 * 按 id 读一条记忆 / 知识页 / 地图。range 按文件行号（含 frontmatter），1 起始，单次最多 200 行。
 */
export function kbRead(projectId: string, id: string, range?: KbReadRange): KbReadResult {
  const project = validateProjectId(projectId)
  const targetId = requireSafeId(id, 'id')
  const entries = scanEntries(project)
  const entry = entries.find((item) => {
    if (item.id === targetId) return true
    const base = path.basename(item.path, path.extname(item.path))
    return base === targetId
  })
  if (!entry) {
    throw new KnowledgeError('KB_NOT_FOUND', `知识库条目不存在：${targetId}`, {
      hint: '先用 kb_index 列出条目，或 kb_search 按关键词找 id',
      retryable: false,
    })
  }

  const raw = entry.raw
  const lines = splitFileLines(raw)
  const totalLines = lines.length
  const requested = parseRange(range)
  if (requested && requested.start > totalLines) {
    throw invalidArg(`range 起始行 ${requested.start} 超出文件总行数 ${totalLines}`, '先用不带 range 的 kbRead 看 totalLines')
  }
  let from: number
  let to: number
  let truncated: boolean
  if (requested) {
    from = requested.start
    to = Math.min(requested.end, from + KB_READ_MAX_LINES - 1, totalLines)
    if (to < from) to = from - 1
    truncated = requested.end - requested.start + 1 > KB_READ_MAX_LINES
  } else {
    from = 1
    to = Math.min(totalLines, KB_READ_MAX_LINES)
    truncated = totalLines > KB_READ_MAX_LINES
  }
  const content = from <= to ? lines.slice(from - 1, to).join('\n') : ''

  const result: KbReadResult = {
    id: entry.id,
    title: entry.title,
    kind: entry.kind,
    scope: entry.scope,
    status: entry.status,
    path: entry.path,
    content,
    totalLines,
    truncated,
    frontmatter: entry.frontmatter,
  }
  if (requested) result.range = { start: from, end: to }
  return result
}

export interface KbSearchOptions {
  limit?: number
  /** 按 kind 过滤（记忆的 decision/fact/...，或 note/map 的 type）。 */
  kind?: string
}

export interface KbSearchHit {
  id: string
  title: string
  kind: string
  scope: string
  status: string
  path: string
  summary: string
  snippet: string
  type: KnowledgeEntryType
  createdAt: string
  score: number
}

export interface KbSearchResult {
  query: string
  total: number
  results: KbSearchHit[]
}

function normalizeLimit(value: unknown): number {
  if (value === undefined || value === null) return KB_SEARCH_DEFAULT_LIMIT
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    throw invalidArg(`limit 非法：${String(value)}`, `limit 为 1–${KB_SEARCH_MAX_LIMIT} 的整数，默认 ${KB_SEARCH_DEFAULT_LIMIT}`)
  }
  const limit = Math.trunc(value)
  if (limit < 1) throw invalidArg(`limit 非法：${String(value)}`, `limit 为 1–${KB_SEARCH_MAX_LIMIT} 的整数`)
  return Math.min(limit, KB_SEARCH_MAX_LIMIT)
}

function makeSnippet(entry: ScannedEntry, term: string): string {
  const body = entry.body
  const lower = body.toLowerCase()
  const hit = term ? lower.indexOf(term) : -1
  const start = hit > 60 ? hit - 60 : 0
  const end = hit >= 0 ? hit + term.length + 140 : 200
  let snippet = collapseSpace(body.slice(start, end))
  if (!snippet) snippet = entry.summary || entry.title
  snippet = truncateChars(snippet, KB_SNIPPET_MAX_CHARS)
  if (hit > 60) snippet = `…${snippet}`
  return snippet
}

/**
 * 文件名 + 内容子串搜索（不分词）；多个关键词以空格分隔时要求全部命中。
 * 只返回 id / 标题 / 路径 / 片段，不返回整篇。
 */
export function kbSearch(projectId: string, query: string, options: KbSearchOptions = {}): KbSearchResult {
  const project = validateProjectId(projectId)
  const text = requireText(query, 'query', '先想一个关键词；中文/英文都按子串匹配，不需要分词')
  const terms = text.toLowerCase().split(/\s+/).filter(Boolean)
  if (terms.length === 0) throw invalidArg('query 不能为空', '先想一个关键词再搜')
  const limit = normalizeLimit(options?.limit)
  const kindFilter = typeof options?.kind === 'string' && options.kind.trim() ? options.kind.trim().toLowerCase() : ''

  const hits: KbSearchHit[] = []
  for (const entry of scanEntries(project)) {
    if (kindFilter && entry.kind.toLowerCase() !== kindFilter && entry.type !== kindFilter) continue
    const haystack = `${entry.path}\n${entry.raw}`.toLowerCase()
    if (!terms.every((term) => haystack.includes(term))) continue

    let score = 0
    const titleLower = entry.title.toLowerCase()
    const pathLower = entry.path.toLowerCase()
    for (const term of terms) {
      if (titleLower.includes(term)) score += 3
      if (pathLower.includes(term)) score += 2
      let index = 0
      let occurrences = 0
      while (occurrences < 5) {
        const found = haystack.indexOf(term, index)
        if (found < 0) break
        occurrences += 1
        index = found + term.length
      }
      score += occurrences
    }
    hits.push({
      id: entry.id,
      title: entry.title,
      kind: entry.kind,
      scope: entry.scope,
      status: entry.status,
      path: entry.path,
      summary: entry.summary,
      snippet: makeSnippet(entry, terms[0] ?? ''),
      type: entry.type,
      createdAt: entry.createdAt,
      score,
    })
  }

  hits.sort((a, b) => b.score - a.score || b.createdAt.localeCompare(a.createdAt) || a.path.localeCompare(b.path))
  return { query: text, total: hits.length, results: hits.slice(0, limit) }
}

// ---------------------------------------------------------------------------
// 注入包：文件 + tasks 表 → ≤8KB
// ---------------------------------------------------------------------------

export interface InjectionPackageScope {
  projectId: string
  requirementId?: string
}

export interface InjectionPackageSummary {
  id: string
  title: string
  status: string
}

export interface InjectionMemorySummary extends InjectionPackageSummary {
  kind: string
  scope: string
  createdAt: string
  /** 记忆正文，最多 600 字节（保留结论本身，不塞全文）。 */
  text: string
}

export interface InjectionTaskSummary extends InjectionPackageSummary {
  assigneeAgentId?: string
}

/**
 * 认领需求时下发的注入包。
 * 字段与 M1 占位保持一致，只把 status 从 stub 改为 ready，并填真实内容。
 */
export interface InjectionPackage {
  version: 1
  status: 'ready' | 'stub'
  scope: InjectionPackageScope
  memoryIndex: string
  activeRequirements: InjectionPackageSummary[]
  requirementReadme: string | null
  recentMemories: InjectionMemorySummary[]
  openQuestions: string[]
  openTasks: InjectionTaskSummary[]
  sizeBytes: number
  budgetBytes: number
  truncated: boolean
  generatedAt: string
  note: string
}

function buildMemoryIndex(kbDir: string, entries: ScannedEntry[]): string {
  const memoryFile = path.join(kbDir, 'MEMORY.md')
  try {
    if (fs.existsSync(memoryFile)) {
      const raw = fs.readFileSync(memoryFile, 'utf8').trim()
      if (raw) return truncateUtf8(raw, KB_MEMORY_INDEX_MAX_BYTES)
    }
  } catch {
    // 读不到 MEMORY.md 时退化为自动索引，不阻塞认领。
  }
  if (entries.length === 0) return ''

  const lines: string[] = ['# 记忆索引']
  for (const entry of entries) {
    const next = `- [${entry.id}] ${entry.title}（${entry.kind}/${entry.scope}/${entry.status}）`
    const candidate = [...lines, next].join('\n')
    if (byteLength(candidate) > KB_MEMORY_INDEX_MAX_BYTES) break
    lines.push(next)
  }
  return truncateUtf8(lines.join('\n'), KB_MEMORY_INDEX_MAX_BYTES)
}

function readRequirementReadme(kbDir: string, requirementId: string | undefined): string | null {
  if (!requirementId) return null
  const absolute = path.join(kbDir, 'requirements', requirementId, 'README.md')
  try {
    if (!fs.existsSync(absolute)) return null
    const lines = splitFileLines(fs.readFileSync(absolute, 'utf8'))
    return truncateUtf8(lines.slice(0, 80).join('\n').trim(), 4 * 1024)
  } catch {
    return null
  }
}

function readOpenQuestions(kbDir: string): string[] {
  const absolute = path.join(kbDir, 'maps', 'open-questions.md')
  try {
    if (!fs.existsSync(absolute)) return []
    const lines = splitFileLines(fs.readFileSync(absolute, 'utf8'))
    const questions: string[] = []
    for (const line of lines) {
      const match = /^\s*[-*]\s+(.+)$/.exec(line)
      if (!match) continue
      const question = truncateChars(collapseSpace(match[1] ?? ''), 200)
      if (!question) continue
      questions.push(question)
      if (questions.length >= 10) break
    }
    return questions
  } catch {
    return []
  }
}

function readOpenTasks(
  store: Store | undefined,
  projectId: string,
  requirementId: string | undefined,
): InjectionTaskSummary[] {
  if (!store || !requirementId) return []
  const rows = store.all<Record<string, unknown>>(
    `SELECT t.id AS id, t.title AS title, t.status AS status, t.assignee_agent_id AS assignee_agent_id
       FROM tasks t
       JOIN requirements r ON r.id = t.requirement_id
      WHERE t.requirement_id = ?
        AND r.project_id = ?
        AND t.status <> 'done'
      ORDER BY t.created_at ASC, t.rowid ASC
      LIMIT ?`,
    requirementId,
    projectId,
    KB_OPEN_TASK_LIMIT,
  )
  const tasks: InjectionTaskSummary[] = []
  for (const row of rows) {
    const id = optionalString(row['id'])
    if (!id) continue
    const task: InjectionTaskSummary = {
      id,
      title: optionalString(row['title']),
      status: optionalString(row['status']) || 'todo',
    }
    const assignee = optionalString(row['assignee_agent_id'])
    if (assignee) task.assigneeAgentId = assignee
    tasks.push(task)
  }
  return tasks
}

function serializedSize(pkg: InjectionPackage): number {
  return byteLength(JSON.stringify(pkg))
}

function isEmptyInjection(pkg: InjectionPackage): boolean {
  return (
    pkg.memoryIndex === '' &&
    !pkg.requirementReadme &&
    pkg.activeRequirements.length === 0 &&
    pkg.recentMemories.length === 0 &&
    pkg.openTasks.length === 0 &&
    pkg.openQuestions.length === 0
  )
}

function halveText(text: string): string {
  const bytes = byteLength(text)
  if (bytes <= 1) return ''
  const next = truncateUtf8(text, Math.max(0, Math.floor(bytes / 2)))
  return next === text ? '' : next
}

/** 按优先级从低到高裁剪：未决问题 → 未完成任务 → 最近记忆 → 需求 README → MEMORY.md。 */
function shrinkOnce(pkg: InjectionPackage): boolean {
  if (pkg.openQuestions.length > 0) {
    pkg.openQuestions.pop()
    return true
  }
  if (pkg.openTasks.length > 0) {
    pkg.openTasks.pop()
    return true
  }
  if (pkg.recentMemories.length > 0) {
    pkg.recentMemories.pop()
    return true
  }
  if (pkg.requirementReadme) {
    const next = halveText(pkg.requirementReadme)
    pkg.requirementReadme = next || null
    return true
  }
  if (pkg.memoryIndex) {
    pkg.memoryIndex = halveText(pkg.memoryIndex)
    return true
  }
  return false
}

/**
 * 真实注入包：MEMORY.md（≤2KB）+ 最近 8 条记忆 + 未完成任务（≤10 条）+ 需求 README + 未决问题。
 * 总大小超过 8KB 时按优先级裁剪，并置 truncated=true。
 *
 * requirementId 可选；不传时 openTasks / requirementReadme 为空。
 * store 不传时回退到 initKnowledge 绑定的 store。
 */
export function buildInjectionPackage(
  projectId: string,
  requirementId?: string,
  store?: Store,
): InjectionPackage {
  const project = validateProjectId(projectId)
  const requirement =
    requirementId === undefined || requirementId === null || requirementId.trim() === ''
      ? undefined
      : requireSafeId(requirementId, 'requirementId')
  const kbDir = projectDirFor(project)
  const entries = scanEntries(project)
  const memoryEntries = entries.filter((entry) => entry.type === 'memory')

  const memoryIndex = buildMemoryIndex(kbDir, entries)
  const recentMemories: InjectionMemorySummary[] = []
  for (const entry of memoryEntries) {
    if (entry.status === 'superseded' || entry.status === 'archived') continue
    if (recentMemories.length >= KB_RECENT_MEMORY_LIMIT) break
    recentMemories.push({
      id: entry.id,
      title: entry.title,
      status: entry.status,
      kind: entry.kind,
      scope: entry.scope,
      createdAt: entry.createdAt,
      text: truncateUtf8(entry.body.trim(), 600),
    })
  }

  const scope: InjectionPackageScope = { projectId: project }
  if (requirement) scope.requirementId = requirement

  const pkg: InjectionPackage = {
    version: 1,
    status: 'ready',
    scope,
    memoryIndex,
    activeRequirements: [],
    requirementReadme: readRequirementReadme(kbDir, requirement),
    recentMemories,
    openQuestions: readOpenQuestions(kbDir),
    openTasks: readOpenTasks(store ?? bound?.store, project, requirement),
    sizeBytes: 0,
    budgetBytes: KB_INJECTION_BUDGET_BYTES,
    truncated: false,
    generatedAt: currentTimestamp(),
    note: '文件是真相，git 是版本；注入包 ≤8KB，超限按「项目目标 > 验收口径 > 最近决定 > 其他」裁剪。',
  }

  // 预算按最终 JSON 字节数算（agent 实际看到的就是这份序列化结果）。先用 4 位
  // 占位符测量，保证最后写回真实 sizeBytes 时不会因数字位数增加反而越过预算。
  if (isEmptyInjection(pkg)) {
    pkg.sizeBytes = 0
    return pkg
  }

  pkg.sizeBytes = 9999
  let size = serializedSize(pkg)
  let truncated = false
  while (size > pkg.budgetBytes) {
    if (!shrinkOnce(pkg)) break
    truncated = true
    size = serializedSize(pkg)
  }
  pkg.truncated = truncated
  // size 是用 4 位占位符量的上界；写回真实值后位数只会变少，再迭代到自洽。
  for (let attempt = 0; attempt < 4; attempt += 1) {
    pkg.sizeBytes = size
    const next = serializedSize(pkg)
    if (next === size) break
    size = next
  }
  pkg.sizeBytes = size
  return pkg
}

// ---------------------------------------------------------------------------
// 项目 profile（知识库单文件，curator 维护；覆盖写 + git commit）
// ---------------------------------------------------------------------------

const PROFILE_FILE = 'profile.md'
const PROFILE_MAX_BYTES = 8 * 1024

export interface ProjectProfile {
  projectId: string
  /** 相对项目知识库根目录的路径。 */
  path: string
  text: string
}

export function readProjectProfile(projectId: string): ProjectProfile | null {
  const file = path.join(projectDirFor(projectId), PROFILE_FILE)
  try {
    const text = fs.readFileSync(file, 'utf8')
    return { projectId, path: PROFILE_FILE, text }
  } catch {
    return null
  }
}

export function writeProjectProfile(input: { projectId: string; agentId: string; text: string }): {
  path: string
  commit: string
} {
  const projectId = validateProjectId(input.projectId)
  const agentId = requireAgentId(input.agentId)
  const text = typeof input.text === 'string' ? input.text.trim() : ''
  if (!text) throw invalidArg('profile 不能为空')
  if (Buffer.byteLength(text, 'utf8') > PROFILE_MAX_BYTES) {
    throw invalidArg(`profile 超过 ${PROFILE_MAX_BYTES} 字节上限`, '先删减或归档旧内容')
  }
  const dir = ensureRepo(projectId)
  const file = path.join(dir, PROFILE_FILE)
  fs.writeFileSync(file, `${text}\n`, 'utf8')
  const commit = commitAll(dir, 'profile: update project profile', agentId)
  return { path: PROFILE_FILE, commit }
}
