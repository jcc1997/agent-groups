import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { openStore, sqliteAvailable } from '../store.mjs'

const hasSqlite = await sqliteAvailable()
const skip = hasSqlite ? false : 'node:sqlite 不可用（需要 Node ≥ 22.5；用 bash scripts/test-hub.sh 跑）'

test('store：WAL、表结构、事务回滚、关闭重开后数据仍在', { skip }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-store-test-'))
  const file = path.join(dir, 'hub.db')
  let store = await openStore({ file })
  t.after(() => {
    try {
      store?.close()
    } catch {
      /* ignore */
    }
    fs.rmSync(dir, { recursive: true, force: true })
  })

  assert.equal(store.journalMode, 'wal', 'WAL 模式')
  assert.equal(store.stats().rooms, 0)

  // ---- 一次事务里写入：房间 / 成员 / 消息 / 线程 / followers / 水位 / 通知 / agent / 事件 ----
  store.transaction(() => {
    store.insertRoom({ id: 'r1', requirementId: 'req-1', kind: 'work', title: '持久化房间', status: 'open', createdAt: 1000, closedAt: null })
    store.insertRoom({ id: 'r2', requirementId: null, kind: 'meeting', title: '会议', status: 'open', createdAt: 1001, closedAt: null })
    store.insertMember({ id: 'm1', roomId: 'r1', role: 'boss', displayName: 'boss', agentId: null, joinedAt: 1000 })
    store.insertMember({ id: 'm2', roomId: 'r1', role: 'leader', displayName: 'A', agentId: 'a_A', joinedAt: 1001 })
    store.insertMessage({ id: 'msg1', roomId: 'r1', seq: 1, threadRootId: null, threadId: null, authorId: 'm1', text: 'root', mentions: [], ts: 1100 })
    store.insertMessage({ id: 'msg2', roomId: 'r1', seq: 1, threadRootId: 'msg1', threadId: 'th1', authorId: 'm1', text: '线程', mentions: ['m2'], ts: 1200 })
    store.insertThread({ id: 'th1', roomId: 'r1', rootMessageId: 'msg1', createdAt: 1200, lastActivityAt: 1200 })
    store.insertThreadFollower('th1', 'm1', 1200)
    store.insertThreadFollower('th1', 'm2', 1200)
    store.setCursor('room:r1', 'm2', 1)
    store.insertNotices([
      { roomId: 'r1', threadId: 'th1', scopeKey: 'thread:th1', messageId: 'msg2', memberId: 'm2', seq: 1, kind: 'thread', ts: 1200 },
    ])
    store.upsertAgent({
      agentId: 'a_A',
      name: 'A',
      role: 'leader',
      token: 'tok',
      agentDir: '/tmp/agents/a_A',
      homeDir: '/tmp/agents/a_A/dsh-home',
      sessionId: 'sess-1',
      status: 'idle',
      subscribedRoomId: 'r1',
      createdAt: 1000,
    })
    store.appendEvent({ ts: 1300, type: 'agent.added', agentId: 'a_A', data: { name: 'A' } })
  })

  assert.equal(store.countRooms(), 2)
  assert.equal(store.getRoom('r1').title, '持久化房间')
  assert.equal(store.listMembers('r1').length, 2)
  assert.equal(store.listRoomMessages('r1').length, 1)
  assert.equal(store.listThreadMessages('th1').length, 1)
  assert.deepEqual(store.listThreadFollowers('th1'), ['m1', 'm2'])
  const notices = store.listUndeliveredNotices({ roomId: 'r1', memberId: 'm2' })
  assert.equal(notices.length, 1)
  assert.equal(notices[0].kind, 'thread')
  assert.equal(store.countUndeliveredNotices(), 1)

  // 水位单调：大值不会被小值覆盖
  store.setCursor('room:r1', 'm2', 5)
  store.setCursor('room:r1', 'm2', 2)
  assert.equal(store.getCursor('room:r1', 'm2'), 5)

  // 事务回滚：抛错时整笔不落库
  assert.throws(() => {
    store.transaction(() => {
      store.insertRoom({ id: 'r3', requirementId: null, kind: 'meeting', title: '回滚房间', status: 'open', createdAt: 2000, closedAt: null })
      throw new Error('boom')
    })
  }, /boom/)
  assert.equal(store.getRoom('r3'), null, '事务回滚后 r3 不存在')
  assert.equal(store.countRooms(), 2)

  // 通知确认
  store.markNoticesDelivered({ scopeKey: 'thread:th1', memberId: 'm2', throughSeq: 1, now: 9999 })
  assert.equal(store.countUndeliveredNotices(), 0)

  // ---- 关闭后重开（模拟重启） ----
  store.close()
  store = await openStore({ file })
  assert.equal(store.countRooms(), 2)
  assert.equal(store.countMessages(), 2)
  const agent = store.getAgent('a_A')
  assert.equal(agent.sessionId, 'sess-1')
  assert.equal(agent.token, 'tok')
  assert.equal(agent.status, 'idle')
  assert.equal(agent.subscribedRoomId, 'r1')
  assert.equal(store.getCursor('room:r1', 'm2'), 5)
  assert.equal(store.countEvents(), 1)
  assert.equal(store.getThreadByRoot('msg1').id, 'th1')
  assert.equal(store.stats().journalMode, 'wal')
})

