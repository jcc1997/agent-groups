// M2 真实团队验收：真实 leader 模型 → 建需求/任务/下属 → niuma 在 worktree 写 README → 办公室汇报。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m2real-'))
const port = 5400 + Math.floor(Math.random() * 100)
const base = `http://127.0.0.1:${port}`
const env = {
  ...process.env,
  AG_HOME: home,
  AG_PORT: String(port),
  AG_CREDENTIALS_FILE: process.env.AG_CREDENTIALS_FILE || path.join(os.homedir(), '.dsh', '.credentials.yaml'),
  AG_PROFILE_PATCH: process.env.AG_PROFILE_PATCH || path.join(root, 'config', 'opencode-go.patch.yml'),
  AG_MODEL: process.env.AG_MODEL || 'opencode-go/deepseek-v4.1-flash',
  AG_API_KEY_ENV: process.env.AG_API_KEY_ENV || 'OPENCODE_GO_API_KEY',
}
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (c) => process.stderr.write(c))

async function waitHealth(timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 200))
  }
  return false
}
async function api(method, p, body, timeoutMs = 180000) {
  const ac = new AbortController()
  const timer = setTimeout(() => ac.abort(), timeoutMs)
  try {
    const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined, signal: ac.signal })
    return { status: res.status, json: await res.json() }
  } finally { clearTimeout(timer) }
}
async function poll(fn, timeoutMs, intervalMs = 1500) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    const value = await fn()
    if (value) return value
    await new Promise((r) => setTimeout(r, intervalMs))
  }
  return null
}

let exitCode = 0
try {
  check('hub 启动', await waitHealth())
  const project = await api('POST', '/api/projects', { name: '待办应用', description: 'M2 真实验收' })
  check('建项目', project.status === 201 && !!project.json.project?.id)

  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' }, 180000)
  check('真实 leader 拉起', leader.status === 201 && leader.json.agent?.status === 'idle', leader.json.agent?.id)
  const leaderId = leader.json.agent.id
  const directRoomId = leader.json.roomId

  const instruction = [
    '请用平台工具完成三件事，全部做完后用 room_say 在直聊里汇报结果（带上 requirementId、taskId、niumaId）：',
    '1) 调 requirement_create 建需求：title=给项目加 README，description=仓库根目录需要 README.md，goal=让项目有基本说明，acceptance=README.md 存在且包含项目名「待办应用」；',
    '2) 调 task_create 在需求下建任务：title=编写 README.md，description=写一份包含项目名和启动方式的 README；',
    '3) 调 worker_spawn 建下属：name=小周，taskId 用上一步的任务 id。',
    '不要问问题，直接做。',
  ].join('\n')
  const said = await api('POST', `/api/rooms/${directRoomId}/messages`, { text: instruction })
  check('boss下发指令', said.status === 201)

  const leaderReply = await poll(async () => {
    const list = await api('GET', `/api/rooms/${directRoomId}/messages`)
    return (list.json.messages ?? []).find((m) => m.authorId !== (list.json.messages?.[0]?.authorId ?? ''))
  }, 300000)
  check('leader 完成工具链并回复', !!leaderReply, leaderReply ? leaderReply.text.slice(0, 140) : '超时无回复')

  const requirements = await poll(async () => {
    const res = await api('GET', `/api/requirements?projectId=${project.json.project.id}`)
    return res.json.requirements?.length ? res.json.requirements : null
  }, 60000)
  check('需求已创建', !!requirements, requirements?.[0]?.title)

  const niuma = await poll(async () => {
    const res = await api('GET', '/api/agents')
    return res.json.agents?.find((a) => a.role === 'niuma') ?? null
  }, 300000)
  check('niuma 已创建并拉起', !!niuma, niuma ? `${niuma.id} ${niuma.status}` : '超时')

  const rooms = await api('GET', '/api/rooms')
  const office = (rooms.json.rooms ?? []).find((r) => r.kind === 'work')
  check('办公室已开', !!office, office?.id)
  if (office) {
    const niumaMsg = await poll(async () => {
      const list = await api('GET', `/api/rooms/${office.id}/messages`)
      const fromNiuma = (list.json.messages ?? []).find((m) => m.authorId !== leaderReply?.authorId)
      return fromNiuma ?? null
    }, 300000)
    check('niuma 在办公室汇报', !!niumaMsg, niumaMsg ? niumaMsg.text.slice(0, 120) : '超时')
  }

  const readme = await poll(async () => {
    const found = []
    const walk = (dir) => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        if (entry.name === 'node_modules' || entry.name === '.git') continue
        const p = path.join(dir, entry.name)
        if (entry.isDirectory()) walk(p)
        else if (entry.name === 'README.md') found.push(p)
      }
    }
    try { walk(path.join(home, 'workspaces')) } catch {}
    return found.length ? found : null
  }, 60000)
  check('niuma 在 worktree 里写了 README.md', !!readme, readme?.[0])
  if (readme?.[0]) {
    const text = fs.readFileSync(readme[0], 'utf8')
    check('README 内容含项目名', text.includes('待办应用'), text.slice(0, 60).replace(/\n/g, ' '))
  }
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  console.log('[home]', home)
  // 保留现场便于排查：只有全过才删
  const failed = checks.filter((c) => !c.ok)
  if (failed.length === 0) fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
