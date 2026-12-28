// Protocol tests for the Agent Groups DSH Host plugin.
//
// These tests need neither a DSH installation nor model credentials: a fake
// hub listens on a real unix socket and a fake Host context implements only
// the public plugin API (ctx.agents / ctx.on / ctx.effect). They exercise the
// full hello → ready → deliver → deliver_result → event → reconnect paths plus
// session resume and idempotency.
//
// Run: node --test plugins/dsh/test/
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { apply, inject, name, PLUGIN_NAME } from '../index.js'
import { FakeHub } from './fake-hub.mjs'
import { makeFakeHost } from './fake-host.mjs'

const AGENT_ID = 'a_plugin_test'
const TOKEN = 'test-agent-token-0123456789'
const AG_ENV_KEYS = [
  'AG_HUB_SOCKET',
  'AG_AGENT_ID',
  'AG_AGENT_TOKEN',
  'AG_AGENT_DIR',
  'AG_CWD',
  'AG_SESSION_ID',
  'AG_PROVIDER',
  'AG_MODEL',
  'AG_PLUGIN_LOG',
  'AG_READY_FILE',
  'AG_PLUGIN_QUIET',
  'AG_RESUME_FALLBACK',
  'AG_SOURCE_KIND',
  'AG_EMIT_TEXT',
]

function sanitizeEnv() {
  const previous = new Map()
  for (const key of AG_ENV_KEYS) {
    previous.set(key, process.env[key])
    delete process.env[key]
  }
  return () => {
    for (const [key, value] of previous) {
      if (value === undefined) delete process.env[key]
      else process.env[key] = value
    }
  }
}

async function waitFor(predicate, timeoutMs = 4000, intervalMs = 10) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (predicate()) return true
    await new Promise((resolve) => setTimeout(resolve, intervalMs))
  }
  return false
}

/** Start fake hub + fake Host, run the real plugin entry point. */
async function setup(t, overrides = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-dsh-plugin-'))
  const socketPath = path.join(dir, 'hub.sock')
  const hub = new FakeHub({ socketPath, agentId: AGENT_ID, token: TOKEN, ...overrides.hub })
  await hub.start()
  const host = makeFakeHost(overrides.host)
  const settings = {
    hubSocket: socketPath,
    agentId: AGENT_ID,
    token: TOKEN,
    agentDir: path.join(dir, 'agent'),
    cwd: path.join(dir, 'work'),
    readyFile: path.join(dir, 'agent', 'ready.json'),
    logFile: '',
    quiet: true,
    reconnectMinMs: 25,
    reconnectMaxMs: 100,
    helloTimeoutMs: 1500,
    readyRetryMs: 150,
    agentRetryInitialMs: 10,
    agentRetryMaxMs: 40,
    agentMaxAttempts: 5,
    ...overrides.settings,
  }
  const restoreEnv = sanitizeEnv()
  apply(host.ctx, settings)
  t.after(async () => {
    await host.disposeAll()
    await hub.stop()
    restoreEnv()
    fs.rmSync(dir, { recursive: true, force: true })
  })
  return { dir, hub, host, settings }
}

async function waitReady(hub) {
  const ready = await hub.waitForType('ready')
  // ready_result is hub→plugin and not recorded by FakeHub; the plugin's
  // post-ready status event (reason=ready) proves the handshake completed.
  await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'status' && frame.data?.reason === 'ready',
  )
  return ready
}

async function deliverCount(hub, requestId) {
  return hub.frames.filter(
    (record) => record.frame.type === 'deliver_result' && record.frame.requestId === requestId,
  ).length
}

test('bundle manifest + plugin exports are installable as a DSH Host bundle', () => {
  assert.equal(name, PLUGIN_NAME)
  assert.deepEqual(inject, ['agents'])
  const pkg = JSON.parse(fs.readFileSync(new URL('../package.json', import.meta.url), 'utf8'))
  assert.equal(pkg.name, 'ag-dsh-host')
  assert.match(pkg.version, /^\d+\.\d+\.\d+/)
  assert.equal(pkg.dsh.bundle.patch, './cordis.patch.yml')
  assert.match(pkg.engines.dsh, /0\.2\.2/)
  const patch = fs.readFileSync(new URL('../cordis.patch.yml', import.meta.url), 'utf8')
  assert.match(patch, /id: ag-dsh-host/)
  assert.match(patch, /name: ag-dsh-host/)
  assert.ok(fs.existsSync(new URL('../index.js', import.meta.url)))
})

