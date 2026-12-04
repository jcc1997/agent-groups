#!/usr/bin/env node
// 真 DSH 加载测试：用真 dsh 拉起一个独立 profile 的 Host，插件应真的被加载，
// 连上假 hub、hello/ready、注册 echo 工具与两个提示词 section，并支持 resume。
//
// 不调模型、不需要 API key。需要 dsh 在 PATH（或 DSH_BIN）。
// 运行：bash scripts/run-node.sh driver/test/dsh-load.test.mjs
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { FakeHub } from './fake-hub.mjs'
import { launchAgent } from '../launch.ts'
import { TOOL_NAMES } from '../plugin/index.js'

const checks = []
async function check(name, fn) {
  try {
    await fn()
    checks.push({ name, ok: true })
    console.log(`[check] PASS ${name}`)
  } catch (error) {
    checks.push({ name, ok: false })
    console.log(`[check] FAIL ${name} :: ${error instanceof Error ? (error.stack || error.message) : String(error)}`)
  }
}

async function waitFor(predicate, timeoutMs = 120000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (predicate()) return true
    await new Promise((resolve) => setTimeout(resolve, 50))
  }
  return false
}

function readJsonLines(file) {
  try {
    return fs
      .readFileSync(file, 'utf8')
      .split('\n')
      .filter(Boolean)
      .map((line) => {
        try {
          return JSON.parse(line)
        } catch {
          return null
        }
      })
      .filter(Boolean)
  } catch {
    return []
  }
}

const dshBin = process.env.DSH_BIN || 'dsh'
const version = spawnSync(dshBin, ['--version'], { encoding: 'utf8' })
if (version.error || version.status !== 0) {
  console.log(`[skip] 找不到可用的 dsh（${dshBin}）：${version.error ? version.error.message : version.stderr}`)
  console.log('\nRESULT: SKIP (0/0)')
  process.exit(0)
}
console.log(`[info] dsh ${String(version.stdout).trim()} (${dshBin})`)

const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-dsh-load-'))
const agentDir = path.join(root, 'agents', 'ada')
const socketPath = path.join(root, 'hub.sock')
fs.mkdirSync(agentDir, { recursive: true })
const profilePatch = path.join(root, 'profile-patch.yml')
fs.writeFileSync(profilePatch, '# ag-test-profile-patch\n[]\n')
const profilePatchNext = path.join(root, 'profile-patch-next.yml')
fs.writeFileSync(profilePatchNext, '# ag-test-profile-patch-next\n[]\n')
const profilePatchTarget = path.join(agentDir, 'dsh-home', 'profiles', 'ag', 'cordis.patch.yml')
const agent = { id: 'a_dsh_load', name: 'ada', role: 'leader', agentDir }
const hub = new FakeHub({ socketPath, agentId: agent.id, token: 'dsh-load-token' })
let run = null

