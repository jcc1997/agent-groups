#!/usr/bin/env node
/**
 * driver/test/run.mjs — integration tests for the Agent Groups driver plugin.
 *
 * Runs the REAL plugin (driver/plugin/index.js) against a fake DSH Host
 * (driver/test/fake-host.mjs) and a REAL unix-domain-socket fake hub
 * (driver/test/fake-hub.mjs). This exercises the wire protocol end to end:
 * hello → ready, tool_call forwarding + tool errors, deliver → steer/followup,
 * turn/status event reporting, disconnect + reconnect, resume vs create, and
 * plugin unload cleanup.
 *
 * Usage:
 *   node driver/test/run.mjs            # fake-host suite (no dsh needed)
 *   node driver/test/run.mjs --e2e      # + real DSH Host end-to-end (needs dsh)
 *   node driver/test/run.mjs --verbose  # keep per-check evidence on stdout only
 *
 * Exit code 0 = every check passed. No third-party dependencies, no network,
 * never touches the user's ~/.dsh (every Host uses a throw-away DSH_HOME).
 */
import fs from 'node:fs'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { apply } from '../plugin/index.js'
import { FakeHub, sleep } from './fake-hub.mjs'
import { createFakeHost, FakeAgents } from './fake-host.mjs'
import {
  launch,
  normalizeOptions,
  buildHostEnv,
  buildDshArgs,
  parseWebStartup,
  redactSecrets,
  resolveWebPort,
  mergeWebIntoReadyFile,
  secureAgentPaths,
  readAgentConfig,
  writeAgentConfig,
  stopHost,
} from '../launch.mjs'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const WANT_E2E = process.argv.includes('--e2e')
const TOKEN = 'ag-test-token-0123456789abcdef0123456789abcdef'

// ---------------------------------------------------------------------------
// check bookkeeping
// ---------------------------------------------------------------------------
const checks = []
function check(name, ok, detail = '') {
  const pass = Boolean(ok)
  const text = typeof detail === 'string' ? detail : JSON.stringify(detail)
  checks.push({ name, pass, detail: text })
  console.log(`[check] ${pass ? 'PASS' : 'FAIL'} ${name}${text ? ` :: ${text}` : ''}`)
  return pass
}

const sleepUntil = async (fn, timeoutMs = 4000, label = 'condition') => {
  const deadline = Date.now() + timeoutMs
  for (;;) {
    if (await fn()) return true
    if (Date.now() > deadline) throw new Error(`timed out after ${timeoutMs}ms waiting for ${label}`)
    await sleep(20)
  }
}

const readJson = (file) => {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

const fileMode = (file) => fs.statSync(file).mode & 0o777
const readLines = (file) => {
  try {
    return fs.readFileSync(file, 'utf8').trim().split('\n').filter(Boolean)
  } catch {
    return []
  }
}
const readJsonl = (file) => readLines(file).map((line) => {
  try {
    return JSON.parse(line)
  } catch {
    return null
  }
}).filter(Boolean)
const throws = (fn) => {
  try {
    fn()
    return false
  } catch {
    return true
  }
}

/** Write a tiny executable that forwards to driver/test/fake-dsh.mjs. */
function makeFakeDshBin(dir) {
  const wrapper = path.join(dir, 'fake-dsh-bin')
  const target = path.join(HERE, 'fake-dsh.mjs')
  fs.writeFileSync(wrapper, `#!/bin/sh\nexec "${process.execPath}" "${target}" "$@"\n`, { mode: 0o755 })
  fs.chmodSync(wrapper, 0o755)
  return wrapper
}

/** Ask the OS for a currently free loopback port. */
function findFreePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer()
    server.once('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port
      server.close(() => resolve(port))
    })
  })
}

const fetchProbe = async (url, options = {}) => {
  const response = await fetch(url, { redirect: 'manual', signal: AbortSignal.timeout(8000), ...options })
  const body = await response.text()
  return { status: response.status, headers: response.headers, body }
}

let caseSeq = 0

/**
 * One plugin instance under test: a fake Host + a real unix-socket fake hub.
 */
class Harness {
  static async create(label, options = {}) {
    caseSeq += 1
    const root = fs.mkdtempSync(path.join(os.tmpdir(), `agdrv-${caseSeq}-`))
    const hubSocket = path.join(root, 'hub.sock')
    const agentDir = path.join(root, 'agent')
    const token = options.token || TOKEN
    const hub = new FakeHub(hubSocket, { token, ...options.hubOptions })
    await hub.listen()
    const host = createFakeHost({ agents: options.agents })
    const pluginConfig = {
      agentId: options.agentId || 'a_test',
      agentName: options.agentName || 'A',
      token,
      agentDir,
      hubSocket,
      cwd: path.join(agentDir, 'work'),
      logFile: path.join(agentDir, 'plugin.jsonl'),
      readyFile: path.join(agentDir, 'ready.json'),
      quiet: true,
      reconnectMinMs: 25,
      reconnectMaxMs: 150,
      toolTimeoutMs: 2000,
      agentRetryMs: 120,
      ...options.pluginConfig,
    }
    apply(host.ctx, pluginConfig)
    const harness = new Harness({ label, root, hub, host, pluginConfig, token })
    return harness
  }

  constructor(fields) {
    Object.assign(this, fields)
  }

  get socketPath() {
    return this.pluginConfig.hubSocket
  }

  get agentDir() {
    return this.pluginConfig.agentDir
  }

  get readyFile() {
    return this.pluginConfig.readyFile
  }

  get logFile() {
    return this.pluginConfig.logFile
  }

  logLines() {
    try {
      return fs.readFileSync(this.logFile, 'utf8').trim().split('\n').filter(Boolean).map((line) => JSON.parse(line))
    } catch {
      return []
    }
  }

  /** Wait for hello→ready handshake + the ready marker file. */
  async waitReady(timeoutMs = 6000) {
    const record = await this.hub.waitForType('ready', { timeoutMs })
    await sleepUntil(() => fs.existsSync(this.readyFile), timeoutMs, 'ready.json marker')
    this.lastReadyFrame = record.frame
    return record.frame
  }

  tool(name) {
    const definition = this.host.ctx.tools.get(name)
    if (!definition) throw new Error(`tool ${name} is not registered; registered=${JSON.stringify(this.host.toolNames())}`)
    return definition
  }

  /** Invoke one registered tool the way the tool pipeline would. */
  callTool(name, args, options = {}) {
    const controller = new AbortController()
    const signal = options.signal || controller.signal
    const promise = this.tool(name).execute(args, { signal, agent: options.agent })
    promise.controller = controller
    return promise
  }

  async cleanup() {
    try {
      await this.host.dispose()
    } catch (error) {
      console.error('harness cleanup: host.dispose failed', error)
    }
    try {
      await this.hub.close({ unlink: true })
    } catch {
      /* ignore */
    }
    fs.rmSync(this.root, { recursive: true, force: true })
  }
}

// ---------------------------------------------------------------------------
// cases
// ---------------------------------------------------------------------------

