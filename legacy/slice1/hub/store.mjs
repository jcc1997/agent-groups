/**
 * hub/store.mjs — SQLite 持久化（ADR-0005：node:sqlite，WAL）。
 *
 * 只负责「落库/恢复」这一层，不含房间规则：
 *   - 投影表：rooms / members / messages / threads / thread_followers / cursors /
 *             agents / notices
 *   - 事件表：events（只追加，审计与重放依据）
 *   - meta：schema_version 等
 *
 * 不落库（重启重算）：connector 的窗口计时、在途批次与租约、渲染后的信封。
 *
 * 依赖 Node 内置 `node:sqlite`（Node ≥ 22.5）。这里用动态 import，保证
 * 纯逻辑模块（room-domain/connector）与测试在不支持 node:sqlite 的 node 上仍可加载；
 * 真正需要持久化时再报明确错误。
 */

import fs from 'node:fs'
import path from 'node:path'

export const SCHEMA_VERSION = 2

export class StoreError extends Error {
  constructor(code, message, hint = null) {
    super(message)
    this.code = code
    this.hint = hint
  }
}

export function isSqliteUnavailable(error) {
  return Boolean(error && (error.code === 'SQLITE_UNAVAILABLE' || error.code === 'ERR_UNKNOWN_BUILTIN_MODULE'))
}

let sqliteModulePromise = null

/** 懒加载 node:sqlite；不支持时抛带修复指引的 StoreError。 */
export async function loadSqlite() {
  if (!sqliteModulePromise) {
    sqliteModulePromise = import('node:sqlite').then(
      (mod) => mod,
      (error) => {
        sqliteModulePromise = null
        throw new StoreError(
          'SQLITE_UNAVAILABLE',
          `持久化需要 node:sqlite（Node ≥ 22.5），当前 Node ${process.version} 没有该模块：${error.message}`,
          '用支持 node:sqlite 的 Node 启动 hub（scripts/lib/node.sh 会解析；也可设置 AG_NODE_BIN 或 DSH_NODE_EXECUTABLE 指向 Node 24）。' +
            ' 本仓库脚本：`bash scripts/test-hub.sh`、`bash scripts/slice1-smoke.sh`。',
        )
      },
    )
  }
  try {
    return await sqliteModulePromise
  } catch (error) {
    throw error instanceof StoreError ? error : new StoreError('SQLITE_UNAVAILABLE', String(error?.message ?? error))
  }
}

/** 当前 node 是否支持 node:sqlite（供 CLI/测试做能力判断）。 */
export async function sqliteAvailable() {
  try {
    await loadSqlite()
    return true
  } catch {
    return false
  }
}

const SCHEMA_SQL = `
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rooms (
  id TEXT PRIMARY KEY,
  requirement_id TEXT,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  status TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  closed_at INTEGER
);

CREATE TABLE IF NOT EXISTS members (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  role TEXT NOT NULL,
  display_name TEXT NOT NULL,
  agent_id TEXT,
  joined_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_members_room ON members(room_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_members_room_name ON members(room_id, display_name);
CREATE INDEX IF NOT EXISTS idx_members_agent ON members(agent_id);

CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  thread_root_id TEXT,
  thread_id TEXT,
  author_id TEXT NOT NULL,
  text TEXT NOT NULL,
  mentions TEXT NOT NULL DEFAULT '[]',
  ts INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_room_seq ON messages(room_id, seq) WHERE thread_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_thread_seq ON messages(thread_id, seq) WHERE thread_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_room ON messages(room_id);

CREATE TABLE IF NOT EXISTS threads (
  id TEXT PRIMARY KEY,
  room_id TEXT NOT NULL,
  root_message_id TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL,
  last_activity_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_threads_room ON threads(room_id);

CREATE TABLE IF NOT EXISTS thread_followers (
  thread_id TEXT NOT NULL,
  member_id TEXT NOT NULL,
  added_at INTEGER NOT NULL,
  PRIMARY KEY (thread_id, member_id)
);

CREATE TABLE IF NOT EXISTS cursors (
  scope_key TEXT NOT NULL,
  member_id TEXT NOT NULL,
  last_seq INTEGER NOT NULL,
  PRIMARY KEY (scope_key, member_id)
);

CREATE TABLE IF NOT EXISTS agents (
  agent_id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  role TEXT NOT NULL,
  token TEXT NOT NULL,
  agent_dir TEXT NOT NULL,
  home_dir TEXT,
  session_id TEXT,
  status TEXT NOT NULL DEFAULT 'offline',
  subscribed_room_id TEXT,
  web_enabled INTEGER NOT NULL DEFAULT 0,
  web_url TEXT,
  web_port INTEGER,
  web_profile TEXT,
  web_port_source TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS notices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  room_id TEXT NOT NULL,
  thread_id TEXT,
  scope_key TEXT NOT NULL,
  message_id TEXT NOT NULL,
  member_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  kind TEXT NOT NULL,
  ts INTEGER NOT NULL,
  delivered_at INTEGER,
  UNIQUE (member_id, message_id)
);
CREATE INDEX IF NOT EXISTS idx_notices_member_pending ON notices(member_id, delivered_at, room_id);

CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  type TEXT NOT NULL,
  agent_id TEXT,
  room_id TEXT,
  data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_agent_ts ON events(agent_id, ts);
CREATE INDEX IF NOT EXISTS idx_events_ts ON events(ts);
`

