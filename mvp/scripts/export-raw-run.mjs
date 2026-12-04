// 把一次 capture 的原始文件整理成 raw/：逐字节保留 + 一条按时间合并的原始事件流。
// 不生成任何总结；只做搬运、解压（已在 capture 完成）与按原始 payload 合并排序。
import fs from 'node:fs'
import path from 'node:path'

const runDir = path.resolve(process.argv[2] ?? 'runs/m7-20261125-2200')
const out = path.join(runDir, 'raw')
fs.rmSync(out, { recursive: true, force: true })
fs.mkdirSync(out, { recursive: true })

function copy(from, to) {
  fs.mkdirSync(path.dirname(to), { recursive: true })
  fs.copyFileSync(from, to)
}

// 1) hub trace 原文件
const tracePath = path.join(runDir, 'trace.jsonl')
copy(tracePath, path.join(out, 'hub-trace.jsonl'))

// 2) agent 原始文件：session（模型对话原文）、plugin 日志、host 日志
const agentsDir = path.join(runDir, 'agents')
const agentNames = fs.existsSync(agentsDir)
  ? fs.readdirSync(agentsDir, { withFileTypes: true }).filter((d) => d.isDirectory()).map((d) => d.name)
  : []
for (const name of agentNames) {
  const base = path.join(agentsDir, name)
  const safe = name.replace(/[^\w\u4e00-\u9fa5-]+/g, '_')
  const sessions = fs.existsSync(path.join(base, 'sessions'))
    ? fs.readdirSync(path.join(base, 'sessions')).filter((f) => f.endsWith('.jsonl')).sort()
    : []
  for (const [index, file] of sessions.entries()) {
    copy(path.join(base, 'sessions', file), path.join(out, 'agents', `${safe}-session-${index + 1}.jsonl`))
  }
  for (const [src, dst] of [
    ['plugin.jsonl', 'plugin.jsonl'],
    ['host.log', 'host.log'],
    ['AGENTS.md', 'AGENTS.md'],
    ['config.json', 'config.json'],
  ]) {
    if (fs.existsSync(path.join(base, src))) copy(path.join(base, src), path.join(out, 'agents', `${safe}-${dst}`))
  }
}

// 3) 数据库逐表原始 JSON
const dbDir = path.join(runDir, 'db-tables')
if (fs.existsSync(dbDir)) {
  for (const file of fs.readdirSync(dbDir)) copy(path.join(dbDir, file), path.join(out, 'db', file))
}

// 4) git 原始输出
for (const project of fs.existsSync(path.join(runDir, 'projects')) ? fs.readdirSync(path.join(runDir, 'projects')) : []) {
  const base = path.join(runDir, 'projects', project)
  for (const file of fs.existsSync(base) ? fs.readdirSync(base) : []) {
    if (file.startsWith('git-')) copy(path.join(base, file), path.join(out, 'git', project, file))
  }
}

// 4.5) docker 快照
const dockerDir = path.join(runDir, 'docker')
if (fs.existsSync(dockerDir)) {
  for (const file of fs.readdirSync(dockerDir)) copy(path.join(dockerDir, file), path.join(out, 'docker', file))
}

// 5) hub 控制台日志
if (fs.existsSync(path.join(runDir, 'logs', 'hub.console.log'))) {
  copy(path.join(runDir, 'logs', 'hub.console.log'), path.join(out, 'hub-console.log'))
}

// 6) 合并一条按时间排序的原始事件流：每行 = { source, ts, raw }，raw 是原文件里的原始对象
const events = []
function pushLine(source, ts, raw) {
  if (typeof ts !== 'number' || !Number.isFinite(ts)) return false
  events.push({ source, ts, raw })
  return true
}
for (const line of fs.readFileSync(tracePath, 'utf8').split('\n')) {
  if (!line.trim()) continue
  try {
    const raw = JSON.parse(line)
    pushLine('hub.trace', raw.ts, raw)
  } catch {}
}
for (const file of fs.readdirSync(path.join(out, 'agents')).filter((f) => f.includes('-session-'))) {
  const full = path.join(out, 'agents', file)
  const safeName = file.replace(/-session-\d+\.jsonl$/, '')
  let carry = 0
  for (const line of fs.readFileSync(full, 'utf8').split('\n')) {
    if (!line.trim()) continue
    try {
      const raw = JSON.parse(line)
      const ts = typeof raw.time === 'number' ? raw.time : typeof raw.createdAt === 'number' ? raw.createdAt : carry
      carry = ts || carry
      pushLine(`agent.${safeName}.session`, ts, raw)
    } catch {}
  }
}
for (const file of fs.readdirSync(path.join(out, 'agents')).filter((f) => f.endsWith('-plugin.jsonl'))) {
  const safeName = file.replace(/-plugin\.jsonl$/, '')
  for (const line of fs.readFileSync(path.join(out, 'agents', file), 'utf8').split('\n')) {
    if (!line.trim()) continue
    try {
      const raw = JSON.parse(line)
      pushLine(`agent.${safeName}.plugin`, raw.ts, raw)
    } catch {}
  }
}
events.sort((a, b) => a.ts - b.ts)
const mergedPath = path.join(out, 'events-by-time.jsonl')
fs.writeFileSync(mergedPath, events.map((event) => JSON.stringify(event)).join('\n') + '\n')

// 7) 清单：只列文件与行数，不做总结
const lines = []
function walk(dir, rel = '') {
  for (const item of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const full = path.join(dir, item.name)
    const relPath = rel ? `${rel}/${item.name}` : item.name
    if (item.isDirectory()) walk(full, relPath)
    else {
      const size = fs.statSync(full).size
      const count = /\.(jsonl|log|txt|md)$/.test(item.name) ? fs.readFileSync(full, 'utf8').split('\n').filter(Boolean).length : ''
      lines.push(`${relPath}\t${size}B${count ? `\t${count}行` : ''}`)
    }
  }
}
walk(out)
fs.writeFileSync(path.join(out, 'MANIFEST.txt'), lines.join('\n') + '\n')
console.log(`raw 输出：${out}`)
console.log(`合并事件：${events.length} 条 -> ${mergedPath}`)
console.log(`agent：${agentNames.join(', ')}`)
