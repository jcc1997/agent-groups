#!/usr/bin/env node
// M6 headless distributed-flow acceptance harness (M6-F1..F11).
//
// One command starts a real hub (fresh temp data dir + ephemeral port), its
// auto-started local node, a second independent node joined via `ag node join`
// + `ag node run`, an offline joined node, an online node that does not
// advertise the fake runtime and a short-idle-TTL node for sleep/wake. It then
// drives the boss HTTP API / agent MCP surface and asserts placement, node-side
// execution, delivery, lifecycle, sleep/wake, offline replay, restart, revoke,
// hub-only collaboration and hub/node code boundaries.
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
const NODE5_NAME = 'verify-node5-sleep';
// Short idle TTL for the sleep/wake node (M6.4 AG_NODE_IDLE_TTL_MS). Long
// enough that the active projection is observable while a fake turn runs,
// short enough that a sleep is reached within a second.
const NODE5_IDLE_TTL_MS = 200;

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
    '  --flows <ids>       comma-separated subset of F1..F11 (default: all)',
    '  --timeout <sec>     per-wait timeout (default 30)',
    '  --keep              keep the temp run dir even when all flows pass',
    '  --verbose           stream evidence + node logs as they happen',
    '  --run-pending       also run flows whose implementation slice is pending',
    '  --strict            exit non-zero when any flow is SKIPPED (pending)',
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
    flows: ['F1', 'F2', 'F3', 'F4', 'F5', 'F6', 'F7', 'F8', 'F9', 'F10', 'F11'],
    timeoutMs: Number(process.env.DIST_WAIT_TIMEOUT_MS || 30_000),
    keep: process.env.DIST_KEEP === '1',
    verbose: process.env.DIST_VERBOSE === '1',
    runPending: process.env.DIST_RUN_PENDING === '1',
    strict: process.env.DIST_STRICT === '1',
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
    } else if (arg === '--run-pending') {
      opts.runPending = true;
    } else if (arg === '--strict') {
      opts.strict = true;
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
  const known = ['F1', 'F2', 'F3', 'F4', 'F5', 'F6', 'F7', 'F8', 'F9', 'F10', 'F11'];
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
  node5Data: path.join(runDir, 'node5-data'),
  node5Ws: path.join(runDir, 'node5-ws'),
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
  const hub = spawnHub(binary);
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

function spawnHub(binary) {
  return makeProc('hub', binary, ['hub', '--data-dir', dirs.hubData, '--host', '127.0.0.1', '--port', String(ctx.port)], {
    env: childEnv({ AG_NODE_WORKSPACE_ROOT: dirs.localWs }),
    logName: 'hub.log',
  });
}

// restartHub restarts the hub on the SAME data dir and port (F8). The boss
// token is printed only on first run, so the existing ctx.token is reused;
// the auto-started local node reconnects with its existing node.json token.
// hard=true kills the whole process group with SIGKILL (hub + local node),
// leaving node2/node5 (separate detached groups) untouched.
async function restartHub(binary, { hard = false } = {}) {
  const old = procs.hub;
  if (old && !old.exited) {
    if (hard) {
      old.killGroup('SIGKILL');
      await Promise.race([old.exitPromise, sleep(4000)]);
    } else {
      await old.stop(6000);
    }
  }
  localNodePid = 0;
  await sleep(300);
  const hub = spawnHub(binary);
  await waitFor('restarted hub /api/v1/health', async () => {
    try {
      const res = await fetch(`${ctx.base}/api/v1/health`);
      return res.ok;
    } catch {
      return false;
    }
  }, { timeoutMs: 25_000, intervalMs: 100 });
  await waitFor('restarted hub /api/v1/meta with existing boss token', async () => {
    const r = await ctx.api.get('/api/v1/meta');
    return r.status === 200 && r.json && r.json.ok === true;
  }, { timeoutMs: 20_000, intervalMs: 150 });
  return hub;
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

  await startNode2();
  const node = await getNode(ctx.api, cfg.nodeId);
  ctx.nodes.node2 = node;
  say(`node2 joined + online: ${node.id} "${node.name}" (independent ag node run, data-dir ${dirs.node2Data})`);
}

// startNode2 (re)starts the independent node process on the SAME data dir and
// waits for its WebSocket to actually connect. `/nodes` status can remain
// `online` for up to 45s after a process dies (lastSeenAt window), so a
// process-level reconnect signal is required for F6/F7/F8.
async function startNode2() {
  const proc = makeProc('node2', ctx.binPath, ['node', 'run', '--data-dir', dirs.node2Data], {
    env: childEnv({ AG_NODE_WORKSPACE_ROOT: dirs.node2Ws }),
    logName: 'node2.log',
  });
  await proc.waitForPattern(/node websocket connected: /, opts.timeoutMs, 'node2 websocket connected');
  // Give the hub a moment to finish RegisterNodeConnection after the node's
  // hello write; the node prints "connected" right after writing hello.
  await sleep(300);
  // #56 N3: a freshly started node reports lifecycle=recovering for ~15s and
  // the Hub projects status=recovering, which rejects agent creation on it
  // with NODE_OFFLINE. Wait until the projection is online again (#123).
  await waitNode2Online();
  return proc;
}

// waitNode2Online waits until node2 finishes its post-restart recovering
// window and the Hub projects status=online again. A stale `online` from the
// pre-restart lastSeenAt TTL window does not count: online only settles once
// the recovering projection was observed.
async function waitNode2Online(timeoutMs = Math.max(opts.timeoutMs, 45_000)) {
  let sawRecovering = false;
  await waitFor('node2 online after restart (recovering window)', async () => {
    const node = await getNode(ctx.api, ctx.ids.node2, { allow404: true });
    if (!node) return null;
    if (node.status === 'recovering') sawRecovering = true;
    return node.status === 'online' && sawRecovering ? node : null;
  }, { timeoutMs, intervalMs: 200 });
}

// stopNode2 stops the node process but keeps the registration/token/node.json
// intact ("offline, not revoked"); wait a little so the hub observes the WS
// close before a message is sent.
async function stopNode2() {
  const p = procs.node2;
  if (p && !p.exited) await p.stop(4000);
  await sleep(800);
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
  // capabilities never include the fake runtime. Under the current fail-fast
  // contract, creating an agent with the fake runtime on node4 is rejected at
  // creation with 503 RUNTIME_UNAVAILABLE (no agent left behind); node4 stays
  // online for the later flows.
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

async function joinAndRunNode5Sleep() {
  // Node5 runs with a short idle TTL (M6.4 AG_NODE_IDLE_TTL_MS) so F5 can
  // observe sleeping → wake → sleeping on a real node without making node2's
  // TTL short for the placement/delivery flows.
  const sleepEnv = childEnv({
    AG_NODE_IDLE_TTL_MS: String(NODE5_IDLE_TTL_MS),
    AG_NODE_WORKSPACE_ROOT: dirs.node5Ws,
  });
  const issued = expectOk(await ctx.api.post('/api/v1/nodes/join-token', {}), 'POST /nodes/join-token (node5)');
  const join = await runCommand('node5-join', ctx.binPath, [
    'node', 'join', '--hub', ctx.base, '--token', issued.token, '--name', NODE5_NAME,
    '--data-dir', dirs.node5Data, '--workspace-root', dirs.node5Ws,
  ], { cwd: repoRoot, env: sleepEnv, logPath: path.join(logsDir, 'node5-join.log') });
  if (join.code !== 0) {
    throw new CheckError(`node5 join failed (exit ${join.code}):\n${join.output.slice(-1500)}`);
  }
  const cfg = readNodeConfig(dirs.node5Data);
  check(cfg && cfg.nodeId, 'node5 node.json missing nodeId after join');
  ctx.ids.node5 = cfg.nodeId;
  ctx.tokens.node5 = cfg.token;

  const proc = makeProc('node5', ctx.binPath, ['node', 'run', '--data-dir', dirs.node5Data], {
    env: sleepEnv,
    logName: 'node5.log',
  });
  await proc.waitForPattern(/node websocket connected: /, opts.timeoutMs, 'node5 websocket connected');
  await waitNodeStatus(ctx.api, cfg.nodeId, 'online', opts.timeoutMs);
  ctx.nodes.node5 = await getNode(ctx.api, cfg.nodeId);
  say(`node5 online with short idle TTL (${NODE5_IDLE_TTL_MS}ms): ${cfg.nodeId} "${NODE5_NAME}"`);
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

// waitAgentReadySession waits for the visible idle status AND a non-empty
// sessionId. StartAgent sets DB status=idle right after the node start ack,
// while the sessionId projection is published by the Node ready event / ack
// handling; on a slow or loaded host the first GET can observe idle with an
// empty sessionId (seen on the remote Linux node). Callers that assert
// sessionId stability must wait for it before capturing the baseline.
async function waitAgentReadySession(api, agentId, timeoutMs) {
  return waitFor(`agent ${agentId} idle with sessionId`, async () => {
    const d = await getAgent(api, agentId);
    const v = agentViewOf(d);
    return v.status === 'idle' && String(v.sessionId || '') ? d : null;
  }, { timeoutMs, intervalMs: 100 });
}

function createLeader(api, { name, runtime = 'fake', nodeId } = {}) {
  const body = { name, runtime };
  if (nodeId !== undefined) body.nodeId = nodeId;
  return api.post('/api/v1/agents', body);
}

async function sendBossText(api, roomId, text) {
  // Boss message content is an ordered parts array (PRD 4.4; shared.Content /
  // ContentPart in internal/domain/shared/types.go): a text part is a bare
  // JSON string. ValidateBossMessage rejects a missing/empty content array
  // with BAD_ARG "content is required".
  const r = await api.post(`/api/v1/rooms/${roomId}/messages`, { kind: 'text', content: [text] });
  const data = expectOk(r, 'POST /rooms/{id}/messages');
  return data.message || data;
}

// Messages carry content as an ordered array of parts (shared.Message.Content):
// a plain text part is a bare JSON string, a card part is an object with a
// .type (and .text for some cards). There is no top-level .text on a message.
function messageText(msg) {
  const parts = Array.isArray(msg && msg.content) ? msg.content : [];
  return parts.map((part) => {
    if (typeof part === 'string') return part;
    if (part && typeof part === 'object' && typeof part.text === 'string') return part.text;
    return '';
  }).filter(Boolean).join('\n');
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
      && messageText(m).includes(marker)
      && messageText(m).includes('收到:')) || null;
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

// ----- helpers for the M6.4–M6.6 flows (F5–F11) ----------------------------

function agentViewOf(detail) {
  if (!detail) return {};
  const a = detail.agent || detail;
  return {
    ...a,
    processState: a.processState ?? detail.processState,
    sessionState: a.sessionState ?? detail.sessionState,
    nodeStatus: a.nodeStatus ?? detail.nodeStatus,
    nodeName: a.nodeName ?? detail.nodeName,
  };
}

function escapeRegExp(s) {
  return String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function readJsonFile(filePath) {
  try {
    return JSON.parse(fs.readFileSync(filePath, 'utf8'));
  } catch {
    return null;
  }
}

function nodeStatePath(nodeDataDir, agentId) {
  return path.join(nodeDataDir, 'agents', agentId, 'state.json');
}

async function waitAgentStatus(api, agentId, status, timeoutMs) {
  return waitFor(`agent ${agentId} status=${status}`, async () => {
    const d = await getAgent(api, agentId);
    return agentViewOf(d).status === status ? d : null;
  }, { timeoutMs, intervalMs: 120 });
}

async function waitProcessState(api, agentId, state, timeoutMs, intervalMs = 100) {
  return waitFor(`agent ${agentId} processState=${state}`, async () => {
    const d = await getAgent(api, agentId);
    return agentViewOf(d).processState === state ? d : null;
  }, { timeoutMs, intervalMs });
}

function logText(filePath) {
  try {
    return fs.readFileSync(filePath, 'utf8');
  } catch {
    return '';
  }
}

function countLogMatches(filePath, re) {
  const text = logText(filePath);
  const flags = re.flags.includes('g') ? re.flags : `${re.flags}g`;
  return (text.match(new RegExp(re.source, flags)) || []).length;
}

async function waitLogCount(filePath, re, min, timeoutMs, label) {
  return waitFor(label || `log count ${re} >= ${min} in ${path.basename(filePath)}`, () => {
    const n = countLogMatches(filePath, re);
    return n >= min ? n : null;
  }, { timeoutMs, intervalMs: 150 });
}

function walkRel(root) {
  const out = [];
  const walk = (abs, rel) => {
    let entries;
    try {
      entries = fs.readdirSync(abs, { withFileTypes: true });
    } catch {
      return;
    }
    for (const ent of entries) {
      const childRel = rel ? `${rel}/${ent.name}` : ent.name;
      out.push({ rel: childRel, isDir: ent.isDirectory() });
      if (ent.isDirectory()) walk(path.join(abs, ent.name), childRel);
    }
  };
  walk(root, '');
  return out;
}

function deliveryRowsForAgent(agentId, { limit = 200 } = {}) {
  return sqliteRows(path.join(dirs.hubData, 'hub.db'),
    `SELECT * FROM deliveries WHERE agent_id=${sqlLit(agentId)} ORDER BY created_at ASC, rowid ASC LIMIT ${Number(limit)}`) || [];
}

function deliveryHasSeqColumn() {
  const rows = sqliteRows(path.join(dirs.hubData, 'hub.db'), 'PRAGMA table_info(deliveries)');
  return Array.isArray(rows) && rows.some((c) => c.name === 'seq');
}

function deliveryById(id) {
  const rows = sqliteRows(path.join(dirs.hubData, 'hub.db'),
    `SELECT * FROM deliveries WHERE id=${sqlLit(id)} LIMIT 1`);
  return rows && rows[0] ? rows[0] : null;
}

function messageDeliveries(messageId) {
  const rows = sqliteRows(path.join(dirs.hubData, 'hub.db'),
    `SELECT * FROM deliveries WHERE message_ids LIKE ${sqlLit(`%"${messageId}"%`)} ORDER BY created_at ASC, rowid ASC`);
  return rows || [];
}

function isTerminalDelivery(status) {
  return status === 'applied' || status === 'failed' || status === 'cancelled' || status === 'canceled';
}

function replyCountForMarker(messages, marker, authorKind = 'leader') {
  return messages.filter((m) => m.authorKind === authorKind
    && messageText(m).includes(marker) && messageText(m).includes('收到:')).length;
}

function agentSessionState(view) {
  return view.sessionState != null ? view.sessionState : '';
}

async function waitReplyCountStable(api, roomId, marker, expected, { timeoutMs = 15_000, settleMs = 1500 } = {}) {
  const got = await waitFor(`reply count for "${marker}" = ${expected}`, async () => {
    const msgs = await getMessages(api, roomId);
    const n = replyCountForMarker(msgs, marker);
    return n >= expected ? n : null;
  }, { timeoutMs, intervalMs: 300 });
  await sleep(settleMs);
  const msgs = await getMessages(api, roomId);
  const finalCount = replyCountForMarker(msgs, marker);
  checkEqual(finalCount, expected, `reply exactly-once count for marker "${marker}" after ${settleMs}ms settle`);
  return { messages: msgs, count: finalCount, firstSeenAt: got };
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
      ev(`leader reply persisted: seq=${reply.seq} authorKind=${reply.authorKind} text="${short(messageText(reply))}"`);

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

      // 3-T6: Boss may view the shared office (docs/architecture.md "房间 kind"
      // / "Boss 以 CoS 名义在团队房间说话"; docs/collaboration.md "Office 房间与
      // Handback 投递"; pinned by internal/hub/team_test.go "Boss GET office
      // messages = ... want 200" and internal/app/cos_test.go
      // RoomVisibleToBoss(office) = true). The fresh office page is readable.
      const bossOfficeRead = await api.get(`/api/v1/rooms/${officeRoomId}/messages?afterSeq=0&limit=10`);
      const bossOfficePage = expectOk(bossOfficeRead, 'boss GET shared office messages');
      check(Array.isArray(bossOfficePage.messages), 'boss office messages page missing messages array');
      checkEqual(bossOfficePage.messages.length, 0, 'fresh shared office should have no messages yet in boss view');
      checkEqual(Number(bossOfficePage.latestSeq || 0), 0, 'fresh shared office latestSeq in boss view');
      ev(`boss can read shared office (3-T6): GET /rooms/${officeRoomId}/messages → HTTP 200 (messages=0, latestSeq=0)`);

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
      // in the same office. The room_say caught-up gate (internal/app/tools.go
      // toolRoomSay / room_say_gate.go) rejects a send while the target scope
      // has unread visible messages the sender has not read (NOT_CAUGHT_UP).
      // Current room_read semantics: the default (no afterSeq) returns UNREAD
      // visible messages and advances the caller's read cursor ("看过就算已读");
      // an explicit afterSeq is a history view. Delivery application also
      // advances the room cursor. Reading the room is the documented recovery
      // path before retrying room_say. The fresh office starts at latestSeq=0.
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
          const unreadReturned = (read.messages || []).length;
          const cursor = leaderCursor();
          ev(`leader room_read shared office before room_say (attempt ${attempt}): latestSeq=${latest}, unread returned=${unreadReturned}, leader cursor=${cursor}`);
          const entered = await mcpTool(ctx.base, data.token, 'room_enter', { roomId: officeRoomId });
          checkEqual(entered.roomId, officeRoomId, 'leader room_enter shared office');
          try {
            const said = await mcpTool(ctx.base, data.token, 'room_say', {
              roomId: officeRoomId,
              messages: [{ kind: 'text', content: [text] }],
            });
            return said;
          } catch (err) {
            lastErr = err;
            if (!String(err && err.message).includes('NOT_CAUGHT_UP')) throw err;
            ev(`room_say hit NOT_CAUGHT_UP on attempt ${attempt}; re-reading office (room_read marks read), then retrying`);
            await sleep(300);
          }
        }
        throw lastErr || new CheckError('room_say never succeeded after catch-up retries');
      };

      const said = await leaderSayWhenCaughtUp(marker);
      ev(`leader room_say in shared office → ${(said.messages || []).length} message(s) posted, marker="${marker}"`);

      // Both niumas are members of the shared office: both receive the hub
      // delivery envelope and the fake runtime replies. Wait for a reply from
      // EACH niuma (distinct agent ids, not just any niuma message), observed
      // through the Boss HTTP room view (3-T6: Boss can read the office). An
      // observer must not use a niuma's default room_read: it returns only
      // UNREAD visible messages and excludes the caller's own messages, so a
      // niuma polling its own reply would never see it.
      const findNiumaReply = (msgs, agentId) => msgs.find((m) => m.authorId === agentId
        && m.authorKind === 'niuma'
        && messageText(m).includes(marker)
        && messageText(m).includes('收到:'));
      const replies = await waitFor('default + override niuma replies in the shared office', async () => {
        const page = expectOk(
          await api.get(`/api/v1/rooms/${officeRoomId}/messages?afterSeq=0&limit=100`),
          'boss GET shared office messages',
        );
        const msgs = page.messages || [];
        const defReply = findNiumaReply(msgs, defAgent.id);
        const otherReply = findNiumaReply(msgs, other.id);
        return defReply && otherReply ? { defReply, otherReply, page } : null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 400 });
      ev(`default niuma (node2) replied via hub in shared office: seq=${replies.defReply.seq} text="${short(messageText(replies.defReply))}"`);
      ev(`override niuma (local) replied via hub in shared office: seq=${replies.otherReply.seq} text="${short(messageText(replies.otherReply))}"`);
      ev(`boss office view (3-T6): GET /rooms/${officeRoomId}/messages → 200, ${(replies.page.messages || []).length} message(s), both niuma replies visible`);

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
      // unread replies from the niumas, the leader may only speak again after
      // reading them (room_read marks unread messages read and advances the
      // cursor). `leaderSayWhenCaughtUp` reads the room before saying and
      // retries on NOT_CAUGHT_UP; this second say must succeed without
      // NOT_CAUGHT_UP (previously the harness' second workReply hit it).
      const markerAfter = `F3-${RUN_ID}-office-again`;
      const saidAgain = await leaderSayWhenCaughtUp(markerAfter);
      check((saidAgain.messages || []).length === 1, 'second leader room_say did not post exactly one message');
      checkEqual(messageText(saidAgain.messages[0]), markerAfter, 'second leader room_say message text');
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
      ev(`deliver: boss text → leader fake reply seq=${reply.seq} "${short(messageText(reply))}"`);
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
      ev(`restart after stop → idle; new delivery replied seq=${reply2.seq} "${short(messageText(reply2))}"; lastTurn=replied`);
      await api.post(`/api/v1/agents/${agent.id}/stop`, {});

      // -- offline node create → NODE_OFFLINE ------------------------------
      // Creating an agent on a node that is not online fails fast with 503
      // NODE_OFFLINE and leaves no agent behind; node3 stays offline.
      const offAgentsBefore = (expectOk(await api.get('/api/v1/agents'), 'GET /agents before offline create').agents || []).map((a) => a.id).sort();
      const offCreated = await createLeader(api, { name: 'verify-leader-offline', nodeId: ctx.ids.node3 });
      checkEqual(offCreated.status, 503, `create on offline node HTTP status (got ${offCreated.status} ${JSON.stringify(offCreated.error || {})})`);
      checkEqual(offCreated.error && offCreated.error.code, 'NODE_OFFLINE', 'create on offline node error code');
      const offAgentsAfter = expectOk(await api.get('/api/v1/agents'), 'GET /agents after offline create').agents || [];
      const offLeaked = offAgentsAfter.filter((a) => !offAgentsBefore.includes(a.id));
      checkEqual(offLeaked.length, 0, `offline-node create left agent(s) behind: ${offLeaked.map((a) => `${a.id}@${a.nodeId || '?'}`).join(', ')}`);
      check(!offAgentsAfter.some((a) => a.name === 'verify-leader-offline'),
        'offline-node create left an agent named verify-leader-offline');
      const node3AfterOfflineCreate = await getNode(api, ctx.ids.node3);
      checkEqual(node3AfterOfflineCreate.status, 'offline', 'node3 must stay offline after rejected create');
      ev(`POST /agents on offline node3 → HTTP 503 ${offCreated.error.code}: "${short(offCreated.error.message)}"; no agent left behind; node3 status=${node3AfterOfflineCreate.status}`);

      // -- online node without the effective runtime → RUNTIME_UNAVAILABLE at create --
      // Since 70e5b22 the Hub validates the node's advertised runtime when an
      // agent is created (fail fast; internal/app/placement_test.go pins the
      // create-time 503 RUNTIME_UNAVAILABLE). Creating on node4 (online, no
      // fake runtime) must be rejected without leaving an agent behind, and
      // the healthy node must stay online for the flows that follow.
      const agentsBefore = (expectOk(await api.get('/api/v1/agents'), 'GET /agents before runtime-mismatch create').agents || []).map((a) => a.id).sort();
      const rtCreated = await createLeader(api, { name: 'verify-leader-runtime', nodeId: ctx.ids.node4 });
      checkEqual(rtCreated.status, 503, `create with unavailable runtime HTTP status (got ${rtCreated.status} ${JSON.stringify(rtCreated.error || {})})`);
      checkEqual(rtCreated.error && rtCreated.error.code, 'RUNTIME_UNAVAILABLE', 'create with unavailable runtime error code');
      ev(`POST /agents on node4 (online, runtimes=[${runtimeIds(ctx.nodes.node4).join(', ')}]) → HTTP 503 ${rtCreated.error.code}: "${short(rtCreated.error.message)}"`);
      const agentsAfter = expectOk(await api.get('/api/v1/agents'), 'GET /agents after runtime-mismatch create').agents || [];
      const leakedAgents = agentsAfter.filter((a) => !agentsBefore.includes(a.id));
      checkEqual(leakedAgents.length, 0, `runtime-mismatch create left agent(s) behind: ${leakedAgents.map((a) => `${a.id}@${a.nodeId || '?'}`).join(', ')}`);
      check(!agentsAfter.some((a) => a.name === 'verify-leader-runtime'),
        'runtime-mismatch create left an agent named verify-leader-runtime');
      const node4After = await getNode(api, ctx.ids.node4);
      checkEqual(node4After.status, 'online', 'node4 must stay online after runtime-mismatch rejection');
      ev(`POST /agents on node4 rejected at creation: no agent left behind (agents=${agentsAfter.length}); node4 status=${node4After.status}`);

      // after all negative cases, previous nodes still healthy
      const finalNodes = await listNodes(api);
      for (const id of [ctx.ids.local, ctx.ids.node2, ctx.ids.node4]) {
        const n = finalNodes.find((x) => x.id === id);
        check(n && n.status === 'online', `node ${id} not online at end of F4 (status=${n && n.status})`);
      }
      ev('end state: local + node2 + node4 nodes online, hub healthy');
    },
  },

  F5: {
    id: 'F5',
    title: 'M6.4 sleep/wake: idle TTL → sleeping → boss message wakes same session → explicit stop never wakes',
    async run({ ev }) {
      const api = ctx.api;
      const nodeId = ctx.ids.node5;
      const nodeData = dirs.node5Data;
      const nodeLog = path.join(logsDir, 'node5.log');
      const created = await createLeader(api, { name: 'verify-sleep-wake', nodeId });
      const data = expectOk(created, 'POST /agents (sleep/wake leader on node5)');
      const agent = data.agent;
      recordAgentToken(agent.id, data.token);
      checkEqual(agent.nodeId, nodeId, 'sleep/wake leader nodeId = short-TTL node5');
      ev(`short-TTL node5=${nodeId} (AG_NODE_IDLE_TTL_MS=${NODE5_IDLE_TTL_MS}); leader ${agent.id} placed there`);

      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'start sleep/wake leader');
      const idle = await waitAgentReadySession(api, agent.id, opts.timeoutMs);
      const idleView = agentViewOf(idle);
      const sessionId = String(idleView.sessionId || '');
      checkEqual(idleView.processState, 'active', 'processState right after start ack');
      ev(`start → status=${idleView.status}, processState=${idleView.processState}, sessionState=${agentSessionState(idleView)}, sessionId=${sessionId}`);

      // idle TTL (200ms) expires → Node stops the runtime, persists sleeping; Hub projects it
      const sleepingDetail = await waitProcessState(api, agent.id, 'sleeping', Math.max(opts.timeoutMs, 10_000), 80);
      const sv = agentViewOf(sleepingDetail);
      checkEqual(sv.status, 'idle', 'sleeping agent user-visible status must stay idle (not stopped)');
      checkEqual(agentSessionState(sv), 'resumable', 'sessionState while sleeping + session');
      checkEqual(String(sv.sessionId || ''), sessionId, 'sessionId stable while sleeping');
      ev(`idle TTL expired → processState=sleeping, status=${sv.status} (not stopped), sessionState=${sv.sessionState}, sessionId=${sv.sessionId}`);

      const statePath = nodeStatePath(nodeData, agent.id);
      await waitFor('node state.json processState=sleeping', () => {
        const st = readJsonFile(statePath);
        return st && st.processState === 'sleeping' ? st : null;
      }, { timeoutMs: 8000, intervalMs: 100 });
      const stateSleeping = readJsonFile(statePath);
      checkEqual(String(stateSleeping.sessionId || ''), sessionId, 'node state.json sessionId while sleeping');
      check(!JSON.stringify(stateSleeping).includes(data.token), 'node state.json must never contain the raw agent token');
      const stateMode = fs.statSync(statePath).mode & 0o777;
      checkEqual(stateMode, 0o600, 'node state.json file mode');
      ev(`node state: ${path.relative(runDir, statePath)} = {processState:${stateSleeping.processState}, sessionId:${stateSleeping.sessionId}, lastAppliedSeq:${stateSleeping.lastAppliedSeq || 0}} mode=0600 (no token)`);
      const sleepLogRe = new RegExp(`agent idle sleeping[^\\n]*agentId=${escapeRegExp(agent.id)}`);
      await waitLogCount(nodeLog, sleepLogRe, 1, 5000, 'node5 log "agent idle sleeping"');
      ev('node5 log: "agent idle sleeping" recorded (idle timer executed runtime Manager.Stop)');

      // boss message while sleeping → hub deliver → Node auto-wakes same session → reply
      const marker = `F5-${RUN_ID}-wake`;
      await sendBossText(api, data.roomId, marker);
      let activeDetail = null;
      try {
        activeDetail = await waitProcessState(api, agent.id, 'active', 8000, 40);
      } catch (err) {
        ev(`note: active projection window not sampled within 40ms polls (${short(err.message, 110)}); wake evidence comes from reply + Node log + unchanged session`);
      }
      const reply = await waitForReply(api, data.roomId, { marker, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      const replied = await waitTurnReplied(api, agent.id, 15_000);
      // Two valid wake paths per the S1 contract: (a) Hub sees snapshot
      // sleeping and sends hub.agent.start first ("agent auto-woke for
      // delivery" in hub.log + a second "agent started" in node5.log), or
      // (b) Hub forwards the deliver and Node auto-wakes internally
      // ("agent woken from idle sleep" in node5.log). Both preserve sessionId.
      const wakeInternalRe = new RegExp(`agent woken from idle sleep[^\\n]*agentId=${escapeRegExp(agent.id)}[^\\n]*sessionId=${escapeRegExp(sessionId)}`);
      const wakeStartRe = new RegExp(`agent started[^\\n]*agentId=${escapeRegExp(agent.id)}[^\\n]*sessionId=${escapeRegExp(sessionId)}`);
      // hub.log is slog JSON (`"agentId":"<id>" ... "sessionId":"<session>"`);
      // accept both JSON key form and the text key=value form.
      const hubWakeRe = new RegExp(
        `agent auto-woke for delivery[^\\n]*(?:"agentId":"${escapeRegExp(agent.id)}"|agentId=${escapeRegExp(agent.id)})[^\\n]*(?:"sessionId":"${escapeRegExp(sessionId)}"|sessionId=${escapeRegExp(sessionId)})`,
      );
      const hubLog = path.join(logsDir, 'hub.log');
      const wakeEvidence = await waitFor('wake evidence (hub auto-wake start or node internal wake) with same sessionId', () => {
        const internal = countLogMatches(nodeLog, wakeInternalRe);
        const started = countLogMatches(nodeLog, wakeStartRe);
        const hubWake = countLogMatches(hubLog, hubWakeRe);
        if (internal >= 1) return { path: 'node internal wake', internal, started, hubWake };
        if (started >= 2) return { path: 'hub auto-wake start + deliver', internal, started, hubWake };
        if (hubWake >= 1) return { path: 'hub auto-wake log', internal, started, hubWake };
        return null;
      }, { timeoutMs: 8000, intervalMs: 150 });
      ev(`wake evidence: ${wakeEvidence.path} — node "agent started" count=${wakeEvidence.started} (same sessionId=${sessionId}), node internal wake logs=${wakeEvidence.internal}, hub auto-wake logs=${wakeEvidence.hubWake}`);
      ev(`boss message while sleeping → Node auto-woke same session (${sessionId}) → reply seq=${reply.seq} "${short(messageText(reply))}"; lastTurn=${agentViewOf(replied).lastTurn && agentViewOf(replied).lastTurn.status}`);
      if (activeDetail) {
        checkEqual(agentSessionState(agentViewOf(activeDetail)), 'live', 'sessionState while awake with session');
        ev(`wake projection observed: processState=active, sessionState=${agentSessionState(agentViewOf(activeDetail))}, status=${agentViewOf(activeDetail).status}`);
      }
      const afterWake = await getAgent(api, agent.id);
      checkEqual(String(agentViewOf(afterWake).sessionId || ''), sessionId, 'sessionId unchanged across sleep→wake');
      check(agentViewOf(afterWake).status !== 'stopped', 'sleep/wake must never flip status to stopped');
      const appliedRows = deliveryRowsForAgent(agent.id).filter((r) => r.status === 'applied');
      check(appliedRows.length >= 1, 'no applied delivery recorded for the wake message');
      ev(`SQLite: applied deliveries=${appliedRows.length}; agent.status=${agentViewOf(afterWake).status}, sessionId unchanged=${sessionId}`);

      // TTL re-arms after the turn: the agent goes back to sleeping on its own.
      const reSleep = await waitProcessState(api, agent.id, 'sleeping', 10_000, 100);
      checkEqual(agentSessionState(agentViewOf(reSleep)), 'resumable', 'sessionState after re-sleep');
      checkEqual(agentViewOf(reSleep).status, 'idle', 'status after re-sleep');
      ev(`idle timer re-armed after turn → processState=sleeping again, sessionState=${agentViewOf(reSleep).sessionState}, status=${agentViewOf(reSleep).status}`);

      // explicit stop → stopped/stopped (session kept); a new boss message must NOT auto-wake it
      expectOk(await api.post(`/api/v1/agents/${agent.id}/stop`, {}), 'explicit stop sleep/wake leader');
      const stopped = await waitFor('agent status=stopped + processState=stopped', async () => {
        const d = await getAgent(api, agent.id);
        const v = agentViewOf(d);
        return v.status === 'stopped' && v.processState === 'stopped' ? d : null;
      }, { timeoutMs: 10_000, intervalMs: 100 });
      const stopv = agentViewOf(stopped);
      checkEqual(String(stopv.sessionId || ''), sessionId, 'explicit stop keeps sessionId');
      checkEqual(agentSessionState(stopv), 'resumable', 'sessionState for stopped + session');
      const stateStopped = readJsonFile(statePath);
      check(stateStopped && stateStopped.processState === 'stopped', `node state.json not stopped after explicit stop: ${JSON.stringify(stateStopped)}`);
      ev(`explicit stop → status=stopped, processState=stopped, sessionState=${stopv.sessionState}, sessionId kept=${stopv.sessionId}; node state.json=${stateStopped.processState}`);

      const beforeMsgs = await getMessages(api, data.roomId);
      const beforeLeaderReplies = beforeMsgs.filter((m) => m.authorKind === 'leader').length;
      const markerNoWake = `F5-${RUN_ID}-no-wake`;
      const sent = await sendBossText(api, data.roomId, markerNoWake);
      await sleep(2500);
      const afterDetail = await getAgent(api, agent.id);
      const av = agentViewOf(afterDetail);
      checkEqual(av.status, 'stopped', 'agent must stay stopped after message sent to explicitly-stopped agent');
      checkEqual(av.processState, 'stopped', 'processState must stay stopped (no auto-wake)');
      checkEqual(String(av.sessionId || ''), sessionId, 'sessionId must stay unchanged after stopped message');
      const afterMsgs = await getMessages(api, data.roomId);
      const repliesForNoWake = replyCountForMarker(afterMsgs, markerNoWake);
      checkEqual(repliesForNoWake, 0, 'explicitly stopped agent auto-woke and replied');
      const afterLeaderReplies = afterMsgs.filter((m) => m.authorKind === 'leader').length;
      checkEqual(afterLeaderReplies, beforeLeaderReplies, 'leader reply count changed after message to explicitly-stopped agent');
      const noWakeDeliveries = sent && sent.id ? messageDeliveries(sent.id) : [];
      for (const row of noWakeDeliveries) {
        check(row.status !== 'applied', `delivery for explicitly-stopped agent was applied (status=${row.status})`);
      }
      const stateFinal = readJsonFile(statePath);
      check(stateFinal && stateFinal.processState === 'stopped', 'node state.json changed from stopped after message to stopped agent');
      ev(`explicit stop + message "${markerNoWake}" → no reply after 2.5s, reply count stays ${afterLeaderReplies}, status=${av.status}, processState=${av.processState}, node state.json=${stateFinal.processState}; delivery rows=[${noWakeDeliveries.map((r) => r.status).join(',') || 'none'}]`);
      ev('F5 result: sleeping→wake same session→re-sleep→explicit stop does not wake; status never stopped while sleeping');
    },
  },

  F6: {
    id: 'F6',
    title: 'M6.5 offline queue: node down → deliveries pending (no fail/no reply) → node back → replay in seq order exactly once',
    async run({ ev }) {
      const api = ctx.api;
      check(deliveryHasSeqColumn(), 'S2 schema v8 deliveries.seq column is missing');
      const created = await createLeader(api, { name: 'verify-offline-queue', nodeId: ctx.ids.node2 });
      const data = expectOk(created, 'POST /agents (offline-queue leader on node2)');
      const agent = data.agent;
      recordAgentToken(agent.id, data.token);
      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'start offline-queue leader');
      const idle = await waitAgentReadySession(api, agent.id, opts.timeoutMs);
      const sessionId = String(agentViewOf(idle).sessionId || '');
      ev(`leader ${agent.id} active on node2, sessionId=${sessionId}`);

      await stopNode2();
      ev(`node2 stopped (registration kept; data dir ${dirs.node2Data})`);
      const markerA = `F6-${RUN_ID}-offline-A`;
      const markerB = `F6-${RUN_ID}-offline-B`;
      const msgA = await sendBossText(api, data.roomId, markerA);
      const msgB = await sendBossText(api, data.roomId, markerB);
      ev(`boss sent two messages while node2 offline: "${markerA}", "${markerB}"`);

      // Wait until durable pending rows exist; transport-class errors must not
      // fail them (no delivery.failed / no retry storm).
      await waitFor('durable pending delivery rows for offline node2', async () => {
        const rows = deliveryRowsForAgent(agent.id);
        return rows.length > 0 && rows.some((r) => !isTerminalDelivery(r.status)) ? rows : null;
      }, { timeoutMs: 20_000, intervalMs: 200 });
      await sleep(2000);
      const settled = deliveryRowsForAgent(agent.id);
      check(settled.length > 0, 'no delivery rows after offline send');
      for (const row of settled) {
        check(row.status !== 'failed' && row.status !== 'applied', `offline delivery must stay pending/dispatched, got status=${row.status} last_error=${row.last_error || ''}`);
      }
      const seqs = settled.map((r) => Number(r.seq));
      check(seqs.every((s) => s > 0), `deliveries.seq not populated for offline queue: ${JSON.stringify(seqs)}`);
      check(seqs.every((s, i) => i === 0 || s > seqs[i - 1]), `deliveries.seq not strictly increasing: ${seqs.join(',')}`);
      const offlineMsgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(offlineMsgs, markerA), 0, 'offline agent replied to marker A while node down');
      checkEqual(replyCountForMarker(offlineMsgs, markerB), 0, 'offline agent replied to marker B while node down');
      const offlineDetail = await getAgent(api, agent.id);
      checkEqual(agentViewOf(offlineDetail).status, 'idle', 'offline agent DB status must remain idle (not failed/error) while pending');
      ev(`while offline: ${settled.length} durable delivery row(s) [${settled.map((r) => `${r.status}(seq=${r.seq})`).join(', ')}], no replies, agent.status=idle; markers persisted seq=${msgA.seq}/${msgB.seq}`);

      await startNode2();
      ev('node2 restarted (same data dir) and its WebSocket reconnected (hello snapshot)');
      await waitFor('offline backlog replayed after node2 reconnect', async () => {
        const msgs = await getMessages(api, data.roomId);
        return replyCountForMarker(msgs, markerA) >= 1 && replyCountForMarker(msgs, markerB) >= 1 ? msgs : null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 400 });
      await sleep(1800);
      const finalMsgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(finalMsgs, markerA), 1, 'marker A replied exactly once after replay');
      checkEqual(replyCountForMarker(finalMsgs, markerB), 1, 'marker B replied exactly once after replay');
      const repA = finalMsgs.filter((m) => m.authorKind === 'leader' && messageText(m).includes(markerA) && messageText(m).includes('收到:'));
      const repB = finalMsgs.filter((m) => m.authorKind === 'leader' && messageText(m).includes(markerB) && messageText(m).includes('收到:'));
      if (repA[0].id === repB[0].id) {
        check(messageText(repA[0]).indexOf(markerA) < messageText(repA[0]).indexOf(markerB), 'coalesced replay reply must quote messages in seq order (A before B)');
        ev(`replay: one coalesced reply seq=${repA[0].seq} quoting markerA before markerB (message seq ${msgA.seq} < ${msgB.seq})`);
      } else {
        check(repA[0].seq < repB[0].seq, `replayed replies out of order: A seq=${repA[0].seq}, B seq=${repB[0].seq}`);
        ev(`replay: two replies in seq order (A seq=${repA[0].seq} < B seq=${repB[0].seq})`);
      }
      await waitTurnReplied(api, agent.id, 15_000);
      const finalDetail = await getAgent(api, agent.id);
      const fv = agentViewOf(finalDetail);
      checkEqual(String(fv.sessionId || ''), sessionId, 'sessionId changed across offline queue replay');
      checkEqual(fv.status, 'idle', 'agent status after replay');
      const finalRows = deliveryRowsForAgent(agent.id);
      for (const row of finalRows) checkEqual(row.status, 'applied', `delivery seq=${row.seq} not applied after replay`);
      const finalSeqs = finalRows.map((r) => Number(r.seq)).sort((a, b) => a - b);
      check(finalSeqs.every((s, i) => i === 0 || s > finalSeqs[i - 1]), `delivery seqs after replay not strictly increasing: ${finalSeqs.join(',')}`);
      ev(`after replay: deliveries=[${finalRows.map((r) => `seq=${r.seq}:${r.status}`).join(', ')}]; markers A/B replied exactly once; sessionId unchanged=${fv.sessionId}; agent=${fv.status}/${fv.processState || '?'}`);
    },
  },

  F7: {
    id: 'F7',
    title: 'M6.5 Node restart: applied reply not replayed; lastAppliedSeq persisted; pending after restart replayed exactly once',
    async run({ ev }) {
      const api = ctx.api;
      check(deliveryHasSeqColumn(), 'S2 schema v8 deliveries.seq column is missing');
      const created = await createLeader(api, { name: 'verify-node-restart', nodeId: ctx.ids.node2 });
      const data = expectOk(created, 'POST /agents (node-restart leader on node2)');
      const agent = data.agent;
      recordAgentToken(agent.id, data.token);
      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'start node-restart leader');
      const idle = await waitAgentReadySession(api, agent.id, opts.timeoutMs);
      const sessionId = String(agentViewOf(idle).sessionId || '');
      const statePath = nodeStatePath(dirs.node2Data, agent.id);
      const nodeLog = path.join(logsDir, 'node2.log');
      const startedRe = new RegExp(`agent started[^\\n]*agentId=${escapeRegExp(agent.id)}`);

      // 1) one online reply → applied + lastAppliedSeq persisted on the Node
      const markerA = `F7-${RUN_ID}-applied`;
      await sendBossText(api, data.roomId, markerA);
      await waitForReply(api, data.roomId, { marker: markerA, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      await waitTurnReplied(api, agent.id, 15_000);
      const rowsA = await waitFor('first delivery applied + seq', async () => {
        const rows = deliveryRowsForAgent(agent.id);
        return rows.length === 1 && rows[0].status === 'applied' && Number(rows[0].seq) > 0 ? rows : null;
      }, { timeoutMs: 10_000, intervalMs: 150 });
      const appliedSeqA = Number(rowsA[0].seq);
      await waitFor('node state.json lastAppliedSeq >= applied seq', () => {
        const s = readJsonFile(statePath);
        return s && Number(s.lastAppliedSeq || 0) >= appliedSeqA ? s : null;
      }, { timeoutMs: 8000, intervalMs: 100 });
      const stA = readJsonFile(statePath);
      checkEqual(String(stA.sessionId || ''), sessionId, 'node state.json sessionId');
      ev(`online reply applied: delivery seq=${appliedSeqA}; node state.json processState=${stA.processState} lastAppliedSeq=${stA.lastAppliedSeq} sessionId=${stA.sessionId}`);
      const startedCountBefore = countLogMatches(nodeLog, startedRe);

      // 2) restart node2 with NO pending delivery: applied work must not replay/duplicate
      await stopNode2();
      await startNode2();
      await sleep(2200);
      let msgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(msgs, markerA), 1, 'already-applied reply was replayed again after Node restart');
      const startedCountAfterIdleRestart = countLogMatches(nodeLog, startedRe);
      checkEqual(startedCountAfterIdleRestart, startedCountBefore, 'idle agent was auto-started on hello without a pending message');
      const detailAfterRestart = await getAgent(api, agent.id);
      const drv = agentViewOf(detailAfterRestart);
      checkEqual(String(drv.sessionId || ''), sessionId, 'sessionId lost across Node restart');
      check(drv.status !== 'stopped' && drv.status !== 'error', `agent became ${drv.status} after Node restart without pending work`);
      ev(`restart with no pending: no duplicate reply for marker A (count=1); no hub.agent.start sent for idle agent (node "agent started" count stays ${startedCountBefore}); agent.status=${drv.status}, sessionId kept=${sessionId}`);

      // 3) message while node is down, then restart: persisted state.json
      // (stopped + session) forces Hub ensureAwake + replay exactly once.
      await stopNode2();
      const markerB = `F7-${RUN_ID}-pending`;
      await sendBossText(api, data.roomId, markerB);
      const pendingRows = await waitFor('pending delivery while node2 down', async () => {
        const rows = deliveryRowsForAgent(agent.id).filter((r) => !isTerminalDelivery(r.status));
        return rows.length > 0 ? rows : null;
      }, { timeoutMs: 20_000, intervalMs: 200 });
      await sleep(1500);
      msgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(msgs, markerB), 0, 'offline pending message replied before node restart');
      ev(`node2 stopped with pending: delivery seqs=[${pendingRows.map((r) => `${r.seq}:${r.status}`).join(', ')}], no reply yet`);
      await startNode2();
      await waitForReply(api, data.roomId, { marker: markerB, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      await sleep(1800);
      msgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(msgs, markerB), 1, 'pending replay after Node restart not exactly once');
      checkEqual(replyCountForMarker(msgs, markerA), 1, 'old applied reply duplicated after pending replay');
      await waitTurnReplied(api, agent.id, 15_000);
      const rowsFinal = deliveryRowsForAgent(agent.id);
      for (const row of rowsFinal) checkEqual(row.status, 'applied', `delivery seq=${row.seq} not applied after Node restart replay`);
      const maxSeq = Math.max(...rowsFinal.map((r) => Number(r.seq)));
      await waitFor('node state.json lastAppliedSeq advanced', () => {
        const s = readJsonFile(statePath);
        return s && Number(s.lastAppliedSeq || 0) >= maxSeq ? s : null;
      }, { timeoutMs: 8000, intervalMs: 100 });
      const stFinal = readJsonFile(statePath);
      const finalDetail = await getAgent(api, agent.id);
      const fv = agentViewOf(finalDetail);
      checkEqual(String(fv.sessionId || ''), sessionId, 'sessionId changed across Node restart replay');
      checkEqual(fv.status, 'idle', 'agent status after Node restart replay');
      ev(`after restart + replay: marker B replied once (A still once); deliveries=[${rowsFinal.map((r) => `seq=${r.seq}:${r.status}`).join(', ')}]; node state.json lastAppliedSeq=${stFinal.lastAppliedSeq} (max applied seq=${maxSeq}); sessionId kept=${sessionId}`);
      ev('ack-loss short-circuit (seq<=lastAppliedSeq without Hub ack) is left to Go fake-WS tests; this flow proves persisted lastAppliedSeq + no duplicate replay after Node restart');
    },
  },

  F8: {
    id: 'F8',
    title: 'M6.5 Hub restart: pending survives crash; Node reconnect replays once; old idle agent woken with persisted session',
    async run({ ev }) {
      const api = ctx.api;
      check(deliveryHasSeqColumn(), 'S2 schema v8 deliveries.seq column is missing');
      const created = await createLeader(api, { name: 'verify-hub-restart', nodeId: ctx.ids.node2 });
      const data = expectOk(created, 'POST /agents (hub-restart leader on node2)');
      const agent = data.agent;
      recordAgentToken(agent.id, data.token);
      expectOk(await api.post(`/api/v1/agents/${agent.id}/start`, {}), 'start hub-restart leader');
      const idleDetail = await waitAgentReadySession(api, agent.id, opts.timeoutMs);
      const sessionId = String(agentViewOf(idleDetail).sessionId || '');
      const statePath = nodeStatePath(dirs.node2Data, agent.id);
      const hubPidBefore = procs.hub.pid;

      await stopNode2();
      const marker = `F8-${RUN_ID}-hubrestart`;
      await sendBossText(api, data.roomId, marker);
      const pendingRows = await waitFor('pending delivery before hub crash', async () => {
        const rows = deliveryRowsForAgent(agent.id).filter((r) => !isTerminalDelivery(r.status));
        return rows.length > 0 ? rows : null;
      }, { timeoutMs: 20_000, intervalMs: 200 });
      const pendingIDs = pendingRows.map((r) => r.id);
      await sleep(1200);
      let msgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(msgs, marker), 0, 'offline agent replied before hub restart');
      ev(`pre-crash: node2 stopped; pending delivery ids=[${pendingIDs.join(', ')}] statuses=[${pendingRows.map((r) => r.status).join(', ')}]; no reply; agent.status=idle; sessionId=${sessionId}`);

      const newHub = await restartHub(ctx.binPath, { hard: true });
      check(newHub.pid !== hubPidBefore, 'hub pid did not change across restart');
      ev(`hub hard-killed (old pid ${hubPidBefore}) → restarted same data-dir/port (new pid ${newHub.pid}); existing boss token accepted (no new token printed)`);

      await startNode2();
      ev('node2 reconnected after hub restart with persisted node.json + state.json');
      const reply = await waitForReply(api, data.roomId, { marker, authorKind: 'leader', timeoutMs: opts.timeoutMs });
      // Wait for every pre-crash pending row to reach applied (the replay
      // wakes the old agent, runs the turn and acks the delivery
      // asynchronously). Then let the state settle and prove exactly-once:
      // note the fake runtime echoes the delivery envelope, and after a Hub
      // restart the first delivery carries the instruction-refresh block
      // (8-T3), so its room_say result exceeds the 1KB inline cap and the
      // node-local tool-output relay bounds the turn completion.
      const afterRows = await waitFor('pre-crash pending deliveries applied after replay', async () => {
        const rows = pendingIDs.map((id) => deliveryById(id)).filter(Boolean);
        if (rows.length !== pendingIDs.length) return null;
        return rows.every((r) => r.status === 'applied') ? rows : null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 200 });
      await sleep(1500);
      msgs = await getMessages(api, data.roomId);
      checkEqual(replyCountForMarker(msgs, marker), 1, 'pending delivery not replayed exactly once after hub restart');
      const afterRowsFinal = pendingIDs.map((id) => deliveryById(id)).filter(Boolean);
      checkEqual(afterRowsFinal.length, pendingIDs.length, 'pending delivery rows disappeared across hub restart');
      for (const row of afterRowsFinal) checkEqual(row.status, 'applied', `pre-crash pending delivery ${row.id} not applied after replay (status=${row.status})`);
      await waitTurnReplied(api, agent.id, 15_000);
      const finalDetail = await getAgent(api, agent.id);
      const fv = agentViewOf(finalDetail);
      checkEqual(String(fv.sessionId || ''), sessionId, 'sessionId changed across hub restart replay');
      checkEqual(fv.status, 'idle', 'old idle agent status after hub restart replay');
      check(fv.processState === 'active' || fv.processState === 'sleeping', `old idle agent not woken (processState=${fv.processState || '(empty)'}) after pending replay`);
      const stFinal = readJsonFile(statePath);
      check(stFinal && Number(stFinal.lastAppliedSeq || 0) >= 1, `node state.json lastAppliedSeq not persisted after replay: ${JSON.stringify(stFinal)}`);
      ev(`post-restart replay: reply once seq=${reply.seq} "${short(messageText(reply))}"; pre-crash pending all applied (${afterRows.map((r) => `${r.id}:${r.status}`).join(', ')}); idle agent woken with same session ${sessionId}; processState=${fv.processState}; lastAppliedSeq=${stFinal.lastAppliedSeq}`);

      await waitFor('local node WS reconnected to restarted hub', () => {
        const out = procs.hub.output || '';
        return new RegExp(`node websocket connected[^\\n]*${escapeRegExp(ctx.ids.local)}`).test(out);
      }, { timeoutMs: 15_000, intervalMs: 150 });
      ev('auto-started local node reconnected to restarted hub (same local node id)');
    },
  },

  F9: {
    id: 'F9',
    title: 'M6.6 Node revoke: live node exits on hub.node.revoked; node agents stopped, pending resolved, revoked token rejected',
    async run({ ev }) {
      const api = ctx.api;

      // -- live revoke (node4): hub.node.revoked → process exits; token dead --
      check(!procs.node4.exited, 'node4 must be running before the live revoke check');
      expectOk(await api.request('DELETE', `/api/v1/nodes/${ctx.ids.node4}`), 'DELETE /nodes/node4 (live revoke)');
      await waitFor('node4 process exits after hub.node.revoked', () => procs.node4.exited || null, { timeoutMs: 15_000, intervalMs: 150 });
      const n4 = await getNode(api, ctx.ids.node4);
      checkEqual(n4.status, 'revoked', 'node4 status after revoke');
      checkEqual(await wsHandshakeStatus(ctx.port, ctx.tokens.node4), 401, 'revoked node4 token WS handshake');
      ev(`live revoke node4: hub.node.revoked → node4 process exited (code=${procs.node4.exitCode}); status=${n4.status}; revoked token WS handshake 401`);

      // -- node2 revoke with non-terminal agents + pending deliveries ------
      const createdA = expectOk(await createLeader(api, { name: 'verify-revoke-a', nodeId: ctx.ids.node2 }), 'create revoke leader A');
      const createdB = expectOk(await createLeader(api, { name: 'verify-revoke-b', nodeId: ctx.ids.node2 }), 'create revoke leader B');
      const agents = [createdA.agent, createdB.agent];
      const rooms = { [createdA.agent.id]: createdA.roomId, [createdB.agent.id]: createdB.roomId };
      const sessions = {};
      for (const a of agents) {
        expectOk(await api.post(`/api/v1/agents/${a.id}/start`, {}), `start revoke agent ${a.id}`);
        const idle = await waitAgentReadySession(api, a.id, opts.timeoutMs);
        sessions[a.id] = String(agentViewOf(idle).sessionId || '');
      }
      ev(`two active leaders on node2: ${agents.map((a) => `${a.id}(session=${sessions[a.id]})`).join(', ')}`);

      await stopNode2();
      ev('node2 stopped (still registered) to build pending deliveries before revoke');
      const markers = {};
      for (const [i, a] of agents.entries()) {
        markers[a.id] = `F9-${RUN_ID}-pending-${i === 0 ? 'A' : 'B'}`;
        await sendBossText(api, rooms[a.id], markers[a.id]);
      }
      const pendingBefore = {};
      for (const a of agents) {
        pendingBefore[a.id] = await waitFor(`pending delivery for revoke agent ${a.id}`, async () => {
          const rows = deliveryRowsForAgent(a.id).filter((r) => !isTerminalDelivery(r.status));
          return rows.length > 0 ? rows : null;
        }, { timeoutMs: 20_000, intervalMs: 200 });
      }
      ev(`pending built while node2 offline: ${agents.map((a) => `${a.id}=[${pendingBefore[a.id].map((r) => `${r.id}:${r.status}`).join(',')}]`).join('; ')}`);

      expectOk(await api.request('DELETE', `/api/v1/nodes/${ctx.ids.node2}`), 'DELETE /nodes/node2 (revoke with pending)');
      const n2 = await waitFor('node2 status revoked', async () => {
        const n = await getNode(api, ctx.ids.node2);
        return n.status === 'revoked' ? n : null;
      }, { timeoutMs: 10_000, intervalMs: 150 });
      ev(`node2 revoked: status=${n2.status}`);

      for (const a of agents) {
        const stopped = await waitFor(`revoke agent ${a.id} → stopped`, async () => {
          const d = await getAgent(api, a.id);
          return agentViewOf(d).status === 'stopped' ? d : null;
        }, { timeoutMs: 15_000, intervalMs: 150 });
        const av = agentViewOf(stopped);
        checkEqual(String(av.sessionId || ''), sessions[a.id], `revoked node agent ${a.id} lost sessionId`);
        if (av.processState) checkEqual(av.processState, 'stopped', `revoked node agent ${a.id} processState`);
        ev(`agent ${a.id} on revoked node2 → status=stopped, sessionId kept=${av.sessionId}, processState=${av.processState || '(not projected)'}, sessionState=${av.sessionState || '(not projected)'}`);
      }
      await sleep(1200);
      for (const a of agents) {
        const post = await waitFor(`post-revoke pending rows resolved for ${a.id}`, async () => {
          const rows = deliveryRowsForAgent(a.id);
          return rows.every((r) => isTerminalDelivery(r.status)) ? rows : null;
        }, { timeoutMs: 15_000, intervalMs: 200 });
        for (const r of post) check(r.status !== 'applied', `revoked pending delivery ${r.id} was applied`);
        ev(`pending for ${a.id} after revoke: [${post.map((r) => `${r.id}:${r.status}`).join(', ') || 'none'}]`);
        const msgs = await getMessages(api, rooms[a.id]);
        checkEqual(replyCountForMarker(msgs, markers[a.id]), 0, `revoked node agent ${a.id} replied after revoke`);
      }
      checkEqual(await wsHandshakeStatus(ctx.port, ctx.tokens.node2), 401, 'revoked node2 token WS handshake');
      const revokedRun = makeProc('node2-revoked', ctx.binPath, ['node', 'run', '--data-dir', dirs.node2Data], {
        env: childEnv({ AG_NODE_WORKSPACE_ROOT: dirs.node2Ws }),
        logName: 'node2-revoked.log',
      });
      const revokedExit = await Promise.race([revokedRun.exitPromise, sleep(25_000).then(() => null)]);
      if (!revokedExit) {
        await revokedRun.stop(2000);
        throw new CheckError('revoked node2 process did not exit within 25s (it must be rejected at token auth)');
      }
      const revokedRejected = /401|UNAUTHORIZED|invalid node token/i.test(revokedRun.output);
      check(revokedExit.code !== 0 || revokedRejected, `revoked node2 run should fail token auth, got code=${revokedExit.code} output=${short(revokedRun.output, 200)}`);
      ev(`revoked node2 process cannot reconnect: "node run" exited code=${revokedExit.code} (${revokedRejected ? '401 UNAUTHORIZED / invalid node token' : 'nonzero auth failure'}); WS handshake 401`);
    },
  },

  F10: {
    id: 'F10',
    title: 'M6-F10 hub-only collaboration: no node↔node frame/address or dial; cross-node leader↔niuma still routes only through hub',
    async run({ ev }) {
      const api = ctx.api;
      // -- static boundary: protocol + node code have no node-to-node link --
      const nodewireSrc = fs.readFileSync(path.join(repoRoot, 'internal/nodewire/nodewire.go'), 'utf8');
      const frameTypes = [...nodewireSrc.matchAll(/Type\w+\s*=\s*"([^"]+)"/g)].map((m) => m[1]);
      check(frameTypes.length >= 8, `expected >=8 nodewire frame types, found ${frameTypes.length}`);
      for (const ft of frameTypes) {
        check(/^(node|hub)\./.test(ft), `unexpected nodewire frame type "${ft}" (must be node.→hub or hub.→node)`);
        check(!/peer|p2p|node2node|direct|relay|forward/i.test(ft), `nodewire exposes a node-to-node style frame "${ft}"`);
      }
      const protocolSrc = fs.readFileSync(path.join(repoRoot, 'internal/protocol/protocol.go'), 'utf8');
      const specBlock = [
        (protocolSrc.match(/type AgentSpec struct \{[\s\S]*?\n\}/) || [''])[0],
        (nodewireSrc.match(/type AgentSpec struct \{[\s\S]*?\n\}/) || [''])[0],
      ].join('\n');
      check(specBlock.trim().length > 0, 'AgentSpec struct not found in protocol/nodewire source');
      check(!/json:"[^"]*(node(?:url|addr|host|endpoint)|peer|p2p|othernode|targetnode)[^"]*"/i.test(specBlock),
        'AgentSpec carries a node/peer address field');
      const nodeFiles = fs.readdirSync(path.join(repoRoot, 'internal/node')).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'));
      let dialSites = 0;
      for (const f of nodeFiles) {
        const text = fs.readFileSync(path.join(repoRoot, 'internal/node', f), 'utf8');
        dialSites += (text.match(/websocket\.Dial\(/g) || []).length;
      }
      checkEqual(dialSites, 1, 'node package must have exactly one outbound WebSocket dial (to its Hub)');
      const wsSrc = fs.readFileSync(path.join(repoRoot, 'internal/node/ws.go'), 'utf8');
      check(/nodeWSURL\(cfg\.HubURL\)/.test(wsSrc), 'node WS dial is not derived from cfg.HubURL');
      ev(`static: nodewire frame types=[${[...new Set(frameTypes)].sort().join(', ')}] (only node.→hub / hub.→node); AgentSpec has no node/peer address field; internal/node has exactly 1 websocket.Dial, targeting cfg.HubURL`);

      // -- live cross-node collaboration: leader on local node, niuma on node5
      // (distinct node), both talk only through the shared office on the Hub.
      const nodes = await listNodes(api);
      const isOnline = (id) => {
        const n = nodes.find((x) => x.id === id);
        return Boolean(n && n.status === 'online');
      };
      const leaderNodeId = ctx.ids.local;
      const niumaNodeId = isOnline(ctx.ids.node5) ? ctx.ids.node5 : ctx.ids.local;
      check(leaderNodeId !== niumaNodeId, 'F10 needs a second online fake-runtime node (node5) distinct from local');
      const created = expectOk(await createLeader(api, { name: 'verify-f10-hubcollab', nodeId: leaderNodeId }), 'create F10 leader on local node');
      const leader = created.agent;
      recordAgentToken(leader.id, created.token);
      expectOk(await api.post(`/api/v1/agents/${leader.id}/start`, {}), 'start F10 leader');
      await waitAgentIdle(api, leader.id, opts.timeoutMs);
      const spawned = await mcpTool(ctx.base, created.token, 'worker_spawn', {
        name: 'verify-f10-hubniuma', prompt: '验证跨节点经 Hub 协作。', nodeId: niumaNodeId,
      });
      const niuma = spawned.agent;
      check(niuma && niuma.id, 'F10 worker_spawn missing agent');
      checkEqual(niuma.nodeId, niumaNodeId, 'F10 niuma nodeId');
      await waitAgentIdle(api, niuma.id, opts.timeoutMs);
      ev(`cross-node placement: leader ${leader.id}→${leaderNodeId} (local), niuma ${niuma.id}→${niumaNodeId} (node5); distinct nodes`);

      const marker = `F10-${RUN_ID}-hubonly`;
      const officeRoomId = spawned.roomId;
      await mcpTool(ctx.base, created.token, 'room_enter', { roomId: officeRoomId });
      const readBefore = await mcpTool(ctx.base, created.token, 'room_read', { roomId: officeRoomId, limit: 100 });
      checkEqual(Number(readBefore.latestSeq || 0), 0, 'F10 shared office should start fresh');
      await mcpTool(ctx.base, created.token, 'room_say', {
        roomId: officeRoomId,
        messages: [{ kind: 'text', content: [marker] }],
      });
      const reply = await waitFor('F10 niuma reply in shared office via hub', async () => {
        const read = await mcpTool(ctx.base, created.token, 'room_read', { roomId: officeRoomId, limit: 100 });
        const msgs = read.messages || [];
        return msgs.find((m) => m.authorId === niuma.id && m.authorKind === 'niuma'
          && messageText(m).includes(marker) && messageText(m).includes('收到:')) || null;
      }, { timeoutMs: opts.timeoutMs, intervalMs: 400 });
      ev(`leader(local)→office(room ${officeRoomId})→hub→niuma(node5)→fake reply seq=${reply.seq}→hub room; no node↔node hop needed`);

      expectOk(await api.post(`/api/v1/agents/${niuma.id}/stop`, {}), 'stop F10 niuma');
      expectOk(await api.post(`/api/v1/agents/${leader.id}/stop`, {}), 'stop F10 leader');
      ev('F10 agents stopped after evidence collected');
    },
  },

  F11: {
    id: 'F11',
    title: 'M6.3b/F11 code boundary: hub has no repo/worktree/workspaces/agent-runtime dir; metadata/knowledge/board live read; node owns workspace',
    async run({ ev }) {
      const api = ctx.api;
      const created = await createLeader(api, { name: 'verify-f11-boundary' });
      const data = expectOk(created, 'POST /agents (F11 boundary leader, default local node)');
      const leader = data.agent;
      recordAgentToken(leader.id, data.token);
      checkEqual(leader.nodeId, ctx.ids.local, 'F11 leader default node');

      // Current project/issue write contract (docs/collaboration.md 项目类权限;
      // internal/app/tools_work.go): project_create / issue_create are CoS-only
      // MCP tools (Leader/Niuma get TOOL_FORBIDDEN; Boss writes via HTTP).
      // Create the singleton CoS on the local node with the fake runtime,
      // without starting it: POST /api/v1/cos returns the one-time agent token
      // that authenticates the MCP calls.
      const cosResp = await api.post('/api/v1/cos', { runtime: 'fake', name: `verify-f11-cos-${RUN_ID}` });
      const cos = expectOk(cosResp, 'POST /api/v1/cos (F11 CoS for CoS-only project_create/issue_create)');
      check(cos.agent && cos.agent.id, 'POST /cos response missing cos agent');
      check(typeof cos.token === 'string' && cos.token.length > 0, 'POST /cos response missing one-time agent token');
      checkEqual(cos.agent.role, 'cos', 'F11 created singleton role');
      ev(`CoS ${cos.agent.id} created on ${cos.agent.nodeId || '(default)'} (not started); leader ${leader.id} on local node`);
      const projName = `F11 边界项目 ${RUN_ID}`;
      const project = await mcpTool(ctx.base, cos.token, 'project_create', { name: projName, description: 'metadata only; no repo clone/worktree' });
      check(project && project.id, 'project_create did not return project id');
      ev(`project ${project.id} created via CoS MCP project_create (metadata-only)`);
      const issue = await mcpTool(ctx.base, cos.token, 'issue_create', {
        projectId: project.id, title: `F11 边界issue ${RUN_ID}`, goal: '验证 Hub 不持有 repo/worktree', frame: 'Hub 数据目录无 repo/worktree/agent runtime',
      });
      check(issue && issue.id, 'issue_create did not return issue id');
      expectOk(await api.patch(`/api/v1/agents/${leader.id}/config`, { defaultProjectId: project.id }), 'PATCH defaultProjectId');
      ev(`leader defaultProjectId=${project.id}; issue ${issue.id} created`);

      expectOk(await api.post(`/api/v1/agents/${leader.id}/start`, {}), 'start F11 leader');
      await waitAgentIdle(api, leader.id, opts.timeoutMs);
      const dirsEv = agentDirsEvidence(leader.id, 'local');
      await waitFor('node-side local workspace for F11 leader', () => dirExists(dirsEv.workspace), { timeoutMs: 15_000, intervalMs: 100 });
      await waitFor('node-side runtime dir for F11 leader', () => dirExists(dirsEv.nodeRuntime), { timeoutMs: 15_000, intervalMs: 100 });
      check(!dirExists(dirsEv.hubRuntime), `hub created a per-agent runtime dir: ${dirsEv.hubRuntime}`);
      ev(`node local workspace ${dirsEv.workspace} + node runtime dir ${dirsEv.nodeRuntime} exist; hub agents/${leader.id} dir absent`);

      // write knowledge (project root: Leader/CoS writable) + a project board
      // (whiteboards are project-level .board.jsonl docs under the project
      // knowledge root; board_edit is CoS/Leader writable; the retired
      // block_insert/issue-board tools and /boards/{issueId} route are gone
      // per docs/architecture.md "旧 issue 白板已移除").
      const kbMarker = `F11-kb-${RUN_ID}`;
      await mcpTool(ctx.base, data.token, 'knowledge_write', { root: 'project', projectId: project.id, path: 'design/api.md', content: `# API\n\n${kbMarker}\n` });
      const blockMarker = `F11-board-${RUN_ID}`;
      const boardRel = `boards/f11-${RUN_ID}.board.jsonl`;
      const boardEdit = await mcpTool(ctx.base, data.token, 'board_edit', {
        projectId: project.id, path: boardRel,
        ops: [{ op: 'insert', type: 'markdown', text: blockMarker }],
      });
      check(Array.isArray(boardEdit.changed) && boardEdit.changed.length === 1,
        `board_edit did not create exactly one board node: ${short(JSON.stringify(boardEdit))}`);
      checkEqual(boardEdit.changed[0].text, blockMarker, 'board_edit inserted node text');
      ev(`leader MCP writes: knowledge project:${project.id}:design/api.md, whiteboard ${boardRel} (1 node)`);

      // hub data dir boundary: only control-plane files + metadata/knowledge/board
      const tree = walkRel(dirs.hubData);
      const bad = [];
      for (const { rel } of tree) {
        const parts = rel.split('/');
        const name = parts[parts.length - 1];
        if (rel === '.git' || rel.startsWith('.git/')) continue; // hub's own auto-git repo
        if (name === '.git') bad.push(`${rel} (nested git repo)`);
        if (name === 'workspaces' || name === 'wt' || name === 'repo') bad.push(`${rel} (workspace artifact)`);
        if (rel === 'boards' || rel.startsWith('boards/')) bad.push(`${rel} (legacy boards root)`);
        if (rel === `agents/${leader.id}` || rel.startsWith(`agents/${leader.id}/`)) bad.push(`${rel} (hub agent runtime dir)`);
      }
      check(bad.length === 0, `hub data dir violates F11 boundary: ${bad.slice(0, 8).join('; ')}`);
      const agentEntries = fs.readdirSync(path.join(dirs.hubData, 'agents'), { withFileTypes: true });
      const dirEntries = agentEntries.filter((e) => e.isDirectory()).map((e) => e.name);
      checkEqual(dirEntries.length, 0, `hub agents/ contains directories (runtime state on hub): ${dirEntries.join(', ')}`);
      check(agentEntries.some((e) => e.name === `${leader.id}.json`), 'hub agents/<id>.json identity token file missing');
      ev(`hub boundary walk (${tree.length} entries): no nested .git/repo/worktree/workspaces/wt/legacy boards/; hub agents/=[${agentEntries.map((e) => e.name).join(', ')}] (token files only); root .git is hub's own auto-git`);

      const kbPath = path.join(dirs.hubData, 'projects', project.id, 'knowledge', 'design', 'api.md');
      const boardPath = path.join(dirs.hubData, 'projects', project.id, 'knowledge', ...boardRel.split('/'));
      check(fs.existsSync(kbPath) && fs.readFileSync(kbPath, 'utf8').includes(kbMarker), `project knowledge file missing/marker absent: ${kbPath}`);
      check(fs.existsSync(boardPath) && fs.readFileSync(boardPath, 'utf8').includes(blockMarker), `project board file missing/marker absent: ${boardPath}`);
      ev(`metadata files under hub projects/: knowledge=${path.relative(dirs.hubData, kbPath)}, board=${path.relative(dirs.hubData, boardPath)}`);

      // readable through boss read APIs
      const proj = expectOk(await api.get(`/api/v1/projects/${project.id}`), 'GET /projects/{id}');
      checkEqual(proj.project && proj.project.name, projName, 'project metadata name');
      check((proj.issues || []).some((r) => r.id === issue.id), 'project detail missing issue');
      ev(`GET /projects/${project.id} → 200 project "${proj.project.name}" with issue ${issue.id}`);
      const ktree = expectOk(await api.get(`/api/v1/projects/${project.id}/knowledge/tree`), 'GET knowledge/tree');
      check((ktree.files || []).some((f) => String(f.path).endsWith('design/api.md')), 'knowledge tree missing design/api.md');
      check((ktree.files || []).some((f) => String(f.path) === boardRel), `knowledge tree missing project board ${boardRel}`);
      const kfile = expectOk(await api.get(`/api/v1/projects/${project.id}/knowledge/file?path=${encodeURIComponent('design/api.md')}`), 'GET knowledge/file');
      check(String(kfile.content || '').includes(kbMarker), 'knowledge file API content missing marker');
      ev(`GET knowledge tree/file → 200 (${(ktree.files || []).length} file(s), content has marker)`);
      const board = expectOk(await api.get(`/api/v1/projects/${project.id}/board?path=${encodeURIComponent(boardRel)}`), 'GET /projects/{id}/board');
      check((board.nodes || []).some((n) => String(n.text || '').includes(blockMarker)), 'board API payload missing block marker');
      ev(`GET /projects/${project.id}/board?path=${boardRel} → 200, ${(board.nodes || []).length} node(s), payload contains block marker`);

      const detailRaw = JSON.stringify(await getAgent(api, leader.id));
      check(!/"workspace"\s*:/.test(detailRaw) && !/"worktree"\s*:/.test(detailRaw) && !/"branch"\s*:/.test(detailRaw),
        'agent detail still exposes hub workspace/worktree/branch binding');
      ev('GET /agents/{id} exposes no hub workspace/worktree/branch binding');
      expectOk(await api.post(`/api/v1/agents/${leader.id}/stop`, {}), 'stop F11 leader');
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
  d.node5 = readTail(path.join(logsDir, 'node5.log'), 15);
  if (fs.existsSync(path.join(logsDir, 'node2-revoked.log'))) {
    d.node2Revoked = readTail(path.join(logsDir, 'node2-revoked.log'), 10);
  }
  return d;
}

function printDiagnostics() {
  const d = diagnostics();
  say('\n--- diagnostics (log tails) ---');
  say(`hub (${path.join(logsDir, 'hub.log')}):\n${d.hub || '(empty)'}`);
  say(`local node (${path.join(dirs.hubData, 'logs', 'node.log')}):\n${d.localNode || '(empty)'}`);
  say(`node2 (${path.join(logsDir, 'node2.log')}):\n${d.node2 || '(empty)'}`);
  say(`node4 (${path.join(logsDir, 'node4.log')}):\n${d.node4 || '(empty)'}`);
  say(`node5 (${path.join(logsDir, 'node5.log')}):\n${d.node5 || '(empty)'}`);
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
  // Stop every independently started node first (hub stop also kills its local
  // node). Iterating procs covers restarted nodes and the revoked-node probe.
  for (const [name, p] of Object.entries(procs)) {
    if (name === 'hub' || name === 'build' || !p) continue;
    if (!p.exited) {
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
  say('M6 headless distributed flow harness (M6-F1..F11)');
  say(`repo: ${repoRoot}`);
  say(`run:  ${runDir}`);
  say(`flows: ${opts.flows.join(', ')}`);
  if (opts.runPending) say('mode: --run-pending (pending flows are exercised, not skipped)');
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
    await joinAndRunNode5Sleep();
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
      if (!def) {
        results.push({ id, title: '(unknown flow)', status: 'SKIP', durationMs: 0, evidence: [], reason: `unknown flow id ${id}` });
        say(`┌─ ${id}: (unknown flow)`);
        say(`└─ ${id} SKIP (unknown flow id)`);
        say('');
        continue;
      }
      const isPending = Boolean(def.pending) && !opts.runPending;
      say(`┌─ ${id}: ${def.title}${def.pending ? ` [pending ${def.pending}]` : ''}`);
      if (isPending) {
        const reason = `pending ${def.pending}: implementation slice not landed/verified yet (use --run-pending to exercise)`;
        results.push({ id, title: def.title, status: 'SKIP', durationMs: 0, evidence: [], pending: def.pending, reason });
        say(`└─ ${id} SKIP (${reason})`);
        say('');
        continue;
      }
      const evidence = [];
      const ev = (line) => {
        evidence.push(line);
        if (opts.verbose) say(`  [${id}] ${line}`);
      };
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
  const skipped = results.filter((r) => r.status === 'SKIP').length;
  const ok = !setupError && failed === 0 && results.length === opts.flows.length;
  const complete = ok && skipped === 0;

  // ----- final report -----------------------------------------------------
  say('════════════════════════════════════════════════════════════════════');
  say('SUMMARY');
  say(`binary:  ${ctx.binPath} [${built.how}]`);
  say(`hub:     ${ctx.base || '(not started)'}  data: ${dirs.hubData}`);
  say(`nodes:   local=${ctx.ids.local || '-'}  node2=${ctx.ids.node2 || '-'}  node3(offline)=${ctx.ids.node3 || '-'}  node4(nofake)=${ctx.ids.node4 || '-'}  node5(sleep)=${ctx.ids.node5 || '-'}`);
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
      if (r.status === 'SKIP') say(`  – ${r.reason || 'skipped'}`);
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
  if (skipped > 0) {
    say(`PENDING (not counted as PASS): ${results.filter((r) => r.status === 'SKIP').map((r) => `${r.id}${r.pending ? `(${r.pending})` : ''}`).join(', ')}`);
  }
  const resultText = setupError
    ? 'SETUP FAILED'
    : failed > 0
      ? `${failed} FAILED / ${passed} PASSED / ${skipped} SKIPPED`
      : skipped > 0
        ? `${passed} PASSED / ${skipped} SKIPPED (NOT complete — pending flows not run)`
        : 'ALL PASS';
  say(`RESULT: ${resultText} (${((Date.now() - startedMs) / 1000).toFixed(1)}s)`);

  // Keep failures (and --keep) for evidence; clean successful runs.
  const keepDir = opts.keep || !ok || cleanupResult.remaining.length > 0;
  const report = {
    ok, phase: setupError ? 'setup' : 'flows', startedAt, finishedAt: new Date().toISOString(), runDir, repoRoot,
    complete, passed, failed, skipped,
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
  if (failed > 0) return 1;
  if (opts.strict && skipped > 0) return 1;
  return 0;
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