/** hello → ready, create vs resume, ready marker, no token in logs. */
async function caseHandshake() {
  const h = await Harness.create('handshake')
  try {
    const hello = (await h.hub.waitForType('hello', { timeoutMs: 4000 })).frame
    check(
      'H1 插件主动连 hub 并发送 hello {agentId, token, protocol, pid}',
      hello.agentId === 'a_test' && hello.token === TOKEN && hello.protocol === 1 && Number.isInteger(hello.pid),
      JSON.stringify({ agentId: hello.agentId, protocol: hello.protocol, pid: hello.pid }),
    )
    const ready = await h.waitReady()
    check(
      'H2 hello 通过后发 ready，sessionId 是真实创建的会话',
      typeof ready.sessionId === 'string' && ready.sessionId.startsWith('ag-a_test-'),
      `sessionId=${ready.sessionId} resumed=${ready.resumed}`,
    )
    check(
      'H3 没有 sessionId 时走 ctx.agents.create()（不 resume）',
      h.host.agents.created.length === 1 && h.host.agents.resumed.length === 0,
      `created=${h.host.agents.created.length} resumed=${h.host.agents.resumed.length}`,
    )
    const created = h.host.agents.created[0]
    check(
      'H4 create 参数：sessionId / meta.cwd / 无多余依赖',
      created.sessionId === ready.sessionId && created.meta && created.meta.cwd === h.pluginConfig.cwd,
      JSON.stringify({ sessionId: created.sessionId, meta: created.meta }),
    )
    const marker = readJson(h.readyFile)
    check(
      'H5 ready.json 只在 hub 回 ready_result 后写出，且与 ready 帧一致',
      Boolean(marker) && marker.sessionId === ready.sessionId && marker.agentId === 'a_test' && marker.pid === process.pid,
      JSON.stringify({ sessionId: marker && marker.sessionId, pid: marker && marker.pid }),
    )
    await sleepUntil(() => h.logLines().some((line) => line.kind === 'hub/ready-ok'), 2000, 'ready-ok log')
    const logText = fs.readFileSync(h.logFile, 'utf8')
    check(
      'H6 插件诊断日志完整但不落 token（安全）',
      logText.includes('plugin/starting') && logText.includes('hub/hello-ok') && logText.includes('agent/created')
        && !logText.includes(TOKEN) && !logText.includes('"token"'),
      `logBytes=${logText.length}`,
    )
  } finally {
    await h.cleanup()
  }
}

/** Hub rejects hello (bad token), then accepts after the token is fixed. */
async function caseAuthRejectThenRecover() {
  const h = await Harness.create('auth', { token: 'wrong-token', hubOptions: { token: TOKEN } })
  try {
    await sleepUntil(() => h.hub.hellos.length >= 2, 5000, 'second hello after rejection')
    check(
      'A1 hello 被 hub 拒绝（UNAUTHORIZED）后 Host 不退出，按退避重连并重发 hello',
      h.hub.hellos.length >= 2 && h.hub.hellos.every((item) => item.frame.token === 'wrong-token'),
      `helloAttempts=${h.hub.hellos.length}`,
    )
    check(
      'A2 鉴权未通过时不发 ready、不写 ready.json',
      h.hub.readies.length === 0 && !fs.existsSync(h.readyFile),
      `readies=${h.hub.readies.length} readyFile=${fs.existsSync(h.readyFile)}`,
    )
    // Fix the token: the plugin must recover on its own, without a Host restart.
    h.hub.token = 'wrong-token'
    const ready = await h.waitReady(6000)
    check(
      'A3 token 修好后同一 Host 自动恢复 hello→ready（无需重启）',
      typeof ready.sessionId === 'string' && fs.existsSync(h.readyFile),
      `sessionId=${ready.sessionId} helloAttempts=${h.hub.hellos.length}`,
    )
  } finally {
    await h.cleanup()
  }
}

/** Tool registration + tool_call forwarding + tool results and tool errors. */
async function caseTools() {
  const h = await Harness.create('tools')
  try {
    const ready = await h.waitReady()
    const expected = ['room_read', 'room_say', 'thread_say', 'room_enter', 'room_leave']
    const names = h.host.toolNames()
    check(
      'T1 五个房间工具全部注册给 agent（room_read/room_say/thread_say/room_enter/room_leave）',
      expected.every((name) => names.includes(name)) && names.length === expected.length,
      JSON.stringify(names),
    )
    const roomRead = h.tool('room_read')
    check(
      'T2 room_read 额外暴露可选线程读取参数（rootMessageId/threadId，透传 hub）',
      Boolean(roomRead.parameters.properties.rootMessageId) && Boolean(roomRead.parameters.properties.threadId),
      JSON.stringify(Object.keys(roomRead.parameters.properties)),
    )
    check(
      'T2b 工具定义是完整 model-facing 定义（schema/render/execute，无需 import defineTool）',
      roomRead.parameters.type === 'object'
        && Array.isArray(roomRead.parameters.properties && Object.keys(roomRead.parameters.properties))
        && typeof roomRead.description === 'string' && roomRead.description.length > 10
        && typeof roomRead.output.render === 'function'
        && typeof roomRead.execute === 'function',
      `params=${Object.keys(roomRead.parameters.properties)} outputSchema=${JSON.stringify(roomRead.output.schema)}`,
    )
    // --- room_read happy path: forwarded then answered ----------------------
    const from = h.hub.mark()
    const pending = h.callTool('room_read', { afterSeq: 3, limit: 5 })
    const call = await h.hub.waitForType('tool_call', { from, extra: (frame) => frame.tool === 'room_read' })
    check(
      'T3 工具调用转发成 hub tool_call，带 agentId/sessionId、原始参数与唯一 requestId',
      call.frame.agentId === 'a_test'
        && call.frame.sessionId === ready.sessionId
        && call.frame.args.afterSeq === 3
        && call.frame.args.limit === 5
        && typeof call.frame.requestId === 'string' && call.frame.requestId.startsWith('tc-'),
      JSON.stringify({ requestId: call.frame.requestId, args: call.frame.args }),
    )
    const hubResult = {
      ok: true,
      room: { id: 'r1', title: '会议', kind: 'meeting' },
      messages: [{ id: 'm_1', seq: 3, author: 'A', text: 'hi', threadRootId: null }],
      nextAfterSeq: 3,
      hasMore: false,
      latestSeq: 3,
      yourSeq: 3,
    }
    h.hub.replyTool(call, { ok: true, result: hubResult })
    const value = await pending
    check(
      'T4 tool_result.ok=true 时把 hub 的 result 原样作为工具返回值',
      JSON.stringify(value) === JSON.stringify(hubResult),
      JSON.stringify(value).slice(0, 200),
    )
    const rendered = roomRead.output.render({}, value)
    check(
      'T5 工具结果渲染成模型可读文本（pretty JSON）',
      Array.isArray(rendered) && rendered[0] && rendered[0].type === 'text' && rendered[0].text.includes('"nextAfterSeq": 3'),
      rendered[0] && rendered[0].text ? rendered[0].text.slice(0, 120) : '<no text>',
    )

    // --- room_say gate rejection -> readable tool error ---------------------
    const from2 = h.hub.mark()
    const refused = h.callTool('room_say', { text: '@A 你好', mentions: [] })
    const call2 = await h.hub.waitForType('tool_call', { from: from2, extra: (frame) => frame.tool === 'room_say' })
    h.hub.replyTool(call2, {
      ok: false,
      error: { code: 'GATE_NOT_CAUGHT_UP', message: '房间还有 3 条未读消息，先追平再发言', hint: '调用 room_read 读平后重试', retryable: false },
    })
    let toolError = null
    try {
      await refused
    } catch (error) {
      toolError = error
    }
    check(
      'T6 hub 拒绝时作为工具错误抛出，带 code/message/hint 且模型可读',
      Boolean(toolError)
        && toolError.message.includes('GATE_NOT_CAUGHT_UP')
        && toolError.message.includes('3 条未读')
        && toolError.message.includes('room_read')
        && !toolError.message.startsWith('Error:'),
      toolError && toolError.message,
    )

    // --- room_enter success + room_leave empty args ------------------------
    h.hub.onToolCall = (frame) => ({
      type: 'tool_result',
      requestId: frame.requestId,
      ok: true,
      result: { ok: true, room: { id: frame.args.roomId || 'r1' }, state: 'pushing', unread: 0 },
    })
    const enter = await h.callTool('room_enter', { roomId: 'r2' })
    const leave = await h.callTool('room_leave', {})
    check(
      'T7 room_enter/room_leave 同样转发并返回 hub 结果',
      enter.room.id === 'r2' && leave.ok === true,
      JSON.stringify({ enter, leave }),
    )
  } finally {
    await h.cleanup()
  }
}