/** v1 → v2 迁移：给已有库的 agents 表补 web_* 列（CREATE TABLE IF NOT EXISTS 不会改已有表）。 */
function ensureAgentWebColumns(db) {
  const columns = new Set(
    db
      .prepare('PRAGMA table_info(agents)')
      .all()
      .map((row) => row.name),
  )
  const additions = [
    ['web_enabled', 'INTEGER NOT NULL DEFAULT 0'],
    ['web_url', 'TEXT'],
    ['web_port', 'INTEGER'],
    ['web_profile', 'TEXT'],
    ['web_port_source', 'TEXT'],
  ]
  for (const [name, type] of additions) {
    if (!columns.has(name)) db.exec(`ALTER TABLE agents ADD COLUMN ${name} ${type}`)
  }
}

function asNumber(value) {
  return typeof value === 'number' ? value : Number(value)
}

function asNullableString(value) {
  return value == null ? null : String(value)
}

function rowToRoom(row) {
  if (!row) return null
  return {
    id: row.id,
    requirementId: asNullableString(row.requirement_id),
    kind: row.kind,
    title: row.title,
    status: row.status,
    createdAt: asNumber(row.created_at),
    closedAt: row.closed_at == null ? null : asNumber(row.closed_at),
  }
}

function rowToMember(row) {
  if (!row) return null
  return {
    id: row.id,
    roomId: row.room_id,
    role: row.role,
    displayName: row.display_name,
    agentId: asNullableString(row.agent_id),
    joinedAt: asNumber(row.joined_at),
  }
}

function rowToMessage(row) {
  if (!row) return null
  let mentions = []
  try {
    mentions = JSON.parse(row.mentions)
  } catch {
    mentions = []
  }
  return {
    id: row.id,
    roomId: row.room_id,
    seq: asNumber(row.seq),
    threadRootId: asNullableString(row.thread_root_id),
    threadId: asNullableString(row.thread_id),
    authorId: row.author_id,
    text: row.text,
    mentions: Array.isArray(mentions) ? mentions : [],
    ts: asNumber(row.ts),
  }
}

function rowToThread(row) {
  if (!row) return null
  return {
    id: row.id,
    roomId: row.room_id,
    rootMessageId: row.root_message_id,
    createdAt: asNumber(row.created_at),
    lastActivityAt: asNumber(row.last_activity_at),
  }
}

function rowToAgent(row) {
  if (!row) return null
  return {
    agentId: row.agent_id,
    name: row.name,
    role: row.role,
    token: row.token,
    agentDir: row.agent_dir,
    homeDir: asNullableString(row.home_dir),
    sessionId: asNullableString(row.session_id),
    status: row.status,
    subscribedRoomId: asNullableString(row.subscribed_room_id),
    web: {
      enabled: asNumber(row.web_enabled ?? 0) === 1,
      url: asNullableString(row.web_url),
      port: row.web_port == null ? null : asNumber(row.web_port),
      profile: asNullableString(row.web_profile),
      portSource: asNullableString(row.web_port_source),
    },
    createdAt: asNumber(row.created_at),
    updatedAt: asNumber(row.updated_at),
  }
}

