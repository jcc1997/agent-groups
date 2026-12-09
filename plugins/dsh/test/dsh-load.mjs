#!/usr/bin/env node
// Real-DSH load smoke for plugins/dsh: verifies the documented install form
// (`dsh plugin --profile ag add <abs plugin dir>`) and that a real DSH Host
// loads the bundle, completes hello/ready against a fake hub, and resumes the
// persisted session on the next start.
//
// It never sends `deliver`, so no model request or credential is needed.
//
// Run: node plugins/dsh/test/dsh-load.mjs        (requires `dsh` on PATH or DSH_BIN)
// Skipped (exit 0) when dsh is not installed.
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { FakeHub } from './fake-hub.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const PLUGIN_DIR = path.resolve(HERE, '..')
const AGENT_ID = 'a_dsh_smoke'
const TOKEN = 'smoke-agent-token-0123456789'
const dshBin = process.env.DSH_BIN || 'dsh'

const checks = []
function check(name, fn) {
  return (async () => {
    try {
      await fn()
      checks.push({ name, ok: true })
      console.log(`[check] PASS ${name}`)
    } catch (error) {
      checks.push({ name, ok: false })
      console.log(`[check] FAIL ${name} :: ${error instanceof Error ? (error.stack || error.message) : String(error)}`)
    }
  })()
}

async function waitFor(predicate, timeoutMs = 90000, intervalMs = 50) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (predicate()) return true
    await new Promise((resolve) => setTimeout(resolve, intervalMs))
  }
  return false
}

function readJson(file) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

const version = spawnSync(dshBin, ['--version'], { encoding: 'utf8' })
if (version.error || version.status !== 0) {
  console.log(`[skip] 找不到可用的 dsh（${dshBin}）：${version.error ? version.error.message : version.stderr}`)
  process.exit(0)
}
console.log(`[info] dsh ${String(version.stdout).trim()} (${dshBin})`)
console.log(`[info] plugin dir ${PLUGIN_DIR}`)

const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-dsh-plugin-load-'))
const dshHome = path.join(root, 'dsh-home')
const agentDir = path.join(root, 'agents', AGENT_ID)
const socketPath = path.join(root, 'hub.sock')
const readyFile = path.join(agentDir, 'ready.json')
const pluginLog = path.join(agentDir, 'plugin.log')
const hostLog = path.join(root, 'host.log')
fs.mkdirSync(agentDir, { recursive: true, mode: 0o700 })

function hostEnv(extra = {}) {
  const env = { ...process.env }
  for (const key of Object.keys(env)) if (key.startsWith('AG_')) delete env[key]
  delete env.DSH_PROFILE
  delete env.DSH_PROFILE_DIR
  delete env.DSH_AGENT_PRESET
  return {
    ...env,
    DSH_HOME: dshHome,
    DSH_AGENTS_HOME: path.join(dshHome, 'agents-home'),
    AG_HUB_SOCKET: socketPath,
    AG_AGENT_ID: AGENT_ID,
    AG_AGENT_TOKEN: TOKEN,
    AG_AGENT_DIR: agentDir,
    AG_CWD: path.join(agentDir, 'work'),
    AG_READY_FILE: readyFile,
    AG_PLUGIN_LOG: pluginLog,
    AG_PROTOCOL: '1',
    AG_PLUGIN_QUIET: '1',
    ...extra,
  }
}

function installPlugin() {
  const list = spawnSync(dshBin, ['plugin', '--profile', 'ag', 'list'], {
    env: hostEnv(),
    encoding: 'utf8',
    timeout: 180000,
  })
  console.log(`[info] profile init exit=${list.status} ${(list.stderr || '').trim().split('\n').slice(0, 2).join(' | ')}`)
  const add = spawnSync(dshBin, ['plugin', '--profile', 'ag', 'add', PLUGIN_DIR], {
    env: hostEnv(),
    encoding: 'utf8',
    timeout: 240000,
  })
  console.log(`[info] plugin add exit=${add.status}`)
  if (add.status !== 0) {
    console.log(`[info] add stdout: ${(add.stdout || '').trim().slice(0, 800)}`)
    console.log(`[info] add stderr: ${(add.stderr || '').trim().slice(0, 800)}`)
  }
  return add
}

let host = null
const hub = new FakeHub({ socketPath, agentId: AGENT_ID, token: TOKEN })
let sessionId = ''