/** deliver → followup / steer / bad mode / empty text; applied is reported. */
async function caseDeliver() {
  const h = await Harness.create('deliver')
  try {
    const ready = await h.waitReady()
    const handle = h.host.agents.handles.get(ready.sessionId)
    const envelope = '@A 用一句话介绍你自己\n[房间 r1 · 房间层]\n#1 · 10:00 · boss: @A 用一句话介绍你自己'
    const followup = await h.hub.deliver('in_1', envelope, 'followup')
    check(
      'D1 deliver(followup) 调 agent.followup() 并回 {ok:true, applied:"followup"}',
      followup.ok === true && followup.applied === 'followup' && followup.inputId === 'in_1'
        && handle.calls.followup.length === 1 && handle.calls.steer.length === 0,
      JSON.stringify(followup),
    )
    const delivered = handle.calls.followup[0]
    check(
      'D2 投递文本原样进入 user message（role/user content/source.kind=ag-hub）',
      delivered.role === 'user'
        && delivered.content[0].type === 'text'
        && delivered.content[0].text === envelope
        && delivered.source && delivered.source.kind === 'ag-hub'
        && typeof delivered.id === 'string',
      JSON.stringify({ id: delivered.id, source: delivered.source, bytes: delivered.content[0].text.length }),
    )
    const steer = await h.hub.deliver('in_2', 'STEER：这是同回合插入', 'steer')
    check(
      'D3 deliver(steer) 调 agent.steer() 并回 {ok:true, applied:"steer"}',
      steer.ok === true && steer.applied === 'steer'
        && handle.calls.steer.length === 1 && handle.calls.steer[0].content[0].text === 'STEER：这是同回合插入',
      JSON.stringify(steer),
    )
    const badMode = await h.hub.deliver('in_3', 'x', 'interrupt')
    check(
      'D4 不支持的 mode 回结构化错误 BAD_MODE，且不碰 agent',
      badMode.ok === false && badMode.applied === null && badMode.error.code === 'BAD_MODE'
        && handle.calls.followup.length === 1 && handle.calls.steer.length === 1,
      JSON.stringify(badMode),
    )
    const empty = await h.hub.deliver('in_4', '', 'followup')
    check(
      'D5 空文本回 EMPTY_TEXT，不产生空回合',
      empty.ok === false && empty.error.code === 'EMPTY_TEXT',
      JSON.stringify(empty),
    )
  } finally {
    await h.cleanup()
  }
}

/** turn/status events: mapping, ordering, dedupe, session filtering. */
async function caseEvents() {
  const h = await Harness.create('events')
  try {
    const ready = await h.waitReady()
    const handle = h.host.agents.handles.get(ready.sessionId)
    const from = h.hub.mark()
    h.host.emitSessionEvent('turn/start', { turn: 1 }, ready.sessionId)
    h.host.emitAgentStatus(handle.agent, 'running')
    h.host.emitSessionEvent('tool/call', { turn: 1, step: 1, name: 'room_say', callId: 'c1' }, ready.sessionId)
    h.host.emitSessionEvent('turn/end', { turn: 1, reason: { kind: 'completed' } }, ready.sessionId)
    h.host.emitAgentStatus(handle.agent, 'idle')
    h.host.emitAgentStatus(handle.agent, 'idle') // duplicate must be suppressed
    h.host.emitSessionEvent('turn/start', { turn: 9 }, 'other-session') // other agent must be filtered
    const turnStarted = await h.hub.waitForFrame(
      (item) => item.frame.type === 'event' && item.frame.event === 'turn.started',
      { from, timeoutMs: 3000 },
    )
    check(
      'E1 session/event turn/start → event turn.started（带 turn/agentId/sessionId/ts）',
      turnStarted.frame.turn === 1 && turnStarted.frame.agentId === 'a_test' && turnStarted.frame.sessionId === ready.sessionId && Number.isInteger(turnStarted.frame.ts),
      JSON.stringify(turnStarted.frame),
    )
    const turnFinished = await h.hub.waitForFrame(
      (item) => item.frame.type === 'event' && item.frame.event === 'turn.finished',
      { from, timeoutMs: 3000 },
    )
    check(
      'E2 turn/end → turn.finished（reason 映射成 completed 字符串）',
      turnFinished.frame.turn === 1 && turnFinished.frame.reason === 'completed',
      JSON.stringify(turnFinished.frame),
    )
    await sleepUntil(() => h.hub.framesOfType('event').some((item) => item.frame.event === 'status' && item.frame.status === 'idle'), 3000, 'idle status event')
    const statusFrames = h.hub.framesOfType('event').map((item) => item.frame).filter((frame) => frame.event === 'status')
    check(
      'E3 agent/status → status 事件，且重复的相同状态被去重',
      statusFrames.filter((frame) => frame.status === 'running').length === 1
        && statusFrames.filter((frame) => frame.status === 'idle').length === 2,
      JSON.stringify(statusFrames.map((frame) => frame.status)),
    )
    check(
      'E4 只上报本 agent 的会话事件（其他 session 的事件被过滤）',
      !h.hub.framesOfType('event').some((item) => item.frame.sessionId === 'other-session' || item.frame.turn === 9),
      `eventFrames=${h.hub.framesOfType('event').length}`,
    )
    const statusTurn = statusFrames.find((frame) => frame.reason === 'bootstrap')
    check(
      'E5 握手完成后补发一次 bootstrap 状态，hub 启动即知 agent 空闲',
      Boolean(statusTurn) && statusTurn.status === 'idle',
      JSON.stringify(statusTurn || null),
    )
  } finally {
    await h.cleanup()
  }
}

/** Disconnect + reconnect + buffered events + tool recovery. */
async function caseReconnect() {
  const h = await Harness.create('reconnect', { pluginConfig: { reconnectMinMs: 20, reconnectMaxMs: 80 } })
  try {
    const firstReady = await h.waitReady()
    const oldHub = h.hub
    await oldHub.close({ unlink: false })
    const from = h.hub.mark()
    let downError = null
    try {
      await h.callTool('room_enter', { roomId: 'r1' })
    } catch (error) {
      downError = error
    }
    check(
      'R1 hub 断线后工具调用快速失败并明确「未发出」，不挂起',
      Boolean(downError) && /HUB_DOWN|HUB_DISCONNECTED/.test(downError.message),
      downError && downError.message,
    )
    // An event emitted while offline must be buffered, not dropped.
    h.host.emitSessionEvent('turn/start', { turn: 2 }, firstReady.sessionId)
    // Start a brand-new hub on the same socket path.
    const newHub = new FakeHub(h.pluginConfig.hubSocket, { token: h.pluginConfig.token })
    await newHub.listen()
    h.hub = newHub
    const ready2 = await newHub.waitForType('ready', { timeoutMs: 6000 })
    check(
      'R2 断线后自动重连：重发 hello + ready，sessionId 保持不变',
      ready2.frame.sessionId === firstReady.sessionId && newHub.hellos.length === 1,
      `sessionId=${ready2.frame.sessionId} hellos=${newHub.hellos.length}`,
    )
    const buffered = await newHub.waitForFrame(
      (item) => item.frame.type === 'event' && item.frame.event === 'turn.started' && item.frame.turn === 2,
      { timeoutMs: 3000 },
    )
    check(
      'R3 断线期间产生的 turn 事件在重连 ready 后补发（有界内存队列）',
      Boolean(buffered) && buffered.frame.sessionId === firstReady.sessionId,
      JSON.stringify(buffered.frame),
    )
    newHub.onToolCall = (frame) => ({ type: 'tool_result', requestId: frame.requestId, ok: true, result: { ok: true, room: { id: 'r1' }, state: 'pushing', unread: 0 } })
    const enter = await h.callTool('room_enter', { roomId: 'r1' })
    check('R4 重连后工具调用恢复可用', enter.ok === true && enter.room.id === 'r1', JSON.stringify(enter))
    // hub restart while a tool call is outstanding must not leak the promise
    newHub.onToolCall = null // do not auto-answer this one
    const fromPending = newHub.mark()
    const pending = h.callTool('room_read', {})
    await newHub.waitForType('tool_call', { from: fromPending })
    await newHub.close({ unlink: false })
    let pendingError = null
    try {
      await pending
    } catch (error) {
      pendingError = error
    }
    check(
      'R5 断线时挂起的 tool_call 以可读错误结束（结果未知，先核对）',
      Boolean(pendingError) && pendingError.message.includes('HUB_DISCONNECTED') && pendingError.message.includes('未知'),
      pendingError && pendingError.message,
    )
  } finally {
    await h.cleanup()
  }
}

