import test from 'node:test'
import assert from 'node:assert/strict'
import { createDomain, roomScope, threadScope, MAX_READ_LIMIT } from '../room-domain.js'

function setup({ kind = 'meeting', bossName = 'boss' } = {}) {
  let clock = 1_000
  const domain = createDomain({ now: () => clock })
  const created = domain.createRoom({ kind, title: '测试房间', bossName })
  assert.equal(created.ok, true)
  const room = created.room
  const boss = domain.findMemberByName(room.id, 'boss')
  const addA = domain.addMember(room.id, { role: 'leader', displayName: 'A', agentId: 'a_A' })
  const addB = domain.addMember(room.id, { role: 'niuma', displayName: 'B', agentId: 'a_B' })
  assert.equal(addA.ok, true)
  assert.equal(addB.ok, true)
  return {
    domain,
    room,
    boss,
    A: addA.member,
    B: addB.member,
    tick: (ms = 1) => {
      clock += ms
      return clock
    },
  }
}

test('房间/成员：id、boss 自动成员、重复成员与非法角色被拒', () => {
  const { domain, room, boss } = setup()
  assert.equal(room.id, 'r1')
  assert.equal(room.kind, 'meeting')
  assert.equal(room.status, 'open')
  assert.equal(boss.role, 'boss')
  assert.equal(boss.agentId, null)
  assert.equal(domain.getMembers(room.id).length, 3)

  assert.equal(domain.createRoom({ kind: 'party', title: 'x', bossName: 'boss' }).code, 'BAD_KIND')
  assert.equal(domain.createRoom({ kind: 'meeting', title: '  ', bossName: 'boss' }).code, 'BAD_TITLE')
  assert.equal(domain.addMember(room.id, { role: 'boss', displayName: 'boss' }).code, 'DUPLICATE_MEMBER')
  assert.equal(domain.addMember(room.id, { role: 'niuma', displayName: 'A' }).code, 'DUPLICATE_MEMBER')
  assert.equal(domain.addMember(room.id, { role: 'boss', displayName: 'x', agentId: 'a_X' }).code, 'BAD_ARG')
  assert.equal(domain.addMember('r99', { role: 'niuma', displayName: 'x' }).code, 'UNKNOWN_ROOM')
})

test('两条时间线各自编号：房间层与线程互不影响（线程只在工作房间）', () => {
  const { domain, room, boss, A, B } = setup({ kind: 'work' })
  const m1 = domain.say({ roomId: room.id, authorId: boss.id, text: '第一条' })
  assert.equal(m1.ok, true)
  assert.equal(m1.message.seq, 1)
  domain.read({ roomId: room.id, memberId: A.id })
  const m2 = domain.say({ roomId: room.id, authorId: A.id, text: 'A 回一条' })
  assert.equal(m2.ok, true)
  assert.equal(m2.message.seq, 2)

  const t1 = domain.say({ roomId: room.id, authorId: boss.id, text: '线程里第一条', threadRootId: m1.message.id })
  assert.equal(t1.ok, true)
  assert.equal(t1.message.seq, 1, '线程内独立从 1 编号')
  assert.equal(t1.message.threadRootId, m1.message.id)
  assert.ok(t1.thread && t1.thread.id)

  domain.read({ roomId: room.id, memberId: A.id, rootMessageId: m1.message.id })
  const t2 = domain.say({
    roomId: room.id,
    authorId: A.id,
    text: '线程里第二条',
    threadRootId: m1.message.id,
    mentions: [B.id],
  })
  assert.equal(t2.ok, true)
  assert.equal(t2.message.seq, 2)

  domain.read({ roomId: room.id, memberId: B.id })
  const m3 = domain.say({ roomId: room.id, authorId: B.id, text: '房间层第三条' })
  assert.equal(m3.message.seq, 3, '线程消息不占房间层编号')
  assert.equal(domain.latestRoomSeq(room.id), 3)
  assert.equal(domain.latestThreadSeq(t1.thread.id), 2)
})

