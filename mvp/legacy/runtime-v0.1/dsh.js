'use strict';

/**
 * runtime/dsh.js —— DSH 真机运行时适配器（ACP over JSON-RPC stdio）
 *
 * 实现方式（spike 结论见 docs/runtime-spike.md）：
 *   dsh --profile acp  和普通 ACP 客户端一样，用换行分隔的 JSON-RPC 通信。
 *
 *   我们的原语        -> ACP 方法
 *   createAgent       -> initialize（首次）+ session/new
 *   resumeAgent       -> initialize（首次）+ session/resume
 *   send              -> session/prompt {prompt:[{type:'text',text}]}
 *   interrupt         -> session/cancel（notification）
 *   close             -> session/close
 *   onEvent           <- session/update（agent_message_chunk / tool_call / ...）
 *                         + 我们自己合成 idle/running/offline 生命周期事件
 *
 * 依赖：Node 18+ 标准库 + PATH 里的 `dsh`。本文件不读凭据、不写 ~/.dsh：
 * 凭据与 DSH_HOME 全部走子进程继承的环境变量（DSH_HOME 也原样透传）。
 *
 * 可用环境变量：
 *   DSH_BIN           dsh 可执行文件（默认 "dsh"）
 *   DSH_ACP_PROFILE   profile 名（默认 "acp"）
 *   RUNTIME_DEBUG=1   把 dsh 子进程 stderr 转发到本进程 stderr
 */

const { spawn } = require('node:child_process');
const path = require('node:path');

const INITIALIZE_TIMEOUT_MS = 60_000;
const SESSION_TIMEOUT_MS = 120_000;
const CLOSE_TIMEOUT_MS = 30_000;
const KILL_GRACE_MS = 2_000;

/** dsh 子进程不存在 / 启动失败 / 协议帧损坏等适配层错误。 */
class DshRuntimeError extends Error {
  /**
   * @param {string} message
   * @param {string} [code]
   * @param {Record<string, unknown>} [details]
   */
  constructor(message, code = 'EDSH', details = {}) {
    super(message);
    this.name = 'DshRuntimeError';
    this.code = code;
    Object.assign(this, details);
  }
}

/** 对端 JSON-RPC error 响应。 */
class JsonRpcError extends DshRuntimeError {
  constructor(error) {
    const payload = error && typeof error === 'object' ? error : { message: String(error) };
    super(payload.message || 'JSON-RPC error', 'EJSONRPC', {
      jsonRpcCode: payload.code,
      jsonRpcData: payload.data,
    });
  }
}

/* ------------------------------------------------------------------ */
/* JSON-RPC stdio 连接                                                  */
/* ------------------------------------------------------------------ */

/**
 * 一条 dsh ACP 子进程连接。一条连接可以同时跑多个会话。
 */
class AcpConnection {
  /**
   * @param {{
   *   command?: string, args?: string[], cwd?: string, env?: NodeJS.ProcessEnv,
   *   onNotification?: (method: string, params: any) => void,
   *   onRequest?: (method: string, params: any) => any,
   *   onExit?: (info: { code: number|null, signal: string|null, stderrTail: string }) => void,
   * }} options
   */
  constructor(options = {}) {
    this.command = options.command || process.env.DSH_BIN || 'dsh';
    this.args = options.args || ['--profile', process.env.DSH_ACP_PROFILE || 'acp'];
    this.cwd = options.cwd || process.cwd();
    this.env = options.env || process.env;
    this.onNotification = options.onNotification;
    this.onRequest = options.onRequest;
    this.onExit = options.onExit;

    /** @type {import('node:child_process').ChildProcess | null} */
    this.child = null;
    this.alive = false;
    this.nextId = 0;
    /** @type {Map<number, { resolve: (value:any)=>void, reject: (error:Error)=>void, timer: NodeJS.Timeout }>} */
    this.pending = new Map();
    this.buffer = '';
    this.stderrTail = '';
    this.label = `${this.command} ${this.args.join(' ')}`;
  }