/** Plugin unload removes every resource and never reconnects. */
async function caseDispose() {
  const h = await Harness.create('dispose')
  try {
    const ready = await h.waitReady()
    const handle = h.host.agents.handles.get(ready.sessionId)
    const from = h.hub.mark()
    const pending = h.callTool('room_read', {})
    await h.hub.waitForType('tool_call', { from })
    const originalHub = h.hub
    await h.host.dispose()
    let pendingError = null
    try {
      await pending
    } catch (error) {
      pendingError = error
    }
    check(
      'X1 卸载时挂起的工具调用被拒绝而不是挂死',
      Boolean(pendingError) && /HUB_DISPOSED/.test(pendingError.message),
      pendingError && pendingError.message,
    )
    check(
      'X2 卸载清理 ready.json / 工具注册 / agent 句柄（dispose 调用一次）',
      !fs.existsSync(h.readyFile) && h.host.toolNames().length === 0 && handle.disposed && handle.calls.dispose === 1,
      JSON.stringify({ readyFile: fs.existsSync(h.readyFile), tools: h.host.toolNames(), disposed: handle.disposed }),
    )
    check(
      'X3 卸载注销 session/event 与 agent/status 监听',
      h.host.listenerCount('session/event') === 0 && h.host.listenerCount('agent/status') === 0,
      JSON.stringify({ session: h.host.listenerCount('session/event'), agent: h.host.listenerCount('agent/status') }),
    )
    await originalHub.close({ unlink: false })
    const probeHub = new FakeHub(h.pluginConfig.hubSocket, { token: h.pluginConfig.token })
    await probeHub.listen()
    await sleep(500)
    check('X4 卸载后不再重连（重开的 hub 上没有新连接）', probeHub.connections.length === 0, `connections=${probeHub.connections.length}`)
    h.hub = probeHub
  } finally {
    await h.cleanup()
  }
}

/** resume path: AG_SESSION_ID → ctx.agents.resume({resumeSessionId}). */
async function caseResume() {
  const h = await Harness.create('resume', { pluginConfig: { sessionId: 'ag-old-session-1' } })
  try {
    const ready = await h.waitReady()
    const resumeOptions = h.host.agents.resumed[0]
    check(
      'S1 有 sessionId 时走 ctx.agents.resume({resumeSessionId})，不 create',
      h.host.agents.resumed.length === 1 && h.host.agents.created.length === 0
        && resumeOptions && resumeOptions.resumeSessionId === 'ag-old-session-1',
      JSON.stringify({ resumed: h.host.agents.resumed.length, created: h.host.agents.created.length, options: resumeOptions }),
    )
    check(
      'S2 ready 上报被 resume 的 sessionId 且 resumed=true',
      ready.sessionId === 'ag-old-session-1' && ready.resumed === true,
      JSON.stringify(ready),
    )
    const marker = readJson(h.readyFile)
    check('S3 ready.json 记录 resumed 状态（hub/cli 可据此判断是否恢复成功）', marker && marker.resumed === true && marker.sessionId === 'ag-old-session-1', JSON.stringify(marker))
  } finally {
    await h.cleanup()
  }
}

/** resume failure → fall back to a fresh session, report recovery details. */
async function caseResumeFallback() {
  const agents = new FakeAgents()
  agents.resumeError = Object.assign(new Error('session persistence file not found'), { name: 'SessionPersistenceNotFoundError' })
  const h = await Harness.create('resume-fallback', { agents, pluginConfig: { sessionId: 'ag-lost-session' } })
  try {
    const ready = await h.waitReady()
    check(
      'S4 resume 失败时自动 create 新会话，Host 保持可用',
      h.host.agents.resumed.length === 1 && h.host.agents.created.length === 1 && ready.sessionId !== 'ag-lost-session',
      JSON.stringify({ sessionId: ready.sessionId, created: h.host.agents.created.length }),
    )
    check(
      'S5 ready 里带 recovery 详情（mode/sessionId/error.code），hub 可记录降级事实',
      ready.resumed === false
        && ready.recovery && ready.recovery.mode === 'created-after-resume-error'
        && ready.recovery.sessionId === 'ag-lost-session'
        && ready.recovery.error && ready.recovery.error.code === 'SessionPersistenceNotFoundError',
      JSON.stringify(ready.recovery),
    )
    const readyMarker = readJson(h.readyFile)
    check('S6 ready.json 同样带 recovery 详情', Boolean(readyMarker) && readyMarker.recovery && readyMarker.recovery.sessionId === 'ag-lost-session', JSON.stringify(readyMarker && readyMarker.recovery))
  } finally {
    await h.cleanup()
  }
}

/** Transient resume failure (agent factory not composed yet) must retry resume. */
async function caseResumeTransientRetry() {
  const agents = new FakeAgents()
  const transient = Object.assign(new Error('no agent factory registered (load an agent-loop plugin)'), { name: 'Error' })
  agents.resumeErrors.push(transient, transient)
  const h = await Harness.create('resume-transient', {
    agents,
    pluginConfig: { sessionId: 'ag-flaky-session', agentRetryInitialMs: 40, agentRetryMs: 120, resumeRetryAttempts: 3 },
  })
  try {
    const ready = await h.waitReady(8000)
    check(
      'S7 resume 遇到瞬时错误（agent factory 未就绪）时重试 resume，不会误建新会话',
      h.host.agents.created.length === 0
        && h.host.agents.resumed.length === 3
        && ready.sessionId === 'ag-flaky-session'
        && ready.resumed === true,
      JSON.stringify({ created: h.host.agents.created.length, resumeCalls: h.host.agents.resumed.length, sessionId: ready.sessionId }),
    )
    check(
      'S8 插件日志记录 resume 失败次数（hub/driver 可诊断启动期竞态）',
      h.logLines().filter((line) => line.kind === 'agent/resume-failed').length === 2,
      JSON.stringify(h.logLines().filter((line) => line.kind === 'agent/resume-failed').map((line) => line.attempt)),
    )
  } finally {
    await h.cleanup()
  }
}

/** launcher-merged web fields must survive the plugin's ready rewrite on reconnect. */
async function caseReadyPreservesWebFields() {
  const h = await Harness.create('ready-web-fields')
  try {
    const ready = await h.waitReady()
    // driver/launch.mjs merges the web entry point into ready.json after startup.
    const record = readJson(h.readyFile)
    Object.assign(record, {
      web: true,
      webUrl: 'http://127.0.0.1:58418/?token=web-token-abcdefghijklmnopqrstuvwxyz',
      webPort: 58418,
      webToken: 'web-token-abcdefghijklmnopqrstuvwxyz',
    })
    fs.writeFileSync(h.readyFile, `${JSON.stringify(record)}\n`, { mode: 0o600 })
    fs.chmodSync(h.readyFile, 0o600)
    // Hub restart → plugin reconnects, re-sends ready, and rewrites ready.json.
    const oldHub = h.hub
    await oldHub.close({ unlink: false })
    const newHub = new FakeHub(h.pluginConfig.hubSocket, { token: h.pluginConfig.token })
    await newHub.listen()
    h.hub = newHub
    await newHub.waitForType('ready', { timeoutMs: 6000 })
    await sleepUntil(() => readJson(h.readyFile)?.web === true, 4000, 'ready.json rewrite with web fields')
    const rewritten = readJson(h.readyFile)
    check(
      'WP1 hub 重连重写 ready.json 后，launcher 合并的 webUrl/webPort/webToken 仍在（leader 聊天入口不丢）',
      Boolean(rewritten) && rewritten.web === true
        && rewritten.webUrl === record.webUrl && rewritten.webPort === 58418 && rewritten.webToken === record.webToken
        && rewritten.sessionId === ready.sessionId,
      JSON.stringify({ port: rewritten && rewritten.webPort, hasUrl: Boolean(rewritten && rewritten.webUrl) }),
    )
    check(
      'WP2 重写后的 ready.json 仍是 0600（web token 文件不降级权限）',
      fileMode(h.readyFile) === 0o600,
      `mode=${fileMode(h.readyFile).toString(8)}`,
    )
  } finally {
    await h.cleanup()
  }
}

