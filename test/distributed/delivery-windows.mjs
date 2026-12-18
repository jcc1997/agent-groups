#!/usr/bin/env node
// N1 — deterministic delivery-window harness against a built agent-groups Hub.
//
// What this runs
//   Real Hub binary (`agent-groups hub`) on an ephemeral loopback port and a
//   throwaway temp data dir. For each window it creates a distinct node
//   identity with the real `agent-groups node join` CLI, then connects a
//   **scripted Node peer** to the real authenticated node WebSocket
//   (/api/v1/nodes/ws, `node.hello` / `node.welcome`, `node.ack`,
//   `node.agent.event`, `hub.agent.start`, `hub.agent.deliver`). The scripted
//   peer follows the Node checkpoint contract (persist lastAppliedSeq to
//   <nodeData>/agents/<agentId>/state.json before ACK; a replayed
//   seq <= lastAppliedSeq is acknowledged from persisted state without calling
//   the runtime). Its "runtime" is an in-memory receive counter + ack origin.
//
// Why a scripted Node peer instead of killing a real `node run` process
//   A real Node persists state.json immediately after Send returns; there is
//   no deterministic external way to kill it in the microsecond window between
//   "runtime accepted" and "checkpoint persisted" (window 2), or between
//   "checkpoint persisted" and "ACK written" (window 3). This harness moves
//   the process-exit point to explicit wire barriers controlled by the scripted
//   peer:
//     W1  deliver frame arrives, runtime has NOT received it -> socket closed,
//         no checkpoint advance, no ACK.
//     W2  runtime receive counted, checkpoint NOT persisted -> socket closed,
//         no ACK.
//     W3  runtime receive counted, checkpoint persisted to state.json ->
//         socket closed before node.ack is written (ACK lost to the Hub).
//   The real Node executor's own behavior at these boundaries is pinned by
//   Go tests in internal/node/delivery_window_test.go with backend barriers.
//   Together: Go = real Node Executor + controllable backend; this script =
//   real Hub binary deliver/ACK/replay/hello/settlement + scripted peer.
//
// What it records per window (printed as the matrix + JSON report)
//   - wire hub.agent.deliver attempts before/after reconnect (observed frames);
//   - runtime receives before/after reconnect (scripted peer counter);
//   - persisted state.json lastAppliedSeq before/after reconnect (real file);
//   - replayed/reconnect ACK frames sent by the peer (kind, seq, appliedMode,
//     processState, sessionId) or "none: hello.lastAppliedSeq settled";
//   - final Hub delivery row (status/seq/applied_mode/attempts), room cursor,
//     agent projection, and any hub "settled via lastAppliedSeq" log lines.
//
// Non-goals / gaps (also in docs/engineering/delivery-semantics.md)
//   - no exactly-once claim: W2 expects a duplicate runtime receive (total 2);
//     W1 and W3 expect total 1; all rows end `applied`;
//   - the scripted peer is a wire test double, not the real Node binary. Real
//     Node process crash points cannot be injected deterministically without
//     production test hooks, so those are left to the Go barrier tests;
//   - requires Node >= 20 (global fetch/WebSocket; Node 24 tested) and sqlite3
//     for white-box Hub row/cursor checks. Without sqlite3 the DB assertions
//     are recorded as an explicit GAP (node-side evidence still asserts).
//
// Usage:
//   node test/distributed/delivery-windows.mjs --bin /path/to/agent-groups
//   node test/distributed/delivery-windows.mjs --build
//   node test/distributed/delivery-windows.mjs --bin ... --keep --report /tmp/n1-report.json
//
// Every process uses explicit temp data dirs; ~/.agent-groups and
// ~/.agent-groups-node are never touched.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  CheckError,
  HttpClient,
  Proc,
  check,
  checkEqual,
  expectOk,
  freePort,
  readNodeConfig,
  readTail,
  runCommand,
  sqliteRows,
  waitFor,
} from './lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const RUN_ID = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;
const FAKE_RUNTIME_VERSION = 'scripted-fake-1';
// Test-only config: shorten the coalescing window so the boss message turns
// into a delivery row in ~60ms instead of the 1s production default. Retry
// values default to production (retry_max=3, backoff 200ms) so the Hub's real
// transport retry / hello replay / auto-drain paths all remain in play;
// --retry-max 0 leaves a single wire attempt so the hello.lastAppliedSeq
// settlement path is exercised deterministically.
const DELIVERY_WINDOW_MS = 60;

const WINDOWS = [
  {
    id: 'W1',
    key: 'win1',
    title: 'process exits BEFORE runtime receives delivery',
    crashPoint: 'before-runtime-receive',
    nodeName: 'n1-win1-scripted-node',
    agentName: 'n1-win1-leader',
    marker: `N1-W1-${RUN_ID}`,
  },
  {
    id: 'W2',
    key: 'win2',
    title: 'process exits AFTER runtime receives, BEFORE checkpoint/persistence',
    crashPoint: 'after-runtime-receive-before-checkpoint',
    nodeName: 'n1-win2-scripted-node',
    agentName: 'n1-win2-leader',
    marker: `N1-W2-${RUN_ID}`,
  },
  {
    id: 'W3',
    key: 'win3',
    title: 'process exits AFTER checkpoint persisted, BEFORE ACK reaches Hub',
    crashPoint: 'after-checkpoint-before-ack',
    nodeName: 'n1-win3-scripted-node',
    agentName: 'n1-win3-leader',
    marker: `N1-W3-${RUN_ID}`,
  },
];

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------

function usage() {
  return [
    'Usage: node test/distributed/delivery-windows.mjs [options]',
    '',
    'Options:',
    '  --bin <path>        use this agent-groups binary (default: <repo>/bin/agent-groups)',
    '  --build             build a fresh binary from current source into the temp run dir',
    '  --windows <ids>     comma-separated subset of W1,W2,W3 (default: all)',
    '  --retry-max <n>     delivery.retry_max in the temp hub config (default: 3; 0 = one wire attempt, hello replay settles W3)',
    '  --timeout <sec>     per-wait timeout (default 25)',
    '  --keep              keep the temp run dir even when all windows pass',
    '  --verbose           stream wire/ack evidence as it happens',
    '  --report <path>     also write the JSON report to this path',
    '  --help              show this help',
    '',
    'Requires Node >= 20 (global fetch/WebSocket) and sqlite3 for Hub row checks.',
    'Every process runs against explicit temp dirs; production data is never touched.',
  ].join('\n');
}

function parseArgs(argv) {
  const opts = {
    bin: '',
    build: false,
    windows: WINDOWS.map((w) => w.id),
    retryMax: 3,
    timeoutMs: Number(process.env.DIST_WAIT_TIMEOUT_MS || 25_000),
    keep: process.env.DIST_KEEP === '1',
    verbose: process.env.DIST_VERBOSE === '1',
    report: '',
    help: false,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--help' || arg === '-h') opts.help = true;
    else if (arg === '--bin') opts.bin = argv[++i] || '';
    else if (arg === '--build') opts.build = true;
    else if (arg === '--keep') opts.keep = true;
    else if (arg === '--verbose') opts.verbose = true;
    else if (arg === '--windows') {
      opts.windows = String(argv[++i] || '').split(',').map((s) => s.trim().toUpperCase()).filter(Boolean);
    } else if (arg === '--timeout') opts.timeoutMs = Number(argv[++i]) * 1000;
    else if (arg === '--retry-max') opts.retryMax = Number(argv[++i]);
    else if (arg === '--report') opts.report = argv[++i] || '';
    else throw new Error(`unknown option: ${arg}\n\n${usage()}`);
  }
  if (opts.help) return opts;
  if (!Number.isFinite(opts.timeoutMs) || opts.timeoutMs < 1000) throw new Error('invalid --timeout');
  if (!Number.isInteger(opts.retryMax) || opts.retryMax < 0) throw new Error('invalid --retry-max (integer >= 0)');
  const known = WINDOWS.map((w) => w.id);
  opts.windows = opts.windows.filter((id, idx, arr) => known.includes(id) && arr.indexOf(id) === idx);
  if (opts.windows.length === 0) throw new Error(`--windows must contain some of ${known.join(', ')}`);
  return opts;
}

