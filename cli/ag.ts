import fs from 'node:fs'
import { spawn } from 'node:child_process'
import path from 'node:path'
import { loadConfig } from '../platform/config.ts'

const config = loadConfig()
const [command, sub, ...rest] = process.argv.slice(2)
const REQUEST_TIMEOUT_MS = 5000

type CliRequestFailure = 'not_implemented' | 'unreachable' | 'rejected'

class CliRequestError extends Error {
  readonly kind: CliRequestFailure

  constructor(kind: CliRequestFailure, message: string) {
    super(message)
    this.name = 'CliRequestError'
    this.kind = kind
  }
}

function hubUrl(): string {
  return `http://${config.host}:${config.port}`
}

async function waitHealth(timeoutMs = 8000): Promise<boolean> {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${hubUrl()}/api/health`)
      if (res.ok) return true
    } catch {
      // 还没起来
    }
    await new Promise((resolve) => setTimeout(resolve, 150))
  }
  return false
}

async function hubStart(): Promise<void> {
  if (fs.existsSync(config.pidPath)) {
    const pid = Number(fs.readFileSync(config.pidPath, 'utf8'))
    try {
      process.kill(pid, 0)
      console.log(`hub 已在运行 pid=${pid}`)
      return
    } catch {
      fs.unlinkSync(config.pidPath)
    }
  }
  const logFd = fs.openSync(config.logPath, 'a')
  const child = spawn(process.execPath, ['hub/main.ts'], {
    env: process.env,
    detached: true,
    stdio: ['ignore', logFd, logFd],
  })
  child.unref()
  const ok = await waitHealth()
  if (!ok) {
    console.error(`hub 启动失败，日志：${config.logPath}`)
    process.exit(1)
  }
  console.log(`hub 已启动 pid=${child.pid} url=${hubUrl()}`)
}

async function hubStop(): Promise<void> {
  if (!fs.existsSync(config.pidPath)) {
    console.log('hub 没有在运行')
    return
  }
  const pid = Number(fs.readFileSync(config.pidPath, 'utf8'))
  try {
    process.kill(pid, 'SIGTERM')
    console.log(`已发送停止信号 pid=${pid}`)
  } catch {
    console.log('进程已不存在，清理 pid 文件')
  }
  fs.rmSync(config.pidPath, { force: true })
}

async function hubStatus(): Promise<void> {
  try {
    const res = await fetch(`${hubUrl()}/api/health`)
    const body = (await res.json()) as { ok: boolean; ts: string }
    console.log(`hub 在线 ${hubUrl()} ts=${body.ts}`)
  } catch {
    console.log('hub 离线')
    process.exit(1)
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function serverErrorDetail(body: unknown): string {
  if (!isRecord(body)) return ''
  const error = body.error
  if (isRecord(error)) {
    const code = typeof error.code === 'string' ? error.code : ''
    const message = typeof error.message === 'string' ? error.message : ''
    return [code, message].filter(Boolean).join(' · ')
  }
  if (typeof error === 'string' && error.trim()) return error
  return typeof body.message === 'string' ? body.message : ''
}

/**
 * POST 到 hub。任何非 2xx、非 JSON、或 {ok:false} 都会抛错；
 * 占位接口（404/405/501）单独归类，避免把「未实现」说成成功。
 */
async function postJson(pathname: string, payload: unknown): Promise<unknown> {
  const url = `${hubUrl()}${pathname}`
  let response: Response
  try {
    response = await fetch(url, {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        accept: 'application/json',
      },
      body: JSON.stringify(payload),
      signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    })
  } catch (error) {
    const reason = error instanceof Error ? error.message : String(error)
    throw new CliRequestError(
      'unreachable',
      `hub 不可达 ${url}（${reason}）。先运行 ag hub start。`,
    )
  }

  const text = await response.text()
  let body: unknown = null
  let validJson = false
  if (text) {
    try {
      body = JSON.parse(text) as unknown
      validJson = true
    } catch {
      validJson = false
    }
  }
  const detail = serverErrorDetail(body)

  if (response.status === 404 || response.status === 405 || response.status === 501) {
    throw new CliRequestError(
      'not_implemented',
      `${pathname} 尚未实现（HTTP ${response.status}${detail ? `：${detail}` : ''}）；命令未创建任何数据。`,
    )
  }
  if (!response.ok) {
    throw new CliRequestError(
      'rejected',
      `${pathname} 拒绝了请求（HTTP ${response.status}${detail ? `：${detail}` : ''}）。`,
    )
  }
  if (!validJson) {
    throw new CliRequestError(
      'rejected',
      `${pathname} 返回非 JSON 响应（HTTP ${response.status}），无法确认创建结果。`,
    )
  }
  if (isRecord(body) && body.ok === false) {
    throw new CliRequestError(
      'rejected',
      `${pathname} 返回失败${detail ? `：${detail}` : ''}。`,
    )
  }
  return body
}

function createdId(body: unknown): string | undefined {
  if (!isRecord(body)) return undefined
  if (typeof body.id === 'string' && body.id) return body.id
  for (const key of ['data', 'project', 'agent']) {
    const nested = body[key]
    if (isRecord(nested) && typeof nested.id === 'string' && nested.id) return nested.id
  }
  return undefined
}

function reportFailure(label: string, error: unknown): never {
  if (error instanceof CliRequestError) {
    console.error(`[ag] ${label}：${error.message}`)
    if (error.kind === 'not_implemented') {
      console.error('[ag] 这是占位命令：hub 没有对应接口，命令以非 0 退出，没有创建任何数据。')
      process.exit(3)
    }
    if (error.kind === 'unreachable') process.exit(4)
    process.exit(1)
  }
  console.error(`[ag] ${label}`, error)
  process.exit(1)
}

async function projectCreate(): Promise<void> {
  const name = rest.join(' ').trim()
  if (!name) {
    console.error('用法：ag project create <name>')
    process.exit(2)
  }
  try {
    const body = await postJson('/api/projects', { name })
    const id = createdId(body)
    console.log(`项目已创建：${name}${id ? `  id=${id}` : ''}`)
  } catch (error) {
    reportFailure('创建项目失败', error)
  }
}

async function leaderCreate(): Promise<void> {
  const name = rest.join(' ').trim()
  if (!name) {
    console.error('用法：ag leader create <name>')
    process.exit(2)
  }
  try {
    const body = await postJson('/api/agents', { name, role: 'leader' })
    const id = createdId(body)
    console.log(`leader 已创建：${name}${id ? `  id=${id}` : ''}`)
  } catch (error) {
    reportFailure('创建 leader 失败', error)
  }
}

async function main(): Promise<void> {
  if (!command || command === 'help') {
    console.log(`ag 命令：
  ag init                     初始化数据目录
  ag hub start|stop|status    hub 进程管理
  ag project create <name>    建项目：POST /api/projects
  ag leader create <name>     建 leader：POST /api/agents

接口未实现时命令会明确报错并以非 0 退出，不会假装成功。`)
    return
  }

  if (command === 'init') {
    fs.mkdirSync(path.join(config.home, 'agents'), { recursive: true })
    fs.mkdirSync(path.join(config.home, 'workspaces'), { recursive: true })
    console.log(`数据目录：${config.home}`)
    return
  }

  if (command === 'hub') {
    if (sub === 'start') return hubStart()
    if (sub === 'stop') return hubStop()
    if (sub === 'status') return hubStatus()
    console.log('用法：ag hub start|stop|status')
    return
  }

  if (command === 'project' && sub === 'create') {
    await projectCreate()
    return
  }
  if (command === 'leader' && sub === 'create') {
    await leaderCreate()
    return
  }

  console.log(`未知命令：${[command, sub].filter(Boolean).join(' ')}`)
  process.exit(2)
}

main().catch((error) => {
  console.error('[ag] 失败', error)
  process.exit(1)
})