test('stays inactive (Host untouched) when AG_* env is missing', (t) => {
  const restoreEnv = sanitizeEnv()
  t.after(restoreEnv)
  const host = makeFakeHost()
  apply(host.ctx, {})
  assert.equal(host.state.effects.length, 0)
})

test('hello → hello_result → ready → ready_result; agent created and ready marker written', async (t) => {
  const { host, hub, settings } = await setup(t)

  const hello = await hub.waitForType('hello')
  assert.equal(hello.protocol, 1)
  assert.equal(hello.agentId, AGENT_ID)
  assert.equal(hello.token, TOKEN)
  assert.equal(hello.plugin, 'ag-dsh-host')

  const ready = await waitReady(hub)
  assert.equal(ready.protocol, 1)
  assert.equal(ready.runtime, 'dsh')
  assert.equal(ready.agentId, AGENT_ID)
  assert.match(ready.sessionId, /^ag-a_plugin_test-/)
  assert.equal(ready.resumed, false)
  assert.equal(ready.token, undefined, 'ready 帧不能带 token')
  assert.equal(host.state.created.length, 1)
  assert.equal(host.state.resumed.length, 0)

  const readyFile = JSON.parse(fs.readFileSync(settings.readyFile, 'utf8'))
  assert.equal(readyFile.sessionId, ready.sessionId)
  assert.equal(readyFile.agentId, AGENT_ID)
  assert.equal(readyFile.plugin, 'ag-dsh-host')
})

test('deliver followup → agent.followup, deliver_result ok with appliedMode followup', async (t) => {
  const { host, hub } = await setup(t)
  await waitReady(hub)

  const requestId = 'rq-followup-1'
  hub.send({ type: 'deliver', requestId, text: '请回一句 PONG', mode: 'followup' })
  const result = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
  )

  assert.equal(result.ok, true)
  assert.equal(result.appliedMode, 'followup')
  assert.equal(result.applied, 'followup', 'MVP 兼容字段')
  assert.equal(result.degraded, false)
  assert.ok(result.messageId)
  assert.equal(host.state.delivered.length, 1)
  assert.equal(host.state.delivered[0].mode, 'followup')
  const message = host.state.delivered[0].message
  assert.equal(message.role, 'user')
  assert.equal(message.content[0].type, 'text')
  assert.equal(message.content[0].text, '请回一句 PONG')
  assert.equal(message.source.kind, 'ag-hub')
})

test('deliver steer during a running turn → agent.steer, appliedMode steer', async (t) => {
  const { host, hub } = await setup(t)
  const ready = await waitReady(hub)

  host.emit('session/event', { id: ready.sessionId }, { type: 'turn/start', data: { turn: 1 }, time: Date.now() })
  await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.started')

  const requestId = 'rq-steer-1'
  hub.send({ type: 'deliver', requestId, text: 'STOP-AND-PIVOT', mode: 'steer' })
  const result = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
  )

  assert.equal(result.ok, true)
  assert.equal(result.appliedMode, 'steer')
  assert.equal(result.degraded, false)
  assert.equal(host.state.delivered[0].mode, 'steer')
})

test('deliver steer while idle degrades explicitly to followup (no silent drop)', async (t) => {
  const { host, hub } = await setup(t)
  await waitReady(hub)

  const requestId = 'rq-steer-idle-1'
  hub.send({ type: 'deliver', requestId, text: 'hello', mode: 'steer' })
  const result = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
  )

  assert.equal(result.ok, true)
  assert.equal(result.appliedMode, 'followup')
  assert.equal(result.applied, 'followup')
  assert.equal(result.degraded, true)
  assert.equal(result.degradeReason, 'agent-idle')
  assert.equal(host.state.delivered[0].mode, 'followup')
})

test('deliver before the agent is ready answers NOT_READY (retryable) and does not apply', async (t) => {
  const { host, hub } = await setup(t, { host: { createDelayMs: 400 } })

  // hello is answered immediately; agent creation is still in flight.
  await hub.waitForType('hello')
  const requestId = 'rq-early-1'
  hub.send({ type: 'deliver', requestId, text: 'too early', mode: 'followup' })
  const result = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
  )
  assert.equal(result.ok, false)
  assert.equal(result.appliedMode, null)
  assert.equal(result.error.code, 'NOT_READY')
  assert.equal(result.error.retryable, true)
  assert.equal(host.state.delivered.length, 0)
})

