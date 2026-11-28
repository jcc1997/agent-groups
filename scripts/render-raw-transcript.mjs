// 按时间顺序渲染一次运行的全部原始事件，不做总结。
// 原始来源：hub trace、每个 agent 的 DSH 会话原文与插件日志、DB 快照、git、知识库。
import fs from 'node:fs'
import path from 'node:path'

const runDir = path.resolve(process.argv[2] ?? 'runs/m7-20261125-2200')
const rawDir = path.join(runDir, 'raw')
const outFile = path.join(runDir, 'transcript.txt')

const tz = (ms) => new Date(ms + 8 * 3600 * 1000).toISOString().slice(11, 19)
const truncate = (text, max) => (String(text).length <= max ? String(text) : `${String(text).slice(0, max)}\n…（截断，原文 ${String(text).length} 字）`)
const quote = (text) => String(text).split('\n').map((line) => `> ${line}`).join('\n')
const block = (text, lang = 'json') => '```' + lang + '\n' + String(text) + '\n```'
const readJson = (file) => JSON.parse(fs.readFileSync(file, 'utf8'))
const readJsonl = (file) => fs.readFileSync(file, 'utf8').split('\n').filter(Boolean).map((line) => JSON.parse(line))

const run = fs.existsSync(path.join(runDir, 'run.json')) ? readJson(path.join(runDir, 'run.json')) : {}
const db = (name) => (fs.existsSync(path.join(rawDir, 'db', `${name}.json`)) ? readJson(path.join(rawDir, 'db', `${name}.json`)) : [])
const agents = db('agents')
const members = db('members')
const rooms = db('rooms')
const agentName = (id) => agents.find((a) => a.id === id)?.name ?? id
const memberName = (id) => members.find((m) => m.id === id)?.display_name ?? id
const roomKind = (id) => rooms.find((r) => r.id === id)?.kind ?? ''

function digestTool(tool, rawArgs) {
  let args = {}
  try { args = JSON.parse(rawArgs || '{}') } catch {}
  const short = (value, max = 160) => {
    const text = typeof value === 'string' ? value : JSON.stringify(value)
    if (!text) return ''
    return text.length > max ? text.slice(0, max) + '…' : text
  }
  switch (tool) {
    case 'bash': return `$ ${short(args.command, 200)}`
    case 'read': return `读 ${short(args.path ?? args.file_path, 120)}${args.offset ? `（offset ${args.offset}）` : ''}`
    case 'write': return `写 ${short(args.path ?? args.file_path, 120)}`
    case 'edit': return `改 ${short(args.path ?? args.file_path, 120)}`
    case 'glob': return `找文件 ${short(args.pattern, 80)}`
    case 'grep': return `搜索 ${short(args.pattern, 80)}`
    case 'todo_write': return `更新内部 todo（${Array.isArray(args.todos) ? args.todos.length : '?'} 项）`
    case 'room_say': return `在房间 ${short(args.roomId, 24)} 发言：「${short(args.text, 220)}」`
    case 'thread_say': return `在线程 ${short(args.rootMessageId, 24)} 发言：「${short(args.text, 220)}」`
    case 'room_read': return `读房间 ${short(args.roomId, 20)}`
    case 'room_enter': return `进入房间 ${short(args.roomId, 20)}`
    case 'whoami': return '确认自己的身份与所在房间'
    case 'requirement_create': return `建需求「${short(args.title, 60)}」`
    case 'requirement_read': return `读需求 ${short(args.id, 20)}`
    case 'task_create': return `建任务「${short(args.title, 60)}」`
    case 'task_read': return `读需求 ${short(args.requirementId, 20)} 的任务`
    case 'task_status': return `把任务 ${short(args.id, 20)} 置为 ${short(args.status, 20)}`
    case 'task_note': return `给任务 ${short(args.id, 20)} 写备注`
    case 'task_assign': return `把任务 ${short(args.taskId, 20)} 指派给 ${short(args.agentId ?? '（取消）', 24)}`
    case 'worker_spawn': return `建下属「${short(args.name, 40)}」${args.taskId ? ` 并派任务 ${short(args.taskId, 20)}` : ''}`
    case 'worker_list': return '看自己的下属'
    case 'worker_stop': return `停下属 ${short(args.agentId, 20)}`
    case 'acceptance_submit': return `提交验收：${short(args.summary, 100)}（分支 ${short(args.branch, 40)}）`
    case 'meeting_request': return `发起会议「${short(args.title, 40)}」`
    case 'meeting_close': return '收会议'
    case 'notice_to_boss': return `给boss发知会「${short(args.title, 60)}」`
    case 'approval_request': return `发起审批「${short(args.kind, 40)}」`
    case 'approval_decide': return `审批 ${short(args.approvalId, 20)} → ${short(args.decision, 12)}`
    case 'memory_capture': return `写记忆（${short(args.kind, 20)} / ${short(args.scope, 30)}）`
    case 'kb_index': case 'kb_search': case 'kb_context': return `${tool}（${short(args.projectId ?? args.query, 40)}）`
    case 'kb_read': return `读知识 ${short(args.id, 30)}`
    case 'image_build': return `构建镜像 ${short(args.tag, 40)}`
    case 'image_list': return '列镜像'
    case 'container_create': return `起容器（${short(args.mode, 10)}）`
    case 'container_exec': return `容器内执行：${short(args.command, 120)}`
    case 'container_logs': return `看容器 ${short(args.containerId, 20)} 日志`
    case 'container_list': return '列容器'
    case 'container_start': case 'container_stop': case 'container_remove': return `${tool}（${short(args.containerId, 20)}）`
    case 'repo_tree': return `看仓库目录 ${short(args.path ?? '.', 60)}`
    case 'repo_read': return `读代码 ${short(args.path, 100)}`
    case 'repo_search': return `搜代码 ${short(args.query, 60)}`
    case 'repo_diff': return `看 diff ${short(args.base, 20)}..${short(args.head, 20)}`
    case 'repo_log': return '看提交历史'
    case 'repo_merge': return `合并 ${short(args.from, 30)} → ${short(args.into, 20)}`
    case 'job_output': return `读后台任务输出 ${short(args.job_id, 24)}`
    default:
      try { return `${tool} ${short(JSON.stringify(args), 120)}` } catch { return tool }
  }
}

