// 把一次真实运行保留的 AG_HOME 整理成可离线阅读的「原料包」。
//
// 输入：一个 record-run.mjs（或任何真实运行）留下的 AG_HOME
// 输出：runs/<runId>/ —— trace、数据库、每个 agent 的日志与解压后的模型对话、
//        每个项目的 git 证据与目录树、知识库快照、run.json / capture.json 清单。
//
// 用法：
//   node scripts/capture-run.mjs --home ~/.ag-runs/m7-20261125-2200
//   node scripts/capture-run.mjs --home <AG_HOME> --out runs/<runId>
//   node scripts/capture-run.mjs --home <AG_HOME> --out runs/<runId> --force
//
// 脚本只读 AG_HOME；对输出目录的重跑规则：已有 capture.json 的目录视为上次
// capture 的产物，可安全重建；其他非空目录必须显式 --force，避免误删。
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import zlib from 'node:zlib'
import { DatabaseSync } from 'node:sqlite'

const root = path.resolve(import.meta.dirname, '..')
const RUNS_DIR = path.join(root, 'runs')
const ZSTD_MAGIC = Buffer.from([0x28, 0xb5, 0x2f, 0xfd])

// ---------------------------------------------------------------------------
// 参数与路径守卫
// ---------------------------------------------------------------------------
function parseArgs(argv) {
  const options = { home: '', out: '', runId: '', force: false }
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index]
    const next = () => {
      const value = argv[index + 1]
      if (!value || value.startsWith('--')) throw new Error(`${arg} 缺少值`)
      index += 1
      return value
    }
    if (arg === '--home') options.home = next()
    else if (arg === '--out') options.out = next()
    else if (arg === '--run-id') options.runId = next()
    else if (arg === '--force') options.force = true
    else if (arg === '--help' || arg === '-h') options.help = true
    else throw new Error(`未知参数：${arg}`)
  }
  return options
}

const options = parseArgs(process.argv.slice(2))
if (options.help || !options.home) {
  console.log(`用法：node scripts/capture-run.mjs --home <AG_HOME> [--out runs/<runId>] [--run-id <id>] [--force]

  --home    保留现场的 AG_HOME（必须存在 trace.jsonl 或 hub.db）
  --out     输出目录，默认 runs/<runId>
  --run-id  覆盖 runId（默认读 <AG_HOME>/run-meta.json 的 runId，否则用目录名）
  --force   输出目录非空且不像上次 capture 产物时仍覆盖`)
  process.exit(options.help ? 0 : 2)
}

const home = path.resolve(options.home)
if (!fs.existsSync(home)) {
  console.error(`[capture] AG_HOME 不存在：${home}`)
  process.exit(2)
}
const metaPath = path.join(home, 'run-meta.json')
let meta = {}
if (fs.existsSync(metaPath)) {
  try {
    meta = JSON.parse(fs.readFileSync(metaPath, 'utf8'))
  } catch (error) {
    console.warn(`[capture] run-meta.json 解析失败：${error.message}`)
  }
}
const runId = safeName(options.runId || meta.runId || path.basename(home))
const out = path.resolve(options.out || path.join(RUNS_DIR, runId))

function isInside(child, parent) {
  const relative = path.relative(parent, child)
  return relative === '' || (!relative.startsWith('..') && !path.isAbsolute(relative))
}
function assertSafeOutput(target) {
  const resolved = path.resolve(target)
  if (resolved === path.parse(resolved).root) throw new Error('拒绝把输出写到文件系统根目录')
  if (resolved === root || resolved === RUNS_DIR) throw new Error('拒绝把输出写到仓库根或 runs/ 本身')
  if (resolved === home) throw new Error('输出目录不能等于 AG_HOME')
  if (isInside(home, resolved)) throw new Error('输出目录不能是 AG_HOME 的父目录')
  return resolved
}
assertSafeOutput(out)

let fresh = true
if (fs.existsSync(out)) {
  const entries = fs.readdirSync(out)
  if (entries.length > 0) {
    const looksLikeCapture = fs.existsSync(path.join(out, 'capture.json')) || fs.existsSync(path.join(out, 'db-dump.json'))
    if (!looksLikeCapture && !options.force) {
      console.error(`[capture] 输出目录已存在且不像上次 capture 产物：${out}`)
      console.error('[capture] 确认要覆盖请加 --force（会删除该目录内容）。')
      process.exit(2)
    }
    // 重跑 capture：只清理确认过的输出目录，然后完整重建，避免上次残留文件混进来。
    fs.rmSync(out, { recursive: true, force: true })
    fresh = false
  }
}
fs.mkdirSync(out, { recursive: true })

