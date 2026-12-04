import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import { FakeDriver, TOKEN, cliCall, setupHub, sleep, sqliteAvailable, waitUntil } from './support.mjs'

const hasSqlite = await sqliteAvailable()
const skip = hasSqlite ? false : 'node:sqlite 不可用（需要 Node ≥ 22.5；用 bash scripts/test-hub.sh 跑）'

test('服务端：agent.add / hello 鉴权 / ready / 自动订阅 / 投递 / 工具 / 线程 / 闸门 / 会议禁线程', { skip }, async (t) => {
  const env = await setupHub()
  t.after(() => env.cleanup())
  const { socketPath } = env

  // CLI token 校验
  await assert.rejects(cliCall(socketPath, 'wrong-token', 'status'), /token/i)

  // agent.add
  const addedA = await cliCall(socketPath, TOKEN, 'agent.add', { name: 'A', role: 'leader' })
  const addedB = await cliCall(socketPath, TOKEN, 'agent.add', { name: 'B', role: 'niuma' })
  assert.equal(addedA.agent.agentId, 'a_A')
  assert.match(addedA.token, /^[0-9a-f]{32}$/)
  assert.ok(fs.existsSync(addedA.agentDir))

  // hello 鉴权
  const bad = new FakeDriver({ socketPath, agentId: 'a_A', token: 'deadbeef' })
  await bad.connect()
  const badHello = await bad.hello({ token: 'deadbeef' })
  assert.equal(badHello.ok, false)
  assert.equal(badHello.error.code, 'UNAUTHORIZED')
  bad.close()

  // 正常连接 + ready
  const A = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token })
  const B = new FakeDriver({ socketPath, agentId: 'a_B', token: addedB.token })
  await A.connect()
  await B.connect()
  assert.equal((await A.hello()).ok, true)
  assert.equal((await B.hello()).ok, true)

  // 建工作房间（agent 已 ready，成员加进去应自动订阅）；线程只允许出现在工作房间
  const created = await cliCall(socketPath, TOKEN, 'room.create', { kind: 'work', title: '集成测试房间', members: ['A', 'B'] })
  assert.equal(created.room.id, 'r1')
  assert.equal(created.room.kind, 'work')
  assert.equal(created.room.memberCount, 3)
  assert.deepEqual(created.members.map((member) => member.displayName), ['boss', 'A', 'B'])

  assert.equal((await A.ready()).ok, true)
  assert.equal((await B.ready()).ok, true)
  const status = await cliCall(socketPath, TOKEN, 'status')
  const statusA = status.agents.find((agent) => agent.name === 'A')
  assert.equal(statusA.ready, true)
  assert.equal(statusA.subscribedRoomId, 'r1')
  assert.ok(status.database, 'status 应返回数据库统计')
  assert.equal(status.database.journalMode, 'wal', 'WAL 模式')
  assert.ok(status.database.messages >= 0)

  A.autoAckDelivers()
  B.autoAckDelivers()

  // boss 房间层发言（不 @ 人：房间层全员都收）
  const said = await cliCall(socketPath, TOKEN, 'say', { roomId: 'r1', text: '开个会', mentions: [] })
  assert.equal(said.message.seq, 1)
  const deliverA = await waitUntil(() => A.delivers[0], { label: 'A 收到房间层投递' })
  assert.match(deliverA.text, /\[房间 集成测试房间 · 工作\]/)
  assert.match(deliverA.text, /你是 A（leader）/)
  assert.match(deliverA.text, /#1 · \d{2}:\d{2} · boss/)
  assert.equal(deliverA.mode, 'followup')
  const deliverB = await waitUntil(() => B.delivers[0], { label: 'B 收到房间层投递' })
  assert.ok(deliverB.text.includes('开个会'))

  // A 被投递后水位追上 → room_say 通过
  const aRead = await A.toolCall('room_read', {})
  assert.equal(aRead.ok, true)
  assert.equal(aRead.result.latestSeq, 1)
  A.sendEvent('turn.started', { turn: 1 })
  const aSay = await A.toolCall('room_say', { text: '我是 A，收到。' })
  assert.equal(aSay.ok, true)
  assert.equal(aSay.result.message.seq, 2)
  A.sendEvent('turn.finished', { turn: 1, reason: 'completed' })

  // B 收到 A 的房间层消息
  await waitUntil(() => B.delivers.length >= 2, { label: 'B 收到 A 的回复' })

  // 线程：boss 在 #1 下开线程 @B（根消息没 @ 人 → followers 只有根作者 boss + 线内 @ 的 B）
  const aDeliverCountBefore = A.delivers.length
  const threadSaid = await cliCall(socketPath, TOKEN, 'say', {
    roomId: 'r1',
    text: '@B 你也说一句',
    mentions: ['B'],
    threadRootId: said.message.id,
  })
  assert.equal(threadSaid.message.threadRootId, said.message.id)
  assert.equal(threadSaid.message.seq, 1, '线程内独立编号')
  assert.deepEqual(threadSaid.thread.followerNames.sort(), ['B', 'boss'].sort(), '工作房间 followers = 根作者 + 线内 @')

  const deliverBThread = await waitUntil(() => B.delivers.find((frame) => /回复用 thread_say/.test(frame.text)), {
    label: 'B 收到线程投递',
  })
  assert.match(deliverBThread.text, new RegExp(`线程消息（根消息 ${said.message.id}，即房间层 #1；线程内第 1 至 1 条；线程最新 #1）`))
  assert.match(deliverBThread.text, new RegExp(`回复用 thread_say（rootMessageId="${said.message.id}"）`))
  assert.equal(A.delivers.some((frame) => /线程消息/.test(frame.text)), false, 'A 不是 follower，不收线程批次')

  // B 线程回复
  const bThreadRead = await B.toolCall('room_read', { rootMessageId: said.message.id })
  assert.equal(bThreadRead.ok, true)
  assert.equal(bThreadRead.result.scope, 'thread')
  B.sendEvent('turn.started', { turn: 2 })
  const bSay = await B.toolCall('thread_say', { rootMessageId: said.message.id, text: 'B 线程回复' })
  assert.equal(bSay.ok, true)
  assert.equal(bSay.result.message.threadRootId, said.message.id)
  assert.equal(bSay.result.message.seq, 2)
  B.sendEvent('turn.finished', { turn: 2, reason: 'completed' })
  await sleep(1_200)
  assert.equal(A.delivers.length, aDeliverCountBefore, 'A 不收线程回复（不是 follower）')

  // 闸门：boss 再发一条，B 没读就发言 → GATE_NOT_CAUGHT_UP
  const newRoomMsg = await cliCall(socketPath, TOKEN, 'say', { roomId: 'r1', text: '再补一句' })
  assert.equal(newRoomMsg.message.seq, 3)
  const gated = await B.toolCall('room_say', { text: '抢话' })
  assert.equal(gated.ok, false)
  assert.equal(gated.error.code, 'GATE_NOT_CAUGHT_UP')
  assert.match(gated.error.message, /room_read/)
  assert.equal(gated.error.retryable, false)

  // 未知工具 / 非成员房间
  const unknownTool = await A.toolCall('room_teleport', {})
  assert.equal(unknownTool.ok, false)
  assert.equal(unknownTool.error.code, 'UNKNOWN_TOOL')
  const unknownRoom = await A.toolCall('room_enter', { roomId: 'r99' })
  assert.equal(unknownRoom.ok, false)
  assert.equal(unknownRoom.error.code, 'UNKNOWN_ROOM')

  // room.log 结构：房间层 + 线程
  const log = await cliCall(socketPath, TOKEN, 'room.log', { roomId: 'r1' })
  assert.equal(log.messages.length, 3) // 房间层 #1 boss、#2 A、#3 boss；线程消息挂在 #1 下
  assert.equal(log.messages[0].seq, 1)
  assert.ok(log.messages[0].thread)
  assert.equal(log.messages[0].thread.messages.length, 2)
  assert.equal(log.messages[0].thread.messages[1].author, 'B')
  assert.equal(log.messages[0].thread.messages[1].threadRootId, said.message.id)

  // 会议房间禁止建线程：CLI 与 agent tool 两条路都应被结构化拒绝
  const meeting = await cliCall(socketPath, TOKEN, 'room.create', { kind: 'meeting', title: '会议房间', members: ['A'] })
  const meetingRoomId = meeting.room.id
  const meetingMsg = await cliCall(socketPath, TOKEN, 'say', { roomId: meetingRoomId, text: '会议里说一句' })
  await assert.rejects(
    cliCall(socketPath, TOKEN, 'say', { roomId: meetingRoomId, text: '开线程', threadRootId: meetingMsg.message.id }),
    (error) => {
      assert.equal(error.code, 'THREADS_NOT_ALLOWED')
      return true
    },
  )
  const meetingThreadViaTool = await A.toolCall('thread_say', { rootMessageId: meetingMsg.message.id, text: '开线程' })
  assert.equal(meetingThreadViaTool.ok, false)
  assert.equal(meetingThreadViaTool.error.code, 'THREADS_NOT_ALLOWED')
  assert.match(meetingThreadViaTool.error.message, /会议房间/)

  // events 审计：某时刻后 A 没有线程投递
  await sleep(1_500)
  const sinceMarker = Date.now()
  const bossAfter = await cliCall(socketPath, TOKEN, 'say', { roomId: meetingRoomId, text: '@A 最后一句', mentions: ['A'] })
  const deliverAAfter = await waitUntil(() => A.delivers.find((frame) => frame.text.includes('最后一句')), { label: 'A 收到最后一句' })
  assert.ok(deliverAAfter)
  const eventsForA = await cliCall(socketPath, TOKEN, 'events.list', { agent: 'A', type: 'deliver', since: sinceMarker })
  assert.ok(eventsForA.events.length > 0, '标记之后 A 收到会议房间投递')
  assert.equal(
    eventsForA.events.filter((event) => event.data?.scope === 'thread').length,
    0,
    '标记之后 A 没有收到任何线程批次',
  )

  // 断线清理
  A.close()
  await waitUntil(
    async () => {
      const statusNow = await cliCall(socketPath, TOKEN, 'status')
      return statusNow.agents.find((agent) => agent.name === 'A').connected === false
    },
    { label: 'A 断线后 connected=false' },
  )

  // 关闭房间：后续写入被拒
  const closed = await cliCall(socketPath, TOKEN, 'room.close', { roomId: 'r1' })
  assert.equal(closed.room.status, 'closed')
  await assert.rejects(cliCall(socketPath, TOKEN, 'say', { roomId: 'r1', text: '关门后' }), /关闭/)
  assert.ok(bossAfter.message.seq >= 1)
})