test('线程根校验：必须是本房间房间层消息、不允许嵌套（工作房间）', () => {
  const { domain, room, boss } = setup({ kind: 'work' })
  const m1 = domain.say({ roomId: room.id, authorId: boss.id, text: 'root' })
  const t1 = domain.say({ roomId: room.id, authorId: boss.id, text: 'thread', threadRootId: m1.message.id })
  assert.equal(t1.ok, true)

  assert.equal(
    domain.say({ roomId: room.id, authorId: boss.id, text: 'x', threadRootId: 'msg-nope' }).code,
    'BAD_THREAD_ROOT',
  )
  assert.equal(
    domain.say({ roomId: room.id, authorId: boss.id, text: '嵌套', threadRootId: t1.message.id }).code,
    'BAD_THREAD_ROOT',
  )

  // 根消息必须属于同一房间（用 work 房间，避免先被会议禁线程规则拦截）
  const room2 = domain.createRoom({ kind: 'work', title: '另一个房间', bossName: 'boss2' }).room
  const boss2 = domain.findMemberByName(room2.id, 'boss2')
  assert.equal(
    domain.say({ roomId: room2.id, authorId: boss2.id, text: '跨房间', threadRootId: m1.message.id }).code,
    'BAD_THREAD_ROOT',
  )
})

test('线程规则：工作房间 followers = 根作者 + 根消息 mentions + 线内 mentions；会议房间禁线程', () => {
  const work = setup({ kind: 'work' })
  const wm1 = work.domain.say({ roomId: work.room.id, authorId: work.boss.id, text: '@A 进来讨论', mentions: [work.A.id] })
  const wt = work.domain.say({ roomId: work.room.id, authorId: work.boss.id, text: 'thread msg', threadRootId: wm1.message.id })
  assert.deepEqual([...wt.thread.followers].sort(), [work.boss.id, work.A.id].sort(), 'work：根消息 @ 的人进 followers')

  // 线内 @ 追加 followers（B 先读线程再发言）
  work.domain.read({ roomId: work.room.id, memberId: work.B.id, rootMessageId: wm1.message.id })
  work.domain.read({ roomId: work.room.id, memberId: work.A.id, rootMessageId: wm1.message.id })
  const wt2 = work.domain.say({
    roomId: work.room.id,
    authorId: work.A.id,
    text: '@B 你也看看',
    mentions: [work.B.id],
    threadRootId: wm1.message.id,
  })
  assert.equal(wt2.ok, true)
  assert.ok(wt2.thread.followers.includes(work.B.id), '线内 mentions 追加 followers')

  // 会议房间：threadRootId 非空直接结构化拒绝
  const meeting = setup({ kind: 'meeting' })
  const mm1 = meeting.domain.say({ roomId: meeting.room.id, authorId: meeting.boss.id, text: '@A 介绍一下', mentions: [meeting.A.id] })
  const rejected = meeting.domain.say({
    roomId: meeting.room.id,
    authorId: meeting.boss.id,
    text: '@B 你也说一句',
    mentions: [meeting.B.id],
    threadRootId: mm1.message.id,
  })
  assert.equal(rejected.ok, false)
  assert.equal(rejected.code, 'THREADS_NOT_ALLOWED')
  assert.equal(rejected.roomKind, 'meeting')
  assert.equal(meeting.domain.getThreadByRoot(mm1.message.id), null, '被拒后不会创建线程')
  assert.equal(meeting.domain.getRoomMessages(meeting.room.id).length, 1, '被拒后不会落线程消息')
})

test('提及校验：必须本房间成员、去重、落库', () => {
  const { domain, room, boss, A } = setup()
  assert.equal(domain.say({ roomId: room.id, authorId: boss.id, text: 'x', mentions: ['m-nope'] }).code, 'BAD_MENTION')
  assert.equal(domain.say({ roomId: room.id, authorId: boss.id, text: 'x', mentions: [null] }).code, 'BAD_ARG')
  assert.equal(domain.say({ roomId: room.id, authorId: boss.id, text: 'x', mentions: 'A' }).code, 'BAD_ARG')
  const other = domain.createRoom({ kind: 'meeting', title: '别的房间', bossName: 'boss2' }).room
  const otherBoss = domain.findMemberByName(other.id, 'boss2')
  assert.equal(domain.say({ roomId: room.id, authorId: boss.id, text: 'x', mentions: [otherBoss.id] }).code, 'BAD_MENTION')

  const ok = domain.say({ roomId: room.id, authorId: boss.id, text: '@A 你好', mentions: [A.id, A.id] })
  assert.equal(ok.ok, true)
  assert.deepEqual(ok.message.mentions, ['A'])
  assert.deepEqual(ok.message.mentionsIds, [A.id])
  assert.equal(ok.message.mentionedMe, false, 'viewer 是作者自己，不算 @ 自己')
})

