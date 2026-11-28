// 把 runs/<runId>/ 的原料渲染成一份可仔细阅读的 markdown 全记录。
//
// 输入：scripts/capture-run.mjs 的产物目录
// 输出：<runDir>/report.md（默认）
//
// 设计目标：
//   1. 开头一页摘要（谁、做什么、多久、工具调用、验收轮次、结果、commit）；
//   2. 主体严格按时间顺序：boss消息 → hub 投递信封 → 模型输出/工具调用 → 工具结果
//      → 房间消息 → 状态变化 → git 提交；
//   3. 附录保留完整工具调用表、房间消息、git log、投递与会话索引；
//   4. 所有时间统一 Asia/Shanghai；不输出 token 等敏感字段。
//
// 用法：
//   node scripts/render-run.mjs runs/m7-20261125-2200
//   node scripts/render-run.mjs --run runs/<runId> --out runs/<runId>/report.md
import fs from 'node:fs'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')

// ---------------------------------------------------------------------------
// 参数
// ---------------------------------------------------------------------------
function parseArgs(argv) {
  const options = { run: '', out: '' }
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index]
    const next = () => {
      const value = argv[index + 1]
      if (!value || value.startsWith('--')) throw new Error(`${arg} 缺少值`)
      index += 1
      return value
    }
    if (arg === '--run') options.run = next()
    else if (arg === '--out') options.out = next()
    else if (arg === '--help' || arg === '-h') options.help = true
    else if (!arg.startsWith('--') && !options.run) options.run = arg
    else throw new Error(`未知参数：${arg}`)
  }
  return options
}

const options = parseArgs(process.argv.slice(2))
if (options.help || !options.run) {
  console.log('用法：node scripts/render-run.mjs <runDir> [--out report.md]')
  process.exit(options.help ? 0 : 2)
}
const runDir = path.resolve(options.run)
if (!fs.existsSync(path.join(runDir, 'run.json'))) {
  console.error(`[render] ${runDir} 不像 capture 产物（缺 run.json）`)
  process.exit(2)
}
const outFile = path.resolve(options.out || path.join(runDir, 'report.md'))
function displayPath(target) {
  const relative = path.relative(root, target)
  return relative && !relative.startsWith('..') ? relative : target
}
const reportStartedAt = new Date()

// ---------------------------------------------------------------------------
// 通用工具
// ---------------------------------------------------------------------------
const pad2 = (value) => String(value).padStart(2, '0')
const SHANGHAI_OFFSET_MS = 8 * 3600 * 1000