  /** 拉起子进程；不等待 initialize。 */
  start() {
    let child;
    try {
      child = spawn(this.command, this.args, {
        cwd: this.cwd,
        env: this.env,
        stdio: ['pipe', 'pipe', 'pipe'],
      });
    } catch (error) {
      throw new DshRuntimeError(
        `无法启动 ${this.label}：${error.message}（确认 dsh 在 PATH 里：dsh --version）`,
        'EDSHSPAWN',
      );
    }
    this.child = child;
    this.alive = true;

    child.stdout.setEncoding('utf8');
    child.stdout.on('data', (chunk) => this._onData(chunk));

    child.stderr.setEncoding('utf8');
    child.stderr.on('data', (chunk) => {
      this.stderrTail = (this.stderrTail + chunk).slice(-8192);
      if (process.env.RUNTIME_DEBUG === '1') process.stderr.write('[dsh] ' + chunk);
    });

    child.on('error', (error) => {
      // spawn 失败（ENOENT 等）走这里，不会再有 exit。
      const message =
        error && error.code === 'ENOENT'
          ? `找不到可执行文件 ${this.command}（dsh 在 PATH 里吗？）`
          : `dsh 子进程错误：${error && error.message ? error.message : error}`;
      this._failAll(new DshRuntimeError(message, 'EDSHSPAWN'));
    });

    child.on('exit', (code, signal) => {
      this.alive = false;
      this._failAll(
        new DshRuntimeError(
          `dsh 进程退出（code=${code ?? 'null'}, signal=${signal ?? 'null'}）${
            this.stderrTail ? `：${this._lastStderrLine()}` : ''
          }`,
          'EDSHEXIT',
        ),
      );
      if (this.onExit) {
        try {
          this.onExit({ code, signal, stderrTail: this.stderrTail });
        } catch (error) {
          console.error('[runtime/dsh] onExit 回调抛错:', error);
        }
      }
    });

    return this;
  }

  /** @param {number|string} id @param {string} method @param {any} params @param {number} timeoutMs */
  request(method, params, timeoutMs = SESSION_TIMEOUT_MS) {
    if (!this.alive || !this.child || !this.child.stdin.writable) {
      return Promise.reject(
        new DshRuntimeError(`dsh 未启动或已退出，无法发 ${method}`, 'EDSHDEAD', {
          stderrTail: this._lastStderrLine(),
        }),
      );
    }
    const id = ++this.nextId;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new DshRuntimeError(`等待 dsh 响应 ${method} 超时（${timeoutMs}ms）`, 'EDSHCTIMEOUT'));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer });
      this._write({ jsonrpc: '2.0', id, method, params });
    });
  }

  /** @param {string} method @param {any} params */
  notify(method, params) {
    if (!this.alive) return;
    this._write({ jsonrpc: '2.0', method, params });
  }

  /** 优雅关闭：关 stdin 让 dsh 自己收尾，超时再 SIGKILL。 */
  async dispose() {
    const child = this.child;
    if (!child) return;
    this.alive = false;
    // 子进程可能已经退出了（例如 profile 写不了直接 EPERM 退出）：此时不能等 exit 事件。
    if (child.exitCode !== null || child.signalCode !== null) {
      this.child = null;
      this._failAll(new DshRuntimeError('dsh 连接已释放', 'EDSHDEAD'));
      return;
    }
    try {
      child.stdin.end();
    } catch {
      /* ignore */
    }
    const exited = new Promise((resolve) => {
      const timer = setTimeout(() => {
        try {
          child.kill('SIGKILL');
        } catch {
          /* ignore */
        }
        resolve();
      }, KILL_GRACE_MS);
      child.once('exit', () => {
        clearTimeout(timer);
        resolve();
      });
    });
    try {
      child.kill('SIGTERM');
    } catch {
      /* ignore */
    }
    await exited;
    this.child = null;
    this._failAll(new DshRuntimeError('dsh 连接已释放', 'EDSHDEAD'));
  }

  /** @param {Record<string, unknown>} message */
  _write(message) {
    try {
      this.child.stdin.write(JSON.stringify(message) + '\n');
    } catch (error) {
      this._failAll(new DshRuntimeError(`写 dsh stdin 失败：${error.message}`, 'EDSHWRITE'));
    }
  }

  /** @param {string} chunk */
  _onData(chunk) {
    this.buffer += chunk;
    let index;
    while ((index = this.buffer.indexOf('\n')) >= 0) {
      const line = this.buffer.slice(0, index).trim();
      this.buffer = this.buffer.slice(index + 1);
      if (line) this._handleLine(line);
    }
  }

  /** @param {string} line */
  _handleLine(line) {
    let message;
    try {
      message = JSON.parse(line);
    } catch {
      // stdout 必须只有协议帧；混进来的非 JSON 只记在 stderr 尾巴里方便排查。
      this.stderrTail = (this.stderrTail + `[non-json stdout] ${line.slice(0, 500)}\n`).slice(-8192);
      return;
    }

    if (message.method && message.id !== undefined) {
      // dsh -> client 的请求（例如 session/request_permission）。
      Promise.resolve()
        .then(() => (this.onRequest ? this.onRequest(message.method, message.params || {}) : {}))
        .then(
          (result) => this._write({ jsonrpc: '2.0', id: message.id, result: result ?? {} }),
          (error) =>
            this._write({
              jsonrpc: '2.0',
              id: message.id,
              error: {
                code: typeof error.jsonRpcCode === 'number' ? error.jsonRpcCode : -32603,
                message: error.message || 'internal error',
              },
            }),
        );
      return;
    }

    if (message.method) {
      try {
        this.onNotification?.(message.method, message.params || {});
      } catch (error) {
        console.error('[runtime/dsh] 处理通知抛错:', error);
      }
      return;
    }

    // 响应帧
    const waiter = this.pending.get(message.id);
    if (!waiter) return;
    this.pending.delete(message.id);
    clearTimeout(waiter.timer);
    if (message.error !== undefined) waiter.reject(new JsonRpcError(message.error));
    else waiter.resolve(message.result);
  }

  _lastStderrLine() {
    const lines = this.stderrTail
      .split('\n')
      .map((line) => line.trim())
      .filter(Boolean);
    if (lines.length === 0) return '';
    // 优先挑带错误信息的行，比「Node.js v24.14.0」这种尾巴有用。
    const errorLine = [...lines].reverse().find((line) => /error|eperm|eacces|enoent|cannot|failed/i.test(line));
    return (errorLine || lines[lines.length - 1]).slice(0, 500);
  }

  /** @param {Error} error */
  _failAll(error) {
    for (const waiter of this.pending.values()) {
      clearTimeout(waiter.timer);
      waiter.reject(error);
    }
    this.pending.clear();
  }
}

