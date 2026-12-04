// M1 平台底座测试：store（id/时间戳/行映射/事务/迁移）+ runtime-client（JSONL 握手/重连）。
// 运行：bash scripts/run-node.sh --test tests/platform.test.ts
import assert from 'node:assert/strict'
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { DatabaseSync } from 'node:sqlite'
import { loadConfig } from '../platform/config.ts'
import {
  MIGRATIONS,
  SCHEMA_VERSION,
  getSchemaVersion,
  isId,
  mapRow,
  mapRows,
  migrate,
  newEntityId,
  newId,
  nowIso,
  openStore,
  parseJson,
  toCamelKey,
  toJson,
} from '../platform/store.ts'
import { connectToHub, startSocketServer } from '../platform/runtime-client.ts'
import type { DisconnectInfo, Frame, HubClient } from '../platform/runtime-client.ts'

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

function makeTempDir(prefix: string): string {
  return fs.mkdtempSync(path.join(os.tmpdir(), prefix))
}

function removeDir(dir: string): void {
  fs.rmSync(dir, { recursive: true, force: true })
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function waitUntil(condition: () => boolean, label: string, timeoutMs = 5000): Promise<void> {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (condition()) return
    await sleep(10)
  }
  throw new Error(`等待超时：${label}`)
}

// ---------------------------------------------------------------------------
// store：id / 时间戳 / 行映射
// ---------------------------------------------------------------------------

test('id 格式、前缀与唯一性', () => {
  const projectId = newEntityId('project')
  assert.match(projectId, /^p_[0-9a-z]{10,24}$/)
  assert.ok(isId(projectId), `isId 应接受 ${projectId}`)
  assert.ok(newEntityId('requirement').startsWith('r_'))
  assert.ok(newEntityId('task').startsWith('t_'))
  assert.ok(newEntityId('message').startsWith('m_'))
  assert.ok(newEntityId('agent').startsWith('a_'))
  assert.ok(newEntityId('acceptance').startsWith('ac_'))

  // id 足够短，便于日志与界面展示
  assert.ok(projectId.length <= 24, `id 过长：${projectId}`)
  assert.equal(isId('bad prefix'), false)
  assert.equal(isId(undefined), false)
  assert.throws(() => newId(''), /非法 id 前缀/)
  assert.throws(() => newId('BAD'), /非法 id 前缀/)
  assert.throws(() => newId('too_long_prefix'), /非法 id 前缀/)

  const ids = new Set<string>()
  for (let index = 0; index < 2000; index += 1) ids.add(newEntityId('message'))
  assert.equal(ids.size, 2000, '2000 次生成不应碰撞')
})

test('时间戳是 ISO-8601 UTC', () => {
  const before = Date.now()
  const timestamp = nowIso()
  const after = Date.now()
  assert.match(timestamp, /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/)
  const parsed = Date.parse(timestamp)
  assert.ok(parsed >= before && parsed <= after, `时间戳越界：${timestamp}`)
  assert.ok(nowIso() >= timestamp, '时间戳应单调不减')
})

test('行映射与 JSON 辅助', () => {
  assert.equal(toCamelKey('owner_agent_id'), 'ownerAgentId')
  assert.equal(toCamelKey('id'), 'id')
  assert.equal(toCamelKey('created_at'), 'createdAt')

  type TaskRow = {
    id: string
    requirementId: string
    assigneeAgentId: string | null
    notes: Array<{ text: string }>
    createdAt: string
  }
  const row = {
    id: 't_1',
    requirement_id: 'r_1',
    assignee_agent_id: null,
    notes: '[{"text":"进度"}]',
    created_at: '2026-11-25T00:00:00.000Z',
  }
  const mapped = mapRow<TaskRow>(row, ['notes'])
  assert.deepEqual(mapped, {
    id: 't_1',
    requirementId: 'r_1',
    assigneeAgentId: null,
    notes: [{ text: '进度' }],
    createdAt: '2026-11-25T00:00:00.000Z',
  })
  const mappedList = mapRows<TaskRow>([row], ['notes'])
  assert.equal(mappedList.length, 1)
  assert.deepEqual(mappedList[0]?.notes, [{ text: '进度' }])

  assert.deepEqual(parseJson<number[]>('[1,2]', []), [1, 2])
  assert.deepEqual(parseJson<number[]>('not-json', []), [])
  assert.deepEqual(parseJson<number[]>(null, []), [])
  assert.deepEqual(parseJson<number[]>('', []), [])
  assert.equal(toJson({ a: 1 }), '{"a":1}')
  assert.equal(toJson(undefined), 'null')
})

// ---------------------------------------------------------------------------
// store：事务与迁移
// ---------------------------------------------------------------------------

