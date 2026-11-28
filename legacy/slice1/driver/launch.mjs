#!/usr/bin/env node
/**
 * driver/launch.mjs — start (or attach) one DSH Host for one platform agent.
 *
 * Two modes (ADR-0006):
 *   - default (`ag` profile): a headless Host — base bundle + driver plugin.
 *   - `--web` (`ag-web` profile): the same process is ALSO the `dsh web` UI, so
 *     a leader can chat with the boss in the native DSH web UI while the
 *     platform keeps delivering room envelopes over the driver plugin.
 *
 * Responsibilities (see docs/slice-1.md, docs/validation-webchat.md and
 * driver/README.md):
 *   1. prepare the agent's own `DSH_HOME` (`<agentDir>/dsh-home/`) and its own
 *      profile under that home. The profile is materialized idempotently:
 *        - default: `ag` = `dsh-base` + driver bundle (via `dsh plugin add`);
 *        - web:     `ag-web` = `dsh-base` + `dsh-web-app` (from the shipped
 *          `web` template) + driver bundle.
 *   2. build the Host command and inject the environment the plugin reads
 *      (`AG_HUB_SOCKET`, `AG_AGENT_ID`, `AG_AGENT_TOKEN`, `AG_SESSION_ID`,
 *      `AG_AGENT_DIR`, `AG_CWD`, model route, API key). Web mode appends
 *      `--no-open --host 127.0.0.1 --port <port>` and parses the printed
 *      `dsh web: http://127.0.0.1:<port>/?token=…` line.
 *   3. spawn the Host **detached** so it survives this launcher exiting, write
 *      `<agentDir>/host.pid`, and resolve once the plugin reports ready
 *      (`<agentDir>/ready.json` is written only after the hub acknowledged the
 *      plugin's `ready` frame). Web mode additionally writes
 *      `{webUrl, webPort, webToken}` into ready.json and the `ready` event.
 *   4. permissions: `<agentDir>` is 0700; ready.json / host.log / host.pid /
 *      agent.json / plugin.jsonl are 0600 (the web token appears in host.log).
 *   5. fixed port: a web Host remembers its actual port in `<agentDir>/agent.json`
 *      so the next start reuses it; a stable port keeps the browser's
 *      authority-scoped auth cookie valid across restarts (ADR-0006).
 *
 * The user's `~/.dsh` is never read or written except as the read-only source
 * of the `dsh` binary on PATH; every file this launcher owns lives under
 * `<agentDir>`.
 *
 * Module:
 *   import { launch, stopHost, ensureProfile } from './driver/launch.mjs'
 *   const run = await launch({ agentId, agentDir, hubSocket, token, web: true })
 *   console.log(run.webUrl)   // web mode only
 *   await run.stop()
 *
 * CLI (this is what hub/cli calls; it exits after ready, Host keeps running):
 *   node driver/launch.mjs --agent-id a_A --agent-dir ~/.ag/agents/A \
 *     --hub-socket ~/.ag/hub.sock --token <32hex> [--session-id <old>] [--web]
 *   node driver/launch.mjs --stop-pid <pid>
 *
 * CLI stdout is one JSON object per line:
 *   {"event":"spawned","agentId":...,"pid":...}
 *   {"event":"ready","agentId":...,"pid":...,"sessionId":...,"webUrl":...,"webPort":...,"webToken":...}
 *   {"event":"error","agentId":...,"message":...}
 */
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import net from 'node:net'
import { spawn, spawnSync } from 'node:child_process'
import { fileURLToPath, pathToFileURL } from 'node:url'

export const HERE = path.dirname(fileURLToPath(import.meta.url))
export const PLUGIN_DIR = path.join(HERE, 'plugin')
export const PROFILE = 'ag'
export const WEB_PROFILE = 'ag-web'
export const WEB_HOST = '127.0.0.1'
export const WEB_APP_BUNDLE = '@deepseek-ai/dsh-web-app'
export const PROTOCOL = 1

const MANIFEST = readJson(path.join(PLUGIN_DIR, 'package.json'))
export const BUNDLE_NAME = MANIFEST && MANIFEST.name ? MANIFEST.name : 'ag-driver-host'

const AGENT_ENV_KEYS = [
  'AG_HUB_SOCKET', 'AG_AGENT_ID', 'AG_AGENT_TOKEN', 'AG_AGENT_NAME', 'AG_SESSION_ID',
  'AG_AGENT_DIR', 'AG_CWD', 'AG_PLUGIN_LOG', 'AG_READY_FILE', 'AG_PROVIDER', 'AG_MODEL',
  'AG_RECONNECT_MIN_MS', 'AG_RECONNECT_MAX_MS', 'AG_TOOL_TIMEOUT_MS', 'AG_AGENT_RETRY_MS',
  'AG_RESUME_FALLBACK', 'AG_PLUGIN_QUIET', 'AG_WEB', 'AG_WEB_PORT', 'AG_WEB_PROFILE',
]

