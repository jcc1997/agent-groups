/**
 * fake-host.mjs — a minimal fake of the DSH Host surface the driver plugin
 * uses, so driver/test can exercise plugin/index.js without booting DSH.
 *
 * It implements exactly the public extension points the plugin consumes:
 *   ctx.agents.create / resume / get / list / turnBoundaryOf
 *   ctx.tools.register / get
 *   ctx.on('session/event' | 'agent/status', listener) -> disposer
 *   ctx.effect(callback) -> cleanup on dispose
 * plus helpers to emit durable session events and agent status transitions.
 *
 * Everything the fake records (created/resumed options, steer/followup
 * messages, tool registrations, listener counts) is asserted by the tests.
 */
import crypto from 'node:crypto'

export class FakeAgents {
  constructor() {
    this.created = [] // create() option objects, in call order
    this.resumed = [] // resume() option objects, in call order
    this.handles = new Map() // sessionId -> handle
    this.createError = null
    this.resumeError = null
    this.resumeErrors = [] // queued per-call failures (shifted on each resume)
    this.createStatus = 'idle'
  }

  makeHandle(sessionId, options = {}) {
    const calls = {
      steer: [],
      followup: [],
      inject: [],
      cancel: [],
      whenIdle: 0,
      dispose: 0,
    }
    const handle = {
      sessionId: String(sessionId),
      calls,
      disposed: false,
      agent: {
        id: String(sessionId),
        status: options.status || this.createStatus,
        session: { id: String(sessionId) },
        inbox: { nextTurn: [], nextStep: [] },
        steer(message) { calls.steer.push(message) },
        followup(message) { calls.followup.push(message) },
        inject(message) { calls.inject.push(message) },
        cancel(...args) { calls.cancel.push(args) },
        async whenIdle() { calls.whenIdle += 1 },
      },
      async dispose() {
        if (handle.disposed) return
        handle.disposed = true
        calls.dispose += 1
      },
    }
    this.handles.set(handle.sessionId, handle)
    return handle
  }

  async create(options = {}) {
    this.created.push(options)
    if (this.createError) throw this.createError
    return this.makeHandle(String(options.sessionId))
  }

  async resume(options = {}) {
    this.resumed.push(options)
    if (this.resumeErrors.length > 0) throw this.resumeErrors.shift()
    if (this.resumeError) throw this.resumeError
    return this.makeHandle(String(options.resumeSessionId))
  }

  get(id) {
    const handle = this.handles.get(String(id))
    return handle ? handle.agent : undefined
  }

  list() {
    return [...this.handles.values()].map((handle) => handle.agent)
  }

  turnBoundaryOf() {
    return { turn: 0, step: 0, lastTurn: 0, openTurnStartSeq: null, lastStepBoundary: null }
  }
}

/**
 * @param {object} [options] - { agents } to inject a preconfigured FakeAgents.
 * @returns {object} fake host: { ctx, agents, tools, emit, dispose, listenerCount }
 */
export function createFakeHost(options = {}) {
  const agents = options.agents || new FakeAgents()
  const listeners = new Map() // event name -> Set<listener>
  const registeredTools = new Map() // name -> definition
  const disposers = [] // ctx.effect cleanups
  const toolDisposers = []
  let seq = 0
  let dispatching = false

  const ctx = {
    agents: {
      create: (createOptions) => agents.create(createOptions),
      resume: (resumeOptions) => agents.resume(resumeOptions),
      get: (id) => agents.get(id),
      list: () => agents.list(),
      turnBoundaryOf: (session) => agents.turnBoundaryOf(session),
    },
    tools: {
      register(definition, registrationOptions = {}) {
        if (!definition || typeof definition.name !== 'string') throw new TypeError('tool definition needs a name')
        if (registeredTools.has(definition.name)) throw new Error(`tool "${definition.name}" is already registered`)
        if (!definition.output || typeof definition.output.render !== 'function') {
          throw new TypeError(`tool "${definition.name}" must declare output { schema, render }`)
        }
        registeredTools.set(definition.name, { definition, registrationOptions })
        const off = () => { registeredTools.delete(definition.name) }
        toolDisposers.push(off)
        return off
      },
      get(name) {
        return registeredTools.get(name)?.definition
      },
      schemas() {
        return [...registeredTools.keys()].map((name) => ({ name }))
      },
    },
    on(event, listener) {
      let set = listeners.get(event)
      if (!set) {
        set = new Set()
        listeners.set(event, set)
      }
      set.add(listener)
      return () => set.delete(listener)
    },
    emit(event, ...args) {
      const set = listeners.get(event)
      if (!set) return
      for (const listener of [...set]) {
        try {
          listener(...args)
        } catch (error) {
          throw new Error(`fake host listener for ${event} threw: ${error && error.stack ? error.stack : error}`)
        }
      }
    },
    effect(callback) {
      const cleanup = callback()
      if (typeof cleanup === 'function') disposers.push(cleanup)
      return cleanup
    },
    get(service) {
      if (service === 'agents') return ctx.agents
      if (service === 'tools') return ctx.tools
      return undefined
    },
  }

  return {
    ctx,
    agents,
    tools: registeredTools,
    /** Emit one durable session event for the given session. */
    emitSessionEvent(type, data, sessionId) {
      seq += 1
      ctx.emit('session/event', { id: sessionId }, { seq, type, data, time: Date.now() })
    },
    /** Emit one agent status transition. */
    emitAgentStatus(agent, status) {
      agent.status = status
      ctx.emit('agent/status', { agent, status })
    },
    emit: ctx.emit,
    listenerCount(event) {
      return listeners.get(event) ? listeners.get(event).size : 0
    },
    toolNames() {
      return [...registeredTools.keys()]
    },
    async dispose() {
      if (dispatching) return // idempotent, like Cordis unwinding twice
      dispatching = true
      // Reverse order mirrors Cordis unwinding child effects before parents.
      for (const cleanup of [...disposers].reverse()) {
        await cleanup()
      }
      disposers.length = 0
      for (const off of toolDisposers.splice(0)) {
        try {
          off()
        } catch {
          /* ignore */
        }
      }
    },
    /** A fresh deterministic marker for assertions. */
    nonce() {
      return `N${crypto.randomUUID().slice(0, 8).toUpperCase()}`
    },
  }
}
