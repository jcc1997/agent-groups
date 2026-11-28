// todos 模块单测：老板待办四类（会议 / 审批 / 验收 / 知会）的状态机。
// 运行：bash scripts/run-node.sh --test tests/todos.test.ts
import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { openStore, type Store } from '../platform/store.ts'
import { createRooms, type Rooms } from '../modules/rooms/index.ts'
import {
  createTodos,
  TodoError,
  type TodoMemberInput,
  type Todos,
} from '../modules/todos/index.ts'
import type { Member } from '../platform/contracts.ts'

interface Setup {
  store: Store
  rooms: Rooms
  todos: Todos
}

function setup(t: TestContext): Setup {
  const store = openStore(':memory:')
  let tick = 0
  // 固定、单调的时钟：每次取值前进一秒，输出可直接排序的 ISO 时间。
  const now = (): string => new Date(Date.UTC(2026, 0, 1, 0, 0, tick++)).toISOString()
  const rooms = createRooms(store, { now })
  const todos = createTodos(store, { rooms, now })
  t.after(() => store.close())
  return { store, rooms, todos }
}

const BOSS: TodoMemberInput = { role: 'boss', displayName: '老板' }

function leaderMember(name = 'Ada', agentId = 'ag_ada'): TodoMemberInput {
  return { role: 'leader', displayName: name, agentId }
}

function niumaMember(name = 'Niuma', agentId = 'ag_niuma'): TodoMemberInput {
  return { role: 'niuma', displayName: name, agentId }
}

function catchTodoError(fn: () => unknown): TodoError {
  try {
    fn()
  } catch (error) {
    assert.ok(error instanceof TodoError, `期望 TodoError，实际：${String(error)}`)
    return error
  }
  assert.fail('期望抛错，实际成功')
}

function bossOf(rooms: Rooms, roomId: string): Member {
  const boss = rooms.listMembers(roomId).find((member) => member.role === 'boss')
  assert.ok(boss, `房间 ${roomId} 没有老板成员`)
  return boss
}

test('每 leader 一条 pending：第二条被拒，resolve 后可再发起', (t) => {
  const { store, rooms, todos } = setup(t)
  const first = todos.requestMeeting({
    leaderId: 'ldr_1',
    title: '需求澄清会',
    members: [BOSS, leaderMember()],
  })
  assert.equal(first.todo.kind, 'meeting')
  assert.equal(first.todo.status, 'pending')
  assert.equal(first.room.kind, 'meeting')
  assert.equal(first.room.title, '需求澄清会')
  assert.equal(rooms.listMembers(first.room.id).length, 2)
  assert.equal(todos.pendingForLeader('ldr_1')?.id, first.todo.id)

  // 冲突：同一 leader 的第二条（会议）整体回滚，不留下多余房间 / 待办。
  const beforeRooms = rooms.listRooms().length
  const beforeTodos = store.all('SELECT * FROM todos').length
  const error = catchTodoError(() =>
    todos.requestMeeting({
      leaderId: 'ldr_1',
      title: '第二个会',
      members: [BOSS, leaderMember('Bob', 'ag_bob')],
    }),
  )
  assert.equal(error.code, 'LEADER_HAS_PENDING')
  assert.equal(error.retryable, false)
  assert.match(error.hint, /先完成当前待办/)
  const payload = error.toPayload()
  assert.equal(payload.ok, false)
  assert.equal(payload.error.code, 'LEADER_HAS_PENDING')
  assert.equal(payload.error.message, error.message)
  assert.equal(payload.error.hint, error.hint)
  assert.equal(payload.error.retryable, false)
  assert.equal(rooms.listRooms().length, beforeRooms, '冲突不应留下半建成的房间')
  assert.equal(store.all('SELECT * FROM todos').length, beforeTodos, '冲突不应留下待办')

  // 审批也受同一条不变量约束。
  assert.equal(
    catchTodoError(() => todos.requestApproval({ requesterAgentId: 'ag_niuma', leaderId: 'ldr_1', kind: 'write' })).code,
    'LEADER_HAS_PENDING',
  )

  // resolve 之后可以再发起。
  const resolved = todos.resolve(first.todo.id)
  assert.equal(resolved.status, 'done')
  assert.equal(todos.pendingForLeader('ldr_1'), null)
  const second = todos.requestApproval({ requesterAgentId: 'ag_niuma', leaderId: 'ldr_1', kind: 'exec' })
  assert.equal(second.todo.kind, 'approval')
  assert.equal(second.todo.status, 'pending')

  // 其他 leader 不受影响。
  const other = todos.requestMeeting({
    leaderId: 'ldr_2',
    title: '另一个 leader 的会',
    members: [BOSS, leaderMember('Mia', 'ag_mia')],
  })
  assert.equal(other.todo.leaderId, 'ldr_2')
  assert.equal(todos.pendingForLeader('ldr_2')?.id, other.todo.id)
})

