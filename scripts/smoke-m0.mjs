import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { DatabaseSync } from 'node:sqlite'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m0-'))
const port = 4700 + Math.floor(Math.random() * 200)
const env = { ...process.env, AG_HOME: home, AG_PORT: String(port) }
const checks = []
function check(name, ok, detail = '') {
  checks.push({ name, ok, detail })
  console.log(`[check] ${ok ? 'PASS' : 'FAIL'} ${name}${detail ? ' :: ' + detail : ''}`)
}

const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'ignore', 'pipe'] })
child.stderr.on('data', (chunk) => process.stderr.write(chunk))

async function waitHealth(timeoutMs = 8000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`http://127.0.0.1:${port}/api/health`)
      if (res.ok) return true
    } catch {}
    await new Promise((r) => setTimeout(r, 150))
  }
  return false
}

let exitCode = 0
try {
  const up = await waitHealth()
  check('hub 能在 8 秒内启动并响应 /api/health', up)
  if (!up) throw new Error('hub 未启动')

  const res = await fetch(`http://127.0.0.1:${port}/api/health`)
  const body = await res.json()
  check('health 返回 ok', body.ok === true, JSON.stringify(body))

  // SSE
  const controller = new AbortController()
  const sse = await fetch(`http://127.0.0.1:${port}/api/events`, { signal: controller.signal })
  const reader = sse.body.getReader()
  const decoder = new TextDecoder()
  let sseText = ''
  const ssePromise = (async () => {
    const deadline = Date.now() + 5000
    while (Date.now() < deadline) {
      const { value, done } = await reader.read()
      if (done) break
      sseText += decoder.decode(value, { stream: true })
      if (sseText.includes('m0-smoke')) return true
    }
    return false
  })()

  await new Promise((r) => setTimeout(r, 300))
  await fetch(`http://127.0.0.1:${port}/api/debug/event`, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ topic: 'm0-smoke', data: { hello: 'world' } }),
  })
  const gotEvent = await ssePromise
  check('SSE 能收到测试事件', gotEvent, sseText.trim().slice(0, 120))
  controller.abort()

  // DB tables
  const db = new DatabaseSync(path.join(home, 'hub.db'))
  const tables = db.prepare("SELECT name FROM sqlite_master WHERE type='table'").all().map((row) => row.name)
  db.close()
  const expected = ['projects', 'requirements', 'tasks', 'rooms', 'members', 'messages', 'threads', 'cursors', 'agents', 'todos', 'notices', 'deliveries', 'approvals', 'acceptances', 'containers', 'worktrees']
  const missing = expected.filter((t) => !tables.includes(t))
  check('SQLite 建出全部核心表', missing.length === 0, missing.length ? '缺少 ' + missing.join(',') : `${tables.length} 张表`)

  check('hub 写了 pid 文件', fs.existsSync(path.join(home, 'hub.pid')))
} catch (error) {
  console.error(error)
  exitCode = 1
} finally {
  child.kill('SIGTERM')
  await new Promise((resolve) => child.once('exit', resolve))
  await new Promise((resolve) => setTimeout(resolve, 200))
  const pidGone = !fs.existsSync(path.join(home, 'hub.pid'))
  check('停止后 pid 文件被清理', pidGone)
  check('停止后进程退出', child.exitCode !== null, `exit=${child.exitCode}`)
  fs.rmSync(home, { recursive: true, force: true })
}

const failed = checks.filter((c) => !c.ok)
console.log(`\nRESULT: ${failed.length === 0 ? 'PASS' : 'FAIL'} (${checks.length - failed.length}/${checks.length})`)
process.exit(failed.length === 0 ? exitCode : 1)
