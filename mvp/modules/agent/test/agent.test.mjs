#!/usr/bin/env node
// modules/agent 的模块级自测：不需要 dsh、不需要 hub。
// 运行：bash scripts/run-node.sh modules/agent/test/agent.test.mjs
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { openStore } from '../../../platform/store.ts'
import {
  AgentError,
  createAgent,
  deleteAgent,
  findAgent,
  findAgentByName,
  getAgent,
  getAgentConfig,
  listAgents,
  listSubordinates,
  setAgentSession,
  setAgentStatus,
  updateAgentConfig,
  writeAgentConfig,
} from '../index.ts'

const checks = []
function check(name, fn, detail = '') {
  try {
    fn()
    checks.push({ name, ok: true })
    console.log(`[check] PASS ${name}${detail ? ` :: ${detail}` : ''}`)
  } catch (error) {
    checks.push({ name, ok: false })
    console.log(`[check] FAIL ${name} :: ${error instanceof Error ? error.message : String(error)}`)
  }
}

function expectError(fn, code) {
  try {
    fn()
  } catch (error) {
    assert.ok(error instanceof AgentError, `应抛 AgentError，实际 ${error && error.constructor && error.constructor.name}`)
    assert.equal(error.code, code)
    assert.equal(typeof error.message, 'string')
    return error
  }
  throw new Error(`应抛 ${code}，实际没有抛错`)
}

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-agent-module-'))
const store = openStore(path.join(home, 'hub.db'))
let leader
let niuma

