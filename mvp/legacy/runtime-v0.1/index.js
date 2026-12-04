'use strict';

/**
 * Agent Groups · 运行时适配层（接口定义 + mock 实现）
 *
 * 设计依据：docs/design.md「运行时编排」一节。平台不直接裸露某个 agent 客户端的
 * 私有接口，而是自己定义五个原语，再把 DSH / Codex 等差异抹平在适配层里：
 *
 *   createAgent({name, runtime, cwd}) -> {id}
 *   send(id, text)                    -> Promise<{ok:true}>
 *   interrupt(id)                     -> Promise<{ok:true, interrupted:boolean}>
 *   close(id)                         -> Promise<{ok:true}>
 *   onEvent(cb)                       -> unsubscribe()
 *
 * onEvent 的回调收到 RuntimeEvent：
 *   {
 *     agentId: string,
 *     type:    'message' | 'status',
 *     text:    string,            // message 是 agent 说的话；status 是状态名或状态说明
 *     ts:      number,            // 毫秒时间戳
 *     status?: 'idle'|'running'|'offline',  // 仅生命周期状态事件带这个字段
 *     sessionId?: string         // 运行时自己的会话 id（dsh 就绪后带上，供 hub 落盘/恢复）
 *   }
 *
 * 约定（给 hub 用）：
 *   - `send` 只表示「已投递」，agent 的回复通过 onEvent 的 message 事件回来；
 *   - 带 `status` 字段的事件是生命周期迁移（idle/running/offline），不带 `status`
 *     的 status 事件是说明性文本（工具调用、等待批准等）；
 *   - 同一 agent 的 send 按投递顺序处理；dsh 适配层内部会排队（ACP 每会话一次一个 prompt）。
 *
 * 本文件只依赖 Node 标准库（Node 18+）。mock 后端始终可用；`runtime: 'dsh'` 首次
 * 使用时才惰性加载 ./dsh.js，避免没用真实运行时的时候拉起子进程。
 */

const path = require('node:path');

/** mock agent 收到话之后延迟多久回复（毫秒）。 */
const MOCK_REPLY_DELAY_MS = 300;

/** 运行时适配层抛出的错误，带稳定 code 方便 hub 分支处理。 */
class RuntimeError extends Error {
  /**
   * @param {string} message
   * @param {string} [code]
   * @param {Record<string, unknown>} [details]
   */
  constructor(message, code = 'ERUNTIME', details = {}) {
    super(message);
    this.name = 'RuntimeError';
    this.code = code;
    Object.assign(this, details);
  }
}

/**
 * @typedef {{ name?: string, runtime?: 'mock'|'dsh', cwd?: string }} CreateAgentSpec
 * @typedef {{
 *   agentId: string,
 *   type: 'message'|'status',
 *   text: string,
 *   ts: number,
 *   status?: 'idle'|'running'|'offline',
 *   sessionId?: string,
 * }} RuntimeEvent
 * @typedef {{
 *   id: string, name: string, runtime: string, cwd: string,
 *   status: 'idle'|'running'|'offline',
 *   ready?: Promise<void>,
 * }} AgentHandle
 * @typedef {{
 *   createAgent: (spec: CreateAgentSpec) => AgentHandle,
 *   resumeAgent?: (spec: { name?: string, cwd?: string, sessionId: string }) => AgentHandle,
 *   send: (id: string, text: string) => Promise<{ok:true}>,
 *   interrupt: (id: string) => Promise<{ok:true, interrupted:boolean}>,
 *   close: (id: string) => Promise<{ok:true}>,
 *   get: (id: string) => { id: string, name: string, runtime: string, cwd: string,
 *     status: string, sessionId?: string|null } | null,
 *   list: () => Array<{ id: string, name: string, runtime: string, cwd: string,
 *     status: string, sessionId?: string|null }>,
 *   dispose: () => Promise<void>,
 * }} Backend
 */

/* ------------------------------------------------------------------ */
/* mock 后端：不碰进程，纯本地假 agent，供 hub 先联调                    */
/* ------------------------------------------------------------------ */

/**
 * 300ms 后回一句像样的话，并在 idle/running 之间切状态。
 * @param {{ emit: (event: RuntimeEvent) => void }} deps
 * @returns {Backend}
 */