test('事务提交、回滚与嵌套 savepoint', () => {
  const store = openStore(':memory:')
  try {
    assert.equal(store.version, SCHEMA_VERSION)

    store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'committed', '1')
    assert.equal(store.get<{ value: string }>('SELECT value FROM meta WHERE key = ?', 'committed')?.value, '1')

    // 整体回滚
    assert.throws(() => {
      store.tx(() => {
        store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'rolled_back', '2')
        throw new Error('boom')
      })
    }, /boom/)
    assert.equal(store.get('SELECT value FROM meta WHERE key = ?', 'rolled_back'), undefined)
    assert.equal(store.get<{ value: string }>('SELECT value FROM meta WHERE key = ?', 'committed')?.value, '1')

    // 嵌套：内层回滚不影响外层
    store.tx(() => {
      store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'outer', '3')
      assert.throws(() => {
        store.tx(() => {
          store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'inner', '4')
          throw new Error('inner boom')
        })
      }, /inner boom/)
    })
    assert.equal(store.get<{ value: string }>('SELECT value FROM meta WHERE key = ?', 'outer')?.value, '3')
    assert.equal(store.get('SELECT value FROM meta WHERE key = ?', 'inner'), undefined)

    // 嵌套：外层回滚连内层已执行的写入一起回滚
    assert.throws(() => {
      store.tx(() => {
        store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'outer2', '5')
        store.tx(() => store.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'inner2', '6'))
        throw new Error('outer boom')
      })
    }, /outer boom/)
    assert.equal(store.get('SELECT value FROM meta WHERE key = ?', 'outer2'), undefined)
    assert.equal(store.get('SELECT value FROM meta WHERE key = ?', 'inner2'), undefined)

    // close 幂等
    store.close()
    store.close()
    assert.equal(store.db.isOpen, false)
  } finally {
    store.close()
  }
})

test('迁移幂等：重复打开不改变版本、不丢数据', () => {
  const dir = makeTempDir('ag-platform-mig-')
  const dbPath = path.join(dir, 'hub.db')
  try {
    const first = openStore(dbPath)
    assert.equal(first.version, SCHEMA_VERSION)
    assert.equal(getSchemaVersion(first.db), SCHEMA_VERSION)
    assert.equal(MIGRATIONS.length > 0, true)
    first.run('INSERT INTO meta (key, value) VALUES (?, ?)', 'seed', 'v1')
    first.close()

    const second = openStore(dbPath)
    try {
      assert.equal(second.version, SCHEMA_VERSION, '重复打开不应重跑基线迁移')
      assert.equal(getSchemaVersion(second.db), SCHEMA_VERSION)
      assert.equal(second.get<{ value: string }>('SELECT value FROM meta WHERE key = ?', 'seed')?.value, 'v1')

      const tables = second
        .all<{ name: string }>("SELECT name FROM sqlite_master WHERE type = 'table'")
        .map((row) => row.name)
      const required = [
        'meta',
        'projects',
        'requirements',
        'tasks',
        'rooms',
        'members',
        'messages',
        'threads',
        'cursors',
        'agents',
        'todos',
        'notices',
        'deliveries',
        'approvals',
        'acceptances',
        'images',
        'containers',
        'worktrees',
        'audits',
      ]
      for (const table of required) {
        assert.ok(tables.includes(table), `缺少表 ${table}`)
      }

      // 幂等调用 migrate 也不应改变版本
      assert.equal(migrate(second.db), SCHEMA_VERSION)

      // 模拟 M0 老库：表已存在但 user_version 还是 0，重开应补齐版本且不丢数据
      second.db.exec('PRAGMA user_version = 0')
    } finally {
      second.close()
    }

    const upgraded = openStore(dbPath)
    try {
      assert.equal(upgraded.version, SCHEMA_VERSION)
      assert.equal(upgraded.get<{ value: string }>('SELECT value FROM meta WHERE key = ?', 'seed')?.value, 'v1')
      assert.equal(upgraded.all('SELECT name FROM sqlite_master WHERE type = ?', 'table').length > 0, true)
    } finally {
      upgraded.close()
    }
  } finally {
    removeDir(dir)
  }
})

test('失败的迁移回滚 DDL 且不推进 user_version', () => {
  const db = new DatabaseSync(':memory:')
  try {
    assert.throws(() => {
      migrate(db, [
        {
          version: 1,
          name: 'broken',
          up(target) {
            target.exec('CREATE TABLE broken (id TEXT)')
            throw new Error('迁移炸了')
          },
        },
      ])
    }, /迁移炸了/)
    assert.equal(getSchemaVersion(db), 0)
    const leftover = db
      .prepare("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'broken'")
      .get()
    assert.equal(leftover, undefined, '失败的迁移应整体回滚')
  } finally {
    db.close()
  }
})

