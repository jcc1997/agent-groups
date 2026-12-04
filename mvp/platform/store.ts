// 平台底座：SQLite 连接、迁移、事务、id/时间戳生成与行映射辅助。
//
// 约定：表结构只允许通过 MIGRATIONS 演进。要改 schema 就在数组末尾追加一条迁移，
// 不要改历史迁移里的 SQL，也不要绕过 user_version 直接改表。
import fs from 'node:fs'
import path from 'node:path'
import { randomBytes } from 'node:crypto'
import { DatabaseSync } from 'node:sqlite'
import type { Id, Timestamp } from './contracts.ts'

// ---------------------------------------------------------------------------
// id
// ---------------------------------------------------------------------------

/** 各实体的 id 前缀。id 形如 `p_<时间base36><随机hex>`，例：`p_m5k3n8q2a1b2c3d4`。 */
export const ID_PREFIX = {
  project: 'p',
  requirement: 'r',
  task: 't',
  room: 'rm',
  member: 'mb',
  message: 'm',
  thread: 'th',
  agent: 'a',
  todo: 'td',
  notice: 'n',
  delivery: 'd',
  approval: 'ap',
  acceptance: 'ac',
  image: 'img',
  container: 'ct',
  worktree: 'wt',
  audit: 'au',
} as const

export type EntityKind = keyof typeof ID_PREFIX

const PREFIX_RE = /^[a-z][a-z0-9]{0,3}$/
const ID_RE = /^[a-z][a-z0-9]{0,3}_[0-9a-z]{6,24}$/

/** 生成短 id。前缀必须是 1–4 位小写字母/数字（见 ID_PREFIX）。 */
export function newId(prefix: string): Id {
  if (!PREFIX_RE.test(prefix)) {
    throw new Error(`[store] 非法 id 前缀：${JSON.stringify(prefix)}（应为 1–4 位小写字母数字）`)
  }
  return `${prefix}_${Date.now().toString(36)}${randomBytes(4).toString('hex')}`
}

/** 按实体类型生成 id，前缀由 ID_PREFIX 决定。 */
export function newEntityId(kind: EntityKind): Id {
  return newId(ID_PREFIX[kind])
}

/** 判断字符串是否形如平台 id（不做前缀语义校验）。 */
export function isId(value: unknown): value is Id {
  return typeof value === 'string' && ID_RE.test(value)
}

// ---------------------------------------------------------------------------
// 时间戳
// ---------------------------------------------------------------------------

/** 生成 ISO-8601 UTC 时间戳，例：`2026-11-25T11:43:18.123Z`。 */
export function nowIso(): Timestamp {
  return new Date().toISOString()
}

/** 把 Date 转成平台时间戳格式。 */
export function isoOf(date: Date): Timestamp {
  return date.toISOString()
}

// ---------------------------------------------------------------------------
// 行映射辅助
// ---------------------------------------------------------------------------

export type DbRow = Record<string, unknown>

/** `created_at` → `createdAt`。 */
export function toCamelKey(key: string): string {
  return key.replace(/_([a-z0-9])/g, (_match, char: string) => char.toUpperCase())
}

/**
 * 把一行 snake_case 记录映射成 camelCase 对象。
 * jsonFields 传 camelCase 字段名，映射后按 JSON 解析（坏数据回落 null，不抛错）。
 */
export function mapRow<T>(row: DbRow, jsonFields: readonly string[] = []): T {
  const mapped: Record<string, unknown> = {}
  for (const [key, value] of Object.entries(row)) {
    mapped[toCamelKey(key)] = value
  }
  for (const field of jsonFields) {
    if (field in mapped) mapped[field] = parseJson<unknown>(mapped[field], null)
  }
  return mapped as T
}

export function mapRows<T>(rows: readonly DbRow[], jsonFields: readonly string[] = []): T[] {
  return rows.map((row) => mapRow<T>(row, jsonFields))
}