test('服务端：投递失败不推进水位，agent 重连后补投（SQLite 水位一致）', { skip }, async (t) => {
  const env = await setupHub()
  t.after(() => env.cleanup())
  const { socketPath } = env

  const addedA = await cliCall(socketPath, TOKEN, 'agent.add', { name: 'A', role: 'leader' })
  const A = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token })
  await A.connect()
  await A.hello()
  await cliCall(socketPath, TOKEN, 'room.create', { kind: 'meeting', title: '断线测试', members: ['A'] })
  await A.ready()

  // 不回 deliver_result → 投递超时/失败，水位不动
  await cliCall(socketPath, TOKEN, 'say', { roomId: 'r1', text: '@A 你收到了吗', mentions: ['A'] })
  await waitUntil(() => A.delivers.length >= 1, { label: 'A 第一次收到投递' })
  const delivered = A.delivers[0]
  A.close()
  await sleep(300)

  // 重连：hub 用持久化水位（还是 0）继续补投
  const B2 = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token })
  B2.autoAckDelivers()
  await B2.connect()
  await B2.hello()
  await B2.ready()
  const redelivered = await waitUntil(() => B2.delivers[0], { timeoutMs: 10_000, label: '重连后补投' })
  assert.equal(redelivered.text, delivered.text)
  const read = await B2.toolCall('room_read', {})
  assert.equal(read.ok, true)
  assert.equal(read.result.yourSeq, 1, '投递成功后水位推进到 1')

  // 水位落库：重启后 read.yourSeq 仍是 1
  const status = await cliCall(socketPath, TOKEN, 'status')
  assert.equal(status.agents.find((agent) => agent.name === 'A').watermark.seq, 1, 'status 暴露持久化水位')
})