function createMockBackend({ emit }) {
  /** @type {Map<string, {
   *   id: string, name: string, runtime: 'mock', cwd: string,
   *   status: 'idle'|'running'|'offline', closed: boolean,
   *   replySeq: number, timers: Set<NodeJS.Timeout>,
   * }>} */
  const agents = new Map();
  let counter = 0;

  /** @param {string} id */
  function getRecord(id) {
    const agent = agents.get(id);
    if (!agent) throw new RuntimeError(`未知 agent: ${id}`, 'ENOAGENT', { agentId: id });
    return agent;
  }

  function replyText(agent, text) {
    const quoted = text.length > 60 ? `${text.slice(0, 60)}…` : text;
    const templates = [
      `收到：「${quoted}」。我是 ${agent.name}，先把这件事拆成三步：确认目标、给出方案、落地验证。`,
      `这个我记下了。当前工作目录是 ${agent.cwd}，有新进展我在这儿汇报。`,
      `明白了：「${quoted}」。我先按最小改动推进，遇到岔路再找你确认。`,
    ];
    return templates[agent.replySeq % templates.length];
  }

  /** 所有在途回复结束后才回到 idle。 */
  function settleIfIdle(agent) {
    if (agent.closed || agent.timers.size > 0) return;
    if (agent.status !== 'idle') {
      agent.status = 'idle';
      emit({ agentId: agent.id, type: 'status', text: 'idle', status: 'idle' });
    }
  }

  /** @type {Backend} */
  const backend = {
    createAgent(spec = {}) {
      const cwd = path.resolve(spec.cwd || process.cwd());
      const id = `a_${++counter}`;
      const agent = {
        id,
        name: spec.name || `mock-${counter}`,
        runtime: 'mock',
        cwd,
        status: 'idle',
        closed: false,
        replySeq: 0,
        timers: new Set(),
      };
      agents.set(id, agent);
      // 同步发一次初始状态，避免和紧跟着的第一条 send 事件乱序。
      // 先 create 再订阅的调用方可以从 createAgent 的返回值里拿到初始 status。
      emit({ agentId: id, type: 'status', text: 'idle', status: 'idle' });
      return { id, name: agent.name, runtime: agent.runtime, cwd, status: agent.status };
    },

    send(id, text) {
      let agent;
      try {
        agent = getRecord(id);
      } catch (error) {
        return Promise.reject(error);
      }
      if (typeof text !== 'string' || text.trim() === '') {
        return Promise.reject(new RuntimeError('send(id, text) 需要非空字符串', 'EBADTEXT', { agentId: id }));
      }
      agent.status = 'running';
      emit({ agentId: id, type: 'status', text: 'running', status: 'running' });

      const timer = setTimeout(() => {
        agent.timers.delete(timer);
        if (agent.closed) return;
        const body = replyText(agent, text.trim());
        agent.replySeq += 1;
        emit({ agentId: id, type: 'message', text: body });
        settleIfIdle(agent);
      }, MOCK_REPLY_DELAY_MS);
      agent.timers.add(timer);
      return Promise.resolve({ ok: true });
    },

    interrupt(id) {
      let agent;
      try {
        agent = getRecord(id);
      } catch (error) {
        return Promise.reject(error);
      }
      const interrupted = agent.timers.size > 0;
      for (const timer of agent.timers) clearTimeout(timer);
      agent.timers.clear();
      if (interrupted) {
        agent.status = 'idle';
        emit({ agentId: id, type: 'status', text: 'idle', status: 'idle' });
      }
      return Promise.resolve({ ok: true, interrupted });
    },

    close(id) {
      const agent = agents.get(id);
      if (!agent || agent.closed) return Promise.resolve({ ok: true });
      agent.closed = true;
      for (const timer of agent.timers) clearTimeout(timer);
      agent.timers.clear();
      agent.status = 'offline';
      emit({ agentId: id, type: 'status', text: 'offline', status: 'offline' });
      agents.delete(id);
      return Promise.resolve({ ok: true });
    },

    get(id) {
      const agent = agents.get(id);
      if (!agent) return null;
      return { id, name: agent.name, runtime: agent.runtime, cwd: agent.cwd, status: agent.status };
    },

    list() {
      return [...agents.values()].map((agent) => ({
        id: agent.id,
        name: agent.name,
        runtime: agent.runtime,
        cwd: agent.cwd,
        status: agent.status,
      }));
    },

    dispose() {
      for (const agent of agents.values()) {
        agent.closed = true;
        for (const timer of agent.timers) clearTimeout(timer);
        agent.timers.clear();
      }
      agents.clear();
      return Promise.resolve();
    },
  };

  return backend;
}

/* ------------------------------------------------------------------ */
/* 对外门面                                                             */
/* ------------------------------------------------------------------ */

