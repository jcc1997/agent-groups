import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { Hub } from '../server.mjs'
import {
  FakeDriver,
  TOKEN,
  cliCall,
  sleep,
  spawnHubProcess,
  sqliteAvailable,
  waitUntil,
} from './support.mjs'

const hasSqlite = await sqliteAvailable()
const skip = hasSqlite ? false : 'node:sqlite 不可用（需要 Node ≥ 22.5；用 bash scripts/test-hub.sh 跑）'

async function startInProcessHub(homeDir) {
  const socketPath = path.join(homeDir, 'hub.sock')
  const hub = new Hub({ homeDir, socketPath, token: TOKEN, tickMs: 10, deliveryTimeoutMs: 800 })
  await hub.start()
  return hub
}

test('进程内重启（优雅关闭）：房间/消息/线程/水位/agent 注册全部恢复，且能继续投递', { skip }, async (t) => {
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-hub-restart-'))
  const socketPath = path.join(homeDir, 'hub.sock')
  let hub = await startInProcessHub(homeDir)
  t.after(async () => {
    try {
      await hub.stop({ reason: 'test-cleanup' })
    } catch {
      /* already stopped */
    }
    fs.rmSync(homeDir, { recursive: true, force: true })
  })

  // ---- 造数据：房间 + 房间层往返 + 线程 ----
  const addedA = await cliCall(socketPath, TOKEN, 'agent.add', { name: 'A', role: 'leader' })
  const A = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token })
  A.autoAckDelivers()
  await A.connect()
  await A.hello()

  const created = await cliCall(socketPath, TOKEN, 'room.create', { kind: 'work', title: '重启测试房间', members: ['A'] })
  const roomId = created.room.id
  await A.ready()

  const root = await cliCall(socketPath, TOKEN, 'say', { roomId, text: '重启前的第一句' })
  await waitUntil(() => A.delivers[0], { label: '首轮投递' })
  const read = await A.toolCall('room_read', {})
  assert.equal(read.ok, true)
  const reply = await A.toolCall('room_say', { text: '重启前回复' })
  assert.equal(reply.ok, true)

  const thread = await cliCall(socketPath, TOKEN, 'say', {
    roomId,
    text: '线程里说一句',
    mentions: ['A'],
    threadRootId: root.message.id,
  })
  assert.equal(thread.ok, true)
  await waitUntil(() => A.delivers.find((frame) => /回复用 thread_say/.test(frame.text)), { label: '线程投递' })
  const threadRead = await A.toolCall('room_read', { rootMessageId: root.message.id })
  assert.equal(threadRead.ok, true)
  const threadReply = await A.toolCall('thread_say', { rootMessageId: root.message.id, text: '线程回复' })
  assert.equal(threadReply.ok, true)
  A.sendEvent('turn.finished', { turn: 1, reason: 'completed' })
  await sleep(400)

  const beforeLog = await cliCall(socketPath, TOKEN, 'room.log', { roomId })
  const beforeStatus = await cliCall(socketPath, TOKEN, 'status')
  const beforeAgent = beforeStatus.agents.find((agent) => agent.name === 'A')
  const beforeWatermark = beforeAgent.watermark
  assert.ok(beforeStatus.database.messages > 0)

  // ---- 优雅停止 + 重启：数据必须原样恢复 ----
  await hub.stop({ reason: 'test-restart' })
  hub = await startInProcessHub(homeDir)

  const afterStatus = await cliCall(socketPath, TOKEN, 'status')
  const afterLog = await cliCall(socketPath, TOKEN, 'room.log', { roomId })
  assert.deepEqual(afterLog, beforeLog, '房间/消息/线程/seq 完全一致')
  assert.equal(afterStatus.database.rooms, beforeStatus.database.rooms)
  assert.equal(afterStatus.database.members, beforeStatus.database.members)
  assert.equal(afterStatus.database.messages, beforeStatus.database.messages)
  assert.equal(afterStatus.database.agents, beforeStatus.database.agents)

  const restoredAgent = afterStatus.agents.find((agent) => agent.name === 'A')
  assert.equal(restoredAgent.agentId, addedA.agent.agentId, 'agent 注册恢复')
  assert.equal(restoredAgent.sessionId, beforeAgent.sessionId, 'sessionId 持久化')
  assert.deepEqual(restoredAgent.watermark, beforeWatermark, '水位恢复')

  // ---- driver 重连 → 订阅恢复 → 继续投递 ----
  const A2 = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token, sessionId: beforeAgent.sessionId })
  A2.autoAckDelivers()
  await A2.connect()
  assert.equal((await A2.hello()).ok, true, '重启后 hello 用持久化 token 通过')
  assert.equal((await A2.ready()).ok, true)
  await waitUntil(
    async () => {
      const status = await cliCall(socketPath, TOKEN, 'status')
      const agent = status.agents.find((item) => item.name === 'A')
      return agent && agent.ready && agent.subscribedRoomId === roomId ? agent : null
    },
    { label: '重连后订阅恢复' },
  )

  const nextMessage = await cliCall(socketPath, TOKEN, 'say', { roomId, text: '重启后的新消息', mentions: ['A'] })
  assert.equal(nextMessage.message.seq, beforeLog.messages.length + 1, 'seq 从重启前续上')
  const redelivered = await waitUntil(() => A2.delivers.find((frame) => frame.text.includes('重启后的新消息')), {
    label: '重启后继续投递',
  })
  assert.ok(redelivered)
})