function startHost(extraEnv = {}) {
  const out = fs.openSync(hostLog, 'a')
  const child = spawn(dshBin, ['--profile', 'ag'], {
    cwd: root,
    env: hostEnv(extraEnv),
    stdio: ['ignore', out, out],
  })
  fs.closeSync(out)
  return child
}

async function stopHost(child) {
  if (!child || child.exitCode !== null) return
  const exited = new Promise((resolve) => child.once('exit', resolve))
  child.kill('SIGTERM')
  const timedOut = await Promise.race([
    exited.then(() => false),
    new Promise((resolve) => setTimeout(() => resolve(true), 15000)),
  ])
  if (timedOut) {
    console.log('[warn] Host 未在 15s 内退出，SIGKILL')
    child.kill('SIGKILL')
    await exited.catch(() => undefined)
  }
}

try {
  await hub.start()

  await check('profile 初始化 + dsh plugin add 安装 bundle（文档安装形态）', async () => {
    const add = installPlugin()
    assert.equal(add.status, 0, `dsh plugin add 退出码 ${add.status}`)
    const profileManifest = readJson(path.join(dshHome, 'profiles', 'ag', 'package.json'))
    assert.ok(profileManifest, 'profile package.json 应存在')
    assert.ok(
      profileManifest.dsh?.profile?.bundles?.includes('ag-dsh-host'),
      `bundles 应包含 ag-dsh-host：${JSON.stringify(profileManifest.dsh?.profile?.bundles)}`,
    )
    const installed = readJson(path.join(dshHome, 'profiles', 'ag', 'node_modules', 'ag-dsh-host', 'package.json'))
    assert.ok(installed, 'node_modules/ag-dsh-host 应可读')
    console.log(`[info] installed ${installed.name}@${installed.version} bundles=${JSON.stringify(profileManifest.dsh.profile.bundles)}`)
  })

  await check('真 DSH Host 完成 hello → hello_result → ready → ready_result，并写 ready.json', async () => {
    host = startHost()
    const ok = await waitFor(() => hub.ofType('hello').length > 0 && hub.ofType('ready').length > 0, 120000)
    if (!ok) {
      throw new Error(`未完成握手；host.log 尾部：\n${fs.readFileSync(hostLog, 'utf8').slice(-2000)}`)
    }
    const hello = hub.ofType('hello')[0]
    assert.equal(hello.agentId, AGENT_ID)
    assert.equal(hello.token, TOKEN)
    assert.equal(hello.protocol, 1)
    const ready = hub.ofType('ready')[0]
    assert.equal(ready.runtime, 'dsh')
    assert.equal(ready.resumed, false)
    assert.ok(ready.sessionId, 'ready.sessionId 必填')
    sessionId = ready.sessionId
    assert.equal(await waitFor(() => readJson(readyFile) !== null, 15000), true, 'ready.json 应写出')
    const marker = readJson(readyFile)
    assert.equal(marker.sessionId, sessionId)
  })

  await check('SIGTERM 优雅退出并清理 ready 标记 / live agent', async () => {
    await stopHost(host)
    host = null
    assert.equal(await waitFor(() => readJson(readyFile) === null, 15000), true, 'ready.json 应被插件清理')
  })

  await check('带 AG_SESSION_ID 重启：resume 成功（ready.resumed=true，同一 sessionId）', async () => {
    host = startHost({ AG_SESSION_ID: sessionId })
    const ok = await waitFor(
      () => hub.ofType('ready').some((frame) => frame.sessionId === sessionId && frame.resumed === true),
      120000,
    )
    if (!ok) {
      throw new Error(`未观察到 resumed ready；host.log 尾部：\n${fs.readFileSync(hostLog, 'utf8').slice(-2000)}`)
    }
    assert.equal(hub.ofType('hello').length >= 2, true, '重启后应重新 hello')
  })
} finally {
  if (host) await stopHost(host)
  await hub.stop()
  const failed = checks.filter((entry) => !entry.ok).length
  console.log(`\nRESULT: ${checks.length - failed}/${checks.length} checks passed`)
  if (failed > 0 || process.env.AG_KEEP_TMP === '1') {
    console.log(`[info] 现场保留：${root}`)
  } else {
    fs.rmSync(root, { recursive: true, force: true })
  }
  process.exitCode = failed > 0 ? 1 : 0
}
