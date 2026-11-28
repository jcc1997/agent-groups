import assert from 'node:assert/strict'
import test from 'node:test'
import { createNameGenerator } from '../platform/names.ts'

test('英文代号：compadre 生成两段式小写名字', () => {
  const generator = createNameGenerator()
  for (let index = 0; index < 10; index += 1) {
    const name = generator.next()
    assert.match(name, /^[a-z]+-[a-z]+$/, name)
  }
})

test('英文代号：避让已占用的名字', () => {
  const taken = ['brave-otter', 'calm-panda']
  const generator = createNameGenerator(() => taken)
  for (let index = 0; index < 20; index += 1) {
    const name = generator.next()
    assert.ok(!taken.includes(name), `${name} 不应重复`)
    taken.push(name)
  }
  assert.equal(new Set(taken).size, taken.length)
})
