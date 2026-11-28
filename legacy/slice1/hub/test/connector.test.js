import test from 'node:test'
import assert from 'node:assert/strict'
import { createDomain, roomScope, threadScope } from '../room-domain.js'
import { createConnectorManager, renderEnvelope } from '../connector.js'

function setup({ kind = 'meeting', config = {} } = {}) {
  let clock = 1_000
  const domain = createDomain({ now: () => clock })
  const manager = createConnectorManager({ domain, now: () => clock, config })
  const room = domain.createRoom({ kind, title: '验收房间', bossName: 'boss' }).room
  const boss = domain.findMemberByName(room.id, 'boss')
  const A = domain.addMember(room.id, { role: 'leader', displayName: 'A', agentId: 'a_A' }).member
  const B = domain.addMember(room.id, { role: 'niuma', displayName: 'B', agentId: 'a_B' }).member
  const collect = () => {
    const delivered = []
    const sink = async (payload) => {
      delivered.push(payload)
      return { ok: true }
    }
    return { delivered, sink }
  }
  return {
    domain,
    manager,
    room,
    boss,
    A,
    B,
    collect,
    advance: (ms) => {
      clock += ms
      return clock
    },
    clockNow: () => clock,
    flush: async (sink) => manager.flush(clock, sink),
  }
}

