// M3 订阅与通知验收（无模型 + 假 Host）：单订阅、窗口批次、追平闸门、会议中通知攒批、退出合并推送。
import { spawn } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const root = path.resolve(import.meta.dirname, '..')
const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-m3-'))
const port = 5500 + Math.floor(Math.random() * 100)
const base = `http://127.0.0.1:${port}`
const env = { ...process.env, AG_HOME: home, AG_PORT: String(port), AG_NO_SPAWN: '1' }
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
    await new Promise((r) => setTimeout(r, 150))
  }
  return false
}
async function api(method, p, body) {
  const res = await fetch(base + p, { method, headers: { 'content-type': 'application/json' }, body: body ? JSON.stringify(body) : undefined })
  return { status: res.status, json: await res.json() }
}
async function tool(agentId, name, args = {}) {
  return api('POST', '/api/debug/tool', { agentId, tool: name, args })
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

let exitCode = 0
try {
  check('hub 启动', await waitHealth())
  const leader = await api('POST', '/api/agents', { name: 'ada', role: 'leader' })
  const leaderId = leader.json.agent.id
  await api('POST', '/api/debug/fake-host', { agentId: leaderId })

  const office = await api('POST', '/api/rooms', { kind: 'work', title: '办公室' })
  const meeting = await api('POST', '/api/rooms', { kind: 'meeting', title: '对齐会' })
  const officeId = office.json.room.id
  const meetingId = meeting.json.room.id
  for (const roomId of [officeId, meetingId]) {
    await api('POST', `/api/rooms/${roomId}/members`, { role: 'boss', displayName: 'boss' })
    await api('POST', `/api/rooms/${roomId}/members`, { role: 'leader', displayName: 'ada', agentId: leaderId })
  }

  // 1) 进入办公室：订阅 pushing
  const enterOffice = await tool(leaderId, 'room_enter', { roomId: officeId })
  const sub1 = enterOffice.json.result.subscription
  check('进入房间建立唯一订阅', sub1?.roomId === officeId && sub1?.state === 'pushing', JSON.stringify(sub1))

  // 2) 窗口：发言后 1 秒内不投递，1 秒后成批投递
  await api('POST', `/api/rooms/${officeId}/messages`, { text: '第一条' })
  const frames0 = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  check('窗口内不投递', frames0.length === 0, `frames=${frames0.length}`)
  await sleep(1300)
  await api('POST', '/api/debug/tick')
  const frames1 = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  check('窗口到期后投递', frames1.length === 1 && frames1[0].text.includes('第一条'), `frames=${frames1.length}`)

  // 3) 单批上限 20
  for (let i = 0; i < 25; i++) await api('POST', `/api/rooms/${officeId}/messages`, { text: `批量-${i}` })
  await sleep(1300)
  await api('POST', '/api/debug/tick')
  await sleep(200)
  await api('POST', '/api/debug/tick')
  const frames2 = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  const batches = frames2.slice(1)
  const total = batches.reduce((sum, f) => sum + (f.text.match(/批量-\d+/g) ?? []).length, 0)
  check('单批上限 20，超出拆批', batches.length === 2 && total === 25, `batches=${batches.length} total=${total}`)

  // 4) 切到会议：办公室消息不再推送
  await api('POST', '/api/debug/tick')
  const before = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames.length
  const enterMeeting = await tool(leaderId, 'room_enter', { roomId: meetingId })
  check('切房间 epoch 增加', enterMeeting.json.result.subscription.roomId === meetingId && enterMeeting.json.result.subscription.epoch >= 1, String(enterMeeting.json.result.subscription.epoch))
  await api('POST', `/api/rooms/${officeId}/messages`, { text: '会议期间办公室消息' })
  await sleep(1300)
  await api('POST', '/api/debug/tick')
  const afterOfficeMsg = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames.length
  check('会议中不推送其他房间消息', afterOfficeMsg === before, `before=${before} after=${afterOfficeMsg}`)

  // 5) 通知在会议中攒着，退出后合并推送
  await api('POST', '/api/debug/notice', { agentId: leaderId, kind: 'room.mentioned', payload: { text: '@ada 看下' }, priority: 5 })
  await api('POST', '/api/debug/notice', { agentId: leaderId, kind: 'task.assigned', payload: { taskId: 't1' }, priority: 1 })
  await api('POST', '/api/debug/tick')
  const duringMeeting = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  check('会议中通知不推送', !duringMeeting.some((f) => f.text.includes('通知')), `frames=${duringMeeting.length}`)
  const back = await tool(leaderId, 'room_enter', { roomId: officeId })
  check('退出会议切回办公室', back.json.result.subscription.roomId === officeId)
  await sleep(1300)
  await api('POST', '/api/debug/tick')
  const afterMeeting = (await api('GET', `/api/debug/frames?agentId=${leaderId}`)).json.frames
  const noticeFrame = afterMeeting.find((f) => f.text.includes('通知'))
  check('退出后通知合并成一条', !!noticeFrame && noticeFrame.text.includes('room.mentioned') && noticeFrame.text.includes('task.assigned'), noticeFrame ? noticeFrame.text.slice(0, 80) : '无')

  // 6) 追平闸门：未读未清时发言被拒，读完后可发言
  const beforeGate = afterMeeting.length
  const gateTry = await tool(leaderId, 'room_say', { roomId: officeId, text: '我回来了' })
  check('未追平时发言被拒', gateTry.status === 400 && gateTry.json.error?.code === 'GATE_NOT_CAUGHT_UP', JSON.stringify(gateTry.json).slice(0, 120))
  let readCount = 0
  let lastRead = null
  for (let i = 0; i < 6; i++) {
    lastRead = await tool(leaderId, 'room_read', { roomId: officeId, limit: 10 })
    readCount += lastRead.json.result?.messages?.length ?? 0
    if ((await api('GET', `/api/debug/subscription?agentId=${leaderId}`)).json.subscription?.state === 'pushing') break
  }
  check('room_read 可追平', readCount > 0, `read=${readCount} state=${(await api('GET', `/api/debug/subscription?agentId=${leaderId}`)).json.subscription?.state}`)
  const afterRead = await tool(leaderId, 'room_say', { roomId: officeId, text: '我回来了' })
  check('追平后可发言', afterRead.status === 200 && !!afterRead.json.result?.messageId, JSON.stringify(afterRead.json).slice(0, 120))
  check('追平后订阅进入 pushing', (await api('GET', `/api/debug/subscription?agentId=${leaderId}`)).json.subscription?.state === 'pushing')
  void beforeGate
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