test('闸门：agent 房间层发言必须追平；boss 不受约束', () => {
  const { domain, room, boss, A } = setup()
  const b2 = domain.say({ roomId: room.id, authorId: boss.id, text: '老板 2' })
  assert.equal(b2.ok, true)
  domain.say({ roomId: room.id, authorId: boss.id, text: '老板 1b' })

  const rejected = domain.say({ roomId: room.id, authorId: A.id, text: 'A 抢话' })
  assert.equal(rejected.ok, false)
  assert.equal(rejected.code, 'GATE_NOT_CAUGHT_UP')
  assert.equal(rejected.latestSeq, 2)
  assert.equal(rejected.yourSeq, 0)
  assert.equal(rejected.missing, 2)

  const read = domain.read({ roomId: room.id, memberId: A.id })
  assert.equal(read.ok, true)
  assert.equal(read.messages.length, 2)
  assert.equal(domain.isCaughtUp(A.id, roomScope(room.id)), true)
  const said = domain.say({ roomId: room.id, authorId: A.id, text: 'A 的回复' })
  assert.equal(said.ok, true)
  assert.equal(said.message.seq, 3)
  assert.equal(domain.cursor(roomScope(room.id), A.id), 3, '作者自己的游标自动推进')
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 0, '自己的消息不算未读')
  assert.equal(domain.unread({ roomId: room.id, memberId: boss.id }), 1, 'boss 收到 A 的那条')

  domain.say({ roomId: room.id, authorId: boss.id, text: '老板 3' })
  assert.equal(domain.say({ roomId: room.id, authorId: A.id, text: '又抢话' }).code, 'GATE_NOT_CAUGHT_UP')
})

test('闸门：线程发言按线程水位；非 follower 也可以读线程后发言（工作房间）', () => {
  const { domain, room, boss, A, B } = setup({ kind: 'work' })
  const root = domain.say({ roomId: room.id, authorId: boss.id, text: '@A 介绍自己', mentions: [A.id] })
  domain.read({ roomId: room.id, memberId: A.id })

  const threadMsg = domain.say({
    roomId: room.id,
    authorId: boss.id,
    text: '@B 你也说一句',
    mentions: [B.id],
    threadRootId: root.message.id,
  })
  assert.equal(threadMsg.ok, true)
  const thread = threadMsg.thread

  const rejected = domain.say({ roomId: room.id, authorId: B.id, text: 'B 抢线程', threadRootId: root.message.id })
  assert.equal(rejected.code, 'GATE_NOT_CAUGHT_UP')
  assert.equal(rejected.scopeType, 'thread')
  assert.equal(rejected.latestSeq, 1)
  assert.equal(rejected.yourSeq, 0)

  const readThread = domain.read({ roomId: room.id, memberId: B.id, rootMessageId: root.message.id })
  assert.equal(readThread.ok, true)
  assert.equal(readThread.scope, 'thread')
  assert.equal(readThread.messages[0].threadRootId, root.message.id)
  assert.equal(domain.cursor(threadScope(thread.id), B.id), 1)
  const said = domain.say({ roomId: room.id, authorId: B.id, text: 'B 线程回复', threadRootId: root.message.id })
  assert.equal(said.ok, true)
  assert.equal(said.message.threadRootId, root.message.id)
  assert.equal(said.message.seq, 2)

  // work 房间：根消息 @ 了 A，所以 A 也是 follower（线程 #1/#2 都计入未读）
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 2)
  const aRead = domain.read({ roomId: room.id, memberId: A.id, rootMessageId: root.message.id })
  assert.equal(aRead.ok, true)
  assert.equal(aRead.messages.length, 2)
})