function summarizeResult(tool, text, isError) {
  const trimmed = text.trim()
  if (tool === 'bash') {
    const exit = trimmed.match(/\[exit code:\s*(-?\d+)\]/)
    if (exit) return `→ 退出码 ${exit[1]}`
    const stats = trimmed.match(/pass\s+(\d+)[\s\S]*?fail\s+(\d+)/i)
    if (stats) return `→ 测试 ${stats[1]} 通过 / ${stats[2]} 失败`
    return isError ? '→ 失败' : '→ 完成'
  }
  if (isError) return `→ 失败：${truncate(trimmed.split('\n')[0] ?? '', 140)}`
  try {
    const parsed = JSON.parse(trimmed)
    if (parsed && parsed.ok === false) return `→ 失败：${parsed.error?.code ?? 'ERROR'} ${parsed.error?.message ?? ''}`.trim()
    if (parsed && parsed.ok === true) return '→ 成功'
    return '→ 完成'
  } catch {
    const first = trimmed.split('\n').find(Boolean) ?? ''
    return `→ ${truncate(first, 120)}`
  }
}
function shortJson(value) {
  const text = JSON.stringify(value)
  return truncate(text.length > 160 ? text.slice(0, 160) + '…' : text, 160)
}

const events = []
const push = (ts, render) => {
  if (!Number.isFinite(ts)) return
  events.push({ ts, render })
}

// ---- hub trace -------------------------------------------------------------
const trace = fs.existsSync(path.join(rawDir, 'hub-trace.jsonl')) ? readJsonl(path.join(rawDir, 'hub-trace.jsonl')) : []
for (const item of trace) {
  const { ts, kind, data } = item
  if (kind === 'hub.start') push(ts, () => `### \`${tz(ts)}\` hub 启动（端口 ${data.port}，数据目录 \`${data.home}\`）`)
  if (kind === 'agent.deliver') {
    push(ts, () => `### \`${tz(ts)}\` hub → ${agentName(data.agentId)} 投递（${data.mode}）\n\n${quote(data.text)}`)
  }
  if (kind === 'agent.deliver_result') {
    push(ts, () => `**投递结果（${agentName(data.agentId)}）**：ok=${data.ok}${data.applied ? ` applied=${data.applied}` : ''}`)
  }
}

