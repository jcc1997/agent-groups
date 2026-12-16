// Zero-dependency helpers for the M6.3 headless distributed flow harness.
//
// Everything here is deliberately small and dependency-free (Node >= 20 has
// fetch); the harness is run with `node test/distributed/run.mjs`.
import { spawn, execFileSync } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import path from 'node:path';

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// A failed acceptance check (as opposed to a harness/environment failure).
export class CheckError extends Error {
  constructor(message) {
    super(message);
    this.name = 'CheckError';
  }
}

export function check(cond, message) {
  if (!cond) throw new CheckError(message);
}

export function checkEqual(actual, expected, message) {
  if (actual !== expected) {
    throw new CheckError(`${message}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

// Allocate a free loopback port (bind 0, read, close). The window between close
// and the hub binding is tiny; the harness runs one hub at a time.
export function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.once('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address();
      srv.close(() => resolve(port));
    });
  });
}

// Poll fn until it returns truthy. On timeout, fail with the last error/value.
export async function waitFor(label, fn, { timeoutMs = 30_000, intervalMs = 200 } = {}) {
  const deadline = Date.now() + timeoutMs;
  let lastValue;
  let lastError;
  while (Date.now() < deadline) {
    try {
      lastValue = await fn();
      if (lastValue) return lastValue;
    } catch (err) {
      lastError = err;
    }
    await sleep(intervalMs);
  }
  const detail = lastError ? `last error: ${lastError.message}` : `last value: ${JSON.stringify(lastValue)}`;
  throw new CheckError(`timed out after ${timeoutMs}ms waiting for ${label} (${detail})`);
}

// A child process with captured stdout/stderr, a log file on disk and a simple
// lifecycle (SIGTERM then SIGKILL). Children are spawned detached so a stuck
// hub can be reaped together with any child it started (local node).
export class Proc {
  constructor(name, command, args, { env, cwd, logPath }) {
    this.name = name;
    this.command = command;
    this.args = args;
    this.logPath = logPath;
    this.output = '';
    this.exited = false;
    this.exitCode = null;
    this.signal = null;
    fs.mkdirSync(path.dirname(logPath), { recursive: true });
    this.logStream = fs.createWriteStream(logPath, { flags: 'a' });
    this.child = spawn(command, args, {
      cwd,
      env,
      stdio: ['ignore', 'pipe', 'pipe'],
      detached: process.platform !== 'win32',
    });
    this.pid = this.child.pid;
    const onData = (chunk) => {
      const text = chunk.toString();
      this.output += text;
      if (this.output.length > 4_000_000) this.output = this.output.slice(-2_000_000);
      this.logStream.write(text);
    };
    this.child.stdout.on('data', onData);
    this.child.stderr.on('data', onData);
    this.exitPromise = new Promise((resolve) => {
      this.child.once('exit', (code, signal) => {
        this.exited = true;
        this.exitCode = code;
        this.signal = signal;
        this.logStream.end();
        resolve({ code, signal });
      });
      this.child.once('error', (err) => {
        this.exited = true;
        this.exitCode = -1;
        onData(`\n[spawn error] ${err.message}\n`);
        this.logStream.end();
        resolve({ code: -1, signal: null });
      });
    });
  }

  async waitForPattern(re, timeoutMs = 30_000, label = 'pattern') {
    return waitFor(label, () => {
      const m = this.output.match(re);
      return m || null;
    }, { timeoutMs, intervalMs: 50 });
  }

  async waitForExit(timeoutMs = 15_000) {
    const result = await Promise.race([
      this.exitPromise,
      sleep(timeoutMs).then(() => null),
    ]);
    if (!result) throw new CheckError(`${this.name} (pid ${this.pid}) did not exit within ${timeoutMs}ms`);
    return result;
  }

  isAlive() {
    if (this.exited) return false;
    try {
      process.kill(this.pid, 0);
      return true;
    } catch {
      return false;
    }
  }

  killGroup(signal = 'SIGKILL') {
    if (process.platform === 'win32') {
      try { this.child.kill(signal); } catch { /* already gone */ }
      return;
    }
    try { process.kill(-this.pid, signal); } catch { /* already gone */ }
  }

  async stop(graceMs = 5_000) {
    if (this.exited) return;
    try { this.child.kill('SIGTERM'); } catch { /* already gone */ }
    const clean = await Promise.race([this.exitPromise.then(() => true), sleep(graceMs).then(() => false)]);
    if (!clean) {
      this.killGroup('SIGKILL');
      await Promise.race([this.exitPromise, sleep(2_000)]);
    }
  }

  tail(lines = 20) {
    const all = this.output.split('\n').map((l) => l.trimEnd()).filter(Boolean);
    return all.slice(-lines).join('\n');
  }
}

// Run a short-lived command to completion (e.g. `ag node join`).
export function runCommand(name, command, args, { env, cwd, logPath }) {
  const proc = new Proc(name, command, args, { env, cwd, logPath });
  return proc.exitPromise.then(({ code, signal }) => ({ code, signal, output: proc.output }));
}

// Boss HTTP API client. Returns {status, ok, json, data, error, text}; never
// throws on non-2xx so callers can assert exact error codes.
export class HttpClient {
  constructor(baseURL, token = '') {
    this.baseURL = baseURL;
    this.token = token;
  }

  async request(method, pathname, { body, token = this.token, headers = {} } = {}) {
    const h = { ...headers };
    if (token) h.Authorization = `Bearer ${token}`;
    if (body !== undefined) h['Content-Type'] = 'application/json';
    const res = await fetch(this.baseURL + pathname, {
      method,
      headers: h,
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const text = await res.text();
    let json = null;
    try { json = text ? JSON.parse(text) : null; } catch { /* non-json error body */ }
    return {
      status: res.status,
      ok: res.ok,
      json,
      data: json && typeof json === 'object' ? json.data : undefined,
      error: json && typeof json === 'object' ? json.error : undefined,
      text,
    };
  }

  get(pathname, opts = {}) { return this.request('GET', pathname, opts); }
  post(pathname, body, opts = {}) { return this.request('POST', pathname, { ...opts, body }); }
  patch(pathname, body, opts = {}) { return this.request('PATCH', pathname, { ...opts, body }); }

  // Readable one-line description of a failed envelope for evidence/failures.
  static describe(resp) {
    if (!resp) return 'no response';
    const err = resp.error ? `${resp.error.code || '?'}: ${resp.error.message || ''}` : '';
    return `HTTP ${resp.status}${err ? ` (${err.trim()})` : ''}`;
  }
}

export function expectOk(resp, label) {
  if (resp.status !== 200 || !resp.json || resp.json.ok !== true) {
    throw new CheckError(`${label} failed: ${HttpClient.describe(resp)} body=${(resp.text || '').slice(0, 400)}`);
  }
  return resp.data;
}

// Read the node-local node.json written by `ag node join` / the local node.
export function readNodeConfig(dataDir) {
  const file = path.join(dataDir, 'node.json');
  if (!fs.existsSync(file)) return null;
  try {
    return JSON.parse(fs.readFileSync(file, 'utf8'));
  } catch {
    return null;
  }
}

// One agent-scoped MCP tools/call (same path the agents use over HTTP).
// The hub tolerates a missing Mcp-Session-Id for bearer-only clients.
export async function mcpTool(baseURL, agentToken, name, args = {}, { timeoutMs = 30_000 } = {}) {
  const deadline = Date.now() + timeoutMs;
  let last = '';
  for (let attempt = 0; attempt < 8; attempt += 1) {
    const resp = await fetch(`${baseURL}/mcp`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${agentToken}`,
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: `${name}-${Date.now()}`,
        method: 'tools/call',
        params: { name, arguments: args },
      }),
    });
    const text = await resp.text();
    let rpc = null;
    try { rpc = JSON.parse(text); } catch { /* keep raw */ }
    const sc = rpc && rpc.result ? rpc.result.structuredContent : null;
    if (sc && sc.ok === true) return hydrateTruncatedToolResult(sc.data);
    const code = sc && sc.error ? sc.error.code : (rpc && rpc.error ? rpc.error.code : '');
    last = `HTTP ${resp.status} ${text.slice(0, 500)}`;
    if (code === 'RATE_LIMITED') {
      await sleep(150 * (attempt + 1));
      continue;
    }
    if (Date.now() < deadline && !code) {
      // MCP wiring races can surface transient non-2xx while the hub boots.
      await sleep(150);
      continue;
    }
    break;
  }
  throw new CheckError(`MCP tool ${name} failed: ${last}`);
}