const warnings = []
function warn(message) {
  warnings.push(message)
  console.warn(`[capture] WARN ${message}`)
}
function safeName(value) {
  const cleaned = String(value ?? '')
    .replace(/[^\p{L}\p{N}._-]+/gu, '-')
    .replace(/^-+|-+$/g, '')
  return cleaned || 'unnamed'
}
function writeJson(file, value) {
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, JSON.stringify(value, null, 2) + '\n')
}
function writeText(file, text) {
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, String(text))
}
function copyIfExists(source, target) {
  try {
    if (!fs.existsSync(source)) return false
    fs.mkdirSync(path.dirname(target), { recursive: true })
    fs.cpSync(source, target, { recursive: true })
    return true
  } catch (error) {
    warn(`复制失败 ${source} → ${target}：${error.message}`)
    return false
  }
}
const COPY_SKIP = new Set(['.git', '.DS_Store', 'node_modules', '.venv', '__pycache__'])
/** 逐文件复制，跳过 .git/依赖目录，并对不可读文件降级为 warning（知识库里有 0444 的 git 对象）。 */
function copyTreeSafe(source, target) {
  if (!fs.existsSync(source)) return 0
  let copied = 0
  const walk = (current, destination) => {
    let entries = []
    try {
      entries = fs.readdirSync(current, { withFileTypes: true })
    } catch (error) {
      warn(`读取目录失败 ${current}：${error.message}`)
      return
    }
    fs.mkdirSync(destination, { recursive: true })
    for (const entry of entries) {
      if (COPY_SKIP.has(entry.name)) continue
      const from = path.join(current, entry.name)
      const to = path.join(destination, entry.name)
      if (entry.isDirectory()) {
        walk(from, to)
      } else if (entry.isFile()) {
        try {
          fs.copyFileSync(from, to)
          copied += 1
        } catch (error) {
          warn(`复制文件失败 ${from}：${error.message}`)
        }
      } else if (entry.isSymbolicLink()) {
        try {
          const link = fs.readlinkSync(from)
          fs.symlinkSync(link, to)
          copied += 1
        } catch (error) {
          warn(`复制符号链接失败 ${from}：${error.message}`)
        }
      }
    }
  }
  walk(source, target)
  return copied
}