test('SIGKILL 重启：已确认的消息不丢（WAL），agent 重连后继续投递', { skip }, async (t) => {
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-hub-crash-'))
  let child = null
  t.after(async () => {
    try {
      if (child) await child.stop()
    } catch {
      /* ignore */
    }
    fs.rmSync(homeDir, { recursive: true, force: true })
  })

  // ---- 起子进程 hub，造一条已确认的往返 ----
  child = await spawnHubProcess({ homeDir })
  const addedA = await cliCall(child.socketPath, child.token, 'agent.add', { name: 'A', role: 'leader' })
  const A = new FakeDriver({ socketPath: child.socketPath, agentId: 'a_A', token: addedA.token })
  A.autoAckDelivers()
  await A.connect()
  await A.hello()
  const created = await cliCall(child.socketPath, child.token, 'room.create', { kind: 'work', title: '崩溃测试', members: ['A'] })
  const roomId = created.room.id
  await A.ready()

  await cliCall(child.socketPath, child.token, 'say', { roomId, text: '崩溃前的消息', mentions: ['A'] })
  await waitUntil(() => A.delivers[0], { label: '崩溃前投递' })
  const read = await A.toolCall('room_read', {})
  assert.equal(read.ok, true)
  const reply = await A.toolCall('room_say', { text: '崩溃前回复' })
  assert.equal(reply.ok, true)
  await sleep(300)

  const beforeLog = await cliCall(child.socketPath, child.token, 'room.log', { roomId })
  const beforeStatus = await cliCall(child.socketPath, child.token, 'status')
  assert.ok(fs.existsSync(path.join(homeDir, 'hub.db')), 'hub.db 已落盘')

  // ---- SIGKILL 之后重启：数据必须还在 ----
  await child.kill()
  child = null
  assert.ok(fs.existsSync(path.join(homeDir, 'hub.db')))

  const revived = await spawnHubProcess({ homeDir })
  child = revived
  const afterLog = await cliCall(revived.socketPath, revived.token, 'room.log', { roomId })
  assert.deepEqual(afterLog, beforeLog, 'SIGKILL 后房间/消息/线程原样恢复')
  const afterStatus = await cliCall(revived.socketPath, revived.token, 'status')
  assert.equal(afterStatus.database.messages, beforeStatus.database.messages, '消息条数一致')
  assert.equal(afterStatus.database.agents, 1, 'agent 注册持久化')

  // ---- driver 重连 → 继续投递 ----
  const A2 = new FakeDriver({ socketPath: revived.socketPath, agentId: 'a_A', token: addedA.token })
  A2.autoAckDelivers()
  await A2.connect()
  assert.equal((await A2.hello()).ok, true)
  assert.equal((await A2.ready()).ok, true)
  await waitUntil(
    async () => {
      const status = await cliCall(revived.socketPath, revived.token, 'status')
      const agent = status.agents.find((item) => item.name === 'A')
      return agent && agent.ready && agent.subscribedRoomId === roomId ? agent : null
    },
    { label: 'SIGKILL 重启后订阅恢复' },
  )

  const nextMessage = await cliCall(revived.socketPath, revived.token, 'say', { roomId, text: '崩溃重启后的消息', mentions: ['A'] })
  assert.equal(nextMessage.message.seq, beforeLog.messages.length + 1, 'seq 续上')
  const redelivered = await waitUntil(
    () => A2.delivers.find((frame) => frame.text.includes('崩溃重启后的消息')),
    { label: 'SIGKILL 重启后继续投递' },
  )
  assert.ok(redelivered)
})

test('删除 agent 后重启不复活（内存 + SQLite 都删，无幽灵 agent）', { skip }, async (t) => {
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-hub-remove-'))
  const socketPath = path.join(homeDir, 'hub.sock')
  let hub = await startInProcessHub(homeDir)
  t.after(async () => {
    try {
      await hub.stop({ reason: 'test-cleanup' })
    } catch {
      /* already stopped */
    }
    fs.rmSync(homeDir, { recursive: true, force: true })
  })

  await cliCall(socketPath, TOKEN, 'agent.add', { name: 'A', role: 'leader' })
  await cliCall(socketPath, TOKEN, 'agent.add', { name: 'B', role: 'niuma' })
  assert.equal((await cliCall(socketPath, TOKEN, 'agent.list')).agents.length, 2)

  const removed = await cliCall(socketPath, TOKEN, 'agent.remove', { ref: 'A', killHost: false })
  assert.equal(removed.removed, true)
  assert.equal(removed.dbRemoved, true)
  assert.equal((await cliCall(socketPath, TOKEN, 'agent.list')).agents.length, 1)

  // 重启：已经删除的 agent 不能从 DB 复活
  await hub.stop({ reason: 'test-remove-restart' })
  hub = await startInProcessHub(homeDir)
  const afterList = await cliCall(socketPath, TOKEN, 'agent.list')
  assert.deepEqual(afterList.agents.map((agent) => agent.name), ['B'], '幽灵 agent 不复活')
  const afterStatus = await cliCall(socketPath, TOKEN, 'status')
  assert.equal(afterStatus.database.agents, 1, 'DB 里只剩 1 个 agent')
})
