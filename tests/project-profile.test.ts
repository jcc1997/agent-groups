import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { disposeKnowledge, initKnowledge, readProjectProfile, writeProjectProfile } from '../modules/work/knowledge.ts'
import { openStore } from '../platform/store.ts'

test('项目 profile：知识库单文件覆盖读写', (t) => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-profile-'))
  const store = openStore(':memory:')
  initKnowledge(store, { rootDir: root })
  t.after(() => {
    disposeKnowledge()
    store.close()
    fs.rmSync(root, { recursive: true, force: true })
  })
  assert.equal(readProjectProfile('p1'), null)
  const first = writeProjectProfile({ projectId: 'p1', agentId: 'a1', text: '# Profile\n目标：家庭记账' })
  assert.equal(first.path, 'profile.md')
  const read = readProjectProfile('p1')
  assert.equal(read?.text.trim(), '# Profile\n目标：家庭记账')
  writeProjectProfile({ projectId: 'p1', agentId: 'a1', text: '# Profile\n目标：家庭记账 + 预算' })
  assert.equal(readProjectProfile('p1')?.text.includes('预算'), true)
  assert.throws(
    () => writeProjectProfile({ projectId: 'p1', agentId: 'a1', text: 'x'.repeat(9000) }),
    /上限/,
  )
})
