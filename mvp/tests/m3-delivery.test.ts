// M3 订阅与通知模块层自测：订阅状态机、投递窗口与拆批、通知排序 / 合并 / 送达、通知不污染房间。
// 运行：bash scripts/run-node.sh --test tests/m3-delivery.test.ts
import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import { createRooms, roomScope, type Rooms } from '../modules/rooms/index.ts'
import { createDelivery, type Delivery } from '../modules/delivery/index.ts'
import { createInbox, type Inbox } from '../modules/inbox/index.ts'
import type { Id, Member, Message } from '../platform/contracts.ts'

interface Setup {
  store: Store
  rooms: Rooms
  delivery: Delivery
  inbox: Inbox
  clock: { ms: number }
}

function setup(t: TestContext): Setup {
  const store = openStore(':memory:')
  // 可控时钟：窗口测试需要把「现在」钉在 0 / 1000 这样的整数上。
  const clock = { ms: 0 }
  const now = (): string => new Date(clock.ms).toISOString()
  const rooms = createRooms(store, { now })
  const delivery = createDelivery({ rooms, store, now })
  const inbox = createInbox(store, { now })
  t.after(() => store.close())
  return { store, rooms, delivery, inbox, clock }
}

interface OfficeSeed {
  roomId: Id
  leader: Member
  niuma: Member
}