const opts = parseArgs(process.argv.slice(2));
if (opts.help) {
  console.log(usage());
  process.exit(0);
}

// ---------------------------------------------------------------------------
// Run dir, output helpers
// ---------------------------------------------------------------------------

const startedAt = new Date().toISOString();
const startedMs = Date.now();
const runDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-delivery-windows-'));
const logsDir = path.join(runDir, 'logs');
fs.mkdirSync(logsDir, { recursive: true });

const dirs = {
  hubData: path.join(runDir, 'hub-data'),
  localNodeData: path.join(runDir, 'hub-data-node'),
  localWs: path.join(runDir, 'local-ws'),
  bin: path.join(runDir, 'bin', 'agent-groups'),
};

for (const win of WINDOWS) {
  win.nodeData = path.join(runDir, `${win.key}-node-data`);
  win.nodeWs = path.join(runDir, `${win.key}-node-ws`);
}

const ctx = {
  binPath: '',
  binHow: '',
  base: '',
  port: 0,
  token: '',
  api: null,
  hubVersion: '',
  hubProc: null,
  hubLog: path.join(logsDir, 'hub.log'),
  haveSqlite: false,
  sqliteGap: false,
  windows: [],
};

function say(line = '') {
  console.log(line);
}

function warn(line = '') {
  console.error(line);
}

function verbose(line) {
  if (opts.verbose) say(`  [wire] ${line}`);
}

function readJsonFile(filePath) {
  try {
    return JSON.parse(fs.readFileSync(filePath, 'utf8'));
  } catch {
    return null;
  }
}

function readLogSlice(file, offset) {
  try {
    const buf = fs.readFileSync(file);
    return buf.subarray(offset).toString('utf8');
  } catch {
    return '';
  }
}

function logOffset(file) {
  try {
    return fs.statSync(file).size;
  } catch {
    return 0;
  }
}

// Minimal deterministic event signal for the scripted Node: predicates are
// re-evaluated whenever the peer changes state (frame handled, socket closed,
// ack sent). No fixed sleeps are used as evidence; timeoutMs is only a guard.
class Signal {
  constructor() {
    this.waiters = [];
  }

  notify() {
    for (let i = this.waiters.length - 1; i >= 0; i -= 1) {
      const w = this.waiters[i];
      let value = null;
      try {
        value = w.pred();
      } catch {
        value = null;
      }
      if (value) {
        this.waiters.splice(i, 1);
        clearTimeout(w.timer);
        w.resolve(value);
      }
    }
  }

  wait(pred, label, timeoutMs) {
    let immediate = null;
    try {
      immediate = pred();
    } catch {
      immediate = null;
    }
    if (immediate) return Promise.resolve(immediate);
    return new Promise((resolve, reject) => {
      const waiter = {
        pred,
        resolve,
        timer: setTimeout(() => {
          this.waiters = this.waiters.filter((x) => x !== waiter);
          reject(new CheckError(`timed out after ${timeoutMs}ms waiting for ${label}`));
        }, timeoutMs),
      };
      this.waiters.push(waiter);
    });
  }
}

// ---------------------------------------------------------------------------
// Hub lifecycle
// ---------------------------------------------------------------------------

function childEnv(extra = {}) {
  return {
    ...process.env,
    // Never let ambient env point the harness at production data.
    AG_HOME: path.join(runDir, 'unused-hub-home'),
    AG_NODE_HOME: path.join(runDir, 'unused-node-home'),
    AG_NODE_WORKSPACE_ROOT: dirs.localWs,
    AG_FAKE_REPLY_TEMPLATE: '',
    ...extra,
  };
}

function hubConfigTOML(windowMs, retryMax) {
  return `# N1 delivery-windows harness config (temp data dir only)
[server]
host = "127.0.0.1"
port = 4517
public_url = ""

[obs]
enabled = true
log_level = "info"
retention_days = 7
max_total_mb = 500

[mcp]
tool_timeout_ms = 30000

[delivery]
window_ms = ${windowMs}
batch_limit = 20
retry_max = ${retryMax}
retry_backoff_ms = 200

[tmp]
retention_days = 7
max_per_agent_mb = 50

[autogit]
enabled = false
debounce_ms = 5000

[onboarding]
completed = false

[prompts]
role_leader = ""
role_niuma = ""
role_secretary = ""
`;
}

async function buildBinary() {
  if (opts.bin) {
    const bin = path.resolve(opts.bin);
    if (!fs.existsSync(bin)) throw new CheckError(`--bin not found: ${bin}`);
    return { bin, how: `--bin ${bin}` };
  }
  if (!opts.build) {
    const bin = path.join(repoRoot, 'bin', 'agent-groups');
    if (!fs.existsSync(bin)) {
      throw new CheckError([
        `hub/node binary not found: ${bin}`,
        '  build it first:  make build',
        '  or pass:         --bin <path>   (use an existing binary)',
        '                   --build         (build current source into the temp run dir)',
      ].join('\n'));
    }
    return { bin, how: 'default bin/agent-groups' };
  }
  fs.mkdirSync(path.dirname(dirs.bin), { recursive: true });
  const buildLog = path.join(logsDir, 'build.log');
  const proc = new Proc('build', 'go', ['build', '-ldflags', '-X main.version=0.0.0-n1-dist', '-o', dirs.bin, './cmd/agent-groups'], {
    cwd: repoRoot,
    env: { ...process.env, AG_E2E_FAKE_RUNTIME: '' },
    logPath: buildLog,
  });
  const result = await proc.waitForExit(180_000);
  if (result.code !== 0) {
    throw new CheckError(`go build failed (exit ${result.code}):\n${readTail(buildLog, 25)}`);
  }
  return { bin: dirs.bin, how: 'go build ./cmd/agent-groups (current source)' };
}

async function startHub() {
  ctx.port = await freePort();
  ctx.base = `http://127.0.0.1:${ctx.port}`;
  fs.mkdirSync(dirs.hubData, { recursive: true });
  const cfgPath = path.join(dirs.hubData, 'config.toml');
  fs.writeFileSync(cfgPath, hubConfigTOML(DELIVERY_WINDOW_MS, opts.retryMax), { mode: 0o600 });
  say(`starting hub on ${ctx.base} (data-dir ${dirs.hubData}, delivery.window_ms=${DELIVERY_WINDOW_MS}, delivery.retry_max=${opts.retryMax})`);
  const hub = new Proc('hub', ctx.binPath, ['hub', '--data-dir', dirs.hubData, '--host', '127.0.0.1', '--port', String(ctx.port)], {
    cwd: repoRoot,
    env: childEnv(),
    logPath: ctx.hubLog,
  });
  ctx.hubProc = hub;
  let match;
  try {
    match = await hub.waitForPattern(/[?&]token=([A-Za-z0-9_-]+)/, 40_000, 'hub boss token on stdout');
  } catch (err) {
    throw new CheckError(`hub did not print a boss token; log tail:\n${hub.tail(25)}`);
  }
  ctx.token = match[1];
  ctx.api = new HttpClient(ctx.base, ctx.token);
  await waitFor('hub /api/v1/health', async () => {
    try {
      const res = await fetch(`${ctx.base}/api/v1/health`);
      return res.ok;
    } catch {
      return false;
    }
  }, { timeoutMs: 20_000, intervalMs: 100 });
  try {
    const healthResp = await fetch(`${ctx.base}/api/v1/health`);
    const health = await healthResp.json();
    ctx.hubVersion = String((health && health.data && health.data.version) || health.version || '');
  } catch { /* fall through to meta */ }
  await waitFor('hub /api/v1/meta', async () => {
    const r = await ctx.api.get('/api/v1/meta');
    return r.status === 200 && r.json && r.json.ok === true;
  }, { timeoutMs: 20_000, intervalMs: 100 });
  if (!ctx.hubVersion) {
    // Fall back to a declared-range version; hub compatibility accepts any
    // label inside [1.0.1, 1.1.0).
    ctx.hubVersion = '1.0.1';
  }
  say(`hub ready (pid ${hub.pid}); hub build=${ctx.hubVersion}; boss token captured from stdout`);
}