/** Agent boot failure: status=error to hub, NOT_READY deliver, retry then recover. */
async function caseBootFailure() {
  const agents = new FakeAgents()
  agents.createError = Object.assign(new Error('no model route configured'), { code: 'NO_MODEL_ROUTE' })
  const h = await Harness.create('boot-failure', { agents, pluginConfig: { agentRetryMs: 120 } })
  try {
    const errorEvent = await h.hub.waitForFrame(
      (item) => item.frame.type === 'event' && item.frame.event === 'status' && item.frame.status === 'error',
      { timeoutMs: 5000 },
    )
    check(
      'B1 agent 创建失败时上报 status=error 事件（带 code/message），Host 不崩溃',
      errorEvent.frame.error && errorEvent.frame.error.code === 'NO_MODEL_ROUTE' && errorEvent.frame.error.message.includes('no model route'),
      JSON.stringify(errorEvent.frame).slice(0, 300),
    )
    const delivery = await h.hub.deliver('in_boot', 'hello', 'followup')
    check(
      'B2 agent 未就绪时 deliver 回 NOT_READY（hub 据此不推进水位）',
      delivery.ok === false && delivery.applied === null && delivery.error.code === 'NOT_READY',
      JSON.stringify(delivery),
    )
    await sleepUntil(() => h.host.agents.created.length >= 2, 3000, 'create retry')
    check(
      'B3 创建失败按退避重试，不会一次失败就永久死掉',
      h.host.agents.created.length >= 2,
      `createAttempts=${h.host.agents.created.length}`,
    )
    agents.createError = null
    const ready = await h.waitReady(6000)
    check(
      'B4 重试成功后补发 ready 并恢复可用（ready.json 写出）',
      typeof ready.sessionId === 'string' && fs.existsSync(h.readyFile),
      `sessionId=${ready.sessionId}`,
    )
    const handle = h.host.agents.handles.get(ready.sessionId)
    const ok = await h.hub.deliver('in_boot_ok', 'now works', 'followup')
    check('B5 恢复后 deliver 正常投递', ok.ok === true && handle.calls.followup.length === 1, JSON.stringify(ok))
  } finally {
    await h.cleanup()
  }
}

/** Protocol robustness: unknown frames / malformed line / orphan results. */
async function caseProtocolRobustness() {
  const h = await Harness.create('protocol')
  try {
    const ready = await h.waitReady()
    const conn = h.hub.latestConnection()
    h.hub.send(conn, { type: 'mystery.frame', payload: 1 })
    h.hub.send(conn, { type: 'error', error: { code: 'UNKNOWN_TYPE', message: 'unknown frame type' } })
    h.hub.send(conn, { type: 'tool_result', requestId: 'tc-does-not-exist', ok: true, result: {} })
    conn.socket.write('{ this is not json\n')
    h.hub.send(conn, { type: 'pong', ts: Date.now() })
    const delivery = await h.hub.deliver('in_after_junk', 'still alive', 'followup')
    check(
      'P1 未知帧 / error 帧 / 孤儿 tool_result / 坏 JSON 不打断连接',
      delivery.ok === true && delivery.applied === 'followup',
      JSON.stringify(delivery),
    )
    const from = h.hub.mark()
    const pending = h.callTool('room_read', { limit: 1 })
    const call = await h.hub.waitForType('tool_call', { from })
    h.hub.replyTool(call, { ok: true, result: { ok: true, messages: [], latestSeq: 0, yourSeq: 0 } })
    const value = await pending
    check('P2 乱帧之后 tool_call 仍可用', value.ok === true && Array.isArray(value.messages), JSON.stringify(value))
    const logLines = h.logLines()
    check(
      'P3 未知帧被记录到插件日志（可诊断，不静默）',
      logLines.some((line) => line.kind === 'hub/unknown-frame' || line.kind === 'hub/error-frame'),
      JSON.stringify(logLines.filter((line) => String(line.kind).startsWith('hub/')).map((line) => line.kind).slice(-6)),
    )
    check('P4 坏 JSON 被记录且不致命', logLines.some((line) => line.kind === 'hub/bad-json'), 'hub/bad-json log present')
    check('P5 sessionId 不变（未因乱帧重建 agent）', h.host.agents.created.length === 1 && h.lastReadyFrame.sessionId === ready.sessionId, h.lastReadyFrame.sessionId)
  } finally {
    await h.cleanup()
  }
}

/** launch.mjs config contract: paths, env injection, credential handling. */
async function caseLaunchContract() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-launch-'))
  const savedKey = process.env.DEEPSEEK_API_KEY
  const savedCredFile = process.env.AG_CREDENTIALS_FILE
  try {
    const agentDir = path.join(root, 'agents', 'A')
    const hubSocket = path.join(root, 'hub.sock')
    const credFile = path.join(root, 'credentials.yaml')
    fs.writeFileSync(credFile, 'DEEPSEEK_API_KEY: sk-test-abc123\n')
    delete process.env.DEEPSEEK_API_KEY

    const settings = normalizeOptions({
      agentId: 'a_X',
      agentName: 'X',
      agentDir,
      hubSocket,
      token: 'test-token',
      sessionId: 'ag-old',
      provider: 'deepseek-official',
      model: 'deepseek-flash',
      permissionMode: 'danger-full-access',
      credentialsFile: credFile,
      env: {}, // isolated base env: nothing inherited from the test runner
    })
    check(
      'Q1 launch 路径契约：dshHome=<agentDir>/dsh-home、profile=<dshHome>/profiles/ag、cwd=<agentDir>/work',
      settings.dshHome === path.join(agentDir, 'dsh-home')
        && settings.profileDir === path.join(agentDir, 'dsh-home', 'profiles', 'ag')
        && settings.cwd === path.join(agentDir, 'work')
        && settings.profile === 'ag',
      JSON.stringify({ dshHome: settings.dshHome, profileDir: settings.profileDir, cwd: settings.cwd }),
    )
    check(
      'Q2 --credentials-file 被解析成 DEEPSEEK_API_KEY（sk-* 原样，不写日志/不打印）',
      settings.apiKey === 'sk-test-abc123',
      `apiKey=${settings.apiKey === 'sk-test-abc123' ? 'sk-test-abc123(ok)' : JSON.stringify(settings.apiKey)}`,
    )
    const env = buildHostEnv(settings)
    check(
      'Q3 Host 环境注入：独立 DSH_HOME/DSH_AGENTS_HOME + 全部 AG_* + 模型/权限/凭据',
      env.DSH_HOME === settings.dshHome
        && env.DSH_AGENTS_HOME === path.join(settings.dshHome, 'agents-home')
        && env.AG_HUB_SOCKET === hubSocket
        && env.AG_AGENT_ID === 'a_X'
        && env.AG_AGENT_TOKEN === 'test-token'
        && env.AG_SESSION_ID === 'ag-old'
        && env.AG_CWD === settings.cwd
        && env.AG_PLUGIN_LOG === path.join(agentDir, 'plugin.jsonl')
        && env.AG_READY_FILE === path.join(agentDir, 'ready.json')
        && env.AG_PROVIDER === 'deepseek-official'
        && env.AG_MODEL === 'deepseek-flash'
        && env.DSH_PERMISSION_MODE === 'danger-full-access'
        && env.DEEPSEEK_API_KEY === 'sk-test-abc123',
      JSON.stringify({ DSH_HOME: env.DSH_HOME, AG_AGENT_ID: env.AG_AGENT_ID, hasKey: Boolean(env.DEEPSEEK_API_KEY) }),
    )

    const inherited = normalizeOptions({
      agentId: 'a_X',
      agentDir,
      hubSocket,
      token: 'test-token',
      env: {
        DSH_PROFILE: 'web',
        DSH_PROFILE_DIR: '/home/someone/.dsh/profiles/web',
        DSH_AGENT_PRESET: 'standard',
        AG_AGENT_ID: 'a_stale_other_agent',
        AG_HUB_SOCKET: '/tmp/stale.sock',
        DEEPSEEK_API_KEY: 'sk-inherited',
      },
    })
    const inheritedEnv = buildHostEnv(inherited)
    check(
      'Q4 不继承调用方的 DSH_PROFILE/DSH_PROFILE_DIR/DSH_AGENT_PRESET 与别的 agent 的 AG_*（防串环境）',
      !Object.hasOwn(inheritedEnv, 'DSH_PROFILE')
        && !Object.hasOwn(inheritedEnv, 'DSH_PROFILE_DIR')
        && !Object.hasOwn(inheritedEnv, 'DSH_AGENT_PRESET')
        && inheritedEnv.AG_AGENT_ID === 'a_X'
        && inheritedEnv.AG_HUB_SOCKET === hubSocket,
      JSON.stringify({ DSH_PROFILE: inheritedEnv.DSH_PROFILE ?? null, AG_AGENT_ID: inheritedEnv.AG_AGENT_ID }),
    )

    // AG_CREDENTIALS_FILE env fallback (smoke's second credential source)
    process.env.AG_CREDENTIALS_FILE = credFile
    const viaEnv = normalizeOptions({ agentId: 'a_X', agentDir, hubSocket, token: 't', env: {} })
    delete process.env.AG_CREDENTIALS_FILE
    check(
      'Q5 AG_CREDENTIALS_FILE 环境变量同样能提供凭据（CLI/launch 两种入口一致）',
      viaEnv.apiKey === 'sk-test-abc123' && viaEnv.credentialsFile === credFile,
      `apiKey=${viaEnv.apiKey === 'sk-test-abc123' ? 'parsed(ok)' : JSON.stringify(viaEnv.apiKey)}`,
    )

    const jsonCredFile = path.join(root, 'credentials.json')
    fs.writeFileSync(jsonCredFile, '{"DEEPSEEK_API_KEY":"sk-json-xyz789"}\n')
    const viaJson = normalizeOptions({ agentId: 'a_X', agentDir, hubSocket, token: 't', credentialsFile: jsonCredFile, env: {} })
    check('Q6 凭据文件兼容 JSON 形状（"DEEPSEEK_API_KEY": "sk-…"）', viaJson.apiKey === 'sk-json-xyz789', `apiKey=${viaJson.apiKey}`)
  } finally {
    if (savedKey !== undefined) process.env.DEEPSEEK_API_KEY = savedKey
    if (savedCredFile !== undefined) process.env.AG_CREDENTIALS_FILE = savedCredFile
    else delete process.env.AG_CREDENTIALS_FILE
    fs.rmSync(root, { recursive: true, force: true })
  }
}

