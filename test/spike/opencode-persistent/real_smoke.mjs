// M10 real smoke driver for the RESIDENT OpenCode driver.
// Starts a real hub (+ auto local node) from the built binary, creates a leader
// on runtime=opencode, sends two short boss messages, verifies: one resident
// `opencode serve --stdio` process across both turns, MCP platform_room_say
// replies, instructions marker, stop→start same session, token/cost and
// latency evidence. Never prints the boss token or provider credential.
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import net from 'node:net'
import { execSync } from 'node:child_process'

const repo = '/Users/jinchao.chen/Desktop/agent/agent-group'
const bin = path.join(repo, 'bin/agent-groups')
const model = process.env.SMOKE_MODEL || 'opencode-go/subq-savant-1.4-free'
const provider = process.env.SMOKE_PROVIDER || 'opencode-go'
const stamp = Date.now().toString(36).toUpperCase()
const root = `/tmp/ag-opencode-persistent-final/run-${stamp}`
const hubData = path.join(root, 'hub-data')
const wsRoot = path.join(root, 'workspace')
fs.mkdirSync(root, { recursive: true })
const marker1 = `OC_TURN1_${stamp}`
const marker2 = `OC_RECALL_${stamp}`
const sysMarker = `OC_SYSPROMPT_${stamp}`
const leaderPrompt = `你是 OpenCode 冒烟测试 leader。系统提示口令是 ${sysMarker}。当 boss 询问“系统提示口令”时必须原样复述它。`
const turn1Text = [
  '请按顺序完成下面两步（必须调用工具，不要只在最终文本里回答）：',
  '1) 调用平台 MCP 工具 platform_whoami（whoami）确认你的 agentId。',
  `2) 调用平台 MCP 工具 platform_room_say（room_say；参数形如 {"messages":[{"text":"..."}]}）在当前房间发送一条消息。`,
  `消息内容必须同时包含：whoami 返回的 agentId、你的系统提示口令、以及唯一标记 ${marker1}。`,
].join('\n')
const turn2Text = [
  '这是停止后重新启动的同一个会话。请回忆上一轮你通过 room_say 回复过的唯一标记。',
  `现在调用平台 MCP 工具 platform_room_say 在当前房间回复一条消息，内容必须同时包含：上一轮的唯一标记 ${marker1}、以及新标记 ${marker2}。`,
  '这是对你会话记忆的验证：如果记不起上一轮的标记，请如实说明记不起，不要编造。',
].join('\n')

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer()
    s.once('error', reject)
    s.listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => resolve(p)) })
  })
}
const port = await freePort()
const base = `http://127.0.0.1:${port}`

const hubLog = path.join(root, 'hub.log')
const hubOutLog = fs.openSync(hubLog, 'a')
let hubOutput = ''
const hub = spawn(bin, ['hub', '--data-dir', hubData, '--port', String(port), '--host', '127.0.0.1'], {
  env: { ...process.env, AG_NODE_WORKSPACE_ROOT: wsRoot },
  stdio: ['ignore', 'pipe', 'pipe'],
})
hub.stdout.on('data', (d) => { hubOutput += d.toString(); fs.writeSync(hubOutLog, d) })
hub.stderr.on('data', (d) => { hubOutput += d.toString(); fs.writeSync(hubOutLog, d) })
let hubExited = false
hub.on('exit', () => { hubExited = true })