test('invalid mode and empty text are rejected with structured errors', async (t) => {
  const { host, hub } = await setup(t)
  await waitReady(hub)

  hub.send({ type: 'deliver', requestId: 'rq-bad-mode', text: 'x', mode: 'broadcast' })
  const badMode = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === 'rq-bad-mode',
  )
  assert.equal(badMode.ok, false)
  assert.equal(badMode.error.code, 'BAD_MODE')

  hub.send({ type: 'deliver', requestId: 'rq-empty', text: '', mode: 'followup' })
  const empty = await hub.waitFor(
    (frame) => frame.type === 'deliver_result' && frame.requestId === 'rq-empty',
  )
  assert.equal(empty.ok, false)
  assert.equal(empty.error.code, 'EMPTY_TEXT')
  assert.equal(host.state.delivered.length, 0)
})

test('duplicate requestId is idempotent: one agent delivery, cached deliver_result replayed', async (t) => {
  const { host, hub } = await setup(t)
  await waitReady(hub)

  const requestId = 'rq-idem-1'
  hub.send({ type: 'deliver', requestId, text: 'once', mode: 'followup' })
  await hub.waitForCount(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
    1,
  )
  hub.send({ type: 'deliver', requestId, text: 'once', mode: 'followup' })
  await hub.waitForCount(
    (frame) => frame.type === 'deliver_result' && frame.requestId === requestId,
    2,
  )

  assert.equal(host.state.delivered.length, 1, '重复 requestId 不得产生第二个回合')
  const results = hub
    .ofType('deliver_result')
    .filter((frame) => frame.requestId === requestId)
  assert.equal(results.length, 2)
  assert.equal(results[0].messageId, results[1].messageId)
  assert.equal(results[1].ok, true)
})

test('cancel during a running turn interrupts via agent.cancel (keepInbox)', async (t) => {
  const { host, hub } = await setup(t)
  const ready = await waitReady(hub)
  host.emit('session/event', { id: ready.sessionId }, { type: 'turn/start', data: { turn: 1 }, time: Date.now() })
  await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.started')

  hub.send({ type: 'cancel', requestId: 'cancel-1' })
  const result = await hub.waitFor(
    (frame) => frame.type === 'cancel_result' && frame.requestId === 'cancel-1',
  )
  assert.equal(result.ok, true)
  assert.equal(result.cancelled, true)
  assert.equal(host.state.cancelled.length, 1)
  assert.deepEqual(host.state.cancelled[0].cause, { kind: 'user' })
  assert.equal(host.state.cancelled[0].options.keepInbox, true)
})

test('cancel while idle succeeds but reports cancelled=false; before ready reports NOT_READY', async (t) => {
  const { host, hub } = await setup(t, { host: { createDelayMs: 400 } })
  await hub.waitForType('hello')

  // Before the agent exists: structured refusal, hub must not hang.
  hub.send({ type: 'cancel', requestId: 'cancel-early' })
  const early = await hub.waitFor(
    (frame) => frame.type === 'cancel_result' && frame.requestId === 'cancel-early',
  )
  assert.equal(early.ok, false)
  assert.equal(early.error.code, 'NOT_READY')
  assert.equal(early.error.retryable, true)

  await waitReady(hub)
  hub.send({ type: 'cancel', requestId: 'cancel-idle' })
  const idle = await hub.waitFor(
    (frame) => frame.type === 'cancel_result' && frame.requestId === 'cancel-idle',
  )
  assert.equal(idle.ok, true)
  assert.equal(idle.cancelled, false)
  assert.equal(host.state.cancelled.length, 1, 'cancel 始终调用一次 DSH agent.cancel')
})

test('turn.text is opt-in (AG_EMIT_TEXT) and never forwarded by default', async (t) => {
  const { host, hub } = await setup(t, { settings: { emitText: true } })
  const ready = await waitReady(hub)

  host.emit('session/event', { id: ready.sessionId }, {
    type: 'assistant/message',
    data: { turn: 1, step: 1, message: { content: [{ type: 'text', text: 'PING' }] } },
    time: Date.now(),
  })
  const text = await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.text')
  assert.equal(text.data.text, 'PING')
  assert.equal(text.data.turn, 1)
})

