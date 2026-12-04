// rooms 模块单测：M1 验收项。
// 运行：bash scripts/run-node.sh --test tests/rooms.test.ts
import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import {
  createRooms,
  roomScope,
  threadScope,
  type RoomResult,
  type Rooms,
} from '../modules/rooms/index.ts'
import type { Id, Member } from '../platform/contracts.ts'

function setup(t: TestContext): { store: Store; rooms: Rooms } {
  const store = openStore(':memory:')
  let tick = 0
  const rooms = createRooms(store, {
    // 固定、单调的时钟，输出可直接排序的 ISO 时间。
    now: () => new Date(Date.UTC(2026, 0, 1, 0, 0, tick++)).toISOString(),
  })
  t.after(() => store.close())
  return { store, rooms }
}

function expectOk<T extends object>(result: RoomResult<T>): T & { ok: true } {
  assert.equal(result.ok, true, result.ok ? '' : `期望成功，实际失败：${result.code} ${result.message}`)
  return result as T & { ok: true }
}

function expectFail<T extends object>(result: RoomResult<T>, code: string): Extract<RoomResult<T>, { ok: false }> {
  assert.equal(result.ok, false, '期望失败，实际成功')
  const failure = result as Extract<RoomResult<T>, { ok: false }>
  assert.equal(failure.code, code, `失败 code 不符：${failure.code} / ${failure.message}`)
  return failure
}