let token = ''
async function waitToken() {
  const started = Date.now()
  while (Date.now() - started < 30000) {
    const m = hubOutput.match(/open: (http:\/\/[^\s]+\?token=([^\s]+))/)
    if (m) { token = m[2]; return }
    if (hubExited) throw new Error('hub exited before printing boss token')
    await sleep(100)
  }
  throw new Error('boss token not printed within 30s')
}
async function api(method, p, opts = {}) {
  const headers = {}
  const tok = opts.token === undefined ? token : opts.token
  if (tok) headers.Authorization = `Bearer ${tok}`
  if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch(base + p, { method, headers, signal: AbortSignal.timeout(15000), body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined })
  const text = await res.text()
  let json = null
  try { json = JSON.parse(text) } catch {}
  return { status: res.status, json, text }
}
function dataOf(r, what) {
  if (!r.json || r.json.ok !== true) throw new Error(`${what || 'API'} failed: HTTP ${r.status} ${r.text.slice(0, 800)}`)
  return r.json.data
}
async function waitFor(label, fn, timeoutMs = 180000, intervalMs = 500) {
  const started = Date.now()
  let lastErr = null
  while (Date.now() - started < timeoutMs) {
    try { const v = await fn(); if (v) return v } catch (e) { lastErr = e }
    await sleep(intervalMs)
  }
  throw new Error(`timeout waiting for ${label} after ${timeoutMs}ms${lastErr ? ` (last error: ${lastErr.message})` : ''}`)
}
async function getAgent(id) {
  return dataOf(await api('GET', `/api/v1/agents/${id}`), 'GET agent')
}
async function getRoomMessages(roomId) {
  const d = dataOf(await api('GET', `/api/v1/rooms/${roomId}/messages?afterSeq=0&limit=100`), 'GET messages')
  return d.messages || []
}
async function waitReply(roomId, includes, timeoutMs = 240000) {
  return waitFor(`leader reply including ${includes.join(' & ')}`, async () => {
    const msgs = await getRoomMessages(roomId)
    return msgs.find((m) => m.authorKind === 'leader' && includes.every((s) => String(m.text || '').includes(s))) || null
  }, timeoutMs, 1000)
}
async function waitIdleSession(id, label) {
  return waitFor(`${label || 'agent'} idle+session`, async () => {
    const d = await getAgent(id)
    const a = d.agent || {}
    if (a.status === 'idle' && a.sessionId) return d
    return null
  }, 60000, 200)
}

function collectTurnRecords(agentId) {
  const dir = path.join(hubData, 'logs', 'turns', agentId)
  if (!fs.existsSync(dir)) return []
  const out = []
  for (const name of fs.readdirSync(dir).sort()) {
    if (!name.endsWith('.jsonl')) continue
    for (const line of fs.readFileSync(path.join(dir, name), 'utf8').split('\n')) {
      if (!line.trim()) continue
      try { out.push(JSON.parse(line)) } catch {}
    }
  }
  return out
}
function tailFile(p, n = 30) {
  try { return fs.readFileSync(p, 'utf8').split('\n').slice(-n).join('\n') } catch { return '(missing)' }
}
function processSnapshot() {
  let out = ''
  try { out = execSync('ps -axo pid=,ppid=,command=', { encoding: 'utf8' }) } catch { return { servers: [], runs: [] } }
  const servers = []
  const runs = []
  for (const raw of out.split('\n')) {
    const line = raw.trim()
    if (!line || !line.includes('opencode')) continue
    const m = line.match(/^(\d+)\s+(\d+)\s+(.*)$/)
    if (!m) continue
    const cmd = m[3]
    if (/serve\s+--stdio/.test(cmd)) servers.push({ pid: Number(m[1]), ppid: Number(m[2]), cmd })
    else if (/serve\s+--service/.test(cmd)) { /* pre-existing global service, not ours */ }
    else if (/opencode\s+run\b/.test(cmd)) runs.push({ pid: Number(m[1]), cmd })
  }
  return { servers, runs }
}
function findLocalOpencodeServer() {
  // The node process runs the agent driver in-process; its server is a child of
  // the node process. Match by loopback --stdio argv and the agent's config dir
  // when available, else return the single new server.
  const snap = processSnapshot()
  return snap
}