/* ------------------------------------------------------------------ */
/* 运行时                                                               */
/* ------------------------------------------------------------------ */

/**
 * @param {{ emit?: (event: any) => void }} [deps]
 */
function createRuntime({ emit = () => {} } = {}) {
  return new DshRuntime(emit);
}

class DshRuntime {
  /** @param {(event: any) => void} emit */
  constructor(emit) {
    this.emit = emit;
    /** @type {Map<string, any>} */
    this.agents = new Map();
    this.counter = 0;
    /** @type {AcpConnection | null} */
    this.connection = null;
    /** @type {Promise<AcpConnection> | null} */
    this.connecting = null;
    this.disposed = false;
  }

  /* ---------------- 原语 ---------------- */

  /** @param {{ name?: string, cwd?: string }} spec */
  createAgent(spec = {}) {
    return this._registerAgent({ name: spec.name, cwd: spec.cwd, resumeSessionId: null });
  }

  /** @param {{ name?: string, cwd?: string, sessionId: string }} spec */
  resumeAgent(spec = {}) {
    if (!spec.sessionId) throw new DshRuntimeError('resumeAgent 需要 sessionId', 'EBADSPEC');
    return this._registerAgent({ name: spec.name, cwd: spec.cwd, resumeSessionId: spec.sessionId });
  }

  /** @param {string} id @param {string} text */
  send(id, text) {
    let agent;
    try {
      agent = this._get(id);
    } catch (error) {
      return Promise.reject(error);
    }
    if (typeof text !== 'string' || text.trim() === '') {
      return Promise.reject(new DshRuntimeError('send(id, text) 需要非空字符串', 'EBADTEXT'));
    }
    const body = text.trim();
    return agent.ready.then(async () => {
      if (agent.closed) throw new DshRuntimeError('agent 已关闭', 'ECLOSED', { agentId: id });
      // 子进程重启过的话，用持久化的 session 重新接上。
      if (!agent.connection || !agent.connection.alive) await this._reconnectAgent(agent);
      agent.queue.push(body);
      this._pump(agent);
      return { ok: true };
    });
  }

