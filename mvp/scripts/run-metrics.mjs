// 运行指标：读取一份已 capture 的运行记录，输出耗时、完成度、交互、工具失败、空档等指标。
// 用法：node scripts/run-metrics.mjs runs/<run-id> [--json] [--out <path>]
import fs from 'node:fs'
import path from 'node:path'

const args = process.argv.slice(2)
const runDir = args.find((arg) => !arg.startsWith('--'))
if (!runDir) {
  console.error('用法：node scripts/run-metrics.mjs runs/<run-id> [--json] [--out <path>]')
  process.exit(1)
}
const asJson = args.includes('--json')
const outIndex = args.indexOf('--out')
const outPath = outIndex >= 0 ? args[outIndex + 1] : null

function readJson(file) {
  try { return JSON.parse(fs.readFileSync(file, 'utf8')) } catch { return null }
}
function table(name) {
  return readJson(path.join(runDir, 'db-tables', `${name}.json`)) ?? []
}
function iso(msOrStr) {
  if (!msOrStr) return null
  const date = typeof msOrStr === 'number' ? new Date(msOrStr) : new Date(String(msOrStr))
  return Number.isNaN(date.getTime()) ? null : date.toISOString()
}
function fmtMinutes(ms) {
  return Math.round(ms / 60000)
}
function fmtClock(isoText) {
  const date = new Date(isoText)
  if (Number.isNaN(date.getTime())) return isoText
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

const run = readJson(path.join(runDir, 'run.json')) ?? {}
const requirements = table('requirements')
const acceptances = table('acceptances')
const tasks = table('tasks')
const agents = table('agents')
const members = table('members')
const messages = table('messages')
const rooms = table('rooms')
const threads = table('threads')
const bossMemories = table('boss_memories')

const roomsById = new Map(rooms.map((room) => [room.id, room]))
const membersById = new Map(members.map((member) => [member.id, member]))
const leaderIds = new Set(agents.filter((agent) => agent.role === 'leader').map((agent) => agent.id))
const leaderMemberIds = new Set(members.filter((member) => leaderIds.has(member.agent_id)).map((member) => member.id))
const directMessages = messages.filter((message) => roomsById.get(message.room_id)?.kind === 'direct')
const leaderMessages = directMessages.filter((message) => leaderMemberIds.has(message.author_id) && message.text)
const bossMessages = directMessages.filter((message) => membersById.get(message.author_id)?.role === 'boss' && message.text)

const toolCalls = new Map()
const toolFailures = new Map()
for (const line of fs.readFileSync(path.join(runDir, 'raw', 'hub-trace.jsonl'), 'utf8').split('\n')) {
  if (!line.trim()) continue
  let event
  try { event = JSON.parse(line) } catch { continue }
  if (event.kind === 'tool.call') {
    const tool = String(event.data?.tool ?? 'unknown')
    toolCalls.set(tool, (toolCalls.get(tool) ?? 0) + 1)
  }
  if (event.kind === 'tool.result' && event.data?.ok === false) {
    const tool = String(event.data?.tool ?? 'unknown')
    toolFailures.set(tool, (toolFailures.get(tool) ?? 0) + 1)
  }
}
function topEntries(map, limit = 8) {
  return [...map.entries()].sort((a, b) => b[1] - a[1]).slice(0, limit)
}

// 空档：hub trace 中相邻事件间隔 > 5 分钟
const eventTimes = []
for (const line of fs.readFileSync(path.join(runDir, 'raw', 'hub-trace.jsonl'), 'utf8').split('\n')) {
  if (!line.trim()) continue
  try { eventTimes.push(JSON.parse(line).ts) } catch { /* ignore */ }
}
eventTimes.sort((a, b) => a - b)
const gaps = []
for (let index = 1; index < eventTimes.length; index += 1) {
  const delta = eventTimes[index] - eventTimes[index - 1]
  if (delta > 5 * 60_000) gaps.push({ from: iso(eventTimes[index - 1]), to: iso(eventTimes[index]), minutes: fmtMinutes(delta) })
}
const gapTotal = gaps.reduce((sum, gap) => sum + gap.minutes, 0)

let kbFiles = 0
const kbRoot = path.join(runDir, 'knowledge')
const walkKb = (dir) => {
  let entries = []
  try { entries = fs.readdirSync(dir, { withFileTypes: true }) } catch { return }
  for (const entry of entries) {
    if (entry.isDirectory()) walkKb(path.join(dir, entry.name))
    else if (entry.name.endsWith('.md')) kbFiles += 1
  }
}
walkKb(kbRoot)

const startedAt = iso(run.startedAt)
const endedAt = iso(run.endedAt)
const durationMs = run.durationMs ?? (startedAt && endedAt ? new Date(endedAt) - new Date(startedAt) : 0)
const decided = acceptances.filter((item) => item.status === 'accepted' || item.status === 'rejected')
const rejected = acceptances.filter((item) => item.status === 'rejected')
const directionChanges = toolCalls.get('requirement_update') ?? 0

const metrics = {
  runId: path.basename(runDir),
  startedAt,
  endedAt,
  durationMinutes: fmtMinutes(durationMs),
  requirements: {
    total: requirements.length,
    closed: requirements.filter((item) => item.status === 'closed').length,
    details: requirements.map((requirement) => {
      const related = acceptances.filter((item) => item.requirement_id === requirement.id)
      return {
        id: requirement.id,
        title: requirement.title,
        status: requirement.status,
        createdAt: requirement.created_at,
        acceptances: related.map((item) => ({ status: item.status, createdAt: item.created_at })),
      }
    }),
  },
  acceptances: { submitted: acceptances.length, rejected: rejected.length, accepted: acceptances.filter((item) => item.status === 'accepted').length },
  tasks: {
    total: tasks.length,
    done: tasks.filter((item) => item.status === 'done').length,
    notDone: tasks.filter((item) => item.status !== 'done').map((item) => item.title),
  },
  agents: { total: agents.length, leader: agents.filter((item) => item.role === 'leader').length, niuma: agents.filter((item) => item.role === 'niuma').length },
  rooms: { direct: rooms.filter((room) => room.kind === 'direct').length, work: rooms.filter((room) => room.kind === 'work').length, acceptance: rooms.filter((room) => room.kind === 'acceptance').length, threads: threads.length },
  conversation: {
    bossMessages: bossMessages.length,
    leaderMessages: leaderMessages.length,
    leaderAvgChars: leaderMessages.length ? Math.round(leaderMessages.reduce((sum, message) => sum + message.text.length, 0) / leaderMessages.length) : 0,
  },
  directionChanges,
  tools: { calls: [...toolCalls.values()].reduce((sum, count) => sum + count, 0), topCalls: topEntries(toolCalls), failures: [...toolFailures.values()].reduce((sum, count) => sum + count, 0), topFailures: topEntries(toolFailures) },
  gaps: { count: gaps.length, totalMinutes: gapTotal, longest: gaps.sort((a, b) => b.minutes - a.minutes).slice(0, 5) },
  knowledge: { kbFiles, bossMemories: bossMemories.length },
}

if (asJson) {
  const text = JSON.stringify(metrics, null, 2)
  if (outPath) fs.writeFileSync(outPath, text)
  console.log(text)
  process.exit(0)
}

const lines = []
lines.push(`# 运行指标：${metrics.runId}`)
lines.push('')
lines.push(`- 时间：${startedAt ? fmtClock(startedAt) : '?'} → ${endedAt ? fmtClock(endedAt) : '?'}（${metrics.durationMinutes} 分钟）`)
lines.push(`- 需求：${metrics.requirements.closed}/${metrics.requirements.total} 关闭；验收 ${metrics.acceptances.submitted} 次（打回 ${metrics.acceptances.rejected}）`)
lines.push(`- 任务：${metrics.tasks.done}/${metrics.tasks.total} 完成；agent：${metrics.agents.total}（leader ${metrics.agents.leader} / niuma ${metrics.agents.niuma}）`)
lines.push(`- 方向变更：${directionChanges} 次 requirement_update；线程：${metrics.rooms.threads}`)
lines.push(`- boss 直聊：${metrics.conversation.bossMessages} 条；leader 直聊：${metrics.conversation.leaderMessages} 条，平均 ${metrics.conversation.leaderAvgChars} 字`)
lines.push(`- 工具：${metrics.tools.calls} 次调用，${metrics.tools.failures} 次失败；空档 >5min：${metrics.gaps.count} 段共 ${metrics.gaps.totalMinutes} 分钟`)
lines.push(`- 知识库：${kbFiles} 个文件；boss memory：${bossMemories.length} 条`)
lines.push('')
lines.push('## 需求生命周期')
for (const item of metrics.requirements.details) {
  const acc = item.acceptances.map((entry) => `${entry.status}@${fmtClock(entry.createdAt)}`).join(', ') || '无'
  lines.push(`- ${item.title}：${item.status}（${acc}）`)
}
lines.push('')
lines.push('## 工具失败 Top')
for (const [tool, count] of metrics.tools.topFailures) lines.push(`- ${tool}: ${count}`)
lines.push('')
lines.push('## 最长空档')
for (const gap of metrics.gaps.longest) lines.push(`- ${fmtClock(gap.from)} → ${fmtClock(gap.to)}：${gap.minutes} 分钟`)
lines.push('')
lines.push('## 未完成任务')
for (const title of metrics.tasks.notDone) lines.push(`- ${title}`)

const markdown = lines.join('\n')
if (outPath) fs.writeFileSync(outPath, markdown)
console.log(markdown)