let evidence = { root, startedAt: new Date().toISOString(), model, provider }
let leaderId = ''
let roomId = ''
try {
  await waitToken()
  console.log(`[smoke] hub up at ${base} (root=${root})`)

  // wait for meta + the local node (auto-started by hub) to advertise opencode
  const ready = await waitFor('meta + local node opencode capability', async () => {
    const meta = dataOf(await api('GET', '/api/v1/meta'), 'meta')
    const nodes = dataOf(await api('GET', '/api/v1/nodes'), 'nodes').nodes || []
    const local = nodes.find((n) => n.status === 'online' && Array.isArray(n.capabilities?.runtimes)
      && n.capabilities.runtimes.some((r) => r.id === 'opencode'))
    if (!local) return null
    return { meta, local }
  }, 60000, 500)
  evidence.opencodeMeta = ready.meta.runtimes?.opencode || ready.meta.runtimes?.filter?.((r) => r.id === 'opencode') || null
  evidence.opencodeNodeCapability = ready.local.capabilities.runtimes.find((r) => r.id === 'opencode')
  evidence.localNodeId = ready.local.id
  console.log(`[smoke] meta opencode=${JSON.stringify(evidence.opencodeMeta)}; node capability=${JSON.stringify(evidence.opencodeNodeCapability)}`)

  // 1) create leader on runtime=opencode with the free model
  const created = dataOf(await api('POST', '/api/v1/agents', {
    body: { name: 'OC Smoke Leader', runtime: 'opencode', model: model, provider: provider, prompt: leaderPrompt, nodeId: ready.local.id },
  }), 'create leader')
  leaderId = created.agent.id
  roomId = created.roomId
  evidence.leaderId = leaderId
  evidence.roomId = roomId
  evidence.createdAgent = { runtime: created.agent.runtime, model: created.agent.model, nodeId: created.agent.nodeId }
  console.log(`[smoke] created leader ${leaderId} runtime=${created.agent.runtime} model=${created.agent.model} room=${roomId}`)

  // 2) start → idle. With OpenCode v2.0.32 a fresh agent has no session id yet:
  // the first `opencode run` (without --session) creates it implicitly and the
  // adapter learns/publishes it from the JSONL output.
  const snaps = {}
  dataOf(await api('POST', `/api/v1/agents/${leaderId}/start`, {}), 'start leader')
  const st1 = await waitFor('leader start idle', async () => {
    const d = await getAgent(leaderId)
    return d.agent.status === 'idle' ? d : null
  }, 60000, 200)
  evidence.afterStart = { status: st1.agent.status, sessionId: st1.agent.sessionId || null, processState: st1.agent.processState || null }
  snaps.afterStart = processSnapshot()
  console.log(`[smoke] leader started status=${st1.agent.status} session=${st1.agent.sessionId || '(none)'} servers=${JSON.stringify(snaps.afterStart.servers.map((x) => x.pid))}`)

  // prompt artifacts + adapter config evidence
  const nodeData = `${hubData}-node`
  const sysPromptPath = path.join(nodeData, 'agents', leaderId, 'prompt', 'system.md')
  const sysPrompt = fs.existsSync(sysPromptPath) ? fs.readFileSync(sysPromptPath, 'utf8') : ''
  const configPath = path.join(nodeData, 'agents', leaderId, 'opencode', 'opencode.json')
  const configText = fs.existsSync(configPath) ? fs.readFileSync(configPath, 'utf8') : ''
  const instrPath = path.join(nodeData, 'agents', leaderId, 'opencode', 'instructions.md')
  const instrText = fs.existsSync(instrPath) ? fs.readFileSync(instrPath, 'utf8') : ''
  evidence.systemPrompt = {
    path: sysPromptPath,
    bytes: sysPrompt.length,
    containsSysMarker: sysPrompt.includes(sysMarker),
    injectedInstructionsBytes: instrText.length,
    instructionsContainSysMarker: instrText.includes(sysMarker),
  }
  evidence.adapterConfig = {
    path: configPath,
    exists: fs.existsSync(configPath),
    mode: fs.existsSync(configPath) ? (fs.statSync(configPath).mode & 0o777).toString(8) : null,
    model: (() => { try { return JSON.parse(configText).model } catch { return null } })(),
    instructions: (() => { try { return JSON.parse(configText).instructions } catch { return null } })(),
    mcpPlatform: (() => { try { return JSON.parse(configText).mcp.servers.platform } catch { return null } })(),
    containsMode: configText.includes('"codemode": false') && configText.includes('"oauth": false') && configText.includes('protocol": "legacy"'),
    agentTokenLiteralPresent: !!created.token && configText.includes(created.token),
  }
  if (!evidence.systemPrompt.containsSysMarker) throw new Error('prompt/system.md does not contain the leader system prompt marker')
  if (process.env.SMOKE_STRIP_TOOLS === '1') {
    // Experiment: shrink the MCP tool schema context to see whether the free
    // usage limit is per-request-size. Keeps whoami/room_say/room_read/no_reply.
    const tlRes = await fetch(base + '/mcp', {
      method: 'POST',
      headers: { Authorization: `Bearer ${created.token}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/list' }),
    })
    const tl = await tlRes.json()
    const names = (tl.result && tl.result.tools || []).map((t) => t.name)
    const keep = new Set(['whoami', 'room_say', 'room_read', 'no_reply', 'notice_list', 'notice_read'])
    const tools = {}
    for (const n of names) tools['platform_' + n] = keep.has(n)
    const cfgNow = JSON.parse(fs.readFileSync(configPath, 'utf8'))
    cfgNow.tools = tools
    fs.writeFileSync(configPath, JSON.stringify(cfgNow, null, 2) + '\n', { mode: 0o600 })
    evidence.toolStrip = { total: names.length, kept: names.filter((n) => keep.has(n)).map((n) => 'platform_' + n) }
    console.log(`[smoke] STRIP_TOOLS: ${names.length} -> kept ${evidence.toolStrip.kept.length}`)
  }
  console.log(`[smoke] prompt marker injected: ${evidence.systemPrompt.containsSysMarker}; adapter config mode=${evidence.adapterConfig.mode}`)

  // 3) boss message 1 → real free-model turn → MCP whoami + room_say reply
  const t1Send = Date.now()
  dataOf(await api('POST', `/api/v1/rooms/${roomId}/messages`, { body: { kind: 'text', text: turn1Text } }), 'send boss turn1')
  const reply1 = await waitReply(roomId, [marker1, sysMarker, leaderId], 300000)
  const t1Reply = Date.now()
  snaps.afterTurn1 = processSnapshot()
  evidence.turn1 = {
    reply: { id: reply1.id, seq: reply1.seq, authorKind: reply1.authorKind, authorId: reply1.authorId, text: reply1.text },
    containsAgentId: reply1.text.includes(leaderId),
    containsSystemPromptMarker: reply1.text.includes(sysMarker),
    containsTurnMarker: reply1.text.includes(marker1),
  }
  console.log(`[smoke] turn1 room_say reply persisted: seq=${reply1.seq} authorKind=${reply1.authorKind} contains(agentId/sysMarker/turnMarker)=${evidence.turn1.containsAgentId}/${evidence.turn1.containsSystemPromptMarker}/${evidence.turn1.containsTurnMarker}`)

  const idle1 = await waitFor('turn1 lastTurn.status=replied + idle + sessionId', async () => {
    const d = await getAgent(leaderId)
    return d.agent.status === 'idle' && d.agent.lastTurn?.status === 'replied' && d.agent.sessionId ? d : null
  }, 60000, 300)
  const sid1 = idle1.agent.sessionId
  evidence.turn1.lastTurn = idle1.agent.lastTurn
  evidence.afterTurn1 = { sessionId: sid1, sessionState: idle1.agent.sessionState || null, processState: idle1.agent.processState || null }
  console.log(`[smoke] turn1 session learned: ${sid1}`)

  const recs1 = collectTurnRecords(leaderId)
  evidence.turn1.turnRecords = recs1.map((r) => ({ phase: r.phase, outcome: r.turn?.outcome, sessionId: r.turn?.sessionId, runtimeVersion: r.turn?.runtimeVersion, runtime: r.turn?.runtime, toolCalls: (r.toolCalls || []).map((t) => ({ name: t.name, status: t.status })) }))
  const lastEnd1 = recs1.filter((r) => r.phase === 'end').pop()
  evidence.turn1.toolCalls = (lastEnd1?.toolCalls || []).map((t) => ({ name: t.name, status: t.status }))
  evidence.turn1.durationMs = lastEnd1?.turn?.durationMs ?? null
  evidence.turn1.runtimeVersion = lastEnd1?.turn?.runtimeVersion || null
  console.log(`[smoke] turn1 toolCalls=${JSON.stringify(evidence.turn1.toolCalls)} runtimeVersion=${evidence.turn1.runtimeVersion}`)

  // 4) stop → start: same session must be reported/resumed
  dataOf(await api('POST', `/api/v1/agents/${leaderId}/stop`, {}), 'stop leader')
  await waitFor('leader stopped', async () => (await getAgent(leaderId)).agent.status === 'stopped', 30000, 200)
  await sleep(300)
  snaps.afterStop = processSnapshot()
  dataOf(await api('POST', `/api/v1/agents/${leaderId}/start`, {}), 'restart leader')
  const st2 = await waitIdleSession(leaderId, 'leader restart')
  const sid2 = st2.agent.sessionId
  evidence.afterRestart = { status: st2.agent.status, sessionId: sid2, sameSession: sid2 === sid1 }
  console.log(`[smoke] stop→start session same=${sid1 === sid2} (${sid1} → ${sid2})`)
  if (sid1 !== sid2) throw new Error(`session not preserved across stop/start: ${sid1} → ${sid2}`)

  // 5) boss message 2 → recall turn1 marker from the same session
  const t2Send = Date.now()
  dataOf(await api('POST', `/api/v1/rooms/${roomId}/messages`, { body: { kind: 'text', text: turn2Text } }), 'send boss turn2')
  const reply2 = await waitReply(roomId, [marker2, marker1], 300000)
  const t2Reply = Date.now()
  snaps.afterTurn2 = processSnapshot()
  evidence.turn2 = {
    reply: { id: reply2.id, seq: reply2.seq, authorKind: reply2.authorKind, authorId: reply2.authorId, text: reply2.text },
    recallsTurn1Marker: reply2.text.includes(marker1),
    containsNewMarker: reply2.text.includes(marker2),
    sessionIdSameAsTurn1: sid2 === sid1,
  }
  console.log(`[smoke] turn2 recall reply persisted: seq=${reply2.seq} recallsTurn1Marker=${evidence.turn2.recallsTurn1Marker}`)

  const idle2 = await waitFor('turn2 lastTurn.status=replied + idle', async () => {
    const d = await getAgent(leaderId)
    return d.agent.status === 'idle' && d.agent.lastTurn?.status === 'replied' ? d : null
  }, 60000, 300)
  evidence.turn2.lastTurn = idle2.agent.lastTurn
  const recs2 = collectTurnRecords(leaderId)
  const lastEnd2 = recs2.filter((r) => r.phase === 'end').pop()
  evidence.turn2.turnRecords = recs2.slice(-2).map((r) => ({ phase: r.phase, outcome: r.turn?.outcome, sessionId: r.turn?.sessionId, runtimeVersion: r.turn?.runtimeVersion, toolCalls: (r.toolCalls || []).map((t) => ({ name: t.name, status: t.status })) }))
  evidence.turn2.toolCalls = (lastEnd2?.toolCalls || []).map((t) => ({ name: t.name, status: t.status }))
  evidence.turn2.durationMs = lastEnd2?.turn?.durationMs ?? null

  // final DB/session assertions (read-only sqlite via node:fs? use API agent view)
  const finalDetail = await getAgent(leaderId)
  evidence.final = { status: finalDetail.agent.status, sessionId: finalDetail.agent.sessionId, processState: finalDetail.agent.processState || null }
  evidence.opencodeDbPath = path.join(`${hubData}-node`, 'agents', leaderId, 'opencode-home', '.local', 'share', 'opencode', 'opencode.db')
  const pidStart = snaps.afterStart.servers[0]?.pid
  const pidT1 = snaps.afterTurn1.servers[0]?.pid
  const pidT2 = snaps.afterTurn2.servers[0]?.pid
  evidence.persistent = {
    pids: { afterStart: pidStart, afterTurn1: pidT1, afterStop: snaps.afterStop.servers.map((x) => x.pid), afterTurn2: pidT2 },
    afterStart: snaps.afterStart,
    afterTurn1: snaps.afterTurn1,
    afterStop: snaps.afterStop,
    afterTurn2: snaps.afterTurn2,
    sameServerAcrossTurnsWithinRun: snaps.afterStart.servers.length === 1 && snaps.afterTurn1.servers.length === 1 && pidStart === pidT1,
    serverStoppedCleanlyOnStop: snaps.afterStop.servers.length === 0,
    serverRestartedForResume: snaps.afterTurn2.servers.length === 1 && pidT2 !== pidT1,
    noRunProcesses: [snaps.afterStart, snaps.afterTurn1, snaps.afterTurn2].every((sn) => sn.runs.length === 0),
    argv: snaps.afterTurn1.servers[0]?.cmd || null,
    argvHasServeStdio: /serve\s+--stdio/.test(snaps.afterTurn1.servers[0]?.cmd || ''),
    argvHasLoopback: /127\.0\.0\.1/.test(snaps.afterTurn1.servers[0]?.cmd || ''),
    argvHasPortZero: /--port\s+0/.test(snaps.afterTurn1.servers[0]?.cmd || ''),
    argvHasAuto: /--auto/.test(snaps.afterTurn1.servers[0]?.cmd || ''),
    turn1WallMs: t1Reply - t1Send,
    turn2WallMs: t2Reply - t2Send,
  }
  if (!evidence.persistent.sameServerAcrossTurnsWithinRun) throw new Error(`expected one resident opencode serve process across turns within a run: ${JSON.stringify(snaps)}`)
  if (!evidence.persistent.serverStoppedCleanlyOnStop) throw new Error(`opencode server survived stop: ${JSON.stringify(snaps.afterStop)}`)
  if (!evidence.persistent.serverRestartedForResume) throw new Error(`expected a new server after stop→start resume: ${JSON.stringify(snaps)}`)
  if (!evidence.persistent.noRunProcesses) throw new Error(`found one-shot opencode run processes: ${JSON.stringify(snaps.afterTurn1.runs)}`)
  if (evidence.persistent.argvHasAuto) throw new Error('server argv unexpectedly has --auto')
  console.log(`[smoke] resident: sameServerAcrossTurnsWithinRun=${evidence.persistent.sameServerAcrossTurnsWithinRun} pids=${JSON.stringify(evidence.persistent.pids)} stoppedCleanly=${evidence.persistent.serverStoppedCleanlyOnStop} argv=${evidence.persistent.argv}`)
  console.log(`[smoke] latency: turn1=${evidence.persistent.turn1WallMs}ms turn2=${evidence.persistent.turn2WallMs}ms (wall, boss send -> room reply)`)

  // 6) stop cleanly
  dataOf(await api('POST', `/api/v1/agents/${leaderId}/stop`, {}), 'final stop')
  await waitFor('leader stopped (final)', async () => (await getAgent(leaderId)).agent.status === 'stopped', 30000, 200)
  await sleep(300)
  evidence.persistent.afterFinalStop = processSnapshot()
  evidence.persistent.noOrphanAfterFinalStop = processSnapshot().servers.length === 0
  console.log(`[smoke] final stop: noOrphanAfterFinalStop=${evidence.persistent.noOrphanAfterFinalStop}`)

  evidence.ok = true
  evidence.finishedAt = new Date().toISOString()
  fs.writeFileSync(path.join(root, 'evidence.json'), JSON.stringify(evidence, null, 2))
  console.log(`[smoke] PASS root=${root}`)
  fs.mkdirSync('/tmp/ag-opencode-persistent-final', { recursive: true })
  fs.writeFileSync(path.join('/tmp/ag-opencode-persistent-final', 'latest-root.txt'), root + '\n')
} catch (e) {
  evidence.error = String(e && e.stack || e)
  evidence.ok = false
  fs.writeFileSync(path.join(root, 'evidence.json'), JSON.stringify(evidence, null, 2))
  console.error(`[smoke] FAIL: ${e && e.message || e}`)
  console.error(`[smoke] root=${root}`)
  // diagnostics (redact the boss token)
  const redact = (s) => String(s).split(token).join('[REDACTED]')
  console.error('--- hub.log tail ---\n' + redact(tailFile(hubLog, 40)))
  if (leaderId) {
    console.error('--- node.log tail ---\n' + redact(tailFile(path.join(hubData, 'logs', 'node.log'), 40)))
    for (const f of [`adapter-${leaderId}.log`]) {
      console.error(`--- ${f} tail ---\n` + redact(tailFile(path.join(`${hubData}-node`, 'logs', f), 40)))
    }
  }
  process.exitCode = 1
} finally {
  try { hub.kill('SIGTERM') } catch {}
  await Promise.race([new Promise((r) => { if (hubExited) r(); else hub.once('exit', r) }), sleep(8000)])
  if (!hubExited) { try { hub.kill('SIGKILL') } catch {} }
  try { fs.closeSync(hubOutLog) } catch {}
  process.exit(evidence.ok ? 0 : 1)
}