test('未读现算：排除自己/非 follower，读后归零', () => {
  const { domain, room, boss, A, B } = setup({ kind: 'work' })
  domain.say({ roomId: room.id, authorId: boss.id, text: '1' })
  domain.say({ roomId: room.id, authorId: boss.id, text: '2' })
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 2)
  assert.equal(domain.unread({ roomId: room.id, memberId: B.id }), 2)

  const read = domain.read({ roomId: room.id, memberId: A.id, limit: 1 })
  assert.equal(read.messages.length, 1)
  assert.equal(read.hasMore, true)
  assert.equal(read.latestSeq, 2)
  assert.equal(read.yourSeq, 1)
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 1)

  domain.read({ roomId: room.id, memberId: A.id })
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 0)

  const root = domain.say({ roomId: room.id, authorId: boss.id, text: 'root @A', mentions: [A.id] })
  domain.read({ roomId: room.id, memberId: A.id })
  domain.read({ roomId: room.id, memberId: B.id })
  const tm = domain.say({
    roomId: room.id,
    authorId: boss.id,
    text: 'thread @B',
    mentions: [B.id],
    threadRootId: root.message.id,
  })
  assert.equal(tm.ok, true)
  // work 房间：root mentions A → A 也是 follower；B 线内 @ → follower
  assert.equal(domain.unread({ roomId: room.id, memberId: A.id }), 1)
  assert.equal(domain.unread({ roomId: room.id, memberId: B.id }), 1)
})

test('读的界限：limit 上限 10、hasMore、不允许回退读', () => {
  const { domain, room, boss, A } = setup()
  for (let i = 0; i < 12; i += 1) domain.say({ roomId: room.id, authorId: boss.id, text: `msg ${i}` })

  const first = domain.read({ roomId: room.id, memberId: A.id, limit: 99 })
  assert.equal(first.messages.length, MAX_READ_LIMIT)
  assert.equal(first.nextAfterSeq, 10)
  assert.equal(first.hasMore, true)

  const second = domain.read({ roomId: room.id, memberId: A.id })
  assert.equal(second.messages.length, 2)
  assert.equal(second.hasMore, false)

  const rewind = domain.read({ roomId: room.id, memberId: A.id, afterSeq: 0 })
  assert.equal(rewind.messages.length, 0)
  assert.equal(rewind.nextAfterSeq, 12)
  assert.equal(rewind.yourSeq, 12)

  assert.equal(domain.read({ roomId: 'r99', memberId: A.id }).code, 'UNKNOWN_ROOM')
  assert.equal(domain.read({ roomId: room.id, memberId: 'm99' }).code, 'NOT_MEMBER')
  assert.equal(domain.read({ roomId: room.id, memberId: A.id, rootMessageId: 'msg-nope' }).code, 'UNKNOWN_THREAD')
})

test('close：status=closed、广播事件、拒绝写入', () => {
  const { domain, room, boss, A } = setup()
  const events = []
  domain.on('room.closed', ({ room: closed }) => events.push(closed.id))
  const closed = domain.closeRoom(room.id)
  assert.equal(closed.ok, true)
  assert.equal(domain.getRoom(room.id).status, 'closed')
  assert.deepEqual(events, [room.id])
  assert.equal(domain.say({ roomId: room.id, authorId: boss.id, text: '关门后' }).code, 'ROOM_CLOSED')
  assert.equal(domain.read({ roomId: room.id, memberId: A.id }).ok, true, '关闭后仍可读历史')
  assert.equal(domain.closeRoom(room.id).alreadyClosed, true)

  const room2 = domain.createRoom({ kind: 'meeting', title: '收尾房间', bossName: 'boss' }).room
  domain.setRoomStatus(room2.id, 'closing')
  const b2 = domain.findMemberByName(room2.id, 'boss')
  assert.equal(domain.say({ roomId: room2.id, authorId: b2.id, text: 'x' }).code, 'ROOM_CLOSED')
})