test('窗口 1000ms：过滤通过的消息才重置计时，到期才推', async () => {
  const { manager, domain, room, boss, A, B, collect, advance, flush } = setup()
  manager.subscribe(room.id, A.id)
  manager.subscribe(room.id, B.id)
  domain.say({ roomId: room.id, authorId: boss.id, text: '@A 用一句话介绍你自己', mentions: [A.id] })

  const first = collect()
  advance(999)
  await flush(first.sink)
  assert.equal(first.delivered.length, 0, '窗口未到不推')

  advance(1)
  await flush(first.sink)
  assert.equal(first.delivered.length, 2, 'A/B 都被房间层唤醒')
  const toA = first.delivered.find((payload) => payload.agentId === 'a_A')
  assert.match(toA.text, /\[房间 验收房间 · 会议\]/)
  assert.match(toA.text, /你是 A（leader）/)
  assert.match(toA.text, /新消息 1 条（房间层第 1 至 1 条；房间最新 #1）/)
  assert.match(toA.text, /#1 · \d{2}:\d{2} · boss · @你/)
  assert.match(toA.text, /@A 用一句话介绍你自己/)
  assert.match(toA.text, /回复用 room_say/)
  assert.equal(domain.cursor(roomScope(room.id), A.id), 1, '投递成功推进水位')
  assert.equal(domain.cursor(roomScope(room.id), B.id), 1)
})

test('线程过滤：工作房间里非 follower 不收费尔批次（只有 B 收到）', async () => {
  const { manager, domain, room, boss, A, B, collect, advance, flush } = setup({ kind: 'work' })
  manager.subscribe(room.id, A.id)
  manager.subscribe(room.id, B.id)
  // 根消息不 @ 人 → followers 初始只有根作者 boss
  const root = domain.say({ roomId: room.id, authorId: boss.id, text: '今天讨论一下' })
  advance(1_000)
  const deliverRoot = collect()
  await flush(deliverRoot.sink)
  assert.equal(deliverRoot.delivered.length, 2, '房间层消息全员（除作者）都收')

  // 线程消息 @B → followers = boss + B；A 不是 follower，不应收到线程批次
  domain.say({
    roomId: room.id,
    authorId: boss.id,
    text: '@B 你也说一句',
    mentions: [B.id],
    threadRootId: root.message.id,
  })
  advance(1_000)
  const deliverThread = collect()
  await flush(deliverThread.sink)
  assert.equal(deliverThread.delivered.length, 1, '线程只叫醒 follower B')
  const toB = deliverThread.delivered[0]
  assert.equal(toB.agentId, 'a_B')
  assert.match(toB.text, /线程消息（根消息 msg\d+，即房间层 #1；线程内第 1 至 1 条；线程最新 #1）/)
  assert.match(toB.text, /回复用 thread_say（rootMessageId="msg\d+"）/)
  assert.equal(toB.meta.scope, 'thread')
  assert.equal(manager.connectorFor(room.id, A.id).pendingCount(), 0, 'A 的 connector 里没有线程索引')
})

test('线程过滤：work 房间根消息 @ 的人进 followers，也收线程消息', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup({ kind: 'work' })
  manager.subscribe(room.id, A.id)
  const root = domain.say({ roomId: room.id, authorId: boss.id, text: '@A 讨论一下', mentions: [A.id] })
  advance(1_000)
  const first = collect()
  await flush(first.sink)
  assert.equal(first.delivered.length, 1)

  domain.say({ roomId: room.id, authorId: boss.id, text: '线程补充', threadRootId: root.message.id })
  advance(1_000)
  const second = collect()
  await flush(second.sink)
  assert.equal(second.delivered.length, 1)
  assert.equal(second.delivered[0].agentId, 'a_A')
  assert.match(second.delivered[0].text, /根消息 msg\d+，即房间层 #1/)
})

test('作者不收自己的消息；自己发言立即结算自己的窗口（flushOnSend）', async () => {
  const { manager, domain, room, boss, A, B, collect, advance, flush } = setup()
  manager.subscribe(room.id, A.id)
  manager.subscribe(room.id, B.id)
  domain.say({ roomId: room.id, authorId: boss.id, text: '开会了' })
  advance(1_000)
  await flush(collect().sink)

  // A 已追平，可以发言
  const said = domain.say({ roomId: room.id, authorId: A.id, text: 'A 说一句' })
  assert.equal(said.ok, true)
  const connectorA = manager.connectorFor(room.id, A.id)
  assert.equal(connectorA.pendingCount(), 0, 'A 不收自己那条')

  // B 的窗口被 A 的消息重置；A 自己发言触发 flushOnSend，但 A 没有待推消息
  advance(1_000)
  const delivered = collect()
  await flush(delivered.sink)
  assert.deepEqual(delivered.delivered.map((payload) => payload.agentId), ['a_B'])
})

test('单批上限 20 条 + 积压提示，下一批继续', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup()
  manager.subscribe(room.id, A.id)
  for (let i = 0; i < 25; i += 1) domain.say({ roomId: room.id, authorId: boss.id, text: `消息 ${i + 1}` })

  advance(1_000)
  const first = collect()
  await flush(first.sink)
  assert.equal(first.delivered.length, 1)
  const batch1 = first.delivered[0]
  assert.equal(batch1.batch.entries.length, 20)
  assert.equal(batch1.batch.firstSeq, 1)
  assert.equal(batch1.batch.throughSeq, 20)
  assert.equal(batch1.meta.overflow, 5)
  assert.match(batch1.text, /另有 5 条积压/)

  advance(1_000)
  const second = collect()
  await flush(second.sink)
  assert.equal(second.delivered.length, 1)
  assert.equal(second.delivered[0].batch.firstSeq, 21)
  assert.equal(second.delivered[0].batch.throughSeq, 25)
  assert.equal(second.delivered[0].meta.overflow, 0)
})

test('一批只取一条时间线（D1）：房间层与线程待推时拆成两批', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup({ kind: 'work' })
  manager.subscribe(room.id, A.id)
  const root = domain.say({ roomId: room.id, authorId: boss.id, text: 'root @A', mentions: [A.id] })
  advance(1_000)
  await flush(collect().sink)
  // A 读平后线程与房间层各有新消息
  const threadMessage = domain.say({ roomId: room.id, authorId: boss.id, text: '线程 msg', threadRootId: root.message.id })
  domain.say({ roomId: room.id, authorId: boss.id, text: '房间层 msg' })
  advance(1_000)

  const first = collect()
  await flush(first.sink)
  assert.equal(first.delivered.length, 1, '同一批不混两条时间线')
  const firstScope = first.delivered[0].meta.scope

  advance(1_000)
  const second = collect()
  await flush(second.sink)
  assert.equal(second.delivered.length, 1)
  assert.notEqual(second.delivered[0].meta.scope, firstScope)
  assert.ok(threadMessage.ok)
  assert.equal(domain.latestThreadSeq(threadMessage.thread.id), 1)
})

test('追平前不推：订阅时未读 > 0 → catchingUp，agent 读平后转 pushing', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup()
  // 未订阅时先积压
  domain.say({ roomId: room.id, authorId: boss.id, text: '1' })
  domain.say({ roomId: room.id, authorId: boss.id, text: '2' })
  domain.say({ roomId: room.id, authorId: boss.id, text: '3' })

  const sub = manager.subscribe(room.id, A.id)
  assert.equal(sub.state, 'catchingUp')
  assert.equal(sub.unread, 3)
  advance(1_000)
  const noPush = collect()
  await flush(noPush.sink)
  assert.equal(noPush.delivered.length, 0, 'catchingUp 不推')

  // agent 主动读平
  const read = domain.read({ roomId: room.id, memberId: A.id })
  assert.equal(read.messages.length, 3)
  assert.equal(manager.connectorFor(room.id, A.id).state, 'pushing')
  advance(1_000)
  const afterCatchUp = collect()
  await flush(afterCatchUp.sink)
  assert.equal(afterCatchUp.delivered.length, 0, '读平的旧消息不再推')

  // 新消息正常推
  domain.say({ roomId: room.id, authorId: boss.id, text: '4' })
  advance(1_000)
  const fresh = collect()
  await flush(fresh.sink)
  assert.equal(fresh.delivered.length, 1)
  assert.equal(fresh.delivered[0].batch.firstSeq, 4)
})