/** 宽松 JSON 解析：null/空串/坏 JSON 都返回 fallback。 */
export function parseJson<T>(value: unknown, fallback: T): T {
  if (value === null || value === undefined) return fallback
  if (typeof value !== 'string') return value as T
  if (value === '') return fallback
  try {
    return JSON.parse(value) as T
  } catch {
    return fallback
  }
}

/** 序列化成数据库 TEXT 字段；undefined 落成 `'null'`，保证写入合法 JSON。 */
export function toJson(value: unknown): string {
  return JSON.stringify(value) ?? 'null'
}

// ---------------------------------------------------------------------------
// 迁移
// ---------------------------------------------------------------------------

export interface Migration {
  version: number
  name: string
  up(db: DatabaseSync): void
}

// v1 = M0 基线 schema（原样保留；以后只在 MIGRATIONS 末尾追加新版本）。
const BASELINE_V1 = `
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS requirements (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  goal TEXT NOT NULL DEFAULT '',
  acceptance TEXT NOT NULL DEFAULT '',
  constraints TEXT NOT NULL DEFAULT '',
  owner_agent_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'open',
  created_at TEXT NOT NULL,
  closed_at TEXT
);

CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  requirement_id TEXT NOT NULL,
  title TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'todo',
  assignee_agent_id TEXT,
  notes TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rooms (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  requirement_id TEXT,
  status TEXT NOT NULL DEFAULT 'open',
  created_at TEXT NOT NULL,
  closed_at TEXT
);

CREATE TABLE IF NOT EXISTS members (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  agent_id TEXT,
  role TEXT NOT NULL,
  display_name TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_members_room ON members(room_id);

CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  thread_root_id TEXT,
  author_id TEXT NOT NULL,
  text TEXT NOT NULL,
  mentions TEXT NOT NULL DEFAULT '[]',
  reference TEXT,
  ts TEXT NOT NULL,
  UNIQUE(room_id, thread_root_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_messages_room_seq ON messages(room_id, seq);

CREATE TABLE IF NOT EXISTS threads (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  root_message_id TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS thread_followers (
  thread_id TEXT NOT NULL,
  member_id TEXT NOT NULL,
  PRIMARY KEY(thread_id, member_id)
);

CREATE TABLE IF NOT EXISTS cursors (
  scope TEXT NOT NULL,
  member_id TEXT NOT NULL,
  last_seq INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(scope, member_id)
);

CREATE TABLE IF NOT EXISTS agents (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  role TEXT NOT NULL,
  leader_id TEXT,
  status TEXT NOT NULL DEFAULT 'starting',
  agent_dir TEXT NOT NULL,
  session_id TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS agent_configs (
  agent_id TEXT PRIMARY KEY,
  config TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS todos (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  leader_id TEXT NOT NULL,
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  ref_id TEXT,
  created_at TEXT NOT NULL,
  resolved_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_todos_leader_status ON todos(leader_id, status);

CREATE TABLE IF NOT EXISTS notices (
  id TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  payload TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'pending',
  created_at TEXT NOT NULL,
  delivered_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_notices_agent_status ON notices(agent_id, status);

CREATE TABLE IF NOT EXISTS deliveries (
  id TEXT PRIMARY KEY,
  agent_id TEXT NOT NULL,
  room_id TEXT NOT NULL,
  thread_root_id TEXT,
  message_ids TEXT NOT NULL,
  mode TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS approvals (
  id TEXT PRIMARY KEY,
  requester_agent_id TEXT NOT NULL,
  decider_agent_id TEXT,
  kind TEXT NOT NULL,
  payload TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'pending',
  created_at TEXT NOT NULL,
  resolved_at TEXT
);

CREATE TABLE IF NOT EXISTS acceptances (
  id TEXT PRIMARY KEY,
  requirement_id TEXT NOT NULL,
  leader_id TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  branch TEXT NOT NULL DEFAULT '',
  evidence TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL DEFAULT 'submitted',
  created_at TEXT NOT NULL,
  resolved_at TEXT
);

CREATE TABLE IF NOT EXISTS images (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  tag TEXT NOT NULL,
  ref TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS containers (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  image_id TEXT NOT NULL,
  mode TEXT NOT NULL,
  ref TEXT,
  status TEXT NOT NULL,
  ports TEXT NOT NULL DEFAULT '[]',
  created_by TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS worktrees (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  agent_id TEXT NOT NULL,
  branch TEXT NOT NULL,
  path TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS audits (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  actor_id TEXT NOT NULL,
  action TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '{}',
  ts TEXT NOT NULL
);
`