/** Web-mode pure helpers: URL parsing, redaction, port resolution, perms. */
async function caseWebHelpers() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-webunit-'))
  try {
    const sample = 'noise line\ndsh web: http://127.0.0.1:58418/?token=AbC_-123xyz\nmore noise'
    const parsed = parseWebStartup(sample)
    check(
      'W1 解析 dsh web 启动行 → url/port/token',
      Boolean(parsed) && parsed.port === 58418 && parsed.token === 'AbC_-123xyz'
        && parsed.url === 'http://127.0.0.1:58418/?token=AbC_-123xyz',
      JSON.stringify(parsed),
    )
    check(
      'W2 无启动行 / 非 loopback / 缺 token 时返回 null（不误抓）',
      parseWebStartup('nothing here') === null
        && parseWebStartup('dsh web: http://10.0.0.1:58418/?token=x') === null
        && parseWebStartup('dsh web: http://127.0.0.1:58418/') === null,
      'invalid inputs rejected',
    )
    check(
      'W3 日志脱敏：token= 与 sk-* 都不出现在 launcher 日志里',
      redactSecrets(`dsh web: http://127.0.0.1:1/?token=${'a'.repeat(43)} key=sk-abcdefghijklmnop`)
        === 'dsh web: http://127.0.0.1:1/?token=<redacted> key=sk-<redacted>',
      redactSecrets('x token=abc sk-1234567890abcdef'),
    )
    const agentDir = path.join(root, 'agent')
    fs.mkdirSync(agentDir, { recursive: true, mode: 0o700 })
    const flag = resolveWebPort({ webPort: 7001, agentDir })
    writeAgentConfig(agentDir, { webPort: 7002 })
    const fromConfig = resolveWebPort({ agentDir })
    fs.rmSync(path.join(agentDir, 'agent.json'))
    const random = resolveWebPort({ agentDir })
    check(
      'W4 端口优先级：--web-port > <agentDir>/agent.json > 随机 0',
      flag.port === 7001 && flag.source === 'flag'
        && fromConfig.port === 7002 && fromConfig.source === 'agent-config'
        && random.port === 0 && random.source === 'random',
      JSON.stringify({ flag, fromConfig, random }),
    )
    check(
      'W5 非法 --web-port 明确报错（不是静默当 0/1）',
      throws(() => resolveWebPort({ webPort: 'abc', agentDir }))
        && throws(() => resolveWebPort({ webPort: 70000, agentDir }))
        && throws(() => resolveWebPort({ webPort: true, agentDir })),
      'invalid ports rejected',
    )
    const headless = normalizeOptions({ agentId: 'a', agentDir, hubSocket: '/tmp/x.sock', token: 't', env: {} })
    check(
      'W6 headless argv 不变：dsh --profile ag',
      JSON.stringify(buildDshArgs(headless)) === '["--profile","ag"]',
      JSON.stringify(buildDshArgs(headless)),
    )
    const webSettings = normalizeOptions({ agentId: 'a', agentDir, hubSocket: '/tmp/x.sock', token: 't', web: true, env: {} })
    check(
      'W7 web argv：dsh --profile ag-web --no-open --host 127.0.0.1 --port <port>',
      JSON.stringify(buildDshArgs(webSettings, 0)) === '["--profile","ag-web","--no-open","--host","127.0.0.1","--port","0"]'
        && JSON.stringify(buildDshArgs(webSettings, 58418)).includes('"58418"'),
      JSON.stringify(buildDshArgs(webSettings, 0)),
    )
    const readyFile = path.join(agentDir, 'ready.json')
    fs.writeFileSync(readyFile, JSON.stringify({ agentId: 'a', sessionId: 's1', pid: 123 }))
    const merged = mergeWebIntoReadyFile(readyFile, { url: 'http://127.0.0.1:58418/?token=abc', port: 58418, token: 'abc' })
    check(
      'W8 ready.json 合并 {webUrl,webPort,webToken}：保留原字段、web:true、文件 0600',
      merged.agentId === 'a' && merged.sessionId === 's1' && merged.web === true
        && merged.webUrl === 'http://127.0.0.1:58418/?token=abc' && merged.webPort === 58418 && merged.webToken === 'abc'
        && fileMode(readyFile) === 0o600,
      JSON.stringify({ mode: fileMode(readyFile).toString(8), keys: Object.keys(merged) }),
    )
    const agentDir2 = path.join(root, 'agent2')
    fs.mkdirSync(agentDir2, { recursive: true })
    fs.chmodSync(agentDir2, 0o755)
    const hostLog = path.join(agentDir2, 'host.log')
    fs.writeFileSync(hostLog, 'x', { mode: 0o644 })
    fs.chmodSync(hostLog, 0o644)
    secureAgentPaths(agentDir2)
    check(
      'W9 secureAgentPaths：agent 目录 0700、host.log 等敏感文件 0600',
      fileMode(agentDir2) === 0o700 && fileMode(hostLog) === 0o600,
      JSON.stringify({ dir: fileMode(agentDir2).toString(8), hostLog: fileMode(hostLog).toString(8) }),
    )
  } finally {
    fs.rmSync(root, { recursive: true, force: true })
  }
}