function seedOffice(rooms: Rooms): OfficeSeed {
  const room = rooms.createRoom({ kind: 'work', title: '办公室' })
  assert.equal(room.ok, true)
  if (!room.ok) throw new Error(room.message)
  const leader = rooms.addMember(room.room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' })
  const niuma = rooms.addMember(room.room.id, { role: 'niuma', displayName: 'Niuma', agentId: 'ag_niuma' })
  assert.equal(leader.ok, true)
  assert.equal(niuma.ok, true)
  if (!leader.ok || !niuma.ok) throw new Error('seed office failed')
  return { roomId: room.room.id, leader: leader.member, niuma: niuma.member }
}

interface MeetingSeed {
  roomId: Id
  boss: Member
  leader: Member
  niuma: Member
}

function seedMeeting(rooms: Rooms): MeetingSeed {
  const room = rooms.createRoom({ kind: 'meeting', title: '会议' })
  assert.equal(room.ok, true)
  if (!room.ok) throw new Error(room.message)
  const boss = rooms.addMember(room.room.id, { role: 'boss', displayName: '老板' })
  const leader = rooms.addMember(room.room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' })
  const niuma = rooms.addMember(room.room.id, { role: 'niuma', displayName: 'Niuma', agentId: 'ag_niuma' })
  assert.equal(boss.ok && leader.ok && niuma.ok, true)
  if (!boss.ok || !leader.ok || !niuma.ok) throw new Error('seed meeting failed')
  return { roomId: room.room.id, boss: boss.member, leader: leader.member, niuma: niuma.member }
}

function say(rooms: Rooms, roomId: Id, authorId: Id, text: string): Message {
  const result = rooms.say({ roomId, authorId, text })
  assert.equal(result.ok, true, result.ok ? '' : result.message)
  if (!result.ok) throw new Error(result.message)
  return result.message
}

test('订阅切换：办公室→会议 epoch+1、previous 正确，leave 切回', (t) => {
  const { store, rooms, delivery } = setup(t)
  const office = seedOffice(rooms)
  const meeting = seedMeeting(rooms)

  const officeSub = delivery.subscribe({
    agentId: 'ag_niuma',
    memberId: office.niuma.id,
    roomId: office.roomId,
  })
  assert.equal(officeSub.roomId, office.roomId)
  assert.equal(officeSub.memberId, office.niuma.id)
  assert.equal(officeSub.state, 'pushing')
  assert.equal(officeSub.previousRoomId, undefined)

  const meetingSub = delivery.subscribe({
    agentId: 'ag_niuma',
    memberId: meeting.niuma.id,
    roomId: meeting.roomId,
  })
  assert.equal(meetingSub.epoch, officeSub.epoch + 1, '切房间 epoch 递增')
  assert.equal(meetingSub.previousRoomId, office.roomId)
  assert.equal(meetingSub.previousMemberId, office.niuma.id)
  assert.equal(meetingSub.state, 'pushing')

  // 单订阅：表里永远只有一行，current 只返回后者。
  assert.equal(delivery.current('ag_niuma')?.roomId, meeting.roomId)
  const total = store.get<{ total: number }>('SELECT COUNT(*) AS total FROM subscriptions')?.total
  assert.equal(Number(total), 1)

  // 订阅落库：另一个 delivery 实例读同一张表，订阅不丢。
  const rehydrated = createDelivery({ rooms, store, now: () => new Date(0).toISOString() })
  assert.equal(rehydrated.current('ag_niuma')?.roomId, meeting.roomId)

  const left = delivery.leave('ag_niuma')
  assert.equal(left.found, true)
  assert.equal(left.switchedBack, true)
  assert.equal(left.fromRoomId, meeting.roomId)
  assert.equal(left.fromMemberId, meeting.niuma.id)
  assert.equal(left.subscription?.roomId, office.roomId)
  assert.equal(left.subscription?.memberId, office.niuma.id)
  assert.equal(left.subscription?.epoch, meetingSub.epoch + 1, '切回也 epoch+1')
  assert.equal(left.subscription?.previousRoomId, undefined)

  // 切回后 previous 已清空：再 leave 就是退出订阅，不会在会议/办公室之间来回弹。
  const closed = delivery.leave('ag_niuma')
  assert.equal(closed.found, true)
  assert.equal(closed.switchedBack, false)
  assert.equal(closed.subscription, null)
  assert.equal(delivery.current('ag_niuma'), null)
  assert.equal(delivery.leave('ag_niuma').found, false, '无订阅时 leave 幂等')
})

test('追平：有未读时 subscribe → catchingUp，读完后 markCaughtUp → pushing', (t) => {
  const { rooms, delivery } = setup(t)
  const office = seedOffice(rooms)
  say(rooms, office.roomId, office.leader.id, '第一条')
  say(rooms, office.roomId, office.leader.id, '第二条')

  const sub = delivery.subscribe({
    agentId: 'ag_niuma',
    memberId: office.niuma.id,
    roomId: office.roomId,
  })
  assert.equal(sub.state, 'catchingUp', '水位落后时进入追平态')
  assert.equal(rooms.checkGate({ roomId: office.roomId, memberId: office.niuma.id }).ok, false)

  // 追平期间新到的消息先入队，随后被 read 读到。
  const third = say(rooms, office.roomId, office.leader.id, '第三条')
  delivery.notify(office.roomId, third)
  assert.equal(delivery.pendingCount(), 1)

  const read = rooms.read({ roomId: office.roomId, memberId: office.niuma.id })
  assert.equal(read.ok, true)
  if (read.ok) {
    assert.equal(read.messages.length, 3)
    assert.equal(read.yourSeq, 3)
  }
  // 只是读平了还不够，要显式 markCaughtUp 才切推送态。
  assert.equal(delivery.current('ag_niuma')?.state, 'catchingUp')

  const caught = delivery.markCaughtUp('ag_niuma')
  assert.equal(caught?.state, 'pushing')
  assert.equal(delivery.current('ag_niuma')?.state, 'pushing')
  assert.equal(rooms.checkGate({ roomId: office.roomId, memberId: office.niuma.id }).ok, true)

  // read 已经覆盖的批次不再重复推：flushDue 按水位剪掉，队列清空。
  assert.deepEqual(delivery.flushDue(10_000), [])
  assert.equal(delivery.pendingCount(), 0)
})

test('投递窗口与拆批：未到期不投，到期投一批；25 条拆成 20+5', (t) => {
  const { rooms, delivery, clock } = setup(t)
  const office = seedOffice(rooms)
  const sub = delivery.subscribe({
    agentId: 'ag_niuma',
    memberId: office.niuma.id,
    roomId: office.roomId,
  })
  assert.equal(sub.state, 'pushing')

  const first = say(rooms, office.roomId, office.leader.id, '一号')
  delivery.notify(office.roomId, first)
  const second = say(rooms, office.roomId, office.leader.id, '二号')
  delivery.notify(office.roomId, second)

  assert.deepEqual(delivery.flushDue(0), [], '窗口未到期（0ms）不投')
  assert.equal(delivery.pendingCount(), 2, '未到期批次留在队列')
  assert.deepEqual(delivery.flushDue(999), [], '差 1ms 也不投')

  const due = delivery.flushDue(1000)
  assert.equal(due.length, 1)
  const batch = due[0]
  assert.ok(batch)
  if (!batch) throw new Error('missing batch')
  assert.deepEqual(batch.messageIds, [first.id, second.id])
  assert.equal(batch.agentId, 'ag_niuma')
  assert.equal(batch.memberId, office.niuma.id)
  assert.equal(batch.roomId, office.roomId)
  assert.equal(batch.epoch, sub.epoch)
  assert.equal(delivery.pendingCount(), 0)

  // 25 条：一批 20 + 一批 5，顺序不乱。
  clock.ms = 10_000
  const ids: Id[] = []
  for (let index = 0; index < 25; index += 1) {
    const message = say(rooms, office.roomId, office.leader.id, `积压 ${index}`)
    delivery.notify(office.roomId, message)
    ids.push(message.id)
  }
  const split = delivery.flushDue(11_000)
  assert.deepEqual(split.map((item) => item.messageIds.length), [20, 5])
  assert.deepEqual(split.flatMap((item) => item.messageIds), ids)
  assert.equal(delivery.pendingCount(), 0)
})

test('单订阅投递：只投当前房间；旧 epoch 留在队列并可显式丢弃', (t) => {
  const { rooms, delivery } = setup(t)
  const office = seedOffice(rooms)
  const meeting = seedMeeting(rooms)

  delivery.subscribe({ agentId: 'ag_niuma', memberId: office.niuma.id, roomId: office.roomId })
  const officeMessage = say(rooms, office.roomId, office.leader.id, '办公室的活')
  delivery.notify(office.roomId, officeMessage)

  const meetingSub = delivery.subscribe({
    agentId: 'ag_niuma',
    memberId: meeting.niuma.id,
    roomId: meeting.roomId,
  })
  assert.equal(meetingSub.state, 'pushing')

  // 旧 epoch 的办公室批次不投，但留在队列里（办公室消息靠追平 read 补齐）。
  assert.deepEqual(delivery.flushDue(5000), [])
  assert.equal(delivery.pendingFor('ag_niuma'), 1)

  // 会议房间的新消息正常投。
  const meetingMessage = say(rooms, meeting.roomId, meeting.leader.id, '开会')
  delivery.notify(meeting.roomId, meetingMessage)
  const due = delivery.flushDue(1000)
  assert.equal(due.length, 1)
  assert.equal(due[0]?.roomId, meeting.roomId)
  assert.deepEqual(due[0]?.messageIds, [meetingMessage.id])

  // hub 在切换 / 追平后调用 discardStale 清掉旧 epoch，避免队列长胖。
  assert.equal(delivery.discardStale('ag_niuma'), 1)
  assert.equal(delivery.pendingCount(), 0)
})

test('通知：priority 排序、merge 文本顺序、markDelivered 清空', (t) => {
  const { inbox, clock } = setup(t)
  const low = inbox.push({
    agentId: 'ag_niuma',
    kind: 'room.closed',
    payload: { title: '办公室关闭' },
    priority: 0,
  })
  clock.ms = 1000
  const high = inbox.push({
    agentId: 'ag_niuma',
    kind: 'room.mentioned',
    payload: { text: '老板 @ 你' },
    priority: 100,
  })
  clock.ms = 2000
  const mid = inbox.push({
    agentId: 'ag_niuma',
    kind: 'task.assigned',
    payload: { taskId: 'task_1', title: '任务 A' },
    priority: 50,
  })

  // priority 落库。
  assert.equal(high.priority, 100)
  assert.equal(inbox.get(high.id)?.priority, 100)

  // pending：priority 降序；同优先级按 createdAt 升序。
  assert.deepEqual(
    inbox.pending('ag_niuma').map((notice) => notice.id),
    [high.id, mid.id, low.id],
  )

  const merged = inbox.merge('ag_niuma')
  assert.equal(merged.count, 3)
  assert.deepEqual(merged.ids, [high.id, mid.id, low.id])
  const lines = merged.text.split('\n')
  assert.equal(lines[0], '你错过了 3 条通知：')
  assert.equal(lines[1], '1. [room.mentioned] 老板 @ 你')
  assert.equal(lines[2], '2. [task.assigned] 任务 A')
  assert.equal(lines[3], '3. [room.closed] 办公室关闭')
  assert.equal(lines.length, 4)

  // merge 只读：不改状态，可重复调用。
  assert.equal(inbox.count({ agentId: 'ag_niuma', status: 'pending' }), 3)
  assert.equal(inbox.merge('ag_niuma').count, 3)

  assert.equal(inbox.markDelivered(merged.ids), 3)
  assert.equal(inbox.pending('ag_niuma').length, 0)
  assert.equal(inbox.count({ status: 'delivered' }), 3)
  for (const id of merged.ids) {
    const notice = inbox.get(id)
    assert.equal(notice?.status, 'delivered')
    assert.ok(notice?.deliveredAt, 'delivered_at 已写入')
  }
  // 已送达的不重复计数。
  assert.equal(inbox.markDelivered(merged.ids), 0)
  assert.deepEqual(inbox.merge('ag_niuma'), { count: 0, ids: [], text: '你错过了 0 条通知：' })
})

test('通知：同优先级按 createdAt 升序', (t) => {
  const { inbox, clock } = setup(t)
  const first = inbox.push({ agentId: 'ag_leader', kind: 'notice.a', priority: 10 })
  clock.ms = 1000
  const second = inbox.push({ agentId: 'ag_leader', kind: 'notice.b', priority: 10 })
  clock.ms = 2000
  const urgent = inbox.push({ agentId: 'ag_leader', kind: 'notice.urgent', priority: 20 })

  assert.deepEqual(
    inbox.pending('ag_leader').map((notice) => notice.id),
    [urgent.id, first.id, second.id],
  )
})

test('通知不污染房间：seq / 水位 / 消息流都不变', (t) => {
  const { rooms, inbox } = setup(t)
  const office = seedOffice(rooms)
  say(rooms, office.roomId, office.leader.id, '房间消息')
  const latestBefore = rooms.latestSeq(roomScope(office.roomId))
  const cursorBefore = rooms.getCursor(roomScope(office.roomId), office.niuma.id)
  const messagesBefore = rooms.getMessages({ roomId: office.roomId }).length

  inbox.push({ agentId: 'ag_niuma', kind: 'room.mentioned', payload: { text: '@ 你' }, priority: 100 })
  inbox.push({ agentId: 'ag_leader', kind: 'approval.resolved', priority: 10 })

  assert.equal(rooms.latestSeq(roomScope(office.roomId)), latestBefore)
  assert.equal(rooms.getCursor(roomScope(office.roomId), office.niuma.id), cursorBefore)
  assert.equal(rooms.getMessages({ roomId: office.roomId }).length, messagesBefore)
  assert.equal(
    rooms.getMessages({ roomId: office.roomId }).some((message) => message.id.startsWith('ntc_')),
    false,
  )
})