// ---- agent 插件日志（启动/退出） ------------------------------------------
const agentFiles = fs.existsSync(path.join(rawDir, 'agents')) ? fs.readdirSync(path.join(rawDir, 'agents')) : []
const sessionNames = agentFiles.filter((f) => f.endsWith('-session-1.jsonl')).map((f) => f.replace(/-session-1\.jsonl$/, ''))
for (const name of sessionNames) {
  const pluginFile = path.join(rawDir, 'agents', `${name}-plugin.jsonl`)
  if (!fs.existsSync(pluginFile)) continue
  for (const log of readJsonl(pluginFile)) {
    if (!['plugin/starting', 'hub/connected', 'hub/hello-ok', 'agent/created', 'hub/ready-ok', 'plugin/disposing', 'agent/disposed', 'plugin/disposed'].includes(log.kind)) continue
    push(log.ts, () => `### \`${tz(log.ts)}\` ${name} 插件事件：${log.kind}${log.sessionId ? `（session=${log.sessionId}）` : ''}${log.role ? ` role=${log.role}` : ''}`)
  }
}

// ---- agent 会话原文 --------------------------------------------------------
const sessionData = new Map()
for (const name of sessionNames) {
  const records = readJsonl(path.join(rawDir, 'agents', `${name}-session-1.jsonl`))
  sessionData.set(name, records)
  const agent = agents.find((a) => a.name === name)
  const header = records.find((r) => r.type === 'request/header')
  const tools = (header?.data.header?.tools ?? []).map((t) => t.name)
  const modelConfig = header?.data.header?.config ?? {}
  const agentsMdFile = path.join(rawDir, 'agents', `${name}-AGENTS.md`)
  const agentsMd = fs.existsSync(agentsMdFile) ? fs.readFileSync(agentsMdFile, 'utf8') : ''
  const systemRecord = records.find((r) => r.type === 'system/message')
  const systemText = systemRecord ? (systemRecord.data.message?.content ?? []).map((c) => c.text ?? '').join('\n') : ''
  let startupPrinted = false
  let turn = 0

  for (const record of records) {
    const { time, type, data } = record
    if (type === 'permission/preset' || type === 'sandbox/mode' || type === 'approval/policy') continue
    if (type === 'system/message' && !startupPrinted && systemRecord) {
      startupPrinted = true
      const perms = records.filter((r) => ['permission/preset', 'sandbox/mode', 'approval/policy'].includes(r.type))
      const permLines = perms.map((r) => `- ${r.type}：\`${r.data.preset ?? r.data.mode ?? r.data.policy}\``).join('\n')
      push(time, () => [
        `### \`${tz(time)}\` ${name}（${agent?.role ?? '?'}）启动，读到以下内容`,
        '',
        `- agentId：\`${agent?.id ?? ''}\``,
        `- 工作目录：\`${agent?.agent_dir ?? ''}\``,
        `- 模型：\`${modelConfig.provider ?? ''}/${modelConfig.model ?? ''}\``,
        ...(permLines ? [permLines] : []),
        `- 可用工具（${tools.length}）：${tools.map((t) => '`' + t + '`').join('、')}`,
        '',
        '**AGENTS.md（全文）**',
        '',
        block(agentsMd, 'markdown'),
        '',
        '**系统提示词（全文）**',
        '',
        block(truncate(systemText, 1500), 'text'),
      ].join('\n'))
      continue
    }
    if (type === 'turn/start') {
      turn = data.turn
      push(time, () => `### \`${tz(time)}\` ${name} · 第 ${turn} 轮`)
    } else if (type === 'step/start') {
      // 步骤边界不记录，只保留轮次
    } else if (type === 'assistant/message') {
      for (const b of data.message.content ?? []) {
        if (b.type === 'text') push(time, () => `**输出**\n\n${quote(truncate(b.text ?? '', 8000))}`)
        if (b.type === 'tool-call') push(time, () => `- ${name} 调用 \`${b.name}\`：${digestTool(b.name, String(b.arguments ?? '{}'))}`)
      }
    } else if (type === 'tool/result') {
      const callId = data.message?.toolCallId
      const call = (sessionData.get(name) ?? []).flatMap((r) => (r.type === 'assistant/message' ? (r.data.message.content ?? []) : [])).find((b) => b.type === 'tool-call' && b.id === callId)
      const text = truncate((data.message?.content ?? []).map((c) => c.text ?? '').join('\n'), 6000)
      push(time, () => `  - ${name} · ${call?.name ?? 'tool'} ${summarizeResult(call?.name ?? 'tool', text, data.message?.isError)}`)
    } else if (type === 'todo/write') {
      push(time, () => `- ${name} 更新内部 todo（${(data.todos ?? []).length} 项）`)
    } else if (type === 'job/settled') {
      push(time, () => `  - ${name} 后台命令结束：${data.status ?? data.outcome ?? 'settled'}`)
    } else if (type === 'agent/inbox/spliced') {
      const inserted = (data.inserted ?? []).map((m) => (m.content ?? []).map((c) => c.text ?? '').join('\n')).join('\n\n')
      if (inserted) push(time, () => `**回合中塞入 inbox**\n\n${quote(truncate(inserted, 4000))}`)
    } else if (type === 'session') {
      push(time ?? record.createdAt, () => `### \`${tz(time ?? record.createdAt)}\` ${name} 会话创建（cwd=${record.cwd}）`)
    }
  }
}