  /** @param {string} id */
  async interrupt(id) {
    const agent = this._get(id);
    if (!agent.sessionId || !agent.connection || !agent.connection.alive) {
      return { ok: true, interrupted: false };
    }
    agent.connection.notify('session/cancel', { sessionId: agent.sessionId });
    return { ok: true, interrupted: agent.inflight };
  }

  /** @param {string} id */
  async close(id) {
    const agent = this.agents.get(id);
    if (!agent || agent.closed) return { ok: true };
    agent.closed = true;
    agent.queue.length = 0;
    if (agent.sessionId && agent.connection && agent.connection.alive) {
      await agent.connection
        .request('session/close', { sessionId: agent.sessionId }, CLOSE_TIMEOUT_MS)
        .catch((error) => {
          this.emit({ agentId: id, type: 'status', text: `session/close 失败（已忽略）：${error.message}` });
        });
    }
    agent.status = 'offline';
    this.emit({ agentId: id, type: 'status', text: 'offline', status: 'offline' });
    this.agents.delete(id);
    return { ok: true };
  }

  /** @param {string} id */
  get(id) {
    const agent = this.agents.get(id);
    if (!agent) return null;
    return {
      id: agent.id,
      name: agent.name,
      runtime: 'dsh',
      cwd: agent.cwd,
      status: agent.status,
      sessionId: agent.sessionId,
    };
  }

  list() {
    return [...this.agents.values()].map((agent) => this.get(agent.id)).filter(Boolean);
  }

  /** 冒烟/测试用：直接暴露 ACP 列表（不要在 hub 里依赖）。 */
  async listSessions({ cwd } = {}) {
    const connection = await this.ensureConnection();
    const result = await connection.request('session/list', { cwd: cwd ? path.resolve(cwd) : undefined }, 30_000);
    return result?.sessions || [];
  }

  async dispose() {
    this.disposed = true;
    for (const id of [...this.agents.keys()]) {
      await this.close(id).catch(() => {});
    }
    const connection = this.connection;
    this.connection = null;
    this.connecting = null;
    if (connection) await connection.dispose().catch(() => {});
  }

  /* ---------------- 连接与会话 ---------------- */

  /**
   * 首次使用时拉起 dsh --profile acp 并 initialize；此后复用同一条连接。
   * 连接死掉（子进程退出）后下次调用会自动重拉。
   * @returns {Promise<AcpConnection>}
   */
  ensureConnection() {
    if (this.disposed) {
      return Promise.reject(new DshRuntimeError('运行时已 dispose', 'EDISPOSED'));
    }
    if (this.connecting) return this.connecting;

    // 走到这里说明没有在途连接：旧连接要么已死，要么上次 initialize 失败，先回收再重拉。
    if (this.connection) {
      const previous = this.connection;
      this.connection = null;
      previous.dispose().catch(() => {});
    }

    const connection = new AcpConnection({
      cwd: process.cwd(),
      onNotification: (method, params) => this._onNotification(method, params),
      onRequest: (method, params) => this._onClientRequest(method, params),
      onExit: (info) => this._onConnectionExit(info),
    });
    this.connection = connection;
    connection.start();

    this.connecting = connection
      .request(
        'initialize',
        {
          protocolVersion: 1,
          clientCapabilities: {},
          clientInfo: { name: 'agent-groups-runtime', version: '0.1.0' },
        },
        INITIALIZE_TIMEOUT_MS,
      )
      .then((result) => {
        if (!result || result.protocolVersion !== 1) {
          throw new DshRuntimeError(
            `dsh ACP 协议版本不匹配：${JSON.stringify(result && result.protocolVersion)}`,
            'EDSHPROTO',
          );
        }
        return connection;
      })
      .catch((error) => {
        this.connecting = null;
        throw error instanceof DshRuntimeError ? error : new DshRuntimeError(error.message, 'EDSHINIT');
      });
    return this.connecting;
  }