test('hydrate：从持久化快照恢复房间/成员/消息/线程/followers/计数', () => {
  const first = setup({ kind: 'work' })
  const { domain } = first
  const read = (memberId) => domain.read({ roomId: first.room.id, memberId })
  // 制造一些状态：房间消息、线程、线程消息、未读、水位
  domain.say({ roomId: first.room.id, authorId: first.boss.id, text: 'root @A', mentions: [first.A.id] })
  const root = domain.getRoomMessages(first.room.id)[0]
  domain.say({ roomId: first.room.id, authorId: first.boss.id, text: 'thread 1', threadRootId: root.id })
  domain.read({ roomId: first.room.id, memberId: first.A.id })
  const threads = [...domain.threads.values()]
  const snapshot = {
    rooms: domain.listRooms(),
    members: domain.listRooms().flatMap((room) => domain.getMembers(room.id)),
    messages: domain
      .listRooms()
      .flatMap((room) => [
        ...domain.getRoomMessages(room.id),
        ...threads.filter((thread) => thread.roomId === room.id).flatMap((thread) => domain.getThreadMessages(thread.id)),
      ]),
    threads: threads.map((thread) => ({ ...thread, followers: [...thread.followers] })),
  }
  const cursors = []
  for (const room of snapshot.rooms) {
    for (const member of snapshot.members.filter((item) => item.roomId === room.id)) {
      for (const scopeKey of [roomScope(room.id), ...threads.map((thread) => threadScope(thread.id))]) {
        const seq = domain.cursor(scopeKey, member.id)
        if (seq > 0) cursors.push({ scopeKey, memberId: member.id, lastSeq: seq })
      }
    }
  }

  const restored = createDomain()
  restored.hydrate(snapshot)
  for (const cursor of cursors) restored.setCursor(cursor.scopeKey, cursor.memberId, cursor.lastSeq)

  assert.equal(restored.listRooms().length, 1)
  assert.equal(restored.getMembers(first.room.id).length, 3)
  assert.equal(restored.latestRoomSeq(first.room.id), 1, '房间层只有根消息')
  const restoredThread = restored.getThreadByRoot(root.id)
  assert.ok(restoredThread)
  assert.deepEqual([...restoredThread.followers].sort(), [first.boss.id, first.A.id].sort())
  assert.equal(restored.latestThreadSeq(restoredThread.id), 1)
  assert.equal(restored.cursor(roomScope(first.room.id), first.A.id), 1, '水位恢复')
  assert.equal(restored.unread({ roomId: first.room.id, memberId: first.B.id }), 1, '未读现算一致（房间层 1；B 不是线程 follower）')

  // 计数恢复：id 继续往后分配，seq 继续往后编号
  const nextRoomMessage = restored.say({ roomId: first.room.id, authorId: first.boss.id, text: 'after restart' })
  assert.equal(nextRoomMessage.message.seq, 2)
  assert.equal(nextRoomMessage.message.id, 'msg3')
  const nextThreadMessage = restored.say({ roomId: first.room.id, authorId: first.boss.id, text: 'thread 2', threadRootId: root.id })
  assert.equal(nextThreadMessage.message.seq, 2)
  assert.equal(nextThreadMessage.message.id, 'msg4')
  assert.equal(nextThreadMessage.thread.id, restoredThread.id, '线程 id 复用恢复出来的线程')
  assert.ok(restored.createRoom({ kind: 'meeting', title: '新房间', bossName: 'boss' }).room.id === 'r2')
})

test('findAgentMembership / findMemberByAgent / 房间列表', () => {
  const { domain, room, A } = setup()
  assert.equal(domain.findMemberByName(room.id, 'A').id, A.id)
  assert.equal(domain.findMemberByAgent(room.id, 'a_A').id, A.id)
  const membership = domain.findAgentMembership('a_A')
  assert.equal(membership.room.id, room.id)
  assert.equal(membership.member.id, A.id)
  assert.equal(domain.findAgentMembership('a_none'), null)
  assert.equal(domain.listRooms().length, 1)
})