function rowToNotice(row) {
  if (!row) return null
  return {
    id: asNumber(row.id),
    roomId: row.room_id,
    threadId: asNullableString(row.thread_id),
    scopeKey: row.scope_key,
    messageId: row.message_id,
    memberId: row.member_id,
    seq: asNumber(row.seq),
    kind: row.kind,
    ts: asNumber(row.ts),
    deliveredAt: row.delivered_at == null ? null : asNumber(row.delivered_at),
  }
}

function rowToEvent(row) {
  if (!row) return null
  let data = {}
  try {
    data = JSON.parse(row.data)
  } catch {
    data = {}
  }
  return {
    id: asNumber(row.id),
    ts: asNumber(row.ts),
    type: row.type,
    agentId: asNullableString(row.agent_id),
    roomId: asNullableString(row.room_id),
    data,
  }
}

export class Store {
  constructor(db, { file = null, now = () => Date.now() } = {}) {
    this.db = db
    this.file = file
    this.now = now
    this.depth = 0
    this._statements = new Map()
    this._journalMode = null
    try {
      const row = db.prepare('PRAGMA journal_mode').get()
      this._journalMode = row ? row.journal_mode : null
    } catch {
      this._journalMode = null
    }
  }

  get journalMode() {
    return this._journalMode
  }

  _stmt(sql) {
    let statement = this._statements.get(sql)
    if (!statement) {
      statement = this.db.prepare(sql)
      this._statements.set(sql, statement)
    }
    return statement
  }

  /** 写事务；支持嵌套（内层并入外层事务）。 */
  transaction(fn) {
    if (this.depth > 0) return fn()
    this.db.exec('BEGIN IMMEDIATE')
    this.depth += 1
    try {
      const result = fn()
      this.db.exec('COMMIT')
      return result
    } catch (error) {
      try {
        this.db.exec('ROLLBACK')
      } catch {
        /* rollback 失败时保留原始错误 */
      }
      throw error
    } finally {
      this.depth -= 1
    }
  }

  close() {
    try {
      this.db.exec('PRAGMA wal_checkpoint(TRUNCATE)')
    } catch {
      /* ignore */
    }
    this.db.close()
  }

  // -------------------------------------------------------------------------
  // meta
  // -------------------------------------------------------------------------

  getMeta(key) {
    const row = this._stmt('SELECT value FROM meta WHERE key = ?').get(key)
    return row ? row.value : null
  }

  setMeta(key, value) {
    this._stmt('INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value').run(
      key,
      String(value),
    )
  }

  // -------------------------------------------------------------------------
  // rooms
  // -------------------------------------------------------------------------

  insertRoom(room) {
    this._stmt(
      `INSERT INTO rooms(id, requirement_id, kind, title, status, created_at, closed_at)
       VALUES(?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT(id) DO UPDATE SET
         requirement_id = excluded.requirement_id,
         kind = excluded.kind,
         title = excluded.title,
         status = excluded.status,
         closed_at = excluded.closed_at`,
    ).run(
      room.id,
      room.requirementId ?? null,
      room.kind,
      room.title,
      room.status,
      room.createdAt,
      room.closedAt ?? null,
    )
  }

  updateRoomStatus(roomId, status, closedAt = null) {
    this._stmt('UPDATE rooms SET status = ?, closed_at = ? WHERE id = ?').run(status, closedAt ?? null, roomId)
  }

  getRoom(roomId) {
    return rowToRoom(this._stmt('SELECT * FROM rooms WHERE id = ?').get(roomId))
  }

  listRooms() {
    return this._stmt('SELECT * FROM rooms ORDER BY created_at, id').all().map(rowToRoom)
  }

  countRooms() {
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM rooms').get().n)
  }

  // -------------------------------------------------------------------------
  // members
  // -------------------------------------------------------------------------

  insertMember(member) {
    this._stmt(
      `INSERT INTO members(id, room_id, role, display_name, agent_id, joined_at)
       VALUES(?, ?, ?, ?, ?, ?)
       ON CONFLICT(id) DO UPDATE SET
         room_id = excluded.room_id,
         role = excluded.role,
         display_name = excluded.display_name,
         agent_id = excluded.agent_id,
         joined_at = excluded.joined_at`,
    ).run(member.id, member.roomId, member.role, member.displayName, member.agentId ?? null, member.joinedAt)
  }

  listMembers(roomId) {
    return this._stmt('SELECT * FROM members WHERE room_id = ? ORDER BY joined_at, id').all(roomId).map(rowToMember)
  }