test('服务端：订阅时未读>0 → 追平唤醒（steer）→ 读平转 pushing；room.add-member / agent.token / agent.remove', { skip }, async (t) => {
  const env = await setupHub()
  t.after(() => env.cleanup())
  const { socketPath, hub } = env

  const addedA = await cliCall(socketPath, TOKEN, 'agent.add', { name: 'A', role: 'leader' })

  // 房间先建好、boss 先说话（A 是成员但还没 ready → 不会订阅，积压 3 条）
  const created = await cliCall(socketPath, TOKEN, 'room.create', { kind: 'meeting', title: '积压房间', members: ['A'] })
  const roomId = created.room.id
  await cliCall(socketPath, TOKEN, 'say', { roomId, text: '积压 1' })
  await cliCall(socketPath, TOKEN, 'say', { roomId, text: '积压 2' })
  await cliCall(socketPath, TOKEN, 'say', { roomId, text: '积压 3' })

  // A ready → 自动订阅进入 catchingUp，并收到一条 steer 系统提示（不是房间消息）
  const A = new FakeDriver({ socketPath, agentId: 'a_A', token: addedA.token })
  A.autoAckDelivers()
  await A.connect()
  await A.hello()
  await A.ready()

  const wake = await waitUntil(() => A.delivers.find((frame) => frame.mode === 'steer' && frame.text.includes('【系统提示·追平】')), {
    label: '订阅时的追平唤醒 deliver',
  })
  assert.match(wake.text, /有 3 条未读/)
  assert.match(wake.text, /room_read/)

  let status = await cliCall(socketPath, TOKEN, 'status')
  let agentStatus = status.agents.find((agent) => agent.name === 'A')
  assert.equal(agentStatus.catchUpWakes, 1, '唤醒次数记在 agent 上')
  assert.equal(agentStatus.unread, 3)
  assert.equal(
    status.connectors.find((connector) => connector.agentId === 'a_A' && connector.roomId === roomId).state,
    'catchingUp',
    '唤醒不等于投递房间消息：connector 仍是 catchingUp',
  )

  // 唤醒后 agent 自己 room_read 追平 → 连接器转 pushing、未读归零
  let read
  let guard = 0
  do {
    read = await A.toolCall('room_read', {})
    guard += 1
  } while (read.result?.hasMore && guard < 10)
  assert.equal(read.ok, true)
  assert.equal(read.result.yourSeq, 3)
  await waitUntil(
    async () => {
      const current = await cliCall(socketPath, TOKEN, 'status')
      return current.connectors.find((connector) => connector.agentId === 'a_A' && connector.roomId === roomId)?.state === 'pushing'
    },
    { label: '读平后转 pushing' },
  )

  // 追平之后新消息正常走 connector 投递
  await cliCall(socketPath, TOKEN, 'say', { roomId, text: '唤醒后的新消息' })
  const normal = await waitUntil(() => A.delivers.find((frame) => frame.text.includes('唤醒后的新消息')), { label: '读平后正常投递' })
  assert.equal(normal.mode, 'followup')

  // room.add-member：把 A 中途加进「已有积压」的房间，同样由订阅语义唤醒
  const another = await cliCall(socketPath, TOKEN, 'room.create', { kind: 'meeting', title: '中途加入房间', members: [] })
  const room2 = another.room.id
  await cliCall(socketPath, TOKEN, 'say', { roomId: room2, text: '中途积压 1' })
  await cliCall(socketPath, TOKEN, 'say', { roomId: room2, text: '中途积压 2' })
  const addMember = await cliCall(socketPath, TOKEN, 'room.add-member', { roomId: room2, ref: 'A' })
  assert.equal(addMember.ok, true)
  assert.equal(addMember.member.displayName, 'A')
  const wake2 = await waitUntil(() => A.delivers.find((frame) => frame.text.includes('中途加入房间')), { label: 'room.add-member 触发的追平唤醒' })
  assert.match(wake2.text, /有 2 条未读/)
  guard = 0
  do {
    read = await A.toolCall('room_read', {})
    guard += 1
  } while (read.result?.hasMore && guard < 10)
  const said = await A.toolCall('room_say', { text: '已读完' })
  assert.equal(said.ok, true, '读平后 room_say 通过闸门')

  // agent.token 返回该 agent 自己的 token（不是 hub CLI token）
  const credentials = await cliCall(socketPath, TOKEN, 'agent.token', { ref: 'A' })
  assert.equal(credentials.token, addedA.token)
  assert.notEqual(credentials.token, TOKEN)
  assert.equal(credentials.agentId, 'a_A')

  // agent.remove：内存 + SQLite 一起删，DB 里不能留幽灵行
  const removed = await cliCall(socketPath, TOKEN, 'agent.remove', { ref: 'A', killHost: false })
  assert.equal(removed.removed, true)
  assert.equal(removed.dbRemoved, true)
  assert.equal((await cliCall(socketPath, TOKEN, 'agent.list')).agents.length, 0)
  assert.equal(hub.store.getAgent('a_A'), null, 'DB 行已删除')
})
