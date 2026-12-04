import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m1-'))
const port = 4900 + Math.floor(Math.random() * 60)
const base = `http://127.0.0.1:${port}`
const env = { ...process.env, AG_HOME: home, AG_PORT: String(port), AG_NO_SPAWN: '1' }
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (c) => process.stderr.write(c))

async function start() {
  const deadline = Date.now() + 8000
  while (Date.now() < deadline) {
    try { const r = await fetch(base + '/api/health'); if (r.ok) return true } catch {}
    await new Promise((r) => setTimeout(r, 150))
  }
  return false
}
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  const json = await res.json()
  return { status: res.status, json }
}

let exitCode = 0
try {
  check('hub 启动', await start())
  const project = await api('POST', '/api/projects', { name: '演示项目', description: 'M1 API 验证' })
  check('创建项目', project.status === 201 && project.json.project?.name === '演示项目', JSON.stringify(project.json).slice(0, 120))

  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  check('创建 leader 记录', leader.status === 201 && leader.json.agent?.role === 'leader', leader.json.agent?.id)

  const room = await api('POST', '/api/rooms', { kind: 'direct', title: 'boss ↔ ada' })
  check('创建直聊房间', room.status === 201 && room.json.room?.kind === 'direct', room.json.room?.id)
  const roomId = room.json.room.id

  const boss = await api('POST', `/api/rooms/${roomId}/members`, { role: 'boss', displayName: 'boss' })
  const member = await api('POST', `/api/rooms/${roomId}/members`, { role: 'leader', displayName: 'ada', agentId: leader.json.agent.id })
  check('加 boss 与 leader 成员', boss.status === 200 && member.status === 200)

  // SSE 先连上再发言
  const controller = new AbortController()
  const sse = await fetch(base + '/api/events', { signal: controller.signal })
  const reader = sse.body.getReader()
  const decoder = new TextDecoder()
  let sseText = ''
  const ssePromise = (async () => {
    const deadline = Date.now() + 4000
    while (Date.now() < deadline) {
      const { value, done } = await reader.read()
      if (done) break
      sseText += decoder.decode(value, { stream: true })
      if (sseText.includes('m1-hello')) return true
    }
    return false
  })()
  await new Promise((r) => setTimeout(r, 250))

  const said = await api('POST', `/api/rooms/${roomId}/messages`, { text: 'm1-hello' })
  check('boss 在直聊发言', said.status === 201 && said.json.message?.text === 'm1-hello', JSON.stringify(said.json).slice(0, 120))
  check('SSE 收到消息事件', await ssePromise)
  controller.abort()

  const list = await api('GET', `/api/rooms/${roomId}/messages`)
  check('能读回消息且 seq 连续', list.status === 200 && list.json.messages?.[0]?.seq === 1, JSON.stringify(list.json.messages?.map((m) => m.seq)))

  const agents = await api('GET', '/api/agents')
  check('能列出 agent', agents.status === 200 && agents.json.agents?.length === 1)

  // 重复 seq 由 rooms 管理；未追平闸门这里不测（agent 才有闸门）
  const bad = await api('POST', `/api/rooms/${roomId}/messages`, {})
  check('缺参数返回结构化错误', bad.status === 400 && bad.json.error?.code === 'BAD_ARG', JSON.stringify(bad.json).slice(0, 120))
} catch (e) {
  console.error(e)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  fs.rmSync(home, { recursive: true, force: true })
}
const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