/**
 * 迁移列表。只追加，不修改历史条目：
 * - 修改历史迁移会让老库与新库结构不一致；
 * - 新库会按顺序跑完全部迁移，老库只跑 user_version 之后的部分。
 */
// v2 = 模块表收敛：workspace_repos 原先由 workspace 模块自行建表，改为平台迁移管理。
const MIGRATION_V2 = `
CREATE TABLE IF NOT EXISTS workspace_repos (
  project_id TEXT PRIMARY KEY,
  repo_path TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_workspace_repos_path ON workspace_repos(repo_path);
`

// v3 = M3 订阅与通知：subscriptions 表、notices.priority、deliveries 扩展列。
// 迁移必须幂等（老库 user_version 可能被重置），因此列用 table_info 判断后再 ADD。
const MIGRATION_V3_SQL = `
CREATE TABLE IF NOT EXISTS subscriptions (
  agent_id TEXT PRIMARY KEY,
  member_id TEXT NOT NULL,
  room_id TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'idle',
  previous_room_id TEXT,
  previous_member_id TEXT,
  epoch INTEGER NOT NULL DEFAULT 0,
  entered_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  notice_flushed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_subscriptions_room ON subscriptions(room_id);
`

function addColumnIfMissing(db: DatabaseSync, table: string, column: string, definition: string): void {
  const columns = db.prepare(`PRAGMA table_info(${table})`).all() as { name: string }[]
  if (columns.some((item) => item.name === column)) return
  db.exec(`ALTER TABLE ${table} ADD COLUMN ${column} ${definition}`)
}

function migrateV3(db: DatabaseSync): void {
  db.exec(MIGRATION_V3_SQL)
  addColumnIfMissing(db, 'notices', 'priority', 'INTEGER NOT NULL DEFAULT 0')
  addColumnIfMissing(db, 'deliveries', 'member_id', 'TEXT')
  addColumnIfMissing(db, 'deliveries', 'requested_mode', 'TEXT')
  addColumnIfMissing(db, 'deliveries', 'applied_mode', 'TEXT')
  addColumnIfMissing(db, 'deliveries', 'degraded', 'INTEGER NOT NULL DEFAULT 0')
  addColumnIfMissing(db, 'deliveries', 'attempts', 'INTEGER NOT NULL DEFAULT 0')
  addColumnIfMissing(db, 'deliveries', 'last_error', 'TEXT')
}

// v4 = 待办四类：meetings 表、acceptances.room_id。
const MIGRATION_V4_SQL = `
CREATE TABLE IF NOT EXISTS meetings (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  leader_id TEXT NOT NULL,
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'open',
  created_at TEXT NOT NULL,
  closed_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_meetings_leader ON meetings(leader_id, status);
`

function migrateV4(db: DatabaseSync): void {
  db.exec(MIGRATION_V4_SQL)
  addColumnIfMissing(db, 'acceptances', 'room_id', 'TEXT')
}

// v5 = 待办上下文与会议挂需求：todos.context、meetings.requirement_id。
function migrateV5(db: DatabaseSync): void {
  addColumnIfMissing(db, 'todos', 'context', "TEXT NOT NULL DEFAULT '{}'")
  addColumnIfMissing(db, 'meetings', 'requirement_id', 'TEXT')
}

// v6 = 对话流锁：订阅上的 lock 字段（由 delivery 模块提供，只有 boss 能解）。
function migrateV6(db: DatabaseSync): void {
  addColumnIfMissing(db, 'subscriptions', 'lock_room_id', 'TEXT')
  addColumnIfMissing(db, 'subscriptions', 'lock_reason', 'TEXT')
  addColumnIfMissing(db, 'subscriptions', 'lock_unlock_role', 'TEXT')
  addColumnIfMissing(db, 'subscriptions', 'lock_actor', 'TEXT')
  addColumnIfMissing(db, 'subscriptions', 'locked_at', 'TEXT')
}

