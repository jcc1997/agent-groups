// Plugin settings: bundle-row `config` wins, then AG_* environment variables.
//
// The hub launches one DSH Host per agent and injects everything through the
// child environment (D2 §3.1); config overrides exist so tests can run the
// plugin without touching process.env.
import path from 'node:path'

export const PLUGIN_NAME = 'ag-dsh-host'
export const PROTOCOL = 1

const text = (value) => (typeof value === 'string' ? value.trim() : '')

const positiveInt = (value, fallback) => {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : fallback
}

const booleanFlag = (value, fallback) => {
  if (value === undefined || value === null || value === '') return fallback
  if (typeof value === 'boolean') return value
  const normalized = String(value).trim().toLowerCase()
  if (['1', 'true', 'yes', 'on'].includes(normalized)) return true
  if (['0', 'false', 'no', 'off'].includes(normalized)) return false
  return fallback
}

/**
 * @param {object} [config] Cordis bundle-row config (may be empty).
 * @param {NodeJS.ProcessEnv} [env] Environment, defaults to process.env.
 * @param {{version?: string}} [meta] Plugin package metadata.
 * @returns Normalized plugin settings.
 */
export function readSettings(config = {}, env = process.env, meta = {}) {
  const agentDir = path.resolve(text(config.agentDir ?? env.AG_AGENT_DIR) || '.')
  const hubSocket = text(config.hubSocket ?? env.AG_HUB_SOCKET)
  const agentId = text(config.agentId ?? env.AG_AGENT_ID)
  const token = text(config.token ?? env.AG_AGENT_TOKEN)
  const sessionId = text(config.sessionId ?? env.AG_SESSION_ID)
  const cwd = text(config.cwd ?? env.AG_CWD)
  const configuredReadyFile = text(config.readyFile ?? env.AG_READY_FILE)
  const readyFile = configuredReadyFile
    ? path.resolve(configuredReadyFile)
    : text(config.agentDir ?? env.AG_AGENT_DIR)
      ? path.join(agentDir, 'ready.json')
      : ''
  return {
    pluginName: PLUGIN_NAME,
    pluginVersion: text(meta.version),
    protocol: positiveInt(config.protocol ?? env.AG_PROTOCOL, PROTOCOL),
    hubSocket,
    agentId,
    token,
    sessionId,
    agentDir,
    cwd: cwd ? path.resolve(cwd) : '',
    provider: text(config.provider ?? env.AG_PROVIDER),
    model: text(config.model ?? env.AG_MODEL),
    logFile: text(config.logFile ?? env.AG_PLUGIN_LOG),
    readyFile,
    quiet: booleanFlag(config.quiet ?? env.AG_PLUGIN_QUIET, false),
    resumeFallback: booleanFlag(config.resumeFallback ?? env.AG_RESUME_FALLBACK, true),
    // D2 §8: assistant text never becomes boss-visible chat; forwarding it to
    // the hub is debugging-only and therefore opt-in.
    emitText: booleanFlag(config.emitText ?? env.AG_EMIT_TEXT, false),
    sourceKind: text(config.sourceKind ?? env.AG_SOURCE_KIND) || 'ag-hub',
    reconnectMinMs: positiveInt(config.reconnectMinMs ?? env.AG_RECONNECT_MIN_MS, 200),
    reconnectMaxMs: positiveInt(config.reconnectMaxMs ?? env.AG_RECONNECT_MAX_MS, 5000),
    helloTimeoutMs: positiveInt(config.helloTimeoutMs ?? env.AG_HELLO_TIMEOUT_MS, 10000),
    readyRetryMs: positiveInt(config.readyRetryMs ?? env.AG_READY_RETRY_MS, 2000),
    agentRetryInitialMs: positiveInt(config.agentRetryInitialMs ?? env.AG_AGENT_RETRY_INITIAL_MS, 100),
    agentRetryMaxMs: positiveInt(config.agentRetryMaxMs ?? env.AG_AGENT_RETRY_MS, 3000),
    // 0 disables the bound (keeps retrying without emitting fatal).
    agentMaxAttempts: positiveInt(config.agentMaxAttempts ?? env.AG_AGENT_MAX_ATTEMPTS, 30),
    maxQueuedEvents: positiveInt(config.maxQueuedEvents ?? env.AG_MAX_QUEUED_EVENTS, 500),
    maxCachedResults: positiveInt(config.maxCachedResults ?? env.AG_MAX_CACHED_RESULTS, 1000),
    maxFrameBytes: positiveInt(config.maxFrameBytes ?? env.AG_MAX_FRAME_BYTES, 8 * 1024 * 1024),
  }
}