/**
 * 创建一个独立的运行时门面（测试用；正式用法直接 require 本模块的单例）。
 */
function createRuntime() {
  /** @type {Set<(event: RuntimeEvent) => void>} */
  const listeners = new Set();

  /** @param {RuntimeEvent} event */
  function emit(event) {
    const full = { ts: Date.now(), ...event };
    for (const listener of [...listeners]) {
      try {
        listener(full);
      } catch (error) {
        // 单个回调抛错不能影响其它订阅者和适配层本身。
        console.error('[runtime] onEvent 回调抛错:', error);
      }
    }
  }

  const mock = createMockBackend({ emit });
  /** @type {Backend | null} */
  let dsh = null;

  /** @param {string} name @returns {Backend} */
  function backendFor(name) {
    if (name === 'mock') return mock;
    if (name === 'dsh') {
      if (!dsh) {
        // 惰性加载：只有真的要用真机运行时才拉子进程。
        const { createRuntime: createDshRuntime } = require('./dsh.js');
        dsh = createDshRuntime({ emit });
      }
      return dsh;
    }
    throw new RuntimeError(
      `未知 runtime: ${JSON.stringify(name)}（可用: 'mock' | 'dsh'）`,
      'EUNKNOWNRUNTIME',
    );
  }

  /** @type {Map<string, Backend>} */
  const owners = new Map();

  /**
   * 建一个会话。
   * @param {CreateAgentSpec} spec
   * @returns {AgentHandle}
   */
  function createAgent(spec = {}) {
    if (spec === null || typeof spec !== 'object') {
      throw new RuntimeError('createAgent(spec) 需要对象', 'EBADSPEC');
    }
    const backend = backendFor(spec.runtime || 'mock');
    const agent = backend.createAgent(spec);
    owners.set(agent.id, backend);
    return agent;
  }

  /**
   * 按 id 恢复一个 dsh 会话（扩展原语，v0.1 hub 可不接）。
   * @param {{ name?: string, cwd?: string, sessionId: string }} spec
   * @returns {AgentHandle}
   */
  function resumeAgent(spec = {}) {
    if (!spec.sessionId) throw new RuntimeError('resumeAgent 需要 sessionId', 'EBADSPEC');
    const backend = backendFor('dsh');
    if (typeof backend.resumeAgent !== 'function') {
      throw new RuntimeError('当前 runtime 不支持恢复', 'EUNSUPPORTED');
    }
    const agent = backend.resumeAgent(spec);
    owners.set(agent.id, backend);
    return agent;
  }

  /** @param {string} id */
  function ownerOf(id) {
    const backend = owners.get(id);
    if (!backend) throw new RuntimeError(`未知 agent: ${id}`, 'ENOAGENT', { agentId: id });
    return backend;
  }

  /** @param {string} id @param {string} text */
  function send(id, text) {
    try {
      return ownerOf(id).send(id, text);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  /** @param {string} id */
  function interrupt(id) {
    try {
      return ownerOf(id).interrupt(id);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  /** @param {string} id */
  function close(id) {
    try {
      return ownerOf(id).close(id);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  /** @param {(event: RuntimeEvent) => void} callback @returns {() => void} */
  function onEvent(callback) {
    if (typeof callback !== 'function') {
      throw new RuntimeError('onEvent(cb) 需要函数', 'EBADCALLBACK');
    }
    listeners.add(callback);
    return () => listeners.delete(callback);
  }

  /** @param {string} id */
  function get(id) {
    const backend = owners.get(id);
    return backend ? backend.get(id) : null;
  }

  function list() {
    const seen = new Set();
    const result = [];
    for (const backend of new Set(owners.values())) {
      for (const agent of backend.list()) {
        if (seen.has(agent.id)) continue;
        seen.add(agent.id);
        result.push(agent);
      }
    }
    return result;
  }

  /** 关闭所有会话；若拉起过 dsh 子进程也一并回收。 */
  async function shutdown() {
    for (const backend of new Set(owners.values())) {
      await backend.dispose().catch((error) => console.error('[runtime] dispose 失败:', error));
    }
    owners.clear();
    dsh = null;
    listeners.clear();
  }

  return { createAgent, resumeAgent, send, interrupt, close, onEvent, get, list, shutdown };
}

/** 进程内默认门面。hub 直接 require 本模块即可。 */
const defaultRuntime = createRuntime();

module.exports = {
  ...defaultRuntime,
  createRuntime,
  RuntimeError,
  MOCK_REPLY_DELAY_MS,
};
