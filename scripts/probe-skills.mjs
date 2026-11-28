// 探针：验证平台 skill 是否进入 leader 的 DSH 技能目录、是否可被 skill 工具加载。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.homedir(), '.ag-skills-probe-'))
const port = 6300 + Math.floor(Math.random() * 80)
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
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  return res.json()
}
async function main() {
  for (let i = 0; i < 80; i++) { try { if ((await fetch(base + '/api/health')).ok) break } catch {} await sleep(250) }
  const leader = await api('POST', '/api/agents', { name: '探针', role: 'leader' })
  console.log('leader', leader.agent?.id, 'room', leader.roomId, 'status', leader.agent?.status)
  const skillsDir = path.join(leader.agent.agentDir, '.agent', 'skills')
  console.log('skills dir exists:', fs.existsSync(skillsDir), fs.existsSync(skillsDir) ? fs.readdirSync(skillsDir) : [])
  const members = await api('GET', `/api/rooms/${leader.roomId}/members`)
  const bossId = (members.members ?? []).find((m) => m.role === 'boss')?.id
  await api('POST', `/api/rooms/${leader.roomId}/messages`, { text: '请用 skill 工具加载 boss-alignment，然后只回复：SKILL 名称 + SKILL 内容第一行。如果 skill 工具没有这个技能，直接回复「没有」并说明你看到的可用技能。' })
  for (let i = 0; i < 150; i++) {
    const msgs = await api('GET', `/api/rooms/${leader.roomId}/messages`)
    const reply = (msgs.messages ?? []).find((m) => m.authorId !== bossId)
    if (reply) { console.log('REPLY:', reply.text.slice(0, 600)); break }
    await sleep(1000)
  }
  // 检查会话里的 system prompt 是否包含 skill 目录/可用技能
  const agentDir = leader.agent.agentDir
  const sessions = []
  const walk = (dir) => { if (!fs.existsSync(dir)) return; for (const item of fs.readdirSync(dir, { withFileTypes: true })) { const full = path.join(dir, item.name); if (item.isDirectory()) walk(full); else if (item.name.endsWith('.zstd') || item.name.endsWith('.jsonl')) sessions.push(full) } }
  walk(path.join(agentDir, 'dsh-home', 'sessions'))
  console.log('sessions:', sessions.length)
  child.kill('SIGTERM')
  await new Promise((r) => child.once('exit', r))
  console.log('HOME=' + home)
}
main().catch((e) => { console.error(e); child.kill('SIGTERM'); process.exit(1) })