test('拒绝比代码更新的数据库', () => {
  const db = new DatabaseSync(':memory:')
  try {
    db.exec(`PRAGMA user_version = ${SCHEMA_VERSION + 1}`)
    assert.throws(() => migrate(db), /高于代码支持/)
  } finally {
    db.close()
  }
})

// ---------------------------------------------------------------------------
// config
// ---------------------------------------------------------------------------

test('config 读取环境变量并建好目录', () => {
  const dir = makeTempDir('ag-platform-cfg-')
  try {
    const home = path.join(dir, 'home')
    const config = loadConfig({
      AG_HOME: home,
      AG_PORT: '4599',
      AG_HOST: '127.0.0.2',
      AG_SOCKET: 'custom.sock',
      AG_MODEL: 'deepseek-test-model',
      AG_DSH_BIN: '/opt/fake/dsh',
    })
    assert.equal(config.home, path.resolve(home))
    assert.equal(config.port, 4599)
    assert.equal(config.host, '127.0.0.2')
    assert.equal(config.socketPath, path.join(path.resolve(home), 'custom.sock'), '相对 AG_SOCKET 按 AG_HOME 解析')
    assert.equal(config.dbPath, path.join(path.resolve(home), 'hub.db'))
    assert.equal(config.logPath, path.join(path.resolve(home), 'logs', 'hub.log'))
    assert.equal(config.model, 'deepseek-test-model')
    assert.equal(config.dshBin, '/opt/fake/dsh')
    for (const name of ['agents', 'workspaces', 'projects', 'roles', 'skills', 'logs']) {
      assert.ok(fs.statSync(path.join(config.home, name)).isDirectory(), `缺少目录 ${name}`)
    }

    const defaults = loadConfig({ AG_HOME: path.join(dir, 'home2') })
    assert.equal(defaults.port, 4517)
    assert.equal(defaults.host, '127.0.0.1')
    assert.equal(defaults.socketPath, path.join(defaults.home, 'hub.sock'))
    assert.equal(defaults.model, '')
    assert.equal(defaults.dshBin, 'dsh')
    assert.ok(path.isAbsolute(defaults.webDist))

    assert.throws(() => loadConfig({ AG_HOME: path.join(dir, 'home3'), AG_PORT: 'abc' }), /AG_PORT 非法/)
    assert.throws(() => loadConfig({ AG_HOME: path.join(dir, 'home3'), AG_PORT: '70000' }), /AG_PORT 非法/)
  } finally {
    removeDir(dir)
  }
})

// ---------------------------------------------------------------------------
// runtime-client：socket 服务端与客户端
// ---------------------------------------------------------------------------

test('socket 握手、requestId 匹配与 event 上报', { timeout: 15000 }, async () => {
  const dir = makeTempDir('ag-platform-sock-')
  const socketPath = path.join(dir, 'hub.sock')
  const received: Frame[] = []
  const server = await startSocketServer(socketPath, (frame, reply) => {
    received.push(frame)
    if (frame.type !== 'hello' && frame.type !== 'ready') return
    const data = frame.data as { delayMs?: unknown } | undefined
    const delayMs = Number(data?.delayMs ?? 0)
    const send = (): void => {
      reply({
        type: frame.type === 'hello' ? 'hello_result' : 'ready_result',
        requestId: frame.requestId,
        ok: true,
        agentId: frame.agentId,
      })
    }
    if (delayMs > 0) setTimeout(send, delayMs)
    else send()
  })

  const pushed: Frame[] = []
  const client = connectToHub(
    socketPath,
    {
      onFrame(frame, reply) {
        pushed.push(frame)
        if (frame.type === 'deliver') {
          reply({ type: 'deliver_result', applied: 'followup', ok: true, result: 'done' })
        }
      },
    },
    { reconnect: false, requestTimeoutMs: 2000 },
  )
  try {
    await client.connect()
    assert.equal(client.connected, true)
    assert.equal(client.closed, false)

    const hello = await client.hello({ agentId: 'a_1', sessionId: 's_1' })
    assert.equal(hello.type, 'hello_result')
    assert.equal(hello.ok, true)
    assert.equal(hello.agentId, 'a_1')
    assert.ok(typeof hello.requestId === 'string' && hello.requestId.startsWith('rq_'))

    const ready = await client.ready({ agentId: 'a_1' })
    assert.equal(ready.type, 'ready_result')
    assert.equal(ready.requestId === hello.requestId, false)

    // 并发请求：回复必须按 requestId 各归各的（慢的先发、快的后发）
    const slow = client.request({ type: 'hello', agentId: 'slow', data: { delayMs: 80 } })
    const fast = client.request({ type: 'hello', agentId: 'fast', data: { delayMs: 5 } })
    const [slowReply, fastReply] = await Promise.all([slow, fast])
    assert.equal(slowReply.agentId, 'slow')
    assert.equal(fastReply.agentId, 'fast')
    assert.notEqual(slowReply.requestId, fastReply.requestId)

    // 服务端主动发帧，客户端 onFrame 用 reply 回写（自动带 requestId）
    const serverSocket = [...server.sockets][0]
    assert.ok(serverSocket)
    serverSocket.write(`${JSON.stringify({ type: 'deliver', requestId: 'srv_1', text: 'hello agent' })}\n`)
    await waitUntil(() => received.some((frame) => frame.type === 'deliver_result'), '服务端收到 deliver_result')
    const deliverResult = received.find((frame) => frame.type === 'deliver_result')
    assert.equal(deliverResult?.requestId, 'srv_1', '客户端 reply 应自动回填 requestId')
    assert.equal(deliverResult?.applied, 'followup')
    assert.equal(pushed.length, 1)
    assert.equal(pushed[0]?.type, 'deliver')

    // event：不等待回复，服务端能收到
    client.sendEvent('agent.ready', { agentId: 'a_1', roomId: 'rm_1' })
    await waitUntil(
      () => received.some((frame) => frame.type === 'event' && frame.event === 'agent.ready'),
      '服务端收到 event',
    )
    const event = received.find((frame) => frame.type === 'event' && frame.event === 'agent.ready')
    assert.deepEqual(event?.data, { agentId: 'a_1', roomId: 'rm_1' })

    // 关闭后可预期地失败
    client.close()
    assert.equal(client.connected, false)
    assert.equal(client.closed, true)
    assert.throws(() => client.send({ type: 'event', event: 'x' }), /未连接到 hub/)
    await assert.rejects(client.request({ type: 'hello' }), /未连接到 hub/)
    await assert.rejects(client.connect(), /客户端已关闭/)
  } finally {
    client.close()
    await server.close()
    removeDir(dir)
  }
})

