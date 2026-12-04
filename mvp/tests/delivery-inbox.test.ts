// delivery / inbox 骨架自测：接口形状 + 基本入队语义（M1 只做骨架，不做窗口与投递）。
// 运行：bash scripts/run-node.sh --test tests/delivery-inbox.test.ts
import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { openStore } from '../platform/store.ts'
import { createRooms, roomScope, type Rooms } from '../modules/rooms/index.ts'
import { createDelivery, type Delivery } from '../modules/delivery/index.ts'
import { createInbox, type Inbox } from '../modules/inbox/index.ts'
import type { Member, Message } from '../platform/contracts.ts'

interface Setup {
  rooms: Rooms
  delivery: Delivery
  inbox: Inbox
}

function setup(t: TestContext, mode?: 'steer' | 'followup'): Setup {
  const store = openStore(':memory:')
  const now = (): string => new Date().toISOString()
  const rooms = createRooms(store, { now })
  const delivery = createDelivery({ rooms, now, mode })
  const inbox = createInbox(store, { now })
  t.after(() => store.close())
  return { rooms, delivery, inbox }
}

function seedWorkRoom(rooms: Rooms): { roomId: string; leader: Member; niuma: Member } {
  const room = rooms.createRoom({ kind: 'work', title: '办公室' })
  assert.equal(room.ok, true)
  if (!room.ok) throw new Error(room.message)
  const leader = rooms.addMember(room.room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' })
  const niuma = rooms.addMember(room.room.id, { role: 'niuma', displayName: 'Niuma', agentId: 'ag_niuma' })
  assert.equal(leader.ok, true)
  assert.equal(niuma.ok, true)
  if (!leader.ok || !niuma.ok) throw new Error('seed failed')
  return { roomId: room.room.id, leader: leader.member, niuma: niuma.member }
}

function say(rooms: Rooms, roomId: string, authorId: string, text: string): Message {
  const result = rooms.say({ roomId, authorId, text })
  assert.equal(result.ok, true, result.ok ? '' : result.message)
  if (!result.ok) throw new Error(result.message)
  return result.message
}

test('delivery notify 入队、flush 取批次并清空', (t) => {
  const { rooms, delivery } = setup(t)
  const { roomId, leader, niuma } = seedWorkRoom(rooms)

  const first = say(rooms, roomId, leader.id, '派活一')
  delivery.notify(roomId, first)
  assert.equal(delivery.pendingCount(), 1)

  const batches = delivery.flush()
  assert.equal(batches.length, 1)
  const batch = batches[0]
  assert.ok(batch)
  assert.equal(batch.agentId, 'ag_niuma')
  assert.equal(batch.memberId, niuma.id)
  assert.equal(batch.roomId, roomId)
  assert.equal(batch.threadRootId, undefined)
  assert.deepEqual(batch.messageIds, [first.id])
  assert.equal(batch.mode, 'followup')
  assert.equal(delivery.pendingCount(), 0)
  assert.deepEqual(delivery.flush(), [])

  // 同一成员、同一时间线的多条消息合并成一批。
  const second = say(rooms, roomId, leader.id, '派活二')
  delivery.notify(roomId, first)
  delivery.notify(roomId, second)
  const merged = delivery.flush()
  assert.equal(merged.length, 1)
  assert.deepEqual(merged[0]?.messageIds, [first.id, second.id])

  // boss 没有 agentId，不产生批次；boss 发言只通知 leader。
  const meeting = rooms.createRoom({ kind: 'meeting', title: '会' })
  assert.equal(meeting.ok, true)
  if (!meeting.ok) throw new Error(meeting.message)
  const boss = rooms.addMember(meeting.room.id, { role: 'boss', displayName: '老板' })
  const leader2 = rooms.addMember(meeting.room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' })
  assert.equal(boss.ok && leader2.ok, true)
  if (!boss.ok || !leader2.ok) throw new Error('seed meeting failed')
  const bossMessage = say(rooms, meeting.room.id, boss.member.id, '开会')

  delivery.notify(meeting.room.id, bossMessage)
  const bossBatches = delivery.flush()
  assert.equal(bossBatches.length, 1)
  assert.equal(bossBatches[0]?.agentId, 'ag_leader')
  assert.notEqual(bossBatches[0]?.agentId, 'boss')
})

test('delivery 支持固定 steer 模式与非法消息拒绝', (t) => {
  const { rooms, delivery } = setup(t, 'steer')
  const { roomId, leader } = seedWorkRoom(rooms)
  const message = say(rooms, roomId, leader.id, '插一句')

  delivery.notify(roomId, message)
  const batch = delivery.flush()[0]
  assert.equal(batch?.mode, 'steer')

  assert.throws(() => delivery.notify(roomId, { ...message, roomId: 'room_wrong' }), /不属于房间/)
  assert.throws(() => delivery.notify(roomId, { ...message, id: '' }), /已落库的消息/)
})

test('inbox notice 入队 / 查询 / 不占房间 seq', (t) => {
  const { rooms, inbox } = setup(t)
  const { roomId, leader } = seedWorkRoom(rooms)
  say(rooms, roomId, leader.id, '房间消息')
  const latestBefore = rooms.latestSeq(roomScope(roomId))

  const a = inbox.push({ agentId: 'ag_niuma', kind: 'room.mentioned', payload: { roomId, level: 'high' } })
  const b = inbox.push({ agentId: 'ag_niuma', kind: 'task.assigned', payload: { taskId: 'task_1' } })
  const c = inbox.push({ agentId: 'ag_leader', kind: 'room.invited' })

  assert.equal(a.status, 'pending')
  assert.equal(JSON.parse(a.payload).level, 'high')
  assert.equal(c.payload, '{}')
  assert.equal(inbox.count({ agentId: 'ag_niuma' }), 2)
  assert.equal(inbox.count({ agentId: 'ag_niuma', status: 'pending' }), 2)
  assert.equal(inbox.count(), 3)

  assert.deepEqual(
    inbox.list({ agentId: 'ag_niuma' }).map((notice) => notice.id),
    [a.id, b.id],
  )
  assert.deepEqual(
    inbox.list({ agentId: 'ag_niuma', kind: 'task.assigned' }).map((notice) => notice.id),
    [b.id],
  )
  assert.equal(inbox.get(a.id)?.kind, 'room.mentioned')
  assert.equal(inbox.get('ntc_missing'), null)
  assert.equal(inbox.list({ agentId: 'ag_niuma', limit: 1 }).length, 1)

  // notice 独立通道：不占房间 seq、不影响水位。
  assert.equal(rooms.latestSeq(roomScope(roomId)), latestBefore)
  assert.equal(rooms.getCursor(roomScope(roomId), leader.id), latestBefore)

  assert.throws(() => inbox.push({ agentId: '', kind: 'x' }), /agentId/)
  assert.throws(() => inbox.push({ agentId: 'ag_niuma', kind: 'x', payload: '{bad json' }), /合法 JSON/)
})