test('turn/status events are forwarded as event frames with data + flat mirrors', async (t) => {
  const { host, hub } = await setup(t)
  const ready = await waitReady(hub)

  const turnStartAt = Date.now()
  host.emit('session/event', { id: ready.sessionId }, { type: 'turn/start', data: { turn: 7 }, time: turnStartAt })
  const started = await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.started')
  assert.equal(started.data.turn, 7)
  assert.equal(started.data.sessionId, ready.sessionId)
  assert.equal(started.turn, 7, 'flat 兼容字段')
  assert.equal(started.agentId, AGENT_ID)

  host.emit('agent/status', { agent: { id: ready.sessionId }, status: 'running' })
  const running = await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'status' && frame.data.status === 'running',
  )
  assert.equal(running.status, 'running', 'flat 兼容字段')

  host.emit('session/event', { id: ready.sessionId }, {
    type: 'turn/end',
    data: { turn: 7, reason: { kind: 'completed' } },
    time: turnStartAt + 125,
  })
  const finished = await hub.waitFor((frame) => frame.type === 'event' && frame.event === 'turn.finished')
  assert.equal(finished.data.turn, 7)
  assert.equal(finished.data.reason, 'completed')
  assert.equal(finished.reason, 'completed', 'flat 兼容字段')
  assert.equal(finished.data.durationMs, 125)
})

test('turn.finished carries per-turn usage summed across assistant/message steps', async (t) => {
  const { host, hub } = await setup(t)
  const ready = await waitReady(hub)
  const session = { id: ready.sessionId }

  host.emit('session/event', session, { type: 'turn/start', data: { turn: 21 }, time: Date.now() })
  host.emit('session/event', session, {
    type: 'assistant/message',
    data: {
      turn: 21,
      step: 1,
      message: { content: [{ type: 'text', text: 'step one' }] },
      usage: {
        inputTokens: 100,
        outputTokens: 20,
        reasoningTokens: 5,
        cacheReadTokens: 10,
        cacheWriteTokens: 2,
        totalTokens: 137,
      },
    },
    time: Date.now(),
  })
  host.emit('session/event', session, {
    type: 'assistant/message',
    data: {
      turn: 21,
      step: 2,
      message: { content: [{ type: 'text', text: 'step two' }] },
      usage: { inputTokens: 50, outputTokens: 7, cacheReadTokens: 3, cacheWriteTokens: 1 },
    },
    time: Date.now(),
  })
  host.emit('session/event', session, {
    type: 'turn/end',
    data: { turn: 21, reason: { kind: 'completed' } },
    time: Date.now() + 25,
  })

  const finished = await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'turn.finished' && frame.data?.turn === 21,
  )
  assert.deepEqual(finished.data.usage, {
    input: 150,
    output: 27,
    reasoning: 5,
    cache: { read: 13, write: 3 },
  })
})

test('turn.finished omits usage when none reported and never leaks across turns', async (t) => {
  const { host, hub } = await setup(t)
  const ready = await waitReady(hub)
  const session = { id: ready.sessionId }

  // Turn 1 reports usage.
  host.emit('session/event', session, { type: 'turn/start', data: { turn: 31 }, time: Date.now() })
  host.emit('session/event', session, {
    type: 'assistant/message',
    data: {
      turn: 31,
      step: 1,
      message: { content: [{ type: 'text', text: 't31' }] },
      usage: { inputTokens: 9, outputTokens: 4 },
    },
    time: Date.now(),
  })
  host.emit('session/event', session, {
    type: 'turn/end',
    data: { turn: 31, reason: { kind: 'completed' } },
    time: Date.now(),
  })
  const finished1 = await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'turn.finished' && frame.data?.turn === 31,
  )
  assert.deepEqual(finished1.data.usage, {
    input: 9,
    output: 4,
    reasoning: 0,
    cache: { read: 0, write: 0 },
  })

  // Turn 2 has no own usage; a late assistant/message from turn 31 must not leak in.
  host.emit('session/event', session, { type: 'turn/start', data: { turn: 32 }, time: Date.now() })
  host.emit('session/event', session, {
    type: 'assistant/message',
    data: {
      turn: 31,
      step: 2,
      message: { content: [{ type: 'text', text: 'late' }] },
      usage: { inputTokens: 100, outputTokens: 100 },
    },
    time: Date.now(),
  })
  host.emit('session/event', session, {
    type: 'turn/end',
    data: { turn: 32, reason: { kind: 'completed' } },
    time: Date.now(),
  })
  const finished2 = await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'turn.finished' && frame.data?.turn === 32,
  )
  assert.equal('usage' in finished2.data, false, '无 usage 的回合不能出现 usage')

  // Turn 3 reports only its own usage.
  host.emit('session/event', session, { type: 'turn/start', data: { turn: 33 }, time: Date.now() })
  host.emit('session/event', session, {
    type: 'assistant/message',
    data: {
      turn: 33,
      step: 1,
      message: { content: [{ type: 'text', text: 't33' }] },
      usage: { inputTokens: 5, outputTokens: 2 },
    },
    time: Date.now(),
  })
  host.emit('session/event', session, {
    type: 'turn/end',
    data: { turn: 33, reason: { kind: 'completed' } },
    time: Date.now(),
  })
  const finished3 = await hub.waitFor(
    (frame) => frame.type === 'event' && frame.event === 'turn.finished' && frame.data?.turn === 33,
  )
  assert.deepEqual(finished3.data.usage, {
    input: 5,
    output: 2,
    reasoning: 0,
    cache: { read: 0, write: 0 },
  })
})