test('断线按指数退避重连一次并重新握手', { timeout: 15000 }, async () => {
  const dir = makeTempDir('ag-platform-reconnect-')
  const socketPath = path.join(dir, 'hub.sock')
  const hellos: Frame[] = []
  const helloResults: Frame[] = []
  const helloErrors: string[] = []
  const disconnects: DisconnectInfo[] = []
  const reconnectPlans: Array<{ attempt: number; delayMs: number }> = []
  let sockets: Set<net.Socket> = new Set()

  const server = await startSocketServer(socketPath, (frame, reply) => {
    if (frame.type === 'hello') {
      hellos.push(frame)
      reply({ type: 'hello_result', requestId: frame.requestId, ok: true, agentId: frame.agentId })
      return
    }
    if (frame.type === 'event' && frame.event === 'kick') {
      setTimeout(() => {
        for (const socket of sockets) socket.destroy()
      }, 10)
    }
  })
  sockets = server.sockets

  const holder: { client: HubClient | null } = { client: null }
  const client = connectToHub(
    socketPath,
    {
      onConnect() {
        holder.client
          ?.hello({ agentId: 'a_1' })
          .then((frame) => {
            helloResults.push(frame)
            if (helloResults.length === 1) holder.client?.sendEvent('kick')
          })
          .catch((error: Error) => {
            helloErrors.push(error.message)
          })
      },
      onDisconnect(info) {
        disconnects.push(info)
      },
      onReconnect(attempt, delayMs) {
        reconnectPlans.push({ attempt, delayMs })
      },
    },
    {
      reconnect: true,
      reconnectBaseMs: 20,
      reconnectMaxMs: 80,
      reconnectFactor: 2,
      maxReconnectAttempts: 5,
      requestTimeoutMs: 2000,
    },
  )
  holder.client = client

  try {
    await client.connect()
    await waitUntil(() => helloResults.length >= 2, '重连后完成第二次 hello 握手')
    await waitUntil(() => helloErrors.length === 0 && client.connected, '重连后保持连接')

    assert.equal(hellos.length, 2, '断线一次应重连一次、握手两次')
    assert.equal(helloResults.length, 2)
    assert.ok(helloResults.every((frame) => frame.ok === true))
    assert.equal(helloErrors.length, 0)
    assert.equal(disconnects.length, 1)
    assert.equal(disconnects[0]?.willReconnect, true)
    assert.equal(disconnects[0]?.attempt, 1)
    assert.deepEqual(reconnectPlans, [{ attempt: 1, delayMs: 20 }], '首次重连延迟应为 base（20ms）')
    assert.equal(client.reconnectAttempts, 0, '连上后重连计数应归零')
    assert.equal(client.connected, true)
  } finally {
    client.close()
    await server.close()
    removeDir(dir)
  }
})