/** Web mode end-to-end against a fake `dsh` binary (no real DSH needed). */
async function caseWebLaunchFakeDsh() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-weblaunch-'))
  const hubSocket = path.join(root, 'hub.sock')
  const hub = new FakeHub(hubSocket, { token: 'agent-token' })
  await hub.listen()
  const dshBin = makeFakeDshBin(root)
  const agentDir = path.join(root, 'agents', 'W')
  const loggerLines = []
  const baseOptions = {
    agentId: 'a_W',
    agentName: 'W',
    agentDir,
    hubSocket,
    token: 'agent-token',
    dshBin,
    web: true,
    logger: (line) => loggerLines.push(line),
    timeoutMs: 30000,
    env: { ...process.env },
  }
  try {
    const first = await launch({ ...baseOptions, webPort: 0 })
    check(
      'W10 假 dsh web 启动：从 host.log 解析出 webUrl/webPort/webToken 并 resolve',
      first.web === true
        && /^http:\/\/127\.0\.0\.1:\d+\/\?token=[A-Za-z0-9_-]+$/.test(first.webUrl)
        && first.webPort > 0 && first.webToken.length >= 20 && first.portSource === 'flag',
      JSON.stringify({ port: first.webPort, portSource: first.portSource, tokenLen: first.webToken.length }),
    )
    const readyFile = path.join(agentDir, 'ready.json')
    const ready = readJson(readyFile)
    check(
      'W11 ready.json 含 webUrl/webPort/webToken，且与 launch 返回值一致',
      Boolean(ready) && ready.web === true && ready.webUrl === first.webUrl
        && ready.webPort === first.webPort && ready.webToken === first.webToken
        && ready.sessionId === first.sessionId,
      JSON.stringify({ sessionId: ready && ready.sessionId, port: ready && ready.webPort }),
    )
    check(
      'W12 权限位：agent 目录 0700；ready.json/host.log/agent.json/host.pid 0600',
      fileMode(agentDir) === 0o700
        && fileMode(readyFile) === 0o600
        && fileMode(path.join(agentDir, 'host.log')) === 0o600
        && fileMode(path.join(agentDir, 'agent.json')) === 0o600
        && fileMode(path.join(agentDir, 'host.pid')) === 0o600,
      JSON.stringify({
        dir: fileMode(agentDir).toString(8),
        ready: fileMode(readyFile).toString(8),
        hostLog: fileMode(path.join(agentDir, 'host.log')).toString(8),
      }),
    )
    const profileManifest = readJson(path.join(agentDir, 'dsh-home', 'profiles', 'ag-web', 'package.json'))
    const bundles = profileManifest && profileManifest.dsh && profileManifest.dsh.profile
      ? profileManifest.dsh.profile.bundles
      : []
    check(
      'W13 ag-web profile 幂等物化：base + dsh-web-app + driver bundle，装在 <agentDir>/dsh-home 下',
      bundles.includes('@deepseek-ai/dsh-base') && bundles.includes('@deepseek-ai/dsh-web-app') && bundles.includes('ag-driver-host')
        && path.join(agentDir, 'dsh-home', 'profiles', 'ag-web').startsWith(agentDir),
      JSON.stringify(bundles),
    )
    const agentConfig = readAgentConfig(agentDir)
    check(
      'W14 实际端口写进 <agentDir>/agent.json（下次重启复用的依据）',
      agentConfig.web === true && agentConfig.webPort === first.webPort && agentConfig.webProfile === 'ag-web',
      JSON.stringify(agentConfig),
    )
    const boot1 = readJsonl(path.join(agentDir, 'fake-dsh-invocations.jsonl')).filter((item) => item.kind === 'boot').at(-1)
    check(
      'W15 首次启动 argv：--profile ag-web --no-open --host 127.0.0.1 --port 0（随机端口）',
      Boolean(boot1) && boot1.profile === 'ag-web' && boot1.web === true && boot1.port === 0
        && JSON.stringify(boot1.args) === '["--profile","ag-web","--no-open","--host","127.0.0.1","--port","0"]',
      JSON.stringify(boot1 && boot1.args),
    )
    const tokenProbe = await fetchProbe(first.webUrl)
    const setCookie = tokenProbe.headers.get('set-cookie') || ''
    check(
      'W16 解析出的 URL 真的可达：token URL → 303 + Set-Cookie',
      tokenProbe.status === 303 && /dsh-auth-fake=/.test(setCookie),
      `status=${tokenProbe.status}`,
    )
    const cookie = setCookie.split(';')[0]
    const baseUrl = `http://127.0.0.1:${first.webPort}/`
    const noCookie = await fetchProbe(baseUrl)
    const withCookie = await fetchProbe(baseUrl, { headers: { cookie } })
    check(
      'W17 无 cookie 401、带 cookie 200（token→cookie 登录链路）',
      noCookie.status === 401 && withCookie.status === 200 && withCookie.body.includes('fake dsh web'),
      JSON.stringify({ noCookie: noCookie.status, withCookie: withCookie.status }),
    )
    const pluginLog = path.join(agentDir, 'plugin.jsonl')
    check(
      'W18 web token 不泄露到 launcher 日志、plugin.jsonl 或 hub 帧（只在 ready.json/host.log）',
      !loggerLines.join('\n').includes(first.webToken)
        && !(fs.existsSync(pluginLog) && fs.readFileSync(pluginLog, 'utf8').includes(first.webToken))
        && !JSON.stringify(hub.frames).includes(first.webToken),
      JSON.stringify({ launcherLines: loggerLines.length, hubFrames: hub.frames.length }),
    )
    const stopped = await first.stop()
    check(
      'W19 SIGTERM 停 Host 后 ready.json 被清理（旧标记不会骗过下次启动）',
      stopped === 'sigterm' && !fs.existsSync(readyFile),
      `stop=${stopped} readyFile=${fs.existsSync(readyFile)}`,
    )
    const second = await launch({ ...baseOptions, sessionId: first.sessionId })
    check(
      'W20 重启默认从 agent.json 取端口：固定端口复用，且解析到的是新进程的新 token（不复用 host.log 旧启动行）',
      second.webPort === first.webPort && second.portSource === 'agent-config'
        && second.webToken !== first.webToken,
      JSON.stringify({ port: second.webPort, source: second.portSource, freshToken: second.webToken !== first.webToken }),
    )
    const boot2 = readJsonl(path.join(agentDir, 'fake-dsh-invocations.jsonl')).filter((item) => item.kind === 'boot').at(-1)
    check(
      'W21 第二次启动 --port 传固定端口（不是 0）',
      Boolean(boot2) && boot2.port === first.webPort && boot2.args.includes(String(first.webPort)),
      JSON.stringify(boot2 && boot2.args),
    )
    const oldCookieProbe = await fetchProbe(`http://127.0.0.1:${second.webPort}/`, { headers: { cookie } })
    check(
      'W22 固定端口重启后旧浏览器 cookie 仍有效（200，无需重新登录）',
      oldCookieProbe.status === 200,
      `status=${oldCookieProbe.status} port=${second.webPort}`,
    )
    await second.stop()
    const freePort = await findFreePort()
    const third = await launch({ ...baseOptions, webPort: freePort })
    check(
      'W23 显式 --web-port 覆盖 agent.json 里保存的端口',
      third.webPort === freePort && third.portSource === 'flag' && third.webUrl.includes(`:${freePort}/`),
      JSON.stringify({ port: third.webPort, source: third.portSource }),
    )
    await third.stop()

    // A busy fixed port must fail fast (before spawning another Host) with a
    // clear hint, otherwise two Hosts would fight over one browser authority.
    const occupied = net.createServer()
    const occupiedPort = await new Promise((resolve, reject) => {
      occupied.once('error', reject)
      occupied.listen(0, '127.0.0.1', () => resolve(occupied.address().port))
    })
    const bootsBefore = readJsonl(path.join(agentDir, 'fake-dsh-invocations.jsonl')).filter((item) => item.kind === 'boot').length
    let occupiedError = null
    try {
      await launch({ ...baseOptions, webPort: occupiedPort })
    } catch (error) {
      occupiedError = error
    } finally {
      occupied.close()
    }
    const bootsAfter = readJsonl(path.join(agentDir, 'fake-dsh-invocations.jsonl')).filter((item) => item.kind === 'boot').length
    check(
      'W25 固定端口被占用时快速失败并给出可操作提示（不会起第二个 Host 抢端口）',
      Boolean(occupiedError) && /already in use/.test(occupiedError.message)
        && /stop-pid/.test(occupiedError.message) && bootsAfter === bootsBefore,
      JSON.stringify({ message: occupiedError && occupiedError.message.split('\n')[0], spawned: bootsAfter - bootsBefore }),
    )
  } finally {
    await hub.close({ unlink: true })
    fs.rmSync(root, { recursive: true, force: true })
  }
}