// ---------------------------------------------------------------------------
// Scripted Node peer
// ---------------------------------------------------------------------------

class ScriptedNode {
  constructor({ win, cfg, hubPort, hubVersion, timeoutMs }) {
    this.win = win;
    this.cfg = cfg;
    this.hubPort = hubPort;
    this.hubVersion = hubVersion;
    this.timeoutMs = timeoutMs;
    this.wsURL = `ws://127.0.0.1:${hubPort}/api/v1/nodes/ws`;
    this.signal = new Signal();
    this.connections = [];
    this.connSeq = 0;
    this.persisted = new Map(); // agentId -> state.json contents
    this.processStates = new Map(); // in-memory processState (restart -> stopped)
    this.startLog = [];
    this.ackLog = [];
    this.wireDeliverLog = [];
    this.runtimeReceiveLog = [];
    this.crashLog = [];
    this.frameErrors = [];
    this.helloLog = [];
  }

  get nodeDataDir() {
    return this.win.nodeData;
  }

  statePath(agentId) {
    return path.join(this.nodeDataDir, 'agents', agentId, 'state.json');
  }

  readStateFile(agentId) {
    return readJsonFile(this.statePath(agentId));
  }

  reloadPersistedFromDisk() {
    // Mirrors Node Executor.loadPersistedStates: state.json entries load as
    // processState=stopped in memory (the runtime process is gone), keeping
    // sessionId / lastAppliedSeq / lastAppliedMode.
    this.persisted = new Map();
    this.processStates = new Map();
    const agentsDir = path.join(this.nodeDataDir, 'agents');
    let entries = [];
    try {
      entries = fs.readdirSync(agentsDir, { withFileTypes: true });
    } catch {
      entries = [];
    }
    for (const ent of entries) {
      if (!ent.isDirectory()) continue;
      const p = readJsonFile(path.join(agentsDir, ent.name, 'state.json'));
      if (!p || !p.agentId) continue;
      this.persisted.set(p.agentId, p);
      this.processStates.set(p.agentId, 'stopped');
    }
  }

  helloAgents() {
    const out = [];
    for (const p of this.persisted.values()) {
      out.push({
        agentId: p.agentId,
        status: 'stopped',
        processState: 'stopped',
        sessionId: p.sessionId || '',
        lastAppliedSeq: Number(p.lastAppliedSeq || 0),
      });
    }
    out.sort((a, b) => a.agentId.localeCompare(b.agentId));
    return out;
  }

  persist(agentId, next) {
    // Mirrors Executor.persistState: dir 0700, file 0600, temp+rename.
    const dir = path.join(this.nodeDataDir, 'agents', agentId);
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
    const p = {
      version: 1,
      agentId,
      sessionId: next.sessionId || '',
      processState: next.processState || 'active',
      lastAppliedSeq: Number(next.lastAppliedSeq || 0),
      lastAppliedMode: next.lastAppliedMode || '',
      updatedAt: new Date().toISOString(),
    };
    const target = path.join(dir, 'state.json');
    const tmp = path.join(dir, 'state.json.tmp');
    fs.writeFileSync(tmp, `${JSON.stringify(p, null, 2)}\n`, { mode: 0o600 });
    fs.chmodSync(tmp, 0o600);
    fs.renameSync(tmp, target);
    this.persisted.set(agentId, p);
    return p;
  }

  send(conn, frame) {
    if (conn.crashed || conn.closed) return false;
    try {
      if (conn.ws.readyState !== 1) return false;
      conn.ws.send(JSON.stringify(frame));
      return true;
    } catch (err) {
      this.frameErrors.push(`send failed: ${err && err.message ? err.message : err}`);
      return false;
    }
  }

