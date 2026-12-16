#!/usr/bin/env node
// M6.3 headless distributed-flow acceptance harness (M6-F1..F4 minimal slice).
//
// One command starts a real hub (fresh temp data dir + ephemaral port), its
// auto-started local node, a second independent node joined via `ag node join`
// + `ag node run`, an offline joined node and an online node that does not
// advertise the fake runtime. It then drives the boss HTTP API / agent MCP
// surface and asserts placement, node-side execution, delivery and lifecycle.
//
//   node test/distributed/run.mjs
//
// No third-party dependencies (Node >= 20). Nothing outside os.tmpdir() is
// written; ~/.agent-groups and ~/.agent-groups-node are never touched because
// every process gets explicit --data-dir/--workspace-root paths.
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
  dirExists,
  expectOk,
  freePort,
  listDir,
  mcpTool,
  readNodeConfig,
  readTail,
  runCommand,
  sleep,
  sqliteRows,
  waitFor,
  wsHandshakeStatus,
} from './lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const RUN_ID = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 7)}`;

const NODE2_NAME = 'verify-node2-fake';
const NODE3_NAME = 'verify-node3-offline';
const NODE4_NAME = 'verify-node4-nofake';

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------

function usage() {
  return [
    'Usage: node test/distributed/run.mjs [options]',
    '',
    'Options:',
    '  --bin <path>        use this agent-groups binary (default: <repo>/bin/agent-groups)',
    '  --build             build a fresh binary from current source into the temp run dir',
    '  --flows <ids>       comma-separated subset of F1,F2,F3,F4 (default: all)',
    '  --timeout <sec>     per-wait timeout (default 30)',
    '  --keep              keep the temp run dir even when all flows pass',
    '  --verbose           stream evidence + node logs as they happen',
    '  --report <path>     also write the JSON report to this path',
    '  --help              show this help',
    '',
    'The default binary is <repo>/bin/agent-groups (build it with `make build`, or',
    'pass --bin <path> / --build). A missing binary is reported as a setup error.',
    '',
    'Environment:',
    '  DIST_WAIT_TIMEOUT_MS  alternative to --timeout (milliseconds)',
    '  DIST_KEEP=1           same as --keep',
  ].join('\n');
}

function parseArgs(argv) {
  const opts = {
    bin: '',
    build: false,
    flows: ['F1', 'F2', 'F3', 'F4'],
    timeoutMs: Number(process.env.DIST_WAIT_TIMEOUT_MS || 30_000),
    keep: process.env.DIST_KEEP === '1',
    verbose: process.env.DIST_VERBOSE === '1',
    report: '',
  };
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--help' || arg === '-h') {
      opts.help = true;
    } else if (arg === '--bin') {
      opts.bin = argv[++i] || '';
    } else if (arg === '--build') {
      opts.build = true;
    } else if (arg === '--keep') {
      opts.keep = true;
    } else if (arg === '--verbose') {
      opts.verbose = true;
    } else if (arg === '--flows') {
      opts.flows = String(argv[++i] || '').split(',').map((s) => s.trim().toUpperCase()).filter(Boolean);
    } else if (arg === '--timeout') {
      opts.timeoutMs = Number(argv[++i]) * 1000;
    } else if (arg === '--report') {
      opts.report = argv[++i] || '';
    } else {
      throw new Error(`unknown option: ${arg}\n\n${usage()}`);
    }
  }
  if (opts.help) return opts;
  if (!Number.isFinite(opts.timeoutMs) || opts.timeoutMs < 1000) throw new Error('invalid --timeout');
  const known = ['F1', 'F2', 'F3', 'F4'];
  opts.flows = opts.flows.filter((id, idx, arr) => known.includes(id) && arr.indexOf(id) === idx);
  if (opts.flows.length === 0) throw new Error(`--flows must contain some of ${known.join(', ')}`);
  return opts;
}

const opts = parseArgs(process.argv.slice(2));
if (opts.help) {
  console.log(usage());
  process.exit(0);
}

// ---------------------------------------------------------------------------
// Run dir + tiny output helpers
// ---------------------------------------------------------------------------

const runDir = fs.mkdtempSync(path.join(os.tmpdir(), 'ag-dist-'));
const logsDir = path.join(runDir, 'logs');
fs.mkdirSync(logsDir, { recursive: true });

const dirs = {
  hubData: path.join(runDir, 'hub-data'),
  localNodeData: path.join(runDir, 'hub-data-node'),
  localWs: path.join(runDir, 'local-ws'),
  node2Data: path.join(runDir, 'node2-data'),
  node2Ws: path.join(runDir, 'node2-ws'),
  node3Data: path.join(runDir, 'node3-data'),
  node3Ws: path.join(runDir, 'node3-ws'),
  node4Data: path.join(runDir, 'node4-data'),
  node4Ws: path.join(runDir, 'node4-ws'),
  bin: path.join(runDir, 'bin', 'agent-groups'),
};

const startedAt = new Date().toISOString();
const startedMs = Date.now();
const procs = {}; // name -> Proc
let localNodePid = 0;

function say(line = '') {
  console.log(line);
}

function warn(line) {
  console.error(line);
}

const ctx = {
  runId: RUN_ID,
  opts,
  runDir,
  dirs,
  base: '',
  port: 0,
  token: '',
  api: null,
  tokens: { byAgent: {} },
  ids: {},
  nodes: {},
};

// ---------------------------------------------------------------------------
// Setup: build binary, start hub, start local/node2/node4, join node3
// ---------------------------------------------------------------------------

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
        '                   (or: go build -ldflags "-X main.version=0.1.0-dev" -o bin/agent-groups ./cmd/agent-groups)',
        '  or pass:         --bin <path>   (use an existing binary)',
        '                   --build         (build current source into the temp run dir)',
      ].join('\n'));
    }
    return { bin, how: `default bin/agent-groups` };
  }
  say(`building hub/node binary from current source → ${dirs.bin}`);
  const proc = new Proc('build', 'go', ['build', '-ldflags', '-X main.version=0.0.0-dist-test', '-o', dirs.bin, './cmd/agent-groups'], {
    cwd: repoRoot,
    env: { ...process.env, AG_E2E_FAKE_RUNTIME: '' },
    logPath: path.join(logsDir, 'build.log'),
  });
  procs.build = proc;
  // go build is synchronous from the harness perspective; wait for it.
  try {
    const result = await proc.waitForExit(180_000);
    if (result.code !== 0) {
      throw new CheckError(`go build failed (exit ${result.code}); see build log:\n${readTail(path.join(logsDir, 'build.log'), 25)}`);
    }
  } catch (err) {
    if (err instanceof CheckError) throw err;
    throw new CheckError(`go build failed: ${err.message}\n${readTail(path.join(logsDir, 'build.log'), 25)}`);
  }
  return { bin: dirs.bin, how: 'go build ./cmd/agent-groups (current source, embedded webdist)' };
}

function childEnv(extra = {}) {
  const env = {
    ...process.env,
    // Never let an ambient environment point the harness at production data.
    AG_HOME: path.join(runDir, 'unused-hub-home'),
    AG_NODE_HOME: path.join(runDir, 'unused-node-home'),
    AG_NODE_WORKSPACE_ROOT: dirs.localWs,
    AG_E2E_FAKE_RUNTIME: '1',
    AG_FAKE_REPLY_TEMPLATE: '',
    ...extra,
  };
  return env;
}

function makeProc(name, binary, args, { env, logName } = {}) {
  const proc = new Proc(name, binary, args, {
    cwd: repoRoot,
    env: env || childEnv(),
    logPath: path.join(logsDir, logName || `${name}.log`),
  });
  procs[name] = proc;
  return proc;
}