// D3 §2.2 inline cap (1KB / 100 lines): large tool results arrive as
// {truncated:true,tmpDir,file,bytes,lines,hint} instead of the real payload.
// The harness runs beside the hub, so follow the materialized output file and
// return the full JSON payload (e.g. room_read messages) to the flow.
export function hydrateTruncatedToolResult(data) {
  if (!data || typeof data !== 'object' || data.truncated !== true || !data.tmpDir || !data.file) return data;
  const file = path.isAbsolute(data.file) ? data.file : path.join(data.tmpDir, data.file);
  let raw;
  try {
    raw = fs.readFileSync(file, 'utf8');
  } catch (err) {
    throw new CheckError(`MCP result is truncated but ${file} could not be read: ${err.message}`);
  }
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

// Query the hub SQLite database for white-box evidence (deliveries applied,
// agents.node_id persisted). Returns null when sqlite3 is unavailable so the
// harness stays usable on minimal machines (API assertions still apply).
export function sqliteRows(dbPath, sql) {
  try {
    const out = execFileSync('sqlite3', ['-json', dbPath, sql], {
      encoding: 'utf8',
      timeout: 10_000,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    const trimmed = out.trim();
    if (!trimmed) return [];
    return JSON.parse(trimmed);
  } catch (err) {
    if (err && (err.code === 'ENOENT' || /not found|No such file/i.test(String(err.message)))) return null;
    // sqlite3 -json is not available in very old builds; report as unavailable.
    return null;
  }
}

// Raw HTTP WebSocket handshake against the hub's node endpoint with a bearer
// token; resolves with the HTTP status (401 for a rejected token).
export function wsHandshakeStatus(port, token, { timeoutMs = 10_000 } = {}) {
  return new Promise((resolve, reject) => {
    const headers = {
      Connection: 'Upgrade',
      Upgrade: 'websocket',
      'Sec-WebSocket-Key': 'dGhlIHNhbXBsZSBub25jZQ==',
      'Sec-WebSocket-Version': '13',
    };
    if (token) headers.Authorization = `Bearer ${token}`;
    const req = http.request({ host: '127.0.0.1', port, path: '/api/v1/nodes/ws', headers });
    const timer = setTimeout(() => {
      req.destroy();
      reject(new CheckError(`websocket handshake timed out after ${timeoutMs}ms`));
    }, timeoutMs);
    const done = (status, socket) => {
      clearTimeout(timer);
      if (socket) socket.destroy();
      resolve(status);
    };
    req.on('response', (res) => { res.resume(); done(res.statusCode); });
    req.on('upgrade', (res, socket) => done(res.statusCode, socket));
    req.on('error', (err) => { clearTimeout(timer); reject(err); });
    req.end();
  });
}

export function listDir(p) {
  try {
    return fs.readdirSync(p);
  } catch {
    return null;
  }
}

export function dirExists(p) {
  try {
    return fs.statSync(p).isDirectory();
  } catch {
    return false;
  }
}

export function readTail(filePath, lines = 15) {
  try {
    const text = fs.readFileSync(filePath, 'utf8');
    return text.split('\n').map((l) => l.trimEnd()).filter(Boolean).slice(-lines).join('\n');
  } catch {
    return '(log unavailable)';
  }
}