test('store：agent upsert 合并 sessionId、事件按类型/agent 过滤', { skip }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-store-test2-'))
  const file = path.join(dir, 'hub.db')
  let store = await openStore({ file })
  t.after(() => {
    try {
      store.close()
    } catch {
      /* ignore */
    }
    fs.rmSync(dir, { recursive: true, force: true })
  })

  store.upsertAgent({ agentId: 'a_A', name: 'A', role: 'leader', token: 't1', agentDir: '/tmp/a_A', sessionId: 'sess-1', status: 'offline' })
  store.upsertAgent({ agentId: 'a_G', name: 'G', role: 'niuma', token: 't2', agentDir: '/tmp/a_G', sessionId: null, status: 'offline' })
  store.upsertAgent({ agentId: 'a_A', name: 'A', role: 'leader', token: 't1', agentDir: '/tmp/a_A', sessionId: null, status: 'idle', subscribedRoomId: 'r1' })
  const agent = store.getAgent('a_A')
  assert.equal(agent.sessionId, 'sess-1', 'upsert 不丢 sessionId')
  assert.equal(agent.status, 'idle')
  assert.equal(agent.subscribedRoomId, 'r1')

  store.appendEvent({ ts: 1, type: 'deliver.sent', agentId: 'a_A', data: { scope: 'room' } })
  store.appendEvent({ ts: 2, type: 'deliver.applied', agentId: 'a_A', data: { scope: 'room' } })
  store.appendEvent({ ts: 3, type: 'agent.turn.started', agentId: 'a_A', data: {} })
  store.appendEvent({ ts: 4, type: 'room.created', agentId: null, data: { roomId: 'r1' } })

  // ---- deleteAgent：公开 API，删内存之外的库行（否则重启后幽灵 agent 复活） ----
  assert.equal(store.deleteAgent('a_G'), true)
  assert.equal(store.getAgent('a_G'), null)
  assert.equal(store.deleteAgent('a_G'), false, '重复删除返回 false')
  assert.equal(store.deleteAgent('a_none'), false)
  assert.equal(store.countAgents(), 1)
  store.close()
  store = await openStore({ file })
  assert.equal(store.getAgent('a_G'), null, '重开库后已删除的 agent 不复活')
  assert.equal(store.getAgent('a_A').agentId, 'a_A')

  assert.equal(store.listEvents({ agentId: 'a_A', type: 'deliver' }).length, 2)
  assert.equal(store.listEvents({ type: 'agent.turn' }).length, 1)
  assert.equal(store.listEvents({ since: 2 }).length, 2, "since 是排他的")
  const limited = store.listEvents({ limit: 2 })
  assert.deepEqual(limited.map((event) => event.ts), [3, 4], 'limit 返回最近的、按时间升序')
})