async function startHub(binary) {
  ctx.port = await freePort();
  ctx.base = `http://127.0.0.1:${ctx.port}`;
  say(`starting hub on ${ctx.base} (data-dir ${dirs.hubData})`);
  const hub = makeProc('hub', binary, ['hub', '--data-dir', dirs.hubData, '--host', '127.0.0.1', '--port', String(ctx.port)], {
    env: childEnv({ AG_NODE_WORKSPACE_ROOT: dirs.localWs }),
    logName: 'hub.log',
  });
  let match;
  try {
    match = await hub.waitForPattern(/[?&]token=([A-Za-z0-9_-]+)/, 40_000, 'hub boss token on stdout');
  } catch (err) {
    throw new CheckError(`hub did not print a boss token; log tail:\n${hub.tail(20)}`);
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
  await waitFor('hub /api/v1/meta', async () => {
    const r = await ctx.api.get('/api/v1/meta');
    return r.status === 200 && r.json && r.json.ok === true;
  }, { timeoutMs: 20_000, intervalMs: 150 });
  say(`hub ready (pid ${hub.pid}); boss token captured from stdout`);
}

async function waitLocalNode() {
  // The hub writes <hubData>-node/node.json when it auto-registers the local node.
  let cfg = null;
  await waitFor('local node config <hubData>-node/node.json', () => {
    cfg = readNodeConfig(dirs.localNodeData);
    return cfg && cfg.nodeId ? cfg : null;
  }, { timeoutMs: 20_000, intervalMs: 100 });
  ctx.tokens.local = cfg.token;
  ctx.ids.local = cfg.nodeId;
  await waitNodeStatus(ctx.api, cfg.nodeId, 'online', opts.timeoutMs);
  const node = await getNode(ctx.api, cfg.nodeId);
  ctx.nodes.local = node;
  say(`local node online: ${node.id} "${node.name}" (auto-started by hub, data-dir ${dirs.localNodeData})`);
  // Capture the local node child pid for cleanup. slog text may render pid=123.
  const hubOut = procs.hub ? procs.hub.output : '';
  const m = hubOut.match(/local execution node started.*?pid[=:]\s*"?(\d+)/);
  if (m) localNodePid = Number(m[1]);
}

async function joinAndRunNode2() {
  const issued = expectOk(await ctx.api.post('/api/v1/nodes/join-token', {}), 'POST /nodes/join-token (node2)');
  const joinToken = issued.token;
  check(typeof joinToken === 'string' && joinToken.length > 0, 'join-token response missing token');
  const join = await runCommand('node2-join', ctx.binPath, [
    'node', 'join', '--hub', ctx.base, '--token', joinToken, '--name', NODE2_NAME,
    '--data-dir', dirs.node2Data, '--workspace-root', dirs.node2Ws,
  ], { cwd: repoRoot, env: childEnv(), logPath: path.join(logsDir, 'node2-join.log') });
  if (join.code !== 0) {
    throw new CheckError(`node2 join failed (exit ${join.code}):\n${join.output.slice(-1500)}`);
  }
  const cfg = readNodeConfig(dirs.node2Data);
  check(cfg && cfg.nodeId, 'node2 node.json missing nodeId after join');
  ctx.tokens.node2 = cfg.token;
  ctx.ids.node2 = cfg.nodeId;

  makeProc('node2', ctx.binPath, ['node', 'run', '--data-dir', dirs.node2Data], {
    env: childEnv({ AG_NODE_WORKSPACE_ROOT: dirs.node2Ws }),
    logName: 'node2.log',
  });
  await waitNodeStatus(ctx.api, cfg.nodeId, 'online', opts.timeoutMs);
  const node = await getNode(ctx.api, cfg.nodeId);
  ctx.nodes.node2 = node;
  say(`node2 joined + online: ${node.id} "${node.name}" (independent ag node run, data-dir ${dirs.node2Data})`);
}

async function joinOfflineNode3() {
  const issued = expectOk(await ctx.api.post('/api/v1/nodes/join-token', {}), 'POST /nodes/join-token (node3)');
  const join = await runCommand('node3-join', ctx.binPath, [
    'node', 'join', '--hub', ctx.base, '--token', issued.token, '--name', NODE3_NAME,
    '--data-dir', dirs.node3Data, '--workspace-root', dirs.node3Ws,
  ], { cwd: repoRoot, env: childEnv(), logPath: path.join(logsDir, 'node3-join.log') });
  if (join.code !== 0) {
    throw new CheckError(`node3 join failed (exit ${join.code}):\n${join.output.slice(-1500)}`);
  }
  const cfg = readNodeConfig(dirs.node3Data);
  check(cfg && cfg.nodeId, 'node3 node.json missing nodeId after join');
  ctx.ids.node3 = cfg.nodeId;
  ctx.tokens.node3 = cfg.token;
  await waitFor('node3 listed after join', async () => {
    const n = await getNode(ctx.api, cfg.nodeId, { allow404: true });
    return n || null;
  }, { timeoutMs: 10_000, intervalMs: 100 });
  ctx.nodes.node3 = await getNode(ctx.api, cfg.nodeId);
  say(`node3 joined but never connected: ${cfg.nodeId} "${NODE3_NAME}" status=${ctx.nodes.node3.status} (offline start fixture)`);
}

async function joinAndRunNode4NoFake() {
  // Node 4 is online but runs WITHOUT AG_E2E_FAKE_RUNTIME, so its advertised
  // capabilities never include the fake runtime → start must return RUNTIME_UNAVAILABLE.
  const noFakeEnv = childEnv();
  delete noFakeEnv.AG_E2E_FAKE_RUNTIME;
  noFakeEnv.AG_NODE_WORKSPACE_ROOT = dirs.node4Ws;

  const issued = expectOk(await ctx.api.post('/api/v1/nodes/join-token', {}), 'POST /nodes/join-token (node4)');
  const join = await runCommand('node4-join', ctx.binPath, [
    'node', 'join', '--hub', ctx.base, '--token', issued.token, '--name', NODE4_NAME,
    '--data-dir', dirs.node4Data, '--workspace-root', dirs.node4Ws,
  ], { cwd: repoRoot, env: noFakeEnv, logPath: path.join(logsDir, 'node4-join.log') });
  if (join.code !== 0) {
    throw new CheckError(`node4 join failed (exit ${join.code}):\n${join.output.slice(-1500)}`);
  }
  const cfg = readNodeConfig(dirs.node4Data);
  check(cfg && cfg.nodeId, 'node4 node.json missing nodeId after join');
  ctx.ids.node4 = cfg.nodeId;
  ctx.tokens.node4 = cfg.token;

  makeProc('node4', ctx.binPath, ['node', 'run', '--data-dir', dirs.node4Data], {
    env: noFakeEnv,
    logName: 'node4.log',
  });
  await waitNodeStatus(ctx.api, cfg.nodeId, 'online', opts.timeoutMs);
  ctx.nodes.node4 = await getNode(ctx.api, cfg.nodeId);
  say(`node4 online without fake runtime: ${cfg.nodeId} "${NODE4_NAME}" (runtime-mismatch start fixture)`);
}

// ---------------------------------------------------------------------------
// Small domain helpers shared by flows
// ---------------------------------------------------------------------------

function runtimeIds(node) {
  const rts = node && node.capabilities ? node.capabilities.runtimes : null;
  return Array.isArray(rts) ? rts.map((r) => r.id) : [];
}

async function listNodes(api) {
  return expectOk(await api.get('/api/v1/nodes'), 'GET /api/v1/nodes').nodes || [];
}

async function getNode(api, nodeId, { allow404 = false } = {}) {
  const r = await api.get(`/api/v1/nodes/${nodeId}`);
  if (allow404 && r.status === 404) return null;
  return expectOk(r, `GET /api/v1/nodes/${nodeId}`).node;
}

async function waitNodeStatus(api, nodeId, status, timeoutMs) {
  return waitFor(`node ${nodeId} status=${status}`, async () => {
    const node = await getNode(api, nodeId, { allow404: true });
    return node && node.status === status ? node : null;
  }, { timeoutMs, intervalMs: 200 });
}

async function getAgent(api, agentId) {
  return expectOk(await api.get(`/api/v1/agents/${agentId}`), `GET /api/v1/agents/${agentId}`);
}

async function waitAgentIdle(api, agentId, timeoutMs) {
  return waitFor(`agent ${agentId} status=idle`, async () => {
    const d = await getAgent(api, agentId);
    return d.agent.status === 'idle' ? d : null;
  }, { timeoutMs, intervalMs: 200 });
}

function createLeader(api, { name, runtime = 'fake', nodeId } = {}) {
  const body = { name, runtime };
  if (nodeId !== undefined) body.nodeId = nodeId;
  return api.post('/api/v1/agents', body);
}

async function sendBossText(api, roomId, text) {
  const r = await api.post(`/api/v1/rooms/${roomId}/messages`, { kind: 'text', text });
  return expectOk(r, 'POST /rooms/{id}/messages');
}

async function getMessages(api, roomId) {
  const r = await api.get(`/api/v1/rooms/${roomId}/messages?afterSeq=0&limit=100`);
  return expectOk(r, `GET /rooms/${roomId}/messages`).messages || [];
}

async function waitForReply(api, roomId, { marker, authorKind, timeoutMs }) {
  // The fake runtime replies with `收到: <rendered delivery envelope>`; the
  // envelope quotes the boss/leader message, so the unique marker appears
  // inside the reply text (not necessarily right after "收到: ").
  return waitFor(`reply mentioning "${marker}" (authorKind=${authorKind})`, async () => {
    const messages = await getMessages(api, roomId);
    return messages.find((m) => m.authorKind === authorKind
      && String(m.text || '').includes(marker)
      && String(m.text || '').includes('收到:')) || null;
  }, { timeoutMs, intervalMs: 300 });
}

function recordAgentToken(agentId, token) {
  ctx.tokens.byAgent[agentId] = token;
}

async function waitTurnReplied(api, agentId, timeoutMs) {
  return waitFor(`lastTurn.status=replied for ${agentId}`, async () => {
    const d = await getAgent(api, agentId);
    return d.agent.lastTurn && d.agent.lastTurn.status === 'replied' ? d : null;
  }, { timeoutMs, intervalMs: 200 });
}

function deliveryRow(agentId) {
  const rows = sqliteRows(path.join(dirs.hubData, 'hub.db'),
    `SELECT id,status,applied_mode,attempts,last_error FROM deliveries WHERE agent_id='${agentId.replace(/'/g, "''")}' ORDER BY created_at DESC, rowid DESC LIMIT 1`);
  return rows === null ? null : rows[0] || null;
}

function agentDbRow(agentId) {
  const rows = sqliteRows(path.join(dirs.hubData, 'hub.db'),
    `SELECT id,role,node_id,status,session_id FROM agents WHERE id='${agentId.replace(/'/g, "''")}'`);
  return rows === null ? null : rows[0] || null;
}

function sqlLit(value) {
  return `'${String(value).replace(/'/g, "''")}'`;
}

function sqliteAvailable() {
  return sqliteRows(path.join(dirs.hubData, 'hub.db'), 'SELECT 1 AS ok') !== null;
}

function agentDirsEvidence(agentId, nodeLabel) {
  const ws = nodeLabel === 'local' ? dirs.localWs : nodeLabel === 'node2' ? dirs.node2Ws : dirs.node4Ws;
  const nodeData = nodeLabel === 'local' ? dirs.localNodeData : nodeLabel === 'node2' ? dirs.node2Data : dirs.node4Data;
  return {
    workspace: path.join(ws, agentId),
    nodeRuntime: path.join(nodeData, 'agents', agentId),
    hubRuntime: path.join(dirs.hubData, 'agents', agentId),
  };
}

function short(text, max = 90) {
  const s = String(text == null ? '' : text).replace(/\s+/g, ' ').trim();
  return s.length > max ? `${s.slice(0, max)}…` : s;
}

// ---------------------------------------------------------------------------
// Flows
// ---------------------------------------------------------------------------

const flowDefs = {
  F1: {
    id: 'F1',
    title: 'Node join / WSS online / capabilities / heartbeat / wrong-token rejection',
    async run({ ev }) {
      const api = ctx.api;
      const nodes = await listNodes(api);
      const byId = new Map(nodes.map((n) => [n.id, n]));

      const local = byId.get(ctx.ids.local);
      check(local, `local node ${ctx.ids.local} missing from GET /nodes`);
      checkEqual(local.status, 'online', 'local node status');
      ev(`local node ${local.id} "${local.name}" status=online (auto-started by hub)`);

      const n2 = byId.get(ctx.ids.node2);
      check(n2, `node2 ${ctx.ids.node2} missing from GET /nodes`);
      checkEqual(n2.status, 'online', 'node2 status');
      checkEqual(n2.name, NODE2_NAME, 'node2 name');
      ev(`node2 ${n2.id} "${n2.name}" status=online; platform=${n2.platform || '?'} arch=${n2.arch || '?'} version=${n2.version || '?'}`);

      const n2rts = runtimeIds(n2);
      ev(`node2 capabilities.runtimes=[${n2rts.join(', ')}]`);
      check(n2rts.includes('fake'),
        `node2 online hello/capabilities missing fake runtime (got [${n2rts.join(', ')}]); is AG_E2E_FAKE_RUNTIME=1 wired into node Capabilities?`);

      const n3 = byId.get(ctx.ids.node3);
      check(n3, `node3 ${ctx.ids.node3} missing from GET /nodes`);
      checkEqual(n3.status, 'offline', 'never-connected node3 status');
      ev(`node3 joined, never connected: ${n3.id} "${n3.name}" status=offline; runtimes=[${runtimeIds(n3).join(', ')}]`);

      const n4 = byId.get(ctx.ids.node4);
      check(n4, `node4 ${ctx.ids.node4} missing from GET /nodes`);
      checkEqual(n4.status, 'online', 'node4 status');
      check(!runtimeIds(n4).includes('fake'),
        `node4 runs without AG_E2E_FAKE_RUNTIME but advertises fake runtime ([${runtimeIds(n4).join(', ')}])`);
      ev(`node4 online without fake runtime: runtimeIds=[${runtimeIds(n4).join(', ')}]`);

      // Heartbeat over the HTTP fallback (the same handler `ag node run --once`
      // uses); the 15s WSS heartbeat interval is covered by nodews unit tests.
      await sleep(1100); // RFC3339 second granularity: make lastSeenAt advance
      const hb = await api.post(`/api/v1/nodes/${n2.id}/heartbeat`, {
        version: n2.version, platform: n2.platform, arch: n2.arch, capabilities: n2.capabilities,
      }, { token: ctx.tokens.node2 });
      const hbData = expectOk(hb, 'node HTTP heartbeat');
      checkEqual(hbData.node.status, 'online', 'heartbeat response node status');
      check(String(hbData.node.lastSeenAt) >= String(n2.lastSeenAt || ''),
        `heartbeat did not advance lastSeenAt (before=${n2.lastSeenAt}, after=${hbData.node.lastSeenAt})`);
      const afterHb = await getNode(api, n2.id);
      check(runtimeIds(afterHb).includes('fake'), 'heartbeat wiped fake capability from node2');
      ev(`node token heartbeat: POST /nodes/${n2.id}/heartbeat → 200, lastSeenAt ${n2.lastSeenAt} → ${hbData.node.lastSeenAt}, fake capability kept`);

      // Wrong node tokens must be rejected on every node-auth entry point.
      const badToken = `ag_node_wrong_${RUN_ID}`;
      const wsPlain = await api.request('GET', '/api/v1/nodes/ws', { token: badToken });
      checkEqual(wsPlain.status, 401, 'wrong node token on WS endpoint HTTP status');
      checkEqual(wsPlain.error && wsPlain.error.code, 'UNAUTHORIZED', 'wrong node token error code');
      const wsUpgrade = await wsHandshakeStatus(ctx.port, badToken);
      checkEqual(wsUpgrade, 401, 'wrong node token WebSocket upgrade status');
      const wsNoAuth = await wsHandshakeStatus(ctx.port, '');
      checkEqual(wsNoAuth, 401, 'missing node token WebSocket upgrade status');
      const badBeat = await api.post(`/api/v1/nodes/${n2.id}/heartbeat`, {
        version: n2.version, platform: n2.platform, arch: n2.arch, capabilities: n2.capabilities,
      }, { token: badToken });
      checkEqual(badBeat.status, 401, 'wrong node token heartbeat status');
      checkEqual(badBeat.error && badBeat.error.code, 'UNAUTHORIZED', 'wrong node token heartbeat code');
      ev('wrong node token rejected: WS GET 401 UNAUTHORIZED, WS upgrade handshake 401, no-token upgrade 401, heartbeat 401 UNAUTHORIZED');

      const afterBad = await getNode(api, n2.id);
      checkEqual(afterBad.status, 'online', 'node2 must stay online after rejected token attempts');
      ev(`node2 still online after rejected token attempts (lastSeenAt=${afterBad.lastSeenAt})`);

      // Node2 remains connected after the probes: its WSS socket is alive.
      check(procs.node2 && procs.node2.isAlive(), 'node2 process exited during F1');
      ev(`node2 process still alive (pid ${procs.node2.pid})`);
    },
  },

  F2: {
    id: 'F2',
    title: 'Leader default placement → local node; executes on node, not in hub; delivery replies',
    async run({ ev }) {
      const api = ctx.api;
      const marker = `F2-${RUN_ID}-ping`;
      const created = await createLeader(api, { name: 'verify-leader-local' });
      const data = expectOk(created, 'POST /api/v1/agents (leader without nodeId)');
      const agent = data.agent;
      check(agent && agent.id, 'create leader response missing agent.id');
      recordAgentToken(agent.id, data.token);
      ev(`created leader ${agent.id} "${agent.name}" without nodeId → response nodeId=${agent.nodeId || '(absent)'}`);
      checkEqual(agent.nodeId, ctx.ids.local, 'leader default placement nodeId (create response)');
      check(data.roomId, 'create leader response missing roomId');
      check(data.token, 'create leader response missing agent token');

      const detail = await getAgent(api, agent.id);
      checkEqual(detail.agent.nodeId, ctx.ids.local, 'GET /agents/{id} persisted nodeId');
      const listed = (expectOk(await api.get('/api/v1/agents'), 'GET /agents').agents || []).find((a) => a.id === agent.id);
      check(listed, 'created leader missing from GET /agents');
      checkEqual(listed.nodeId, ctx.ids.local, 'GET /agents list nodeId');
      const dbRow = agentDbRow(agent.id);
      if (dbRow) {
        checkEqual(dbRow.node_id, ctx.ids.local, 'agents.node_id persisted in SQLite');
        ev(`nodeId persisted: GET detail=${detail.agent.nodeId}, GET list=${listed.nodeId}, SQLite agents.node_id=${dbRow.node_id}`);
      } else {
        ev(`nodeId persisted: GET detail=${detail.agent.nodeId}, GET list=${listed.nodeId} (sqlite3 unavailable; DB check skipped)`);
      }

      const startResp = await api.post(`/api/v1/agents/${agent.id}/start`, {});
      const startData = expectOk(startResp, 'POST /agents/{id}/start');
      ev(`start → HTTP 200 (returned status=${startData.agent && startData.agent.status})`);
      const started = await waitAgentIdle(api, agent.id, opts.timeoutMs);
      ev(`leader status=idle after start; sessionId=${started.agent.sessionId || '(empty)'}`);

      // Node-side workspace + node-local runtime state must exist; the hub data
      // dir must NOT contain a runtime/agent directory for this agent. The hub
      // no longer constructs runtime.Manager, so a hub-run agent cannot exist.
      const dirsEv = agentDirsEvidence(agent.id, 'local');
      await waitFor('node workspace <local-ws>/<agentId>', () => dirExists(dirsEv.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('node runtime dir <local-node-data>/agents/<agentId>', () => dirExists(dirsEv.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      check(!dirExists(dirsEv.hubRuntime), `hub executed the agent: unexpected hub runtime dir ${dirsEv.hubRuntime}`);
      ev(`node-side evidence: workspace ${dirsEv.workspace} exists; runtime state ${dirsEv.nodeRuntime} exists (entries: ${JSON.stringify(listDir(dirsEv.nodeRuntime) || [])})`);
      ev(`hub-side evidence: ${dirsEv.hubRuntime} absent; hub data dir has agents/ = ${dirExists(path.join(dirs.hubData, 'agents'))}`);

      // boss message → hub delivery → node fake runtime → MCP room_say → reply
      await sendBossText(api, data.roomId, marker);
      ev(`boss text posted to direct room ${data.roomId}: "${marker}"`);
      const reply = await waitForReply(api, data.roomId, { marker, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      ev(`leader reply persisted: seq=${reply.seq} authorKind=${reply.authorKind} text="${short(reply.text)}"`);

      const messages = await getMessages(api, data.roomId);
      const seqs = messages.map((m) => m.seq);
      check(seqs.length >= 2, `expected >=2 messages in room, got ${seqs.length}`);
      check(seqs.every((s, i) => i === 0 || s > seqs[i - 1]), `message seq not strictly increasing: ${seqs.join(',')}`);
      ev(`room messages seq strictly increasing: [${seqs.join(', ')}]`);

      const after = await getAgent(api, agent.id);
      check(String(after.agent.lastMessage || '').includes('收到:'), `agent.lastMessage does not contain the fake reply (${short(after.agent.lastMessage)})`);
      ev(`agent.lastMessage projection contains reply`);

      const dlv = deliveryRow(agent.id);
      if (dlv) {
        checkEqual(dlv.status, 'applied', 'delivery row status after reply');
        check(dlv.applied_mode, 'delivery row applied_mode is empty after reply');
        ev(`SQLite delivery: status=${dlv.status}, applied_mode=${dlv.applied_mode}, attempts=${dlv.attempts}`);
      } else {
        ev('SQLite delivery row: sqlite3 unavailable / no row (API reply assertions still applied)');
      }
      ctx.f2 = { leaderId: agent.id, roomId: data.roomId };
    },
  },

  F3: {
    id: 'F3',
    title: 'Placement: leader→node2, niuma default→leader node / override→local, nodeId locked after start',
    async run({ ev }) {
      const api = ctx.api;
      const node2Id = ctx.ids.node2;
      const localId = ctx.ids.local;

      // -- leader explicitly placed on node2 --------------------------------
      const created = await createLeader(api, { name: 'verify-leader-node2', nodeId: node2Id });
      const data = expectOk(created, 'POST /agents (leader, nodeId=node2)');
      const leader = data.agent;
      recordAgentToken(leader.id, data.token);
      checkEqual(leader.nodeId, node2Id, 'leader explicit nodeId (create response)');
      ev(`leader explicitly placed: ${leader.id} nodeId=${leader.nodeId} (node2 "${NODE2_NAME}")`);
      expectOk(await api.post(`/api/v1/agents/${leader.id}/start`, {}), 'start node2 leader');
      const leaderIdle = await waitAgentIdle(api, leader.id, opts.timeoutMs);
      ev(`node2 leader started: status=${leaderIdle.agent.status}`);

      const ldirs = agentDirsEvidence(leader.id, 'node2');
      await waitFor('node2 workspace for leader', () => dirExists(ldirs.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('node2 runtime dir for leader', () => dirExists(ldirs.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      check(!dirExists(ldirs.hubRuntime), `hub runtime dir unexpectedly exists for node2 leader: ${ldirs.hubRuntime}`);
      ev(`node2 executed leader: workspace ${ldirs.workspace} + runtime ${ldirs.nodeRuntime} exist; hub runtime absent`);
      check(ctx.tokens.byAgent[leader.id], 'leader token missing for worker_spawn');

      // -- default niuma: inherits leader's node (node2) -------------------
      const defName = 'verify-niuma-default';
      const spawnedDefault = await mcpTool(ctx.base, data.token, 'worker_spawn', { name: defName, prompt: '验证默认节点放置。' });
      const defAgent = spawnedDefault.agent;
      check(defAgent && defAgent.id, 'worker_spawn (default node) response missing agent');
      recordAgentToken(defAgent.id, spawnedDefault.token);
      ev(`worker_spawn (no nodeId) → ${defAgent.id} role=${defAgent.role} nodeId=${defAgent.nodeId || '(absent)'} status=${defAgent.status}`);
      checkEqual(defAgent.nodeId, node2Id, 'niuma default placement = leader node');
      const defIdle = await waitAgentIdle(api, defAgent.id, opts.timeoutMs);
      ev(`default niuma auto-started: status=${defIdle.agent.status}`);
      const ddirs = agentDirsEvidence(defAgent.id, 'node2');
      await waitFor('node2 workspace for default niuma', () => dirExists(ddirs.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('node2 runtime dir for default niuma', () => dirExists(ddirs.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      ev(`default niuma executed on node2: workspace ${ddirs.workspace} exists; runtime ${ddirs.nodeRuntime} exists`);

      // -- niuma explicitly placed on the other node (local) ---------------
      const otherName = 'verify-niuma-othernode';
      const spawnedOther = await mcpTool(ctx.base, data.token, 'worker_spawn', {
        name: otherName, prompt: '验证改选节点放置。', nodeId: localId,
      });
      const other = spawnedOther.agent;
      check(other && other.id, 'worker_spawn (nodeId=local) response missing agent');
      recordAgentToken(other.id, spawnedOther.token);
      ev(`worker_spawn (nodeId=${localId}) → ${other.id} role=${other.role} nodeId=${other.nodeId || '(absent)'} status=${other.status}`);
      checkEqual(other.nodeId, localId, 'niuma explicit other-node placement');
      check(other.id !== defAgent.id, 'niuma override did not create a new agent');
      const otherIdle = await waitAgentIdle(api, other.id, opts.timeoutMs);
      ev(`other-node niuma auto-started: status=${otherIdle.agent.status}`);
      const odirs = agentDirsEvidence(other.id, 'local');
      await waitFor('local workspace for override niuma', () => dirExists(odirs.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('local runtime dir for override niuma', () => dirExists(odirs.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      const odirNode2 = agentDirsEvidence(other.id, 'node2');
      check(!dirExists(odirNode2.workspace), `override niuma leaked into node2 workspace: ${odirNode2.workspace}`);
      ev(`override niuma executed on local node: workspace ${odirs.workspace} + runtime ${odirs.nodeRuntime} exist; not on node2`);

      // -- shared office: all niuma of one leader co-locate in one office room
      // (M7/B2). Both worker_spawn responses and detail projections must name
      // the same office room; boss HTTP cannot read it.
      const officeRoomId = spawnedDefault.roomId;
      check(officeRoomId, 'worker_spawn response missing roomId');
      checkEqual(officeRoomId, spawnedOther.roomId, 'both niumas share the leader office room');
      check(officeRoomId !== data.roomId, 'niuma office room must differ from leader direct room');
      const defDetail = await getAgent(api, defAgent.id);
      const otherDetail = await getAgent(api, other.id);
      checkEqual(defDetail.agent.roomId, officeRoomId, 'default niuma detail roomId = shared office');
      checkEqual(otherDetail.agent.roomId, officeRoomId, 'override niuma detail roomId = shared office');
      ev(`shared office: both niumas roomId=${officeRoomId} (detail roomId agrees; leader direct room=${data.roomId})`);

      const bossOfficeRead = await api.get(`/api/v1/rooms/${officeRoomId}/messages?afterSeq=0&limit=10`);
      checkEqual(bossOfficeRead.status, 403, 'boss must not read shared office messages');
      checkEqual(bossOfficeRead.error && bossOfficeRead.error.code, 'FORBIDDEN', 'boss office read error code');
      ev(`boss cannot read shared office: GET /rooms/${officeRoomId}/messages → HTTP 403 FORBIDDEN`);

      const dbPath = path.join(dirs.hubData, 'hub.db');
      const officeRows = sqliteRows(dbPath,
        `SELECT kind, (SELECT group_concat(agent_id, ',') FROM room_members WHERE room_id=rooms.id) AS members FROM rooms WHERE id=${sqlLit(officeRoomId)}`);
      if (officeRows !== null) {
        check(officeRows[0], 'shared office room row missing in SQLite');
        checkEqual(officeRows[0].kind, 'office', 'shared office room kind in SQLite');
        const members = String(officeRows[0].members || '');
        check(members.includes(leader.id) && members.includes(defAgent.id) && members.includes(other.id),
          `shared office members missing leader/niuma: [${members}]`);
        ev(`SQLite shared office: rooms.kind=office; members=[${members}]`);
      }

      // -- nodeId is immutable after the agent has started -----------------
      const beforeImmutable = await getAgent(api, leader.id);
      const patchStarted = await api.patch(`/api/v1/agents/${leader.id}/config`, { nodeId: localId });
      checkEqual(patchStarted.status, 409, `PATCH nodeId on started agent HTTP status (0=get ${JSON.stringify(patchStarted.text).slice(0, 200)})`);
      checkEqual(patchStarted.error && patchStarted.error.code, 'NODE_IMMUTABLE', 'PATCH nodeId on started agent error code');
      const afterImmutable = await getAgent(api, leader.id);
      checkEqual(afterImmutable.agent.nodeId, node2Id, 'started agent nodeId must be unchanged after rejected PATCH');
      ev(`PATCH nodeId on started node2 leader → HTTP 409 NODE_IMMUTABLE; nodeId stays ${afterImmutable.agent.nodeId} (was ${beforeImmutable.agent.nodeId})`);

      // also locked for a started niuma
      const patchNiuma = await api.patch(`/api/v1/agents/${defAgent.id}/config`, { nodeId: localId });
      checkEqual(patchNiuma.status, 409, 'PATCH nodeId on started niuma HTTP status');
      checkEqual(patchNiuma.error && patchNiuma.error.code, 'NODE_IMMUTABLE', 'PATCH nodeId on started niuma error code');
      ev(`PATCH nodeId on started niuma → HTTP 409 NODE_IMMUTABLE`);

      // -- nodeId may be reassigned before first start ---------------------
      const pre = expectOk(await createLeader(api, { name: 'verify-preassign-node', nodeId: node2Id }), 'create leader preassign');
      checkEqual(pre.agent.nodeId, node2Id, 'preassign leader initial nodeId');
      const patched = await api.patch(`/api/v1/agents/${pre.agent.id}/config`, { nodeId: localId });
      const patchData = expectOk(patched, 'PATCH nodeId before start');
      checkEqual(patchData.agent.nodeId, localId, 'pre-start PATCH nodeId response');
      const preAfter = await getAgent(api, pre.agent.id);
      checkEqual(preAfter.agent.nodeId, localId, 'pre-start PATCH nodeId persisted');
      ev(`pre-start PATCH nodeId ${node2Id} → ${localId} allowed; persisted in GET`);
      expectOk(await api.post(`/api/v1/agents/${pre.agent.id}/start`, {}), 'start reassigned leader');
      await waitAgentIdle(api, pre.agent.id, opts.timeoutMs);
      const predirs = agentDirsEvidence(pre.agent.id, 'local');
      await waitFor('local workspace for reassigned leader', () => dirExists(predirs.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      check(!dirExists(agentDirsEvidence(pre.agent.id, 'node2').workspace), 'reassigned leader ran on old node2 workspace');
      ev(`reassigned leader started on local node: workspace ${predirs.workspace} exists`);

      // -- shared-office delivery: leader room_say reaches BOTH niumas through
      // the hub (they share the office); each runs on its own node and replies
      // in the same office. The room_say catch-up gate compares the leader's
      // room cursor with the room's latest seq. `room_read` never moves the
      // cursor — the delivery envelope does — so before each say we read the
      // room and, if any message exists, wait for the leader's delivery-driven
      // cursor to reach the observed latestSeq. The fresh office starts at
      // latestSeq=0 / cursor=0, so the broadcast is already caught up; the
      // retry path keeps the harness robust if a message slips in.
      const marker = `F3-${RUN_ID}-office`;
      const leaderCursor = () => {
        const rows = sqliteRows(dbPath,
          `SELECT last_seq FROM cursors WHERE member_id=${sqlLit(leader.id)} AND scope=${sqlLit(`room:${officeRoomId}`)}`);
        return rows && rows[0] ? Number(rows[0].last_seq) : 0;
      };
      const leaderSayWhenCaughtUp = async (text) => {
        let lastErr = null;
        for (let attempt = 1; attempt <= 6; attempt += 1) {
          const read = await mcpTool(ctx.base, data.token, 'room_read', { roomId: officeRoomId, limit: 100 });
          const latest = Number(read.latestSeq || 0);
          let cursor = leaderCursor();
          if (latest > 0 && cursor < latest) {
            await waitFor(`leader cursor catch-up to seq ${latest} in shared office`, async () => {
              cursor = leaderCursor();
              return cursor >= latest ? cursor : null;
            }, { timeoutMs: Math.min(opts.timeoutMs, 15_000), intervalMs: 150 });
            await mcpTool(ctx.base, data.token, 'room_read', { roomId: officeRoomId, limit: 100 });
          }
          ev(`leader room_read shared office before room_say (attempt ${attempt}): latestSeq=${latest}, leader cursor=${cursor} → caught up`);
          const entered = await mcpTool(ctx.base, data.token, 'room_enter', { roomId: officeRoomId });
          checkEqual(entered.roomId, officeRoomId, 'leader room_enter shared office');
          try {
            const said = await mcpTool(ctx.base, data.token, 'room_say', { roomId: officeRoomId, text });
            return said;
          } catch (err) {
            lastErr = err;
            if (!String(err && err.message).includes('NOT_CAUGHT_UP')) throw err;
            ev(`room_say hit NOT_CAUGHT_UP on attempt ${attempt}; re-reading office / awaiting cursor, then retrying`);
            await sleep(300);
          }
        }
        throw lastErr || new CheckError('room_say never succeeded after catch-up retries');
      };

      const said = await leaderSayWhenCaughtUp(marker);
      ev(`leader room_say in shared office → ${(said.messages || []).length} message(s) posted, marker="${marker}"`);

      // Both niumas are members of the shared office: both receive the hub
      // delivery envelope and the fake runtime replies. Wait for a reply from
      // EACH niuma (distinct agent ids, not just any niuma message).
      const findNiumaReply = (msgs, agentId) => msgs.find((m) => m.authorId === agentId
        && m.authorKind === 'niuma'
        && String(m.text || '').includes(marker)
        && String(m.text || '').includes('收到:'));
      const replies = await waitFor('default + override niuma replies in the shared office', async () => {
        const read = await mcpTool(ctx.base, spawnedDefault.token, 'room_read', { roomId: officeRoomId, limit: 100 });
        const msgs = read.messages || [];
        const defReply = findNiumaReply(msgs, defAgent.id);
        const otherReply = findNiumaReply(msgs, other.id);
        return defReply && otherReply ? { defReply, otherReply } : null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 400 });
      ev(`default niuma (node2) replied via hub in shared office: seq=${replies.defReply.seq} text="${short(replies.defReply.text)}"`);
      ev(`override niuma (local) replied via hub in shared office: seq=${replies.otherReply.seq} text="${short(replies.otherReply.text)}"`);

      // Delivery ack evidence: both niumas have an applied delivery in the
      // office, and the leader has an applied delivery for the replies.
      const appliedDeliveries = (agentId) => {
        const rows = sqliteRows(dbPath,
          `SELECT COUNT(*) AS c FROM deliveries WHERE agent_id=${sqlLit(agentId)} AND room_id=${sqlLit(officeRoomId)} AND status='applied'`);
        return rows && rows[0] ? Number(rows[0].c) : 0;
      };
      if (sqliteAvailable()) {
        const counts = await waitFor('applied office deliveries for leader + both niumas', async () => {
          const c = {
            defaultNiuma: appliedDeliveries(defAgent.id),
            overrideNiuma: appliedDeliveries(other.id),
            leader: appliedDeliveries(leader.id),
          };
          return c.defaultNiuma > 0 && c.overrideNiuma > 0 && c.leader > 0 ? c : null;
        }, { timeoutMs: Math.min(opts.timeoutMs, 15_000), intervalMs: 200 });
        ev(`SQLite office deliveries applied: default niuma=${counts.defaultNiuma}, override niuma=${counts.overrideNiuma}, leader=${counts.leader}`);
      } else {
        ev('SQLite office delivery rows: sqlite3 unavailable; API reply evidence stands');
      }

      // Stop both niumas immediately: multiple fake agents sharing one office
      // echo every reply to each other forever otherwise. Stop the two started
      // leaders too so no queued fake turns spill into F4.
      expectOk(await api.post(`/api/v1/agents/${defAgent.id}/stop`, {}), 'stop default niuma after office reply');
      expectOk(await api.post(`/api/v1/agents/${other.id}/stop`, {}), 'stop override niuma after office reply');
      ev('both niumas stopped right after their office replies (fake shared-office echo loop ended)');

      // Regression for the shared-office catch-up gate: once the office has
      // unread replies, the leader may only speak again after its cursor has
      // caught up. `leaderSayWhenCaughtUp` reads the room and waits for the
      // delivery-driven cursor before saying; this second say must succeed
      // without NOT_CAUGHT_UP (previously the harness' second workReply hit it).
      const markerAfter = `F3-${RUN_ID}-office-again`;
      const saidAgain = await leaderSayWhenCaughtUp(markerAfter);
      check((saidAgain.messages || []).length === 1, 'second leader room_say did not post exactly one message');
      checkEqual(saidAgain.messages[0].text, markerAfter, 'second leader room_say message text');
      ev(`leader second room_say in shared office after catch-up → posted marker="${markerAfter}" (no NOT_CAUGHT_UP)`);

      expectOk(await api.post(`/api/v1/agents/${leader.id}/stop`, {}), 'stop node2 leader after office verification');
      expectOk(await api.post(`/api/v1/agents/${pre.agent.id}/stop`, {}), 'stop reassigned leader after office verification');
      ev('node2 leader + reassigned leader stopped after F3 delivery evidence');
    },
  },

  F4: {
    id: 'F4',
    title: 'start / deliver / turn roundtrip / stop (+restart); offline start & runtime mismatch rejected',
    async run({ ev }) {
      const api = ctx.api;
      const marker = `F4-${RUN_ID}-ping`;

      // -- lifecycle on the local node -------------------------------------
      const created = await createLeader(api, { name: 'verify-lifecycle' });
      const data = expectOk(created, 'POST /agents (lifecycle leader, default node)');
      const agent = data.agent;
      recordAgentToken(agent.id, data.token);
      checkEqual(agent.nodeId, ctx.ids.local, 'lifecycle leader default nodeId');
      ev(`lifecycle leader ${agent.id} created on local node ${agent.nodeId}`);

      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'start lifecycle leader');
      await waitAgentIdle(api, agent.id, opts.timeoutMs);
      ev(`start → 200, status=idle`);

      const ldirs = agentDirsEvidence(agent.id, 'local');
      await waitFor('local node workspace for lifecycle leader', () => dirExists(ldirs.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('local node runtime dir for lifecycle leader', () => dirExists(ldirs.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      check(!dirExists(ldirs.hubRuntime), `hub runtime dir exists for lifecycle leader: ${ldirs.hubRuntime}`);
      ev(`execution evidence: node workspace ${ldirs.workspace} + runtime ${ldirs.nodeRuntime} exist; hub runtime ${ldirs.hubRuntime} absent`);

      // deliver: boss message → hub delivery → node fake turn → reply → turn.finished event
      await sendBossText(api, data.roomId, marker);
      const reply = await waitForReply(api, data.roomId, { marker, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      ev(`deliver: boss text → leader fake reply seq=${reply.seq} "${short(reply.text)}"`);
      const replied = await waitTurnReplied(api, agent.id, 15_000);
      ev(`turn roundtrip: node.agent.event turn.finished projected lastTurn.status=${replied.agent.lastTurn.status} (room=${replied.agent.lastTurn.roomId || '?'})`);
      const dlv = deliveryRow(agent.id);
      if (dlv) {
        checkEqual(dlv.status, 'applied', 'delivery status after ack+turn');
        check(dlv.applied_mode, 'delivery applied_mode empty');
        ev(`delivery ack: SQLite status=${dlv.status} applied_mode=${dlv.applied_mode} attempts=${dlv.attempts}`);
      } else {
        ev('delivery ack: sqlite3 unavailable; rely on reply/turn assertions');
      }

      // stop: fast ack (a broker ack timeout would take 15s), status stopped.
      const t0 = Date.now();
      const stopResp = await api.post(`/api/v1/agents/${agent.id}/stop`, {});
      const stopMs = Date.now() - t0;
      const stopData = expectOk(stopResp, 'POST stop lifecycle leader');
      checkEqual(stopData.agent.status, 'stopped', 'stop response agent status');
      const stopped = await waitFor('agent status=stopped', async () => {
        const d = await getAgent(api, agent.id);
        return d.agent.status === 'stopped' ? d : null;
      }, { timeoutMs: 10_000, intervalMs: 100 });
      check(stopMs < 8000, `stop took ${stopMs}ms — looks like the node stop ack timed out (broker timeout is 15s)`);
      ev(`stop → HTTP 200 in ${stopMs}ms (node stop ack fast), status=${stopped.agent.status}`);

      const nodeAfterStop = await getNode(api, ctx.ids.local);
      checkEqual(nodeAfterStop.status, 'online', 'local node must stay online after agent stop');
      ev(`local node still online after stop (lastSeenAt=${nodeAfterStop.lastSeenAt})`);

      // restart after stop and deliver again (M6.3 minimum stop/start roundtrip)
      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'restart lifecycle leader after stop');
      await waitAgentIdle(api, agent.id, opts.timeoutMs);
      const marker2 = `F4-${RUN_ID}-restart`;
      await sendBossText(api, data.roomId, marker2);
      const reply2 = await waitForReply(api, data.roomId, { marker: marker2, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      await waitTurnReplied(api, agent.id, 15_000);
      ev(`restart after stop → idle; new delivery replied seq=${reply2.seq} "${short(reply2.text)}"; lastTurn=replied`);
      await api.post(`/api/v1/agents/${agent.id}/stop`, {});

      // -- offline node start → NODE_OFFLINE -------------------------------
      const offCreated = await createLeader(api, { name: 'verify-leader-offline', nodeId: ctx.ids.node3 });
      const offData = expectOk(offCreated, 'POST /agents on offline node3 (creation allowed)');
      checkEqual(offData.agent.nodeId, ctx.ids.node3, 'offline leader nodeId');
      ev(`leader created on offline node3 ${offData.agent.nodeId}: status=${offData.agent.status}`);
      const offStart = await api.post(`/api/v1/agents/${offData.agent.id}/start`, {});
      checkEqual(offStart.status, 503, `start on offline node HTTP status (got ${offStart.status} ${JSON.stringify(offStart.error || {})})`);
      checkEqual(offStart.error && offStart.error.code, 'NODE_OFFLINE', 'start on offline node error code');
      const offAfter = await getAgent(api, offData.agent.id);
      check(offAfter.agent.status !== 'idle' && offAfter.agent.status !== 'running',
        `offline-start failure left agent in active status ${offAfter.agent.status}`);
      ev(`start on offline node3 → HTTP 503 ${offStart.error.code}: "${short(offStart.error.message)}"; agent status=${offAfter.agent.status}`);

      // -- online node without the effective runtime → RUNTIME_UNAVAILABLE --
      const rtCreated = await createLeader(api, { name: 'verify-leader-runtime', nodeId: ctx.ids.node4 });
      const rtData = expectOk(rtCreated, 'POST /agents on node4 (online, no fake runtime)');
      checkEqual(rtData.agent.nodeId, ctx.ids.node4, 'runtime-mismatch leader nodeId');
      ev(`leader created on node4 ${rtData.agent.nodeId} (online, runtimes=[${runtimeIds(ctx.nodes.node4).join(', ')}])`);
      const rtStart = await api.post(`/api/v1/agents/${rtData.agent.id}/start`, {});
      checkEqual(rtStart.status, 503, `start with unavailable runtime HTTP status (got ${rtStart.status} ${JSON.stringify(rtStart.error || {})})`);
      checkEqual(rtStart.error && rtStart.error.code, 'RUNTIME_UNAVAILABLE', 'start with unavailable runtime error code');
      const rtAfter = await getAgent(api, rtData.agent.id);
      check(rtAfter.agent.status !== 'idle' && rtAfter.agent.status !== 'running',
        `runtime-mismatch start failure left agent in active status ${rtAfter.agent.status}`);
      ev(`start on online node4 without fake runtime → HTTP 503 ${rtStart.error.code}: "${short(rtStart.error.message)}"; agent status=${rtAfter.agent.status}`);

      // after all negative cases, previous nodes still healthy
      const finalNodes = await listNodes(api);
      for (const id of [ctx.ids.local, ctx.ids.node2]) {
        const n = finalNodes.find((x) => x.id === id);
        check(n && n.status === 'online', `node ${id} not online at end of F4 (status=${n && n.status})`);
      }
      ev('end state: local + node2 nodes online, hub healthy');
    },
  },
};

// ---------------------------------------------------------------------------
// Diagnostics + cleanup
// ---------------------------------------------------------------------------

function diagnostics() {
  const d = {};
  d.hub = readTail(path.join(logsDir, 'hub.log'), 25);
  d.localNode = readTail(path.join(dirs.hubData, 'logs', 'node.log'), 20);
  d.node2 = readTail(path.join(logsDir, 'node2.log'), 15);
  d.node4 = readTail(path.join(logsDir, 'node4.log'), 15);
  return d;
}

function printDiagnostics() {
  const d = diagnostics();
  say('\n--- diagnostics (log tails) ---');
  say(`hub (${path.join(logsDir, 'hub.log')}):\n${d.hub || '(empty)'}`);
  say(`local node (${path.join(dirs.hubData, 'logs', 'node.log')}):\n${d.localNode || '(empty)'}`);
  say(`node2 (${path.join(logsDir, 'node2.log')}):\n${d.node2 || '(empty)'}`);
  say(`node4 (${path.join(logsDir, 'node4.log')}):\n${d.node4 || '(empty)'}`);
}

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
  // Any process whose command line mentions our unique temp dir is ours.
  return psTable().filter((p) => p.pid !== process.pid && p.command.includes(runDir));
}

async function cleanup() {
  const cleanupNotes = [];
  // Stop independently started nodes first (hub stop also kills its local node).
  for (const name of ['node2', 'node4']) {
    const p = procs[name];
    if (p && !p.exited) {
      await p.stop(4000);
      cleanupNotes.push(`stopped ${name} (pid ${p.pid})`);
    }
  }
  // Find the local node child before the hub goes away, in case the hub is killed hard.
  if (procs.hub && !procs.hub.exited) {
    if (!localNodePid) {
      try {
        const children = execFileSync('pgrep', ['-P', String(procs.hub.pid)], { encoding: 'utf8' }).trim().split('\n').filter(Boolean);
        if (children.length) localNodePid = Number(children[0]);
      } catch { /* no children */ }
    }
    await procs.hub.stop(6000);
    cleanupNotes.push(`stopped hub (pid ${procs.hub.pid})`);
  }
  if (localNodePid && alive(localNodePid)) {
    try { process.kill(localNodePid, 'SIGTERM'); } catch { /* gone */ }
    await sleep(500);
    if (alive(localNodePid)) {
      try { process.kill(localNodePid, 'SIGKILL'); } catch { /* gone */ }
      cleanupNotes.push(`killed leftover local node pid ${localNodePid}`);
    }
  }
  // Sweep anything in our process group/temp dir that survived (e.g. a hard kill).
  for (let attempt = 0; attempt < 2; attempt += 1) {
    const leftovers = findRunProcs();
    if (leftovers.length === 0) break;
    for (const p of leftovers) {
      try { process.kill(p.pid, 'SIGTERM'); } catch { /* gone */ }
    }
    await sleep(400);
    for (const p of leftovers) {
      if (alive(p.pid)) {
        try { process.kill(p.pid, 'SIGKILL'); } catch { /* gone */ }
        cleanupNotes.push(`killed stray pid ${p.pid} (${short(p.command, 80)})`);
      }
    }
  }
  const remaining = findRunProcs();
  return { cleanupNotes, remaining };
}

function removeRunDir() {
  const abs = path.resolve(runDir);
  const tmp = path.resolve(os.tmpdir());
  if (!abs.startsWith(tmp + path.sep) || !path.basename(abs).startsWith('ag-dist-')) {
    throw new Error(`refusing to remove unexpected path: ${abs}`);
  }
  fs.rmSync(abs, { recursive: true, force: true });
}

function writeReport(report) {
  const json = JSON.stringify(report, null, 2);
  fs.writeFileSync(path.join(runDir, 'report.json'), json);
  if (opts.report) {
    const target = path.resolve(opts.report);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, json);
  }
}

// ---------------------------------------------------------------------------
// Main
// ---------------------------------------------------------------------------

async function main() {
  say('M6.3 headless distributed flow harness (M6-F1..F4 minimal slice)');
  say(`repo: ${repoRoot}`);
  say(`run:  ${runDir}`);
  say(`flows: ${opts.flows.join(', ')}`);
  say('');

  let built;
  try {
    built = await buildBinary();
  } catch (err) {
    warn(`SETUP FAILED (build): ${err.message}`);
    writeReport({ ok: false, phase: 'build', error: err.message, runDir, startedAt, flows: [] });
    if (opts.report) say(`report: ${path.resolve(opts.report)}`);
    if (opts.keep) {
      say(`run dir kept: ${runDir}`);
    } else {
      removeRunDir();
      say('run dir removed (pass --keep to retain it)');
    }
    return 2;
  }
  ctx.binPath = built.bin;
  say(`binary: ${built.bin} [${built.how}]`);
  say('');

  let setupError = null;
  try {
    await startHub(ctx.binPath);
    await waitLocalNode();
    await joinAndRunNode2();
    await joinOfflineNode3();
    await joinAndRunNode4NoFake();
    say('');
  } catch (err) {
    setupError = err;
    warn(`\nSETUP FAILED: ${err.message}`);
    printDiagnostics();
  }

  const results = [];
  if (!setupError) {
    for (const id of opts.flows) {
      const def = flowDefs[id];
      const evidence = [];
      const ev = (line) => {
        evidence.push(line);
        if (opts.verbose) say(`  [${id}] ${line}`);
      };
      say(`┌─ ${id}: ${def.title}`);
      const t0 = Date.now();
      try {
        await def.run({ ev });
        results.push({ id, title: def.title, status: 'PASS', durationMs: Date.now() - t0, evidence });
        say(`└─ ${id} PASS (${Date.now() - t0}ms)`);
      } catch (err) {
        const isCheck = err instanceof CheckError;
        results.push({
          id, title: def.title, status: 'FAIL', durationMs: Date.now() - t0, evidence,
          error: err.message, errorKind: isCheck ? 'acceptance/contract' : 'harness/environment',
          diagnostics: diagnostics(),
        });
        say(`└─ ${id} FAIL (${Date.now() - t0}ms): ${err.message}`);
      }
      say('');
    }
  }

  const cleanupResult = await cleanup();
  const passed = results.filter((r) => r.status === 'PASS').length;
  const failed = results.filter((r) => r.status === 'FAIL').length;
  const ok = !setupError && failed === 0 && results.length === opts.flows.length;

  // ----- final report -----------------------------------------------------
  say('════════════════════════════════════════════════════════════════════');
  say('SUMMARY');
  say(`binary:  ${ctx.binPath} [${built.how}]`);
  say(`hub:     ${ctx.base || '(not started)'}  data: ${dirs.hubData}`);
  say(`nodes:   local=${ctx.ids.local || '-'}  node2=${ctx.ids.node2 || '-'}  node3(offline)=${ctx.ids.node3 || '-'}  node4(nofake)=${ctx.ids.node4 || '-'}`);
  if (setupError) {
    say(`SETUP FAILED: ${setupError.message}`);
  }
  say('');
  if (results.length) {
    say('FLOW  RESULT  TIME   TITLE');
    for (const r of results) {
      say(`${r.id.padEnd(4)}  ${r.status.padEnd(6)}  ${String(Math.round(r.durationMs)).padStart(5)}ms  ${r.title}`);
    }
    say('');
    for (const r of results) {
      say(`--- ${r.id} ${r.status} — ${r.title}`);
      for (const e of r.evidence) say(`  • ${e}`);
      if (r.error) say(`  ✗ ${r.error}`);
      if (r.status === 'FAIL') {
        if (r.diagnostics) {
          say('  --- log tails at failure ---');
          for (const [k, v] of Object.entries(r.diagnostics)) {
            say(`  [${k}]`);
            for (const line of String(v).split('\n')) say(`    ${line}`);
          }
        }
      }
      say('');
    }
  }
  say(`cleanup: ${cleanupResult.cleanupNotes.join('; ') || 'no live processes to stop'}`);
  if (cleanupResult.remaining.length) {
    say(`WARNING: leftover processes mentioning run dir: ${cleanupResult.remaining.map((p) => `${p.pid} ${p.command}`).join(' | ')}`);
  } else {
    say('leftover processes: none');
  }
  say(`RESULT: ${ok ? 'ALL PASS' : setupError ? 'SETUP FAILED' : `${failed} FAILED / ${passed} PASSED`} (${((Date.now() - startedMs) / 1000).toFixed(1)}s)`);

  // Keep failures (and --keep) for evidence; clean successful runs.
  const keepDir = opts.keep || !ok || cleanupResult.remaining.length > 0;
  const report = {
    ok, phase: setupError ? 'setup' : 'flows', startedAt, finishedAt: new Date().toISOString(), runDir, repoRoot,
    binary: { path: ctx.binPath, how: built.how },
    hub: { base: ctx.base || '', dataDir: dirs.hubData, nodes: ctx.ids },
    flows: results,
    setupError: setupError ? setupError.message : null,
    cleanup: cleanupResult,
    kept: keepDir,
  };
  writeReport(report);
  if (!keepDir) {
    removeRunDir();
    say(`run dir removed (success; use --keep to retain logs)`);
    if (opts.report) say(`report: ${path.resolve(opts.report)}`);
  } else {
    say(`run dir kept for evidence: ${runDir}`);
    say(`report: ${path.join(runDir, 'report.json')}`);
    if (opts.report) say(`report copy: ${path.resolve(opts.report)}`);
  }

  if (setupError) return 2;
  return failed === 0 ? 0 : 1;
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
