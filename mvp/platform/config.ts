// 平台底座：数据根目录、端口、socket 路径与运行环境配置。
//
// 环境变量（全部可选）：
//   AG_HOME    数据根目录，默认 ~/.agent-groups
//   AG_PORT    hub HTTP 端口，默认 4517
//   AG_HOST    监听地址，默认 127.0.0.1（只监听本机）
//   AG_SOCKET  hub unix socket；相对路径按 AG_HOME 解析，默认 <AG_HOME>/hub.sock
//   AG_MODEL   模型路由（M1 只存储，不读取使用）
//   AG_DSH_BIN DSH 可执行文件（M1 只存储，不读取使用）
import fs from 'node:fs'
import { fileURLToPath } from 'node:url'
import os from 'node:os'
import path from 'node:path'

export interface PlatformConfig {
  home: string
  dbPath: string
  socketPath: string
  pidPath: string
  logPath: string
  host: string
  port: number
  webDist: string
  /** AG_MODEL；M1 仅存储，业务读取方由 agent 线接入。 */
  credentialsFile: string
  profilePatch: string
  apiKeyEnvName: string
  permissionMode: string
  skillsDir: string
  model: string
  /** curator 自动触发开关（手动接口不受影响）。 */
  curatorEnabled: boolean
  /** curator 使用的模型路由，默认沿用 AG_MODEL。 */
  curatorModel: string
  /** curator 读 key 的环境变量名（pi-ai 侧需要 OPENCODE_API_KEY）。 */
  curatorApiKeyEnv: string
  curatorMaxInputBytes: number
  /** AG_DSH_BIN；M1 仅存储，拉起 Host 时使用。 */
  dshBin: string
  agentsDir: string
  workspacesDir: string
  projectsDir: string
  logsDir: string
}

export const DEFAULT_HOME_NAME = '.agent-groups'
export const DEFAULT_HOST = '127.0.0.1'
export const DEFAULT_PORT = 4517
export const DEFAULT_MODEL = ''
export const DEFAULT_DSH_BIN = 'dsh'

/** 数据根目录下必须存在的子目录（对齐 docs/design-config.md 的布局）。 */
export const HOME_SUBDIRS = ['agents', 'workspaces', 'projects', 'roles', 'skills', 'logs'] as const

/** 建好数据根目录与固定子目录；幂等。 */
export function ensureHomeDirs(home: string): void {
  fs.mkdirSync(home, { recursive: true })
  for (const name of HOME_SUBDIRS) {
    fs.mkdirSync(path.join(home, name), { recursive: true })
  }
}

function expandHome(value: string): string {
  if (value === '~') return os.homedir()
  if (value.startsWith('~/')) return path.join(os.homedir(), value.slice(2))
  return value
}

/** 解析 AG_PORT；非法值直接报错，避免 hub 悄悄监听错端口。0 表示随机端口。 */
export function parsePort(value: string | undefined, fallback: number = DEFAULT_PORT): number {
  if (value === undefined || value.trim() === '') return fallback
  const port = Number(value)
  if (!Number.isInteger(port) || port < 0 || port > 65535) {
    throw new Error(`[config] AG_PORT 非法：${JSON.stringify(value)}（应为 0–65535 的整数）`)
  }
  return port
}

function resolveSocketPath(home: string, value: string | undefined): string {
  const raw = value?.trim()
  if (!raw) return path.join(home, 'hub.sock')
  const expanded = expandHome(raw)
  return path.isAbsolute(expanded) ? expanded : path.resolve(home, expanded)
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): PlatformConfig {
  const home = path.resolve(expandHome(env.AG_HOME?.trim() || path.join(os.homedir(), DEFAULT_HOME_NAME)))
  ensureHomeDirs(home)

  const socketPath = resolveSocketPath(home, env.AG_SOCKET)
  fs.mkdirSync(path.dirname(socketPath), { recursive: true })

  return {
    home,
    dbPath: path.join(home, 'hub.db'),
    socketPath,
    pidPath: path.join(home, 'hub.pid'),
    logPath: path.join(home, 'logs', 'hub.log'),
    host: env.AG_HOST?.trim() || DEFAULT_HOST,
    port: parsePort(env.AG_PORT),
    webDist: path.resolve(import.meta.dirname, '..', 'web', 'dist'),
    credentialsFile: env.AG_CREDENTIALS_FILE ? path.resolve(env.AG_CREDENTIALS_FILE) : '',
    profilePatch: env.AG_PROFILE_PATCH ? path.resolve(env.AG_PROFILE_PATCH) : '',
    apiKeyEnvName: env.AG_API_KEY_ENV?.trim() || 'OPENCODE_GO_API_KEY',
    permissionMode: env.AG_PERMISSION_MODE?.trim() || 'danger-full-access',
    curatorEnabled: env.AG_CURATOR_ENABLED === '1',
    curatorModel: env.AG_CURATOR_MODEL?.trim() || '',
    curatorApiKeyEnv: env.AG_CURATOR_API_KEY_ENV?.trim() || 'OPENCODE_API_KEY',
    curatorMaxInputBytes: Math.max(4096, Number(env.AG_CURATOR_MAX_INPUT_BYTES ?? 24000) || 24000),
    skillsDir: env.AG_SKILLS_DIR
      ? path.resolve(env.AG_SKILLS_DIR)
      : path.resolve(fileURLToPath(new URL('..', import.meta.url)), 'skills'),
    model: env.AG_MODEL?.trim() || DEFAULT_MODEL,
    dshBin: env.AG_DSH_BIN?.trim() || DEFAULT_DSH_BIN,
    agentsDir: path.join(home, 'agents'),
    workspacesDir: path.join(home, 'workspaces'),
    projectsDir: path.join(home, 'projects'),
    logsDir: path.join(home, 'logs'),
  }
}