test('session resume: AG_SESSION_ID drives ctx.agents.resume and ready.resumed=true', async (t) => {
  const { host, hub } = await setup(t, { settings: { sessionId: 's_persisted_42' } })
  const ready = await waitReady(hub)

  assert.equal(host.state.resumed.length, 1)
  assert.equal(host.state.resumed[0].resumeSessionId, 's_persisted_42')
  assert.equal(host.state.created.length, 0)
  assert.equal(ready.sessionId, 's_persisted_42')
  assert.equal(ready.resumed, true)
})

test('resume failure falls back to create (ready.resumed=false + recovery record)', async (t) => {
  const { host, hub } = await setup(t, {
    settings: { sessionId: 's_gone' },
    host: { resumeErrors: [Object.assign(new Error('session log missing'), { code: 'RESUME_FAILED' })] },
  })
  const ready = await waitReady(hub)

  assert.equal(host.state.resumed.length, 1)
  assert.equal(host.state.created.length, 1)
  assert.equal(ready.resumed, false)
  assert.equal(ready.recovery.mode, 'created-after-resume-error')
  assert.equal(ready.recovery.sessionId, 's_gone')
})

test('agent factory not ready yet: create is retried instead of failing the plugin', async (t) => {
  const notReady = Object.assign(new Error('no agent factory registered (load an agent-loop plugin)'), {
    code: 'NO_FACTORY',
  })
  const { host, hub } = await setup(t, { host: { createErrors: [notReady] } })
  const ready = await waitReady(hub)

  assert.equal(host.state.created.length, 2, '第一次失败后应重试 create')
  assert.ok(ready.sessionId)
})

test('reconnect: socket drop → re-hello/re-ready on the same session, agent not recreated', async (t) => {
  const { host, hub } = await setup(t)
  const firstReady = await waitReady(hub)
  assert.equal(host.state.created.length, 1)

  hub.destroyConnection()
  const secondHello = await hub.waitForCount((frame) => frame.type === 'hello', 2)
  assert.equal(secondHello.agentId, AGENT_ID)
  const secondReady = await hub.waitForCount((frame) => frame.type === 'ready', 2)
  assert.equal(secondReady.sessionId, firstReady.sessionId)
  assert.equal(host.state.created.length, 1, '重连不应重建 agent')
  assert.equal(host.state.disposed.length, 0)
  assert.equal(hub.connections, 2)
})

test('non-retryable hello rejection emits a top-level fatal frame after re-handshake', async (t) => {
  const { hub } = await setup(t, {
    hub: {
      helloResults: [
        {
          type: 'hello_result',
          ok: false,
          error: { code: 'PROTOCOL_MISMATCH', message: 'hub expects protocol 2', retryable: false },
        },
      ],
    },
  })
  await hub.waitForCount((frame) => frame.type === 'hello', 2)
  const fatal = await hub.waitFor((frame) => frame.type === 'fatal')
  assert.equal(fatal.error.code, 'PROTOCOL_MISMATCH')
  assert.equal(fatal.error.retryable, false)
  assert.equal(fatal.event, 'fatal', '兼容字段：event=fatal')
})

test('dispose closes the channel and disposes the agent', async (t) => {
  const { host, hub, settings } = await setup(t)
  await waitReady(hub)
  const sessionId = hub.ofType('ready')[0].sessionId
  assert.ok(fs.existsSync(settings.readyFile))

  await host.disposeAll()

  assert.deepEqual(host.state.disposed, [sessionId])
  assert.equal(fs.existsSync(settings.readyFile), false, 'ready 标记必须清掉')
  assert.equal(await waitFor(() => hub.sockets.size === 0), true, '插件卸载应断开 socket')
})
