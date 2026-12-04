#!/usr/bin/env node
/**
 * hub/dev-fixtures/fake-launcher.mjs — CLI web 模式测试用的假 launcher。
 * （放在 dev-fixtures/ 而不是 test/ 下：Node 20 的 test runner 会把 test/ 目录里的所有文件当测试跑。）
 *
 * 行为对齐 driver/launch.mjs 的「外部契约」（不依赖 dsh）：
 *   - 解析 --agent-id/--agent-name/--agent-dir/--hub-socket/--token/[--session-id]/[--web]/[--web-port]；
 *   - 连 hub：hello → ready，等 hello_result/ready_result ok；
 *   - 写 <agentDir>/ready.json（web 模式下含 webUrl/webPort/webToken/webProfile/webPortSource）；
 *   - stdout 打一行 ready 事件（含明文 webToken，用来验证 CLI 日志脱敏）；
 *   - 保持连接存活（模拟常驻 Host），SIGTERM/SIGINT 退出；socket 断开也退出。
 *   - 把收到的参数写 <agentDir>/fake-launch-args.json（断言 CLI 透传 --web/--web-port）。
 */

import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import crypto from 'node:crypto'

function parseArgs(argv) {
  const args = {}
  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i]
    if (!token.startsWith('--')) continue
    const key = token.slice(2)
    const next = argv[i + 1]
    if (next !== undefined && !next.startsWith('--')) {
      args[key] = next
      i += 1
    } else {
      args[key] = true
    }
  }
  return args
}

const args = parseArgs(process.argv.slice(2))
const agentId = args['agent-id']
const agentName = args['agent-name'] ?? agentId
const agentDir = args['agent-dir']
const hubSocket = args['hub-socket']
const token = args.token
const web = args.web === true || process.env.AG_WEB === '1'
if (!agentId || !agentDir || !hubSocket || !token) {
  process.stderr.write('[fake-launcher] missing required args\n')
  process.exit(2)
}

fs.mkdirSync(agentDir, { recursive: true, mode: 0o700 })
fs.writeFileSync(path.join(agentDir, 'fake-launch-args.json'), `${JSON.stringify(process.argv.slice(2), null, 2)}\n`)
const sessionId = args['session-id'] ?? `fake-session-${agentId}-${Date.now()}`
const webPort = web ? Number(args['web-port'] ?? 58418 + (process.pid % 500)) : null
const webToken = web ? crypto.randomBytes(16).toString('hex') : null
const webUrl = web ? `http://127.0.0.1:${webPort}/?token=${webToken}` : null

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

function writeReadyFile() {
  const payload = {
    agentId,
    agentName,
    sessionId,
    resumed: false,
    recovery: null,
    pid: process.pid,
    hubSocket,
    cwd: path.join(agentDir, 'work'),
    ts: Date.now(),
  }
  if (web) {
    Object.assign(payload, {
      web: true,
      webUrl,
      webPort,
      webToken,
      webProfile: 'ag-web',
      webPortSource: args['web-port'] != null ? 'explicit' : 'random',
    })
  }
  const file = path.join(agentDir, 'ready.json')
  fs.writeFileSync(file, `${JSON.stringify(payload, null, 2)}\n`, { mode: 0o600 })
  return payload
}

async function main() {
  const socket = net.connect(hubSocket)
  socket.setEncoding('utf8')
  let buffer = ''
  const waiters = []
  const waitFor = (predicate, timeoutMs = 10_000) =>
    new Promise((resolve, reject) => {
      const existing = pending.find(predicate)
      if (existing) return resolve(existing)
      const waiter = { predicate, resolve, reject }
      waiter.timer = setTimeout(() => {
        const index = waiters.indexOf(waiter)
        if (index >= 0) waiters.splice(index, 1)
        reject(new Error('fake-launcher waitFrame timeout'))
      }, timeoutMs)
      waiters.push(waiter)
    })
  const pending = []
  socket.on('data', (chunk) => {
    buffer += chunk
    let index
    while ((index = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, index).trim()
      buffer = buffer.slice(index + 1)
      if (!line) continue
      let frame
      try {
        frame = JSON.parse(line)
      } catch {
        continue
      }
      pending.push(frame)
      for (const waiter of [...waiters]) {
        if (waiter.predicate(frame)) {
          waiters.splice(waiters.indexOf(waiter), 1)
          clearTimeout(waiter.timer)
          waiter.resolve(frame)
        }
      }
    }
  })
  socket.on('error', () => {})
  socket.on('close', () => process.exit(0))
  await new Promise((resolve, reject) => {
    socket.once('connect', resolve)
    socket.once('error', reject)
  })
  socket.write(
    `${JSON.stringify({ type: 'hello', protocol: 1, agentId, token, pid: process.pid, agentDir })}\n`,
  )
  const hello = await waitFor((frame) => frame.type === 'hello_result')
  if (!hello.ok) {
    process.stderr.write(`[fake-launcher] hello rejected: ${JSON.stringify(hello.error)}\n`)
    process.exit(3)
  }
  const readyPayload = writeReadyFile()
  socket.write(
    `${JSON.stringify({ type: 'ready', agentId, sessionId, resumed: false, cwd: readyPayload.cwd, pid: process.pid })}\n`,
  )
  const readyResult = await waitFor((frame) => frame.type === 'ready_result')
  if (!readyResult.ok) {
    process.stderr.write(`[fake-launcher] ready rejected: ${JSON.stringify(readyResult.error)}\n`)
    process.exit(3)
  }
  // 模拟真实 launcher：ready 后打印 ready 事件（含 webToken，用于 CLI 日志脱敏测试）再退出。
  // 注意这里不 detached 真 Host，而是自己常驻模拟 Host（保持连接）。
  process.stdout.write(`${JSON.stringify({ event: 'ready', agentId, pid: process.pid, sessionId, ...(web ? { webUrl, webPort, webToken } : {}) })}\n`)
  const keepAlive = setInterval(() => {}, 1_000)
  const shutdown = () => {
    clearInterval(keepAlive)
    try {
      socket.destroy()
    } catch {
      /* ignore */
    }
    process.exit(0)
  }
  process.on('SIGTERM', shutdown)
  process.on('SIGINT', shutdown)
  await sleep(1_000_000)
}

main().catch((error) => {
  process.stderr.write(`[fake-launcher] ${String(error?.stack ?? error)}\n`)
  process.exit(1)
})
