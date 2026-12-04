import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawnSync } from 'node:child_process'
import { ROOT, cliCall, spawnHubProcess, sqliteAvailable, waitUntil } from './support.mjs'

const hasSqlite = await sqliteAvailable()
const skip = hasSqlite ? false : 'node:sqlite 不可用（需要 Node ≥ 22.5；用 bash scripts/test-hub.sh 跑）'
const CLI = path.join(ROOT, 'cli', 'ag.mjs')

function runCli(env, args, timeout = 90_000, extraEnv = {}) {
  return spawnSync(process.execPath, [CLI, ...args], {
    env: { ...process.env, AG_HOME: env.homeDir, AG_HUB_SOCKET: env.socketPath, NO_COLOR: '1', ...extraEnv },
    encoding: 'utf8',
    timeout,
    maxBuffer: 32 * 1024 * 1024,
  })
}

test('CLI：ag agent start 用该 agent 自己的 token 重新拉起并 ready（token bug 回归）', { skip }, async (t) => {
  // 注意：CLI 用 spawnSync 调起，会阻塞本进程事件循环；所以 hub 必须是独立子进程。
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-cli-test-'))
  const hub = await spawnHubProcess({ homeDir })
  const env = { homeDir: hub.homeDir, socketPath: hub.socketPath, token: hub.token }
  t.after(async () => {
    try {
      await hub.stop()
    } catch {
      /* ignore */
    }
    fs.rmSync(homeDir, { recursive: true, force: true })
  })

  // 1) 首次 add（stub Host），拿到 pid 并确认 ready
  const addResult = runCli(env, ['agent', 'add', '--role', 'leader', '--name', 'A', '--stub', '--json'], 60_000)
  assert.equal(addResult.status, 0, `agent add 失败：\n${addResult.stderr}`)
  const added = JSON.parse(addResult.stdout.trim())
  assert.equal(added.ok, true)
  assert.equal(added.agent.ready, true)
  assert.ok(added.agent.pid > 0, 'stub Host 有 pid')

  // 2) 杀掉 stub Host，等 hub 把它标成掉线（agent 注册仍在）
  process.kill(added.agent.pid, 'SIGTERM')
  await waitUntil(
    async () => {
      const status = await cliCall(env.socketPath, env.token, 'status')
      const agent = status.agents.find((item) => item.name === 'A')
      return agent && agent.connected === false ? agent : null
    },
    { timeoutMs: 10_000, label: 'stub Host 掉线' },
  )

  // 3) ag agent start：修复前会把 hub CLI token 当 agent token 传给 launcher，
  //    driver hello 必然 UNAUTHORIZED、这里会 20s 超时失败。
  const startResult = runCli(env, ['agent', 'start', '--name', 'A', '--stub', '--json'], 90_000)
  assert.equal(startResult.status, 0, `agent start 失败（token bug？）：\nstdout:\n${startResult.stdout}\nstderr:\n${startResult.stderr}`)
  const started = JSON.parse(startResult.stdout.trim())
  assert.equal(started.ok, true)
  assert.equal(started.agent.ready, true, 'agent start 后必须 ready')

  // 4) hub 侧确实是「同一个 agent 用它的 token 重新 hello 成功」
  const status = await cliCall(env.socketPath, env.token, 'status')
  const agent = status.agents.find((item) => item.name === 'A')
  assert.equal(agent.connected, true)
  assert.equal(agent.ready, true)
  const credentials = await cliCall(env.socketPath, env.token, 'agent.token', { ref: 'A' })
  assert.notEqual(credentials.token, env.token, 'agent token 不能等于 hub CLI token')

  // 5) 清理：删 agent（默认 kill Host）
  const removeResult = runCli(env, ['agent', 'rm', '--name', 'A', '--json'], 20_000)
  assert.equal(removeResult.status, 0, `agent rm 失败：\n${removeResult.stderr}`)
  const remaining = await cliCall(env.socketPath, env.token, 'agent.list')
  assert.equal(remaining.agents.length, 0)
})

const CLI_MODULE = path.join(ROOT, 'cli', 'ag.mjs')