test('会议：requestMeeting 建房 + 待办，closeMeeting 关房并完成待办', (t) => {
  const { rooms, todos } = setup(t)
  const created = todos.requestMeeting({
    leaderId: 'ldr_1',
    title: '验收口径对齐',
    members: [BOSS, leaderMember(), niumaMember()],
  })
  assert.equal(created.meeting.status, 'open')
  assert.equal(created.meeting.roomId, created.room.id)
  assert.equal(created.meeting.title, '验收口径对齐')
  assert.equal(created.meeting.closedAt, undefined)
  assert.equal(created.todo.kind, 'meeting')
  assert.equal(created.todo.refId, created.meeting.id)
  assert.equal(created.todo.title, '验收口径对齐')
  assert.equal(rooms.listMembers(created.room.id).length, 3)
  assert.equal(todos.getMeeting(created.meeting.id)?.status, 'open')
  assert.equal(todos.listMeetings({ status: 'open' }).length, 1)
  assert.equal(todos.listMeetings({ status: 'closed' }).length, 0)

  const closed = todos.closeMeeting(created.meeting.id)
  assert.equal(closed.meeting.status, 'closed')
  assert.ok(closed.meeting.closedAt)
  assert.equal(closed.room.id, created.room.id)
  assert.equal(closed.room.status, 'closed')
  assert.ok(closed.room.closedAt)
  assert.equal(closed.todo.id, created.todo.id)
  assert.equal(closed.todo.status, 'done')
  assert.ok(closed.todo.resolvedAt)
  assert.equal(rooms.getRoom(created.room.id)?.status, 'closed')
  assert.equal(todos.getMeeting(created.meeting.id)?.status, 'closed')
  assert.equal(todos.listMeetings({ status: 'open' }).length, 0)
  assert.equal(todos.listMeetings({ status: 'closed' }).length, 1)
  assert.equal(todos.pendingForLeader('ldr_1'), null)

  // 重复关闭幂等：不刷新 closedAt / resolvedAt。
  const again = todos.closeMeeting(created.meeting.id)
  assert.equal(again.meeting.closedAt, closed.meeting.closedAt)
  assert.deepEqual(again.todo, closed.todo)

  assert.equal(catchTodoError(() => todos.closeMeeting('mt_missing')).code, 'MEETING_NOT_FOUND')
})