// ---- DB 事实 ---------------------------------------------------------------
for (const p of db('projects')) push(Date.parse(p.created_at), () => `### \`${tz(Date.parse(p.created_at))}\` 项目创建：${p.name}（\`${p.id}\`）`)
for (const r of db('rooms')) push(Date.parse(r.created_at), () => `### \`${tz(Date.parse(r.created_at))}\` 房间创建：${r.kind} / ${r.title}（\`${r.id}\`）`)
for (const a of agents) push(Date.parse(a.created_at), () => `### \`${tz(Date.parse(a.created_at))}\` agent 记录创建：${a.name}（${a.role}，\`${a.id}\`）`)
for (const w of db('worktrees')) push(Date.parse(w.created_at), () => `### \`${tz(Date.parse(w.created_at))}\` worktree 创建：${w.branch}（\`${w.path}\`）`)
for (const t of db('tasks')) push(Date.parse(t.created_at), () => `### \`${tz(Date.parse(t.created_at))}\` 任务创建：${t.title}（\`${t.id}\`）`)
for (const t of db('tasks')) if (t.updated_at !== t.created_at) push(Date.parse(t.updated_at), () => `### \`${tz(Date.parse(t.updated_at))}\` 任务更新：${t.title} status=${t.status} assignee=${t.assignee_agent_id ?? 'null'}`)
const requirements = db('requirements')
for (const r of requirements) push(Date.parse(r.created_at), () => `### \`${tz(Date.parse(r.created_at))}\` 需求创建：${r.title}（\`${r.id}\`）`)
for (const r of requirements) if (r.closed_at) push(Date.parse(r.closed_at), () => `### \`${tz(Date.parse(r.closed_at))}\` 需求关闭：\`${r.id}\``)
const acceptances = db('acceptances')
for (const a of acceptances) if (a.created_at) push(Date.parse(a.created_at), () => `### \`${tz(Date.parse(a.created_at))}\` 验收提交：\`${a.id}\``)
for (const a of acceptances) if (a.resolved_at) push(Date.parse(a.resolved_at), () => `### \`${tz(Date.parse(a.resolved_at))}\` 验收决定：\`${a.id}\` → ${a.status}`)
for (const t of db('todos')) push(Date.parse(t.created_at), () => `### \`${tz(Date.parse(t.created_at))}\` boss 待办创建：${t.kind} / ${t.title}`)
for (const t of db('todos')) if (t.resolved_at) push(Date.parse(t.resolved_at), () => `### \`${tz(Date.parse(t.resolved_at))}\` boss 待办完成：${t.kind} / ${t.title}`)
for (const n of db('notices')) if (n.created_at) push(Date.parse(n.created_at), () => `### \`${tz(Date.parse(n.created_at))}\` 通知入队：${n.kind} → ${agentName(n.agent_id)}`)
for (const d of db('deliveries')) if (d.created_at) push(Date.parse(d.created_at), () => `### \`${tz(Date.parse(d.created_at))}\` 投递记录：${agentName(d.agent_id)}（${d.mode}，${d.status}）`)
for (const i of db('images')) if (i.created_at) push(Date.parse(i.created_at), () => `### \`${tz(Date.parse(i.created_at))}\` 镜像创建：${i.tag}`)
for (const c of db('containers')) if (c.created_at) push(Date.parse(c.created_at), () => `### \`${tz(Date.parse(c.created_at))}\` 容器创建：\`${c.id}\`（${c.mode}）`)
for (const a of db('audits')) push(Date.parse(a.ts), () => `### \`${tz(Date.parse(a.ts))}\` 审计：${a.action}`)