try {
  check('初始没有 agent', () => assert.deepEqual(listAgents(store), []))

  check('创建 leader 记录与目录', () => {
    leader = createAgent(store, { name: 'ada', role: 'leader' })
    assert.equal(leader.role, 'leader')
    assert.equal(leader.status, 'starting')
    assert.equal(leader.sessionId, undefined)
    assert.equal(leader.agentDir, path.join(home, 'agents', 'ada'))
    assert.ok(fs.existsSync(leader.agentDir), 'agent 目录不存在')
    assert.ok(fs.statSync(leader.agentDir).isDirectory())
    assert.ok(fs.existsSync(path.join(leader.agentDir, 'work')), 'work 目录不存在')
    assert.ok(fs.existsSync(path.join(leader.agentDir, 'AGENTS.md')), 'AGENTS.md 不存在')
    const text = fs.readFileSync(path.join(leader.agentDir, 'AGENTS.md'), 'utf8')
    assert.match(text, /leader/)
    assert.deepEqual(getAgentConfig(store, leader.id), {})
  })

  check('名字重复（含大小写）被拒', () => {
    expectError(() => createAgent(store, { name: 'ada', role: 'leader' }), 'AGENT_NAME_TAKEN')
    expectError(() => createAgent(store, { name: 'ADA', role: 'leader' }), 'AGENT_NAME_TAKEN')
    assert.equal(listAgents(store).length, 1, '冲突创建不应留下记录')
    assert.equal(fs.readdirSync(path.join(home, 'agents')).length, 1, '冲突创建不应留下目录')
  })

  check('非法名字被拒', () => {
    expectError(() => createAgent(store, { name: '', role: 'leader' }), 'AGENT_NAME_INVALID')
    expectError(() => createAgent(store, { name: 'a/b', role: 'leader' }), 'AGENT_NAME_INVALID')
    expectError(() => createAgent(store, { name: '.hidden', role: 'leader' }), 'AGENT_NAME_INVALID')
    expectError(() => createAgent(store, { name: 'x'.repeat(65), role: 'leader' }), 'AGENT_NAME_INVALID')
  })

  check('非法角色被拒', () => {
    expectError(() => createAgent(store, { name: 'badrole', role: 'boss' }), 'AGENT_ROLE_INVALID')
  })

  check('niuma 必须有 leader', () => {
    expectError(() => createAgent(store, { name: 'worker0', role: 'niuma' }), 'AGENT_LEADER_REQUIRED')
    expectError(
      () => createAgent(store, { name: 'worker0', role: 'niuma', leaderId: 'missing' }),
      'AGENT_LEADER_INVALID',
    )
  })

  check('创建 niuma 并建立归属', () => {
    niuma = createAgent(store, {
      name: '小周',
      role: 'niuma',
      leaderId: leader.id,
      config: { model: { provider: 'deepseek-official', model: 'deepseek-flash' } },
    })
    assert.equal(niuma.role, 'niuma')
    assert.equal(niuma.leaderId, leader.id)
    assert.ok(fs.existsSync(niuma.agentDir))
    assert.deepEqual(getAgentConfig(store, niuma.id), {
      model: { provider: 'deepseek-official', model: 'deepseek-flash' },
    })
  })

  check('niuma 不能作为别人的上级', () => {
    expectError(
      () => createAgent(store, { name: 'worker1', role: 'niuma', leaderId: niuma.id }),
      'AGENT_LEADER_INVALID',
    )
  })

  check('查询 leader 的下属', () => {
    const subordinates = listSubordinates(store, leader.id)
    assert.equal(subordinates.length, 1)
    assert.equal(subordinates[0].id, niuma.id)
    expectError(() => listSubordinates(store, niuma.id), 'AGENT_LEADER_INVALID')
  })

  check('按 id/名字查询与未知 id', () => {
    assert.equal(findAgent(store, leader.id).name, 'ada')
    assert.equal(findAgent(store, 'missing'), undefined)
    assert.equal(findAgentByName(store, 'ADA').id, leader.id)
    expectError(() => getAgent(store, 'missing'), 'AGENT_NOT_FOUND')
  })

  check('状态流转与幂等', () => {
    assert.equal(setAgentStatus(store, leader.id, 'idle').status, 'idle')
    assert.equal(setAgentStatus(store, leader.id, 'idle').status, 'idle')
    assert.equal(setAgentStatus(store, leader.id, 'running').status, 'running')
    assert.equal(getAgent(store, leader.id).status, 'running')
    const error = expectError(() => setAgentStatus(store, leader.id, 'starting'), 'AGENT_BAD_STATUS')
    assert.match(error.hint, /idle/)
    expectError(() => setAgentStatus(store, leader.id, 'sleeping'), 'AGENT_BAD_STATUS')
  })

  check('记录与清空 sessionId', () => {
    assert.equal(setAgentSession(store, leader.id, 'sess-1').sessionId, 'sess-1')
    assert.equal(getAgent(store, leader.id).sessionId, 'sess-1')
    assert.equal(setAgentSession(store, leader.id, null).sessionId, undefined)
  })

  check('实例配置整体写 / 合并写 / 非法配置', () => {
    writeAgentConfig(store, niuma.id, { promptAppend: '多写测试' })
    assert.deepEqual(getAgentConfig(store, niuma.id), { promptAppend: '多写测试' })
    updateAgentConfig(store, niuma.id, { skills: ['e2e-testing'] })
    assert.deepEqual(getAgentConfig(store, niuma.id), {
      promptAppend: '多写测试',
      skills: ['e2e-testing'],
    })
    expectError(() => writeAgentConfig(store, niuma.id, []), 'AGENT_CONFIG_INVALID')
    expectError(() => writeAgentConfig(store, 'missing', {}), 'AGENT_NOT_FOUND')
  })

  check('列表过滤', () => {
    assert.equal(listAgents(store, { role: 'leader' }).length, 1)
    assert.equal(listAgents(store, { role: 'niuma' }).length, 1)
    assert.equal(listAgents(store, { status: 'running' }).length, 1)
    assert.equal(listAgents(store, { leaderId: leader.id }).length, 1)
    assert.equal(listAgents(store, { status: 'offline' }).length, 0)
  })

  check('有下属的 leader 不能删除', () => {
    expectError(() => deleteAgent(store, leader.id), 'AGENT_HAS_SUBORDINATES')
    assert.equal(findAgent(store, leader.id).id, leader.id, '拒绝后记录应保留')
  })

  check('默认删除保留目录', () => {
    const result = deleteAgent(store, niuma.id)
    assert.equal(result.removedDir, false)
    assert.equal(findAgent(store, niuma.id), undefined)
    assert.deepEqual(getAgentConfigFromDb(store, niuma.id), [])
    assert.ok(fs.existsSync(niuma.agentDir), '默认应保留目录')
    expectError(() => deleteAgent(store, niuma.id), 'AGENT_NOT_FOUND')
  })

  check('removeDir 删除目录，leader 可删', () => {
    const result = deleteAgent(store, leader.id, { removeDir: true, home })
    assert.equal(result.removedDir, true)
    assert.equal(fs.existsSync(leader.agentDir), false)
    assert.deepEqual(listAgents(store), [])
  })
} catch (error) {
  console.error(error)
  checks.push({ name: '测试执行', ok: false })
} finally {
  try {
    store.close()
  } catch {}
  fs.rmSync(home, { recursive: true, force: true })
}

function getAgentConfigFromDb(store, agentId) {
  return store.db.prepare('SELECT config FROM agent_configs WHERE agent_id = ?').all(agentId)
}

const failed = checks.filter((item) => !item.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? 0 : 1)