test('CLI 单元：--web 参数映射 / ready.json web 字段 / 日志脱敏 helper', () => {
  return import(CLI_MODULE).then((cli) => {
    // 1) 脱敏：webToken / ?token= / sk-* 都不能原样留下
    const sample =
      '{"event":"ready","webToken":"deadbeefcafebabe","webUrl":"http://127.0.0.1:58418/?token=deadbeefcafebabe"} ' +
      'sk-abcdef1234567890 oc_sk_abcd1234567890'
    const redacted = cli.redactSecrets(sample)
    assert.equal(redacted.includes('deadbeefcafebabe'), false)
    assert.equal(redacted.includes('<redacted>'), true)
    assert.equal(/sk-abcdef1234567890/.test(redacted), false)
    assert.equal(/oc_sk_abcd1234567890/.test(redacted), false)

    // 2) 参数解析
    const parsed = cli.parseArgv(['agent', 'add', '--web', '--web-port', '58418'])
    assert.equal(parsed.flags.web, true)
    assert.equal(parsed.flags.webPort, '58418')
    assert.equal(cli.wantsWeb({ web: true }), true)

    // 3) ready.json → web 信息（不返回 token）
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-web-info-'))
    fs.writeFileSync(
      path.join(dir, 'ready.json'),
      JSON.stringify({
        agentId: 'a_W',
        sessionId: 's-1',
        web: true,
        webUrl: 'http://127.0.0.1:58418/?token=abc',
        webPort: 58418,
        webProfile: 'ag-web',
        webPortSource: 'explicit',
        webToken: 'abc',
      }),
    )
    const info = cli.readWebInfo(dir)
    assert.equal(info.url, 'http://127.0.0.1:58418/?token=abc')
    assert.equal(info.port, 58418)
    assert.equal(info.profile, 'ag-web')
    assert.equal(info.portSource, 'explicit')
    assert.equal('webToken' in info, false, 'helper 不返回 webToken')
    assert.equal(cli.readWebInfo(path.join(dir, 'nope')), null)
    fs.rmSync(dir, { recursive: true, force: true })

    // 4) launch 参数透传
    const agent = { agentId: 'a_W', name: 'W', agentDir: '/tmp/a_W', token: 'tok', sessionId: null }
    const plan = cli.agentLaunchPlan(agent, { web: true, webPort: '58418' }, '/tmp/home', '/tmp/hub.sock')
    assert.equal(plan.web, true)
    assert.ok(plan.args.includes('--web'))
    const portIndex = plan.args.indexOf('--web-port')
    assert.ok(portIndex > 0)
    assert.equal(plan.args[portIndex + 1], '58418')

    const plainPlan = cli.agentLaunchPlan(agent, {}, '/tmp/home', '/tmp/hub.sock')
    assert.equal(plainPlan.args.includes('--web'), false, '不带 --web 时行为不变')

    // 5) 非法组合/参数
    assert.throws(
      () => cli.agentLaunchPlan(agent, { stub: true, web: true }, '/tmp/home', '/tmp/hub.sock'),
      (error) => error.code === 'WEB_UNSUPPORTED',
    )
    assert.throws(
      () => cli.agentLaunchPlan(agent, { web: true, webPort: 'abc' }, '/tmp/home', '/tmp/hub.sock'),
      (error) => error.code === 'BAD_ARG',
    )
  })
})