// v7 = boss memory：项目级boss意图/认知记忆（category 自由字符串）。
const MIGRATION_V7 = `
CREATE TABLE IF NOT EXISTS boss_memories (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  category TEXT NOT NULL,
  text TEXT NOT NULL,
  source TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_boss_memories_project ON boss_memories(project_id, updated_at);
`

// v8 = agent 健康状态（界面标记用；不改变 agent 自身状态机）。
const MIGRATION_V8 = `
CREATE TABLE IF NOT EXISTS agent_health (
  agent_id TEXT PRIMARY KEY,
  state TEXT NOT NULL,
  since TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`

// v9 = boss memory 扩展：状态、失效链、证据、重要性、写入者。
function migrateV9(db: DatabaseSync): void {
  addColumnIfMissing(db, 'boss_memories', 'status', "TEXT NOT NULL DEFAULT 'active'")
  addColumnIfMissing(db, 'boss_memories', 'supersedes_id', 'TEXT')
  addColumnIfMissing(db, 'boss_memories', 'evidence', 'TEXT')
  addColumnIfMissing(db, 'boss_memories', 'importance', 'INTEGER NOT NULL DEFAULT 0')
  addColumnIfMissing(db, 'boss_memories', 'updated_by', 'TEXT')
}

// v10 = memory curator 任务表（一次性任务记录，可审计、可重跑）。
const MIGRATION_V10 = `
CREATE TABLE IF NOT EXISTS curator_jobs (
  id TEXT PRIMARY KEY,
  project_id TEXT NOT NULL,
  trigger TEXT NOT NULL,
  room_id TEXT,
  input_cursor INTEGER NOT NULL,
  status TEXT NOT NULL,
  output TEXT,
  error TEXT,
  attempts INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_curator_jobs_project ON curator_jobs(project_id, created_at);
`

export const MIGRATIONS: readonly Migration[] = [
  { version: 1, name: 'baseline', up: (db) => db.exec(BASELINE_V1) },
  { version: 2, name: 'workspace-repos', up: (db) => db.exec(MIGRATION_V2) },
  { version: 3, name: 'subscriptions-notices-deliveries', up: migrateV3 },
  { version: 4, name: 'todos-meetings', up: migrateV4 },
  { version: 5, name: 'todo-context-meeting-requirement', up: migrateV5 },
  { version: 6, name: 'subscription-locks', up: migrateV6 },
  { version: 7, name: 'boss-memories', up: (db) => db.exec(MIGRATION_V7) },
  { version: 8, name: 'agent-health', up: (db) => db.exec(MIGRATION_V8) },
  { version: 9, name: 'boss-memory-lifecycle', up: migrateV9 },
  { version: 10, name: 'curator-jobs', up: (db) => db.exec(MIGRATION_V10) },
]

/** 最新 schema 版本号（= 迁移列表最大版本）。 */
export const SCHEMA_VERSION = MIGRATIONS.reduce((max, migration) => Math.max(max, migration.version), 0)

/** 读取数据库当前 schema 版本（`PRAGMA user_version`）。 */
export function getSchemaVersion(db: DatabaseSync): number {
  const row = db.prepare('PRAGMA user_version').get() as { user_version?: number } | undefined
  return Number(row?.user_version ?? 0)
}

function assertMigrations(migrations: readonly Migration[]): void {
  let previous = 0
  for (const migration of migrations) {
    if (!Number.isInteger(migration.version) || migration.version < 1) {
      throw new Error(`[store] 迁移版本必须是正整数：${migration.version}`)
    }
    if (migration.version <= previous) {
      throw new Error(`[store] 迁移版本必须严格递增：v${migration.version} 出现在 v${previous} 之后`)
    }
    previous = migration.version
  }
}

/**
 * 把数据库迁移到最新版本，返回迁移后的 user_version。
 * 每条迁移在一个事务里执行；失败回滚且不推进 user_version。
 */
