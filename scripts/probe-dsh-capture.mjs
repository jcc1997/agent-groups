// 探针：拉起一个真实 agent，跑一轮对话，保留现场用于看 DSH 会话/插件日志的落盘格式。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.homedir(), '.ag-probe-'))
const port = 6100 + Math.floor(Math.random() * 80)
const base = `http://127.0.0.1:${port}`
const env = {
  ...process.env,
  AG_HOME: home,
  AG_PORT: String(port),
  AG_CREDENTIALS_FILE: process.env.AG_CREDENTIALS_FILE || path.join(os.homedir(), '.dsh', '.credentials.yaml'),
  AG_PROFILE_PATCH: path.join(root, 'config', 'opencode-go.patch.yml'),
  AG_MODEL: 'opencode-go/deepseek-v4.1-flash',
  AG_API_KEY_ENV: 'OPENCODE_GO_API_KEY',
}
const child = spawn(process.execPath, ['hub/main.ts'], { cwd: root, env, stdio: ['ignore', 'inherit', 'inherit'] })
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  return res.json()
}
async function main() {
  for (let i = 0; i < 60; i++) { try { if ((await fetch(base + '/api/health')).ok) break } catch {} await new Promise(r => setTimeout(r, 250)) }
  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  console.log('leader', leader.agent.id, 'room', leader.roomId)
  await api('POST', `/api/rooms/${leader.roomId}/messages`, { text: '你叫什么？用一句话回答，不要调用工具。' })
  for (let i = 0; i < 120; i++) {
    const msgs = await api('GET', `/api/rooms/${leader.roomId}/messages`)
    const reply = msgs.messages.find(m => m.authorId !== msgs.messages[0]?.authorId)
    if (reply) { console.log('reply:', reply.text.slice(0, 100)); break }
    await new Promise(r => setTimeout(r, 1000))
  }
  child.kill('SIGTERM')
  await new Promise(r => child.once('exit', r))
  console.log('HOME=' + home)
}
main().catch(e => { console.error(e); child.kill('SIGTERM'); process.exit(1) })