  _registerAgent({ name, cwd, resumeSessionId }) {
    const id = `d_${++this.counter}`;
    const resolvedCwd = path.resolve(cwd || process.cwd());
    const agent = {
      id,
      name: name || `dsh-${this.counter}`,
      runtime: 'dsh',
      cwd: resolvedCwd,
      status: 'idle',
      sessionId: null,
      resumeSessionId,
      closed: false,
      queue: [],
      inflight: false,
      connection: null,
      ready: null,
    };
    this.agents.set(id, agent);
    agent.ready = this._startSession(agent);
    // 调用方可能不 await ready，避免未处理的 rejection。
    agent.ready.catch(() => {});
    return {
      id,
      name: agent.name,
      runtime: 'dsh',
      cwd: resolvedCwd,
      status: agent.status,
      ready: agent.ready,
    };
  }

  /** @param {any} agent */
  async _startSession(agent) {
    try {
      const connection = await this.ensureConnection();
      agent.connection = connection;
      if (agent.resumeSessionId) {
        // session/resume 的响应只有 configOptions，没有 sessionId —— id 就是请求里那个。
        await connection.request(
          'session/resume',
          { sessionId: agent.resumeSessionId, cwd: agent.cwd, mcpServers: [] },
          SESSION_TIMEOUT_MS,
        );
        agent.sessionId = agent.resumeSessionId;
      } else {
        const response = await connection.request('session/new', { cwd: agent.cwd, mcpServers: [] }, SESSION_TIMEOUT_MS);
        if (!response || typeof response.sessionId !== 'string') {
          throw new DshRuntimeError('dsh 响应里没有 sessionId', 'EDSHPROTO');
        }
        agent.sessionId = response.sessionId;
      }
      agent.status = 'idle';
      this.emit({
        agentId: agent.id,
        type: 'status',
        text: 'idle',
        status: 'idle',
        sessionId: agent.sessionId,
      });
    } catch (error) {
      const wasOffline = agent.status === 'offline';
      agent.status = 'offline';
      const message = error && error.message ? error.message : String(error);
      // _onConnectionExit 可能已经发过 offline 了，别重复。
      if (!wasOffline) {
        this.emit({ agentId: agent.id, type: 'status', text: `dsh 会话创建失败：${message}`, status: 'offline' });
      }
      throw error instanceof DshRuntimeError
        ? error
        : new DshRuntimeError(`dsh 会话创建失败：${message}`, 'EDSHSPAWN');
    }
  }

  /** 子进程退出后用持久化 session 重连。 @param {any} agent */
  async _reconnectAgent(agent) {
    if (!agent.sessionId) throw new DshRuntimeError('agent 还没有 sessionId，无法重连', 'EDSHNOSESSION');
    const connection = await this.ensureConnection();
    await connection.request(
      'session/resume',
      { sessionId: agent.sessionId, cwd: agent.cwd, mcpServers: [] },
      SESSION_TIMEOUT_MS,
    );
    agent.connection = connection;
    agent.status = 'idle';
    this.emit({ agentId: agent.id, type: 'status', text: 'idle', status: 'idle', sessionId: agent.sessionId });
  }

  /* ---------------- 事件 ---------------- */

  /** @param {string} method @param {any} params */
  _onNotification(method, params) {
    if (method === 'session/update') {
      const agent = this._agentBySession(params && params.sessionId);
      if (agent) this._handleUpdate(agent, (params && params.update) || {});
    }
  }

  /** @param {any} agent @param {any} update */
  _handleUpdate(agent, update) {
    const kind = update.sessionUpdate;

    if (kind === 'agent_message_chunk') {
      const content = update.content;
      if (content && content.type === 'text' && typeof content.text === 'string' && content.text !== '') {
        this.emit({ agentId: agent.id, type: 'message', text: content.text });
      }
      return;
    }

    // 工具生命周期以说明性 status 事件上报（不带 status 字段，不改变生命周期）。
    if (kind === 'tool_call') {
      const title = update.title || update.toolCallId || update.kind || 'tool';
      this.emit({ agentId: agent.id, type: 'status', text: `工具调用：${title}` });
      return;
    }
    if (kind === 'tool_call_update') {
      const title = update.title || update.toolCallId || 'tool';
      this.emit({ agentId: agent.id, type: 'status', text: `工具${update.status || '更新'}：${title}` });
      return;
    }

    // agent_thought_chunk / plan / usage_update / config_option_update /
    // available_commands_update / current_mode_update 等：v0.1 不上送，
    // 避免污染房间消息流（见 docs/runtime-spike.md「已知限制」）。
  }