// ---- 房间消息 --------------------------------------------------------------
for (const message of db('messages')) {
  const ts = Date.parse(message.ts)
  const author = memberName(message.author_id)
  push(ts, () => `### \`${tz(ts)}\` ${author} → ${roomKind(message.room_id)} 房间\n\n${quote(message.text)}`)
}

// ---- git 提交 --------------------------------------------------------------
const gitRoot = path.join(rawDir, 'git')
if (fs.existsSync(gitRoot)) {
  for (const project of fs.readdirSync(gitRoot)) {
    const logFile = path.join(gitRoot, project, 'git-log.json')
    if (!fs.existsSync(logFile)) continue
    for (const c of readJson(logFile)) {
      const ts = Date.parse(c.date ?? '')
      push(ts, () => `### \`${tz(ts)}\` git 提交 \`${String(c.hash ?? '').slice(0, 8)}\`：${c.subject ?? ''}`)
    }
  }
}

// ---- 知识库写入 ------------------------------------------------------------
function walk(dir, list = []) {
  if (!fs.existsSync(dir)) return list
  for (const item of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, item.name)
    if (item.isDirectory()) walk(full, list)
    else if (item.name.endsWith('.md')) list.push(full)
  }
  return list
}
const kbRoot = path.join(runDir, 'knowledge')
for (const file of walk(kbRoot)) {
  const match = fs.readFileSync(file, 'utf8').match(/^created_at:\s*(.+)$/m)
  const ts = match ? Date.parse(match[1].trim().replace(/^["']|["']$/g, '')) : fs.statSync(file).mtimeMs
  push(ts, () => `### \`${tz(ts)}\` 知识库写入：\`${path.relative(kbRoot, file)}\``)
}

events.sort((a, b) => a.ts - b.ts)

function flatten(text) {
  const out = []
  for (const rawLine of String(text).split('\n')) {
    const trimmed = rawLine.trim()
    if (!trimmed) { out.push(''); continue }
    if (trimmed.startsWith('```')) continue
    let line = rawLine.replace(/\s+$/, '')
    line = line.replace(/^#{1,6}\s*/, '')
    line = line.replace(/^>\s?/, '')
    line = line.replace(/\*\*(.+?)\*\*/g, '$1')
    line = line.replace(/^(\s*)-\s/, '$1· ')
    line = line.replace(/^`\d{2}:\d{2}:\d{2}`\s*/, '')
    out.push(line)
  }
  return out.join('\n').replace(/\n{3,}/g, '\n\n')
}

const lines = []
lines.push(`运行 ${path.basename(runDir)} · 模型 ${typeof run.model === 'object' ? `${run.model?.provider ?? ''}/${run.model?.model ?? ''}` : (run.model ?? '?')} · 端口 ${run.port ?? '?'}`)
lines.push('严格按时间顺序，只记录行动轨迹与实际内容（工具调用、回复、房间消息、状态变化）；不记录模型思考过程。')
lines.push('')
for (const event of events) {
  const text = flatten(event.render())
  if (!text.trim()) continue
  const body = text.split('\n')
  const first = /^\d\d:\d\d:\d\d/.test(body[0]) ? body.shift() : `${tz(event.ts)}  ${body.shift()}`
  lines.push(first)
  for (const line of body) if (line.trim()) lines.push(line)
  lines.push('')
}
lines.push(`记录结束：最后一条事件时间 ${events.at(-1) ? tz(events.at(-1).ts) : '?'}；会话原文到此为止，之后 agent 进程被停止。`)
lines.push('')
fs.writeFileSync(outFile, lines.join('\n'))
console.log(`transcript: ${outFile}`)
console.log(`events: ${events.length}`)