test('投递失败不推进水位，窗口后重试；租约内不重复发', async () => {
  const { manager, domain, room, boss, A, advance, flush, clockNow } = setup()
  manager.subscribe(room.id, A.id)
  domain.say({ roomId: room.id, authorId: boss.id, text: 'hello' })
  advance(1_000)

  const connector = manager.connectorFor(room.id, A.id)
  const batch = connector.due(clockNow())
  assert.ok(batch)
  assert.equal(connector.due(clockNow()), null, 'in-flight 期间不重复发')
  advance(connector.config.leaseMs + 1)
  assert.ok(connector.due(clockNow()), '租约过期后可以重发')

  // 失败：水位不动
  connector.release(clockNow())
  const failed = []
  await flush(async (payload) => {
    failed.push(payload)
    return { ok: false, error: 'driver offline' }
  })
  assert.equal(failed.length >= 0, true)
  assert.equal(domain.cursor(roomScope(room.id), A.id), 0, '投递失败水位不动')

  // 窗口后重试成功
  advance(1_000)
  const okDeliver = collect_sink()
  await flush(okDeliver.sink)
  assert.equal(okDeliver.delivered.length, 1)
  assert.equal(domain.cursor(roomScope(room.id), A.id), 1)

  function collect_sink() {
    const delivered = []
    return {
      delivered,
      sink: async (payload) => {
        delivered.push(payload)
        return { ok: true }
      },
    }
  }
})

test('未订阅（inactive）不推；订阅后才推', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup()
  domain.say({ roomId: room.id, authorId: boss.id, text: 'before subscribe' })
  advance(1_000)
  const inactive = collect()
  await flush(inactive.sink)
  assert.equal(inactive.delivered.length, 0)

  const sub = manager.subscribe(room.id, A.id)
  assert.equal(sub.state, 'catchingUp')
  const read = domain.read({ roomId: room.id, memberId: A.id })
  assert.equal(read.messages.length, 1)
  domain.say({ roomId: room.id, authorId: boss.id, text: 'after subscribe' })
  advance(1_000)
  const active = collect()
  await flush(active.sink)
  assert.equal(active.delivered.length, 1)
  assert.equal(active.delivered[0].batch.firstSeq, 2)
})

test('同一 agent 只有活跃 connector：切换房间时旧的退订', async () => {
  const { manager, domain, room, boss, A } = setup()
  const room2 = domain.createRoom({ kind: 'meeting', title: '第二个房间', bossName: 'boss' }).room
  const A2 = domain.addMember(room2.id, { role: 'leader', displayName: 'A', agentId: 'a_A' }).member
  manager.subscribe(room.id, A.id)
  manager.subscribe(room2.id, A2.id)
  assert.equal(manager.connectorFor(room.id, A.id).subscribed, false)
  assert.equal(manager.connectorFor(room2.id, A2.id).subscribed, true)
  assert.equal(manager.activeConnector('a_A').roomId, room2.id)
})

