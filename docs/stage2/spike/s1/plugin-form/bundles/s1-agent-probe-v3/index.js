// S1 plugin-form spike v2: on replacement, report whether the v1 agent is still live,
// then dispose it (mirrors the MVP driver plugin's cleanup on unload).
import { appendFileSync } from 'node:fs'

const pkg = { version: '0.3.0' }

function log(event, extra = {}) {
  const path = process.env.S1_AGENT_LOG
  if (!path) return
  try {
    appendFileSync(path, `${JSON.stringify({ event, version: pkg.version, pid: process.pid, ts: Date.now(), ...extra })}\n`)
  } catch { /* diagnostics only */ }
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

export const name = 'ag-s1-agent-probe'
export const inject = ['agents']

export function apply(ctx) {
  const id = process.env.S1_AGENT_ID || 's1-agent-probe'
  log('apply')
  const run = async () => {
    let handle = null
    for (let attempt = 1; attempt <= 30; attempt += 1) {
      try {
        const get = ctx.agents.get(id)
        log('get-before', { id, attempt, found: Boolean(get), status: get?.status ?? null })
        if (get) break
        try {
          handle = await ctx.agents.create({
            sessionId: id,
            meta: { cwd: process.env.S1_AGENT_CWD || process.cwd() },
            agentOptions: { provider: 'deepseek-official', model: 'deepseek-flash' },
          })
          log('created', { id: (handle.agent ?? handle)?.id ?? id, status: (handle.agent ?? handle)?.status ?? null })
        } catch (createError) {
          // A persisted session survives the plugin unload; rebuild the live agent on it.
          handle = await ctx.agents.resume({ resumeSessionId: id, agentOptions: { provider: 'deepseek-official', model: 'deepseek-flash' } })
          log('resumed', { id: (handle.agent ?? handle)?.id ?? id, status: (handle.agent ?? handle)?.status ?? null, after: String(createError?.message ?? createError) })
        }
        break
      } catch (error) {
        log('create-error', { id, attempt, error: String(error?.message ?? error) })
        if (attempt === 30) break
        await sleep(500)
      }
    }
    ctx.effect(() => async () => {
      log('cleanup-v2', { id })
      if (handle) {
        try { await handle.dispose(); log('agent-disposed', { id }) } catch (error) { log('dispose-error', { error: String(error?.message ?? error) }) }
      }
    })
  }
  void run()
}