test('审批：requestApproval 落库 + 待办，decideApproval 后待办完成', (t) => {
  const { todos } = setup(t)
  const created = todos.requestApproval({
    requesterAgentId: 'ag_niuma',
    leaderId: 'ldr_1',
    kind: 'exec',
    payload: { command: 'npm test' },
  })
  assert.equal(created.approval.status, 'pending')
  assert.equal(created.approval.requesterAgentId, 'ag_niuma')
  assert.equal(created.approval.deciderAgentId, undefined)
  assert.deepEqual(JSON.parse(created.approval.payload), { command: 'npm test' })
  assert.equal(created.todo.kind, 'approval')
  assert.equal(created.todo.refId, created.approval.id)
  assert.equal(created.todo.status, 'pending')
  assert.equal(todos.getApproval(created.approval.id)?.status, 'pending')

  const decided = todos.decideApproval(created.approval.id, 'approved', 'ag_leader')
  assert.equal(decided.approval.status, 'approved')
  assert.equal(decided.approval.deciderAgentId, 'ag_leader')
  assert.ok(decided.approval.resolvedAt)
  assert.equal(decided.todo.id, created.todo.id)
  assert.equal(decided.todo.status, 'done')
  assert.ok(decided.todo.resolvedAt)
  assert.equal(todos.getApproval(created.approval.id)?.status, 'approved')
  assert.equal(todos.pendingForLeader('ldr_1'), null)

  // 同一决定重复提交幂等；改判则拒绝。
  assert.deepEqual(todos.decideApproval(created.approval.id, 'approved').approval, decided.approval)
  assert.deepEqual(todos.decideApproval(created.approval.id, 'approved').todo, decided.todo)
  assert.equal(
    catchTodoError(() => todos.decideApproval(created.approval.id, 'rejected')).code,
    'APPROVAL_ALREADY_DECIDED',
  )
  assert.equal(catchTodoError(() => todos.decideApproval('ap_missing', 'approved')).code, 'APPROVAL_NOT_FOUND')
})

test('验收：submitAcceptance 建 acceptance 房间 + 待办，打回后待办完成', (t) => {
  const { rooms, todos } = setup(t)
  const created = todos.submitAcceptance({
    requirementId: 'req_1',
    leaderId: 'ldr_1',
    summary: '待办应用 M1 完成',
    branch: 'feat/todos',
    evidence: 'https://example.com/report',
    members: [BOSS, leaderMember()],
  })
  assert.equal(created.room.kind, 'acceptance')
  assert.equal(created.room.title, '验收 · req_1')
  assert.equal(created.room.requirementId, 'req_1')
  assert.equal(created.room.status, 'open')
  assert.equal(created.acceptance.status, 'submitted')
  assert.equal(created.acceptance.requirementId, 'req_1')
  assert.equal(created.acceptance.leaderId, 'ldr_1')
  assert.equal(created.acceptance.roomId, created.room.id)
  assert.equal(created.acceptance.summary, '待办应用 M1 完成')
  assert.equal(created.acceptance.branch, 'feat/todos')
  assert.equal(created.acceptance.evidence, 'https://example.com/report')
  assert.equal(created.todo.kind, 'acceptance')
  assert.equal(created.todo.refId, created.acceptance.id)
  assert.equal(created.todo.status, 'pending')
  assert.equal(rooms.listMembers(created.room.id).length, 2)
  assert.equal(todos.getAcceptance(created.acceptance.id)?.status, 'submitted')
  assert.equal(todos.listAcceptances({ requirementId: 'req_1' }).length, 1)

  const boss = bossOf(rooms, created.room.id)
  const decided = todos.decideAcceptance(created.acceptance.id, 'rejected', boss.id)
  assert.equal(decided.acceptance.status, 'rejected')
  assert.ok(decided.acceptance.resolvedAt)
  assert.equal(decided.todo.id, created.todo.id)
  assert.equal(decided.todo.status, 'done')
  assert.ok(decided.todo.resolvedAt)
  // 打回后验收房间关闭（docs/design.md 附录 E）。
  assert.equal(rooms.getRoom(created.room.id)?.status, 'closed')
  assert.equal(todos.pendingForLeader('ldr_1'), null)
  assert.equal(catchTodoError(() => todos.decideAcceptance(created.acceptance.id, 'accepted')).code, 'ACCEPTANCE_ALREADY_DECIDED')

  // 打回后重交：开新房间、新待办，历史记录保留。
  const again = todos.submitAcceptance({
    requirementId: 'req_1',
    leaderId: 'ldr_1',
    summary: '打回后重交',
    branch: 'feat/todos',
    members: [BOSS, leaderMember()],
  })
  assert.notEqual(again.room.id, created.room.id)
  assert.notEqual(again.acceptance.id, created.acceptance.id)
  assert.equal(again.todo.status, 'pending')
  assert.equal(todos.listAcceptances({ requirementId: 'req_1' }).length, 2)
  assert.equal(todos.listAcceptances({ requirementId: 'req_1', status: 'rejected' }).length, 1)
  assert.equal(catchTodoError(() => todos.decideAcceptance('ac_missing', 'accepted')).code, 'ACCEPTANCE_NOT_FOUND')

  // bossMemberId 必须是验收房间里的老板。
  const wrong = catchTodoError(() => todos.decideAcceptance(again.acceptance.id, 'accepted', 'mem_wrong'))
  assert.equal(wrong.code, 'VALIDATION_ERROR')
})