  async connect(phase) {
    const idx = ++this.connSeq;
    const ws = new WebSocket(this.wsURL, { headers: { Authorization: `Bearer ${this.cfg.token}` } });
    const conn = {
      idx,
      phase,
      ws,
      welcome: null,
      closed: false,
      crashed: false,
      frames: [],
      starts: 0,
      delivers: 0,
      opened: false,
    };
    conn.closedPromise = new Promise((resolve) => {
      conn.resolveClosed = resolve;
    });
    this.connections.push(conn);

    ws.addEventListener('message', (ev) => {
      if (conn.crashed) return;
      let raw;
      try {
        if (typeof ev.data === 'string') raw = ev.data;
        else if (ev.data instanceof ArrayBuffer) raw = Buffer.from(ev.data).toString('utf8');
        else raw = String(ev.data);
        const frame = JSON.parse(raw);
        conn.frames.push(frame);
        this.onFrame(conn, frame);
      } catch (err) {
        this.frameErrors.push(`frame handling failed: ${err && err.stack ? err.stack : err}`);
      }
      this.signal.notify();
    });
    ws.addEventListener('close', () => {
      conn.closed = true;
      conn.resolveClosed();
      this.signal.notify();
    });
    ws.addEventListener('error', () => {
      this.signal.notify();
    });

    try {
      await new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          reject(new CheckError(`${this.win.id} node websocket connect timed out`));
        }, this.timeoutMs);
        ws.addEventListener('open', () => {
          clearTimeout(timer);
          conn.opened = true;
          resolve();
        });
        ws.addEventListener('error', () => {
          if (!conn.opened) {
            clearTimeout(timer);
            reject(new CheckError(`${this.win.id} node websocket connect failed (auth/upgrade rejected?)`));
          }
        });
      });
    } catch (err) {
      try { ws.close(); } catch { /* gone */ }
      throw err;
    }

    const hello = {
      protocol: 1,
      version: this.hubVersion,
      platform: process.platform,
      arch: process.arch,
      capabilities: { runtimes: [{ id: 'fake', version: 'in-process' }] },
      agents: this.helloAgents(),
    };
    this.helloLog.push({ conn: idx, phase, agents: hello.agents });
    this.send(conn, { type: 'node.hello', payload: hello });
    await this.signal.wait(() => conn.welcome, `${this.win.id} node.welcome on conn#${idx} (phase=${phase})`, this.timeoutMs);
    verbose(`${this.win.id} conn#${idx} (${phase}) connected/welcomed; hello agents=${JSON.stringify(hello.agents)}`);
    return conn;
  }

  async connectFirst() {
    this.reloadPersistedFromDisk();
    return this.connect('first');
  }

  async connectReconnect() {
    // Simulated process restart: state is whatever survived on disk.
    this.reloadPersistedFromDisk();
    const conn = await this.connect('reconnect');
    return conn;
  }

  onFrame(conn, frame) {
    if (frame.type === 'node.welcome') {
      conn.welcome = frame.payload || {};
      if (conn.welcome.error) {
        throw new CheckError(`${this.win.id} node.welcome error: ${conn.welcome.error}`);
      }
      return;
    }
    if (frame.type === 'hub.agent.start') {
      this.onStart(conn, frame, frame.payload || {});
      return;
    }
    if (frame.type === 'hub.agent.deliver') {
      this.onDeliver(conn, frame, frame.payload || {});
      return;
    }
    if (frame.type === 'hub.agent.stop' || frame.type === 'hub.agent.cancel') {
      const p = frame.payload || {};
      const agentId = p.agentId || '';
      if (frame.type === 'hub.agent.stop') this.processStates.set(agentId, 'stopped');
      this.send(conn, {
        type: 'node.ack',
        payload: {
          commandId: frame.id,
          sessionId: (this.persisted.get(agentId) || {}).sessionId || '',
          processState: this.processStates.get(agentId) || 'active',
        },
      });
      return;
    }
    if (frame.type === 'hub.node.revoked') {
      verbose(`${this.win.id} conn#${conn.idx} received hub.node.revoked`);
    }
  }

  onStart(conn, frame, p) {
    const spec = p.spec || {};
    const agentId = p.agentId || spec.agentId || '';
    if (!agentId) return;
    const existing = this.persisted.get(agentId) || {};
    // The Hub's agents.session_id is the source of truth when present; a
    // restart-loaded checkpoint/persisted session is kept otherwise.
    const sessionId = String(spec.sessionId || existing.sessionId || `sess-${agentId}`);
    const next = {
      sessionId,
      processState: 'active',
      lastAppliedSeq: Number(existing.lastAppliedSeq || 0),
      lastAppliedMode: existing.lastAppliedMode || '',
    };
    this.processStates.set(agentId, 'active');
    this.persist(agentId, next);
    conn.starts += 1;
    this.startLog.push({
      conn: conn.idx,
      phase: conn.phase,
      agentId,
      specSessionId: String(spec.sessionId || ''),
      sessionId,
      persistedSeq: next.lastAppliedSeq,
    });
    verbose(`${this.win.id} conn#${conn.idx} (${conn.phase}) hub.agent.start agent=${agentId} specSession=${spec.sessionId || '(empty)'} -> session=${sessionId}`);
    // Node handles hub.agent.start by persisting state, then acking with the
    // resulting session/processState (Executor.handleStart).
    this.send(conn, {
      type: 'node.ack',
      payload: {
        commandId: frame.id,
        sessionId,
        runtimeVersion: FAKE_RUNTIME_VERSION,
        processState: 'active',
      },
    });
    // The real runtime emits ready after spawn; the Hub uses it to persist
    // agents.session_id. Our scripted runtime emits the same normalized event.
    this.send(conn, {
      type: 'node.agent.event',
      payload: {
        agentId,
        type: 'ready',
        status: 'idle',
        sessionId,
        runtimeVersion: FAKE_RUNTIME_VERSION,
      },
    });
  }

  recordRuntimeReceive(conn, agentId, seq, p) {
    const rec = {
      conn: conn.idx,
      phase: conn.phase,
      agentId,
      seq,
      deliveryId: p.deliveryId || '',
      at: new Date().toISOString(),
    };
    this.runtimeReceiveLog.push(rec);
    verbose(`${this.win.id} conn#${conn.idx} (${conn.phase}) RUNTIME RECEIVED seq=${seq} delivery=${p.deliveryId}`);
    return rec;
  }

  recordAck(kind, conn, entry, ack) {
    const rec = {
      kind,
      conn: conn.idx,
      phase: conn.phase,
      agentId: entry.agentId,
      seq: ack.seq,
      appliedMode: ack.appliedMode || '',
      processState: ack.processState || '',
      sessionId: ack.sessionId || '',
      errorCode: ack.errorCode || '',
      deliveryId: ack.deliveryId || '',
    };
    this.ackLog.push(rec);
    verbose(`${this.win.id} conn#${conn.idx} (${conn.phase}) ACK kind=${kind} seq=${ack.seq} appliedMode=${ack.appliedMode || ''} processState=${ack.processState || ''}`);
    return rec;
  }

  crash(conn, entry) {
    if (conn.crashed) return;
    conn.crashed = true;
    this.crashLog.push({
      conn: conn.idx,
      phase: conn.phase,
      action: entry.action,
      deliveryId: entry.deliveryId,
      seq: entry.seq,
      persistedSeqAtCrash: Number((this.persisted.get(entry.agentId) || {}).lastAppliedSeq || 0),
      runtimeReceivesAtCrash: this.runtimeReceiveLog.length,
      ackSent: false,
      at: new Date().toISOString(),
    });
    verbose(`${this.win.id} conn#${conn.idx} (${conn.phase}) CRASH action=${entry.action} (socket closed without ACK)`);
    try {
      conn.ws.close(1000, 'simulated-node-process-exit');
    } catch { /* already gone */ }
    this.signal.notify();
  }

  async awaitCrashClosed(conn) {
    await this.signal.wait(() => conn.closed, `${this.win.id} crashed socket close on conn#${conn.idx}`, this.timeoutMs);
  }

  onDeliver(conn, frame, p) {
    const agentId = p.agentId || '';
    const seq = Number(p.seq || 0);
    const mode = String(p.mode || 'followup');
    const entry = {
      index: this.wireDeliverLog.length + 1,
      conn: conn.idx,
      phase: conn.phase,
      agentId,
      deliveryId: p.deliveryId || '',
      seq,
      mode,
      action: '',
      ackKind: '',
    };
    this.wireDeliverLog.push(entry);
    conn.delivers += 1;
    verbose(`${this.win.id} conn#${conn.idx} (${conn.phase}) hub.agent.deliver seq=${seq} delivery=${p.deliveryId} (attempt#${entry.index})`);

    if (conn.phase === 'first') {
      if (this.win.crashPoint === 'before-runtime-receive') {
        // Window 1: the peer exits before handing the delivery to its runtime.
        entry.action = 'crash-before-runtime-receive';
        this.crash(conn, entry);
        return;
      }
      if (this.win.crashPoint === 'after-runtime-receive-before-checkpoint') {
        // Window 2: runtime accepted the delivery, then the process exits
        // before persisting the checkpoint (no state.json advance, no ACK).
        this.recordRuntimeReceive(conn, agentId, seq, p);
        entry.action = 'crash-after-runtime-receive-before-checkpoint';
        this.crash(conn, entry);
        return;
      }
      if (this.win.crashPoint === 'after-checkpoint-before-ack') {
        // Window 3: runtime accepted + checkpoint persisted to state.json,
        // then the process exits before node.ack reaches the Hub.
        this.recordRuntimeReceive(conn, agentId, seq, p);
        const existing = this.persisted.get(agentId) || { sessionId: `sess-${agentId}` };
        this.processStates.set(agentId, 'active');
        this.persist(agentId, {
          sessionId: existing.sessionId || `sess-${agentId}`,
          processState: 'active',
          lastAppliedSeq: seq > 0 ? seq : Number(existing.lastAppliedSeq || 0),
          lastAppliedMode: seq > 0 ? mode : existing.lastAppliedMode || '',
        });
        entry.action = 'crash-after-checkpoint-before-ack';
        this.crash(conn, entry);
        return;
      }
      throw new CheckError(`unknown crash point ${this.win.crashPoint}`);
    }

    // ---- Post-reconnect (or any later delivery): Node checkpoint contract ----
    const existing = this.persisted.get(agentId) || {
      agentId,
      sessionId: `sess-${agentId}`,
      lastAppliedSeq: 0,
      lastAppliedMode: '',
    };
    if (seq > 0 && seq <= Number(existing.lastAppliedSeq || 0)) {
      // Replayed seq <= persisted lastAppliedSeq: acknowledge from state; the
      // runtime is NOT called and the stopped agent is not woken.
      const ack = {
        commandId: frame.id,
        deliveryId: p.deliveryId || '',
        seq,
        appliedMode: existing.lastAppliedMode || mode,
        sessionId: existing.sessionId || `sess-${agentId}`,
        runtimeVersion: FAKE_RUNTIME_VERSION,
        processState: this.processStates.get(agentId) || 'stopped',
      };
      entry.action = 'dedupe-ack-from-persisted-checkpoint';
      entry.ackKind = 'dedupe';
      this.recordAck('dedupe', conn, entry, ack);
      this.send(conn, { type: 'node.ack', payload: ack });
      return;
    }

    // Normal apply: runtime receives it once, the checkpoint is persisted
    // before the success ACK is written.
    this.recordRuntimeReceive(conn, agentId, seq, p);
    const sessionId = existing.sessionId || `sess-${agentId}`;
    this.processStates.set(agentId, 'active');
    const next = this.persist(agentId, {
      sessionId,
      processState: 'active',
      lastAppliedSeq: seq > 0 ? seq : Number(existing.lastAppliedSeq || 0),
      lastAppliedMode: seq > 0 ? mode : existing.lastAppliedMode || '',
    });
    const ack = {
      commandId: frame.id,
      deliveryId: p.deliveryId || '',
      seq,
      appliedMode: mode,
      sessionId,
      runtimeVersion: FAKE_RUNTIME_VERSION,
      processState: 'active',
    };
    entry.action = 'runtime-receive-persist-checkpoint-ack';
    entry.ackKind = 'runtime';
    entry.persistedSeqAfter = next.lastAppliedSeq;
    this.recordAck('runtime', conn, entry, ack);
    this.send(conn, { type: 'node.ack', payload: ack });
  }
}