test('CLI：--web 透传 / webUrl 打印一次并入库 / 列表不暴露 token / 日志 0600+脱敏 / 重启后 web 记录仍在', { skip }, async (t) => {
  const homeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-cli-web-'))
  let hub = await spawnHubProcess({ homeDir })
  const env = { homeDir: hub.homeDir, socketPath: hub.socketPath, token: hub.token }
  t.after(async () => {
    try {
      await hub.stop()
    } catch {
      /* ignore */
    }
    fs.rmSync(homeDir, { recursive: true, force: true })
  })
  const fakeLauncher = path.join(ROOT, 'hub', 'dev-fixtures', 'fake-launcher.mjs')
  const extraEnv = { AG_DRIVER_LAUNCH: fakeLauncher }

  // 1) ag agent add --web --web-port：透传 + ready 后打印 webUrl
  const addResult = runCli(
    env,
    ['agent', 'add', '--role', 'leader', '--name', 'W', '--web', '--web-port', '58418', '--json'],
    120_000,
    extraEnv,
  )
  assert.equal(addResult.status, 0, `agent add --web 失败：\n${addResult.stderr}`)
  const added = JSON.parse(addResult.stdout.trim())
  assert.equal(added.ok, true)
  assert.ok(added.web?.url?.startsWith('http://127.0.0.1:58418/?token='), `webUrl=${added.web?.url}`)
  assert.equal(added.web.port, 58418)
  const webToken = new URL(added.web.url).searchParams.get('token')
  assert.ok(webToken && webToken.length >= 16)

  // 2) 参数确实透传给了 launcher
  const launchArgs = JSON.parse(fs.readFileSync(path.join(homeDir, 'agents', 'a_W', 'fake-launch-args.json'), 'utf8'))
  assert.ok(launchArgs.includes('--web'))
  assert.ok(launchArgs.includes('--web-port'))
  assert.equal(launchArgs[launchArgs.indexOf('--web-port') + 1], '58418')

  // 3) hub 记录：列表/查询默认只有端口和可用状态，没有 token/URL
  const list = await cliCall(env.socketPath, env.token, 'agent.list')
  const listed = list.agents.find((agent) => agent.name === 'W')
  assert.equal(listed.web.enabled, true)
  assert.equal(listed.web.port, 58418)
  assert.equal(listed.web.available, true)
  assert.equal('url' in listed.web, false, '默认序列化不能带 webUrl')
  const gotPlain = await cliCall(env.socketPath, env.token, 'agent.get', { ref: 'W' })
  assert.equal('url' in gotPlain.agent.web, false)
  const gotToken = await cliCall(env.socketPath, env.token, 'agent.get', { ref: 'W', withToken: true })
  assert.equal(gotToken.agent.web.url, added.web.url, 'withToken 才能拿到 webUrl')

  // 3b) 只接受 loopback 的 webUrl（dsh web 只绑 127.0.0.1）
  await assert.rejects(
    cliCall(env.socketPath, env.token, 'agent.setWeb', { ref: 'W', webUrl: 'http://example.com/?token=x' }),
    (error) => error.code === 'BAD_ARG',
  )

  // 4) ag agents 列表：显示端口、不出现 token
  const agentsJsonResult = runCli(env, ['agents', '--json'])
  assert.equal(agentsJsonResult.status, 0)
  const agentsJson = JSON.parse(agentsJsonResult.stdout.trim())
  const listedJson = agentsJson.agents.find((agent) => agent.name === 'W')
  assert.equal(listedJson.web.port, 58418)
  assert.equal('url' in listedJson.web, false)
  const agentsHuman = runCli(env, ['agents'])
  assert.equal(agentsHuman.status, 0)
  assert.ok(agentsHuman.stdout.includes(':58418'), '列表显示 web 端口')
  assert.equal(agentsHuman.stdout.includes(webToken), false, '列表不能出现 web token')

  // 5) ag agent show：默认隐藏 webUrl，--with-token 才显示
  const showPlain = runCli(env, ['agent', 'show', '--name', 'W', '--json'])
  assert.equal(showPlain.status, 0)
  const plainAgent = JSON.parse(showPlain.stdout.trim())
  assert.equal('url' in plainAgent.web, false)
  const showToken = runCli(env, ['agent', 'show', '--name', 'W', '--with-token', '--json'])
  assert.equal(showToken.status, 0)
  const tokenAgent = JSON.parse(showToken.stdout.trim())
  assert.equal(tokenAgent.web.url, added.web.url)
  const showHuman = runCli(env, ['agent', 'show', '--name', 'W', '--with-token'])
  assert.ok(showHuman.stdout.includes('webUrl:'))
  assert.ok(showHuman.stdout.includes(added.web.url))

  // 6) 日志泄露防护：0600 + webToken/token= 已脱敏
  const logPath = path.join(homeDir, 'logs', 'a_W.real.log')
  const stat = fs.statSync(logPath)
  assert.equal(stat.mode & 0o777, 0o600, 'launcher 日志必须 0600')
  const logText = fs.readFileSync(logPath, 'utf8')
  assert.equal(logText.includes(webToken), false, '日志里不能有明文 webToken')
  assert.equal(logText.includes(`token=${webToken}`), false, '日志里不能有明文 token=')
  assert.ok(logText.includes('<redacted>'), '日志里应看到脱敏占位')

  // 7) hub 重启后 web 记录还在（URL 仍默认隐藏；Host 已随旧 hub 断开 → available=false）
  await hub.stop()
  hub = await spawnHubProcess({ homeDir })
  env.socketPath = hub.socketPath
  env.token = hub.token
  const afterList = await cliCall(env.socketPath, env.token, 'agent.list')
  const afterWeb = afterList.agents.find((agent) => agent.name === 'W')
  assert.equal(afterWeb.web.enabled, true, 'web 信息落库，重启后还在')
  assert.equal(afterWeb.web.port, 58418)
  assert.equal(afterWeb.web.available, false, '旧 Host 已断开 → available=false（不是 web 没了）')
  assert.equal('url' in afterWeb.web, false)

  // 8) agent rm 清干净
  const removeResult = runCli(env, ['agent', 'rm', '--name', 'W', '--json'])
  assert.equal(removeResult.status, 0, removeResult.stderr)
  assert.equal((await cliCall(env.socketPath, env.token, 'agent.list')).agents.length, 0)
})