  /** @param {any} params */
  _onClientRequest(method, params) {
    if (method === 'session/request_permission') {
      const options = Array.isArray(params && params.options) ? params.options : [];
      const chosen =
        options.find((option) => option.kind === 'allow_once') ||
        options.find((option) => typeof option.kind === 'string' && option.kind.startsWith('allow')) ||
        options[0];
      const agent = this._agentBySession(params && params.sessionId);
      const title =
        (params && params.toolCall && (params.toolCall.title || params.toolCall.toolCallId)) || '工具调用';
      if (!chosen) {
        if (agent) this.emit({ agentId: agent.id, type: 'status', text: `批准请求没有可选答案：${title}` });
        return { outcome: { outcome: 'cancelled' } };
      }
      if (agent) {
        // v0.1：自动放行，之后接 hub 的批准流（design.md「权限请求怎么表达」）。
        this.emit({
          agentId: agent.id,
          type: 'status',
          text: `自动放行批准请求：${title} → ${chosen.name || chosen.optionId}（v0.1 未接批准流）`,
        });
      }
      return { outcome: { outcome: 'selected', optionId: chosen.optionId } };
    }
    throw new JsonRpcError({ code: -32601, message: `不支持的客户端方法: ${method}` });
  }

  /** @param {{ code: number|null, signal: string|null }} info */
  _onConnectionExit(info) {
    this.connecting = null;
    for (const agent of this.agents.values()) {
      agent.connection = null;
      agent.inflight = false;
      agent.status = 'offline';
      this.emit({
        agentId: agent.id,
        type: 'status',
        text: `dsh 进程退出（code=${info.code ?? 'null'}, signal=${info.signal ?? 'null'}）`,
        status: 'offline',
      });
    }
  }

  /* ---------------- 投递队列（ACP 每会话一次一个 prompt） ---------------- */

  /** @param {any} agent */
  _pump(agent) {
    if (agent.inflight || agent.closed || agent.queue.length === 0) return;
    if (!agent.connection || !agent.connection.alive || !agent.sessionId) return;
    const text = agent.queue.shift();
    agent.inflight = true;
    agent.status = 'running';
    this.emit({ agentId: agent.id, type: 'status', text: 'running', status: 'running' });

    agent.connection
      .request('session/prompt', {
        sessionId: agent.sessionId,
        prompt: [{ type: 'text', text }],
      })
      .then((result) => {
        agent.status = 'idle';
        this.emit({ agentId: agent.id, type: 'status', text: 'idle', status: 'idle' });
        const stopReason = result && result.stopReason;
        if (stopReason && stopReason !== 'end_turn') {
          this.emit({ agentId: agent.id, type: 'status', text: `回合结束原因：${stopReason}` });
        }
      })
      .catch((error) => {
        const message = error && error.message ? error.message : String(error);
        this.emit({ agentId: agent.id, type: 'status', text: `回合失败：${message}` });
        if (agent.connection && agent.connection.alive) {
          agent.status = 'idle';
          this.emit({ agentId: agent.id, type: 'status', text: 'idle', status: 'idle' });
        }
      })
      .finally(() => {
        agent.inflight = false;
        this._pump(agent);
      });
  }

  /* ---------------- 工具 ---------------- */

  /** @param {string} id */
  _get(id) {
    const agent = this.agents.get(id);
    if (!agent) throw new DshRuntimeError(`未知 dsh agent: ${id}`, 'ENOAGENT', { agentId: id });
    return agent;
  }

  /** @param {string} sessionId */
  _agentBySession(sessionId) {
    if (!sessionId) return null;
    for (const agent of this.agents.values()) {
      if (agent.sessionId === sessionId) return agent;
    }
    return null;
  }
}

module.exports = { createRuntime, DshRuntime, AcpConnection, DshRuntimeError };