// ---------------------------------------------------------------------------
// Hub API / DB helpers
// ---------------------------------------------------------------------------

function sqlLit(value) {
  return `'${String(value).replace(/'/g, "''")}'`;
}

function dbPath() {
  return path.join(dirs.hubData, 'hub.db');
}

function deliveriesFor(agentId) {
  return sqliteRows(dbPath(), `SELECT id, agent_id, room_id, seq, status, applied_mode, attempts, last_error, message_ids FROM deliveries WHERE agent_id=${sqlLit(agentId)} ORDER BY seq ASC, rowid ASC`);
}

function cursorFor(agentId, roomId) {
  const rows = sqliteRows(dbPath(), `SELECT last_seq FROM cursors WHERE member_id=${sqlLit(agentId)} AND scope=${sqlLit(`room:${roomId}`)} LIMIT 1`);
  if (!rows || rows.length === 0) return 0;
  return Number(rows[0].last_seq || 0);
}

async function joinNodeIdentity(win) {
  fs.mkdirSync(win.nodeData, { recursive: true, mode: 0o700 });
  fs.mkdirSync(win.nodeWs, { recursive: true, mode: 0o700 });
  const issued = expectOk(await ctx.api.post('/api/v1/nodes/join-token', {}), `${win.id} POST /nodes/join-token`);
  check(typeof issued.token === 'string' && issued.token.length > 0, `${win.id} join-token response missing token`);
  const joinLog = path.join(logsDir, `${win.key}-join.log`);
  const join = await runCommand(`${win.key}-join`, ctx.binPath, [
    'node', 'join', '--hub', ctx.base, '--token', issued.token, '--name', win.nodeName,
    '--data-dir', win.nodeData, '--workspace-root', win.nodeWs,
  ], {
    cwd: repoRoot,
    env: childEnv({ AG_NODE_WORKSPACE_ROOT: win.nodeWs }),
    logPath: joinLog,
  });
  if (join.code !== 0) {
    throw new CheckError(`${win.id} node join failed (exit ${join.code}):\n${join.output.slice(-1500)}\n${readTail(joinLog, 15)}`);
  }
  const cfg = readNodeConfig(win.nodeData);
  check(cfg && cfg.nodeId && cfg.token, `${win.id} node.json missing nodeId/token after join`);
  return cfg;
}

async function waitNodeOnline(nodeId, label) {
  return waitFor(`${label} node ${nodeId} online`, async () => {
    const r = await ctx.api.get(`/api/v1/nodes/${nodeId}`);
    if (r.status !== 200 || !r.json || r.json.ok !== true) return null;
    const node = r.data && r.data.node;
    return node && node.status === 'online' ? node : null;
  }, { timeoutMs: opts.timeoutMs, intervalMs: 60 });
}

async function createLeaderOnNode(win, nodeId) {
  const created = expectOk(await ctx.api.post('/api/v1/agents', {
    name: win.agentName,
    runtime: 'fake',
    nodeId,
  }), `${win.id} POST /agents on scripted node`);
  const agent = created.agent;
  check(agent && agent.id, `${win.id} create leader response missing agent.id`);
  checkEqual(agent.nodeId, nodeId, `${win.id} created leader nodeId`);
  check(created.roomId, `${win.id} create leader response missing roomId`);
  return { agent, roomId: created.roomId };
}

async function startLeader(win, agentId) {
  const started = expectOk(await ctx.api.post(`/api/v1/agents/${agentId}/start`, {}), `${win.id} POST /agents/${agentId}/start`);
  check(started && started.agent, `${win.id} start response missing agent`);
  return started.agent;
}

async function sendBossMarker(win, roomId) {
  const data = expectOk(await ctx.api.post(`/api/v1/rooms/${roomId}/messages`, {
    kind: 'text',
    text: `${win.marker} window payload`,
  }), `${win.id} POST /rooms/${roomId}/messages`);
  const msg = data.message || data;
  check(msg && msg.id, `${win.id} boss message response missing id`);
  return msg;
}

function summarizeAck(a) {
  return {
    kind: a.kind,
    conn: a.conn,
    phase: a.phase,
    seq: a.seq,
    appliedMode: a.appliedMode,
    processState: a.processState,
    sessionId: a.sessionId,
    errorCode: a.errorCode,
  };
}

// ---------------------------------------------------------------------------
// One window
// ---------------------------------------------------------------------------

