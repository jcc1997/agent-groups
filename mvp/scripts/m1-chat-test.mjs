// M1 真实直聊验收：起 hub → 拉起真实 DSH leader → boss在直聊里发一句 → leader 用 room_say 回复。
// 需要：DSH 可执行、模型凭据；用 AG_HOME 隔离数据目录。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m1chat-'))
const port = 5100 + Math.floor(Math.random() * 120)
const base = `http://127.0.0.1:${port}`
const credentialsFile = process.env.AG_CREDENTIALS_FILE || path.join(os.homedir(), '.dsh', '.credentials.yaml')
const env = {
  ...process.env,
  AG_HOME: home,
  AG_PORT: String(port),
  AG_CREDENTIALS_FILE: credentialsFile,
  AG_PROFILE_PATCH: process.env.AG_PROFILE_PATCH || path.join(root, 'config', 'opencode-go.patch.yml'),
  AG_MODEL: process.env.AG_MODEL || 'opencode-go/deepseek-v4.1-flash',
  AG_API_KEY_ENV: process.env.AG_API_KEY_ENV || 'OPENCODE_GO_API_KEY',
}

const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}

let child = null
function startHub() {
  child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
  child.stderr.on('data', (c) => process.stderr.write(c))
  return child
}
async function waitHealth(timeoutMs = 10000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 200))
  }
  return false
}
async function api(method, p, body, timeoutMs = 120000) {
  const ac = new AbortController()
  const timer = setTimeout(() => ac.abort(), timeoutMs)
  try {
    const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined, signal: ac.signal })
    const json = await res.json()
    return { status: res.status, json }
  } finally {
    clearTimeout(timer)
  }
}
async function waitReply(roomId, bossId, timeoutMs = 180000) {
  const start = Date.now()
  while (Date.now() - start < timeoutMs) {
    const list = await api('GET', `/api/rooms/${roomId}/messages`)
    const reply = (list.json.messages ?? []).find((m) => m.authorId !== bossId)
    if (reply) return reply
    await new Promise((r) => setTimeout(r, 1000))
  }
  return null
}

let exitCode = 0
try {
  startHub()
  check('hub 启动', await waitHealth())

  console.log('[step] 创建真实 leader（拉起 DSH Host，可能要几秒）')
  const created = await api('POST', '/api/agents', { name: 'ada', role: 'leader' }, 120000)
  check('leader 创建成功', created.status === 201 && created.json.agent?.id, JSON.stringify(created.json).slice(0, 160))
  if (created.status !== 201) throw new Error('leader 创建失败，无法继续')
  const roomId = created.json.roomId
  check('自动开了直聊房间', !!roomId, roomId)

  const agents = await api('GET', '/api/agents')
  const ada = agents.json.agents.find((a) => a.name === 'ada')
  check('agent 状态 idle（Host 已 ready）', ada?.status === 'idle', ada?.status)
  check('agent 有 sessionId', typeof ada?.sessionId === 'string' && ada.sessionId.length > 0, ada?.sessionId)

  const members = await api('GET', `/api/rooms/${roomId}/members`)
  const boss = members.json.members.find((m) => m.role === 'boss')
  check('直聊房间有 boss 与 leader 成员', !!boss && members.json.members.some((m) => m.role === 'leader'))

  console.log('[step] boss发一句，等 leader 用 room_say 回复')
  const said = await api('POST', `/api/rooms/${roomId}/messages`, { text: '你好，请用一句话介绍你自己' })
  check('boss 发言成功', said.status === 201, said.json.message?.seq)
  const reply = await waitReply(roomId, boss.id, 180000)
  check('leader 回复已落库', !!reply, reply ? reply.text.slice(0, 60) : '超时未回复')
  if (reply) check('回复作者是 leader 成员', reply.authorId !== boss.id)

  console.log('[step] 重启 hub，验证 agent 重连与会话保持')
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  startHub()
  check('hub 重启成功', await waitHealth(10000))
  await new Promise((r) => setTimeout(r, 3000))
  const agents2 = await api('GET', '/api/agents')
  const ada2 = agents2.json.agents.find((a) => a.name === 'ada')
  check('重启后 agent 记录还在且会话未丢', ada2?.sessionId === ada?.sessionId, `${ada2?.status}`)
  const said2 = await api('POST', `/api/rooms/${roomId}/messages`, { text: '重启后还在吗？回一句' })
  check('重启后 boss 发言成功', said2.status === 201)
  const reply2 = await waitReply(roomId, boss.id, 180000)
  check('重启后 leader 仍能回复', !!reply2, reply2 ? reply2.text.slice(0, 60) : '超时未回复')
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  if (child) {
    child.kill('SIGTERM')
    await new Promise((r) => child.once('exit', r))
  }
  fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
