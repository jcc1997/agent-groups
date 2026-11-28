/**
 * driver/test/e2e-host.mjs — end-to-end test of the REAL driver: a real DSH
 * Host process (installed driver bundle, isolated DSH_HOME + profile) talking
 * to a real unix-socket fake hub through driver/launch.mjs.
 *
 * It verifies what the fake-host suite cannot: the bundle installs into an
 * isolated profile, the Host activates the plugin, the plugin really registers
 * the five tools into a real DSH tool registry, create/resume works against a
 * real DSH session store, and the Host survives the launcher exiting.
 *
 * No model call is made (create + resume only), so it needs `dsh` on PATH but
 * no API key and burns no tokens. Run directly:
 *
 *   node driver/test/e2e-host.mjs
 *   node driver/test/run.mjs --e2e
 */
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { spawn } from 'node:child_process'
import { pathToFileURL, fileURLToPath } from 'node:url'
import { launch, stopHost, resolveDshBin, PLUGIN_DIR } from '../launch.mjs'
import { FakeHub, sleep } from './fake-hub.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const LAUNCH_CLI = path.join(HERE, '..', 'launch.mjs')

const CASE_TIMEOUT_MS = 240000

const readJson = (file) => {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

const fileMode = (file) => fs.statSync(file).mode & 0o777

/** Small HTTP probe (manual redirects so we can inspect the auth handshake). */
const fetchProbe = async (url, options = {}) => {
  const response = await fetch(url, { redirect: 'manual', signal: AbortSignal.timeout(8000), ...options })
  const body = await response.text()
  return { status: response.status, headers: response.headers, body }
}

const sleepUntil = async (fn, timeoutMs = 15000, label = 'condition') => {
  const deadline = Date.now() + timeoutMs
  for (;;) {
    if (await fn()) return true
    if (Date.now() > deadline) throw new Error(`timed out after ${timeoutMs}ms waiting for ${label}`)
    await sleep(100)
  }
}

const isAlive = (pid) => {
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return error && error.code === 'EPERM'
  }
}

function pluginLogLines(agentDir) {
  try {
    return fs.readFileSync(path.join(agentDir, 'plugin.jsonl'), 'utf8').trim().split('\n').filter(Boolean).map((line) => JSON.parse(line))
  } catch {
    return []
  }
}

/** Run the launch CLI asynchronously so the in-process fake hub keeps serving. */
function runLaunchCli(args) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [LAUNCH_CLI, ...args], { env: process.env })
    let stdout = ''
    let stderr = ''
    child.stdout.on('data', (chunk) => { stdout += chunk })
    child.stderr.on('data', (chunk) => { stderr += chunk })
    child.on('error', (error) => resolve({ code: null, signal: null, stdout, stderr: `${stderr}${error.message}` }))
    child.on('exit', (code, signal) => resolve({ code, signal, stdout, stderr }))
  })
}

/** Parse the CLI's one-JSON-object-per-line stdout. */
function parseCliEvents(stdout) {
  const events = []
  for (const line of String(stdout || '').split('\n')) {
    const text = line.trim()
    if (!text.startsWith('{')) continue
    try {
      events.push(JSON.parse(text))
    } catch {
      /* ignore non-JSON lines */
    }
  }
  return events
}

/**
 * Run the real-Host end-to-end checks through the shared `check` bookkeeping.
 * @param {{check:(name:string,ok:boolean,detail?:string)=>boolean}} helpers
 */