async function runWindow(win) {
  const t0 = Date.now();
  const evidence = [];
  const ev = (line) => {
    evidence.push(line);
    if (opts.verbose) say(`    ${line}`);
  };
  const logStart = logOffset(ctx.hubLog);

  // --- join identity + connect (phase=first) ---
  const cfg = await joinNodeIdentity(win);
  const node = new ScriptedNode({
    win,
    cfg,
    hubPort: ctx.port,
    hubVersion: ctx.hubVersion,
    timeoutMs: opts.timeoutMs,
  });
  const conn1 = await node.connectFirst();
  await waitNodeOnline(cfg.nodeId, win.id);
  ev(`node ${cfg.nodeId} joined via CLI and online via scripted WSS peer (hello agents=[])`);

  // --- create + start leader on the scripted node ---
  const { agent, roomId } = await createLeaderOnNode(win, cfg.nodeId);
  const agentId = agent.id;
  await startLeader(win, agentId);
  await node.signal.wait(() => node.startLog.some((s) => s.agentId === agentId && s.conn === conn1.idx), `${win.id} first hub.agent.start ack`, opts.timeoutMs);
  ev(`agent ${agentId} created on node ${cfg.nodeId} and started (hub.agent.start acked by scripted peer)`);

  // --- boss marker -> coalescing window -> one persistent delivery row ---
  const msg = await sendBossMarker(win, roomId);
  const msgSeq = Number(msg.seq || 0);
  ev(`boss marker ${msg.id} (room ${roomId}, seq=${msgSeq}) sent`);

  // --- barrier: wait for the peer's declared crash point ---
  await node.signal.wait(() => node.wireDeliverLog.length >= 1 && node.crashLog.length >= 1,
    `${win.id} deliver frame + crash barrier`, opts.timeoutMs);
  const crash = node.crashLog[0];
  await node.awaitCrashClosed(conn1);
  checkEqual(crash.action, win.crashPoint === 'before-runtime-receive'
    ? 'crash-before-runtime-receive'
    : win.crashPoint === 'after-runtime-receive-before-checkpoint'
      ? 'crash-after-runtime-receive-before-checkpoint'
      : 'crash-after-checkpoint-before-ack', `${win.id} crash barrier action`);
  checkEqual(crash.conn, conn1.idx, `${win.id} crash on first connection`);
  const firstPhaseDeliverAcks = node.ackLog.filter((a) => a.phase === 'first' && a.kind !== 'start');
  checkEqual(firstPhaseDeliverAcks.length, 0, `${win.id} no deliver ACK reached Hub before crash`);

  const stateBefore = node.readStateFile(agentId) || {};
  const runtimeReceivesBefore = node.runtimeReceiveLog.filter((r) => r.phase === 'first').length;
  const persistedSeqBefore = Number(stateBefore.lastAppliedSeq || 0);
  const exp = {
    W1: { runtimeReceivesBefore: 0, persistedSeqBefore: 0 },
    W2: { runtimeReceivesBefore: 1, persistedSeqBefore: 0 },
    W3: { runtimeReceivesBefore: 1, persistedSeqBefore: 1 },
  }[win.id];
  checkEqual(runtimeReceivesBefore, exp.runtimeReceivesBefore, `${win.id} runtime receives before crash`);
  checkEqual(persistedSeqBefore, exp.persistedSeqBefore, `${win.id} persisted lastAppliedSeq before crash`);
  const firstConnWireDelivers = node.wireDeliverLog.filter((d) => d.phase === 'first').length;
  checkEqual(firstConnWireDelivers, 1, `${win.id} wire deliver attempts before crash`);
  ev(`crash barrier: action=${crash.action}; wireDeliver(before)=${firstConnWireDelivers}; runtimeReceives(before)=${runtimeReceivesBefore}; persistedSeq(before)=${persistedSeqBefore}; deliver ACKs sent before crash=0`);

  // --- process restart + reconnect: hello carries persisted state.json ---
  const conn2 = await node.connectReconnect();
  const hello2 = node.helloLog[node.helloLog.length - 1];
  check(hello2 && hello2.phase === 'reconnect', `${win.id} reconnect hello recorded`);
  const helloAgent = (hello2.agents || []).find((a) => a.agentId === agentId);
  check(helloAgent, `${win.id} reconnect hello must list agent ${agentId} from state.json`);
  checkEqual(Number(helloAgent.lastAppliedSeq || 0), persistedSeqBefore, `${win.id} reconnect hello lastAppliedSeq`);
  checkEqual(helloAgent.processState, 'stopped', `${win.id} reconnect hello processState (restart-loaded)`);
  ev(`reconnect conn#${conn2.idx}: node.hello agents=${JSON.stringify(hello2.agents)}`);

  // --- wait for the Hub to settle the delivery row (DB white-box) ---
  let rows = null;
  if (ctx.haveSqlite) {
    rows = await waitFor(`${win.id} delivery row applied`, () => {
      const r = deliveriesFor(agentId);
      if (!r || r.length !== 1) return null;
      return r[0].status === 'applied' ? r : null;
    }, { timeoutMs: opts.timeoutMs, intervalMs: 50 });
    await waitFor(`${win.id} room cursor caught up`, () => {
      const c = cursorFor(agentId, roomId);
      return c >= msgSeq ? c : null;
    }, { timeoutMs: opts.timeoutMs, intervalMs: 50 });
  } else {
    ctx.sqliteGap = true;
    // No sqlite3: wait on node-side evidence (runtime ack or dedupe ack) for
    // W1/W2; for W3 wait until either a dedupe ack exists or the Hub's
    // settlement log line appears.
    if (win.id === 'W3') {
      await waitFor(`${win.id} settlement/ack without sqlite3`, () => {
        const slice = readLogSlice(ctx.hubLog, logStart);
        return slice.includes('delivery settled via lastAppliedSeq') || node.ackLog.some((a) => a.phase === 'reconnect' && a.kind === 'dedupe')
          ? true : null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 100 });
    } else {
      await node.signal.wait(() => node.ackLog.some((a) => a.phase === 'reconnect' && a.kind === 'runtime'), `${win.id} reconnect runtime ack`, opts.timeoutMs);
    }
  }

  // Wait for the Hub's settle log line only when no post-reconnect deliver was
  // sent (i.e. hello.lastAppliedSeq settled the row directly); this also
  // captures the white-box log evidence without a blind sleep.
  const postReconnectDeliversAtSettle = node.wireDeliverLog.filter((d) => d.phase !== 'first').length;
  if (postReconnectDeliversAtSettle === 0) {
    try {
      await waitFor(`${win.id} hub settle log`, () => {
        const slice = readLogSlice(ctx.hubLog, logStart);
        return slice.includes('delivery settled via lastAppliedSeq') ? true : null;
      }, { timeoutMs: 3000, intervalMs: 50 });
    } catch { /* log optional; wire evidence is authoritative */ }
  }

  // Snapshot observations after the Hub settled the row.
  const stateAfter = node.readStateFile(agentId) || {};
  const persistedSeqAfter = Number(stateAfter.lastAppliedSeq || 0);
  const runtimeReceives = node.runtimeReceiveLog.map((r) => ({ conn: r.conn, phase: r.phase, seq: r.seq }));
  const runtimeReceivesAfter = node.runtimeReceiveLog.filter((r) => r.phase === 'reconnect').length;
  const runtimeReceivesTotal = node.runtimeReceiveLog.length;
  const wireDeliverBefore = node.wireDeliverLog.filter((d) => d.phase === 'first').length;
  const wireDeliverAfter = node.wireDeliverLog.filter((d) => d.phase !== 'first').length;
  const reconnectAcks = node.ackLog.filter((a) => a.phase === 'reconnect').map(summarizeAck);
  const firstDeliverAcks = node.ackLog.filter((a) => a.phase === 'first' && a.kind !== 'start').map(summarizeAck);
  const hubLogSlice = readLogSlice(ctx.hubLog, logStart);
  const settleLogLines = hubLogSlice.split('\n').filter((l) => l.includes('delivery settled via lastAppliedSeq') && l.includes(agentId));

  // --- window-specific invariants ---
  if (win.id === 'W1') {
    checkEqual(runtimeReceivesTotal, 1, 'W1 runtime receives total (exit before runtime receive -> exactly 1 after reconnect)');
    checkEqual(persistedSeqAfter, 1, 'W1 persisted lastAppliedSeq after reconnect');
    const runtimeAcks = reconnectAcks.filter((a) => a.kind === 'runtime');
    check(runtimeAcks.length >= 1, `W1 reconnect must send at least one success ACK; got ${JSON.stringify(reconnectAcks)}`);
    checkEqual(runtimeAcks[0].seq, 1, 'W1 reconnect ACK seq');
    checkEqual(runtimeAcks[0].appliedMode, 'followup', 'W1 reconnect ACK appliedMode');
    checkEqual(runtimeAcks[0].errorCode, '', 'W1 reconnect ACK errorCode');
    check(wireDeliverAfter >= 1, 'W1 Hub must resend the pending seq after reconnect');
  } else if (win.id === 'W2') {
    checkEqual(runtimeReceivesTotal, 2, 'W2 runtime receives total (duplicate application possible before checkpoint; at-least-once)');
    checkEqual(runtimeReceivesAfter, 1, 'W2 runtime receives after reconnect');
    checkEqual(persistedSeqAfter, 1, 'W2 persisted lastAppliedSeq after reconnect');
    const runtimeAcks = reconnectAcks.filter((a) => a.kind === 'runtime');
    check(runtimeAcks.length >= 1, `W2 reconnect must send at least one success ACK; got ${JSON.stringify(reconnectAcks)}`);
    checkEqual(runtimeAcks[0].seq, 1, 'W2 reconnect ACK seq');
    checkEqual(runtimeAcks[0].appliedMode, 'followup', 'W2 reconnect ACK appliedMode');
    checkEqual(runtimeAcks[0].errorCode, '', 'W2 reconnect ACK errorCode');
    check(wireDeliverAfter >= 1, 'W2 Hub must resend the pending seq after reconnect');
  } else if (win.id === 'W3') {
    checkEqual(runtimeReceivesTotal, 1, 'W3 runtime receives total (checkpoint persisted before crash -> no duplicate runtime receive)');
    checkEqual(runtimeReceivesAfter, 0, 'W3 runtime receives after reconnect (must be zero)');
    checkEqual(persistedSeqAfter, 1, 'W3 persisted lastAppliedSeq after reconnect');
    check(wireDeliverBefore === 1, 'W3 initial wire deliver');
    const runtimeAcksAfter = reconnectAcks.filter((a) => a.kind === 'runtime');
    checkEqual(runtimeAcksAfter.length, 0, `W3 no post-reconnect runtime ACK allowed (got ${JSON.stringify(runtimeAcksAfter)})`);
    for (const a of reconnectAcks.filter((x) => x.kind === 'dedupe')) {
      checkEqual(a.seq, 1, 'W3 dedupe ACK seq');
      checkEqual(a.appliedMode, 'followup', 'W3 dedupe ACK appliedMode (persisted mode wins)');
      checkEqual(a.errorCode, '', 'W3 dedupe ACK errorCode');
    }
    check(wireDeliverAfter === 0 || reconnectAcks.some((a) => a.kind === 'dedupe') || settleLogLines.length > 0,
      `W3 reconnect must either settle via hello.lastAppliedSeq (no resend) or dedupe-ack any wire resend from persisted state; wireAfter=${wireDeliverAfter}, acks=${JSON.stringify(reconnectAcks)}`);
  }

  // --- final Hub row / cursor / projection ---
  let rowSummary = 'GAP: sqlite3 unavailable (Hub delivery row not inspected)';
  let cursor = null;
  let deliveryRows = null;
  if (ctx.haveSqlite) {
    deliveryRows = deliveriesFor(agentId);
    check(Array.isArray(deliveryRows) && deliveryRows.length === 1, `${win.id} exactly one delivery row for agent, got ${JSON.stringify(deliveryRows)}`);
    const row = deliveryRows[0];
    checkEqual(row.status, 'applied', `${win.id} final delivery status`);
    checkEqual(Number(row.seq), 1, `${win.id} final delivery seq`);
    checkEqual(row.applied_mode, 'followup', `${win.id} final delivery applied_mode`);
    const ids = JSON.parse(row.message_ids || '[]');
    check(ids.includes(msg.id), `${win.id} final delivery row message_ids must include marker message ${msg.id}; got ${row.message_ids}`);
    cursor = cursorFor(agentId, roomId);
    check(cursor >= msgSeq, `${win.id} final cursor ${cursor} must be >= message seq ${msgSeq}`);
    rowSummary = {
      id: row.id,
      seq: Number(row.seq),
      status: row.status,
      appliedMode: row.applied_mode,
      attempts: Number(row.attempts || 0),
      lastError: row.last_error || '',
    };
  }

  const agentDetail = expectOk(await ctx.api.get(`/api/v1/agents/${agentId}`), `${win.id} GET /agents/${agentId}`);
  const finalAgent = agentDetail.agent || {};
  const sessionAck = node.ackLog.find((a) => a.sessionId && a.phase !== 'first') || node.ackLog.find((a) => a.sessionId);
  const sessionId = (node.persisted.get(agentId) || {}).sessionId || '';
  check(sessionId, `${win.id} final persisted sessionId must be non-empty`);
  if (sessionAck) checkEqual(sessionId, sessionAck.sessionId, `${win.id} final persisted sessionId unchanged from acked session`);

  // Final peer-side contract evidence.
  checkEqual(Number(stateAfter.lastAppliedSeq || 0), 1, `${win.id} state.json checkpoint=1`);
  checkEqual(stateAfter.lastAppliedMode, 'followup', `${win.id} state.json lastAppliedMode=followup`);

  const reconnectAckSummary = win.id === 'W3' && reconnectAcks.length === 0
    ? ['none: reconnect wire deliver=0; settled from hello.lastAppliedSeq=1 (no resend)']
    : reconnectAcks.map((a) => `${a.kind} seq=${a.seq} appliedMode=${a.appliedMode} processState=${a.processState} sessionId=${a.sessionId} errorCode=${a.errorCode || '(none)'}`);
  const reconnectAckText = reconnectAckSummary.join(' | ');

  const result = {
    id: win.id,
    title: win.title,
    status: 'PASS',
    durationMs: Date.now() - t0,
    crashPoint: win.crashPoint,
    control: 'real Hub binary + scripted Node WSS peer; socket close at explicit wire barrier',
    marker: { id: msg.id, seq: msgSeq, roomId },
    agentId,
    nodeId: cfg.nodeId,
    wireDelivers: {
      total: node.wireDeliverLog.length,
      beforeCrash: wireDeliverBefore,
      afterReconnect: wireDeliverAfter,
      actions: node.wireDeliverLog.map((d) => ({ conn: d.conn, phase: d.phase, seq: d.seq, action: d.action, ackKind: d.ackKind || '' })),
    },
    runtimeReceives: {
      total: runtimeReceivesTotal,
      beforeCrash: runtimeReceivesBefore,
      afterReconnect: runtimeReceivesAfter,
      log: runtimeReceives,
    },
    persistedSeq: {
      beforeCrash: persistedSeqBefore,
      afterReconnect: persistedSeqAfter,
      lastAppliedMode: stateAfter.lastAppliedMode || '',
      stateFile: node.statePath(agentId),
    },
    crashBarrier: crash,
    reconnectAcks,
    reconnectAckText,
    firstConnDeliverAcks: firstDeliverAcks,
    helloAgentsOnReconnect: hello2.agents,
    starts: node.startLog,
    hubDeliveryRow: rowSummary,
    hubCursor: cursor,
    hubSettleLogLines: settleLogLines.length,
    hubSettleSettledByHello: wireDeliverAfter === 0 && settleLogLines.length > 0,
    finalAgent: {
      status: finalAgent.status,
      processState: finalAgent.processState,
      sessionState: finalAgent.sessionState,
      sessionId: finalAgent.sessionId,
      nodeId: finalAgent.nodeId,
    },
    finalPersistedState: stateAfter,
    frameErrors: node.frameErrors,
    gaps: [
      'scripted Node wire peer only; real Node executor crash points are covered by Go barrier tests (internal/node/delivery_window_test.go)',
      ...(ctx.haveSqlite ? [] : ['sqlite3 unavailable: Hub delivery row/cursor assertions skipped']),
    ],
    evidence,
  };

  ev(`matrix ${win.id}: runtimeReceives(total)=${runtimeReceivesTotal} [before=${runtimeReceivesBefore}, after=${runtimeReceivesAfter}]; ` +
    `persistedSeq(before->after)=${persistedSeqBefore}->${persistedSeqAfter}; wireDelivers(before/after)=${wireDeliverBefore}/${wireDeliverAfter}; ` +
    `reconnectAck=${reconnectAckText}; finalRow=${typeof rowSummary === 'string' ? rowSummary : `${rowSummary.status}/seq=${rowSummary.seq}/mode=${rowSummary.appliedMode}`}; ` +
    `cursor=${cursor === null ? 'GAP' : cursor}; finalAgent=${finalAgent.status}/${finalAgent.processState || '?'}/${finalAgent.sessionId || ''}`);
  return result;
}