test('列表过滤、排序与 resolve 幂等', (t) => {
  const { todos } = setup(t)
  // 故意逆序创建，验证 pending 按 会议 → 审批 → 验收 排序。
  const acceptance = todos.submitAcceptance({
    requirementId: 'req_2',
    leaderId: 'ldr_acceptance',
    summary: '验收',
    branch: 'feat/x',
    members: [BOSS, leaderMember('Ace', 'ag_ace')],
  }).todo
  const approval = todos.requestApproval({
    requesterAgentId: 'ag_niuma',
    leaderId: 'ldr_approval',
    kind: 'write',
  }).todo
  const meeting = todos.requestMeeting({
    leaderId: 'ldr_meeting',
    title: '会议',
    requirementId: 'req_2',
    members: [BOSS, leaderMember('Mia', 'ag_mia')],
  }).todo

  assert.deepEqual(
    todos.list({ status: 'pending' }).map((item) => item.kind),
    ['meeting', 'approval', 'acceptance'],
  )
  assert.deepEqual(todos.list().map((item) => item.id).slice(0, 3), [
    meeting.id,
    approval.id,
    acceptance.id,
  ])
  assert.deepEqual(todos.list({ leaderId: 'ldr_meeting' }).map((item) => item.id), [meeting.id])
  assert.deepEqual(todos.list({ kind: 'approval' }).map((item) => item.id), [approval.id])
  assert.equal(todos.list({ status: 'done' }).length, 0)

  // 待办带直达上下文：前端不用二次查房间。
  const meetingContext = JSON.parse(meeting.context ?? '{}') as Record<string, unknown>
  assert.equal(meetingContext.roomId, todos.getMeeting(meeting.refId!)?.roomId)
  assert.equal(meetingContext.requirementId, 'req_2')
  const acceptanceContext = JSON.parse(acceptance.context ?? '{}') as Record<string, unknown>
  assert.equal(acceptanceContext.requirementId, 'req_2')
  assert.ok(acceptanceContext.roomId)

  // 先完成会议、再完成审批：done 按完成时间倒序。
  const resolvedMeeting = todos.resolve(meeting.id)
  const resolvedMeetingAgain = todos.resolve(meeting.id)
  assert.deepEqual(resolvedMeetingAgain, resolvedMeeting, 'resolve 幂等且不刷新 resolvedAt')
  todos.resolve(approval.id)
  assert.deepEqual(todos.list({ status: 'done' }).map((item) => item.id), [approval.id, meeting.id])
  // 默认列表：pending 在前，done 在后。
  const all = todos.list()
  assert.deepEqual(all.map((item) => item.status), ['pending', 'done', 'done'])
  assert.equal(all.length, 3)

  assert.equal(catchTodoError(() => todos.resolve('td_missing')).code, 'TODO_NOT_FOUND')
  assert.equal(todos.get('td_missing'), null)
})