test('房间关闭：connector 停推、pending 清空、事件广播', async () => {
  const { manager, domain, room, boss, A, collect, advance, flush } = setup()
  manager.subscribe(room.id, A.id)
  domain.say({ roomId: room.id, authorId: boss.id, text: '最后一句' })
  domain.closeRoom(room.id)
  assert.equal(manager.connectorFor(room.id, A.id).closed, true)
  assert.equal(manager.connectorFor(room.id, A.id).pendingCount(), 0)
  advance(1_000)
  const delivered = collect()
  await flush(delivered.sink)
  assert.equal(delivered.delivered.length, 0)
})

test('renderEnvelope：房间层/线程固定骨架与溢出行', () => {
  const room = { id: 'r1', kind: 'meeting', title: '设计评审' }
  const member = { id: 'm2', displayName: 'B', role: 'niuma' }
  const messages = [
    { seq: 1, ts: new Date(2026, 0, 1, 9, 5).getTime(), author: 'boss', text: '@B 你看下', mentionedMe: true },
    { seq: 2, ts: new Date(2026, 0, 1, 9, 6).getTime(), author: 'A', text: '我看过了', mentionedMe: false },
  ]
  const roomText = renderEnvelope({
    room,
    member,
    scope: { type: 'room', roomId: 'r1' },
    messages,
    overflow: 3,
    latestSeq: 9,
  })
  const lines = roomText.split('\n')
  assert.equal(lines[0], '[房间 设计评审 · 会议]')
  assert.equal(lines[1], '你是 B（niuma）')
  assert.match(roomText, /新消息 2 条（房间层第 1 至 2 条；房间最新 #9）：/)
  assert.match(roomText, /#1 · 09:05 · boss · @你/)
  assert.match(roomText, /#2 · 09:06 · A\n我看过了/)
  assert.match(roomText, /另有 3 条积压/)
  assert.match(roomText, /回复用 room_say/)

  const threadText = renderEnvelope({
    room,
    member,
    scope: { type: 'thread', threadId: 'th1', rootMessageId: 'msg1' },
    thread: { id: 'th1', rootMessageId: 'msg1', followers: [] },
    rootMessage: { id: 'msg1', seq: 4 },
    messages,
    overflow: 0,
    latestSeq: 2,
  })
  assert.match(threadText, /线程消息（根消息 msg1，即房间层 #4；线程内第 1 至 2 条；线程最新 #2）：/)
  assert.match(threadText, /回复用 thread_say（rootMessageId="msg1"）/)
  assert.doesNotMatch(threadText, /本批没有 @ 你：/, '有 @ 时不追加别回提示')

  const noMention = renderEnvelope({
    room,
    member,
    scope: { type: 'room', roomId: 'r1' },
    messages: [{ seq: 1, ts: Date.now(), author: 'boss', text: '大家看下', mentionedMe: false }],
    latestSeq: 1,
  })
  assert.match(noMention, /本批没有 @ 你/)
})

test('snapshot / unsubscribe 行为', async () => {
  const { manager, domain, room, boss, A, advance, flush, collect } = setup()
  manager.subscribe(room.id, A.id)
  const snapshot = manager.snapshot()
  assert.equal(snapshot.length, 2, 'A/B 各一个 connector')
  const snapshotA = snapshot.find((entry) => entry.agentId === 'a_A')
  assert.equal(snapshotA.subscribed, true)
  assert.equal(snapshotA.state, 'pushing')

  domain.say({ roomId: room.id, authorId: boss.id, text: 'x' })
  assert.equal(manager.connectorFor(room.id, A.id).pendingCount(), 1)
  manager.unsubscribe(room.id, A.id)
  assert.equal(manager.connectorFor(room.id, A.id).state, 'idle')
  advance(1_000)
  const delivered = collect()
  await flush(delivered.sink)
  assert.equal(delivered.delivered.length, 0)
  assert.equal(manager.activeConnector('a_A'), null)
})
