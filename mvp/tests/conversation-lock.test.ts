import assert from 'node:assert/strict'
import test from 'node:test'
import { createDelivery, DeliveryLockError } from '../modules/delivery/index.ts'
import { createRooms } from '../modules/rooms/index.ts'
import { openStore } from '../platform/store.ts'

function setup(t: test.TestContext) {
  const store = openStore(':memory:')
  t.after(() => store.close())
  const rooms = createRooms(store)
  const delivery = createDelivery({ rooms, store })
  const roomA = rooms.createRoom({ kind: 'acceptance', title: '验收 A' })
  assert.ok(roomA.ok)
  const memberA = rooms.addMember(roomA.room.id, { role: 'leader', displayName: 'ada', agentId: 'ag_ada' })
  assert.ok(memberA.ok)
  const roomB = rooms.createRoom({ kind: 'work', title: '办公室 B' })
  assert.ok(roomB.ok)
  const memberB = rooms.addMember(roomB.room.id, { role: 'leader', displayName: 'ada', agentId: 'ag_ada' })
  assert.ok(memberB.ok)
  delivery.subscribe({ agentId: 'ag_ada', memberId: memberA.member.id, roomId: roomA.room.id })
  return { delivery, rooms, roomA: roomA.room.id, memberA: memberA.member.id, roomB: roomB.room.id, memberB: memberB.member.id }
}

test('delivery 对话流锁：锁住后不能切房间/离开', (t) => {
  const { delivery, roomA, memberA } = setup(t)
  const lock = delivery.lock({
    agentId: 'ag_ada',
    roomId: roomA,
    reason: 'acceptance:ac_1 待老板裁决',
  })
  assert.equal(lock.roomId, roomA)
  assert.equal(delivery.lockState('ag_ada')?.reason, 'acceptance:ac_1 待老板裁决')

  assert.throws(() => delivery.leave('ag_ada'), (error) => error instanceof DeliveryLockError && error.code === 'LOCKED')
  // 同房间重复订阅允许，锁不重置。
  delivery.subscribe({ agentId: 'ag_ada', memberId: memberA, roomId: roomA })
  assert.equal(delivery.lockState('ag_ada')?.roomId, roomA)
})

test('delivery 对话流锁：只有 boss 能解锁', (t) => {
  const { delivery, roomA, roomB, memberB } = setup(t)
  delivery.lock({ agentId: 'ag_ada', roomId: roomA, reason: 'acceptance:ac_2' })

  assert.throws(
    () => delivery.unlock({ agentId: 'ag_ada', actor: 'system' }),
    (error) => error instanceof DeliveryLockError && error.code === 'LOCK_FORBIDDEN',
  )
  // 普通 agent 没有解锁入口；这里用 system 角色模拟非 boss 调用。
  assert.equal(delivery.lockState('ag_ada')?.roomId, roomA)

  const unlocked = delivery.unlock({ agentId: 'ag_ada', actor: 'boss' })
  assert.equal(unlocked.unlocked, true)
  assert.equal(delivery.lockState('ag_ada'), null)

  // 解锁后可以切房间、可以离开。
  delivery.subscribe({ agentId: 'ag_ada', memberId: memberB, roomId: roomB })
  assert.equal(delivery.current('ag_ada')?.roomId, roomB)
  assert.equal(delivery.leave('ag_ada').found, true)
})

test('delivery 对话流锁：没有订阅不能锁；锁定状态随订阅切回保留', (t) => {
  const { delivery, roomA } = setup(t)
  assert.throws(
    () => delivery.lock({ agentId: 'ag_missing', roomId: roomA, reason: 'x' }),
    (error) => error instanceof DeliveryLockError && error.code === 'LOCKED',
  )
  delivery.lock({ agentId: 'ag_ada', roomId: roomA, reason: 'acceptance:ac_3' })
  // 锁只允许留在锁定房间；同房间重复订阅不重置锁。
  delivery.subscribe({ agentId: 'ag_ada', memberId: delivery.current('ag_ada')!.memberId, roomId: roomA })
  assert.equal(delivery.lockState('ag_ada')?.reason, 'acceptance:ac_3')
})