/** Headless mode must be byte-for-byte unchanged (fake dsh sanity check). */
async function caseHeadlessLaunchFakeDsh() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-headless-'))
  const hubSocket = path.join(root, 'hub.sock')
  const hub = new FakeHub(hubSocket, { token: 'agent-token' })
  await hub.listen()
  const dshBin = makeFakeDshBin(root)
  const agentDir = path.join(root, 'agents', 'H')
  try {
    const run = await launch({
      agentId: 'a_H',
      agentDir,
      hubSocket,
      token: 'agent-token',
      dshBin,
      logger: () => {},
      timeoutMs: 30000,
      env: { ...process.env },
    })
    const ready = readJson(path.join(agentDir, 'ready.json'))
    const boot = readJsonl(path.join(agentDir, 'fake-dsh-invocations.jsonl')).filter((item) => item.kind === 'boot').at(-1)
    const manifest = readJson(path.join(agentDir, 'dsh-home', 'profiles', 'ag', 'package.json'))
    const bundles = manifest && manifest.dsh && manifest.dsh.profile ? manifest.dsh.profile.bundles : []
    check(
      'W24 headless 模式行为不变：argv 只有 --profile ag、ready 无 web 字段、profile=base+driver',
      run.web === false && run.webUrl === null && run.webPort === null
        && ready && !('webUrl' in ready) && !('webToken' in ready)
        && JSON.stringify(boot.args) === '["--profile","ag"]'
        && bundles.includes('@deepseek-ai/dsh-base') && bundles.includes('ag-driver-host'),
      JSON.stringify({ args: boot && boot.args, bundles, web: run.web }),
    )
    await run.stop()
  } finally {
    await hub.close({ unlink: true })
    fs.rmSync(root, { recursive: true, force: true })
  }
}

/** Hub not up yet (plugin starts first) → retries, then handshakes. */
async function caseLateHub() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'agdrv-late-'))
  const hubSocket = path.join(root, 'hub.sock')
  const agentDir = path.join(root, 'agent')
  const host = createFakeHost()
  apply(host.ctx, {
    agentId: 'a_late',
    token: TOKEN,
    agentDir,
    hubSocket,
    cwd: path.join(agentDir, 'work'),
    logFile: path.join(agentDir, 'plugin.jsonl'),
    readyFile: path.join(agentDir, 'ready.json'),
    quiet: true,
    reconnectMinMs: 20,
    reconnectMaxMs: 100,
  })
  let hub = null
  try {
    await sleep(250)
    check(
      'L1 hub 尚未启动时插件不崩溃、不写 ready.json，持续退避重连',
      !fs.existsSync(path.join(agentDir, 'ready.json')),
      `readyFile=${fs.existsSync(path.join(agentDir, 'ready.json'))}`,
    )
    hub = new FakeHub(hubSocket, { token: TOKEN })
    await hub.listen()
    const readyRecord = await hub.waitForType('ready', { timeoutMs: 6000 })
    await sleepUntil(() => fs.existsSync(path.join(agentDir, 'ready.json')), 3000, 'late ready marker')
    check(
      'L2 hub 后起也能完成握手（插件启动顺序不敏感）',
      readyRecord.frame.agentId === 'a_late' && fs.existsSync(path.join(agentDir, 'ready.json')),
      JSON.stringify(readyRecord.frame).slice(0, 200),
    )
    check('L3 后起 hub 收到 hello + ready 各一次', hub.hellos.length === 1 && hub.readies.length === 1, `hellos=${hub.hellos.length} readies=${hub.readies.length}`)
  } finally {
    await host.dispose()
    if (hub) await hub.close({ unlink: true })
    fs.rmSync(root, { recursive: true, force: true })
  }
}

/** Handshake not acked yet: tool calls fail fast; manual ack unblocks ready. */
async function caseHandshakeNotAcked() {
  const h = await Harness.create('no-ack', { hubOptions: { autoHello: false } })
  try {
    await h.hub.waitForType('hello', { timeoutMs: 3000 })
    let toolError = null
    try {
      await h.callTool('room_enter', { roomId: 'r1' })
    } catch (error) {
      toolError = error
    }
    check(
      'N1 hello 未被 hub 确认前，工具调用快速失败并说明连接未就绪',
      Boolean(toolError) && /HUB_DOWN/.test(toolError.message),
      toolError && toolError.message,
    )
    check('N2 hello 未确认时不写 ready.json', !fs.existsSync(h.readyFile), `readyFile=${fs.existsSync(h.readyFile)}`)
    const conn = h.hub.latestConnection()
    h.hub.send(conn, { type: 'hello_result', ok: true })
    const ready = await h.waitReady(5000)
    check(
      'N3 补发 hello_result ok 后继续走 ready（握手状态机可恢复）',
      typeof ready.sessionId === 'string' && h.hub.readies.length === 1,
      `sessionId=${ready.sessionId}`,
    )
  } finally {
    await h.cleanup()
  }
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------
const cases = [
  ['握手与 ready 标记', caseHandshake],
  ['hello 被拒后恢复', caseAuthRejectThenRecover],
  ['工具注册与 tool_call 转发', caseTools],
  ['deliver → steer/followup', caseDeliver],
  ['turn/status 事件上报', caseEvents],
  ['断线重连', caseReconnect],
  ['ready.json web 字段保留', caseReadyPreservesWebFields],
  ['插件卸载清理', caseDispose],
  ['sessionId resume', caseResume],
  ['resume 失败降级', caseResumeFallback],
  ['resume 瞬时失败重试', caseResumeTransientRetry],
  ['agent 启动失败与重试', caseBootFailure],
  ['协议健壮性', caseProtocolRobustness],
  ['launch 配置/环境契约', caseLaunchContract],
  ['web 模式纯函数', caseWebHelpers],
  ['web 模式 launch（假 dsh）', caseWebLaunchFakeDsh],
  ['headless 模式不变（假 dsh）', caseHeadlessLaunchFakeDsh],
  ['hub 后起', caseLateHub],
  ['hello 未确认', caseHandshakeNotAcked],
]

console.log(`# agent-groups driver test suite — ${new Date().toISOString()}`)
console.log(`# plugin: ${path.join(HERE, '..', 'plugin', 'index.js')}`)
console.log('')
for (const [label, fn] of cases) {
  console.log(`## ${label}`)
  try {
    await fn()
  } catch (error) {
    check(`${label}：用例未跑完`, false, String(error && error.stack ? error.stack.split('\n').slice(0, 6).join(' | ') : error))
  }
  console.log('')
}

if (WANT_E2E) {
  console.log('## real DSH Host end-to-end（launch.mjs + 独立 DSH_HOME/profile）')
  try {
    const { runE2e } = await import('./e2e-host.mjs')
    await runE2e({ check })
  } catch (error) {
    check('E2E 用例未跑完', false, String(error && error.stack ? error.stack.split('\n').slice(0, 8).join(' | ') : error))
  }
  console.log('')
}

const failed = checks.filter((item) => !item.pass)
console.log(`RESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
if (failed.length > 0) {
  console.log('failed checks:')
  for (const item of failed) console.log(`- ${item.name} :: ${item.detail}`)
}
process.exitCode = failed.length === 0 ? 0 : 1
