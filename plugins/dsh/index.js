// Agent Groups DSH Host-only bundle entry point.
//
// One Host serves exactly one platform agent. This plugin is the control plane
// only (hello/ready, deliver via agent.steer/followup, turn/status events,
// session resume); platform tools arrive through the hub's shared MCP endpoint
// configured separately in the profile patch — this bundle registers no tools.
//
// `apply` stays synchronous: the hub channel and agent acquisition run behind a
// Cordis effect whose disposer tears everything down on Host shutdown or on an
// HMR plugin replacement (see docs/runtime.md and docs/runtime-integration-standard.md).
import fs from 'node:fs'
import { HostBridge } from './lib/host-bridge.js'
import { createLogger } from './lib/log.js'
import { PLUGIN_NAME, PROTOCOL, readSettings } from './lib/settings.js'

export { PLUGIN_NAME, PROTOCOL, readSettings }
export const name = PLUGIN_NAME

/** Cordis service dependency: the Host must expose the agent registry. */
export const inject = ['agents']

function readPluginVersion() {
  try {
    const manifest = JSON.parse(fs.readFileSync(new URL('./package.json', import.meta.url), 'utf8'))
    return typeof manifest.version === 'string' ? manifest.version : ''
  } catch {
    return ''
  }
}

/**
 * Cordis Host plugin entry point.
 * @param {any} ctx Host context; only `agents`, `on` and `effect` are used.
 * @param {object} [config] Bundle-row config; AG_* environment variables fill the rest.
 */
export function apply(ctx, config = {}) {
  const settings = readSettings(config, process.env, { version: readPluginVersion() })
  const log = createLogger({
    pluginName: settings.pluginName,
    logFile: settings.logFile,
    quiet: settings.quiet,
  })

  const missing = []
  if (!settings.hubSocket) missing.push('AG_HUB_SOCKET')
  if (!settings.agentId) missing.push('AG_AGENT_ID')
  if (!settings.token) missing.push('AG_AGENT_TOKEN')
  if (missing.length > 0) {
    log.warn(`插件未激活：缺少 ${missing.join(', ')}（该 Host 未接到平台 hub；Host 继续正常运行）`)
    return
  }

  log.info(
    `control plane starting agentId=${settings.agentId} socket=${settings.hubSocket} protocol=${settings.protocol} version=${settings.pluginVersion || '?'}`,
  )

  ctx.effect(() => {
    const bridge = new HostBridge({ ctx, settings, log })
    bridge.start()
    return () => bridge.dispose()
  })
}