const READY_MARKER = 'ready.json'
const AGENT_CONFIG = 'agent.json'
const HOST_LOG = 'host.log'
const HOST_PID = 'host.pid'

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------
function readJson(file) {
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'))
  } catch {
    return null
  }
}

/** Redact secrets that must never reach launcher stderr/log lines. */
export function redactSecrets(text) {
  return String(text ?? '')
    .replace(/([?&]token=)[A-Za-z0-9_-]+/g, '$1<redacted>')
    .replace(/\bsk-[A-Za-z0-9_-]{10,}\b/g, 'sk-<redacted>')
}

/** Read the last `lines` lines of a file, optionally redacting secrets. */
function tail(file, lines = 40, options = {}) {
  try {
    const all = fs.readFileSync(file, 'utf8').trimEnd().split('\n')
    const text = all.slice(-lines).join('\n')
    return options.redact ? redactSecrets(text) : text
  } catch {
    return '<no log>'
  }
}

function isAlive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false
  try {
    process.kill(pid, 0)
    return true
  } catch (error) {
    return error && error.code === 'EPERM'
  }
}

function fileSize(file) {
  try {
    return fs.statSync(file).size
  } catch {
    return 0
  }
}

/** Read the UTF-8 text of `file` from a byte offset (used to tail host.log). */
function readTextFromOffset(file, offset = 0) {
  try {
    const buffer = fs.readFileSync(file)
    if (buffer.length <= offset) return ''
    return buffer.subarray(offset).toString('utf8')
  } catch {
    return ''
  }
}

function chmodQuiet(file, mode) {
  try {
    fs.chmodSync(file, mode)
  } catch {
    /* best effort: some filesystems reject chmod */
  }
}

/** Atomic JSON write with an explicit file mode (ready.json / agent.json). */
function atomicWriteJson(file, value, mode = 0o600) {
  const tmp = `${file}.tmp-${process.pid}-${Date.now()}`
  fs.writeFileSync(tmp, `${JSON.stringify(value, null, 2)}\n`, { mode })
  fs.renameSync(tmp, file)
  chmodQuiet(file, mode)
}