function seedWorkRoom(rooms: Rooms): { roomId: Id; leader: Member; n1: Member; n2: Member } {
  const room = expectOk(rooms.createRoom({ kind: 'work', title: '办公室' })).room
  const leader = expectOk(
    rooms.addMember(room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' }),
  ).member
  const n1 = expectOk(
    rooms.addMember(room.id, { role: 'niuma', displayName: 'Niuma-1', agentId: 'ag_n1' }),
  ).member
  const n2 = expectOk(
    rooms.addMember(room.id, { role: 'niuma', displayName: 'Niuma-2', agentId: 'ag_n2' }),
  ).member
  return { roomId: room.id, leader, n1, n2 }
}

test('创建五类房间，未知类型被拒', (t) => {
  const { rooms } = setup(t)
  const kinds = ['meeting', 'work', 'direct', 'acceptance', 'multi_leader'] as const
  for (const kind of kinds) {
    const result = rooms.createRoom({ kind, title: `房间-${kind}` })
    const { room } = expectOk(result)
    assert.equal(room.kind, kind)
    assert.equal(room.status, 'open')
    assert.equal(room.title, `房间-${kind}`)
    assert.equal(room.closedAt, undefined)
  }

  const badKind = rooms.createRoom({ kind: 'unknown' as never, title: '坏的' })
  expectFail(badKind, 'BAD_KIND')
  const badTitle = rooms.createRoom({ kind: 'work', title: '   ' })
  expectFail(badTitle, 'BAD_TITLE')

  assert.equal(rooms.listRooms().length, 5)
  assert.equal(rooms.listRooms({ kind: 'work' }).length, 1)
})

test('加成员：角色、重名、重复 agent、关房后禁止', (t) => {
  const { rooms } = setup(t)
  const room = expectOk(rooms.createRoom({ kind: 'work', title: '办公室' })).room
  const leader = expectOk(
    rooms.addMember(room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' }),
  ).member
  assert.equal(leader.roomId, room.id)
  assert.equal(leader.agentId, 'ag_leader')
  assert.equal(rooms.listMembers(room.id).length, 1)

  // 重名
  expectFail(rooms.addMember(room.id, { role: 'niuma', displayName: 'Leader' }), 'DUPLICATE_MEMBER')
  // 同一个 agent 不能在一间房里出现两次
  expectFail(
    rooms.addMember(room.id, { role: 'niuma', displayName: '另一个名字', agentId: 'ag_leader' }),
    'DUPLICATE_MEMBER',
  )
  // boss 不能绑 agent
  expectFail(rooms.addMember(room.id, { role: 'boss', displayName: '老板', agentId: 'ag_x' }), 'BAD_ARG')
  // 未知房间 / 非法角色
  expectFail(rooms.addMember('room_missing', { role: 'niuma', displayName: 'X' }), 'UNKNOWN_ROOM')
  expectFail(rooms.addMember(room.id, { role: 'intern' as never, displayName: 'X' }), 'BAD_ROLE')

  const closed = expectOk(rooms.createRoom({ kind: 'work', title: '要关的' })).room
  expectOk(rooms.closeRoom(closed.id))
  expectFail(rooms.addMember(closed.id, { role: 'niuma', displayName: 'X' }), 'ROOM_CLOSED')
})

test('房间层 seq 连续、通知对象是全员除作者', (t) => {
  const { rooms } = setup(t)
  const room = expectOk(rooms.createRoom({ kind: 'meeting', title: '周会' })).room
  const boss = expectOk(rooms.addMember(room.id, { role: 'boss', displayName: '老板' })).member
  const leader = expectOk(
    rooms.addMember(room.id, { role: 'leader', displayName: 'Leader', agentId: 'ag_leader' }),
  ).member

  const first = expectOk(rooms.say({ roomId: room.id, authorId: boss.id, text: '开始开会' })).message
  const second = expectOk(rooms.say({ roomId: room.id, authorId: boss.id, text: '第一项' })).message
  const third = expectOk(rooms.say({ roomId: room.id, authorId: boss.id, text: '第二项' })).message
  assert.deepEqual([first.seq, second.seq, third.seq], [1, 2, 3])
  assert.equal(rooms.latestSeq(roomScope(room.id)), 3)

  // 房间层：全员除作者。boss 发言 → 只通知 leader。
  assert.deepEqual(rooms.computeWatchers(room.id, first.id), [leader.id])
  assert.deepEqual(rooms.computeWatchers(room.id, second.id), [leader.id])

  // leader 读平后水位推进；再读没有新消息。
  const read = expectOk(rooms.read({ roomId: room.id, memberId: leader.id }))
  assert.deepEqual(
    read.messages.map((message) => message.seq),
    [1, 2, 3],
  )
  assert.equal(read.yourSeq, 3)
  assert.equal(read.hasMore, false)
  assert.equal(rooms.getCursor(roomScope(room.id), leader.id), 3)

  const again = expectOk(rooms.read({ roomId: room.id, memberId: leader.id }))
  assert.deepEqual(again.messages, [])

  // 水位只前进、不后退，并夹在该时间线最新 seq 内。
  assert.equal(rooms.setCursor(roomScope(room.id), leader.id, 0), 3)
  assert.equal(rooms.setCursor(roomScope(room.id), leader.id, 99), 3)
})

test('线程 seq 独立；会议房间禁止线程', (t) => {
  const { rooms } = setup(t)
  const { roomId, leader, n1 } = seedWorkRoom(rooms)

  const root = expectOk(rooms.say({ roomId, authorId: leader.id, text: '主线派活' })).message
  assert.equal(root.seq, 1)

  const opener = expectOk(
    rooms.say({ roomId, authorId: leader.id, text: '开一条线', threadRootId: root.id }),
  )
  assert.ok(opener.thread)
  assert.equal(opener.message.seq, 1, '线程内 seq 从 1 开始')
  assert.equal(opener.message.threadRootId, root.id)

  const threadId = opener.thread.id
  // n1 未读线程，先被闸门拦住；读平后发言，线程 seq = 2。
  const blocked = expectFail(
    rooms.say({ roomId, authorId: n1.id, text: '在线里回', threadRootId: root.id }),
    'GATE_NOT_CAUGHT_UP',
  )
  assert.deepEqual(blocked.missingSeqs, [1])

  const readThread = expectOk(rooms.read({ roomId, memberId: n1.id, threadId }))
  assert.equal(readThread.scope, 'thread')
  assert.deepEqual(
    readThread.messages.map((message) => message.seq),
    [1],
  )

  const reply = expectOk(rooms.say({ roomId, authorId: n1.id, text: '收到', threadRootId: root.id })).message
  assert.equal(reply.seq, 2)
  assert.equal(reply.threadRootId, root.id)

  // 房间层时间线不受线程消息影响。
  assert.equal(rooms.latestSeq(roomScope(roomId)), 1)
  assert.equal(rooms.latestSeq(threadScope(threadId)), 2)

  // 第二条线程各自从 1 开始。
  const root2 = expectOk(rooms.say({ roomId, authorId: leader.id, text: '再开一路' })).message
  assert.equal(root2.seq, 2)
  const opener2 = expectOk(
    rooms.say({ roomId, authorId: leader.id, text: '第二条线', threadRootId: root2.id }),
  )
  assert.equal(opener2.message.seq, 1)
  assert.notEqual(opener2.thread?.id, threadId)
  assert.equal(rooms.listThreads(roomId).length, 2)

  // 线程不能嵌套。
  expectFail(
    rooms.say({ roomId, authorId: leader.id, text: '嵌套', threadRootId: opener.message.id }),
    'BAD_THREAD_ROOT',
  )

  // 会议房间不开线程。
  const meeting = expectOk(rooms.createRoom({ kind: 'meeting', title: '周会' })).room
  const boss = expectOk(rooms.addMember(meeting.id, { role: 'boss', displayName: '老板' })).member
  const meetingRoot = expectOk(rooms.say({ roomId: meeting.id, authorId: boss.id, text: '开会' })).message
  expectFail(
    rooms.say({ roomId: meeting.id, authorId: boss.id, text: '开会线程', threadRootId: meetingRoot.id }),
    'THREADS_NOT_ALLOWED',
  )
})

test('followers = 根消息作者 + 根消息 @ + 线内 @；线程通知只发给 followers', (t) => {
  const { rooms } = setup(t)
  const { roomId, leader, n1, n2 } = seedWorkRoom(rooms)

  const root = expectOk(
    rooms.say({ roomId, authorId: leader.id, text: '@Niuma-1 开工', mentions: [n1.id] }),
  ).message
  // 房间层通知是全员（除作者），不因 @ 缩小。
  assert.deepEqual(rooms.computeWatchers(roomId, root.id), [n1.id, n2.id])

  const opener = expectOk(
    rooms.say({ roomId, authorId: leader.id, text: '这条线只跟 Niuma-1 说', threadRootId: root.id }),
  )
  assert.ok(opener.thread)
  const threadId = opener.thread.id
  const followers = rooms.getThread(threadId)?.followers ?? []
  assert.deepEqual(followers, [leader.id, n1.id], '初始 followers = 根消息作者 + 根消息 mentions')

  // n1 读平线程后，在线内 @ Niuma-2 → 追加 follower。
  expectOk(rooms.read({ roomId, memberId: n1.id, threadId }))
  const n1Reply = expectOk(
    rooms.say({
      roomId,
      authorId: n1.id,
      text: '@Niuma-2 你来看一下',
      mentions: [n2.id],
      threadRootId: root.id,
    }),
  ).message
  assert.deepEqual(rooms.getThread(threadId)?.followers ?? [], [leader.id, n1.id, n2.id])
  // 线程通知 = followers 除作者（n1 自己不发回自己）。
  assert.deepEqual(rooms.computeWatchers(roomId, n1Reply.id), [leader.id, n2.id])

  // getThreadByRoot / getThread 指向同一条线。
  assert.equal(rooms.getThreadByRoot(root.id)?.id, threadId)
  assert.equal(rooms.getMessage(n1Reply.id)?.seq, 2)
})

test('闸门：未追平返回缺失 seq 并拒绝发言；追平后通过', (t) => {
  const { rooms } = setup(t)
  const { roomId, leader, n1 } = seedWorkRoom(rooms)

  const root = expectOk(rooms.say({ roomId, authorId: leader.id, text: '主线消息' })).message
  assert.equal(root.seq, 1)

  const gate = rooms.checkGate({ roomId, memberId: n1.id })
  assert.equal(gate.ok, false)
  if (!gate.ok) {
    assert.equal(gate.code, 'GATE_NOT_CAUGHT_UP')
    assert.equal(gate.scopeType, 'room')
    assert.equal(gate.scope, roomScope(roomId))
    assert.equal(gate.latestSeq, 1)
    assert.equal(gate.yourSeq, 0)
    assert.equal(gate.missing, 1)
    assert.deepEqual(gate.missingSeqs, [1])
  }

  // 被拒的发言不占 seq。
  const rejected = rooms.say({ roomId, authorId: n1.id, text: '抢话' })
  expectFail(rejected, 'GATE_NOT_CAUGHT_UP')
  assert.equal(rooms.latestSeq(roomScope(roomId)), 1)

  // 读平 → 闸门通过 → 发言成功。
  expectOk(rooms.read({ roomId, memberId: n1.id }))
  const passed = rooms.checkGate({ roomId, memberId: n1.id })
  assert.equal(passed.ok, true)
  if (passed.ok) {
    assert.equal(passed.yourSeq, 1)
    assert.equal(passed.latestSeq, 1)
  }
  const reply = expectOk(rooms.say({ roomId, authorId: n1.id, text: '已读，回复' })).message
  assert.equal(reply.seq, 2)

  // boss 不受闸门约束。
  const meeting = expectOk(rooms.createRoom({ kind: 'meeting', title: '会' })).room
  const boss = expectOk(rooms.addMember(meeting.id, { role: 'boss', displayName: '老板' })).member
  expectOk(rooms.say({ roomId: meeting.id, authorId: boss.id, text: '第一句' }))
  assert.equal(rooms.checkGate({ roomId: meeting.id, memberId: boss.id }).ok, true)
  expectOk(rooms.say({ roomId: meeting.id, authorId: boss.id, text: '不读也能说' }))
})

test('关房：幂等、不可发言、不可加成员', (t) => {
  const { rooms } = setup(t)
  const { roomId, leader } = seedWorkRoom(rooms)
  expectOk(rooms.say({ roomId, authorId: leader.id, text: '关房前最后一句' }))

  const closed = expectOk(rooms.closeRoom(roomId))
  assert.equal(closed.alreadyClosed, false)
  assert.equal(closed.room.status, 'closed')
  assert.ok(closed.room.closedAt)

  expectFail(rooms.say({ roomId, authorId: leader.id, text: '关房后' }), 'ROOM_CLOSED')
  expectFail(rooms.addMember(roomId, { role: 'niuma', displayName: '新人' }), 'ROOM_CLOSED')

  const again = expectOk(rooms.closeRoom(roomId))
  assert.equal(again.alreadyClosed, true)
  assert.equal(again.room.closedAt, closed.room.closedAt, '重复关房不改 closedAt')
  assert.equal(rooms.getRoom(roomId)?.status, 'closed')
})
