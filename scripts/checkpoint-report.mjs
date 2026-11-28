// 运行中检查点报告：不停 hub，直接从 hub.db + trace 生成一份当前状态摘要。
// 用法：node scripts/checkpoint-report.mjs --home ~/.ag-runs/<run> [--out runs/checkpoints/xxx.md]
import fs from 'node:fs'
import path from 'node:path'
import { DatabaseSync } from 'node:sqlite'

const args = process.argv.slice(2)
function argValue(name, fallback = '') {
  const index = args.indexOf(name)
  return index >= 0 ? args[index + 1] ?? fallback : fallback
}
let home = argValue('--home')
if (!home) {
  const root = path.join(process.env.HOME ?? '', '.ag-runs')
  const dirs = fs.existsSync(root)
    ? fs.readdirSync(root, { withFileTypes: true }).filter((entry) => entry.isDirectory()).map((entry) => path.join(root, entry.name))
    : []
  dirs.sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs)
  home = dirs[0] ?? ''
}
if (!home || !fs.existsSync(path.join(home, 'hub.db'))) {
  console.error('找不到 hub.db，请用 --home 指定运行目录')
  process.exit(1)
}
const stamp = new Date().toISOString().replace(/[-:]/g, '').replace(/\..+/, '').replace('T', '-')
const out = argValue('--out') || path.join('runs', 'checkpoints', `${path.basename(home)}-${stamp}.md`)
fs.mkdirSync(path.dirname(out), { recursive: true })

const db = new DatabaseSync(path.join(home, 'hub.db'))
const all = (sql, ...params) => db.prepare(sql).all(...params)
const now = new Date()

const requirements = all('SELECT id, title, status, created_at FROM requirements ORDER BY rowid')
const tasks = all('SELECT id, title, status, assignee_agent_id FROM tasks ORDER BY rowid')
const acceptances = all('SELECT id, requirement_id, status, created_at FROM acceptances ORDER BY rowid')
const agents = all('SELECT id, name, role, status FROM agents ORDER BY rowid')
const rooms = all('SELECT id, kind, title FROM rooms')
const members = all('SELECT id, room_id, role, display_name, agent_id FROM members')
const todos = all('SELECT kind, status, title FROM todos ORDER BY rowid')
const bossMemories = all('SELECT category, text FROM boss_memories ORDER BY rowid')

const roomsById = new Map(rooms.map((room) => [room.id, room]))
const membersById = new Map(members.map((member) => [member.id, member]))
const recentMessages = all('SELECT room_id, author_id, text, ts AS created_at FROM messages ORDER BY rowid DESC LIMIT 30')
const direct = recentMessages.filter((message) => roomsById.get(message.room_id)?.kind === 'direct').slice(0, 8).reverse()
const work = recentMessages.filter((message) => roomsById.get(message.room_id)?.kind === 'work').slice(0, 10).reverse()

const failures = new Map()
const traceFile = path.join(home, 'trace.jsonl')
if (fs.existsSync(traceFile)) {
  for (const line of fs.readFileSync(traceFile, 'utf8').split('\n')) {
    if (!line.trim()) continue
    let event
    try { event = JSON.parse(line) } catch { continue }
    if (event.kind === 'tool.result' && event.data?.ok === false) {
      const tool = String(event.data?.tool ?? 'unknown')
      failures.set(tool, (failures.get(tool) ?? 0) + 1)
    }
  }
}

const lines = []
lines.push(`# 运行检查点：${path.basename(home)}`)
lines.push('')
lines.push(`- 生成时间：${now.toISOString()}`)
lines.push(`- 需求：${requirements.filter((item) => item.status === 'closed').length}/${requirements.length} 关闭`)
lines.push('')
lines.push('## 需求')
for (const requirement of requirements) {
  const related = acceptances.filter((item) => item.requirement_id === requirement.id)
  const acc = related.map((item) => item.status).join(', ') || '无'
  lines.push(`- ${requirement.title}：${requirement.status}（验收：${acc}）`)
}
lines.push('')
lines.push('## 任务')
for (const task of tasks) {
  lines.push(`- [${task.status}] ${task.title}`)
}
lines.push('')
lines.push('## 进行中的验收')
for (const acceptance of acceptances.filter((item) => item.status === 'submitted')) {
  lines.push(`- ${acceptance.requirement_id}：submitted（等待裁决）`)
}
lines.push('')
lines.push('## agent')
for (const agent of agents) lines.push(`- ${agent.name}（${agent.role}）：${agent.status}`)
lines.push('')
lines.push('## 待办')
for (const todo of todos) lines.push(`- [${todo.status}] ${todo.kind} / ${(todo.title ?? '').slice(0, 60)}`)
lines.push('')
lines.push('## boss 直聊最近消息')
for (const message of direct) {
  const author = membersById.get(message.author_id)
  lines.push(`- ${message.created_at} ${author?.display_name ?? message.author_id}: ${String(message.text ?? '').slice(0, 260)}`)
}
lines.push('')
lines.push('## 办公室最近消息')
for (const message of work) {
  const author = membersById.get(message.author_id)
  lines.push(`- ${message.created_at} ${author?.display_name ?? message.author_id}: ${String(message.text ?? '').slice(0, 220)}`)
}
lines.push('')
lines.push('## 工具失败')
for (const [tool, count] of failures) lines.push(`- ${tool}: ${count}`)
lines.push('')
lines.push('## boss memory')
for (const memory of bossMemories) lines.push(`- ${memory.category}: ${String(memory.text ?? '').slice(0, 120)}`)

fs.writeFileSync(out, lines.join('\n'))
console.log(out)