export async function runE2e({ check }) {
  const token = `e2e-token-${Date.now().toString(16)}`
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-e2e-'))
  const agentDir = path.join(root, 'agents', 'a_e2e')
  const hubSocket = path.join(root, 'hub.sock') // short path: macOS unix socket limit
  const hostPids = []
  let hub = null

  try {
    // --- 0. environment ----------------------------------------------------
    let dshBin = ''
    try {
      dshBin = resolveDshBin()
    } catch (error) {
      check('E2E.0 找到 dsh 可执行文件', false, String(error && error.message ? error.message : error))
      return
    }
    const version = await new Promise((resolve) => {
      try {
        const child = import('node:child_process').then(({ spawnSync }) => {
          const result = spawnSync(dshBin, ['--version'], { encoding: 'utf8' })
          resolve((result.stdout || '').trim() || `<failed: ${(result.stderr || '').trim()}>`)
        })
        child.catch(() => resolve('<spawn failed>'))
      } catch {
        resolve('<spawn failed>')
      }
    })

    hub = new FakeHub(hubSocket, { token })
    await hub.listen()

    const logger = (line) => console.log(`[e2e] ${line}`)
    const launchOptions = {
      agentId: 'a_e2e',
      agentName: 'E2E',
      agentDir,
      hubSocket,
      token,
      dshBin,
      logger,
      timeoutMs: CASE_TIMEOUT_MS,
    }

    // --- 1. first launch: cold profile install + create --------------------
    const first = await launch(launchOptions)
    hostPids.push(first.pid)

    check(
      'E2E.1 launch.mjs 输出 pid，Host 在 launcher resolve 后仍存活（detached）',
      Number.isInteger(first.pid) && first.pid > 0 && isAlive(first.pid),
      `pid=${first.pid} version=${version}`,
    )
    const hello = await hub.waitForType('hello', { timeoutMs: 10000 })
    check(
      'E2E.2 真实 Host 内插件连上 hub 并 hello（agentId/token/protocol；pid 是 Host 进程）',
      hello.frame.agentId === 'a_e2e' && hello.frame.token === token && hello.frame.protocol === 1 && hello.frame.pid === first.pid,
      JSON.stringify({ agentId: hello.frame.agentId, pid: hello.frame.pid, protocol: hello.frame.protocol }),
    )
    const ready1 = await hub.waitForType('ready', { timeoutMs: 15000 })
    check(
      'E2E.3 真实 Host 内 create() 成功并上报 ready（sessionId 非空、resumed=false）',
      typeof ready1.frame.sessionId === 'string' && ready1.frame.sessionId.startsWith('ag-a_e2e-') && ready1.frame.resumed === false,
      `sessionId=${ready1.frame.sessionId}`,
    )
    const readyFile1 = await new Promise((resolve) => {
      sleepUntil(() => fs.existsSync(path.join(agentDir, 'ready.json')), 10000, 'ready.json')
        .then(() => resolve(readJson(path.join(agentDir, 'ready.json'))))
        .catch(() => resolve(null))
    })
    check(
      'E2E.4 ready.json 由真实 Host 进程写出，pid/sessionId/dshHome 自证隔离',
      Boolean(readyFile1)
        && readyFile1.pid === first.pid
        && readyFile1.sessionId === ready1.frame.sessionId
        && typeof readyFile1.dshHome === 'string' && readyFile1.dshHome === path.join(agentDir, 'dsh-home'),
      JSON.stringify({ pid: readyFile1 && readyFile1.pid, dshHome: readyFile1 && readyFile1.dshHome }),
    )

    // --- 2. isolated profile really contains the bundle --------------------
    const profileDir = path.join(agentDir, 'dsh-home', 'profiles', 'ag')
    const profileManifest = readJson(path.join(profileDir, 'package.json'))
    const bundles = profileManifest?.dsh?.profile?.bundles || []
    check(
      'E2E.5 独立 DSH_HOME + 独立 profile：bundles = base + ag-driver-host，且装在 <agentDir>/dsh-home 下',
      bundles.includes('@deepseek-ai/dsh-base') && bundles.includes('ag-driver-host') && profileDir.startsWith(agentDir),
      `profileDir=${profileDir} bundles=${JSON.stringify(bundles)} links=${JSON.stringify(profileManifest?.dependencies || {})}`,
    )
    const userDsh = path.join(os.homedir(), '.dsh')
    const userProfiles = (() => {
      try {
        return fs.readdirSync(path.join(userDsh, 'profiles'))
      } catch {
        return []
      }
    })()
    const leaked = userProfiles
      .map((name) => path.join(userDsh, 'profiles', name, 'package.json'))
      .filter((file) => {
        try {
          return fs.readFileSync(file, 'utf8').includes('ag-driver-host')
        } catch {
          return false
        }
      })
    check(
      'E2E.6 用户 ~/.dsh 的 profile 未被写入 driver bundle（隔离成立）',
      leaked.length === 0 && first.dshHome !== userDsh,
      `userProfiles=${JSON.stringify(userProfiles)} leaked=${JSON.stringify(leaked)}`,
    )

    // --- 3. the real DSH tool registry accepted all five tools ------------
    const log1 = pluginLogLines(agentDir)
    const registered = log1.filter((line) => line.kind === 'tool/registered').map((line) => line.tool)
    const registerFailed = log1.filter((line) => line.kind === 'tool/register-failed')
    check(
      'E2E.7 真实 Host 的 ctx.tools.register() 接受全部 5 个工具（否则插件会记录 register-failed）',
      registered.length === 5 && registerFailed.length === 0,
      `registered=${JSON.stringify(registered)} failed=${JSON.stringify(registerFailed)}`,
    )
    const readyOk = log1.some((line) => line.kind === 'hub/ready-ok')
    const created = log1.some((line) => line.kind === 'agent/created')
    check(
      'E2E.8 真实 Host 插件日志：agent/created + hub/ready-ok（证明 create 与 hub ack 都真实发生）',
      created && readyOk,
      `logKinds=${JSON.stringify([...new Set(log1.map((line) => line.kind))].slice(0, 20))}`,
    )
    const hostLog = fs.existsSync(path.join(agentDir, 'host.log')) ? fs.readFileSync(path.join(agentDir, 'host.log'), 'utf8') : ''
    check(
      'E2E.9 Host 进程日志里有插件激活输出（插件确实跑在该 DSH 进程里）',
      hostLog.includes('[ag-driver-host]') && hostLog.includes('connected to hub'),
      `hostLogBytes=${hostLog.length}`,
    )

    // --- 4. stop: dispose + socket close + ready marker cleanup ----------
    const stopResult = await stopHost(first.pid, { logger })
    hostPids.length = 0
    await sleepUntil(() => !isAlive(first.pid), 10000, 'host exit after SIGTERM')
    check(
      'E2E.10 SIGTERM 后 Host 退出（插件 disposer 跑通，进程不悬挂）',
      !isAlive(first.pid) && (stopResult === 'sigterm' || stopResult === 'sigkill'),
      `pid=${first.pid} stop=${stopResult}`,
    )
    const markerGone = await sleepUntil(() => !fs.existsSync(path.join(agentDir, 'ready.json')), 5000, 'ready.json removed on dispose')
      .then(() => true)
      .catch(() => false)
    check('E2E.11 插件卸载时清理 ready.json（hub/cli 不会读到陈旧 ready 标记）', markerGone, `readyFileExists=${fs.existsSync(path.join(agentDir, 'ready.json'))}`)

    // --- 5. relaunch with the persisted sessionId → real resume ----------
    const fromResume = hub.mark()
    const second = await launch({ ...launchOptions, sessionId: ready1.frame.sessionId })
    hostPids.push(second.pid)
    const hello2 = await hub.waitForType('hello', { timeoutMs: 10000, from: fromResume })
    const ready2 = await hub.waitForType('ready', { timeoutMs: 20000, from: hello2.index })
    check(
      'E2E.12 用 --session-id 重启 Host 走真实 ctx.agents.resume()，ready 上报同一 sessionId 且 resumed=true',
      ready2.frame.sessionId === ready1.frame.sessionId && ready2.frame.resumed === true && second.resumed === true,
      JSON.stringify({ sessionId: ready2.frame.sessionId, resumed: ready2.frame.resumed, pid: second.pid }),
    )
    const log2 = pluginLogLines(agentDir)
    let secondRunStart = -1
    for (let index = log2.length - 1; index >= 0; index -= 1) {
      if (log2[index].kind === 'plugin/starting' && log2[index].requestedSessionId) {
        secondRunStart = index
        break
      }
    }
    const secondRun = secondRunStart >= 0 ? log2.slice(secondRunStart) : log2
    check(
      'E2E.13 第二次启动的插件日志有 agent/resumed（真实 resume 而不是 create）',
      secondRun.some((line) => line.kind === 'agent/resumed' && line.sessionId === ready1.frame.sessionId)
        && !secondRun.some((line) => line.kind === 'agent/created'),
      `resumed=${secondRun.filter((line) => line.kind === 'agent/resumed').length} created=${secondRun.filter((line) => line.kind === 'agent/created').length}`,
    )
    const readyFile2 = readJson(path.join(agentDir, 'ready.json'))
    check(
      'E2E.14 第二次 ready.json 记录 resumed=true + recovery=null',
      Boolean(readyFile2) && readyFile2.resumed === true && readyFile2.sessionId === ready1.frame.sessionId && readyFile2.recovery == null,
      JSON.stringify(readyFile2),
    )

    // --- 6. second stop ---------------------------------------------------
    await stopHost(second.pid, { logger })
    hostPids.length = 0
    check('E2E.15 第二次 Host 也能被 SIGTERM 干净停掉', !isAlive(second.pid) || (await sleepUntil(() => !isAlive(second.pid), 10000, 'second host exit').then(() => true).catch(() => false)), `pid=${second.pid}`)

    // --- 7. the CLI contract hub/cli relies on ----------------------------
    // hub/cli spawns `node driver/launch.mjs …` in the background, expects it
    // to exit 0 once ready, and expects the Host to keep running afterwards.
    const cliAgentDir = path.join(root, 'agents', 'a_cli')
    const cliFrom = hub.mark()
    const cli = await runLaunchCli([
      '--agent-id', 'a_cli',
      '--agent-name', 'CLI',
      '--agent-dir', cliAgentDir,
      '--hub-socket', hubSocket,
      '--token', token,
      '--dsh-bin', dshBin,
    ])
    const cliEvents = parseCliEvents(cli.stdout)
    const spawned = cliEvents.find((event) => event.event === 'spawned')
    const readyEvent = cliEvents.find((event) => event.event === 'ready')
    check(
      'E2E.16 CLI 模式：launch.mjs 输出 spawned(pid) + ready(sessionId) 后以 0 退出',
      cli.code === 0 && Boolean(spawned && spawned.pid) && Boolean(readyEvent && readyEvent.sessionId),
      JSON.stringify({ code: cli.code, spawned, ready: readyEvent && { sessionId: readyEvent.sessionId } }),
    )
    const cliPid = spawned && spawned.pid
    let cliSurvived = isAlive(cliPid)
    if (cliSurvived) {
      await sleep(400)
      cliSurvived = isAlive(cliPid)
    }
    check(
      'E2E.17 launch.mjs 退出后 Host 仍活着（detached + 文件 stdio，hub/cli 后台启动依赖这点）',
      Boolean(cliPid) && cliSurvived,
      `launcherExit=${cli.code} hostPid=${cliPid} alive=${cliSurvived}`,
    )
    const cliHello = await hub.waitForFrame(
      (item) => item.frame.type === 'hello' && item.frame.agentId === 'a_cli',
      { from: cliFrom, timeoutMs: 5000 },
    )
    const cliReady = await hub.waitForFrame(
      (item) => item.frame.type === 'ready' && item.frame.agentId === 'a_cli',
      { from: cliHello.index, timeoutMs: 5000 },
    )
    check(
      'E2E.18 CLI 启动的 Host 完成 hello→ready，hub 从 ready 帧拿到 sessionId 并持久化',
      cliHello.frame.pid === cliPid && cliReady.frame.sessionId === (readyEvent && readyEvent.sessionId),
      JSON.stringify({ pid: cliHello.frame.pid, sessionId: cliReady.frame.sessionId }),
    )
    const stopCli = await runLaunchCli(['--stop-pid', String(cliPid)])
    const stopEvent = parseCliEvents(stopCli.stdout).find((event) => event.event === 'stopped')
    const cliGone = await sleepUntil(() => !isAlive(cliPid), 10000, 'CLI host exit').then(() => true).catch(() => false)
    check(
      'E2E.19 CLI --stop-pid 能停掉 Host（hub/cli 关停路径）',
      stopCli.code === 0 && Boolean(stopEvent) && stopEvent.result === 'sigterm' && cliGone,
      JSON.stringify({ code: stopCli.code, stop: stopEvent && stopEvent.result, gone: cliGone }),
    )
    // --- 8. web mode: the same Host process is also the dsh web UI -------
    // ADR-0006: a leader chats with the boss in the native DSH web UI, while
    // the driver plugin keeps the platform channel on the same session.
    const webAgentDir = path.join(root, 'agents', 'a_web')
    const webLaunchOptions = {
      agentId: 'a_web',
      agentName: 'WEB',
      agentDir: webAgentDir,
      hubSocket,
      token,
      dshBin,
      logger,
      timeoutMs: CASE_TIMEOUT_MS,
      web: true,
      webPort: 0,
    }
    const webFrom = hub.mark()
    const web1 = await launch(webLaunchOptions)
    hostPids.push(web1.pid)
    check(
      'E2E.20 真 Host web 模式：ready 带合法 webUrl/webPort/webToken（loopback，非 3080）',
      web1.web === true
        && /^http:\/\/127\.0\.0\.1:\d+\/\?token=[A-Za-z0-9_-]+$/.test(web1.webUrl)
        && web1.webPort > 0 && web1.webPort !== 3080 && web1.webToken.length >= 20,
      JSON.stringify({ port: web1.webPort, tokenLen: web1.webToken.length, portSource: web1.portSource }),
    )
    const webReadyFile = readJson(path.join(webAgentDir, 'ready.json'))
    check(
      'E2E.21 ready.json 含 webUrl/webPort/webToken；agent 目录 0700、ready.json/host.log 0600',
      Boolean(webReadyFile) && webReadyFile.web === true && webReadyFile.webUrl === web1.webUrl
        && webReadyFile.webPort === web1.webPort && webReadyFile.webToken === web1.webToken
        && fileMode(webAgentDir) === 0o700
        && fileMode(path.join(webAgentDir, 'ready.json')) === 0o600
        && fileMode(path.join(webAgentDir, 'host.log')) === 0o600,
      JSON.stringify({
        dir: fileMode(webAgentDir).toString(8),
        ready: fileMode(path.join(webAgentDir, 'ready.json')).toString(8),
        hostLog: fileMode(path.join(webAgentDir, 'host.log')).toString(8),
        port: webReadyFile && webReadyFile.webPort,
      }),
    )
    const webProfileManifest = readJson(path.join(webAgentDir, 'dsh-home', 'profiles', 'ag-web', 'package.json'))
    const webBundles = webProfileManifest?.dsh?.profile?.bundles || []
    check(
      'E2E.22 ag-web profile = base + dsh-web-app + ag-driver-host（物化在 <agentDir>/dsh-home）',
      webBundles.includes('@deepseek-ai/dsh-base')
        && webBundles.includes('@deepseek-ai/dsh-web-app')
        && webBundles.includes('ag-driver-host')
        && path.join(webAgentDir, 'dsh-home', 'profiles', 'ag-web').startsWith(webAgentDir),
      JSON.stringify(webBundles),
    )
    const webHello = await hub.waitForFrame(
      (item) => item.frame.type === 'hello' && item.frame.agentId === 'a_web',
      { from: webFrom, timeoutMs: 15000 },
    )
    const webReadyFrame = await hub.waitForFrame(
      (item) => item.frame.type === 'ready' && item.frame.agentId === 'a_web',
      { from: webHello.index, timeoutMs: 20000 },
    )
    check(
      'E2E.23 插件在 web 组合的同一 Host 内照常 hello→ready（同一进程既是 Host 又是 web）',
      webHello.frame.pid === web1.pid && webReadyFrame.frame.sessionId === web1.sessionId,
      JSON.stringify({ pid: webHello.frame.pid, sessionId: webReadyFrame.frame.sessionId }),
    )
    const webLog = pluginLogLines(webAgentDir)
    const webRegistered = webLog.filter((line) => line.kind === 'tool/registered').map((line) => line.tool)
    check(
      'E2E.24 插件在 web 组合下仍注册全部 5 个工具',
      webRegistered.length === 5,
      JSON.stringify(webRegistered),
    )
    const tokenProbe = await fetchProbe(web1.webUrl)
    const setCookie = tokenProbe.headers.get('set-cookie') || ''
    const cookie = setCookie.split(';')[0]
    const webBaseUrl = `http://127.0.0.1:${web1.webPort}/`
    const noCookieProbe = await fetchProbe(webBaseUrl)
    const withCookieProbe = await fetchProbe(webBaseUrl, { headers: { cookie } })
    check(
      'E2E.25 真 dsh web：token URL→303+cookie；无 cookie 401；带 cookie 200 且返回 UI 壳 HTML',
      tokenProbe.status === 303 && /dsh-auth-/.test(setCookie)
        && noCookieProbe.status === 401
        && withCookieProbe.status === 200
        && /text\/html/.test(withCookieProbe.headers.get('content-type') || '')
        && withCookieProbe.body.length > 1000,
      JSON.stringify({
        token: tokenProbe.status,
        noCookie: noCookieProbe.status,
        withCookie: withCookieProbe.status,
        bytes: withCookieProbe.body.length,
      }),
    )
    const stoppedWeb = await stopHost(web1.pid, { logger })
    hostPids.length = 0
    await sleepUntil(() => !isAlive(web1.pid), 10000, 'web host exit')
    check(
      'E2E.26 web Host 能被 SIGTERM 干净停掉',
      stoppedWeb === 'sigterm' && !isAlive(web1.pid),
      `stop=${stoppedWeb}`,
    )
    const web2 = await launch({ ...webLaunchOptions, sessionId: web1.sessionId, webPort: undefined })
    hostPids.push(web2.pid)
    check(
      'E2E.27 重启复用 <agentDir>/agent.json 的固定端口，且解析到新进程的新 token（不复用 host.log 旧行）',
      web2.webPort === web1.webPort && web2.portSource === 'agent-config'
        && web2.webToken !== web1.webToken,
      JSON.stringify({
        before: web1.webPort,
        after: web2.webPort,
        source: web2.portSource,
        freshToken: web2.webToken !== web1.webToken,
      }),
    )
    const oldCookieProbe = await fetchProbe(`http://127.0.0.1:${web2.webPort}/`, { headers: { cookie } })
    check(
      'E2E.28 固定端口重启后旧浏览器 cookie 仍有效（200，不用重新登录）',
      oldCookieProbe.status === 200,
      `status=${oldCookieProbe.status} port=${web2.webPort}`,
    )
    check(
      'E2E.29 重启后同一会话恢复（resumed=true、sessionId 不变），聊天记录跟着 Host 走',
      web2.resumed === true && web2.sessionId === web1.sessionId,
      JSON.stringify({ sessionId: web2.sessionId, resumed: web2.resumed }),
    )
    await stopHost(web2.pid, { logger })
    hostPids.length = 0

    // --- 9. CLI web mode: the exact call hub/cli will make ----------------
    const webCliAgentDir = path.join(root, 'agents', 'a_webcli')
    const webCliFrom = hub.mark()
    const webCli = await runLaunchCli([
      '--agent-id', 'a_webcli',
      '--agent-name', 'WEBCLI',
      '--agent-dir', webCliAgentDir,
      '--hub-socket', hubSocket,
      '--token', token,
      '--dsh-bin', dshBin,
      '--web',
      '--web-port', '0',
    ])
    const webCliEvents = parseCliEvents(webCli.stdout)
    const webCliReady = webCliEvents.find((event) => event.event === 'ready')
    check(
      'E2E.30 CLI --web：ready 事件带 webUrl/webPort/webToken，退出码 0 且 Host 存活',
      webCli.code === 0 && Boolean(webCliReady)
        && /^http:\/\/127\.0\.0\.1:\d+\/\?token=[A-Za-z0-9_-]+$/.test(webCliReady.webUrl || '')
        && webCliReady.webPort > 0 && typeof webCliReady.webToken === 'string'
        && isAlive(webCliReady.pid),
      JSON.stringify({ code: webCli.code, port: webCliReady && webCliReady.webPort, pid: webCliReady && webCliReady.pid }),
    )
    const webCliPluginLog = path.join(webCliAgentDir, 'plugin.jsonl')
    check(
      'E2E.31 web token 只在 stdout ready 事件/ready.json/host.log：launcher stderr 与 plugin.jsonl 都不含',
      Boolean(webCliReady && webCliReady.webToken)
        && !webCli.stderr.includes(webCliReady.webToken)
        && !(fs.existsSync(webCliPluginLog) && fs.readFileSync(webCliPluginLog, 'utf8').includes(webCliReady.webToken)),
      JSON.stringify({ stderrBytes: webCli.stderr.length }),
    )
    const webCliHello = await hub.waitForFrame(
      (item) => item.frame.type === 'hello' && item.frame.agentId === 'a_webcli',
      { from: webCliFrom, timeoutMs: 15000 },
    )
    check(
      'E2E.32 CLI --web 启动的 Host 也完成 hello→ready（平台通道与 web 界面同进程）',
      webCliHello.frame.pid === (webCliReady && webCliReady.pid),
      JSON.stringify({ pid: webCliHello.frame.pid }),
    )
    await runLaunchCli(['--stop-pid', String(webCliReady.pid)])
    await sleepUntil(() => !isAlive(webCliReady.pid), 10000, 'web cli host exit').catch(() => {})
  } finally {
    for (const pid of hostPids) {
      try {
        await stopHost(pid, { logger: () => {} })
      } catch {
        /* ignore */
      }
    }
    if (hub) {
      try {
        await hub.close({ unlink: true })
      } catch {
        /* ignore */
      }
    }
    fs.rmSync(root, { recursive: true, force: true })
  }
}

const isMain = process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url
if (isMain) {
  const checks = []
  const check = (name, ok, detail = '') => {
    const pass = Boolean(ok)
    checks.push({ name, pass })
    console.log(`[check] ${pass ? 'PASS' : 'FAIL'} ${name}${detail ? ` :: ${detail}` : ''}`)
    return pass
  }
  console.log(`# driver real-Host e2e — ${new Date().toISOString()}`)
  console.log(`# plugin dir: ${PLUGIN_DIR}`)
  runE2e({ check }).then(() => {
    const failed = checks.filter((item) => !item.pass)
    console.log('')
    console.log(`RESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
    process.exitCode = failed.length === 0 ? 0 : 1
  }).catch((error) => {
    console.error(`fatal: ${error && error.stack ? error.stack : error}`)
    process.exitCode = 1
  })
}