// ---------------------------------------------------------------------------
// Cleanup / diagnostics
// ---------------------------------------------------------------------------

function psTable() {
  try {
    const out = execFileSync('ps', ['-axo', 'pid=,command='], { encoding: 'utf8', timeout: 10_000 });
    return out.split('\n').map((l) => {
      const m = l.match(/^\s*(\d+)\s+(.*)$/);
      return m ? { pid: Number(m[1]), command: m[2] } : null;
    }).filter(Boolean);
  } catch {
    return [];
  }
}

function alive(pid) {
  if (!pid) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

function findRunProcs() {
  return psTable().filter((p) => p.pid !== process.pid && p.command.includes(runDir));
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function cleanup() {
  const notes = [];
  const hub = ctx.hubProc;
  if (hub && !hub.exited) {
    await hub.stop(8000);
    notes.push(`stopped hub (pid ${hub.pid})`);
  }
  // The hub auto-starts a local node child; stop anything mentioning our run dir.
  for (let attempt = 0; attempt < 3; attempt += 1) {
    const leftovers = findRunProcs();
    if (leftovers.length === 0) break;
    for (const p of leftovers) {
      try { process.kill(p.pid, 'SIGTERM'); } catch { /* gone */ }
    }
    await sleep(300);
    for (const p of leftovers) {
      if (alive(p.pid)) {
        try { process.kill(p.pid, 'SIGKILL'); } catch { /* gone */ }
        notes.push(`killed stray pid ${p.pid}`);
      }
    }
  }
  return { notes, remaining: findRunProcs() };
}

function removeRunDir() {
  const abs = path.resolve(runDir);
  const tmp = path.resolve(os.tmpdir());
  if (!abs.startsWith(tmp + path.sep) || !path.basename(abs).startsWith('ag-delivery-windows-')) {
    throw new Error(`refusing to remove unexpected path: ${abs}`);
  }
  fs.rmSync(abs, { recursive: true, force: true });
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

async function main() {
  let setupError = null;
  const results = [];
  const built = { how: '' };
  const selected = WINDOWS.filter((w) => opts.windows.includes(w.id));

  try {
    const bin = await buildBinary();
    ctx.binPath = bin.bin;
    ctx.binHow = bin.how;
    built.how = bin.how;
    await startHub();
    ctx.haveSqlite = sqliteRows(dbPath(), 'SELECT 1 AS ok') !== null;
    if (!ctx.haveSqlite) {
      warn('WARNING: sqlite3 unavailable — Hub delivery row/cursor checks will be recorded as GAP; node-side evidence still runs.');
    }
    say('');
  } catch (err) {
    setupError = err;
    warn(`\nSETUP FAILED: ${err && err.message ? err.message : err}`);
    if (ctx.hubProc) warn(`hub log tail:\n${ctx.hubProc.tail(20)}`);
  }

  if (!setupError) {
    for (const win of selected) {
      say(`┌─ ${win.id}: ${win.title}`);
      const t0 = Date.now();
      try {
        const res = await runWindow(win);
        results.push(res);
        say(`└─ ${win.id} PASS (${Date.now() - t0}ms)`);
        for (const e of res.evidence) say(`   • ${e}`);
      } catch (err) {
        const msg = err && err.message ? err.message : String(err);
        results.push({ id: win.id, title: win.title, status: 'FAIL', durationMs: Date.now() - t0, error: msg });
        say(`└─ ${win.id} FAIL (${Date.now() - t0}ms): ${msg}`);
        warn(`   hub log tail (${ctx.hubLog}):\n${readTail(ctx.hubLog, 30).split('\n').map((l) => `     ${l}`).join('\n')}`);
      }
      say('');
    }
  }

  const cleanupResult = await cleanup();
  const passed = results.filter((r) => r.status === 'PASS').length;
  const failed = results.filter((r) => r.status === 'FAIL').length;
  const ok = !setupError && failed === 0 && results.length === selected.length;
  const complete = ok && results.length === selected.length;

  say('════════════════════════════════════════════════════════════════════');
  say('SUMMARY');
  say(`binary:  ${ctx.binPath || '(not built)'} [${built.how || '-'}]`);
  say(`hub:     ${ctx.base || '(not started)'}  version=${ctx.hubVersion || '?'}  data: ${dirs.hubData}`);
  say(`sqlite3: ${ctx.haveSqlite ? 'available (Hub delivery rows/cursors inspected)' : 'UNAVAILABLE (DB checks are a recorded GAP)'}`);
  if (setupError) say(`SETUP FAILED: ${setupError.message}`);
  say('');
  if (results.length) {
    say('WINDOW  RESULT  TIME     RUNTIME_RECEIVES (before/after/total)  PERSISTED_SEQ (before->after)  RECONNECT_ACK                          HUB_ROW');
    for (const r of results) {
      if (r.status !== 'PASS') {
        say(`${r.id.padEnd(6)}  ${r.status.padEnd(6)}  ${String(Math.round(r.durationMs)).padStart(5)}ms  ${r.error}`);
        continue;
      }
      const ack = r.reconnectAcks.length === 0
        ? 'none (hello.lastAppliedSeq settlement)'
        : r.reconnectAcks.map((a) => `${a.kind}:seq=${a.seq},mode=${a.appliedMode},state=${a.processState}`).join(' | ');
      const row = typeof r.hubDeliveryRow === 'string' ? 'GAP' : `${r.hubDeliveryRow.status}/seq=${r.hubDeliveryRow.seq}/mode=${r.hubDeliveryRow.appliedMode}/attempts=${r.hubDeliveryRow.attempts}`;
      say(`${r.id.padEnd(6)}  ${r.status.padEnd(6)}  ${String(Math.round(r.durationMs)).padStart(5)}ms  ` +
        `${`${r.runtimeReceives.beforeCrash}/${r.runtimeReceives.afterReconnect}/${r.runtimeReceives.total}`.padEnd(37)}  ` +
        `${`${r.persistedSeq.beforeCrash}->${r.persistedSeq.afterReconnect}`.padEnd(28)}  ${ack.padEnd(38)}  ${row}`);
    }
  }
  say(`cleanup: ${cleanupResult.notes.join('; ') || 'no live processes to stop'}`);
  if (cleanupResult.remaining.length) {
    say(`WARNING: leftover processes mentioning run dir: ${cleanupResult.remaining.map((p) => `${p.pid} ${p.command}`).join(' | ')}`);
  } else {
    say('leftover processes: none');
  }
  const resultText = setupError
    ? 'SETUP FAILED'
    : failed > 0
      ? `${failed} FAILED / ${passed} PASSED`
      : 'ALL PASS';
  say(`RESULT: ${resultText} (${((Date.now() - startedMs) / 1000).toFixed(1)}s)`);

  const keepDir = opts.keep || !ok || cleanupResult.remaining.length > 0;
  const report = {
    ok,
    complete,
    phase: setupError ? 'setup' : 'windows',
    startedAt,
    finishedAt: new Date().toISOString(),
    runDir,
    binary: { path: ctx.binPath || '', how: built.how || '' },
    hub: { base: ctx.base || '', dataDir: dirs.hubData, version: ctx.hubVersion || '', log: ctx.hubLog },
    config: { deliveryWindowMs: DELIVERY_WINDOW_MS, retryMax: opts.retryMax, retryBackoffMs: 200 },
    sqlite3: ctx.haveSqlite,
    windows: results,
    setupError: setupError ? (setupError.message || String(setupError)) : null,
    cleanup: cleanupResult,
    kept: keepDir,
  };

  let reportPath = path.join(runDir, 'report.json');
  try {
    fs.writeFileSync(reportPath, `${JSON.stringify(report, null, 2)}\n`);
  } catch { /* run dir may be gone later */ }
  if (opts.report) {
    try {
      fs.mkdirSync(path.dirname(path.resolve(opts.report)), { recursive: true });
      fs.writeFileSync(path.resolve(opts.report), `${JSON.stringify(report, null, 2)}\n`);
      say(`report copy: ${path.resolve(opts.report)}`);
    } catch (err) {
      warn(`could not write report copy ${opts.report}: ${err.message}`);
    }
  }
  if (!keepDir) {
    removeRunDir();
    say('run dir removed (success; use --keep to retain logs/report)');
  } else {
    say(`run dir kept for evidence: ${runDir}`);
    say(`report: ${reportPath}`);
  }
  return setupError ? 2 : failed > 0 ? 1 : 0;
}

main()
  .then((code) => {
    process.exitCode = code;
  })
  .catch(async (err) => {
    warn(`\nHARNESS ERROR: ${err && err.stack ? err.stack : err}`);
    try {
      const c = await cleanup();
      if (c.remaining.length) warn(`leftover processes: ${c.remaining.map((p) => p.pid).join(', ')}`);
    } catch { /* best effort */ }
    warn(`run dir kept: ${runDir}`);
    process.exitCode = 2;
  });
