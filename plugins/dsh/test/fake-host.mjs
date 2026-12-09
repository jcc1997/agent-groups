// Fake DSH Host context for protocol tests: implements only the public surface
// the plugin uses (ctx.agents.create/resume/get, ctx.on, ctx.effect) plus
// helpers to drive session/agent events and inspect what the plugin did.
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

/**
 * @param {object} [options]
 * @param {number} [options.createDelayMs] Simulate a slow agent factory.
 * @param {number} [options.resumeDelayMs]
 * @param {Error[]} [options.createErrors] Errors consumed by successive create calls.
 * @param {Error[]} [options.resumeErrors] Errors consumed by successive resume calls.
 * @param {string} [options.initialStatus] Status reported by the created agent.
 */
export function makeFakeHost(options = {}) {
  const createErrors = [...(options.createErrors ?? [])]
  const resumeErrors = [...(options.resumeErrors ?? [])]
  const state = {
    created: [],
    resumed: [],
    /** @type {Array<{mode: string, message: any}>} */
    delivered: [],
    /** @type {Array<{cause: any, options: any, status: string}>} */
    cancelled: [],
    disposed: [],
    /** @type {Array<{id: string, status: string}>} */
    agents: [],
    /** @type {Map<string, Function[]>} */
    listeners: new Map(),
    /** @type {Array<Function>} */
    effects: [],
  }

  const makeHandle = (sessionId) => {
    const agent = {
      id: sessionId,
      status: options.initialStatus ?? 'idle',
      async followup(message) {
        state.delivered.push({ mode: 'followup', message })
      },
      async steer(message) {
        state.delivered.push({ mode: 'steer', message })
      },
      cancel(cause, cancelOptions) {
        state.cancelled.push({ cause, options: cancelOptions, status: agent.status })
      },
    }
    state.agents.push(agent)
    return {
      agent,
      async dispose() {
        state.disposed.push(sessionId)
      },
    }
  }

  const ctx = {
    agents: {
      async create(createOptions) {
        state.created.push(createOptions)
        if (options.createDelayMs) await sleep(options.createDelayMs)
        const error = createErrors.shift()
        if (error) throw error
        return makeHandle(createOptions.sessionId)
      },
      async resume(resumeOptions) {
        state.resumed.push(resumeOptions)
        if (options.resumeDelayMs) await sleep(options.resumeDelayMs)
        const error = resumeErrors.shift()
        if (error) throw error
        return makeHandle(resumeOptions.resumeSessionId)
      },
      /** Return a bare agent handle (used by plugins that inspect live agents). */
      get(sessionId) {
        return state.agents.find((agent) => agent.id === sessionId) ?? undefined
      },
      list() {
        return [...state.agents]
      },
    },
    on(event, listener) {
      if (!state.listeners.has(event)) state.listeners.set(event, [])
      state.listeners.get(event).push(listener)
      return () => {
        const list = state.listeners.get(event) ?? []
        const index = list.indexOf(listener)
        if (index >= 0) list.splice(index, 1)
      }
    },
    effect(callback) {
      const dispose = callback()
      state.effects.push(dispose)
      return dispose
    },
  }

  /** Dispatch a fake Host event to the registered listeners. */
  const emit = (event, ...args) => {
    for (const listener of state.listeners.get(event) ?? []) listener(...args)
  }

  /** Run the effect disposers (plugin unload / Host shutdown). */
  const disposeAll = async () => {
    const pending = state.effects.splice(0, state.effects.length)
    for (const dispose of pending) {
      if (typeof dispose === 'function') await dispose()
    }
  }

  return { ctx, state, emit, disposeAll }
}