function readCredentialFile(file) {
  try {
    const text = fs.readFileSync(file, 'utf8')
    // `~/.dsh/.credentials.yaml` is `DEEPSEEK_API_KEY: sk-…`; accept a JSON-ish
    // `"DEEPSEEK_API_KEY": "sk-…"` shape too. The key only ever enters the
    // child process env — never a log, never the ready marker.
    const match = text.match(/DEEPSEEK_API_KEY["']?\s*[:=]\s*["']?([^\s"'#,]+)/)
    return match ? match[1] : ''
  } catch {
    return ''
  }
}

// ---------------------------------------------------------------------------
// agent directory: permissions + per-agent launch config
// ---------------------------------------------------------------------------
/**
 * Create/repair the agent directory permissions: dir 0700, sensitive files 0600.
 * The web token is printed by the Host into `host.log`, so this is not cosmetic.
 * @param {string} agentDir
 * @param {object} [options] - { extraFiles: string[] } names inside agentDir
 */
export function secureAgentPaths(agentDir, options = {}) {
  fs.mkdirSync(agentDir, { recursive: true, mode: 0o700 })
  chmodQuiet(agentDir, 0o700)
  const names = [READY_MARKER, AGENT_CONFIG, HOST_LOG, HOST_PID, 'plugin.jsonl', ...(options.extraFiles || [])]
  for (const name of names) {
    const file = path.join(agentDir, name)
    try {
      if (fs.existsSync(file)) chmodQuiet(file, 0o600)
    } catch {
      /* ignore */
    }
  }
}

/** Read `<agentDir>/agent.json` (driver-owned launch config; unknown keys kept). */
export function readAgentConfig(agentDir) {
  const record = readJson(path.join(agentDir, AGENT_CONFIG))
  return record && typeof record === 'object' && !Array.isArray(record) ? record : {}
}

/** Merge a patch into `<agentDir>/agent.json` atomically with mode 0600. */
export function writeAgentConfig(agentDir, patch) {
  const file = path.join(agentDir, AGENT_CONFIG)
  const merged = { ...readAgentConfig(agentDir), ...patch }
  atomicWriteJson(file, merged, 0o600)
  return merged
}

/**
 * Resolve the web port: explicit flag > saved per-agent config > random 0.
 * `0` means "let the OS pick"; the actual port is persisted after startup so a
 * restart reuses it (fixed port keeps the browser auth cookie valid).
 * @returns {{port:number, source:'flag'|'agent-config'|'random'}}
 */
export function resolveWebPort({ webPort, agentDir, config } = {}) {
  let explicit
  if (webPort !== undefined && webPort !== null && webPort !== '') {
    if (typeof webPort === 'boolean') throw new Error('launch: --web-port needs a number (0 = random)')
    explicit = Number(webPort)
    if (!Number.isInteger(explicit) || explicit < 0 || explicit > 65535) {
      throw new Error(`launch: invalid web port ${String(webPort)} (expected 0-65535)`)
    }
    return { port: explicit, source: 'flag' }
  }
  const record = config || readAgentConfig(agentDir)
  const saved = Number(record.webPort)
  if (Number.isInteger(saved) && saved > 0 && saved <= 65535) return { port: saved, source: 'agent-config' }
  return { port: 0, source: 'random' }
}

/** Check whether a loopback TCP port can be bound right now. */
export function portIsFree(port, host = WEB_HOST) {
  if (!Number.isInteger(port) || port <= 0) return Promise.resolve(true)
  return new Promise((resolve) => {
    const server = net.createServer()
    let settled = false
    const done = (free) => {
      if (settled) return
      settled = true
      try {
        server.close()
      } catch {
        /* ignore */
      }
      resolve(free)
    }
    server.once('error', () => done(false))
    server.once('listening', () => done(true))
    try {
      server.listen(port, host)
    } catch {
      done(false)
    }
  })
}

// ---------------------------------------------------------------------------
// web startup line + ready marker merging
// ---------------------------------------------------------------------------
/**
 * Parse the `dsh web: http://127.0.0.1:<port>/?token=<token>` startup line.
 * @param {string} text - host output (usually tailed from host.log)
 * @returns {{url:string, port:number, token:string}|null}
 */
export function parseWebStartup(text) {
  const match = String(text ?? '').match(/dsh web:\s*(\S+)/)
  if (!match) return null
  let url
  try {
    url = new URL(match[1])
  } catch {
    return null
  }
  const hostname = url.hostname.replace(/^\[|\]$/g, '')
  if (!['127.0.0.1', 'localhost', '::1'].includes(hostname)) return null
  const port = Number(url.port)
  const token = url.searchParams.get('token') || ''
  if (!Number.isInteger(port) || port <= 0 || !token) return null
  return { url: url.toString(), port, token }
}

/**
 * Merge the parsed web entry point into `<agentDir>/ready.json` (mode 0600).
 * The plugin owns the file; the launcher adds the web fields it alone can know.
 * @returns {object} the merged ready record
 */
export function mergeWebIntoReadyFile(readyFile, webInfo) {
  const record = readJson(readyFile)
  if (!record) throw new Error(`launch: ready marker disappeared before web fields could be merged: ${readyFile}`)
  const merged = {
    ...record,
    web: true,
    webUrl: webInfo.url,
    webPort: webInfo.port,
    webToken: webInfo.token,
  }
  atomicWriteJson(readyFile, merged, 0o600)
  return merged
}

// ---------------------------------------------------------------------------
// dsh binary / profile bootstrap
// ---------------------------------------------------------------------------
/** Resolve the CLI binary without touching the user's DSH_HOME. */
export function resolveDshBin(options = {}) {
  const candidate = options.dshBin || process.env.DSH_BIN || 'dsh'
  if (candidate.includes('/')) return candidate
  const found = spawnSync('sh', ['-c', `command -v ${candidate}`], { encoding: 'utf8' })
  const resolved = (found.stdout || '').trim()
  return resolved || candidate
}

/** Run one `dsh` subcommand with an isolated DSH_HOME and capture its output. */
function runDsh(dshBin, args, env, options = {}) {
  const result = spawnSync(dshBin, args, {
    env,
    encoding: 'utf8',
    timeout: options.timeoutMs || 180000,
    maxBuffer: 16 * 1024 * 1024,
  })
  return {
    args,
    status: result.status,
    signal: result.signal,
    stdout: result.stdout || '',
    stderr: result.stderr || '',
    error: result.error ? String(result.error.message || result.error) : null,
  }
}

/** Environment for profile-management commands: isolated DSH_HOME, no user profile. */
function profileEnv(dshHome) {
  const env = { ...process.env }
  delete env.DSH_PROFILE
  delete env.DSH_PROFILE_DIR
  delete env.DSH_AGENT_PRESET
  delete env.DSH_PERMISSION_MODE
  env.DSH_HOME = dshHome
  env.DSH_AGENTS_HOME = path.join(dshHome, 'agents-home')
  return env
}

// ---------------------------------------------------------------------------
// options
// ---------------------------------------------------------------------------
/**
 * Normalize launch options (module call) from `options` then environment.
 * @param {object} options - { agentId, agentDir, hubSocket, token, agentName,
 *   sessionId, cwd, profile, web, webPort, webProfile, dshHome, provider, model,
 *   permissionMode, dshBin, apiKey, credentialsFile, timeoutMs, logger,
 *   onSpawn, env }
 */
export function normalizeOptions(options = {}) {
  const env = process.env
  const agentId = options.agentId || env.AG_AGENT_ID || ''
  const agentDirRaw = options.agentDir || env.AG_AGENT_DIR || ''
  const hubSocketRaw = options.hubSocket || env.AG_HUB_SOCKET
    || path.join(env.AG_HOME || path.join(os.homedir(), '.ag'), 'hub.sock')
  const token = options.token || env.AG_AGENT_TOKEN || ''
  const agentDir = agentDirRaw ? path.resolve(agentDirRaw) : ''
  const dshHome = path.resolve(options.dshHome || path.join(agentDir || process.cwd(), 'dsh-home'))
  const profile = options.profile || env.AG_DRIVER_PROFILE || PROFILE
  const credentialsFile = options.credentialsFile || env.AG_CREDENTIALS_FILE || ''
  const web = options.web !== undefined
    ? Boolean(options.web)
    : env.AG_WEB === '1' || env.AG_WEB === 'true'
  const webProfile = options.webProfile || env.AG_WEB_PROFILE || WEB_PROFILE
  const webPortRaw = options.webPort !== undefined && options.webPort !== null && options.webPort !== ''
    ? options.webPort
    : (env.AG_WEB_PORT !== undefined && env.AG_WEB_PORT !== '' ? env.AG_WEB_PORT : undefined)
  const effectiveProfile = web ? webProfile : profile
  const effectiveProfileDir = path.join(dshHome, 'profiles', effectiveProfile)
  return {
    agentId,
    agentName: options.agentName || env.AG_AGENT_NAME || agentId,
    agentDir,
    hubSocket: path.resolve(hubSocketRaw),
    token,
    sessionId: options.sessionId || env.AG_SESSION_ID || '',
    cwd: path.resolve(options.cwd || env.AG_CWD || (agentDir ? path.join(agentDir, 'work') : process.cwd())),
    dshHome,
    profile,
    profileDir: effectiveProfileDir,
    web,
    webPort: webPortRaw,
    webProfile,
    provider: options.provider || env.AG_PROVIDER || '',
    model: options.model || env.AG_MODEL || '',
    permissionMode: options.permissionMode || '',
    dshBin: resolveDshBin(options),
    apiKey: options.apiKey || env.DEEPSEEK_API_KEY || (credentialsFile ? readCredentialFile(credentialsFile) : ''),
    credentialsFile,
    timeoutMs: Number(options.timeoutMs) > 0 ? Number(options.timeoutMs) : 180000,
    logger: typeof options.logger === 'function' ? options.logger : () => {},
    onSpawn: typeof options.onSpawn === 'function' ? options.onSpawn : () => {},
    baseEnv: options.env || process.env,
    readyFile: path.join(agentDir, READY_MARKER),
    hostLog: path.join(agentDir, HOST_LOG),
    hostPidFile: path.join(agentDir, HOST_PID),
    agentConfigFile: path.join(agentDir, AGENT_CONFIG),
  }
}

/** Build the Host process environment: isolated DSH_HOME plus the plugin's AG_* contract. */
export function buildHostEnv(settings) {
  const env = { ...settings.baseEnv }
  // Never inherit the launching shell's DSH/user profile selection.
  for (const key of ['DSH_PROFILE', 'DSH_PROFILE_DIR', 'DSH_AGENT_PRESET', 'DSH_PERMISSION_MODE']) delete env[key]
  // Never inherit another agent's driver variables.
  for (const key of AGENT_ENV_KEYS) delete env[key]
  env.DSH_HOME = settings.dshHome
  env.DSH_AGENTS_HOME = path.join(settings.dshHome, 'agents-home')
  env.AG_HUB_SOCKET = settings.hubSocket
  env.AG_AGENT_ID = settings.agentId
  env.AG_AGENT_NAME = settings.agentName
  env.AG_AGENT_TOKEN = settings.token
  env.AG_AGENT_DIR = settings.agentDir
  env.AG_CWD = settings.cwd
  env.AG_PLUGIN_LOG = path.join(settings.agentDir, 'plugin.jsonl')
  env.AG_READY_FILE = path.join(settings.agentDir, READY_MARKER)
  if (settings.sessionId) env.AG_SESSION_ID = settings.sessionId
  if (settings.provider) env.AG_PROVIDER = settings.provider
  if (settings.model) env.AG_MODEL = settings.model
  if (settings.permissionMode) env.DSH_PERMISSION_MODE = settings.permissionMode
  if (settings.apiKey) env.DEEPSEEK_API_KEY = settings.apiKey
  return env
}

/**
 * Build the `dsh` argv for this launch.
 * Web mode: `--profile ag-web --no-open --host 127.0.0.1 --port <port>`.
 */
export function buildDshArgs(settings, webPort = null) {
  if (!settings.web) return ['--profile', settings.profile]
  const port = webPort === null || webPort === undefined ? 0 : webPort
  return ['--profile', settings.webProfile, '--no-open', '--host', WEB_HOST, '--port', String(port)]
}

// ---------------------------------------------------------------------------
// profile bootstrap (idempotent)
// ---------------------------------------------------------------------------
/**
 * Ensure the agent's isolated profile exists and contains the required bundles.
 *   - default: `ag`   = dsh-base + driver bundle
 *   - web:     `ag-web` = dsh-base + dsh-web-app (from the shipped `web`
 *               template, created only when the profile is absent) + driver bundle
 * Idempotent: a profile already listing every required bundle is left untouched.
 * @returns {{profile:string, profileDir:string, existed:boolean, created:boolean,
 *   installed:boolean, bundleNames:string[], logs:string[]}}
 */
export function ensureProfile(settings) {
  const web = settings.web === true
  const profileName = web ? settings.webProfile : settings.profile
  const profileDir = path.join(settings.dshHome, 'profiles', profileName)
  const manifestPath = path.join(profileDir, 'package.json')
  const env = profileEnv(settings.dshHome)
  const logs = []
  const log = (line) => {
    logs.push(line)
    settings.logger(line)
  }
  fs.mkdirSync(path.join(settings.dshHome, 'agents-home'), { recursive: true })
  const bundlesOf = (manifest) => (manifest && manifest.dsh && manifest.dsh.profile && Array.isArray(manifest.dsh.profile.bundles)
    ? manifest.dsh.profile.bundles
    : [])
  const required = web ? [WEB_APP_BUNDLE, BUNDLE_NAME] : [BUNDLE_NAME]
  const missingFrom = (manifest) => required.filter((bundle) => !bundlesOf(manifest).includes(bundle))
  const before = readJson(manifestPath)
  if (before && missingFrom(before).length === 0) {
    log(`profile ${profileName} already has ${required.join(' + ')} (${profileDir})`)
    return { profile: profileName, profileDir, existed: true, created: false, installed: false, bundleNames: bundlesOf(before), logs }
  }
  const existed = Boolean(before)
  let created = false
  if (!before) {
    if (web) {
      // Boot-free template materialization: this REPLACES a same-named profile,
      // so it must only run when the profile does not exist yet.
      const init = runDsh(settings.dshBin, [profileName, '--from-default-profile', 'web', '--dump-config'], env)
      if (init.error) throw new Error(`cannot run dsh (${settings.dshBin}): ${init.error}; set DSH_BIN or --dsh-bin`)
      log(`init web profile ${profileName} from shipped web template: exit=${init.status}`)
      if (init.status !== 0) {
        throw new Error(`dsh ${profileName} --from-default-profile web --dump-config failed (exit ${init.status}):\n${init.stdout}\n${init.stderr}`)
      }
      created = true
    } else {
      const init = runDsh(settings.dshBin, ['plugin', '--profile', profileName, 'list'], env)
      if (init.error) throw new Error(`cannot run dsh (${settings.dshBin}): ${init.error}; set DSH_BIN or --dsh-bin`)
      log(`init profile ${profileName}: exit=${init.status} ${(init.stdout || '').trim().split('\n').slice(-2).join(' | ')}`)
      if (init.status !== 0) {
        throw new Error(`dsh plugin --profile ${profileName} list failed (exit ${init.status}):\n${init.stdout}\n${init.stderr}`)
      }
      created = true
    }
  }
  const afterInit = readJson(manifestPath)
  if (!afterInit) throw new Error(`profile ${profileName} was not created at ${profileDir}`)
  if (web && !bundlesOf(afterInit).includes(WEB_APP_BUNDLE)) {
    throw new Error(
      `profile ${profileName} exists but is not a web profile (missing ${WEB_APP_BUNDLE}); `
      + `remove ${profileDir} and retry, or pass --web-profile <name>`,
    )
  }
  let installed = false
  if (!bundlesOf(afterInit).includes(BUNDLE_NAME)) {
    const add = runDsh(settings.dshBin, ['plugin', '--profile', profileName, 'add', PLUGIN_DIR], env)
    if (add.error) throw new Error(`cannot run dsh (${settings.dshBin}): ${add.error}; set DSH_BIN or --dsh-bin`)
    log(`install ${BUNDLE_NAME} into ${profileName}: exit=${add.status}`)
    if (add.status !== 0) {
      throw new Error(`dsh plugin --profile ${profileName} add ${PLUGIN_DIR} failed (exit ${add.status}):\n${add.stdout}\n${add.stderr}`)
    }
    installed = true
  }
  const after = readJson(manifestPath)
  const bundleNames = bundlesOf(after)
  const missing = required.filter((bundle) => !bundleNames.includes(bundle))
  if (missing.length > 0) {
    throw new Error(`profile ${profileName} is missing bundles ${JSON.stringify(missing)} after install; bundles=${JSON.stringify(bundleNames)}`)
  }
  return { profile: profileName, profileDir, existed, created, installed, bundleNames, logs }
}

// ---------------------------------------------------------------------------
// startup wait / stop
// ---------------------------------------------------------------------------
/**
 * Wait until the plugin's ready marker (and, in web mode, the `dsh web:` line)
 * appear. Throws with a redacted host.log tail when the Host dies or times out.
 */
async function waitForStartup(settings, child, hostLogStart) {
  const deadline = Date.now() + settings.timeoutMs
  let ready = null
  let web = null
  for (;;) {
    if (child.exitCode !== null || child.signalCode !== null) {
      throw new Error(
        `dsh Host exited before ready (code=${child.exitCode}, signal=${child.signalCode}); `
        + `host.log tail:\n${tail(settings.hostLog, 60, { redact: settings.web })}`,
      )
    }
    if (!ready) {
      const record = readJson(settings.readyFile)
      if (record && record.agentId === settings.agentId
        && (record.pid === child.pid || record.pid === undefined)) ready = record
    }
    if (settings.web && !web) {
      web = parseWebStartup(readTextFromOffset(settings.hostLog, hostLogStart))
    }
    if (ready && (!settings.web || web)) return { ready, web }
    if (Date.now() > deadline) {
      const missing = []
      if (!ready) missing.push(`ready marker ${settings.readyFile} (is the hub listening on ${settings.hubSocket}?)`)
      if (settings.web && !web) missing.push(`web startup line in ${settings.hostLog}`)
      throw new Error(
        `timed out after ${settings.timeoutMs}ms waiting for ${missing.join(' and ')}; `
        + `host.log tail:\n${tail(settings.hostLog, 60, { redact: settings.web })}`,
      )
    }
    await sleep(50)
  }
}

/**
 * Terminate a Host process politely, escalating to SIGKILL.
 * @param {number} pid - Host pid (from launch or `<agentDir>/host.pid`).
 * @param {object} [options] - { timeoutMs, logger }
 * @returns {Promise<'sigterm'|'sigkill'|'not-running'>}
 */
export async function stopHost(pid, options = {}) {
  const timeoutMs = Number(options.timeoutMs) > 0 ? Number(options.timeoutMs) : 10000
  const logger = typeof options.logger === 'function' ? options.logger : () => {}
  if (!isAlive(pid)) return 'not-running'
  try {
    process.kill(pid, 'SIGTERM')
  } catch {
    return 'not-running'
  }
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (!isAlive(pid)) return 'sigterm'
    await sleep(50)
  }
  logger(`host pid=${pid} did not exit within ${timeoutMs}ms after SIGTERM; sending SIGKILL`)
  try {
    process.kill(pid, 'SIGKILL')
  } catch {
    return 'sigterm'
  }
  const hardDeadline = Date.now() + 3000
  while (Date.now() < hardDeadline) {
    if (!isAlive(pid)) break
    await sleep(50)
  }
  return 'sigkill'
}

// ---------------------------------------------------------------------------
// launch
// ---------------------------------------------------------------------------
/**
 * Start one DSH Host for one agent.
 * @param {object} options - see normalizeOptions().
 * @returns {Promise<{agentId:string, agentName:string, pid:number, sessionId:string,
 *   resumed:boolean, recovery:object|null, ready:object, readyFile:string,
 *   hostLog:string, hostPidFile:string, agentConfigFile:string, dshHome:string,
 *   profile:string, profileDir:string, profileInstalled:boolean, profileCreated:boolean,
 *   web:boolean, webUrl:string|null, webPort:number|null, webToken:string|null,
 *   webProfile:string|null, portSource:string|null,
 *   child:import('node:child_process').ChildProcess, stop:()=>Promise<string>}>}
 */
export async function launch(options = {}) {
  const settings = normalizeOptions(options)
  if (!settings.agentId) throw new Error('launch: agentId is required (--agent-id / AG_AGENT_ID)')
  if (!settings.agentDir) throw new Error('launch: agentDir is required (--agent-dir / AG_AGENT_DIR)')
  if (!settings.token) throw new Error('launch: token is required (--token / AG_AGENT_TOKEN)')
  if (settings.hubSocket.length > 103) {
    settings.logger(`warning: unix socket path is ${settings.hubSocket.length} bytes (macOS limit ~104): ${settings.hubSocket}`)
  }
  // 0700 dir / 0600 sensitive files (web mode puts the auth token in host.log).
  secureAgentPaths(settings.agentDir)
  fs.mkdirSync(settings.cwd, { recursive: true })
  fs.mkdirSync(settings.dshHome, { recursive: true })
  // A stale marker from an earlier Host must never satisfy this launch.
  fs.rmSync(settings.readyFile, { force: true })

  const profile = ensureProfile(settings)

  // Web plan: resolve the port BEFORE spawning and fail fast on a busy fixed port.
  let webPlan = null
  if (settings.web) {
    webPlan = resolveWebPort({ webPort: settings.webPort, agentDir: settings.agentDir })
    if (webPlan.port > 0 && !(await portIsFree(webPlan.port))) {
      throw new Error(
        `launch: web port ${webPlan.port} is already in use `
        + `(source=${webPlan.source}); stop the old Host first (node driver/launch.mjs --stop-pid <pid>) or pass another --web-port`,
      )
    }
  }

  const env = buildHostEnv(settings)
  const args = buildDshArgs(settings, webPlan ? webPlan.port : null)
  const hostLogStart = fileSize(settings.hostLog)
  const outFd = fs.openSync(settings.hostLog, 'a', 0o600)
  chmodQuiet(settings.hostLog, 0o600)
  let child
  try {
    child = spawn(settings.dshBin, args, {
      cwd: settings.agentDir,
      env,
      // Detached + file stdio: the Host must outlive this launcher process,
      // because hub/cli starts the launcher in the background and exits.
      detached: true,
      stdio: ['ignore', outFd, outFd],
    })
  } finally {
    fs.closeSync(outFd)
  }
  if (!child || child.pid === undefined) {
    throw new Error(`launch: failed to spawn ${settings.dshBin} ${args.join(' ')}`)
  }
  child.unref()
  fs.writeFileSync(settings.hostPidFile, `${child.pid}\n`, { mode: 0o600 })
  chmodQuiet(settings.hostPidFile, 0o600)
  settings.logger(`spawned dsh ${args.join(' ')} pid=${child.pid} dshHome=${settings.dshHome}`)
  settings.onSpawn({
    pid: child.pid,
    agentId: settings.agentId,
    agentDir: settings.agentDir,
    dshHome: settings.dshHome,
    web: settings.web === true,
    webPort: webPlan ? webPlan.port : null,
  })

  let started
  try {
    started = await waitForStartup(settings, child, hostLogStart)
  } catch (error) {
    const stopped = await stopHost(child.pid, { logger: settings.logger })
    error.message = `${redactSecrets(error.message)}\ncleanup: stopped host pid=${child.pid} (${stopped})`
    settings.logger(`launch failed: ${error.message}`)
    throw error
  }

  let ready = started.ready
  let web = null
  if (settings.web) {
    web = started.web
    ready = mergeWebIntoReadyFile(settings.readyFile, web)
    writeAgentConfig(settings.agentDir, {
      web: true,
      webProfile: settings.webProfile,
      webPort: web.port,
      updatedAt: new Date().toISOString(),
    })
    settings.logger(`web ready port=${web.port} (portSource=${webPlan.source}) url=${redactSecrets(web.url)}`)
  }
  settings.logger(`ready pid=${child.pid} session=${ready.sessionId} resumed=${ready.resumed === true}`)
  return {
    agentId: settings.agentId,
    agentName: settings.agentName,
    pid: child.pid,
    sessionId: ready.sessionId,
    resumed: ready.resumed === true,
    recovery: ready.recovery || null,
    ready,
    readyFile: settings.readyFile,
    hostLog: settings.hostLog,
    hostPidFile: settings.hostPidFile,
    agentConfigFile: settings.agentConfigFile,
    dshHome: settings.dshHome,
    profile: profile.profile,
    profileDir: profile.profileDir,
    profileInstalled: profile.installed,
    profileCreated: profile.created,
    web: settings.web === true,
    webUrl: web ? web.url : null,
    webPort: web ? web.port : null,
    webToken: web ? web.token : null,
    webProfile: settings.web ? settings.webProfile : null,
    portSource: webPlan ? webPlan.source : null,
    child,
    stop: () => stopHost(child.pid, { logger: settings.logger }),
  }
}

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------
function parseArgs(argv) {
  const args = {}
  const flags = new Set(['foreground', 'dry-run', 'help', 'e2e', 'web'])
  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i]
    if (!token.startsWith('--')) continue
    const eq = token.indexOf('=')
    const key = (eq >= 0 ? token.slice(2, eq) : token.slice(2))
    if (eq >= 0) {
      args[key] = token.slice(eq + 1)
      continue
    }
    if (flags.has(key)) {
      args[key] = true
      continue
    }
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

const USAGE = `Usage:
  node driver/launch.mjs --agent-id <id> --agent-dir <dir> --hub-socket <sock> --token <token> [options]
  node driver/launch.mjs --stop-pid <pid>

Options:
  --session-id <id>       resume this persisted DSH session instead of creating one
  --agent-name <name>     display name (diagnostics only)
  --cwd <dir>             session cwd (default <agent-dir>/work)
  --provider <id>         model provider route (default: DSH profile default)
  --model <id>            model id (default: DSH profile default)
  --permission-mode <m>   DSH_PERMISSION_MODE for the Host (default: DSH default)
  --profile <name>        isolated profile name for headless mode (default: ag)
  --web                   boot the Host as the dsh web UI too (profile ag-web, ADR-0006)
  --web-port <port>       fixed loopback port for --web (default: saved in
                          <agent-dir>/agent.json, else 0 = OS-picked and then saved;
                          a fixed port keeps the browser auth cookie valid on restart)
  --web-profile <name>    web profile name (default: ag-web)
  --dsh-home <dir>        isolated DSH_HOME (default <agent-dir>/dsh-home)
  --dsh-bin <path>        dsh binary (default DSH_BIN or \`dsh\` on PATH)
  --credentials-file <f>  read DEEPSEEK_API_KEY from this file (opt-in; AG_CREDENTIALS_FILE also works)
  --timeout-ms <ms>       ready timeout (default 180000)
  --foreground            stay alive and supervise the Host after ready
  --dry-run               print the resolved launch plan (secrets redacted) and exit
  --help                  this text

Environment fallbacks: AG_HUB_SOCKET AG_AGENT_ID AG_AGENT_TOKEN AG_AGENT_NAME
AG_SESSION_ID AG_CWD AG_AGENT_DIR AG_PROVIDER AG_MODEL AG_HOME AG_WEB AG_WEB_PORT
AG_WEB_PROFILE DSH_BIN

Web mode stdout: the ready event carries webUrl / webPort / webToken; the same
fields are merged into <agent-dir>/ready.json (mode 0600). The token never
appears in launcher stderr lines or plugin.jsonl — only in host.log (0600).
`

/** Machine-readable CLI entry. Exits after the Host is ready; the Host stays up. */
export async function main(argv = process.argv.slice(2)) {
  const args = parseArgs(argv)
  if (args.help) {
    process.stdout.write(`${USAGE}\n`)
    return 0
  }
  const emit = (payload) => process.stdout.write(`${JSON.stringify(payload)}\n`)
  const logger = (line) => process.stderr.write(`[launch] ${redactSecrets(line)}\n`)
  if (args['stop-pid']) {
    const pid = Number(args['stop-pid'])
    if (!Number.isInteger(pid) || pid <= 0) {
      emit({ event: 'error', message: `invalid --stop-pid ${String(args['stop-pid'])}` })
      return 2
    }
    const result = await stopHost(pid, { logger })
    emit({ event: 'stopped', pid, result })
    return 0
  }
  const options = {
    agentId: args['agent-id'] || process.env.AG_AGENT_ID,
    agentDir: args['agent-dir'] || process.env.AG_AGENT_DIR,
    hubSocket: args['hub-socket'] || process.env.AG_HUB_SOCKET,
    token: args.token || process.env.AG_AGENT_TOKEN,
    agentName: args['agent-name'] || process.env.AG_AGENT_NAME,
    sessionId: args['session-id'],
    cwd: args.cwd,
    provider: args.provider,
    model: args.model,
    permissionMode: args['permission-mode'],
    profile: args.profile,
    web: args.web === true || process.env.AG_WEB === '1' || process.env.AG_WEB === 'true',
    webPort: args['web-port'] !== undefined ? args['web-port'] : process.env.AG_WEB_PORT,
    webProfile: args['web-profile'] || process.env.AG_WEB_PROFILE,
    dshHome: args['dsh-home'],
    dshBin: args['dsh-bin'],
    credentialsFile: args['credentials-file'] || process.env.AG_CREDENTIALS_FILE,
    timeoutMs: args['timeout-ms'],
    logger,
    onSpawn: (info) => emit({
      event: 'spawned',
      agentId: info.agentId,
      pid: info.pid,
      agentDir: info.agentDir,
      dshHome: info.dshHome,
      web: info.web === true,
      webPort: info.webPort ?? null,
    }),
  }
  try {
    const settings = normalizeOptions(options)
    if (args['dry-run']) {
      const webPlan = settings.web ? resolveWebPort({ webPort: settings.webPort, agentDir: settings.agentDir }) : null
      const env = buildHostEnv(settings)
      const redacted = { ...env }
      redacted.AG_AGENT_TOKEN = '<redacted>'
      redacted.DEEPSEEK_API_KEY = env.DEEPSEEK_API_KEY ? '<redacted>' : undefined
      emit({
        event: 'dry-run',
        command: [settings.dshBin, ...buildDshArgs(settings, webPlan ? webPlan.port : null)],
        cwd: settings.agentDir,
        dshHome: settings.dshHome,
        profile: settings.web ? settings.webProfile : settings.profile,
        profileDir: settings.profileDir,
        pluginDir: PLUGIN_DIR,
        web: settings.web === true,
        webPort: webPlan ? webPlan.port : null,
        webPortSource: webPlan ? webPlan.source : null,
        env: redacted,
      })
      return 0
    }
    const started = await launch(options)
    emit({
      event: 'ready',
      agentId: started.agentId,
      agentName: started.agentName,
      pid: started.pid,
      sessionId: started.sessionId,
      resumed: started.resumed,
      recovery: started.recovery,
      dshHome: started.dshHome,
      profile: started.profile,
      profileDir: started.profileDir,
      profileInstalled: started.profileInstalled,
      readyFile: started.readyFile,
      hostLog: started.hostLog,
      web: started.web,
      ...(started.web ? {
        webUrl: started.webUrl,
        webPort: started.webPort,
        webToken: started.webToken,
        webProfile: started.webProfile,
        webPortSource: started.portSource,
      } : {}),
    })
    if (args.foreground) {
      // Stay attached so a supervisor can stop the Host with Ctrl-C/SIGTERM.
      logger(`foreground: host pid=${started.pid}; waiting for signal`)
      await new Promise((resolve) => {
        const shutdown = async () => {
          logger('stopping host')
          await started.stop()
          resolve()
        }
        process.once('SIGINT', shutdown)
        process.once('SIGTERM', shutdown)
      })
    }
    return 0
  } catch (error) {
    const message = redactSecrets(String(error && error.message ? error.message : error))
    emit({ event: 'error', agentId: options.agentId || null, message })
    logger(message)
    return 1
  }
}

const isMain = process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url
if (isMain) {
  main().then((code) => {
    process.exitCode = code
  }).catch((error) => {
    console.error(`[launch] fatal: ${error && error.stack ? error.stack : error}`)
    process.exitCode = 1
  })
}