try {
  await hub.start()
  await check('真 DSH 拉起 Host 并与 hub 完成 hello/ready', async () => {
    run = await launchAgent({
      agent,
      hubSocket: socketPath,
      token: 'dsh-load-token',
      profilePatch,
      dshBin,
      timeoutMs: 120000,
      logger: (line) => console.error(`[launch] ${line}`),
    })
    assert.ok(run.pid > 0, 'launch 应返回 pid')
    assert.equal(run.socketReady, true)
    assert.equal(run.profilePatch?.seeded, true, '首启应把 profilePatch 预置进 profile')
    assert.equal(
      fs.readFileSync(path.join(agentDir, 'dsh-home', 'profiles', 'ag', 'cordis.patch.yml'), 'utf8'),
      fs.readFileSync(profilePatch, 'utf8'),
      'profile 的 cordis.patch.yml 应等于平台 patch',
    )
    const hello = await hub.waitForType('hello', 5000)
    assert.equal(hello.agentId, agent.id)
    assert.equal(hello.role, 'leader')
    assert.equal(hello.protocol, 1)
    const ready = await hub.waitForType('ready', 5000)
    assert.equal(ready.agentId, agent.id)
    assert.equal(ready.sessionId, run.sessionId)
    assert.equal(ready.resumed, false)
    assert.ok(fs.existsSync(path.join(agentDir, 'ready.json')), 'ready.json 应由真 Host 里的插件写出')

    const profileManifest = JSON.parse(
      fs.readFileSync(path.join(agentDir, 'dsh-home', 'profiles', 'ag', 'package.json'), 'utf8'),
    )
    const bundles = profileManifest?.dsh?.profile?.bundles ?? []
    assert.ok(bundles.includes('ag-driver-host'), `profile bundles 应包含驱动插件：${JSON.stringify(bundles)}`)
    assert.ok(bundles.includes('@deepseek-ai/dsh-base'), `profile 应基于 dsh-base：${JSON.stringify(bundles)}`)
  })

  await check('真 DSH 接受了插件注册的平台工具与两个提示词 section', async () => {
    const logFile = path.join(agentDir, 'plugin.jsonl')
    const records = readJsonLines(logFile)
    const tools = records.filter((record) => record.kind === 'tool/registered').map((record) => record.tool)
    assert.deepEqual(tools, TOOL_NAMES, `插件日志里的工具注册：${JSON.stringify(tools)}`)
    const sections = records
      .filter((record) => record.kind === 'prompt/section-registered')
      .map((record) => record.name)
    assert.deepEqual(sections, ['ag:platform', 'ag:role'])
    const readyOk = records.find((record) => record.kind === 'hub/ready-ok')
    assert.ok(readyOk, '插件日志应有 hub/ready-ok')
    const created = records.find((record) => record.kind === 'agent/created')
    assert.ok(created, '插件应真实创建 DSH 会话')
    // token 不落日志。
    assert.equal(fs.readFileSync(logFile, 'utf8').includes('dsh-load-token'), false, 'token 不得进入 plugin.jsonl')
  })

  await check('SIGTERM 后 Host 退出，ready 标记被清理', async () => {
    const pid = run.pid
    const result = await run.stop()
    assert.ok(result === 'sigterm' || result === 'not-running')
    assert.ok(await waitFor(() => !isAlive(pid), 5000), 'Host 应退出')
    assert.equal(fs.existsSync(path.join(agentDir, 'ready.json')), false, '插件卸载应删除 ready.json')
  })

  await check('profile patch 已存在时不覆盖，并用同一 sessionId 重启走真 DSH resume', async () => {
    const sessionId = run.sessionId
    const readyCount = hub.ofType('ready').length
    // 模拟 profile 里已有 DSH 自己 reconcile 出来的 patch：重启时不得被平台 patch 覆盖。
    const sentinel = '# sentinel-do-not-overwrite\n[]\n'
    fs.writeFileSync(profilePatchTarget, sentinel)
    const launchLogs = []
    const second = await launchAgent({
      agent,
      hubSocket: socketPath,
      token: 'dsh-load-token',
      sessionId,
      profilePatch: profilePatchNext,
      dshBin,
      timeoutMs: 120000,
      logger: (line) => {
        launchLogs.push(line)
        console.error(`[launch] ${line}`)
      },
    })
    run = second
    assert.equal(second.profilePatch?.seeded, false, '已存在 cordis.patch.yml 时不应再写入')
    assert.equal(fs.readFileSync(profilePatchTarget, 'utf8'), sentinel, '已存在的 profile patch 不得被覆盖')
    assert.ok(launchLogs.some((line) => line.includes('跳过')), `跳过写入应有日志：${JSON.stringify(launchLogs)}`)
    assert.equal(second.sessionId, sessionId)
    assert.equal(second.resumed, true)
    assert.ok(await waitFor(() => hub.ofType('ready').length > readyCount, 5000), '应收到第二次 ready')
    const latest = hub.ofType('ready').at(-1)
    assert.equal(latest.sessionId, sessionId)
    assert.equal(latest.resumed, true)
    const records = readJsonLines(path.join(agentDir, 'plugin.jsonl'))
    assert.ok(records.some((record) => record.kind === 'agent/resumed'), '插件日志应有 agent/resumed')
  })
} finally {
  if (run) {
    try {
      await run.stop()
    } catch {}
  }
  await hub.stop().catch(() => {})
  fs.rmSync(root, { recursive: true, force: true })
}

function isAlive(pid) {
  try {
    process.kill(pid, 0)
    return true
  } catch {
    return false
  }
}

const failed = checks.filter((item) => !item.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? 0 : 1)