  listAllMembers() {
    return this._stmt('SELECT * FROM members ORDER BY joined_at, id').all().map(rowToMember)
  }

  countMembers() {
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM members').get().n)
  }

  // -------------------------------------------------------------------------
  // messages
  // -------------------------------------------------------------------------

  insertMessage(message) {
    this._stmt(
      `INSERT INTO messages(id, room_id, seq, thread_root_id, thread_id, author_id, text, mentions, ts)
       VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT(id) DO UPDATE SET
         room_id = excluded.room_id,
         seq = excluded.seq,
         thread_root_id = excluded.thread_root_id,
         thread_id = excluded.thread_id,
         author_id = excluded.author_id,
         text = excluded.text,
         mentions = excluded.mentions,
         ts = excluded.ts`,
    ).run(
      message.id,
      message.roomId,
      message.seq,
      message.threadRootId ?? null,
      message.threadId ?? null,
      message.authorId,
      message.text,
      JSON.stringify(message.mentions ?? []),
      message.ts,
    )
  }

  getMessage(messageId) {
    return rowToMessage(this._stmt('SELECT * FROM messages WHERE id = ?').get(messageId))
  }

  /** 房间层消息（thread_id IS NULL），按 seq。 */
  listRoomMessages(roomId) {
    return this._stmt('SELECT * FROM messages WHERE room_id = ? AND thread_id IS NULL ORDER BY seq')
      .all(roomId)
      .map(rowToMessage)
  }

  /** 线程消息，按线程内 seq。 */
  listThreadMessages(threadId) {
    return this._stmt('SELECT * FROM messages WHERE thread_id = ? ORDER BY seq').all(threadId).map(rowToMessage)
  }

  /** 全部消息，按插入顺序（= 时间顺序，恢复用）。 */
  listAllMessages() {
    return this._stmt('SELECT * FROM messages ORDER BY rowid').all().map(rowToMessage)
  }

  countMessages() {
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM messages').get().n)
  }

  // -------------------------------------------------------------------------
  // threads
  // -------------------------------------------------------------------------

  insertThread(thread) {
    this._stmt(
      `INSERT INTO threads(id, room_id, root_message_id, created_at, last_activity_at)
       VALUES(?, ?, ?, ?, ?)
       ON CONFLICT(id) DO UPDATE SET last_activity_at = excluded.last_activity_at`,
    ).run(thread.id, thread.roomId, thread.rootMessageId, thread.createdAt, thread.lastActivityAt ?? thread.createdAt)
  }

  getThread(threadId) {
    return rowToThread(this._stmt('SELECT * FROM threads WHERE id = ?').get(threadId))
  }

  getThreadByRoot(rootMessageId) {
    return rowToThread(this._stmt('SELECT * FROM threads WHERE root_message_id = ?').get(rootMessageId))
  }

  listThreads(roomId) {
    return this._stmt('SELECT * FROM threads WHERE room_id = ? ORDER BY created_at, id').all(roomId).map(rowToThread)
  }

  listAllThreads() {
    return this._stmt('SELECT * FROM threads ORDER BY created_at, id').all().map(rowToThread)
  }

  touchThread(threadId, ts) {
    this._stmt('UPDATE threads SET last_activity_at = ? WHERE id = ? AND last_activity_at < ?').run(ts, threadId, ts)
  }

  insertThreadFollower(threadId, memberId, addedAt) {
    this._stmt('INSERT OR IGNORE INTO thread_followers(thread_id, member_id, added_at) VALUES(?, ?, ?)').run(
      threadId,
      memberId,
      addedAt,
    )
  }

  listThreadFollowers(threadId) {
    return this._stmt('SELECT member_id FROM thread_followers WHERE thread_id = ? ORDER BY added_at, member_id')
      .all(threadId)
      .map((row) => row.member_id)
  }

  // -------------------------------------------------------------------------
  // cursors（水位）
  // -------------------------------------------------------------------------

  getCursor(scopeKey, memberId) {
    const row = this._stmt('SELECT last_seq FROM cursors WHERE scope_key = ? AND member_id = ?').get(scopeKey, memberId)
    return row ? asNumber(row.last_seq) : 0
  }

  setCursor(scopeKey, memberId, lastSeq) {
    const seq = Math.max(0, Math.floor(Number(lastSeq) || 0))
    this._stmt(
      `INSERT INTO cursors(scope_key, member_id, last_seq) VALUES(?, ?, ?)
       ON CONFLICT(scope_key, member_id) DO UPDATE SET last_seq = MAX(cursors.last_seq, excluded.last_seq)`,
    ).run(scopeKey, memberId, seq)
  }