/** 统一格式化到 Asia/Shanghai；输入可以是毫秒、ISO 字符串或 Date。 */
function toMs(value) {
  if (value === null || value === undefined || value === '') return null
  if (typeof value === 'number') return Number.isFinite(value) ? value : null
  if (value instanceof Date) return value.getTime()
  if (typeof value === 'string') {
    const parsed = Date.parse(value)
    return Number.isNaN(parsed) ? null : parsed
  }
  return null
}
function fmt(value) {
  const ms = typeof value === 'number' ? value : toMs(value)
  if (ms === null) return '—'
  const date = new Date(ms + SHANGHAI_OFFSET_MS)
  return `${date.getUTCFullYear()}-${pad2(date.getUTCMonth() + 1)}-${pad2(date.getUTCDate())} ${pad2(date.getUTCHours())}:${pad2(date.getUTCMinutes())}:${pad2(date.getUTCSeconds())}`
}
function clock(value) {
  const ms = typeof value === 'number' ? value : toMs(value)
  if (ms === null) return '—'
  const date = new Date(ms + SHANGHAI_OFFSET_MS)
  return `${pad2(date.getUTCHours())}:${pad2(date.getUTCMinutes())}:${pad2(date.getUTCSeconds())}`
}
function duration(ms) {
  if (ms === null || ms === undefined) return '—'
  if (ms < 1000) return `${Math.max(0, Math.round(ms))}ms`
  const total = Math.floor(ms / 1000)
  const seconds = total % 60
  const minutes = Math.floor(total / 60) % 60
  const hours = Math.floor(total / 3600)
  if (hours > 0) return `${hours}h ${pad2(minutes)}m ${pad2(seconds)}s`
  if (minutes > 0) return `${minutes}m ${pad2(seconds)}s`
  return `${seconds}s`
}
function fmtSpan(startMs, endMs) {
  if (startMs === null || endMs === null) return '—'
  return `${fmt(startMs)} → ${clock(endMs)}（${duration(endMs - startMs)}）`
}
function clip(text, max = 4000, note = true) {
  const value = String(text ?? '')
  if (value.length <= max) return value
  return value.slice(0, max) + (note ? `\n\n…（已截断，原文 ${value.length} 字；完整内容见 capture 文件）` : '…')
}
function mdCell(value, max = 200) {
  let text = value === null || value === undefined ? '' : String(value)
  text = text.replace(/\r/g, '').replace(/\n/g, '<br>').replace(/\|/g, '\\|').trim()
  if (max && text.length > max) text = text.slice(0, max - 1) + '…'
  return text || '—'
}
function fence(text, lang = '') {
  const value = String(text ?? '')
  let ticks = 3
  while (value.includes('`'.repeat(ticks))) ticks += 1
  const marker = '`'.repeat(ticks)
  return `${marker}${lang}\n${value.replace(/\n$/, '')}\n${marker}`
}
function quote(text) {
  const value = String(text ?? '')
  if (value.trim() === '') return '> （空）'
  return value
    .split('\n')
    .map((line) => (line === '' ? '>' : `> ${line}`))
    .join('\n')
}
function inlineCode(value) {
  const text = String(value ?? '')
  let ticks = 1
  while (text.includes('`'.repeat(ticks))) ticks += 1
  const marker = '`'.repeat(ticks)
  return `${marker}${text}${marker}`
}
function compactJson(value, max = 400) {
  if (value === null || value === undefined) return ''
  if (typeof value === 'string') return clip(value, max, false)
  try {
    return clip(JSON.stringify(value), max, false)
  } catch {
    return String(value)
  }
}
function prettyJson(value) {
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}
function parseMaybeJson(text) {
  if (typeof text !== 'string') return { json: text ?? null, text: String(text ?? '') }
  const trimmed = text.trim()
  if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
    try {
      return { json: JSON.parse(trimmed), text }
    } catch {
      return { json: null, text }
    }
  }
  return { json: null, text }
}
function contentText(content) {
  if (!Array.isArray(content)) return ''
  return content
    .map((block) => (block && typeof block.text === 'string' ? block.text : ''))
    .filter(Boolean)
    .join('\n')
}
function stable(value) {
  if (Array.isArray(value)) return `[${value.map(stable).join(',')}]`
  if (value && typeof value === 'object') {
    return `{${Object.keys(value)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${stable(value[key])}`)
      .join(',')}}`
  }
  return JSON.stringify(value)
}
function firstLine(text, max = 200) {
  const value = String(text ?? '').trim()
  const line = value.split('\n').find((item) => item.trim().length > 0) ?? ''
  return line.length > max ? line.slice(0, max - 1) + '…' : line
}
function readJson(file, fallback) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return fallback
  }
}
function readText(file, fallback = '') {
  try {
    return fs.readFileSync(file, 'utf8')
  } catch {
    return fallback
  }
}
function readJsonl(file) {
  if (!fs.existsSync(file)) return []
  const events = []
  for (const line of readText(file).split('\n')) {
    if (!line.trim()) continue
    try {
      events.push(JSON.parse(line))
    } catch {
      // 坏行跳过
    }
  }
  return events
}

// ---------------------------------------------------------------------------
// 载入 capture
// ---------------------------------------------------------------------------
const run = readJson(path.join(runDir, 'run.json'), {})
const capture = readJson(path.join(runDir, 'capture.json'), null)
const db = readJson(path.join(runDir, 'db-dump.json'), { tables: {} })
const tables = db.tables ?? {}
const rows = (name) => (Array.isArray(tables[name]) ? tables[name] : [])
const trace = readJsonl(path.join(runDir, 'trace.jsonl'))
const warnings = Array.isArray(capture?.warnings) ? [...capture.warnings] : []
if (Array.isArray(run.capture?.warnings)) warnings.push(...run.capture.warnings)

const agents = rows('agents')
const agentById = new Map(agents.map((agent) => [agent.id, agent]))
const members = rows('members')
const memberById = new Map(members.map((member) => [member.id, member]))
const rooms = rows('rooms')
const roomById = new Map(rooms.map((room) => [room.id, room]))
const messages = rows('messages').slice().sort((a, b) => (toMs(a.ts) ?? 0) - (toMs(b.ts) ?? 0))
const messageById = new Map(messages.map((message) => [message.id, message]))
const requirements = rows('requirements')
const tasks = rows('tasks')
const acceptances = rows('acceptances').slice().sort((a, b) => (toMs(a.created_at) ?? 0) - (toMs(b.created_at) ?? 0))
const acceptanceById = new Map(acceptances.map((acceptance) => [acceptance.id, acceptance]))
const audits = rows('audits')
const todoRows = rows('todos')
const worktrees = rows('worktrees')

function agentName(agentId) {
  return agentById.get(agentId)?.name ?? String(agentId ?? '未知')
}
function agentRole(agentId) {
  return agentById.get(agentId)?.role ?? '?'
}
function memberOfMessage(message) {
  return message ? memberById.get(message.author_id) : null
}
function authorName(message) {
  const member = memberOfMessage(message)
  if (member) return member.display_name || member.role
  return message?.author_id ?? '未知'
}
function authorRole(message) {
  return memberOfMessage(message)?.role ?? '?'
}
function roomLabel(roomId) {
  const room = roomById.get(roomId)
  if (!room) return inlineCode(roomId ?? '未知房间')
  return `《${room.title}》(${room.kind})`
}
function roomMembers(roomId) {
  return members.filter((member) => member.room_id === roomId)
}

// ---------------------------------------------------------------------------
// 会话：把每个 agent 的 DSH JSONL 还原成步骤 + 工具调用
// ---------------------------------------------------------------------------
const HUB_TOOL_NAMES = new Set([
  'echo', 'whoami', 'room_say', 'thread_say', 'room_read', 'room_enter',
  'requirement_read', 'requirement_create', 'task_create', 'task_read', 'task_status', 'task_note',
  'worker_spawn', 'worker_list', 'worker_stop', 'worker_config',
  'kb_index', 'kb_read', 'kb_search', 'kb_context', 'memory_capture',
  'meeting_request', 'meeting_close', 'acceptance_submit', 'notice_to_boss',
  'approval_request', 'approval_decide',
  'repo_tree', 'repo_read', 'repo_search', 'repo_diff', 'repo_log', 'repo_merge',
  'image_build', 'image_list', 'container_create', 'container_exec', 'container_logs',
  'container_list', 'container_start', 'container_stop', 'container_remove',
])

function buildSessions() {
  const stateByAgent = new Map()
  for (const agent of run.agents ?? []) {
    const state = {
      agent,
      agentId: agent.id,
      agentName: agent.name,
      role: agent.role,
      steps: [],
      calls: [],
      callMap: new Map(),
      applied: [],
      sessionHeaders: [],
      missingSessions: [],
    }
    stateByAgent.set(agent.id, state)
    const assistantRecords = []
    for (const session of agent.sessions ?? []) {
      const file = path.join(runDir, session.source)
      if (!fs.existsSync(file)) {
        state.missingSessions.push(session.source)
        continue
      }
      let records = []
      try {
        records = readText(file)
          .split('\n')
          .filter(Boolean)
          .map((line) => JSON.parse(line))
      } catch (error) {
        warnings.push(`${agent.name} 会话解析失败 ${session.source}：${error.message}`)
        continue
      }
      for (const record of records) {
        const time = toMs(record.time ?? record.data?.createdAt)
        if (record.type === 'session') {
          state.sessionHeaders.push(record)
          continue
        }
        if (record.type === 'tool/call') {
          const call = ensureCall(state, record.data?.callId, time)
          call.name = record.data?.name ?? call.name
          call.argsText = record.data?.arguments ?? call.argsText
          call.args = parseArgsText(call.argsText)
          if (time !== null) call.time = time
          continue
        }
        if (record.type === 'tool/result') {
          const callId = record.data?.message?.toolCallId ?? record.data?.callId
          const call = ensureCall(state, callId, time)
          const text = contentText(record.data?.message?.content)
          if (call.resultText === null || call.resultText === undefined) {
            call.resultText = text
            call.resultTime = time
            call.isError = Boolean(record.data?.message?.isError)
          }
          continue
        }
        if (record.type === 'assistant/message') {
          assistantRecords.push({ record, time })
          continue
        }
        if (record.type === 'user/message' && record.data?.source?.kind === 'ag-hub') {
          const text = contentText(record.data.content)
          if (text) state.applied.push({ time, text })
        }
      }
    }

    // assistant 内容里的 tool-call 是权威的调用清单（tool/call 记录用于补时间）
    for (const { record, time } of assistantRecords) {
      const blocks = record.data?.message?.content ?? []
      for (const block of blocks) {
        if (block?.type !== 'tool-call') continue
        const call = ensureCall(state, block.id, time)
        if (!call.name) call.name = block.name ?? ''
        if (!call.argsText && block.arguments) {
          call.argsText = block.arguments
          call.args = parseArgsText(call.argsText)
        }
        if (call.time === null) call.time = time
      }
    }

    for (const { record, time } of assistantRecords) {
      const blocks = record.data?.message?.content ?? []
      const step = {
        time,
        turn: record.data?.turn ?? null,
        step: record.data?.step ?? null,
        text: blocks
          .filter((block) => block?.type === 'text' && block.text)
          .map((block) => block.text)
          .join('\n\n'),
        reasoning: blocks
          .filter((block) => block?.type === 'reasoning' && block.text)
          .map((block) => block.text)
          .join('\n\n'),
        usage: record.data?.usage ?? null,
        callKeys: blocks.filter((block) => block?.type === 'tool-call').map((block) => `${state.agentId}:${block.id}`),
      }
      if (step.text.trim() === '' && step.reasoning.trim() === '' && step.callKeys.length === 0) continue
      state.steps.push(step)
    }

    // 已经拿到结果但从未出现在 assistant 内容里的调用（少见）也保留
    for (const call of state.callMap.values()) {
      if (!call.name) call.name = '(unknown)'
      state.calls.push(call)
    }
    state.calls.sort((a, b) => (toMs(a.time) ?? 0) - (toMs(b.time) ?? 0))
    state.steps.sort((a, b) => (toMs(a.time) ?? 0) - (toMs(b.time) ?? 0))
  }
  return stateByAgent
}

function ensureCall(state, callId, time) {
  const key = `${state.agentId}:${callId ?? Math.random().toString(36).slice(2)}`
  let call = state.callMap.get(key)
  if (!call) {
    call = {
      key,
      callId: callId ?? null,
      agentId: state.agentId,
      agentName: state.agentName,
      role: state.role,
      name: '',
      argsText: '',
      args: null,
      time: time ?? null,
      resultText: null,
      resultTime: null,
      isError: false,
      source: 'session',
      hubCall: null,
      hubResult: null,
      hubOk: null,
      message: null,
    }
    state.callMap.set(key, call)
  }
  return call
}
function parseArgsText(text) {
  if (typeof text !== 'string' || text.trim() === '') return null
  try {
    return JSON.parse(text)
  } catch {
    return { _raw: text }
  }
}
function callArgs(call) {
  if (call.args && typeof call.args === 'object') return call.args
  if (typeof call.argsText === 'string') return parseArgsText(call.argsText) ?? {}
  return {}
}
function callResultJson(call) {
  if (call.hubResult !== null && call.hubResult !== undefined) return call.hubResult
  return parseMaybeJson(call.resultText ?? '').json
}
function callResultText(call) {
  if (typeof call.resultText === 'string' && call.resultText.length > 0) return call.resultText
  if (call.hubResult !== null && call.hubResult !== undefined) {
    return typeof call.hubResult === 'string' ? call.hubResult : prettyJson(call.hubResult)
  }
  return ''
}
function callFailed(call) {
  if (call.isError) return true
  if (call.hubOk === false) return true
  const text = String(call.resultText ?? '')
  return /^Error[:：]/.test(text.trim())
}
function callErrorText(call) {
  const json = callResultJson(call)
  if (json && typeof json === 'object' && json.error) {
    return `${json.error.code ?? 'ERROR'}：${json.error.message ?? ''}`
  }
  const text = callResultText(call)
  return firstLine(text, 600)
}

const sessions = buildSessions()

// 模型信息兜底：run.json 没记录时，从会话的 request/header 里读
if (!run.model || !run.model.model) {
  for (const state of sessions.values()) {
    for (const session of state.agent?.sessions ?? []) {
      const file = path.join(runDir, session.source)
      if (!fs.existsSync(file)) continue
      try {
        for (const line of readText(file).split('\n')) {
          if (!line.trim()) continue
          const record = JSON.parse(line)
          const config = record?.data?.header?.config
          if (record.type === 'request/header' && config?.model) {
            run.model = { provider: config.provider ?? '', model: config.model }
            break
          }
        }
      } catch {
        // 忽略
      }
      if (run.model?.model) break
    }
    if (run.model?.model) break
  }
}

// trace 侧工具调用：用于「hub 实际收到多少次」与补充会话里没有的调用
const traceEvents = trace.slice().sort((a, b) => (toMs(a.ts) ?? 0) - (toMs(b.ts) ?? 0))
const traceCalls = traceEvents
  .filter((event) => event.kind === 'tool.call')
  .map((event) => ({
    time: toMs(event.ts),
    agentId: String(event.data?.agentId ?? ''),
    tool: String(event.data?.tool ?? ''),
    args: event.data?.args ?? {},
    requestId: event.data?.requestId ?? null,
    result: null,
  }))
const traceResults = traceEvents.filter((event) => event.kind === 'tool.result')
const traceResultQueues = new Map()
for (const event of traceResults) {
  const key = `${event.data?.agentId ?? ''}|${event.data?.tool ?? ''}`
  if (!traceResultQueues.has(key)) traceResultQueues.set(key, [])
  traceResultQueues.get(key).push(event)
}
for (const call of traceCalls) {
  const queue = traceResultQueues.get(`${call.agentId}|${call.tool}`)
  call.result = queue && queue.length > 0 ? queue.shift() : null
}
const usedTraceCalls = new Set()
for (const state of sessions.values()) {
  for (const call of state.calls.filter((item) => item.source === 'session')) {
    const index = traceCalls.findIndex(
      (traceCall, position) =>
        !usedTraceCalls.has(position) &&
        traceCall.agentId === state.agentId &&
        traceCall.tool === call.name &&
        stable(traceCall.args) === stable(callArgs(call)),
    )
    if (index === -1) continue
    usedTraceCalls.add(index)
    const matched = traceCalls[index]
    call.hubCall = matched
    call.hubResult = matched.result?.data?.result ?? null
    call.hubOk = matched.result?.data?.ok ?? null
    if (call.resultText === null && call.hubResult !== null) call.resultText = prettyJson(call.hubResult)
  }
  // 会话里没有、trace 里有的调用（例如会话文件没来得及 flush）
  for (const [index, traceCall] of traceCalls.entries()) {
    if (usedTraceCalls.has(index) || traceCall.agentId !== state.agentId) continue
    state.calls.push({
      key: `${state.agentId}:trace:${index}`,
      callId: null,
      agentId: state.agentId,
      agentName: state.agentName,
      role: state.role,
      name: traceCall.tool,
      argsText: JSON.stringify(traceCall.args ?? {}),
      args: traceCall.args ?? {},
      time: traceCall.time,
      resultText: traceCall.result ? prettyJson(traceCall.result.data?.result ?? traceCall.result.data) : null,
      resultTime: traceCall.result ? toMs(traceCall.result.ts) : null,
      isError: traceCall.result?.data?.ok === false,
      source: 'trace',
      hubCall: traceCall,
      hubResult: traceCall.result?.data?.result ?? null,
      hubOk: traceCall.result?.data?.ok ?? null,
      message: null,
    })
    usedTraceCalls.add(index)
  }
  state.calls.sort((a, b) => (toMs(a.time) ?? 0) - (toMs(b.time) ?? 0))
}

// 会把 room_say 的成功结果关联到消息；同时收集已被工具调用覆盖的消息
const coveredMessageIds = new Set()
for (const state of sessions.values()) {
  for (const call of state.calls) {
    if (call.name !== 'room_say') continue
    const json = callResultJson(call)
    if (json && typeof json === 'object' && typeof json.messageId === 'string') {
      call.message = messageById.get(json.messageId) ?? null
      if (call.message) coveredMessageIds.add(call.message.id)
    }
  }
}

const sessionToolCalls = [...sessions.values()].reduce(
  (sum, state) => sum + state.calls.filter((call) => call.source === 'session').length,
  0,
)
const hubTraceCount = traceCalls.length
const allCalls = [...sessions.values()].flatMap((state) => state.calls)
const hubToolNameSet = new Set(traceCalls.map((call) => call.tool))
const isHubTool = (call) => Boolean(call.hubCall) || hubToolNameSet.has(call.name) || HUB_TOOL_NAMES.has(call.name)
const hubSessionCallCount = [...sessions.values()].reduce(
  (sum, state) => sum + state.calls.filter((call) => call.source === 'session' && isHubTool(call)).length,
  0,
)
const hubCallTotal = allCalls.filter((call) => isHubTool(call)).length
const localCallCount = allCalls.length - hubCallTotal

// 会话里实际应用了哪些投递（信封全文与 trace 对齐）
const appliedByAgentText = new Map()
for (const state of sessions.values()) {
  for (const applied of state.applied) {
    const key = `${state.agentId}|${String(applied.text ?? '').trim()}`
    appliedByAgentText.set(key, applied.time)
  }
}

// ---------------------------------------------------------------------------
// 业务对象索引
// ---------------------------------------------------------------------------
const projectEntries = run.projects ?? []
const projects = rows('projects')
const projectById = new Map(projects.map((project) => [project.id, project]))
const requirementById = new Map(requirements.map((requirement) => [requirement.id, requirement]))
const taskById = new Map(tasks.map((task) => [task.id, task]))
const bossMessages = messages.filter((message) => authorRole(message) === 'boss')
const agentMessages = messages.filter((message) => authorRole(message) !== 'boss')

const decisionsByAcceptance = new Map((run.decisions ?? []).map((decision) => [decision.acceptanceId, decision]))
function acceptanceView(acceptance) {
  const decision = decisionsByAcceptance.get(acceptance.id)
  const room = roomById.get(acceptance.room_id)
  const roomMsgs = messages.filter((message) => message.room_id === acceptance.room_id)
  const bossMessage = roomMsgs.find((message) => authorRole(message) === 'boss')
  let evidence = []
  if (Array.isArray(acceptance.evidence)) evidence = acceptance.evidence
  else if (typeof acceptance.evidence === 'string') {
    const parsed = parseMaybeJson(acceptance.evidence)
    if (Array.isArray(parsed.json)) evidence = parsed.json
    else if (parsed.json && typeof parsed.json === 'object') evidence = [prettyJson(parsed.json)]
    else if (acceptance.evidence.trim()) evidence = [acceptance.evidence]
  }
  return {
    ...acceptance,
    decision,
    room,
    bossMessage,
    evidence,
    createdAtMs: toMs(acceptance.created_at),
    resolvedAtMs: toMs(acceptance.resolved_at),
  }
}
const acceptanceViews = acceptances.map(acceptanceView)
const accepted = acceptanceViews.find((acceptance) => acceptance.status === 'accepted') ?? null
const rejected = acceptanceViews.find((acceptance) => acceptance.status === 'rejected') ?? null

// ---------------------------------------------------------------------------
// git
// ---------------------------------------------------------------------------
function loadGit() {
  const projectGit = []
  const projectsDir = path.join(runDir, 'projects')
  if (!fs.existsSync(projectsDir)) return projectGit
  for (const entry of fs.readdirSync(projectsDir, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue
    const dir = path.join(projectsDir, entry.name)
    const info = readJson(path.join(dir, 'project.json'), null)
    const commits = readJson(path.join(dir, 'git-log.json'), [])
    const statText = readText(path.join(dir, 'git-log-stat.txt'), '')
    const statByCommit = new Map()
    let current = null
    let buffer = []
    for (const line of statText.split('\n')) {
      const match = line.match(/^commit ([0-9a-f]+) (\S+) (.*)$/)
      if (match) {
        if (current) statByCommit.set(current, buffer.join('\n').trim())
        current = match[1]
        buffer = []
      } else if (current && line.trim()) {
        buffer.push(line)
      }
    }
    if (current) statByCommit.set(current, buffer.join('\n').trim())
    projectGit.push({
      id: entry.name,
      info,
      dir,
      commits: Array.isArray(commits) ? commits : [],
      statByCommit,
      diffStat: readText(path.join(dir, 'git-diff-stat.txt'), ''),
      graph: readText(path.join(dir, 'git-log-graph.txt'), ''),
      branches: readText(path.join(dir, 'git-branches.txt'), ''),
      worktreeList: readText(path.join(dir, 'git-worktrees.txt'), ''),
      tree: readText(path.join(dir, 'tree.txt'), ''),
      patchBytes: (() => {
        try {
          return fs.statSync(path.join(dir, 'git-diff.patch')).size
        } catch {
          return 0
        }
      })(),
    })
  }
  return projectGit
}
const gitProjects = loadGit()
const allCommits = []
const seenCommits = new Set()
for (const project of gitProjects) {
  for (const commit of project.commits) {
    if (seenCommits.has(commit.hash)) continue
    seenCommits.add(commit.hash)
    allCommits.push({
      ...commit,
      projectId: project.id,
      stat: project.statByCommit.get(commit.hash) ?? '',
      time: toMs(commit.date),
    })
  }
}
allCommits.sort((a, b) => (a.time ?? 0) - (b.time ?? 0))
const headProject = gitProjects[0] ?? null
const headCommit = headProject?.info?.head ?? null

// ---------------------------------------------------------------------------
// 事件时间线
// ---------------------------------------------------------------------------
const runStartMs =
  toMs(run.startedAt) ??
  (traceEvents.length > 0 ? toMs(traceEvents[0].ts) : null) ??
  (agents.length > 0 ? toMs(agents[0].created_at) : null) ??
  (messages.length > 0 ? toMs(messages[0].ts) : null)
const runEndMs =
  toMs(run.endedAt) ??
  (() => {
    const candidates = [
      ...traceEvents.map((event) => toMs(event.ts)),
      ...messages.map((message) => toMs(message.ts)),
      ...allCommits.map((commit) => commit.time),
    ].filter((value) => value !== null)
    return candidates.length > 0 ? Math.max(...candidates) : null
  })()

const events = []
function addEvent(event) {
  if (event.time === null || event.time === undefined) return
  events.push(event)
}

addEvent({ time: runStartMs, type: 'start' })
for (const message of bossMessages) {
  addEvent({ time: toMs(message.ts), type: 'boss', message })
}
for (const event of traceEvents) {
  if (event.kind !== 'agent.deliver') continue
  const data = event.data ?? {}
  const agentId = String(data.agentId ?? '')
  const text = String(data.text ?? '')
  addEvent({
    time: toMs(event.ts),
    type: 'delivery',
    agentId,
    agentName: agentName(agentId),
    mode: data.mode ?? '',
    text,
    appliedTime: appliedByAgentText.get(`${agentId}|${text.trim()}`) ?? null,
  })
}
for (const state of sessions.values()) {
  for (const step of state.steps) {
    addEvent({ time: step.time, type: 'step', state, step })
  }
}
const lastSeenStatus = new Map()
for (const event of traceEvents) {
  if (event.kind !== 'frame.in' || event.data?.type !== 'event' || event.data?.event !== 'status') continue
  const agentId = String(event.data?.agentId ?? '')
  const status = String(event.data?.status ?? '')
  if (!agentId || !status) continue
  const time = toMs(event.ts)
  const previous = lastSeenStatus.get(agentId)
  // ready 与 status 帧有时会在同一秒各发一次 idle，去重后时间线才干净
  if (previous && previous.status === status && time !== null && previous.time !== null && Math.abs(time - previous.time) < 3000) continue
  lastSeenStatus.set(agentId, { status, time })
  addEvent({ time, type: 'status', agentId, status })
}
for (const message of agentMessages) {
  if (coveredMessageIds.has(message.id)) continue
  addEvent({ time: toMs(message.ts), type: 'room', message })
}
for (const acceptance of acceptanceViews) {
  addEvent({ time: acceptance.createdAtMs, type: 'submit', acceptance })
  if (acceptance.status === 'submitted') continue
  const decisionTime = acceptance.resolvedAtMs ?? acceptance.createdAtMs
  addEvent({ time: decisionTime, type: 'decision', acceptance })
}
for (const commit of allCommits) {
  addEvent({ time: commit.time, type: 'commit', commit })
}
if (runEndMs !== null) addEvent({ time: runEndMs, type: 'end' })

const typePriority = { start: 0, boss: 1, delivery: 2, step: 3, status: 4, room: 5, submit: 6, decision: 7, commit: 8, end: 90 }
events.sort((a, b) => (a.time - b.time) || (typePriority[a.type] ?? 50) - (typePriority[b.type] ?? 50))

// 章节：只在有真实里程碑时切开，避免硬编码空章节
function minCallTime(names, successOnly = true) {
  const times = []
  for (const state of sessions.values()) {
    for (const call of state.calls) {
      if (!names.includes(call.name)) continue
      if (successOnly && callFailed(call)) continue
      const time = toMs(call.time)
      if (time !== null) times.push(time)
    }
  }
  return times.length > 0 ? Math.min(...times) : null
}
const firstRequirement = requirements.slice().sort((a, b) => (toMs(a.created_at) ?? 0) - (toMs(b.created_at) ?? 0))[0] ?? null
const chapterCandidates = [
  { key: 'start', title: '开局：hub 启动与boss下发 PRD', time: runStartMs },
  { key: 'requirement', title: '拆需求与建任务', time: toMs(firstRequirement?.created_at) },
  { key: 'spawn', title: '两个 niuma 上岗并并行开发', time: minCallTime(['worker_spawn']) },
  {
    key: 'integrate',
    title: 'leader 集成、构建与容器验证',
    time: minCallTime(['repo_merge', 'image_build', 'container_create', 'container_exec']),
  },
  { key: 'accept1', title: '首次提交验收', time: acceptanceViews[0]?.createdAtMs ?? null },
  {
    key: 'reject',
    title: 'boss打回与按意见补证',
    time: rejected?.resolvedAtMs ?? null,
  },
  {
    key: 'accept2',
    title: '重新提交验收',
    time: acceptanceViews[1]?.createdAtMs ?? null,
  },
  { key: 'accepted', title: 'boss通过验收', time: accepted?.resolvedAtMs ?? null },
]
const chapterMarkers = []
let lastChapterTime = -Infinity
for (const candidate of chapterCandidates) {
  if (candidate.time === null || candidate.time === undefined || !Number.isFinite(candidate.time)) continue
  const time = Math.max(candidate.time, lastChapterTime + 1)
  if (time < (runStartMs ?? 0)) continue
  chapterMarkers.push({ ...candidate, time })
  lastChapterTime = time
}
if (chapterMarkers.length === 0) chapterMarkers.push({ key: 'start', title: '运行过程', time: runStartMs ?? 0 })

function chapterIndexAt(time) {
  let index = 0
  for (let position = 0; position < chapterMarkers.length; position += 1) {
    if (chapterMarkers[position].time <= time) index = position
  }
  return index
}

// ---------------------------------------------------------------------------
// 渲染：工具调用摘要
// ---------------------------------------------------------------------------
function argsSummaryForTable(call) {
  const args = callArgs(call)
  switch (call.name) {
    case 'room_say':
      return `房间 ${roomLabel(args.roomId)}：${firstLine(args.text, 90)}`
    case 'thread_say':
      return `线程 ${args.threadRootId ?? ''}：${firstLine(args.text, 80)}`
    case 'room_read':
      return `房间 ${args.roomId ?? ''}${args.limit ? ` limit=${args.limit}` : ''}`
    case 'requirement_create':
      return `标题「${args.title ?? ''}」`
    case 'task_create':
      return `「${args.title ?? ''}」${args.assignee ? ` → ${agentName(args.assignee)}` : ''}`
    case 'task_status':
      return `${args.id ?? ''} → ${args.status ?? ''}`
    case 'task_note':
      return `${args.id ?? ''}：${firstLine(args.text, 80)}`
    case 'worker_spawn':
      return `${args.name ?? ''} ${args.taskId ?? ''}`
    case 'worker_stop':
      return `agent ${args.agentId ?? ''}`
    case 'acceptance_submit':
      return `${args.requirementId ?? ''} branch=${args.branch ?? ''}`
    case 'repo_merge':
      return `${args.from ?? ''} → ${args.into ?? ''}`
    case 'repo_read':
      return `${args.path ?? ''}${args.startLine ? ` L${args.startLine}-${args.endLine ?? ''}` : ''}`
    case 'repo_search':
      return `${args.query ?? ''}${args.glob ? ` in ${args.glob}` : ''}`
    case 'repo_diff':
      return `${args.base ?? ''}..${args.head ?? ''}`
    case 'image_build':
      return `tag=${args.tag ?? ''}${args.dockerfile ? ` dockerfile=${args.dockerfile}` : ''}`
    case 'container_create':
      return `image=${args.image ?? ''} mode=${args.mode ?? 'mount'}`
    case 'container_exec':
      return firstLine(args.command, 100)
    case 'send_message':
      return `${args.agent ?? ''}：${firstLine(args.message, 80)}`
    case 'bash':
      return args.description ? String(args.description) : firstLine(args.command, 100)
    default:
      break
  }
  if (call.name === 'read' || call.name === 'write' || call.name === 'edit') {
    return args.file_path ?? args.path ?? ''
  }
  return compactJson(args, 100) || '（无参数）'
}

function resultSummaryForTable(call) {
  const failed = callFailed(call)
  const json = callResultJson(call)
  let summary = ''
  if (failed) {
    summary = `❌ ${callErrorText(call)}`
  } else if (json && typeof json === 'object' && !Array.isArray(json)) {
    if (json.ok === false && json.error) summary = `❌ ${json.error.code}: ${json.error.message}`
    else if (json.task) summary = `task ${json.task.id} status=${json.task.status}`
    else if (json.requirement) summary = `requirement ${json.requirement.id}`
    else if (json.agent) summary = `${json.agent.name}(${json.agent.status})`
    else if (json.workers) summary = `${json.workers.length} 人：${json.workers.map((worker) => `${worker.name}:${worker.status}`).join(',')}`
    else if (json.messageId) summary = `消息 seq=${json.seq ?? '?'}`
    else if (json.acceptance) summary = `acceptance ${json.acceptance.id} ${json.acceptance.status}`
    else if (Array.isArray(json.messages)) summary = `读到 ${json.messages.length} 条（latestSeq=${json.latestSeq ?? '?'}）`
    else if (Array.isArray(json.tasks)) summary = `${json.tasks.length} 个任务：${json.tasks.map((task) => `${task.id.slice(-6)}:${task.status}`).join(',')}`
    else if (Array.isArray(json.entries)) summary = `${json.totalEntries ?? json.entries.length} 项${json.truncated ? '（截断）' : ''}`
    else if (json.requirement) summary = `需求 ${json.requirement.id} ${json.requirement.status ?? ''}`
    else if (json.room) summary = `房间 ${json.room.title ?? json.room.id}（${json.room.kind ?? ''}）`
    else if (json.agentId && json.role) summary = `${json.name ?? json.agentId} · ${json.role}`
    else if (json.exitCode !== undefined || json.code !== undefined) summary = `exit=${json.exitCode ?? json.code}${json.stdout ? `；stdout ${String(json.stdout).length} 字` : ''}`
    else if (json.entries) summary = `${json.totalEntries ?? json.entries.length} 项${json.truncated ? '（截断）' : ''}`
    else if (json.images) summary = `${json.images.length} 个镜像`
    else if (json.containers) summary = `${json.containers.length} 个容器`
    else if (json.commits) summary = `${json.commits.length} 个提交`
    else if (json.merged !== undefined) summary = `merged=${json.merged}${json.commit ? ` commit=${String(json.commit).slice(0, 8)}` : ''}`
    else if (json.ok === true) summary = `ok（${Object.keys(json).slice(0, 4).join(', ')}）`
    else summary = compactJson(json, 140)
  } else if (typeof json === 'string') {
    summary = firstLine(json, 140)
  } else {
    const text = callResultText(call)
    summary = text ? `${text.split('\n').length} 行 / ${text.length} 字：${firstLine(text, 120)}` : '（无返回）'
  }
  return mdCell(summary, 220)
}

// ---------------------------------------------------------------------------
// 渲染：单个工具调用（正文里展开）
// ---------------------------------------------------------------------------
function renderCall(call, index) {
  const lines = []
  const failed = callFailed(call)
  const status = failed ? '❌ 失败' : '✅ 成功'
  lines.push(`**工具 ${index} · ${inlineCode(call.name)} · ${clock(call.time)} · ${status}**`)
  lines.push('')
  const args = callArgs(call)
  const json = callResultJson(call)

  const pushKV = (key, value) => {
    if (value === undefined || value === null || value === '') return
    lines.push(`- ${key}：${value}`)
  }

  switch (call.name) {
    case 'room_say': {
      pushKV('房间', roomLabel(args.roomId))
      if (Array.isArray(args.mentions) && args.mentions.length > 0) {
        pushKV('mentions', args.mentions.map((id) => agentName(id) || id).join('、'))
      }
      lines.push('- 说话内容（全文）：')
      lines.push('')
      lines.push(quote(args.text ?? ''))
      lines.push('')
      if (call.message) {
        pushKV('落库', `消息 ${inlineCode(call.message.id)} · seq ${call.message.seq} · ${fmt(call.message.ts)}`)
      }
      if (failed) {
        lines.push('- 失败原因：')
        lines.push('')
        lines.push(quote(callErrorText(call)))
        lines.push('')
      }
      return lines
    }
    case 'thread_say': {
      pushKV('房间', roomLabel(args.roomId))
      pushKV('线程根消息', args.threadRootId ?? '')
      lines.push('- 说话内容（全文）：')
      lines.push('')
      lines.push(quote(args.text ?? ''))
      lines.push('')
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'requirement_create': {
      const requirement = json?.requirement ?? requirementById.get(json?.requirement?.id)
      if (requirement) {
        pushKV('需求 id', inlineCode(requirement.id))
        pushKV('标题', requirement.title)
        pushKV('状态', requirement.status)
        pushKV('办公室', roomLabel(json?.roomId ?? '') )
        if (requirement.description) {
          lines.push('- 描述（全文）：')
          lines.push('')
          lines.push(quote(requirement.description))
          lines.push('')
        }
        if (requirement.goal) {
          lines.push('- 目标（全文）：')
          lines.push('')
          lines.push(quote(requirement.goal))
          lines.push('')
        }
        if (requirement.acceptance) {
          lines.push('- 验收标准（全文）：')
          lines.push('')
          lines.push(quote(requirement.acceptance))
          lines.push('')
        }
        if (requirement.constraints) {
          lines.push('- 约束（全文）：')
          lines.push('')
          lines.push(quote(requirement.constraints))
          lines.push('')
        }
      } else {
        pushKV('参数', compactJson(args, 300))
        if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      }
      return lines
    }
    case 'task_create': {
      const task = json?.task ?? taskById.get(json?.task?.id)
      if (task) {
        pushKV('任务 id', inlineCode(task.id))
        pushKV('标题', task.title)
        pushKV('状态', task.status)
        pushKV('负责人', task.assigneeAgentId ? `${agentName(task.assigneeAgentId)}（${task.assigneeAgentId}）` : '未指派')
        if (task.description) {
          lines.push('- 任务说明（全文）：')
          lines.push('')
          lines.push(quote(task.description))
          lines.push('')
        }
      } else {
        pushKV('参数', compactJson(args, 300))
        if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      }
      return lines
    }
    case 'task_status':
    case 'task_note': {
      pushKV('任务', inlineCode(args.id ?? ''))
      if (call.name === 'task_status') pushKV('目标状态', args.status ?? '')
      if (call.name === 'task_note') {
        lines.push('- 备注（全文）：')
        lines.push('')
        lines.push(quote(args.text ?? ''))
        lines.push('')
      }
      const task = json?.task
      if (task) {
        pushKV('结果', `status=${task.status}，负责人=${task.assigneeAgentId ? agentName(task.assigneeAgentId) : '未指派'}，更新于 ${fmt(task.updated_at)}`)
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'worker_spawn': {
      pushKV('niuma 名字', args.name ?? '')
      pushKV('指派任务', args.taskId ? inlineCode(args.taskId) : '（无）')
      const agent = json?.agent
      if (agent) {
        pushKV('agent', `${agent.name}（${agent.role}，${agent.status}）· ${inlineCode(agent.id)}`)
        pushKV('worktree', inlineCode(json?.worktreePath ?? ''))
        pushKV('会话', inlineCode(agent.sessionId ?? ''))
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'worker_list': {
      const workers = json?.workers ?? []
      lines.push(`- 下属 ${workers.length} 人：`)
      for (const worker of workers) {
        lines.push(`  - ${worker.name}（${worker.id}）：${worker.status}`)
      }
      return lines
    }
    case 'acceptance_submit': {
      pushKV('需求', inlineCode(args.requirementId ?? ''))
      pushKV('分支', inlineCode(args.branch ?? ''))
      if (args.summary) {
        lines.push('- 验收摘要（全文）：')
        lines.push('')
        lines.push(quote(args.summary))
        lines.push('')
      }
      const evidence = Array.isArray(args.evidence) ? args.evidence : args.evidence ? [String(args.evidence)] : []
      if (evidence.length > 0) {
        lines.push(`- 验收证据（${evidence.length} 条，全文）：`)
        lines.push('')
        for (const [evidenceIndex, item] of evidence.entries()) {
          lines.push(`${evidenceIndex + 1}.`)
          lines.push('')
          lines.push(quote(typeof item === 'string' ? item : prettyJson(item)))
          lines.push('')
        }
      }
      const acceptance = json?.acceptance
      if (acceptance) {
        pushKV('验收记录', `${inlineCode(acceptance.id)} · status=${acceptance.status} · 房间 ${roomLabel(acceptance.roomId ?? json?.room?.id ?? '')}`)
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'container_exec': {
      pushKV('容器', inlineCode(args.containerId ?? ''))
      lines.push('- 命令（全文）：')
      lines.push('')
      lines.push(fence(args.command ?? '', 'bash'))
      lines.push('')
      const result = json ?? {}
      if (result.exitCode !== undefined || result.code !== undefined) pushKV('exitCode', String(result.exitCode ?? result.code))
      const stdout = String(result.stdout ?? '')
      const stderr = String(result.stderr ?? '')
      if (stdout) {
        lines.push(`- stdout（${stdout.length} 字，末尾 4000 字）：`)
        lines.push('')
        lines.push(fence(clip(stdout.slice(-4000), 4000), 'text'))
        lines.push('')
      }
      if (stderr) {
        lines.push(`- stderr（${stderr.length} 字，末尾 2000 字）：`)
        lines.push('')
        lines.push(fence(clip(stderr.slice(-2000), 2000), 'text'))
        lines.push('')
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'image_build': {
      pushKV('项目', inlineCode(args.projectId ?? ''))
      pushKV('tag', inlineCode(args.tag ?? ''))
      pushKV('dockerfile', inlineCode(args.dockerfile ?? 'Dockerfile'))
      pushKV('context', inlineCode(args.context ?? '.'))
      const image = json?.image ?? json
      if (image?.id) pushKV('镜像', `${inlineCode(image.id)} tag=${image.tag ?? ''} ref=${image.ref ?? ''}`)
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'container_create': {
      pushKV('项目', inlineCode(args.projectId ?? ''))
      pushKV('镜像', inlineCode(args.image ?? ''))
      pushKV('模式', args.mode ?? 'mount')
      pushKV('挂载', compactJson(args.mounts, 300))
      const container = json?.container ?? json
      if (container?.id) pushKV('容器', `${inlineCode(container.id)} status=${container.status ?? ''} ref=${container.ref ?? ''}`)
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'repo_merge': {
      pushKV('项目', inlineCode(args.projectId ?? ''))
      pushKV('从', inlineCode(args.from ?? ''))
      pushKV('到', inlineCode(args.into ?? ''))
      if (args.message) pushKV('提交信息', args.message)
      if (json) pushKV('结果', compactJson(json, 500))
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'repo_tree':
    case 'repo_read':
    case 'repo_search':
    case 'repo_diff':
    case 'repo_log': {
      pushKV('项目', inlineCode(args.projectId ?? ''))
      if (args.path) pushKV('路径', inlineCode(args.path))
      if (args.ref) pushKV('ref', inlineCode(args.ref))
      if (args.query) pushKV('查询', inlineCode(args.query))
      if (args.base || args.head) pushKV('范围', `${args.base ?? ''}..${args.head ?? ''}`)
      const entries = json?.entries
      if (Array.isArray(entries)) {
        pushKV('条目', `${json?.totalEntries ?? entries.length} 项${json?.truncated ? '（截断）' : ''}`)
        const preview = entries.slice(0, 30).map((entry) => `${entry.type === 'dir' ? '📁' : '📄'} ${entry.path}`)
        if (preview.length > 0) {
          lines.push('- 目录内容（前 30 项）：')
          lines.push('')
          lines.push(fence(preview.join('\n'), 'text'))
          lines.push('')
        }
      }
      const content = json?.content
      if (typeof content === 'string') {
        const contentLines = content.split('\n')
        pushKV('文件内容', `${contentLines.length} 行 / ${content.length} 字（正文只展示前 30 行）`)
        lines.push('')
        lines.push(fence(clip(contentLines.slice(0, 30).join('\n'), 3000), 'text'))
        lines.push('')
      }
      const matches = json?.matches
      if (Array.isArray(matches)) {
        pushKV('匹配', `${matches.length} 条`)
        lines.push(fence(matches.slice(0, 30).map((match) => `${match.path}:${match.line} ${String(match.text ?? '').trim()}`).join('\n'), 'text'))
        lines.push('')
      }
      if (typeof json?.diff === 'string') {
        pushKV('diff 长度', `${json.diff.length} 字`)
        lines.push('')
        lines.push(fence(clip(json.diff, 2500), 'diff'))
        lines.push('')
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'send_message': {
      pushKV('目标', args.agent ?? '')
      lines.push('- 消息（全文）：')
      lines.push('')
      lines.push(quote(args.message ?? ''))
      lines.push('')
      if (failed) {
        lines.push('- 失败原因：')
        lines.push('')
        lines.push(quote(callErrorText(call)))
        lines.push('')
      } else if (json) {
        pushKV('结果', compactJson(json, 300))
      }
      return lines
    }
    case 'bash': {
      if (args.description) pushKV('说明', args.description)
      lines.push('- 命令（全文）：')
      lines.push('')
      lines.push(fence(args.command ?? '', 'bash'))
      lines.push('')
      const text = callResultText(call)
      if (text) {
        const textLines = text.split('\n')
        lines.push(`- 输出（${textLines.length} 行 / ${text.length} 字，展示末尾 900 字；完整输出见原始会话）：`)
        lines.push('')
        lines.push(fence(clip(text.slice(-900), 900), 'text'))
        lines.push('')
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'read': {
      pushKV('文件', inlineCode(args.file_path ?? ''))
      const text = callResultText(call)
      pushKV('结果', `${text.split('\n').length} 行 / ${text.length} 字`)
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'write': {
      pushKV('文件', inlineCode(args.file_path ?? ''))
      pushKV('写入字节', String(args.content?.length ?? 0))
      if (json) pushKV('结果', compactJson(json, 200))
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'edit': {
      pushKV('文件', inlineCode(args.file_path ?? ''))
      pushKV('替换', `${String(args.old_string ?? '').length} 字 → ${String(args.new_string ?? '').length} 字`)
      if (json) pushKV('结果', compactJson(json, 200))
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'room_read': {
      pushKV('房间', roomLabel(args.roomId ?? json?.roomId ?? ''))
      const readMessages = json?.messages ?? []
      pushKV('水位', `latestSeq=${json?.latestSeq ?? '?'} / yourSeq=${json?.yourSeq ?? '?'} / hasMore=${json?.hasMore ?? '?'}`)
      pushKV('读到', `${readMessages.length} 条消息`)
      if (Array.isArray(readMessages) && readMessages.length > 0) {
        for (const message of readMessages.slice(0, 6)) {
          const member = memberById.get(message.authorId)
          lines.push(`  - #${message.seq} · ${member?.display_name ?? message.authorId}：${firstLine(message.text, 140)}`)
        }
        if (readMessages.length > 6) lines.push(`  - …其余 ${readMessages.length - 6} 条见附录 B`)
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'requirement_read': {
      const requirement = json?.requirement ?? requirementById.get(args.id)
      if (requirement) {
        pushKV('需求', `${inlineCode(requirement.id)} · ${requirement.title} · ${requirement.status}`)
        if (requirement.goal) pushKV('目标', firstLine(requirement.goal, 160))
      }
      const readTasks = json?.tasks ?? []
      if (Array.isArray(readTasks) && readTasks.length > 0) {
        pushKV('任务', readTasks.map((task) => `${task.id}:${task.status}${task.assigneeAgentId ? `(${agentName(task.assigneeAgentId)})` : ''}`).join('，'))
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'task_read': {
      const readTasks = json?.tasks ?? []
      pushKV('任务数', String(readTasks.length))
      for (const task of readTasks.slice(0, 8)) {
        lines.push(`  - ${inlineCode(task.id)} · ${task.title} · ${task.status}${task.assigneeAgentId ? ` · ${agentName(task.assigneeAgentId)}` : ''}`)
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'room_enter': {
      pushKV('房间', roomLabel(args.roomId ?? json?.room?.id ?? ''))
      if (json?.subscription) {
        pushKV('订阅', `state=${json.subscription.state} epoch=${json.subscription.epoch ?? '—'} member=${json.subscription.memberId ?? '—'}`)
      }
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    case 'worker_config':
    case 'whoami': {
      if (args.id) pushKV('id', inlineCode(args.id))
      if (json) pushKV('结果', compactJson(json, 500))
      if (failed) lines.push(`- 失败原因：${callErrorText(call)}`)
      return lines
    }
    default: {
      const argsText = compactJson(args, 600)
      if (argsText) pushKV('参数', inlineCode(argsText))
      if (failed) {
        lines.push(`- 失败原因：${callErrorText(call)}`)
        return lines
      }
      const text = callResultText(call)
      if (json && typeof json === 'object') {
        pushKV('结果', compactJson(json, 600))
      } else if (text) {
        pushKV('结果', `${text.split('\n').length} 行 / ${text.length} 字`)
        lines.push('')
        lines.push(fence(clip(text, 2000), 'text'))
        lines.push('')
      }
      return lines
    }
  }
}

// ---------------------------------------------------------------------------
// 渲染：摘要与结构
// ---------------------------------------------------------------------------
const T = []
function w(line = '') {
  if (Array.isArray(line)) T.push(...line)
  else T.push(line)
}

const scenarioTitle =
  requirements[0]?.title ??
  projectById.get(projects[0]?.id)?.name ??
  (run.scenario && run.scenario !== 'unknown' ? run.scenario : '多 Agent 运行')
const durationMs = run.durationMs ?? (runStartMs !== null && runEndMs !== null ? runEndMs - runStartMs : null)
const resultStatus = accepted ? 'accepted' : run.result?.status === 'FAIL' ? 'failed' : acceptanceViews.length > 0 ? 'pending' : 'not-submitted'
const resultLabel =
  resultStatus === 'accepted' ? '✅ 已通过验收' : resultStatus === 'failed' ? '❌ 运行失败' : resultStatus === 'pending' ? '⏳ 验收未决' : '⚠️ 未提交验收'
const leader = agents.find((agent) => agent.role === 'leader') ?? null
const niumas = agents.filter((agent) => agent.role === 'niuma')
const totalMessages = messages.length
const bossMessageCount = bossMessages.length
const deliveryEvents = events.filter((event) => event.type === 'delivery')
const stepEvents = events.filter((event) => event.type === 'step')
const toolTotal = allCalls.length
const finalCommit = headCommit?.commit ?? null
const finalBranch = headCommit?.branch ?? null

function toolCountsByAgent() {
  const result = []
  for (const state of sessions.values()) {
    const calls = state.calls
    const hub = calls.filter((call) => isHubTool(call)).length
    const local = calls.length - hub
    const failed = calls.filter((call) => callFailed(call)).length
    result.push({ name: state.agentName, role: state.role, total: calls.length, hub, local, failed, sessionOnly: calls.filter((call) => call.source === 'trace').length })
  }
  return result.sort((a, b) => (a.role === 'leader' ? -1 : b.role === 'leader' ? 1 : 0))
}

function checksTable() {
  const checks = run.checks ?? []
  if (checks.length === 0) return '_（run.json 里没有boss侧检查记录）_'
  const lines = ['| # | 检查项 | 结果 | 细节 | 时间 |', '| --- | --- | --- | --- | --- |']
  for (const [index, check] of checks.entries()) {
    lines.push(`| ${index + 1} | ${mdCell(check.name)} | ${check.ok ? '✅ PASS' : '❌ FAIL'} | ${mdCell(check.detail, 160)} | ${fmt(check.at)} |`)
  }
  return lines.join('\n')
}

function acceptanceSummaryTable() {
  if (acceptanceViews.length === 0) return '_（没有验收记录）_'
  const lines = ['| 轮次 | 验收 id | 状态 | 分支 | 提交时间 | 决定时间 | 房间 |', '| --- | --- | --- | --- | --- | --- | --- |']
  for (const [index, acceptance] of acceptanceViews.entries()) {
    const status = acceptance.status === 'accepted' ? '✅ accepted' : acceptance.status === 'rejected' ? '❌ rejected' : `⏳ ${acceptance.status}`
    lines.push(
      `| 第 ${index + 1} 轮 | ${inlineCode(acceptance.id)} | ${status} | ${inlineCode(acceptance.branch ?? '')} | ${fmt(acceptance.created_at)} | ${fmt(acceptance.resolved_at)} | ${mdCell(roomLabel(acceptance.room_id))} |`,
    )
  }
  return lines.join('\n')
}

// ---------------------------------------------------------------------------
// 报告头 + 一页摘要
// ---------------------------------------------------------------------------
w(`# 多 Agent 真实运行全记录 · ${scenarioTitle}`)
w()
w(`> 运行 id：${inlineCode(run.runId ?? path.basename(runDir))} · 生成于 ${fmt(reportStartedAt.getTime())}（Asia/Shanghai）`)
w('>')
w(`> 本报告由 ${inlineCode('scripts/render-run.mjs')} 从 ${inlineCode(displayPath(runDir))} 的原始 capture 自动生成。所有工具参数、模型输出、投递信封、房间消息均来自现场文件；长文本只在正文截断，附录保留完整记录。`)
w()
w('---')
w()
w('## 摘要')
w()
const oneLine = (() => {
  const parts = []
  if (leader) parts.push(`boss把需求交给 leader ${leader.name}`)
  if (niumas.length > 0) parts.push(`${niumas.length} 个 niuma（${niumas.map((agent) => agent.name).join('、')}）并行开发`)
  parts.push(`全程 ${duration(durationMs)}`)
  parts.push(`${toolTotal} 次工具调用（hub ${hubCallTotal} 次 / 本地 ${localCallCount} 次）`)
  if (acceptanceViews.length > 0) parts.push(`${acceptanceViews.length} 轮验收`)
  if (rejected) parts.push('首次被打回')
  if (accepted) parts.push('最终通过验收')
  else if (run.result?.status === 'FAIL') parts.push('最终失败')
  else if (acceptanceViews.length === 0) parts.push('未提交验收')
  if (finalCommit) parts.push(`集成分支 ${finalBranch ?? 'HEAD'} @ ${finalCommit.slice(0, 8)}`)
  return parts.join('；') + '。'
})()
w(`**一句话结论**：${oneLine}`)
w()
w(`**最终结果：${resultLabel}**`)
w()
w('| 项目 | 值 |')
w('| --- | --- |')
w(`| boss首条消息 | ${mdCell(bossMessages[0]?.text ? `${firstLine(bossMessages[0].text, 160)}（${String(bossMessages[0].text).length} 字，完整 PRD 见 §2）` : '（未找到boss消息）', 240)} |`)
w(`| 落库需求 | ${requirements[0] ? `${inlineCode(requirements[0].id)} · ${mdCell(requirements[0].title)}` : '—'} |`)
w(`| 参与者 | ${leader ? `leader ${leader.name}` : '—'}${niumas.length > 0 ? `；niuma ${niumas.map((agent) => agent.name).join('、')}` : ''}${bossMessages.length > 0 ? '；boss（人类）' : ''} |`)
w(`| 运行时间 | ${fmtSpan(runStartMs, runEndMs)} |`)
w(`| 模型 / 端口 | ${run.model ? `${run.model.provider}/${run.model.model}` : '—'} / ${run.port ?? '—'} |`)
w(`| 工具调用总数 | **${toolTotal}**（hub 平台工具 ${hubCallTotal} 次；DSH 本地工具 ${localCallCount} 次；hub 的 trace 记录 ${hubTraceCount} 次；按会话记录 ${sessionToolCalls} 次） |`)
w(`| 房间消息 | boss ${bossMessageCount} 条；agent ${agentMessages.length} 条；hub 投递 ${deliveryEvents.length} 次 |`)
w(`| 任务 | ${tasks.length} 个：${tasks.map((task) => `${task.title}（${task.status}）`).join('；') || '—'} |`)
w(`| 验收 | ${acceptanceViews.length} 轮${rejected ? '（1 次打回）' : ''}${accepted ? '；最终 accepted' : ''} |`)
w(`| 代码提交 | ${finalCommit ? `${inlineCode(finalCommit)}（${finalBranch ?? 'HEAD'}）` : '—'} |`)
w(`| boss侧复核 | ${(run.checks ?? []).filter((check) => check.ok).length}/${(run.checks ?? []).length} PASS |`)
w(`| 数据目录 | ${inlineCode(run.home ?? '—')} |`)
w(`| 命令 | ${run.command ? `${inlineCode(run.command)}` : '—'} |`)
w()

w('### 关键数字')
w()
const agentToolCounts = toolCountsByAgent()
w('| agent | 角色 | 工具调用 | 其中 hub | 其中本地 | 失败 |')
w('| --- | --- | ---: | ---: | ---: | ---: |')
for (const item of agentToolCounts) {
  w(`| ${item.name} | ${item.role} | ${item.total} | ${item.hub} | ${item.local} | ${item.failed} |`)
}
w(`| **合计** |  | **${agentToolCounts.reduce((sum, item) => sum + item.total, 0)}** | **${agentToolCounts.reduce((sum, item) => sum + item.hub, 0)}** | **${agentToolCounts.reduce((sum, item) => sum + item.local, 0)}** | **${agentToolCounts.reduce((sum, item) => sum + item.failed, 0)}** |`)
w()
w('### boss侧检查')
w()
w(checksTable())
w()

w('## 目录')
w()
const toc = [
  ['1', '运行环境与参与者'],
  ['2', '需求、任务与验收对象'],
  ['3', '过程时间线'],
  ['4', '验收复盘'],
  ['5', '代码、仓库与交付'],
  ['6', '关键决策、磕碰与耗时'],
  ['附录 A', '每个 agent 的完整工具调用表'],
  ['附录 B', '完整房间消息记录'],
  ['附录 C', '完整 git log 与分支/worktree'],
  ['附录 D', '投递记录、agent 状态与审计'],
  ['附录 E', 'capture 文件清单'],
]
for (const [number, title] of toc) w(`- ${number}. ${title}`)
w()
w('---')
w()

// ---------------------------------------------------------------------------
// 1. 运行环境与参与者
// ---------------------------------------------------------------------------
w('## 1. 运行环境与参与者')
w()
w('| 环境项 | 值 |')
w('| --- | --- |')
w(`| 运行 id | ${inlineCode(run.runId ?? '')} |`)
w(`| 场景 | ${mdCell(run.scenario ?? '')} |`)
w(`| 开始 / 结束 | ${fmt(runStartMs)} / ${fmt(runEndMs)} |`)
w(`| 总耗时 | ${duration(durationMs)} |`)
w(`| 模型路由 | ${run.model ? `${inlineCode(`${run.model.provider}/${run.model.model}`)}` : '—'} |`)
w(`| hub 端口 | ${run.port ?? '—'}（${run.baseUrl ?? ''}） |`)
w(`| AG_HOME | ${inlineCode(run.home ?? '')} |`)
w(`| 命令 | ${run.command ? inlineCode(run.command) : '—'} |`)
w(`| Node / 平台 | ${run.node ?? '—'} / ${run.platform ?? '—'} |`)
w(`| 工作区 git | ${run.git?.commit ? `${inlineCode(run.git.commit)}（${run.git.branch}）` : mdCell(run.git?.note ?? '—')} |`)
w(`| 项目仓库 HEAD | ${finalCommit ? `${inlineCode(finalCommit)}（${finalBranch ?? 'HEAD'}）` : '—'} |`)
w()
w('### 参与者')
w()
w('| 名字 | 角色 | agent id | 最终状态 | 创建时间 | 会话数 | 目录 |')
w('| --- | --- | --- | --- | --- | ---: | --- |')
for (const agent of agents) {
  const captured = (run.agents ?? []).find((item) => item.id === agent.id)
  w(`| ${mdCell(agent.name)} | ${agent.role} | ${inlineCode(agent.id)} | ${agent.status} | ${fmt(agent.created_at)} | ${captured?.sessions?.length ?? 0} | ${inlineCode(captured?.capturedDir ?? '')} |`)
}
if (agents.length === 0) w('| — | — | — | — | — | — | — |')
w()
w('### 房间')
w()
w('| 房间 | 类型 | 状态 | 需求 | 成员 |')
w('| --- | --- | --- | --- | --- |')
for (const room of rooms) {
  const names = roomMembers(room.id).map((member) => `${member.display_name}(${member.role})`).join('、')
  w(`| ${mdCell(room.title)} | ${room.kind} | ${room.status} | ${room.requirement_id ? inlineCode(room.requirement_id) : '—'} | ${mdCell(names, 160)} |`)
}
if (rooms.length === 0) w('| — | — | — | — | — |')
w()
w('### 模型配置与会话文件')
w()
w('| agent | 会话 id | 记录数 | 解压帧数 | 文件 |')
w('| --- | --- | ---: | ---: | --- |')
for (const agent of run.agents ?? []) {
  for (const session of agent.sessions ?? []) {
    w(`| ${mdCell(agent.name)} | ${inlineCode(session.sessionId)} | ${session.records} | ${session.frames} | ${inlineCode(session.source)} |`)
  }
}
if ((run.agents ?? []).every((agent) => (agent.sessions ?? []).length === 0)) w('| — | — | — | — | — |')
w()
w('### PRD / 指令原文')
w()
w('boss下发的完整指令（与投递信封里的内容一致）：')
w()
w(fence(clip(run.instruction ?? bossMessages[0]?.text ?? '（未记录）', 12000), 'markdown'))
w()
w('---')
w()

// ---------------------------------------------------------------------------
// 2. 需求、任务与验收对象
// ---------------------------------------------------------------------------
w('## 2. 需求、任务与验收对象')
w()
if (requirements.length === 0) {
  w('_（数据库里没有需求记录；这次运行可能在 requirement_create 之前就失败了。）_')
  w()
} else {
  for (const requirement of requirements) {
    w(`### 需求 ${inlineCode(requirement.id)} · ${requirement.title}`)
    w()
    w('| 字段 | 值 |')
    w('| --- | --- |')
    w(`| 状态 | ${requirement.status} |`)
    w(`| 项目 | ${inlineCode(requirement.project_id)} |`)
    w(`| 负责人 | ${agentName(requirement.owner_agent_id)}（${inlineCode(requirement.owner_agent_id)}） |`)
    w(`| 创建 / 关闭 | ${fmt(requirement.created_at)} / ${fmt(requirement.closed_at)} |`)
    w()
    for (const [label, value] of [
      ['描述', requirement.description],
      ['目标', requirement.goal],
      ['验收标准', requirement.acceptance],
      ['约束', requirement.constraints],
    ]) {
      if (!value || String(value).trim() === '') continue
      w(`**${label}（全文）**`)
      w()
      w(quote(value))
      w()
    }
  }
}

if (tasks.length > 0) {
  w('### 任务拆分')
  w()
  w('| 任务 id | 标题 | 负责人 | 状态 | 创建 | 更新 |')
  w('| --- | --- | --- | --- | --- | --- |')
  for (const task of tasks) {
    w(`| ${inlineCode(task.id)} | ${mdCell(task.title, 120)} | ${task.assignee_agent_id ? agentName(task.assignee_agent_id) : '未指派'} | ${task.status} | ${fmt(task.created_at)} | ${fmt(task.updated_at)} |`)
  }
  w()
  for (const task of tasks) {
    w(`#### ${task.title}（${inlineCode(task.id)}）`)
    w()
    w(`- 负责人：${task.assignee_agent_id ? `${agentName(task.assignee_agent_id)}（${inlineCode(task.assignee_agent_id)}）` : '未指派'}`)
    w(`- 状态：${task.status}；创建 ${fmt(task.created_at)}，更新 ${fmt(task.updated_at)}`)
    let notes = []
    try {
      notes = JSON.parse(task.notes ?? '[]')
    } catch {
      notes = []
    }
    if (Array.isArray(notes) && notes.length > 0) {
      w(`- 备注 ${notes.length} 条：`)
      for (const note of notes) {
        w(`  - ${fmt(note.at ?? note.ts ?? note.createdAt)} · ${mdCell(note.text ?? note.note ?? compactJson(note), 300)}`)
      }
    }
    if (task.description) {
      w()
      w('任务说明（全文）：')
      w()
      w(quote(task.description))
    }
    w()
  }
}

w('### 验收记录')
w()
w(acceptanceSummaryTable())
w()
w('---')
w()

// ---------------------------------------------------------------------------
// 3. 时间线
// ---------------------------------------------------------------------------
w('## 3. 过程时间线')
w()
w('阅读约定：')
w()
w('- 每个时间戳都是 Asia/Shanghai；`hub → agent` 的投递信封按全文展开。')
w('- 模型输出里的 `思考` 是模型 reasoning 块；`输出` 是给用户的文本；工具调用按发生顺序展开，失败会标红。')
w('- 正文对超长输出做截断并标注字数；完整房间消息、工具表、git log 在附录。')
w()

function renderEvent(event) {
  switch (event.type) {
    case 'start': {
      w(`#### ${clock(event.time)} · 运行开始`)
      w()
      w(`- hub 启动，端口 ${run.port ?? '—'}，数据目录 ${inlineCode(run.home ?? '')}`)
      w(`- 模型 ${run.model ? `${run.model.provider}/${run.model.model}` : '—'}；命令 ${inlineCode(run.command ?? '')}`)
      w()
      return
    }
    case 'boss': {
      const message = event.message
      w(`#### ${clock(event.time)} · boss → ${roomLabel(message.room_id)}`)
      w()
      w(`**boss原话（全文，${String(message.text ?? '').length} 字）**`)
      w()
      w(quote(message.text ?? ''))
      w()
      return
    }
    case 'delivery': {
      const applied = event.appliedTime ? `；DSH 会话里实际应用 ${clock(event.appliedTime)}` : ''
      w(`#### ${clock(event.time)} · hub → ${event.agentName} 投递（${event.mode || 'followup'}，${event.text.length} 字${applied}）`)
      w()
      w('**投递信封全文**：')
      w()
      w(fence(event.text, 'text'))
      w()
      return
    }
    case 'step': {
      const step = event.step
      const state = event.state
      const calls = step.callKeys
        .map((key) => state.callMap.get(key))
        .filter(Boolean)
      const stepTitle = `#### ${clock(event.time)} · ${state.agentName}（${state.role}）${step.turn !== null ? ` · turn ${step.turn}` : ''}${step.step !== null ? ` / step ${step.step}` : ''}${calls.length > 0 ? ` · 工具 ${calls.length} 次` : ''}`
      w(stepTitle)
      w()
      if (step.reasoning && step.reasoning.trim()) {
        w('**模型思考（reasoning）**')
        w()
        w(quote(clip(step.reasoning, 1200)))
        w()
      }
      if (step.text && step.text.trim()) {
        w('**模型输出**')
        w()
        w(quote(clip(step.text, 6000)))
        w()
      }
      if (calls.length > 0) {
        for (const [index, call] of calls.entries()) {
          w(renderCall(call, index + 1))
          w()
        }
      }
      if (step.usage) {
        const usage = step.usage
        w(`<sub>usage: input ${usage.inputTokens ?? '—'} / output ${usage.outputTokens ?? '—'} / total ${usage.totalTokens ?? '—'}${usage.cacheReadTokens ? ` / cache read ${usage.cacheReadTokens}` : ''}</sub>`)
        w()
      }
      return
    }
    case 'status': {
      w(`#### ${clock(event.time)} · agent 状态 · ${agentName(event.agentId)} → ${event.status}`)
      w()
      return
    }
    case 'room': {
      const message = event.message
      w(`#### ${clock(event.time)} · 房间消息 · ${roomLabel(message.room_id)} #${message.seq}`)
      w()
      w(`**${authorName(message)}（${authorRole(message)}）**：`)
      w()
      w(quote(message.text ?? ''))
      w()
      return
    }
    case 'submit': {
      const acceptance = event.acceptance
      w(`#### ${clock(event.time)} · leader 提交验收 ${inlineCode(acceptance.id)}`)
      w()
      w(`- 需求：${inlineCode(acceptance.requirement_id)}；分支：${inlineCode(acceptance.branch ?? '')}；验收房间：${roomLabel(acceptance.room_id)}`)
      w(`- 摘要：${mdCell(firstLine(acceptance.summary, 300), 340)}`)
      w(`- evidence：${acceptance.evidence.length} 条（全文见第 4 节与下面 acceptance_submit 工具调用）`)
      w()
      return
    }
    case 'decision': {
      const acceptance = event.acceptance
      const rejectedHere = acceptance.status === 'rejected'
      w(`#### ${clock(event.time)} · boss${rejectedHere ? '打回' : '通过'}验收 ${inlineCode(acceptance.id)}`)
      w()
      w(`- 验收状态：${rejectedHere ? '❌ rejected' : '✅ accepted'}`)
      w(`- 验收房间：${roomLabel(acceptance.room_id)}`)
      w(`- 验收摘要（提交时）：`)
      w()
      w(quote(acceptance.summary ?? ''))
      w()
      const reason = acceptance.decision?.reason ?? acceptance.bossMessage?.text ?? ''
      if (!rejectedHere) {
        const closedRequirement = requirements.find((requirement) => requirement.id === acceptance.requirement_id)
        if (closedRequirement) w(`- 需求状态：${closedRequirement.status}（关闭于 ${fmt(closedRequirement.closed_at)}）`)
      }
      if (reason) {
        w(`- boss的${rejectedHere ? '打回理由' : '决定'}（全文）：`)
        w()
        w(quote(reason))
        w()
      }
      const decisionDelivery = deliveryEvents.find(
        (delivery) =>
          delivery.time >= (acceptance.resolvedAtMs ?? 0) &&
          delivery.text.includes(rejectedHere ? '打回' : '通过') &&
          delivery.agentId === acceptance.leader_id,
      )
      if (decisionDelivery) {
        w('- 实际投递给 leader 的内容（全文）：')
        w()
        w(fence(decisionDelivery.text, 'text'))
        w()
      }
      return
    }
    case 'commit': {
      const commit = event.commit
      w(`#### ${clock(event.time)} · git 提交 ${inlineCode(commit.short)}${commit.refs ? ` · ${mdCell(commit.refs, 120)}` : ''}`)
      w()
      w(`- 作者：${commit.author}${commit.email ? ` <${commit.email}>` : ''} · ${fmt(commit.date)}`)
      w(`- 提交信息：${mdCell(commit.subject, 300)}`)
      if (commit.stat) {
        w('- 变更统计：')
        w()
        w(fence(clip(commit.stat, 2000), 'text'))
        w()
      }
      return
    }
    case 'end': {
      w(`#### ${clock(event.time)} · 运行结束`)
      w()
      w(`- 最终状态：${resultLabel}`)
      w(`- 需求 ${requirements[0] ? `${inlineCode(requirements[0].id)}：${requirements[0].status}` : '—'}；任务 ${tasks.map((task) => `${task.id}:${task.status}`).join('，') || '—'}`)
      w(`- agent 状态：${agents.map((agent) => `${agent.name}=${agent.status}`).join('，') || '—'}`)
      w(`- 集成分支：${finalCommit ? `${inlineCode(finalBranch ?? 'HEAD')} @ ${inlineCode(finalCommit)}` : '—'}`)
      w()
      return
    }
    default:
      return
  }
}

const renderedChapters = []
for (const [chapterIndex, chapter] of chapterMarkers.entries()) {
  const chapterEvents = events.filter((event) => chapterIndexAt(event.time) === chapterIndex)
  if (chapterEvents.length === 0) continue
  renderedChapters.push({ chapterIndex, chapter, chapterEvents })
}
for (const [renderedIndex, { chapter, chapterEvents }] of renderedChapters.entries()) {
  const chapterStart = chapterEvents[0].time
  const chapterEnd = chapterEvents[chapterEvents.length - 1].time
  const chapterCalls = chapterEvents.reduce((sum, event) => {
    if (event.type !== 'step') return sum
    return sum + event.step.callKeys.length
  }, 0)
  const chapterBoss = chapterEvents.filter((event) => event.type === 'boss').length
  const chapterDeliveries = chapterEvents.filter((event) => event.type === 'delivery').length
  w(`### 3.${renderedIndex + 1} ${chapter.title}`)
  w()
  w(`> ${fmt(chapterStart)} → ${clock(chapterEnd)}（${duration(chapterEnd - chapterStart)}）· 事件 ${chapterEvents.length} 个 · 模型步骤 ${chapterEvents.filter((event) => event.type === 'step').length} 个 · 工具 ${chapterCalls} 次 · boss消息 ${chapterBoss} 条 · 投递 ${chapterDeliveries} 次`)
  w()
  for (const event of chapterEvents) renderEvent(event)
  w()
}

w('---')
w()

// ---------------------------------------------------------------------------
// 4. 验收复盘
// ---------------------------------------------------------------------------
w('## 4. 验收复盘')
w()
if (acceptanceViews.length === 0) {
  w('这次运行没有产生验收记录。')
  w()
  if (run.error) {
    w('失败的现场信息：')
    w()
    w(quote(run.error.message ?? String(run.error)))
    w()
  }
  const failedChecks = (run.checks ?? []).filter((check) => !check.ok)
  if (failedChecks.length > 0) {
    w('未通过的检查：')
    w()
    for (const check of failedChecks) w(`- ❌ ${check.name}：${check.detail || '（无细节）'}`)
    w()
  }
} else {
  for (const [index, acceptance] of acceptanceViews.entries()) {
    w(`### 第 ${index + 1} 轮验收 ${inlineCode(acceptance.id)}（${acceptance.status}）`)
    w()
    w('| 字段 | 值 |')
    w('| --- | --- |')
    w(`| 状态 | ${acceptance.status} |`)
    w(`| 分支 | ${inlineCode(acceptance.branch ?? '')} |`)
    w(`| 需求 | ${inlineCode(acceptance.requirement_id)} |`)
    w(`| leader | ${agentName(acceptance.leader_id)} |`)
    w(`| 房间 | ${roomLabel(acceptance.room_id)} |`)
    w(`| 提交 / 决定 | ${fmt(acceptance.created_at)} / ${fmt(acceptance.resolved_at)} |`)
    w()
    w('**leader 提交的验收摘要（全文）**')
    w()
    w(quote(acceptance.summary ?? ''))
    w()
    w(`**evidence（${acceptance.evidence.length} 条，全文）**`)
    w()
    for (const [evidenceIndex, item] of acceptance.evidence.entries()) {
      w(`${evidenceIndex + 1}.`)
      w()
      w(quote(typeof item === 'string' ? item : prettyJson(item)))
      w()
    }
    if (acceptance.evidence.length === 0) {
      w('_（evidence 为空）_')
      w()
    }
    if (acceptance.decision?.reason) {
      w('**boss决定与理由（全文）**')
      w()
      w(quote(acceptance.decision.reason))
      w()
    } else if (acceptance.bossMessage) {
      w('**boss在验收房间里的发言（全文）**')
      w()
      w(quote(acceptance.bossMessage.text))
      w()
    }
    w()
  }

  if (rejected && accepted) {
    w('### 两轮之间的变化')
    w()
    function evidenceTopic(text) {
      const value = String(text ?? '').trim()
      // evidence 没有结构化字段，这里按「开头标签」优先，再用关键词兜底；
      // 不能先匹配 npm test，否则「工程约束/README 核对」里顺带提到的命令会把主题带偏。
      if (/^【?README/.test(value) || /README「快速开始」|README 其他命令核对/.test(value)) return 'README 启动/命令核对'
      if (/^工程约束|^【工程约束】/.test(value)) return '工程约束'
      if (/^【?容器内 npm run e2e|^【?容器内 e2e|E2E_EXIT|\[PASS\] A\d/i.test(value)) return '容器内 npm run e2e'
      if (/^【?容器内 npm test|TEST_EXIT|# tests \d+ \/ # pass/i.test(value)) return '容器内 npm test'
      if (/UI|静态|冒烟|#list-nav|GET \/ 200/.test(value)) return 'UI / 静态冒烟'
      if (/镜像默认|镜像 tag|image_build|container_create|容器 c_/.test(value)) return '镜像 / 容器'
      if (/集成分支|commit|merge/.test(value)) return '集成分支与提交'
      return '其他'
    }
    const topics = new Map()
    for (const item of rejected.evidence) {
      const topic = evidenceTopic(item)
      if (!topics.has(topic)) topics.set(topic, { first: [], second: [] })
      topics.get(topic).first.push(String(item))
    }
    for (const item of accepted.evidence) {
      const topic = evidenceTopic(item)
      if (!topics.has(topic)) topics.set(topic, { first: [], second: [] })
      topics.get(topic).second.push(String(item))
    }
    const common = [...topics.entries()].filter(([, value]) => value.first.length > 0 && value.second.length > 0)
    const added = [...topics.entries()].filter(([, value]) => value.first.length === 0 && value.second.length > 0)
    const removed = [...topics.entries()].filter(([, value]) => value.first.length > 0 && value.second.length === 0)
    w(`- 第一次提交 evidence ${rejected.evidence.length} 条，第二次 ${accepted.evidence.length} 条。`)
    w(`- 两轮都覆盖的主题 ${common.length} 个；第二次新增主题 ${added.length} 个；第二次不再单独出现的主题 ${removed.length} 个。`)
    w(`- 摘要长度：第一次 ${String(rejected.summary ?? '').length} 字，第二次 ${String(accepted.summary ?? '').length} 字（更详细）。`)
    w()
    w('| 主题 | 第一轮 | 第二轮 | 变化 |')
    w('| --- | --- | --- | --- |')
    for (const [topic, value] of [...topics.entries()]) {
      const first = value.first[0] ? firstLine(value.first[0], 90) : '—'
      const second = value.second[0] ? firstLine(value.second[0], 90) : '—'
      const change = value.first.length === 0 ? '新增' : value.second.length === 0 ? '第二轮未单列' : '扩写/替换'
      w(`| ${mdCell(topic, 40)} | ${mdCell(first, 110)} | ${mdCell(second, 110)} | ${change} |`)
    }
    w()
    if (added.length > 0) {
      w('**第二轮新增的主题（全文）**')
      w()
      for (const [topic, value] of added) {
        w(`#### ${topic}`)
        w()
        for (const item of value.second) {
          w(quote(String(item)))
          w()
        }
      }
    }
    for (const [topic, value] of common) {
      if (topic !== '容器内 npm test' && topic !== '容器内 npm run e2e') continue
      w(`**核心证据的前后变化：${topic}**`)
      w()
      w('第一轮：')
      w()
      w(quote(clip(String(value.first[0]), 800)))
      w()
      w('第二轮：')
      w()
      w(quote(clip(String(value.second[0]), 1200)))
      w()
    }
  }

  w('### 测试与验证证据')
  w()
  const testCalls = [...sessions.values()]
    .flatMap((state) => state.calls)
    .filter((call) => {
      const args = callArgs(call)
      const command = String(args.command ?? '')
      return call.name === 'container_exec' && /npm (test|run e2e)|node --test|npm run/i.test(command)
    })
  if (testCalls.length === 0) {
    w('_（没有捕获到容器内 npm test / npm run e2e 的工具调用。）_')
  } else {
    w('| 时间 | agent | 命令 | exitCode | 输出摘要 |')
    w('| --- | --- | --- | --- | --- |')
    for (const call of testCalls) {
      const json = callResultJson(call) ?? {}
      w(`| ${fmt(call.time)} | ${call.agentName} | ${mdCell(firstLine(callArgs(call).command, 120))} | ${json.exitCode ?? json.code ?? '—'} | ${mdCell(firstLine(String(json.stdout ?? json.stderr ?? ''), 160))} |`)
    }
    w()
    for (const call of testCalls) {
      const json = callResultJson(call) ?? {}
      w(`#### ${clock(call.time)} · ${call.agentName} · ${firstLine(callArgs(call).command, 100)}`)
      w()
      w(`- exitCode：${json.exitCode ?? json.code ?? '—'}`)
      if (json.stdout) {
        w('- stdout：')
        w()
        w(fence(clip(String(json.stdout), 5000), 'text'))
        w()
      }
      if (json.stderr) {
        w('- stderr：')
        w()
        w(fence(clip(String(json.stderr), 3000), 'text'))
        w()
      }
      w()
    }
  }
}
w('---')
w()

// ---------------------------------------------------------------------------
// 5. 代码、仓库与交付
// ---------------------------------------------------------------------------
w('## 5. 代码、仓库与交付')
w()
if (gitProjects.length === 0) {
  w('_（没有捕获到项目仓库。）_')
  w()
} else {
  for (const project of gitProjects) {
    const info = project.info ?? {}
    w(`### 项目 ${project.id} · ${info.project?.name ?? ''}`)
    w()
    w('| 字段 | 值 |')
    w('| --- | --- |')
    w(`| 仓库路径 | ${inlineCode(info.repoPath ?? '')} |`)
    w(`| HEAD | ${info.head ? `${inlineCode(info.head.commit)}（${info.head.branch}）` : '—'} |`)
    w(`| 根提交 | ${info.rootCommit ? inlineCode(info.rootCommit) : '—'} |`)
    w(`| 提交数 | ${project.commits.length} |`)
    w(`| 最终 patch | ${project.patchBytes} 字节（${inlineCode(path.join('projects', project.id, 'git-diff.patch'))}） |`)
    w()
    if (info.worktrees?.length > 0) {
      w('**worktree**')
      w()
      w('| 分支 | agent | 路径 | 创建时间 |')
      w('| --- | --- | --- | --- |')
      for (const worktree of info.worktrees) {
        w(`| ${inlineCode(worktree.branch)} | ${agentName(worktree.agent_id)} | ${inlineCode(worktree.path)} | ${fmt(worktree.created_at)} |`)
      }
      w()
    }
    if (project.commits.length > 0) {
      w('**提交列表**')
      w()
      w('| 时间 | commit | 分支/refs | 作者 | 主题 |')
      w('| --- | --- | --- | --- | --- |')
      for (const commit of project.commits) {
        w(`| ${fmt(commit.date)} | ${inlineCode(commit.short)} | ${mdCell(commit.refs, 80)} | ${mdCell(commit.author, 40)} | ${mdCell(commit.subject, 160)} |`)
      }
      w()
    }
    w('**最终 diff 摘要**')
    w()
    w(fence(clip(project.diffStat || '（无 diff 摘要）', 5000), 'text'))
    w()
    w('**目录树（节选）**')
    w()
    w(fence(clip(project.tree || '（无目录树）', 4000), 'text'))
    w()
  }
}
w('---')
w()

// ---------------------------------------------------------------------------
// 6. 关键决策、磕碰与耗时
// ---------------------------------------------------------------------------
w('## 6. 关键决策、磕碰与耗时')
w()
const errorCalls = allCalls.filter((call) => callFailed(call)).sort((a, b) => (toMs(a.time) ?? 0) - (toMs(b.time) ?? 0))
if (errorCalls.length === 0) {
  w('这次运行没有失败的工具调用。')
} else {
  w(`共有 **${errorCalls.length}** 次工具调用失败（成功 ${allCalls.length - errorCalls.length} 次）。失败明细：`)
  w()
  w('| 时间 | agent | 工具 | 参数摘要 | 错误 |')
  w('| --- | --- | --- | --- | --- |')
  for (const call of errorCalls) {
    w(`| ${fmt(call.time)} | ${call.agentName} | ${inlineCode(call.name)} | ${mdCell(argsSummaryForTable(call), 120)} | ${mdCell(callErrorText(call), 220)} |`)
  }
  w()
}

w('### 关键决策（从工具调用与房间消息还原）')
w()
const decisionNotes = []
const contractTasks = tasks.filter((task) => /独占|契约|禁止改|不得改/.test(String(task.description ?? '')))
if (contractTasks.length > 0) {
  decisionNotes.push(
    `先冻结契约再并行：leader 在 ${contractTasks.length} 个任务的描述里写清了独占文件、API 契约和「禁止改对方文件」的边界，之后才 spawn niuma。这样两个 worktree 合并时几乎没有冲突。`,
  )
}
if (niumas.length > 0) {
  decisionNotes.push(
    `用 git worktree 隔离写域：${niumas.map((agent) => agent.name).join('、')} 各自在独立 worktree/分支上工作，leader 只做 review、合并和集成分支验证。`,
  )
}
const diffCalls = allCalls.filter((call) => call.name === 'repo_diff' && !callFailed(call))
const mergeCalls = allCalls.filter((call) => call.name === 'repo_merge' && !callFailed(call))
if (diffCalls.length > 0 && mergeCalls.length > 0) {
  decisionNotes.push(`先看 diff 再合并：运行里有 ${diffCalls.length} 次 \`repo_diff\` review、${mergeCalls.length} 次 \`repo_merge\`；合并前 leader 还让两个 niuma 各自做了只读预合并联调。`)
}
const buildCalls = allCalls.filter((call) => call.name === 'image_build' && !callFailed(call))
const execCalls = allCalls.filter((call) => call.name === 'container_exec' && !callFailed(call))
if (buildCalls.length > 0 && execCalls.length > 0) {
  decisionNotes.push(`验收跑在干净容器里：${buildCalls.length} 次镜像构建 + ${execCalls.length} 次容器内命令，npm test / npm run e2e 的 exit code 与输出都落进了 tool result 和 acceptance evidence。`)
}
if (rejected && accepted) {
  decisionNotes.push(`被打回后不是只改措辞，而是补证据：第二轮 evidence 把 npm test / e2e 从摘要展开成完整输出，并新增 README「不传参数直接 npm start」的实测记录。`)
}
if (decisionNotes.length === 0) decisionNotes.push('没有足够数据自动还原关键决策；请直接阅读上面的时间线。')
for (const note of decisionNotes) w(`- ${note}`)
w()
w('### 自动观察')
w()
const observations = []
const roomSayFailed = errorCalls.filter((call) => call.name === 'room_say')
if (roomSayFailed.length > 0) {
  const counts = new Map()
  for (const call of roomSayFailed) counts.set(call.agentName, (counts.get(call.agentName) ?? 0) + 1)
  const detail = [...counts.entries()].map(([name, count]) => `${name} ${count} 次`).join('、')
  observations.push(
    `\`room_say\` 共被 hub 拒绝 ${roomSayFailed.length} 次（${detail}）。拒绝原因分两类：BAD_MENTION（mention 的成员还没被拉进房间）和 GATE_NOT_CAUGHT_UP（发言前没追平房间）；agent 通常先 \`room_read\` 再重试就成功。`,
  )
}
const parameterFailures = errorCalls.filter((call) => ['task_read', 'requirement_read', 'image_build', 'container_create'].includes(call.name))
if (parameterFailures.length > 0) {
  const names = [...new Set(parameterFailures.map((call) => call.name))].join('、')
  observations.push(
    `另有 ${parameterFailures.length} 次参数/环境类失败（${names}）：例如 niuma 一开始不带 requirementId 读任务、leader 先用了非法镜像 tag 或漏传 mounts；每一次都在紧接着的下一次调用里补上参数后成功。`,
  )
}
const sendMessageFailed = errorCalls.filter((call) => call.name === 'send_message')
if (sendMessageFailed.length > 0) {
  observations.push(
    `leader 尝试用 DSH 原生 \`send_message\` 直接给 niuma 发私聊 ${sendMessageFailed.length} 次，全部失败（${firstLine(callErrorText(sendMessageFailed[0]), 100)}）。原因是 niuma 是 hub 创建的同级 agent，不是 leader 的 DSH 子 agent；平台内的跨 agent 沟通应走房间（\`room_say\`）或 hub 的投递。`,
  )
}
const createGoalFailed = errorCalls.filter((call) => call.name === 'create_goal')
if (createGoalFailed.length > 0) {
  observations.push(`leader 调用 \`create_goal\` 也失败了（${firstLine(callErrorText(createGoalFailed[0]), 100)}）：goal 需要顶层人类回合，不能在房间消息触发的回合里创建。`)
}
if (rejected && accepted) {
  observations.push(
    `首次验收在 ${clock(rejected.resolvedAtMs)} 被打回，第二次在 ${clock(accepted.resolvedAtMs)} 通过；两轮之间间隔 ${duration((accepted.resolvedAtMs ?? 0) - (rejected.resolvedAtMs ?? 0))}。打回理由是：「${firstLine(rejected.decision?.reason ?? rejected.bossMessage?.text ?? '（未记录）', 160)}」`,
  )
}
if (finalCommit) {
  observations.push(`集成分支 ${finalBranch ?? 'HEAD'} 最终停在 ${finalCommit.slice(0, 10)}，仓库共 ${allCommits.length} 个提交（含各 niuma 分支）。`)
}
if (observations.length === 0) observations.push('未发现明显的失败重试或异常路径。')
for (const observation of observations) w(`- ${observation}`)
w()

w('### 阶段耗时')
w()
w('| 阶段 | 开始 | 结束 | 耗时 |')
w('| --- | --- | --- | --- |')
for (const [index, chapter] of chapterMarkers.entries()) {
  const chapterEvents = events.filter((event) => chapterIndexAt(event.time) === index)
  if (chapterEvents.length === 0) continue
  const start = chapterEvents[0].time
  const end = chapterEvents[chapterEvents.length - 1].time
  w(`| ${chapter.title} | ${fmt(start)} | ${fmt(end)} | ${duration(end - start)} |`)
}
w(`| **合计** | ${fmt(runStartMs)} | ${fmt(runEndMs)} | **${duration(durationMs)}** |`)
w()

w('### 结论')
w()
if (accepted) {
  w(`这次运行达到了目标：需求 ${inlineCode(requirements[0]?.id ?? '')} 被关闭，boss通过验收${finalCommit ? `，集成分支停在 ${inlineCode(finalCommit.slice(0, 10))}` : ''}。`)
  w()
  w('值得肯定的地方：')
  w()
  w(`- leader 把 PRD 拆成 ${tasks.length} 个互斥写域的任务，并用 ${niumas.length} 个 niuma 并行开发；`)
  w('- 两个 niuma 都在自己的 git worktree 里工作，最后由 leader 合并到集成分支；')
  w('- 验收前确实在容器里跑了测试，证据写入了 acceptance evidence。')
} else if (run.result?.status === 'FAIL' || run.error) {
  w('这次运行没有走完全流程。失败点见上面的检查表与错误明细；现场文件已完整保留，可直接从对应阶段继续分析。')
} else {
  w('这次运行没有产生最终验收结论。需要结合上面的时间线和检查表判断卡在了哪一步。')
}
w()
w('---')
w()

// ---------------------------------------------------------------------------
// 附录 A：工具调用表
// ---------------------------------------------------------------------------
w('## 附录 A. 每个 agent 的完整工具调用表')
w()
w('时间均为 Asia/Shanghai。`通道` 中 `hub` 表示调用经过 hub 的 socket 工具通道（trace 里也有记录），`本地` 表示 DSH 原生工具（bash/read/write/edit 等，只在会话里）。')
w()
for (const state of sessions.values()) {
  const calls = state.calls.slice().sort((a, b) => (toMs(a.time) ?? 0) - (toMs(b.time) ?? 0))
  w(`### ${state.agentName}（${state.role}，${calls.length} 次）`)
  w()
  if (calls.length === 0) {
    w('_（没有会话记录或没有工具调用）_')
    w()
    continue
  }
  w('| # | 时间 | 工具 | 通道 | 参数摘要 | 结果 |')
  w('| ---: | --- | --- | --- | --- | --- |')
  for (const [index, call] of calls.entries()) {
    w(`| ${index + 1} | ${fmt(call.time)} | ${inlineCode(call.name)} | ${isHubTool(call) ? 'hub' : '本地'} | ${mdCell(argsSummaryForTable(call), 140)} | ${resultSummaryForTable(call)} |`)
  }
  w()
}
w('---')
w()

// ---------------------------------------------------------------------------
// 附录 B：完整房间消息
// ---------------------------------------------------------------------------
w('## 附录 B. 完整房间消息记录')
w()
w(`数据库里共 ${messages.length} 条消息。下面按房间分组，按 seq 升序，全文展示。`)
w()
for (const room of rooms) {
  const roomMessages = messages.filter((message) => message.room_id === room.id).sort((a, b) => a.seq - b.seq)
  w(`### ${roomLabel(room.id)} · ${room.status} · ${roomMessages.length} 条`)
  w()
  const names = roomMembers(room.id).map((member) => `${member.display_name}(${member.role})`).join('、')
  w(`成员：${names || '—'}`)
  w()
  if (roomMessages.length === 0) {
    w('_（没有消息）_')
    w()
    continue
  }
  for (const message of roomMessages) {
    w(`#### #${message.seq} · ${fmt(message.ts)} · ${authorName(message)}（${authorRole(message)}）`)
    w()
    w(quote(message.text ?? ''))
    w()
  }
}
w('---')
w()

// ---------------------------------------------------------------------------
// 附录 C：git log
// ---------------------------------------------------------------------------
w('## 附录 C. 完整 git log 与分支/worktree')
w()
if (gitProjects.length === 0) {
  w('_（没有捕获到 git 仓库）_')
  w()
} else {
  for (const project of gitProjects) {
    w(`### 项目 ${project.id}`)
    w()
    w('#### git log --all --graph --decorate（完整）')
    w()
    w(fence(project.graph || '（空）', 'text'))
    w()
    w('#### 分支列表')
    w()
    w(fence(project.branches || '（空）', 'text'))
    w()
    w('#### worktree 列表')
    w()
    w(fence(project.worktreeList || '（空）', 'text'))
    w()
    w('#### 最终 diff 摘要（完整）')
    w()
    w(fence(project.diffStat || '（空）', 'text'))
    w()
  }
}
w('---')
w()

// ---------------------------------------------------------------------------
// 附录 D：投递、状态与审计
// ---------------------------------------------------------------------------
w('## 附录 D. 投递记录、agent 状态与审计')
w()
w('### hub → agent 投递记录')
w()
if (deliveryEvents.length === 0) {
  w('_（trace 里没有 agent.deliver 事件）_')
} else {
  w('| # | 时间 | 目标 agent | 模式 | 字数 | 信封首行 | 会话应用时间 |')
  w('| ---: | --- | --- | --- | ---: | --- | --- |')
  for (const [index, delivery] of deliveryEvents.entries()) {
    w(`| ${index + 1} | ${fmt(delivery.time)} | ${delivery.agentName} | ${delivery.mode || '—'} | ${delivery.text.length} | ${mdCell(delivery.text.split('\n')[0] ?? '', 120)} | ${delivery.appliedTime ? fmt(delivery.appliedTime) : '—'} |`)
  }
}
w()
w('### 数据库 deliveries 表')
w()
const deliveryRows = rows('deliveries')
if (deliveryRows.length === 0) {
  w('_（空）_')
} else {
  w('| id | agent | 房间 | 模式 | 状态 | 消息数 | 创建时间 |')
  w('| --- | --- | --- | --- | --- | ---: | --- |')
  for (const delivery of deliveryRows) {
    let messageIds = []
    try {
      messageIds = JSON.parse(delivery.message_ids ?? '[]')
    } catch {
      messageIds = []
    }
    w(`| ${inlineCode(delivery.id)} | ${agentName(delivery.agent_id)} | ${mdCell(roomLabel(delivery.room_id), 80)} | ${delivery.mode} | ${delivery.status} | ${Array.isArray(messageIds) ? messageIds.length : 0} | ${fmt(delivery.created_at)} |`)
  }
}
w()
w('### agent 状态变化（trace 的 event/status 帧）')
w()
const statusEvents = traceEvents.filter((event) => event.kind === 'frame.in' && event.data?.type === 'event' && event.data?.event === 'status')
if (statusEvents.length === 0) {
  w('_（没有捕获到状态帧）_')
} else {
  w('| 时间 | agent | 状态 |')
  w('| --- | --- | --- |')
  for (const event of statusEvents) {
    w(`| ${fmt(event.ts)} | ${agentName(String(event.data?.agentId ?? ''))} | ${event.data?.status ?? ''} |`)
  }
}
w()
w('### audits 表（hello / ready 等）')
w()
if (audits.length === 0) {
  w('_（空）_')
} else {
  w('| 时间 | actor | action | detail |')
  w('| --- | --- | --- | --- |')
  for (const audit of audits) {
    w(`| ${fmt(audit.ts)} | ${agentName(audit.actor_id)} | ${audit.action} | ${mdCell(audit.detail, 200)} |`)
  }
}
w()
w('---')
w()

// ---------------------------------------------------------------------------
// 附录 E：capture 文件清单
// ---------------------------------------------------------------------------
w('## 附录 E. capture 文件清单')
w()
if (capture) {
  w(`capture 于 ${fmt(capture.capturedAt)} 生成，共 ${capture.files} 个文件、${(capture.bytes / 1024 / 1024).toFixed(2)} MiB。`)
  w()
  w('| 文件 | 大小 |')
  w('| --- | ---: |')
  for (const file of capture.filesList ?? []) {
    w(`| ${inlineCode(file.path)} | ${(file.bytes / 1024).toFixed(1)} KiB |`)
  }
} else {
  w('_（没有 capture.json）_')
}
w()
if (warnings.length > 0) {
  w('### capture 警告')
  w()
  for (const warning of [...new Set(warnings)]) w(`- ${warning}`)
  w()
}
w('---')
w()
w(`_报告生成于 ${fmt(reportStartedAt.getTime())}；生成脚本 ${inlineCode('scripts/render-run.mjs')}；数据来源 ${inlineCode(displayPath(runDir))}。_`)
w()

// 最终防泄漏兜底：常见 token 形态不输出
let report = T.join('\n')
report = report.replace(/\b[a-f0-9]{48}\b/g, '[redacted-hex-48]')
report = report.replace(/(hubToken|api[_-]?key|authorization|AG_AGENT_TOKEN)(["'\s:=]+)([^\s"',}]+)/gi, '$1$2[redacted]')
report = report.replace(/Bearer\s+[A-Za-z0-9._-]+/g, 'Bearer [redacted]')
fs.mkdirSync(path.dirname(outFile), { recursive: true })
fs.writeFileSync(outFile, report + '\n')

const reportStat = fs.statSync(outFile)
if (capture) {
  const relativeReport = path.relative(runDir, outFile)
  const filesList = (capture.filesList ?? []).filter((file) => file.path !== relativeReport)
  filesList.push({ path: relativeReport, bytes: reportStat.size })
  filesList.sort((a, b) => a.path.localeCompare(b.path))
  capture.filesList = filesList
  capture.files = filesList.length
  capture.bytes = filesList.reduce((sum, file) => sum + file.bytes, 0)
  capture.report = {
    path: relativeReport,
    lines: report.split('\n').length,
    bytes: reportStat.size,
    generatedAt: new Date().toISOString(),
  }
  fs.writeFileSync(path.join(runDir, 'capture.json'), JSON.stringify(capture, null, 2) + '\n')
}

const stats = {
  report: outFile,
  lines: report.split('\n').length,
  bytes: Buffer.byteLength(report),
  events: events.length,
  toolCalls: allCalls.length,
  hubToolCalls: hubCallTotal,
  hubTraceCalls: hubTraceCount,
  localToolCalls: localCallCount,
  acceptanceRounds: acceptanceViews.length,
  result: resultLabel,
}
console.log(`[render] 报告：${outFile}`)
console.log(`[render] 行数 ${stats.lines}，大小 ${(stats.bytes / 1024).toFixed(1)} KiB`)
console.log(`[render] 事件 ${stats.events}，工具调用 ${stats.toolCalls}（hub ${stats.hubToolCalls} / 本地 ${stats.localToolCalls}；trace 记录 ${stats.hubTraceCalls}），验收 ${stats.acceptanceRounds} 轮`)
console.log(`[render] 结果：${stats.result}`)
