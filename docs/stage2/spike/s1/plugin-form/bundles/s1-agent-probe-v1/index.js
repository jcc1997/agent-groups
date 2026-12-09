// S1 plugin-form spike: does an agent created by a plugin survive a hot plugin replacement?
// v1 creates an idle agent (no turn, no model request) and deliberately does NOT dispose it.
import { appendFileSync } from 'node:fs'

const pkg = { version: '0.1.0' }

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
    // The agent-loop factory may register after this plugin's apply; retry briefly.
    for (let attempt = 1; attempt <= 30; attempt += 1) {
      try {
        const get = ctx.agents.get(id)
        log('get-before', { id, attempt, found: Boolean(get), status: get?.status ?? null })
        if (get) return
        const handle = await ctx.agents.create({
          sessionId: id,
          meta: { cwd: process.env.S1_AGENT_CWD || process.cwd() },
          agentOptions: { provider: 'deepseek-official', model: 'deepseek-flash' },
        })
        const agent = handle.agent ?? handle
        log('created', { id: agent.id ?? id, status: agent.status ?? null })
        ctx.effect(() => () => log('cleanup-v1', { id }))
        return
      } catch (error) {
        log('create-error', { id, attempt, error: String(error?.message ?? error) })
        if (attempt === 30) { ctx.effect(() => () => log('cleanup-v1', { id })); return }
        await sleep(500)
      }
    }
  }
  void run()
}