export function migrate(db: DatabaseSync, migrations: readonly Migration[] = MIGRATIONS): number {
  assertMigrations(migrations)
  const target = migrations.reduce((max, migration) => Math.max(max, migration.version), 0)
  const current = getSchemaVersion(db)
  if (current > target) {
    throw new Error(
      `[store] 数据库 schema v${current} 高于代码支持的 v${target}；升级 hub 代码，或换一个 AG_HOME。`,
    )
  }
  const pending = migrations
    .filter((migration) => migration.version > current)
    .sort((left, right) => left.version - right.version)
  for (const migration of pending) {
    db.exec('BEGIN')
    try {
      migration.up(db)
      db.exec(`PRAGMA user_version = ${Math.trunc(migration.version)}`)
      db.exec('COMMIT')
    } catch (error) {
      try {
        db.exec('ROLLBACK')
      } catch {
        // 回滚失败时保留原始错误
      }
      throw new Error(`[store] 迁移 v${migration.version}（${migration.name}）失败：${String(error)}`, {
        cause: error,
      })
    }
  }
  return getSchemaVersion(db)
}

// ---------------------------------------------------------------------------
// store
// ---------------------------------------------------------------------------

export type SqlValue = null | number | bigint | string | Uint8Array

export interface Store {
  db: DatabaseSync
  path: string
  /** 打开时迁移到的 schema 版本。 */
  version: number
  /** 关闭连接；重复调用安全。 */
  close(): void
  /** 同步事务。支持嵌套（内层用 SAVEPOINT）；fn 返回 Promise 不会被等待。 */
  tx<T>(fn: () => T): T
  /** 查一行，返回原始 snake_case 行（需要驼峰用 mapRow）。 */
  get<T = DbRow>(sql: string, ...params: SqlValue[]): T | undefined
  /** 查多行。 */
  all<T = DbRow>(sql: string, ...params: SqlValue[]): T[]
  /** 写一行，返回 changes 与自增 id。 */
  run(sql: string, ...params: SqlValue[]): { changes: number; lastInsertRowid: number }
}

const MEMORY_DB = ':memory:'

export function openStore(dbPath: string): Store {
  if (dbPath !== MEMORY_DB && !dbPath.startsWith('file:')) {
    fs.mkdirSync(path.dirname(path.resolve(dbPath)), { recursive: true })
  }
  const db = new DatabaseSync(dbPath)
  db.exec('PRAGMA foreign_keys = ON')
  db.exec('PRAGMA busy_timeout = 5000')
  db.exec('PRAGMA journal_mode = WAL')
  const version = migrate(db)

  let depth = 0

  return {
    db,
    path: dbPath,
    version,
    get<T = DbRow>(sql: string, ...params: SqlValue[]): T | undefined {
      return db.prepare(sql).get(...params) as unknown as T | undefined
    },
    all<T = DbRow>(sql: string, ...params: SqlValue[]): T[] {
      return db.prepare(sql).all(...params) as unknown as T[]
    },
    run(sql: string, ...params: SqlValue[]): { changes: number; lastInsertRowid: number } {
      const result = db.prepare(sql).run(...params)
      return {
        changes: Number(result.changes),
        lastInsertRowid: Number(result.lastInsertRowid),
      }
    },
    tx<T>(fn: () => T): T {
      const savepoint = `sp_${depth}`
      if (depth === 0) db.exec('BEGIN')
      else db.exec(`SAVEPOINT ${savepoint}`)
      depth += 1
      try {
        const result = fn()
        depth -= 1
        if (depth === 0) db.exec('COMMIT')
        else db.exec(`RELEASE ${savepoint}`)
        return result
      } catch (error) {
        depth -= 1
        try {
          if (depth === 0) db.exec('ROLLBACK')
          else {
            db.exec(`ROLLBACK TO ${savepoint}`)
            db.exec(`RELEASE ${savepoint}`)
          }
        } catch {
          // 外层错误优先，回滚失败不覆盖
        }
        throw error
      }
    },
    close(): void {
      if (db.isOpen) db.close()
    },
  }
}