function git(args, cwd) {
  try {
    return {
      ok: true,
      text: execFileSync('git', args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 64 * 1024 * 1024 }),
    }
  } catch (error) {
    return { ok: false, text: `${error.message}\n${error.stderr ?? ''}`.trim() }
  }
}
function toPlain(row) {
  const result = {}
  for (const [key, value] of Object.entries(row)) {
    if (typeof value === 'bigint') result[key] = Number(value)
    else if (value instanceof Uint8Array) result[key] = `<blob ${value.byteLength} bytes>`
    else result[key] = value
  }
  return result
}
function redactDbValue(key, value) {
  if (/token|secret|apikey|api_key|authorization|credential|password/i.test(key)) return '[redacted]'
  if (typeof value === 'string' && /^[\[{]/.test(value.trim())) {
    try {
      const parsed = JSON.parse(value)
      const redacted = redact(parsed)
      if (JSON.stringify(redacted) !== JSON.stringify(parsed)) return JSON.stringify(redacted)
    } catch {
      // 不是 JSON，按原值返回
    }
  }
  return value
}

function redactRow(row) {
  const result = {}
  for (const [key, value] of Object.entries(row)) result[key] = redactDbValue(key, value)
  return result
}

function redact(value, depth = 0) {
  if (depth > 8) return '[deep]'
  if (Array.isArray(value)) return value.map((item) => redact(item, depth + 1))
  if (value && typeof value === 'object') {
    const result = {}
    for (const [key, item] of Object.entries(value)) {
      result[key] = /token|secret|apikey|api_key|authorization|credential|password/i.test(key)
        ? '[redacted]'
        : redact(item, depth + 1)
    }
    return result
  }
  return value
}

// ---------------------------------------------------------------------------
// zstd：DSH 的 session.v4.jsonl.zstd 是「多个 zstd frame 依次追加」。
// Node 的 zstdDecompressSync 只解第一帧，所以先按 RFC 8878 切帧再逐帧解压。
// ---------------------------------------------------------------------------
function splitZstdFrames(buffer) {
  const frames = []
  let offset = 0
  while (offset < buffer.length) {
    if (buffer.length - offset < 4) throw new Error(`尾部 ${buffer.length - offset} 字节不是完整帧`)
    // skippable frame：0x184D2A50 ~ 0x184D2A5F
    const magicLe = buffer.readUInt32LE(offset)
    if (magicLe >= 0x184d2a50 && magicLe <= 0x184d2a5f) {
      const size = buffer.readUInt32LE(offset + 4)
      offset += 8 + size
      continue
    }
    if (buffer.compare(ZSTD_MAGIC, 0, 4, offset, offset + 4) !== 0) {
      throw new Error(`offset ${offset} 处不是 zstd 帧魔数`)
    }
    let cursor = offset + 4
    const descriptor = buffer[cursor]
    cursor += 1
    const fcsFlag = descriptor >> 6
    const singleSegment = (descriptor & 0x20) !== 0
    const checksum = (descriptor & 0x04) !== 0
    const dictFlag = descriptor & 0x03
    if (!singleSegment) cursor += 1
    cursor += dictFlag === 0 ? 0 : dictFlag === 1 ? 1 : dictFlag === 2 ? 2 : 4
    cursor += fcsFlag === 0 ? (singleSegment ? 1 : 0) : fcsFlag === 1 ? 2 : fcsFlag === 2 ? 4 : 8
    for (;;) {
      if (cursor + 3 > buffer.length) throw new Error(`offset ${cursor} 处 block header 越界`)
      const header = buffer[cursor] | (buffer[cursor + 1] << 8) | (buffer[cursor + 2] << 16)
      cursor += 3
      const last = (header & 1) !== 0
      const type = (header >> 1) & 3
      const size = header >>> 3
      if (type === 0 || type === 2) cursor += size
      else if (type === 1) cursor += 1
      else throw new Error(`offset ${cursor} 处出现 reserved block`)
      if (last) break
    }
    if (checksum) cursor += 4
    frames.push(buffer.subarray(offset, cursor))
    offset = cursor
  }
  return frames
}

function decompressSession(source) {
  const buffer = fs.readFileSync(source)
  if (buffer.length === 0) return { text: '', frames: 0 }
  const frames = splitZstdFrames(buffer)
  const chunks = frames.map((frame) => zlib.zstdDecompressSync(frame))
  return { text: Buffer.concat(chunks).toString('utf8'), frames: frames.length }
}

function listFiles(dir, predicate) {
  const result = []
  const stack = [dir]
  while (stack.length > 0) {
    const current = stack.pop()
    let entries = []
    try {
      entries = fs.readdirSync(current, { withFileTypes: true })
    } catch {
      continue
    }
    for (const entry of entries) {
      const full = path.join(current, entry.name)
      if (entry.isDirectory()) stack.push(full)
      else if (entry.isFile() && (!predicate || predicate(full))) result.push(full)
    }
  }
  return result.sort()
}

const SKIP_TREE = new Set(['.git', 'node_modules', '.pnpm', 'dist', '.cache', '.venv', '__pycache__'])
function treeOf(dir, limit = 4000) {
  if (!fs.existsSync(dir)) return `（目录不存在：${dir}）\n`
  const lines = []
  let count = 0
  let truncated = false
  const walk = (current, prefix, depth) => {
    if (count >= limit) {
      truncated = true
      return
    }
    let entries = []
    try {
      entries = fs.readdirSync(current, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))
    } catch (error) {
      lines.push(`${prefix}（无法读取：${error.message}）`)
      return
    }
    for (const entry of entries) {
      if (count >= limit) {
        truncated = true
        return
      }
      if (entry.name === 'session.lock') continue
      const full = path.join(current, entry.name)
      if (entry.isDirectory()) {
        if (SKIP_TREE.has(entry.name)) continue
        lines.push(`${prefix}${entry.name}/`)
        count += 1
        if (depth < 6) walk(full, `${prefix}  `, depth + 1)
      } else if (entry.isFile()) {
        let size = 0
        try {
          size = fs.statSync(full).size
        } catch {
          // 忽略
        }
        lines.push(`${prefix}${entry.name} (${size}B)`)
        count += 1
      }
    }
  }
  walk(dir, '', 0)
  if (truncated) lines.push(`…（超过 ${limit} 项，已截断）`)
  return lines.join('\n') + '\n'
}

// ---------------------------------------------------------------------------
// 1. run.json（顶层元信息）
// ---------------------------------------------------------------------------
const startedAtMs = meta.startedAt ? Date.parse(meta.startedAt) : null
const captureStartedAt = new Date().toISOString()

// 1.5 docker 快照（容器/镜像；docker 不可用时记录原因，不失败）
try {
  const dockerDir = path.join(out, 'docker')
  fs.mkdirSync(dockerDir, { recursive: true })
  const runDocker = (dockerArgs) => execFileSync('docker', dockerArgs, { encoding: 'utf8', timeout: 15000, stdio: ['ignore', 'pipe', 'pipe'] })
  writeText(path.join(dockerDir, 'ps.txt'), runDocker(['ps', '-a', '--no-trunc']))
  writeText(path.join(dockerDir, 'images.txt'), runDocker(['images', '--no-trunc']))
} catch (error) {
  writeText(path.join(out, 'docker', 'error.txt'), `docker 快照失败：${error instanceof Error ? error.message : String(error)}\n`)
  warn('docker 不可用，跳过容器/镜像快照')
}

// 2. trace.jsonl 原样复制
const traceSource = path.join(home, 'trace.jsonl')
const traceEvents = []
if (fs.existsSync(traceSource)) {
  fs.copyFileSync(traceSource, path.join(out, 'trace.jsonl'))
  for (const line of fs.readFileSync(traceSource, 'utf8').split('\n')) {
    if (!line.trim()) continue
    try {
      traceEvents.push(JSON.parse(line))
    } catch {
      warn(`trace.jsonl 有一行不是合法 JSON：${line.slice(0, 80)}`)
    }
  }
} else {
  warn('AG_HOME 里没有 trace.jsonl')
}
const traceStart = traceEvents.length > 0 ? Number(traceEvents[0].ts) : null
const traceEnd = traceEvents.length > 0 ? Number(traceEvents[traceEvents.length - 1].ts) : null

// 3. hub.db：先复制三件套（WAL 一致），再从副本 dump
let dbDump = { schemaVersion: null, tables: {}, counts: {}, errors: [] }
const hubDb = path.join(home, 'hub.db')
if (fs.existsSync(hubDb)) {
  // 不复制原始 hub.db：agent_configs 里有 hubToken，SQLite 页/WAL 里会残留。
  // 复盘需要的结构化数据全部从内存读出来写进脱敏后的 db-dump.json / db-tables/。
  let database
  try {
    database = new DatabaseSync(hubDb)
    const version = database.prepare('PRAGMA user_version').get()
    dbDump.schemaVersion = Number(version?.user_version ?? 0)
    const tables = database
      .prepare("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
      .all()
      .map((row) => row.name)
    for (const table of tables) {
      const columns = database.prepare(`PRAGMA table_info("${table}")`).all().map((row) => row.name)
      let order = ''
      if (columns.includes('room_id') && columns.includes('seq')) order = ' ORDER BY room_id, seq'
      else if (columns.includes('created_at')) order = ' ORDER BY created_at'
      else if (columns.includes('ts')) order = ' ORDER BY ts'
      else if (columns.includes('id')) order = ' ORDER BY id'
      const rows = database.prepare(`SELECT * FROM "${table}"${order}`).all().map(toPlain).map(redactRow)
      dbDump.tables[table] = rows
      dbDump.counts[table] = rows.length
      // 另存一份「每表一个 JSON 数组」，方便直接 jq / 阅读
      writeJson(path.join(out, 'db-tables', `${table}.json`), rows)
    }
    writeJson(path.join(out, 'db-dump.json'), {
      capturedAt: captureStartedAt,
      source: 'hub.db',
      schemaVersion: dbDump.schemaVersion,
      counts: dbDump.counts,
      tables: dbDump.tables,
    })
  } catch (error) {
    warn(`读取 hub.db 失败：${error.message}`)
    dbDump.errors.push(error.message)
  } finally {
    try {
      database?.close()
    } catch {
      // 已关闭
    }
  }
} else {
  warn('AG_HOME 里没有 hub.db')
}

const tables = dbDump.tables
const tableRows = (name) => (Array.isArray(tables[name]) ? tables[name] : [])
const hubToolNames = new Set(
  traceEvents.filter((event) => event.kind === 'tool.call').map((event) => String(event.data?.tool ?? '')).filter(Boolean),
)
const sessionStats = { toolCalls: 0, hubToolCalls: 0, localToolCalls: 0, failedToolResults: 0 }

// 4. agents/<name>/：日志、AGENTS.md、配置、解压后的会话
const agentRecords = tableRows('agents')
const configs = new Map(tableRows('agent_configs').map((row) => [row.agent_id, row.config]))
const agentsSummary = []
const sessionIndex = []
for (const agent of agentRecords) {
  const name = safeName(agent.name ?? agent.id)
  const agentDir = String(agent.agent_dir || path.join(home, 'agents', name))
  const target = path.join(out, 'agents', name)
  fs.mkdirSync(target, { recursive: true })
  const copied = {}
  for (const file of ['plugin.jsonl', 'host.log', 'AGENTS.md', 'ready.json', 'host.pid', 'config.json']) {
    copied[file] = copyIfExists(path.join(agentDir, file), path.join(target, file))
  }
  // 该 agent 的 DSH profile 配置（模型路由/插件清单），便于复盘运行环境
  for (const file of ['cordis.patch.yml', 'cordis.yml', 'package.json']) {
    const source = path.join(agentDir, 'dsh-home', 'profiles', 'ag', file)
    if (fs.existsSync(source)) copied[`profile/${file}`] = copyIfExists(source, path.join(target, 'profile', file))
  }
  let rawConfig = null
  try {
    rawConfig = configs.has(agent.id) ? JSON.parse(configs.get(agent.id)) : null
  } catch {
    rawConfig = configs.get(agent.id) ?? null
  }
  writeJson(path.join(target, 'config.json'), {
    agent: redact(agent),
    config: redact(rawConfig),
    note: 'hubToken 等敏感字段已脱敏；agent 配置来自 hub.db 的 agent_configs 表',
  })
  copied['config.json'] = true

  // 解压该 agent 的所有 DSH 会话
  const sessionsRoot = path.join(agentDir, 'dsh-home', 'sessions')
  const sessionFiles = fs.existsSync(sessionsRoot)
    ? listFiles(sessionsRoot, (file) => path.basename(file).startsWith('session') && file.endsWith('.jsonl.zstd'))
    : []
  const sessionsDir = path.join(target, 'sessions')
  fs.mkdirSync(sessionsDir, { recursive: true })
  const agentSessions = []
  const agentStats = { toolCalls: 0, hubToolCalls: 0, localToolCalls: 0, failedToolResults: 0 }
  for (const file of sessionFiles) {
    const relative = path.relative(sessionsRoot, file)
    const sessionId = path.basename(path.dirname(file))
    const safe = `${sessionId}-${agentSessions.length + 1}`.replace(/[^\w.-]+/g, '-')
    const destination = path.join(sessionsDir, `${safe}.jsonl`)
    let records = 0
    let frames = 0
    let firstRecord = null
    let lastRecord = null
    try {
      const { text, frames: frameCount } = decompressSession(file)
      frames = frameCount
      const lines = text.split('\n').filter(Boolean)
      records = lines.length
      for (const line of lines) {
        let record
        try {
          record = JSON.parse(line)
        } catch {
          continue
        }
        if (record.type === 'tool/call') {
          sessionStats.toolCalls += 1
          agentStats.toolCalls += 1
          const toolName = String(record.data?.name ?? '')
          if (hubToolNames.has(toolName)) {
            sessionStats.hubToolCalls += 1
            agentStats.hubToolCalls += 1
          } else {
            sessionStats.localToolCalls += 1
            agentStats.localToolCalls += 1
          }
        } else if (record.type === 'tool/result' && record.data?.message?.isError) {
          sessionStats.failedToolResults += 1
          agentStats.failedToolResults += 1
        }
        if (!firstRecord) firstRecord = record
        lastRecord = record
      }
      fs.writeFileSync(destination, text.endsWith('\n') || text.length === 0 ? text : text + '\n')
    } catch (error) {
      warn(`解压会话失败 ${file}：${error.message}`)
      try {
        fs.copyFileSync(file, destination + '.zstd')
      } catch {
        // 忽略
      }
    }
    const entry = {
      agent: agent.name,
      agentId: agent.id,
      sessionId: firstRecord?.id ?? sessionId,
      source: path.join('agents', name, 'sessions', path.basename(destination)),
      sourceRelative: relative,
      records,
      frames,
      bytes: fs.existsSync(destination) ? fs.statSync(destination).size : 0,
      firstRecord: firstRecord ? { type: firstRecord.type, id: firstRecord.id, createdAt: firstRecord.createdAt } : null,
      lastRecord: lastRecord ? { type: lastRecord.type, time: lastRecord.time ?? null } : null,
    }
    sessionIndex.push(entry)
    agentSessions.push(entry)
  }
  agentsSummary.push({
    id: agent.id,
    name: agent.name,
    role: agent.role,
    status: agent.status,
    leaderId: agent.leader_id ?? null,
    createdAt: agent.created_at,
    agentDir,
    capturedDir: path.relative(out, target),
    files: copied,
    sessions: agentSessions,
    toolCalls: agentStats.toolCalls,
    hubToolCalls: agentStats.hubToolCalls,
    localToolCalls: agentStats.localToolCalls,
    failedToolResults: agentStats.failedToolResults,
  })
}
writeJson(path.join(out, 'agents', 'sessions-index.json'), sessionIndex)

// 5. projects/<projectId>/：git 证据、worktree、目录树、diff 摘要
const projects = tableRows('projects')
const workspaceRepos = new Map(tableRows('workspace_repos').map((row) => [row.project_id, row.repo_path]))
const worktreeRows = tableRows('worktrees')
const projectsSummary = []
for (const project of projects) {
  const projectId = project.id
  const target = path.join(out, 'projects', projectId)
  fs.mkdirSync(target, { recursive: true })
  const repoPath = workspaceRepos.get(projectId) || path.join(home, 'workspaces', projectId, 'repo')
  const projectWorktrees = worktreeRows.filter((row) => row.project_id === projectId)
  const info = {
    project,
    repoPath,
    exists: fs.existsSync(repoPath),
    worktrees: projectWorktrees,
    head: null,
    branches: [],
    rootCommit: null,
    error: null,
  }

  if (fs.existsSync(repoPath)) {
    const rootCommit = git(['rev-list', '--max-parents=0', 'HEAD'], repoPath)
    info.rootCommit = rootCommit.ok ? rootCommit.text.trim().split('\n')[0] : null
    const headCommit = git(['rev-parse', 'HEAD'], repoPath)
    const headBranch = git(['rev-parse', '--abbrev-ref', 'HEAD'], repoPath)
    info.head = headCommit.ok ? { commit: headCommit.text.trim(), branch: headBranch.text.trim() } : null

    const logGraph = git(['log', '--all', '--graph', '--decorate', '--date=iso-strict', '--pretty=format:%h %ad %an%d %s'], repoPath)
    fs.writeFileSync(path.join(target, 'git-log-graph.txt'), logGraph.ok ? logGraph.text + '\n' : `[git log 失败]\n${logGraph.text}\n`)
    const branches = git(['branch', '-a', '-vv'], repoPath)
    fs.writeFileSync(path.join(target, 'git-branches.txt'), branches.ok ? branches.text : `[git branch 失败]\n${branches.text}\n`)
    info.branches = branches.ok
      ? branches.text
          .split('\n')
          .map((line) => line.replace(/^[*+\s]+/, '').trim())
          .filter(Boolean)
      : []

    const worktreeList = git(['worktree', 'list', '--porcelain'], repoPath)
    fs.writeFileSync(path.join(target, 'git-worktrees.txt'), worktreeList.ok ? worktreeList.text : `[git worktree 失败]\n${worktreeList.text}\n`)
    const status = git(['status', '--porcelain=v1', '--branch'], repoPath)
    fs.writeFileSync(path.join(target, 'git-status.txt'), status.ok ? status.text : `[git status 失败]\n${status.text}\n`)

    // 机器可读的 git log（供 render 使用）
    const fieldSep = '\x1f'
    const recordSep = '\x1e'
    const logJson = git(
      ['log', '--all', `--date=iso-strict`, `--pretty=format:%H${fieldSep}%h${fieldSep}%an${fieldSep}%ae${fieldSep}%aI${fieldSep}%D${fieldSep}%s${fieldSep}%b${recordSep}`],
      repoPath,
    )
    const commits = []
    if (logJson.ok) {
      for (const record of logJson.text.split(recordSep)) {
        const trimmed = record.replace(/^\n/, '')
        if (!trimmed.trim()) continue
        const fields = trimmed.split(fieldSep)
        if (fields.length < 7) continue
        commits.push({
          hash: fields[0],
          short: fields[1],
          author: fields[2],
          email: fields[3],
          date: fields[4],
          refs: fields[5],
          subject: fields[6],
          body: fields[7] ?? '',
        })
      }
    } else {
      warn(`${projectId} 的 git log 解析失败`)
    }
    writeJson(path.join(target, 'git-log.json'), commits)
    const logStat = git(['log', '--all', '--stat', '--date=iso-strict', '--pretty=format:commit %H %ad %s'], repoPath)
    fs.writeFileSync(path.join(target, 'git-log-stat.txt'), logStat.ok ? logStat.text : `[git log --stat 失败]\n${logStat.text}\n`)

    // diff 摘要：根提交 → 每条分支
    const diffSections = []
    const branchNames = branches.ok
      ? branches.text
          .split('\n')
          .map((line) => line.replace(/^[*+\s]+/, '').replace(/\s+.*$/, ''))
          .filter((name) => name && !name.includes('->'))
      : []
    const uniqueBranches = [...new Set(branchNames)]
    if (info.rootCommit) {
      for (const branch of uniqueBranches) {
        const stat = git(['diff', '--stat', info.rootCommit, branch], repoPath)
        diffSections.push(`### ${branch}\n${stat.ok ? stat.text.trim() || '(无差异)' : `[失败] ${stat.text}`}\n`)
      }
      for (const worktree of projectWorktrees) {
        if (!fs.existsSync(worktree.path)) continue
        const stat = git(['diff', '--stat', info.rootCommit, 'HEAD'], worktree.path)
        diffSections.push(`### ${worktree.branch}（worktree ${worktree.path}）\n${stat.ok ? stat.text.trim() || '(无差异)' : `[失败] ${stat.text}`}\n`)
      }
    }
    fs.writeFileSync(path.join(target, 'git-diff-stat.txt'), diffSections.join('\n') || '（没有可比较的分支）\n')

    // 最终 patch：优先当前 HEAD（boss复核时就在集成分支）
    const patch = info.rootCommit
      ? git(['diff', '--binary', info.rootCommit, 'HEAD'], repoPath)
      : { ok: false, text: '没有根提交' }
    fs.writeFileSync(
      path.join(target, 'git-diff.patch'),
      info.rootCommit ? patch.text + (patch.text.endsWith('\n') ? '' : '\n') : `[无 diff]\n${patch.text}\n`,
    )

    // 目录树：仓库 + 每个 worktree
    const treeParts = [`## 仓库 ${repoPath}\n`, treeOf(repoPath)]
    for (const worktree of projectWorktrees) {
      treeParts.push(`\n## worktree ${worktree.branch} · ${worktree.path}\n`, treeOf(worktree.path))
    }
    fs.writeFileSync(path.join(target, 'tree.txt'), treeParts.join('\n'))
  } else {
    info.error = `仓库路径不存在：${repoPath}`
    warn(`${projectId} ${info.error}`)
    fs.writeFileSync(path.join(target, 'tree.txt'), `${info.error}\n`)
  }
  writeJson(path.join(target, 'project.json'), info)
  projectsSummary.push(info)
}

// 6. knowledge/ 原样复制
const knowledgeSource = path.join(home, 'knowledge')
const knowledgeFiles = []
if (fs.existsSync(knowledgeSource)) {
  const knowledgeTarget = path.join(out, 'knowledge')
  fs.mkdirSync(knowledgeTarget, { recursive: true })
  const copiedCount = copyTreeSafe(knowledgeSource, knowledgeTarget)
  for (const file of listFiles(knowledgeTarget)) knowledgeFiles.push(path.relative(knowledgeTarget, file))
  if (copiedCount === 0) warn('knowledge/ 里没有可复制的文件')
} else {
  warn('AG_HOME 里没有 knowledge/')
}

// 7. 其他证据：hub 控制台日志、hub.pid、run-meta
copyIfExists(path.join(home, 'run-meta.json'), path.join(out, 'run-meta.json'))
copyIfExists(path.join(home, 'logs'), path.join(out, 'logs'))
copyIfExists(path.join(home, 'hub.pid'), path.join(out, 'hub.pid'))

// 8. run.json：顶层复盘入口
const toolCalls = traceEvents.filter((event) => event.kind === 'tool.call')
const deliveries = traceEvents.filter((event) => event.kind === 'agent.deliver')
const messages = tableRows('messages')
const acceptances = tableRows('acceptances')
const toolCallsByAgent = {}
for (const event of toolCalls) {
  const agentId = String(event.data?.agentId ?? '')
  toolCallsByAgent[agentId] = (toolCallsByAgent[agentId] ?? 0) + 1
}
const run = {
  runId,
  scenario: meta.scenario ?? 'unknown',
  command: meta.command ?? null,
  argv: meta.argv ?? [],
  cwd: meta.cwd ?? root,
  node: meta.node ?? process.version,
  platform: meta.platform ?? `${process.platform}/${process.arch}`,
  model: meta.model ?? null,
  port: meta.port ?? null,
  baseUrl: meta.baseUrl ?? null,
  home,
  startedAt: meta.startedAt ?? (traceStart ? new Date(traceStart).toISOString() : null),
  endedAt: meta.endedAt ?? (traceEnd ? new Date(traceEnd).toISOString() : null),
  durationMs: meta.durationMs ?? (traceStart && traceEnd ? traceEnd - traceStart : null),
  git: meta.git ?? null,
  commit: meta.git?.commit ?? projectsSummary[0]?.head?.commit ?? null,
  commitKind: meta.git?.commit ? 'workspace' : projectsSummary[0]?.head?.commit ? 'project' : null,
  result: meta.result ?? null,
  checks: meta.checks ?? [],
  acceptances: (() => {
    const finalRows = tableRows('acceptances')
    if (finalRows.length === 0) return meta.acceptances ?? []
    return finalRows.map((acceptance) => ({
      ...acceptance,
      decision: (meta.decisions ?? []).find((decision) => decision.acceptanceId === acceptance.id) ?? null,
    }))
  })(),
  decisions: meta.decisions ?? [],
  error: meta.error ?? null,
  counts: {
    traceEvents: traceEvents.length,
    toolCalls: toolCalls.length,
    hubToolCalls: toolCalls.length,
    sessionToolCalls: sessionStats.toolCalls,
    hubSessionToolCalls: sessionStats.hubToolCalls,
    localToolCalls: sessionStats.localToolCalls,
    failedToolResults: sessionStats.failedToolResults,
    deliveries: deliveries.length,
    messages: messages.length,
    rooms: tableRows('rooms').length,
    agents: agentRecords.length,
    niumas: agentRecords.filter((agent) => agent.role === 'niuma').length,
    requirements: tableRows('requirements').length,
    tasks: tableRows('tasks').length,
    acceptances: acceptances.length,
    knowledgeFiles: knowledgeFiles.length,
    projects: projects.length,
  },
  toolCallsByAgent,
  agents: agentsSummary,
  projects: projectsSummary.map((item) => ({
    id: item.project.id,
    name: item.project.name,
    repoPath: item.repoPath,
    exists: item.exists,
    head: item.head,
    rootCommit: item.rootCommit,
    worktrees: item.worktrees,
  })),
  knowledge: { files: knowledgeFiles },
  capture: {
    at: captureStartedAt,
    sourceHome: home,
    output: out,
    fresh,
    warnings,
  },
}
writeJson(path.join(out, 'run.json'), run)

// 8.5 输出兜底脱敏：扫描文本文件里的 48/64 位 hex token 形态（hubToken 是 48 位）。
function sanitizeOutput() {
  const textExt = /[.](json|jsonl|log|md|txt|yml|yaml|patch|mjs)$/
  let touched = 0
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const file = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        walk(file)
        continue
      }
      if (!entry.isFile() || !textExt.test(entry.name)) continue
      try {
        const original = fs.readFileSync(file, 'utf8')
        // 只兜底 48 位 hex（hubToken 形态）；64 位 hex 可能是 docker 容器 ID，属于证据，不能误伤。
        let text = original.replace(/\b[a-f0-9]{48}\b/g, '[redacted-hex-48]')
        text = text.replace(/(["']?hubToken["']?\s*[:=]\s*["'])([^"']+)(["'])/gi, '$1[redacted]$3')
        if (text !== original) {
          fs.writeFileSync(file, text)
          touched += 1
        }
      } catch {
        // 二进制或不可读文件跳过
      }
    }
  }
  walk(out)
  return touched
}
const sanitizedFiles = sanitizeOutput()
if (sanitizedFiles > 0) warn(`输出兜底脱敏：${sanitizedFiles} 个文本文件命中 token 形态`)

// 9. capture.json：清单
const fileList = listFiles(out).map((file) => ({
  path: path.relative(out, file),
  bytes: fs.statSync(file).size,
}))
const capture = {
  runId,
  capturedAt: captureStartedAt,
  sourceHome: home,
  output: out,
  fresh,
  files: fileList.length,
  bytes: fileList.reduce((sum, file) => sum + file.bytes, 0),
  tables: dbDump.counts,
  agents: agentsSummary.map((agent) => ({ name: agent.name, role: agent.role, status: agent.status, sessions: agent.sessions.length })),
  projects: projectsSummary.map((item) => ({ id: item.project.id, name: item.project.name, head: item.head })),
  knowledgeFiles: knowledgeFiles.length,
  warnings,
  dbDump: 'db-dump.json / db-tables/*.json 已脱敏；原始 hub.db 不复制（避免 hubToken 残留在 SQLite/WAL）',
  filesList: fileList,
}
writeJson(path.join(out, 'capture.json'), capture)

console.log(`[capture] 完成：${out}`)
console.log(`[capture] 文件 ${fileList.length} 个，共 ${(capture.bytes / 1024 / 1024).toFixed(2)} MiB`)
console.log(`[capture] trace 事件 ${traceEvents.length}，工具调用 ${toolCalls.length}，投递 ${deliveries.length}，消息 ${messages.length}，验收 ${acceptances.length}`)
console.log(`[capture] agents: ${agentsSummary.map((agent) => `${agent.name}(${agent.role},${agent.sessions.length} sessions)`).join(', ')}`)
console.log(`[capture] projects: ${projectsSummary.map((item) => `${item.project.name}=${item.head?.commit?.slice(0, 8) ?? 'n/a'}`).join(', ')}`)
if (warnings.length > 0) console.log(`[capture] 警告 ${warnings.length} 条（见 capture.json）`)
console.log(`OUT=${out}`)
console.log(`RUN_JSON=${path.join(out, 'run.json')}`)