test('store：agent web 字段 roundtrip + v1→v2 迁移（旧库自动补列）', { skip }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-store-web-'))
  let store = null
  t.after(() => {
    try {
      store?.close()
    } catch {
      /* ignore */
    }
    fs.rmSync(dir, { recursive: true, force: true })
  })

  // 1) 新库：web 字段 upsert / 读回 / 重开仍在
  const freshFile = path.join(dir, 'fresh.db')
  store = await openStore({ file: freshFile })
  store.upsertAgent({
    agentId: 'a_W',
    name: 'W',
    role: 'leader',
    token: 'tok-w',
    agentDir: '/tmp/a_W',
    web: {
      enabled: true,
      url: 'http://127.0.0.1:58418/?token=secret',
      port: 58418,
      profile: 'ag-web',
      portSource: 'explicit',
    },
  })
  const fresh = store.getAgent('a_W')
  assert.equal(fresh.web.enabled, true)
  assert.equal(fresh.web.port, 58418)
  assert.equal(fresh.web.url, 'http://127.0.0.1:58418/?token=secret')
  assert.equal(fresh.web.profile, 'ag-web')
  assert.equal(fresh.web.portSource, 'explicit')
  // 关掉 web 后要清空（ag agent start 无 --web 的路径）
  store.upsertAgent({ agentId: 'a_W', name: 'W', role: 'leader', token: 'tok-w', agentDir: '/tmp/a_W', web: { enabled: false } })
  assert.equal(store.getAgent('a_W').web.enabled, false)
  assert.equal(store.getAgent('a_W').web.url, null)
  store.close()
  store = null

  // 2) v1 旧库（agents 表没有 web_* 列）：openStore 自动迁移，schema_version → 2
  const legacyFile = path.join(dir, 'legacy.db')
  const { DatabaseSync } = await import('node:sqlite')
  const raw = new DatabaseSync(legacyFile)
  raw.exec(`
    CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
    INSERT INTO meta(key, value) VALUES('schema_version', '1');
    CREATE TABLE agents (
      agent_id TEXT PRIMARY KEY,
      name TEXT NOT NULL,
      role TEXT NOT NULL,
      token TEXT NOT NULL,
      agent_dir TEXT NOT NULL,
      home_dir TEXT,
      session_id TEXT,
      status TEXT NOT NULL DEFAULT 'offline',
      subscribed_room_id TEXT,
      created_at INTEGER NOT NULL,
      updated_at INTEGER NOT NULL
    );
    INSERT INTO agents(agent_id, name, role, token, agent_dir, status, created_at, updated_at)
      VALUES('a_old', 'old', 'leader', 'tok-old', '/tmp/a_old', 'idle', 1, 1);
  `)
  raw.close()

  store = await openStore({ file: legacyFile })
  assert.equal(store.getMeta('schema_version'), '2', '旧库迁移后 schema_version=2')
  const legacy = store.getAgent('a_old')
  assert.equal(legacy.name, 'old')
  assert.equal(legacy.web.enabled, false, '旧 agent 默认无 web')
  assert.equal(legacy.web.port, null)
  // 迁移后可以正常写 web 字段
  store.upsertAgent({
    agentId: 'a_old',
    name: 'old',
    role: 'leader',
    token: 'tok-old',
    agentDir: '/tmp/a_old',
    web: { enabled: true, url: 'http://127.0.0.1:6001/?token=t2', port: 6001, profile: 'ag-web', portSource: 'random' },
  })
  assert.equal(store.getAgent('a_old').web.port, 6001)
  const row = store.db.prepare("SELECT name FROM pragma_table_info('agents')").all().map((item) => item.name)
  for (const column of ['web_enabled', 'web_url', 'web_port', 'web_profile', 'web_port_source']) {
    assert.ok(row.includes(column), `agents 表应补出 ${column}`)
  }
})