  listCursors() {
    return this._stmt('SELECT scope_key, member_id, last_seq FROM cursors ORDER BY scope_key, member_id')
      .all()
      .map((row) => ({ scopeKey: row.scope_key, memberId: row.member_id, lastSeq: asNumber(row.last_seq) }))
  }

  // -------------------------------------------------------------------------
  // notices（未确认的投递通知；重启后据此重建 connector pending）
  // -------------------------------------------------------------------------

  insertNotices(notices) {
    const statement = this._stmt(
      `INSERT OR IGNORE INTO notices(room_id, thread_id, scope_key, message_id, member_id, seq, kind, ts, delivered_at)
       VALUES(?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
    )
    for (const notice of notices) {
      statement.run(
        notice.roomId,
        notice.threadId ?? null,
        notice.scopeKey,
        notice.messageId,
        notice.memberId,
        notice.seq,
        notice.kind,
        notice.ts,
      )
    }
  }

  /** 某成员在某房间里尚未确认投递的通知（按消息顺序）。 */
  listUndeliveredNotices({ roomId, memberId, limit = 500 }) {
    return this._stmt(
      `SELECT * FROM notices
       WHERE member_id = ? AND room_id = ? AND delivered_at IS NULL
       ORDER BY ts, id LIMIT ?`,
    )
      .all(memberId, roomId, Math.max(1, Math.min(Number(limit) || 500, 5_000)))
      .map(rowToNotice)
  }

  markNoticesDelivered({ scopeKey, memberId, throughSeq, now = this.now() }) {
    this._stmt(
      `UPDATE notices SET delivered_at = ?
       WHERE scope_key = ? AND member_id = ? AND delivered_at IS NULL AND seq <= ?`,
    ).run(now, scopeKey, memberId, Math.max(0, Math.floor(Number(throughSeq) || 0)))
  }

  countUndeliveredNotices({ memberId = null } = {}) {
    if (memberId) {
      return asNumber(this._stmt('SELECT COUNT(*) AS n FROM notices WHERE delivered_at IS NULL AND member_id = ?').get(memberId).n)
    }
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM notices WHERE delivered_at IS NULL').get().n)
  }

  // -------------------------------------------------------------------------
  // agents（注册表：sessionId / homeDir / role / name / status / token）
  // -------------------------------------------------------------------------

  upsertAgent(agent) {
    const now = this.now()
    const web = agent.web ?? {}
    this._stmt(
      `INSERT INTO agents(agent_id, name, role, token, agent_dir, home_dir, session_id, status, subscribed_room_id,
                          web_enabled, web_url, web_port, web_profile, web_port_source, created_at, updated_at)
       VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
       ON CONFLICT(agent_id) DO UPDATE SET
         name = excluded.name,
         role = excluded.role,
         token = excluded.token,
         agent_dir = excluded.agent_dir,
         home_dir = excluded.home_dir,
         session_id = COALESCE(excluded.session_id, agents.session_id),
         status = excluded.status,
         subscribed_room_id = excluded.subscribed_room_id,
         web_enabled = excluded.web_enabled,
         web_url = excluded.web_url,
         web_port = excluded.web_port,
         web_profile = excluded.web_profile,
         web_port_source = excluded.web_port_source,
         updated_at = excluded.updated_at`,
    ).run(
      agent.agentId,
      agent.name,
      agent.role,
      agent.token,
      agent.agentDir,
      agent.homeDir ?? null,
      agent.sessionId ?? null,
      agent.status ?? 'offline',
      agent.subscribedRoomId ?? null,
      web.enabled ? 1 : 0,
      web.url ?? null,
      web.port ?? null,
      web.profile ?? null,
      web.portSource ?? null,
      agent.createdAt ?? now,
      agent.updatedAt ?? now,
    )
  }

  getAgent(agentId) {
    return rowToAgent(this._stmt('SELECT * FROM agents WHERE agent_id = ?').get(agentId))
  }

  listAgents() {
    return this._stmt('SELECT * FROM agents ORDER BY created_at, agent_id').all().map(rowToAgent)
  }

  countAgents() {
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM agents').get().n)
  }

  /**
   * 公开删除 agent 注册行（动态停止/失败清理用）。
   * 只删内存会让 hub 重启后把「幽灵 agent」重新灌回来；删除必须同时落库。
   * @returns {boolean} 是否真的删了一行
   */
  deleteAgent(agentId) {
    if (!agentId) return false
    const result = this._stmt('DELETE FROM agents WHERE agent_id = ?').run(String(agentId))
    return Number(result.changes) > 0
  }

  // -------------------------------------------------------------------------
  // events（只追加，审计）
  // -------------------------------------------------------------------------

  appendEvent({ ts = this.now(), type, agentId = null, roomId = null, data = {} }) {
    const result = this._stmt('INSERT INTO events(ts, type, agent_id, room_id, data) VALUES(?, ?, ?, ?, ?)').run(
      ts,
      type,
      agentId ?? null,
      roomId ?? null,
      JSON.stringify(data ?? {}),
    )
    return asNumber(result.lastInsertRowid)
  }

  /** 按 ts 升序返回最近的匹配事件（内部先倒序取 N 再反转）。 */
  listEvents({ agentId = null, type = null, since = null, limit = 500 } = {}) {
    const clauses = []
    const params = []
    if (agentId) {
      clauses.push('agent_id = ?')
      params.push(agentId)
    }
    if (type) {
      clauses.push('(type = ? OR type LIKE ?)')
      params.push(type, `${type}.%`)
    }
    if (since != null && Number.isFinite(Number(since))) {
      clauses.push('ts > ?')
      params.push(Number(since))
    }
    const where = clauses.length > 0 ? `WHERE ${clauses.join(' AND ')}` : ''
    const cap = Math.max(1, Math.min(Number(limit) || 500, 5_000))
    const rows = this._stmt(`SELECT * FROM events ${where} ORDER BY id DESC LIMIT ?`)
      .all(...params, cap)
      .map(rowToEvent)
    return rows.reverse()
  }

  countEvents() {
    return asNumber(this._stmt('SELECT COUNT(*) AS n FROM events').get().n)
  }

  // -------------------------------------------------------------------------

  stats() {
    return {
      file: this.file,
      journalMode: this._journalMode,
      rooms: this.countRooms(),
      members: this.countMembers(),
      messages: this.countMessages(),
      agents: this.countAgents(),
      events: this.countEvents(),
      undeliveredNotices: this.countUndeliveredNotices(),
    }
  }
}

/**
 * 打开（或创建）hub 的 SQLite 库。
 * @param {{file:string, now?:() => number}} options
 * @returns {Promise<Store>}
 */
export async function openStore({ file, now = () => Date.now() } = {}) {
  if (!file) throw new StoreError('BAD_ARG', 'openStore 需要 file 路径')
  const { DatabaseSync } = await loadSqlite()
  fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 })
  const db = new DatabaseSync(file)
  try {
    db.exec('PRAGMA journal_mode = WAL')
    db.exec('PRAGMA synchronous = FULL')
    db.exec('PRAGMA busy_timeout = 5000')
    db.exec('PRAGMA foreign_keys = ON')
    db.exec(SCHEMA_SQL)
    ensureAgentWebColumns(db)
    const versionRow = db.prepare('SELECT value FROM meta WHERE key = ?').get('schema_version')
    if (!versionRow) {
      db.prepare('INSERT OR REPLACE INTO meta(key, value) VALUES(?, ?)').run('schema_version', String(SCHEMA_VERSION))
    } else if (Number(versionRow.value) > SCHEMA_VERSION) {
      throw new StoreError(
        'SCHEMA_TOO_NEW',
        `hub.db 的 schema_version=${versionRow.value} 比当前支持的 ${SCHEMA_VERSION} 新`,
        '升级 hub 代码，或换一个 AG_HOME。',
      )
    } else if (Number(versionRow.value) < SCHEMA_VERSION) {
      // v1 → v2：agents 表补 web_* 列（ALTER 已在上面 ensureAgentWebColumns 做过）
      db.prepare('UPDATE meta SET value = ? WHERE key = ?').run(String(SCHEMA_VERSION), 'schema_version')
    }
    try {
      fs.chmodSync(file, 0o600)
    } catch {
      /* 某些文件系统不支持 chmod */
    }
  } catch (error) {
    try {
      db.close()
    } catch {
      /* ignore */
    }
    throw error
  }
  return new Store(db, { file, now })
}
