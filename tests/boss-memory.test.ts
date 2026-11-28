import assert from 'node:assert/strict'
import test from 'node:test'
import { addBossMemory, listBossMemories, summarizeBossMemories, updateBossMemory } from '../modules/boss-memory/index.ts'
import { openStore } from '../platform/store.ts'

function setup(t: test.TestContext) {
  const store = openStore(':memory:')
  t.after(() => store.close())
  return store
}

test('boss memory：新增、读取、摘要只含 active', (t) => {
  const store = setup(t)
  const first = addBossMemory(store, { projectId: 'p1', category: '期望', text: '老板期望第一屏看到结余', evidence: ['msg_1'], importance: 5, updatedBy: 'leader' })
  assert.equal(first.status, 'active')
  assert.deepEqual(first.evidence, ['msg_1'])
  assert.equal(first.importance, 5)
  addBossMemory(store, { projectId: 'p2', category: '期望', text: '另一个项目' })
  const memories = listBossMemories(store, 'p1')
  assert.equal(memories.length, 1)
  assert.equal(summarizeBossMemories(memories).summary.includes('第一屏'), true)
})

test('boss memory：supersede 创建新条目并让旧条目失效', (t) => {
  const store = setup(t)
  const old = addBossMemory(store, { projectId: 'p1', category: '目标', text: '三个人各自记账' })
  const result = updateBossMemory(store, { id: old.id, text: '邀请码加入，最多 6 人', supersede: true, evidence: ['msg_2'], updatedBy: 'curator' })
  assert.equal(result.deleted, false)
  assert.equal(result.supersededId, old.id)
  assert.equal(result.memory?.status, 'active')
  assert.equal(result.memory?.supersedesId, old.id)
  assert.equal(result.memory?.text, '邀请码加入，最多 6 人')
  const active = listBossMemories(store, 'p1')
  assert.equal(active.length, 1)
  assert.equal(active[0]?.id, result.memory?.id)
  const all = listBossMemories(store, 'p1', { includeSuperseded: true })
  assert.equal(all.length, 2)
  assert.equal(all.some((item) => item.status === 'superseded'), true)
})

test('boss memory：已失效条目不能再次 supersede', (t) => {
  const store = setup(t)
  const old = addBossMemory(store, { projectId: 'p1', category: '目标', text: '旧目标' })
  const first = updateBossMemory(store, { id: old.id, text: '新目标', supersede: true })
  assert.throws(
    () => updateBossMemory(store, { id: old.id, text: '又改', supersede: true }),
    /已经失效/,
  )
  assert.equal(first.memory?.status, 'active')
})
