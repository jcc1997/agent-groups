#!/usr/bin/env node
// M6.7 cross-machine acceptance: Mac Hub ↔ remote Linux ag-node over a real
// SSH reverse tunnel (same loopback port both ends).
//
//   ssh -N -R <P>:127.0.0.1:<P> cloud
//
// The Hub listens on 127.0.0.1:<P> on this machine. The remote Linux host
// reaches it at its own 127.0.0.1:<P>, so both the Node WebSocket
// (`--hub http://127.0.0.1:<P>`) and the agent's MCP URL
// (`http://127.0.0.1:<P>/mcp`, built by the Hub from its host/port) traverse the
// tunnel. All agent execution happens on the remote node (fake runtime enabled
// ONLY there); this script asserts remote workspace/state/log evidence and the
// absence of hub/local-node runtime dirs.
//
// Usage:
//   node test/distributed/cross-machine.mjs --port 46321 --keep --timeout 40 --verbose
//
// No third-party dependencies. Temp data lives under /tmp/ag-cross-*; old
// /tmp/ag-s4 and /tmp/ag-flow-* are never touched.
import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import net from 'node:net';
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
  sleep,
  sqliteRows,
  waitFor,
} from './lib.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '../..');
const TMP_BASE = fs.existsSync('/tmp') ? '/tmp' : os.tmpdir();

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------

function usage() {
  return [
    'Usage: node test/distributed/cross-machine.mjs [options]',
    '',
    'Options:',
    '  --ssh-host <host>      SSH destination for the remote Linux node (default: cloud)',
    '  --remote-node <path>   node binary path on the remote host',
    '                         (default: /root/.local/share/fnm/aliases/default/bin/node)',
    '  --port <n>             loopback port for Hub + SSH reverse tunnel (30000-39999; default auto)',
    '  --timeout <sec>        per-wait timeout (default 40)',
    '  --idle-ttl-ms <ms>     AG_NODE_IDLE_TTL_MS for the remote node (default 1500)',
    '  --hub-bin <path>       use an existing darwin/local hub binary (skip go build)',
    '  --node-bin <path>      use an existing linux/amd64 node binary (skip cross go build)',
    '  --remote-dir <path>    remote temp dir (default: /tmp/ag-cross-<runid>-node)',
    '  --keep                 keep local + remote temp dirs after success',
    '  --verbose              stream evidence while steps run',
    '  --report <path>        also write the JSON report to this path',
    '  --help                 show this help',
  ].join('\n');
}

function parseArgs(argv) {
  const opts = {
    sshHost: 'cloud',
    remoteNode: '/root/.local/share/fnm/aliases/default/bin/node',
    port: 0,
    timeoutMs: 40_000,
    idleTtlMs: 1500,
    hubBin: '',
    nodeBin: '',
    remoteDir: '',
    keep: process.env.DIST_KEEP === '1',
    verbose: process.env.DIST_VERBOSE === '1',
    report: '',
  };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === '--help' || a === '-h') opts.help = true;
    else if (a === '--ssh-host') opts.sshHost = argv[++i] || '';
    else if (a === '--remote-node') opts.remoteNode = argv[++i] || '';
    else if (a === '--port') opts.port = Number(argv[++i] || 0);
    else if (a === '--timeout') opts.timeoutMs = Number(argv[++i]) * 1000;
    else if (a === '--idle-ttl-ms') opts.idleTtlMs = Number(argv[++i]);
    else if (a === '--hub-bin') opts.hubBin = argv[++i] || '';
    else if (a === '--node-bin') opts.nodeBin = argv[++i] || '';
    else if (a === '--remote-dir') opts.remoteDir = argv[++i] || '';
    else if (a === '--keep') opts.keep = true;
    else if (a === '--verbose') opts.verbose = true;
    else if (a === '--report') opts.report = argv[++i] || '';
    else throw new Error(`unknown option: ${a}\n\n${usage()}`);
  }
  if (opts.help) return opts;
  if (!Number.isFinite(opts.timeoutMs) || opts.timeoutMs < 2000) throw new Error('invalid --timeout');
  if (!Number.isFinite(opts.idleTtlMs) || opts.idleTtlMs < 100) throw new Error('invalid --idle-ttl-ms');
  if (opts.port && (opts.port < 1024 || opts.port > 65535)) throw new Error('invalid --port');
  return opts;
}

const opts = parseArgs(process.argv.slice(2));
if (opts.help) {
  console.log(usage());
  process.exit(0);
}

// ---------------------------------------------------------------------------
// Output + generic helpers
// ---------------------------------------------------------------------------

function say(line = '') { console.log(line); }
function warn(line) { console.error(line); }

function shq(value) {
  return `'${String(value).replace(/'/g, `'\\''`)}'`;
}

function escapeRegExp(s) {
  return String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function short(text, max = 160) {
  const s = String(text == null ? '' : text).replace(/\s+/g, ' ').trim();
  return s.length > max ? `${s.slice(0, max)}…` : s;
}

function sanitize(text) {
  return String(text == null ? '' : text)
    .replace(/token=[A-Za-z0-9_-]+/g, 'token=<redacted>')
    .replace(/\bag[abcn]_[A-Za-z0-9_-]{12,}/g, '<token>');
}

function safeLine(line, max = 220) {
  return short(sanitize(line), max);
}

function sha16(file) {
  return crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex').slice(0, 16);
}

function sqlLit(value) {
  return `'${String(value).replace(/'/g, "''")}'`;
}

const runDir = fs.mkdtempSync(path.join(TMP_BASE, 'ag-cross-'));
const logsDir = path.join(runDir, 'logs');
fs.mkdirSync(logsDir, { recursive: true });
const stamp = path.basename(runDir).replace(/^ag-cross-/, '');
const remoteDir = opts.remoteDir || `${TMP_BASE.replace(/\/+$/, '')}/ag-cross-${stamp}-node`;
if (!remoteDir.startsWith('/tmp/ag-cross-')) throw new Error(`remote dir must be a new /tmp/ag-cross-* path: ${remoteDir}`);

const state = {
  runDir,
  logsDir,
  remoteDir,
  port: 0,
  base: '',
  token: '',
  api: null,
  hub: null,
  tunnel: null,
  hubBin: '',
  nodeBin: '',
  build: {},
  localInfo: {},
  remoteInfo: {},
  localNode: null,
  remoteNode: null,
  remoteNodeId: '',
  nodes: [],
  agentId: '',
  roomId: '',
  sessionId: '',
  markers: {},
  messages: {},
  cleanup: { notes: [], remainingLocal: [], remainingRemote: [] },
};

function childEnv(extra = {}) {
  return {
    ...process.env,
    AG_HOME: path.join(runDir, 'unused-hub-home'),
    AG_NODE_HOME: path.join(runDir, 'unused-node-home'),
    AG_NODE_WORKSPACE_ROOT: path.join(runDir, 'local-ws'),
    AG_FAKE_REPLY_TEMPLATE: '',
    ...extra,
  };
}

// Capture a short-lived local command (go build, scp, uname, file...).
function runCapture(command, args, { env = process.env, cwd = repoRoot, timeoutMs = 180_000, logPath = '' } = {}) {
  return new Promise((resolve) => {
    const child = spawn(command, args, { cwd, env, stdio: ['ignore', 'pipe', 'pipe'] });
    let stdout = '';
    let stderr = '';
    let done = false;
    const timer = setTimeout(() => {
      if (done) return;
      done = true;
      try { child.kill('SIGKILL'); } catch { /* gone */ }
      resolve({ code: -1, signal: 'TIMEOUT', stdout, stderr, timedOut: true });
    }, timeoutMs);
    child.stdout.on('data', (d) => { stdout += d.toString(); });
    child.stderr.on('data', (d) => { stderr += d.toString(); });
    child.on('error', (err) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      resolve({ code: -1, error: err, stdout, stderr });
    });
    child.on('close', (code, signal) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      if (logPath) {
        try { fs.writeFileSync(logPath, `$ ${command} ${args.join(' ')}\n${stdout}${stderr}`); } catch { /* ignore */ }
      }
      resolve({ code: code == null ? -1 : code, signal, stdout, stderr });
    });
  });
}

const SSH_BASE_ARGS = ['-o', 'BatchMode=yes', '-o', 'ConnectTimeout=10', '-o', 'ServerAliveInterval=15', '-o', 'ServerAliveCountMax=6'];

function sshRun(remoteCmd, { timeoutMs = 30_000 } = {}) {
  return runCapture('ssh', [...SSH_BASE_ARGS, opts.sshHost, remoteCmd], { timeoutMs });
}

async function scpUpload(localPath, remotePath) {
  const r = await runCapture('scp', ['-q', ...SSH_BASE_ARGS, localPath, `${opts.sshHost}:${remotePath}`], { timeoutMs: 180_000 });
  if (r.code !== 0) throw new CheckError(`scp ${localPath} → ${remotePath} failed (${r.code}): ${short(r.stderr || r.stdout, 300)}`);
}

// ---------------------------------------------------------------------------
// Hub + SSH tunnel + remote node process lifecycle
// ---------------------------------------------------------------------------

async function localPortFree(port) {
  return new Promise((resolve) => {
    const srv = net.createServer();
    srv.once('error', () => resolve(false));
    srv.listen(port, '127.0.0.1', () => srv.close(() => resolve(true)));
  });
}

async function remotePortFree(port) {
  const py = `import socket\ns=socket.socket()\ns.bind(('127.0.0.1', ${port}))\ns.close()\nprint('free')`;
  const r = await sshRun(`python3 - <<'PY'\n${py}\nPY`, { timeoutMs: 15_000 });
  return r.code === 0 && /free/.test(r.stdout);
}

async function pickPort() {
  if (opts.port) {
    check(await localPortFree(opts.port), `local port ${opts.port} is not free`);
    check(await remotePortFree(opts.port), `remote port ${opts.port} is not free (or python3 probe failed)`);
    return opts.port;
  }
  const candidates = [46321, 46322, 46323, 46327, 46331, 46337];
  for (let i = 0; i < 40; i += 1) candidates.push(30000 + Math.floor(Math.random() * 10000));
  for (const p of candidates) {
    if (!(await localPortFree(p))) continue;
    if (!(await remotePortFree(p))) continue;
    return p;
  }
  throw new CheckError('could not find a free 30000–39999 port that is free on both the local and remote host');
}

async function startHub(bin) {
  state.port = await pickPort();
  state.base = `http://127.0.0.1:${state.port}`;
  const env = childEnv({
    AG_NODE_WORKSPACE_ROOT: path.join(runDir, 'local-ws'),
  });
  // Fake runtime is enabled ONLY on the remote node; the Mac hub + its
  // auto-started local node must not advertise fake.
  delete env.AG_E2E_FAKE_RUNTIME;
  delete env.AG_NODE_IDLE_TTL_MS;
  delete env.GOOS;
  delete env.GOARCH;
  state.hub = new Proc('hub', bin, [
    'hub',
    '--data-dir', path.join(runDir, 'hub-data'),
    '--host', '127.0.0.1',
    '--port', String(state.port),
    '--public-url', state.base,
  ], { cwd: repoRoot, env, logPath: path.join(logsDir, 'hub.log') });
  let m;
  try {
    m = await state.hub.waitForPattern(/[?&]token=([A-Za-z0-9_-]+)/, 45_000, 'hub boss token on stdout');
  } catch (err) {
    throw new CheckError(`hub did not print a boss token; hub.log tail:\n${safeTail(path.join(logsDir, 'hub.log'), 20)}`);
  }
  state.token = m[1];
  state.api = new HttpClient(state.base, state.token);
  await waitFor('local hub /api/v1/health', async () => {
    try {
      const r = await fetch(`${state.base}/api/v1/health`);
      return r.ok;
    } catch { return false; }
  }, { timeoutMs: 20_000, intervalMs: 100 });
  await waitFor('local hub /api/v1/meta (boss token accepted)', async () => {
    const r = await state.api.get('/api/v1/meta');
    return r.status === 200 && r.json && r.json.ok === true ? r : null;
  }, { timeoutMs: 20_000, intervalMs: 150 });
  const health = expectOk(await state.api.get('/api/v1/health'), 'GET /api/v1/health');
  state.localHealth = health;
  say(`hub ready: ${state.base} (pid ${state.hub.pid}); boss token captured, local health started_at=${health.started_at} version=${health.version}`);
}

async function waitLocalAutoNode() {
  // Optional but useful contrast: the hub auto-starts a local Mac node. This
  // node is not used for any test agent; it only proves the local side exists.
  try {
    let cfg = null;
    await waitFor('local auto node.json', () => {
      try {
        const raw = fs.readFileSync(path.join(runDir, 'hub-data-node', 'node.json'), 'utf8');
        cfg = JSON.parse(raw);
        return cfg && cfg.nodeId ? cfg : null;
      } catch { return null; }
    }, { timeoutMs: 20_000, intervalMs: 200 });
    const node = await waitFor(`local auto node ${cfg.nodeId} online`, async () => {
      const r = await state.api.get(`/api/v1/nodes/${cfg.nodeId}`);
      return r.status === 200 && r.data && r.data.node && r.data.node.status === 'online' ? r.data.node : null;
    }, { timeoutMs: 20_000, intervalMs: 250 });
    state.localNode = node;
    state.localNodeId = cfg.nodeId;
    say(`local auto node online: ${node.id} "${node.name}" platform=${node.platform}/${node.arch}`);
  } catch (err) {
    say(`note: local auto node not observed (optional contrast): ${short(err.message, 200)}`);
  }
}

async function startTunnel() {
  const args = [
    '-N',
    '-R', `${state.port}:127.0.0.1:${state.port}`,
    '-o', 'ExitOnForwardFailure=yes',
    ...SSH_BASE_ARGS,
    opts.sshHost,
  ];
  state.tunnel = new Proc('ssh-tunnel', 'ssh', args, {
    cwd: repoRoot,
    env: process.env,
    logPath: path.join(logsDir, 'tunnel.log'),
  });
  // Proof the remote loopback reaches THIS hub: compare the health payload's
  // started_at/version with the local one.
  const remoteHealth = await waitFor('remote 127.0.0.1:<P> → local Hub health via SSH -R tunnel', async () => {
    if (state.tunnel.exited) {
      throw new CheckError(`ssh tunnel exited early (code=${state.tunnel.exitCode}); tunnel.log: ${safeTail(path.join(logsDir, 'tunnel.log'), 8)}`);
    }
    const r = await sshRun(`curl -sS -m 5 http://127.0.0.1:${state.port}/api/v1/health`);
    if (r.code !== 0) return null;
    try {
      const j = JSON.parse(r.stdout);
      const d = j && j.data;
      if (d && d.version === state.localHealth.version && d.started_at === state.localHealth.started_at) return d;
    } catch { /* retry */ }
    return null;
  }, { timeoutMs: 25_000, intervalMs: 500 });
  state.remoteHealth = remoteHealth;
  say(`ssh reverse tunnel up: remote 127.0.0.1:${state.port} → local hub (health started_at matches: ${remoteHealth.started_at})`);
}

async function startRemoteNode() {
  // (Re)start `node run` detached on the remote host; record its PID via pgrep.
  const logPath = path.posix.join(remoteDir, 'node.log');
  const cmd = `cd ${shq(remoteDir)}; AG_E2E_FAKE_RUNTIME=1 AG_FAKE_REPLY_TEMPLATE='' AG_NODE_IDLE_TTL_MS=${Number(opts.idleTtlMs)} nohup ./agent-groups-linux node run --data-dir ${shq(path.posix.join(remoteDir, 'node-data'))} > ${shq(logPath)} 2>&1 < /dev/null & echo $! > ${shq(path.posix.join(remoteDir, 'node.pid'))}; cat ${shq(path.posix.join(remoteDir, 'node.pid'))}`;
  const r = await sshRun(cmd, { timeoutMs: 20_000 });
  if (r.code !== 0) throw new CheckError(`remote node run start failed: ${short(r.stderr || r.stdout, 300)}`);
  return String(r.stdout).trim();
}

async function remoteNodePids() {
  const pattern = `agent-groups-linux[ ]node[ ]run.*${escapeRegExp(remoteDir)}`;
  const r = await sshRun(`pgrep -af ${shq(pattern)} || true`, { timeoutMs: 15_000 });
  return String(r.stdout).split('\n').map((l) => l.trim()).filter(Boolean);
}

async function killRemoteNode() {
  const pidFile = path.posix.join(remoteDir, 'node.pid');
  const pattern = `agent-groups-linux[ ]node[ ]run.*${escapeRegExp(remoteDir)}`;
  await sshRun(`if [ -f ${shq(pidFile)} ]; then kill $(cat ${shq(pidFile)}) 2>/dev/null || true; fi; pkill -f ${shq(pattern)} 2>/dev/null || true; sleep 0.5; pkill -9 -f ${shq(pattern)} 2>/dev/null || true; true`, { timeoutMs: 15_000 });
  await sleep(300);
}

async function cleanupAll() {
  const notes = [];
  // 1) remote node process (ours only; old /tmp/ag-s4 is never matched)
  try {
    const before = await remoteNodePids();
    if (before.length) {
      await killRemoteNode();
      notes.push(`killed remote node pid(s) ${before.map((l) => l.split(/\s+/)[0]).join(',')}`);
    }
  } catch (err) {
    notes.push(`remote cleanup error: ${short(err.message, 160)}`);
  }
  // 2) SSH tunnel
  if (state.tunnel && !state.tunnel.exited) {
    await state.tunnel.stop(2000);
    notes.push(`stopped ssh tunnel (pid ${state.tunnel.pid})`);
  }
  // 3) hub (its SIGTERM handler stops the auto local node via CommandContext)
  if (state.hub && !state.hub.exited) {
    await state.hub.stop(6000);
    notes.push(`stopped hub (pid ${state.hub.pid})`);
  }
  // 4) local stragglers mentioning our unique run dir (e.g. local auto node)
  for (let attempt = 0; attempt < 2; attempt += 1) {
    const leftovers = localRunProcs();
    if (!leftovers.length) break;
    for (const p of leftovers) { try { process.kill(p.pid, 'SIGTERM'); } catch { /* gone */ } }
    await sleep(400);
    for (const p of leftovers) {
      if (alive(p.pid)) { try { process.kill(p.pid, 'SIGKILL'); } catch { /* gone */ } notes.push(`killed local stray pid ${p.pid}`); }
    }
  }
  const remainingLocal = localRunProcs();
  let remainingRemote = [];
  try { remainingRemote = await remoteNodePids(); } catch { /* ssh gone */ }
  state.cleanup = { notes, remainingLocal, remainingRemote };
  return state.cleanup;
}

function localRunProcs() {
  try {
    const raw = execFileSync('ps', ['-axo', 'pid=,command='], { encoding: 'utf8', timeout: 10_000 });
    return raw.split('\n').map((l) => {
      const m = l.match(/^\s*(\d+)\s+(.*)$/);
      return m ? { pid: Number(m[1]), command: m[2] } : null;
    }).filter((p) => p && p.pid !== process.pid && p.command.includes(runDir));
  } catch { return []; }
}

function alive(pid) {
  try { process.kill(pid, 0); return true; } catch { return false; }
}

function safeTail(filePath, lines = 20) {
  try {
    const text = fs.readFileSync(filePath, 'utf8');
    return text.split('\n').map((l) => safeLine(l, 240)).filter(Boolean).slice(-lines).join('\n');
  } catch { return '(log unavailable)'; }
}

function localHubLog() {
  try { return fs.readFileSync(path.join(logsDir, 'hub.log'), 'utf8'); } catch { return ''; }
}

async function remoteLog() {
  const r = await sshRun(`cat ${shq(path.posix.join(remoteDir, 'node.log'))} 2>/dev/null || true`, { timeoutMs: 15_000 });
  return r.stdout || '';
}

async function remoteState() {
  const r = await sshRun(`cat ${shq(path.posix.join(remoteDir, 'node-data', 'agents', state.agentId || '', 'state.json'))} 2>/dev/null || true`, { timeoutMs: 10_000 });
  try { return JSON.parse(r.stdout); } catch { return null; }
}

async function sshTestDir(p) {
  const r = await sshRun(`test -d ${shq(p)} && echo yes || true`, { timeoutMs: 10_000 });
  return /yes/.test(r.stdout);
}

async function sshStatMode(p) {
  const r = await sshRun(`stat -c '%a' ${shq(p)} 2>/dev/null || true`, { timeoutMs: 10_000 });
  return String(r.stdout).trim();
}

async function remoteFileExists(p) {
  const r = await sshRun(`test -f ${shq(p)} && echo yes || true`, { timeoutMs: 10_000 });
  return /yes/.test(r.stdout);
}

// ---------------------------------------------------------------------------
// Payload helpers (allocated lazily; all requests go to the local Mac hub)
// ---------------------------------------------------------------------------

function api() { return state.api; }

function viewOf(detail) {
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

async function getAgent(agentId = state.agentId) {
  return expectOk(await api().get(`/api/v1/agents/${agentId}`), `GET /api/v1/agents/${agentId}`);
}

async function getAgentView(agentId = state.agentId) {
  return viewOf(await getAgent(agentId));
}

async function getNodes() {
  return expectOk(await api().get('/api/v1/nodes'), 'GET /api/v1/nodes').nodes || [];
}

function runtimeIds(node) {
  const rts = node && node.capabilities ? node.capabilities.runtimes : null;
  return Array.isArray(rts) ? rts.map((r) => r.id) : [];
}

async function waitAgentReady(agentId, timeoutMs = opts.timeoutMs) {
  return waitFor(`agent ${agentId} idle with non-empty sessionId`, async () => {
    const d = await getAgent(agentId);
    const v = viewOf(d);
    return v.status === 'idle' && String(v.sessionId || '') ? d : null;
  }, { timeoutMs, intervalMs: 150 });
}

async function postBossText(roomId, text) {
  const r = await api().post(`/api/v1/rooms/${roomId}/messages`, { kind: 'text', text });
  const data = expectOk(r, 'POST /rooms/{id}/messages');
  return data.message || data;
}

async function listMessages(roomId) {
  const r = await api().get(`/api/v1/rooms/${roomId}/messages?afterSeq=0&limit=100`);
  return expectOk(r, 'GET /rooms/{id}/messages').messages || [];
}

function countReplies(messages, marker) {
  return messages.filter((m) => m.authorKind === 'leader'
    && String(m.text || '').includes(marker)
    && String(m.text || '').includes('收到:')).length;
}

async function waitReply(roomId, marker, { timeoutMs = opts.timeoutMs, settleMs = 900 } = {}) {
  await waitFor(`leader reply for marker "${marker}" (over tunnel)`, async () => {
    const msgs = await listMessages(roomId);
    return countReplies(msgs, marker) >= 1 ? msgs : null;
  }, { timeoutMs, intervalMs: 400 });
  await sleep(settleMs);
  const msgs = await listMessages(roomId);
  const count = countReplies(msgs, marker);
  checkEqual(count, 1, `reply exactly-once count for marker "${marker}" after settle`);
  return msgs.find((m) => m.authorKind === 'leader' && String(m.text || '').includes(marker)) || null;
}

async function waitTurnReplied(agentId, timeoutMs = 20_000) {
  return waitFor(`lastTurn.status=replied for ${agentId}`, async () => {
    const d = await getAgent(agentId);
    const v = viewOf(d);
    return v.lastTurn && v.lastTurn.status === 'replied' ? d : null;
  }, { timeoutMs, intervalMs: 200 });
}

function hubDbPath() { return path.join(runDir, 'hub-data', 'hub.db'); }

function deliveryRows(agentId) {
  const rows = sqliteRows(hubDbPath(), `SELECT * FROM deliveries WHERE agent_id=${sqlLit(agentId)} ORDER BY created_at ASC, rowid ASC`);
  return rows || [];
}

async function waitDeliveryApplied(agentId, messageId, label) {
  return waitFor(`${label}: delivery row applied (message ${messageId})`, async () => {
    const rows = sqliteRows(hubDbPath(),
      `SELECT * FROM deliveries WHERE agent_id=${sqlLit(agentId)} AND message_ids LIKE ${sqlLit(`%"${messageId}"%`)} ORDER BY created_at ASC, rowid ASC`);
    return rows && rows.length > 0 && rows.every((r) => r.status === 'applied') ? rows : null;
  }, { timeoutMs: opts.timeoutMs, intervalMs: 200 });
}

// ---------------------------------------------------------------------------
// Steps
// ---------------------------------------------------------------------------

const stepDefs = [
  {
    id: 'C1',
    title: '跨机环境 + SSH 反向同端口隧道 + 远程 Linux Node join/run → Mac Hub online（F1）',
    async run({ ev }) {
      // -- local host facts
      const localUname = (await runCapture('uname', ['-a'], { timeoutMs: 10_000 })).stdout.trim();
      state.localInfo = { hostname: os.hostname(), uname: localUname, platform: process.platform, arch: process.arch, node: process.version };
      // -- remote host facts
      const info = await sshRun('hostname; uname -a; cat /etc/os-release 2>/dev/null | head -2 | tr "\\n" " "; echo; echo NODEV=$(/root/.local/share/fnm/aliases/default/bin/node --version 2>/dev/null || true)', { timeoutMs: 20_000 });
      if (info.code !== 0) throw new CheckError(`ssh ${opts.sshHost} failed: ${short(info.stderr || info.stdout, 300)}`);
      const infoLines = info.stdout.split('\n').map((l) => l.trim()).filter(Boolean);
      const remoteHost = infoLines[0] || '';
      const remoteUname = infoLines.find((l) => l.startsWith('Linux ')) || '';
      const remoteOs = infoLines.find((l) => l.startsWith('NAME=')) || '';
      const remoteNodeVer = (infoLines.find((l) => l.startsWith('NODEV=')) || '').replace('NODEV=', '');
      state.remoteInfo = { hostname: remoteHost, uname: remoteUname, os: remoteOs, node: remoteNodeVer };
      check(remoteHost && remoteUname, `could not parse remote host facts: ${short(info.stdout, 200)}`);
      check(localUname.includes('Darwin'), `local uname is not Darwin: ${short(localUname, 120)}`);
      check(remoteUname.includes('Linux'), `remote uname is not Linux: ${short(remoteUname, 120)}`);
      check(localUname !== remoteUname, 'local and remote uname unexpectedly identical');
      check(os.hostname() !== remoteHost, 'local and remote hostname unexpectedly identical');
      ev(`local: hostname=${os.hostname()} platform=${process.platform}/${process.arch} uname="${short(localUname, 110)}"`);
      ev(`remote(${opts.sshHost}): hostname=${remoteHost} ${short(remoteUname, 90)}; ${remoteOs}; node=${remoteNodeVer}`);
      ev(`cross-host identity: different hostname + Darwin vs Linux confirmed`);

      // -- binaries: current source builds (or explicit --*-bin)
      ev(`binaries: hub sha256=${sha16(state.hubBin)}; linux node sha256=${sha16(state.nodeBin)} (${state.build.linuxFile || 'ELF x86-64'})`);

      // -- hub local health + tunnel already verified in setup; re-read for evidence
      const remoteHealth = state.remoteHealth;
      checkEqual(remoteHealth.started_at, state.localHealth.started_at, 'remote-visible hub health started_at must equal local hub');
      checkEqual(remoteHealth.version, state.localHealth.version, 'remote-visible hub health version must equal local hub');
      ev(`tunnel proof: remote curl 127.0.0.1:${state.port}/api/v1/health → started_at=${remoteHealth.started_at} version=${remoteHealth.version} (same as local hub)`);

      // -- remote dir + upload binary + join + run
      const mk = await sshRun(`mkdir -p ${shq(path.posix.join(remoteDir, 'node-data'))} ${shq(path.posix.join(remoteDir, 'workspace'))} && test ! -e ${shq(path.posix.join(remoteDir, 'node-data', 'node.json'))} && echo ready`, { timeoutMs: 15_000 });
      if (mk.code !== 0) throw new CheckError(`remote dir create/precheck failed: ${short(mk.stderr || mk.stdout, 300)}`);
      await scpUpload(state.nodeBin, path.posix.join(remoteDir, 'agent-groups-linux'));
      const ch = await sshRun(`chmod +x ${shq(path.posix.join(remoteDir, 'agent-groups-linux'))} && echo ok`, { timeoutMs: 15_000 });
      check(ch.code === 0, 'remote chmod failed');

      const issued = expectOk(await api().post('/api/v1/nodes/join-token', {}), 'POST /api/v1/nodes/join-token');
      const joinToken = issued.token;
      check(joinToken, 'join token missing');
      const nodeName = `verify-cross-linux-${stamp}`;
      const joinCmd = `cd ${shq(remoteDir)}; AG_E2E_FAKE_RUNTIME=1 AG_FAKE_REPLY_TEMPLATE='' AG_NODE_IDLE_TTL_MS=${Number(opts.idleTtlMs)} ./agent-groups-linux node join --hub http://127.0.0.1:${state.port} --token ${shq(joinToken)} --name ${shq(nodeName)} --data-dir ${shq(path.posix.join(remoteDir, 'node-data'))} --workspace-root ${shq(path.posix.join(remoteDir, 'workspace'))}`;
      const join = await sshRun(joinCmd, { timeoutMs: 40_000 });
      if (join.code !== 0) throw new CheckError(`remote node join failed: ${short(sanitize(join.stderr || join.stdout), 300)}`);
      const cfgRaw = await sshRun(`cat ${shq(path.posix.join(remoteDir, 'node-data', 'node.json'))}`, { timeoutMs: 10_000 });
      let cfg;
      try { cfg = JSON.parse(cfgRaw.stdout); } catch { throw new CheckError('remote node.json unreadable'); }
      state.remoteNodeId = cfg.nodeId;
      state.remoteCfg = { nodeId: cfg.nodeId, name: cfg.name, hubUrl: cfg.hubUrl, workspaceRoot: cfg.workspaceRoot, hasToken: Boolean(cfg.token) };
      check(cfg.nodeId, 'remote node.json has no nodeId');
      checkEqual(cfg.hubUrl, `http://127.0.0.1:${state.port}`, 'remote node.json hubUrl (must be the tunnel loopback URL)');
      checkEqual(cfg.workspaceRoot, path.posix.join(remoteDir, 'workspace'), 'remote node.json workspaceRoot');
      ev(`remote node.json: nodeId=${cfg.nodeId} name="${cfg.name}" hubUrl=${cfg.hubUrl} workspaceRoot=${cfg.workspaceRoot} (token present, not printed)`);

      await startRemoteNode();
      const remoteNode = await waitFor(`remote node ${cfg.nodeId} online in Mac Hub`, async () => {
        const n = (await getNodes()).find((x) => x.id === cfg.nodeId);
        return n && n.status === 'online' ? n : null;
      }, { timeoutMs: 30_000, intervalMs: 300 });
      state.remoteNode = remoteNode;
      checkEqual(remoteNode.platform, 'linux', 'remote node platform must be linux');
      checkEqual(remoteNode.arch, 'amd64', 'remote node arch must be amd64');
      check(runtimeIds(remoteNode).includes('fake'), `remote node capabilities missing fake: [${runtimeIds(remoteNode).join(', ')}]`);
      check(remoteNode.name === nodeName, `remote node name mismatch: ${remoteNode.name}`);
      ev(`Mac Hub /api/v1/nodes: remote node ${remoteNode.id} "${remoteNode.name}" status=online platform=${remoteNode.platform}/${remoteNode.arch} version=${remoteNode.version} runtimes=[${runtimeIds(remoteNode).join(', ')}]`);

      // local auto node contrast (must exist, darwin, distinct id; no fake)
      const allNodes = await getNodes();
      state.nodes = allNodes;
      if (state.localNode) {
        check(state.localNode.id !== remoteNode.id, 'local auto node id must differ from remote node id');
        checkEqual(state.localNode.platform, 'darwin', 'local auto node platform should be darwin');
        check(!runtimeIds(state.localNode).includes('fake'), 'local Mac node must not advertise fake (fake is remote-node only)');
        ev(`Mac local auto node ${state.localNode.id} "${state.localNode.name}" platform=${state.localNode.platform}/${state.localNode.arch} online; no fake runtime; distinct from remote node`);
      } else {
        ev('note: local auto node not observed; cross-machine assertions rely on remote node platform/host facts');
      }

      // remote node log proof (WSS connected to tunnel)
      const nlog = await remoteLog();
      check(/node websocket connected/i.test(nlog), `remote node.log missing "node websocket connected": ${short(nlog, 300)}`);
      ev(`remote node.log: "node websocket connected" recorded (node ${cfg.nodeId})`);
      const hlog = localHubLog();
      check(new RegExp(`node websocket connected[^\\n]*${escapeRegExp(cfg.nodeId)}`).test(hlog), 'hub.log missing remote node websocket connected');
      ev(`hub.log: "node websocket connected" for remote node ${cfg.nodeId}`);

      // old /tmp/ag-s4 process snapshot (untouched) — for evidence only
      state.oldProcsBefore = await sshRun("ps -eo pid=,etime=,args= | grep 'agent-groups node run' | grep -v 'ag-cross-' | grep -v grep || true", { timeoutMs: 15_000 });
    },
  },
  {
    id: 'C2',
    title: '远端 leader 放置/start → Node 实际执行 → boss 消息经 Hub 投递给远端 fake → MCP 经隧道回 Hub → 回复落库 + delivery applied（F2/F4/F11）',
    async run({ ev }) {
      check(state.remoteNode, 'C1 prerequisite missing: remote node');
      const remoteId = state.remoteNodeId;
      const created = await api().post('/api/v1/agents', { name: 'verify-cross-leader', runtime: 'fake', nodeId: remoteId });
      const data = expectOk(created, 'POST /api/v1/agents (leader on remote node)');
      state.agentId = data.agent.id;
      state.roomId = data.roomId;
      checkEqual(data.agent.nodeId, remoteId, 'leader placement nodeId must be remote node');
      check(state.roomId, 'create leader missing roomId');
      ev(`leader ${state.agentId} created with nodeId=${remoteId} (explicit remote placement); room=${state.roomId}`);

      expectOk(await api().post(`/api/v1/agents/${state.agentId}/start`, {}), 'POST /api/v1/agents/{id}/start (remote node)');
      const ready = await waitAgentReady(state.agentId, opts.timeoutMs);
      const rv = viewOf(ready);
      state.sessionId = String(rv.sessionId || '');
      check(state.sessionId, 'leader start did not expose a sessionId');
      check(rv.nodeStatus === 'online', `leader nodeStatus projection should be online, got ${rv.nodeStatus || '(empty)'}`);
      if (rv.nodeName) checkEqual(rv.nodeName, state.remoteNode.name, 'leader nodeName projection must equal remote node name');
      ev(`start → status=${rv.status} processState=${rv.processState || '-'} sessionState=${rv.sessionState || '-'} sessionId=${state.sessionId} nodeStatus=${rv.nodeStatus || '-'} nodeName=${rv.nodeName || '-'}`);

      // remote-side evidence: workspace dir + state.json (session) + no token
      const remoteWorkspace = path.posix.join(remoteDir, 'workspace', state.agentId);
      const remoteStatePath = path.posix.join(remoteDir, 'node-data', 'agents', state.agentId, 'state.json');
      await waitFor('remote workspace dir (ssh test -d)', async () => (await sshTestDir(remoteWorkspace)) ? true : null, { timeoutMs: 20_000, intervalMs: 400 });
      const st = await waitFor('remote state.json for agent', async () => {
        const s = await remoteState();
        return s && s.agentId === state.agentId ? s : null;
      }, { timeoutMs: 20_000, intervalMs: 400 });
      checkEqual(String(st.sessionId || ''), state.sessionId, 'remote state.json sessionId');
      check(st.processState === 'active' || st.processState === 'sleeping', `remote state.json processState=${st.processState}`);
      const stRaw = JSON.stringify(st);
      check(!stRaw.includes(state.token), 'remote state.json must not contain the boss token');
      check(!/AG_AGENT_TOKEN|token["']?\s*[:=]/i.test(stRaw), 'remote state.json must not contain any token field');
      const stMode = await sshStatMode(remoteStatePath);
      checkEqual(stMode, '600', 'remote state.json mode');
      ev(`remote node evidence: workspace ${remoteWorkspace} exists; state.json {processState:${st.processState}, sessionId:${st.sessionId}, lastAppliedSeq:${st.lastAppliedSeq || 0}} mode=0600 (no token)`);

      // hub/local boundary: no runtime/workspace dirs on Mac side for this agent
      check(!fs.existsSync(path.join(runDir, 'hub-data', 'agents', state.agentId)), 'hub has a per-agent runtime dir for a remote agent');
      check(fs.existsSync(path.join(runDir, 'hub-data', 'agents', `${state.agentId}.json`)), 'hub agents/<id>.json token file missing');
      check(!fs.existsSync(path.join(runDir, 'hub-data-node', 'agents', state.agentId)), 'local Mac auto node has the remote agent runtime dir');
      check(!fs.existsSync(path.join(runDir, 'local-ws', state.agentId)), 'local Mac workspace has the remote agent dir');
      ev(`hub/local boundary: hub agents/${state.agentId} dir absent (only ${state.agentId}.json token file); local-node agents dir absent; local-ws absent`);

      // boss → hub → tunnel → remote node → fake runtime → MCP over tunnel → hub room
      const marker1 = `CROSS-${stamp}-m1`;
      state.markers.m1 = marker1;
      const sent1 = await postBossText(state.roomId, marker1);
      state.messages.m1 = sent1;
      const t0 = Date.now();
      const reply1 = await waitReply(state.roomId, marker1);
      const replyMs = Date.now() - t0;
      const replied = await waitTurnReplied(state.agentId, 20_000);
      const dlv1 = await waitDeliveryApplied(state.agentId, sent1.id, 'marker1');
      checkEqual(String(dlv1[0].applied_mode || ''), 'followup', 'marker1 delivery applied_mode');
      ev(`boss message "${marker1}" (seq=${sent1.seq}) → remote fake reply seq=${reply1.seq} in ${replyMs}ms → lastTurn=${viewOf(replied).lastTurn && viewOf(replied).lastTurn.status}; delivery seq=${dlv1[0].seq} status=${dlv1[0].status}/${dlv1[0].applied_mode} (message_id matched)`);

      const after1 = await getAgentView(state.agentId);
      checkEqual(String(after1.sessionId || ''), state.sessionId, 'sessionId changed after first turn');
      check(after1.status !== 'error' && after1.status !== 'stopped', `agent status after reply=${after1.status}`);
      check(after1.nodeStatus === 'online', 'nodeStatus projection not online after reply');
      ev(`post-reply projection: status=${after1.status} processState=${after1.processState || '-'} sessionState=${after1.sessionState || '-'} sessionId=${after1.sessionId} nodeStatus=${after1.nodeStatus}`);

      // remote node log: agent started with sessionId + reply was from this remote process
      const nlog = await remoteLog();
      const startRe = new RegExp(`agent started[^\\n]*agentId=${escapeRegExp(state.agentId)}[^\\n]*sessionId=${escapeRegExp(state.sessionId)}`);
      check(startRe.test(nlog), `remote node.log missing "agent started" for agent/session: ${short(nlog, 400)}`);
      const startLines = nlog.split('\n').filter((l) => l.includes(`agentId=${state.agentId}`)).slice(-6).map((l) => safeLine(l, 220));
      ev(`remote node.log excerpt: ${startLines.join(' | ') || '(none)'}`);
    },
  },
  {
    id: 'C3',
    title: '跨机 stop → 重启同 session → 再投递回复（F4）',
    async run({ ev }) {
      check(state.agentId, 'C2 prerequisite missing: agent');
      const t0 = Date.now();
      const stopResp = await api().post(`/api/v1/agents/${state.agentId}/stop`, {});
      const stopMs = Date.now() - t0;
      const stopData = expectOk(stopResp, 'POST /api/v1/agents/{id}/stop (remote node)');
      checkEqual(stopData.agent.status, 'stopped', 'stop response agent status');
      const stopped = await waitFor('agent status=stopped + processState=stopped', async () => {
        const d = await getAgent(state.agentId);
        const v = viewOf(d);
        return v.status === 'stopped' && v.processState === 'stopped' ? d : null;
      }, { timeoutMs: 15_000, intervalMs: 150 });
      const sv = viewOf(stopped);
      check(stopMs < 8000, `stop over tunnel took ${stopMs}ms (node stop ack timeout is 15s)`);
      checkEqual(String(sv.sessionId || ''), state.sessionId, 'stop must keep the sessionId');
      checkEqual(sv.sessionState, 'resumable', 'sessionState for stopped agent with session');
      checkEqual(sv.nodeStatus, 'online', 'remote node status while stopped');
      await waitFor('remote state.json stopped', async () => {
        const s = await remoteState();
        return s && s.processState === 'stopped' ? s : null;
      }, { timeoutMs: 10_000, intervalMs: 400 });
      ev(`remote stop → HTTP 200 in ${stopMs}ms; status=stopped processState=stopped sessionState=${sv.sessionState} sessionId kept=${sv.sessionId}; remote state.json=stopped; nodeStatus=${sv.nodeStatus}`);

      const startResp = await api().post(`/api/v1/agents/${state.agentId}/start`, {});
      expectOk(startResp, 'POST /api/v1/agents/{id}/start (restart on remote node)');
      const ready2 = await waitAgentReady(state.agentId, opts.timeoutMs);
      const r2 = viewOf(ready2);
      checkEqual(String(r2.sessionId || ''), state.sessionId, 'restart must reuse the same sessionId');
      ev(`restart after stop → status=${r2.status} processState=${r2.processState || '-'} sessionId=${r2.sessionId} (unchanged) nodeStatus=${r2.nodeStatus || '-'}`);

      const marker2 = `CROSS-${stamp}-m2`;
      state.markers.m2 = marker2;
      const sent2 = await postBossText(state.roomId, marker2);
      state.messages.m2 = sent2;
      const t1 = Date.now();
      const reply2 = await waitReply(state.roomId, marker2);
      const reply2Ms = Date.now() - t1;
      await waitTurnReplied(state.agentId, 20_000);
      const dlv2 = await waitDeliveryApplied(state.agentId, sent2.id, 'marker2');
      checkEqual(String(dlv2[0].applied_mode || ''), 'followup', 'marker2 delivery applied_mode');
      const after2 = await getAgentView(state.agentId);
      checkEqual(String(after2.sessionId || ''), state.sessionId, 'sessionId changed across stop/restart');
      ev(`restart → boss "${marker2}" (seq=${sent2.seq}) → reply seq=${reply2.seq} in ${reply2Ms}ms; delivery seq=${dlv2[0].seq} applied; lastTurn=${after2.lastTurn && after2.lastTurn.status}; sessionId unchanged=${state.sessionId}`);

      const nlog = await remoteLog();
      check(new RegExp(`agent stopped[^\\n]*agentId=${escapeRegExp(state.agentId)}`).test(nlog), 'remote node.log missing "agent stopped"');
      const startedCount = (nlog.match(new RegExp(`agent started[^\\n]*agentId=${escapeRegExp(state.agentId)}`, 'g')) || []).length;
      check(startedCount >= 2, `remote node.log expected >=2 "agent started" (initial + restart), got ${startedCount}`);
      ev(`remote node.log: "agent stopped" recorded; "agent started" count=${startedCount} (initial + restart)`);
    },
  },
  {
    id: 'C4',
    title: '跨机 idle sleep → 消息自动唤醒同 session → 回复（F5）',
    async run({ ev }) {
      check(state.agentId, 'C3 prerequisite missing: agent');
      // After the restart reply the remote node re-arms its idle timer (1500ms).
      const sleeping = await waitFor('cross-machine processState=sleeping (idle TTL)', async () => {
        const d = await getAgent(state.agentId);
        const v = viewOf(d);
        return v.processState === 'sleeping' ? d : null;
      }, { timeoutMs: Math.max(opts.timeoutMs, 20_000), intervalMs: 200 });
      const sv = viewOf(sleeping);
      checkEqual(sv.status, 'idle', 'sleeping agent user-visible status must stay idle');
      checkEqual(sv.sessionState, 'resumable', 'sessionState sleeping+session');
      checkEqual(String(sv.sessionId || ''), state.sessionId, 'sessionId stable while sleeping');
      const st = await waitFor('remote state.json sleeping', async () => {
        const s = await remoteState();
        return s && s.processState === 'sleeping' ? s : null;
      }, { timeoutMs: 10_000, intervalMs: 400 });
      checkEqual(String(st.sessionId || ''), state.sessionId, 'remote state.json sessionId while sleeping');
      let nlog = await remoteLog();
      check(new RegExp(`agent idle sleeping[^\\n]*agentId=${escapeRegExp(state.agentId)}`).test(nlog), 'remote node.log missing "agent idle sleeping"');
      ev(`idle TTL(${opts.idleTtlMs}ms) → processState=sleeping, status=idle, sessionState=resumable, sessionId=${state.sessionId}; remote state.json sleeping (same session)`);
      ev(`remote node.log: "agent idle sleeping" recorded`);

      const marker3 = `CROSS-${stamp}-m3`;
      state.markers.m3 = marker3;
      const sent3 = await postBossText(state.roomId, marker3);
      state.messages.m3 = sent3;
      const t0 = Date.now();
      const reply3 = await waitReply(state.roomId, marker3);
      const replyMs = Date.now() - t0;
      await waitTurnReplied(state.agentId, 20_000);
      const dlv3 = await waitDeliveryApplied(state.agentId, sent3.id, 'marker3');
      checkEqual(String(dlv3[0].applied_mode || ''), 'followup', 'marker3 delivery applied_mode');
      const after = await getAgentView(state.agentId);
      checkEqual(String(after.sessionId || ''), state.sessionId, 'sessionId changed across sleep→wake');
      check(after.processState === 'active' || after.processState === 'sleeping', `post-wake processState=${after.processState}`);
      check(after.status !== 'stopped', 'sleep→wake must not flip status to stopped');
      ev(`boss message "${marker3}" (seq=${sent3.seq}) while sleeping → auto-wake + reply seq=${reply3.seq} in ${replyMs}ms; delivery seq=${dlv3[0].seq} applied; sessionId unchanged=${state.sessionId}; lastTurn=${after.lastTurn && after.lastTurn.status}`);

      // wake evidence may be hub pre-wake (hub.log auto-woke) or node-internal wake
      nlog = await remoteLog();
      const nodeWakeRe = new RegExp(`agent woken from idle sleep[^\\n]*agentId=${escapeRegExp(state.agentId)}[^\\n]*sessionId=${escapeRegExp(state.sessionId)}`);
      const hlog = localHubLog();
      const hubWakeRe = new RegExp(`agent auto-woke for delivery[^\\n]*(?:"agentId":"${escapeRegExp(state.agentId)}"|agentId=${escapeRegExp(state.agentId)})[^\\n]*(?:"sessionId":"${escapeRegExp(state.sessionId)}"|sessionId=${escapeRegExp(state.sessionId)})`);
      check(nodeWakeRe.test(nlog) || hubWakeRe.test(hlog), 'no wake evidence in remote node.log ("agent woken from idle sleep") or hub.log ("agent auto-woke for delivery")');
      ev(`wake evidence: node internal wake logs=${(nlog.match(nodeWakeRe) || []).length}, hub auto-wake logs=${(hlog.match(hubWakeRe) || []).length}; remote node.log excerpt: ${safeLine((nlog.split('\n').filter((l) => l.includes(state.agentId)).slice(-5)).join(' | '), 260)}`);
    },
  },
  {
    id: 'C5',
    title: '跨机 revoke 远端 Node：hub.node.revoked → 进程退出、agent stopped/session 保留、revoked token 重连 401（F9）',
    async run({ ev }) {
      check(state.remoteNodeId, 'C1 prerequisite missing: remote node id');
      check(state.agentId, 'C2 prerequisite missing: agent');
      const before = await remoteNodePids();
      check(before.length >= 1, 'remote node process not running before revoke');
      expectOk(await api().request('DELETE', `/api/v1/nodes/${state.remoteNodeId}`), 'DELETE /api/v1/nodes/{remoteId}');
      const node = await waitFor('remote node status revoked in Mac Hub', async () => {
        const r = await api().get(`/api/v1/nodes/${state.remoteNodeId}`);
        return r.status === 200 && r.data && r.data.node && r.data.node.status === 'revoked' ? r.data.node : null;
      }, { timeoutMs: 15_000, intervalMs: 200 });
      ev(`DELETE /api/v1/nodes/${state.remoteNodeId} → hub node status=${node.status}`);

      await waitFor('remote node process exits after hub.node.revoked', async () => {
        const pids = await remoteNodePids();
        return pids.length === 0 ? true : null;
      }, { timeoutMs: 20_000, intervalMs: 400 });
      const nlog = await remoteLog();
      check(/node revoked by hub; stopped/i.test(nlog), `remote node.log missing "node revoked by hub; stopped": ${short(nlog, 300)}`);
      ev('remote node process exited after hub.node.revoked; remote node.log: "node revoked by hub; stopped"');

      const stopped = await waitFor('revoked remote agent → stopped', async () => {
        const d = await getAgent(state.agentId);
        return viewOf(d).status === 'stopped' ? d : null;
      }, { timeoutMs: 15_000, intervalMs: 200 });
      const sv = viewOf(stopped);
      checkEqual(String(sv.sessionId || ''), state.sessionId, 'revoked agent must keep its sessionId');
      checkEqual(sv.processState, 'stopped', 'revoked agent processState');
      checkEqual(sv.sessionState, 'resumable', 'revoked agent sessionState');
      ev(`agent ${state.agentId} on revoked node → status=stopped processState=${sv.processState} sessionState=${sv.sessionState} sessionId kept=${sv.sessionId}`);

      // revoked node token cannot reconnect: `node run` on the old data dir fails auth
      const rerun = await sshRun(`cd ${shq(remoteDir)}; AG_E2E_FAKE_RUNTIME=1 AG_FAKE_REPLY_TEMPLATE='' ./agent-groups-linux node run --data-dir ${shq(path.posix.join(remoteDir, 'node-data'))} 2>&1`, { timeoutMs: 40_000 });
      const rerunOut = sanitize(rerun.stdout || '');
      check(rerun.code !== 0, `revoked node rerun should fail, got exit 0: ${short(rerunOut, 260)}`);
      check(/401|unauthorized|invalid node token/i.test(rerunOut), `revoked node rerun output lacks 401/invalid token: ${short(rerunOut, 260)}`);
      await waitFor('revoked node rerun process gone', async () => {
        const pids = await remoteNodePids();
        return pids.length === 0 ? true : null;
      }, { timeoutMs: 10_000, intervalMs: 400 });
      ev(`revoked node cannot reconnect: old-data-dir "node run" exited code=${rerun.code} (${short(rerunOut.replace(/\s+/g, ' '), 180)})`);

      // hub revoke reconcile logs (safe excerpt)
      const hlog = localHubLog();
      const revokeLines = hlog.split('\n').filter((l) => /revoke reconcile|revok/i.test(l)).slice(-6).map((l) => safeLine(l, 220));
      ev(`hub.log revoke excerpt: ${revokeLines.join(' | ') || '(none matched)'}`);
    },
  },
];

// ---------------------------------------------------------------------------
// Build + startup (before steps)
// ---------------------------------------------------------------------------

function sha16File(p) { return sha16(p); }

async function buildBinaries() {
  const ev = [];
  if (opts.hubBin) {
    const p = path.resolve(opts.hubBin);
    if (!fs.existsSync(p)) throw new CheckError(`--hub-bin not found: ${p}`);
    state.hubBin = p;
    ev.push(`hub binary: ${p} (--hub-bin, sha256=${sha16File(p)})`);
  } else {
    const out = path.join(runDir, 'bin', 'agent-groups-darwin');
    fs.mkdirSync(path.dirname(out), { recursive: true });
    const env = { ...process.env };
    delete env.GOOS; delete env.GOARCH; delete env.CGO_ENABLED;
    const r = await runCapture('go', ['build', '-ldflags', '-X main.version=0.1.0-cross', '-o', out, './cmd/agent-groups'], { env, timeoutMs: 240_000, logPath: path.join(logsDir, 'build-hub.log') });
    if (r.code !== 0) throw new CheckError(`local hub build failed (exit ${r.code}):\n${safeTail(path.join(logsDir, 'build-hub.log'), 20)}`);
    state.hubBin = out;
    state.build.hubBuilt = true;
    ev.push(`local hub built from current source: ${out} sha256=${sha16File(out)}`);
  }
  if (opts.nodeBin) {
    const p = path.resolve(opts.nodeBin);
    if (!fs.existsSync(p)) throw new CheckError(`--node-bin not found: ${p}`);
    state.nodeBin = p;
    ev.push(`linux node binary: ${p} (--node-bin, sha256=${sha16File(p)})`);
  } else {
    const out = path.join(runDir, 'bin', 'agent-groups-linux');
    fs.mkdirSync(path.dirname(out), { recursive: true });
    const env = { ...process.env, GOOS: 'linux', GOARCH: 'amd64', CGO_ENABLED: '0' };
    const r = await runCapture('go', ['build', '-ldflags', '-X main.version=0.1.0-cross', '-o', out, './cmd/agent-groups'], { env, timeoutMs: 240_000, logPath: path.join(logsDir, 'build-node.log') });
    if (r.code !== 0) throw new CheckError(`linux node cross-build failed (exit ${r.code}):\n${safeTail(path.join(logsDir, 'build-node.log'), 20)}`);
    state.nodeBin = out;
    state.build.linuxBuilt = true;
    ev.push(`linux/amd64 node cross-built from current source: ${out} sha256=${sha16File(out)}`);
  }
  const f = await runCapture('file', [state.nodeBin], { timeoutMs: 10_000 });
  state.build.linuxFile = f.stdout.trim().replace(/^.*?: /, '');
  check(/ELF 64-bit.*x86-64/.test(state.build.linuxFile), `node binary is not an x86-64 ELF: ${state.build.linuxFile}`);
  state.build.note = ev.join('; ');
  return ev;
}

// ---------------------------------------------------------------------------
// Report + main
// ---------------------------------------------------------------------------

function writeReport(report) {
  const json = JSON.stringify(report, null, 2);
  try { fs.writeFileSync(path.join(runDir, 'report.json'), json); } catch { /* ignore */ }
  if (opts.report) {
    const t = path.resolve(opts.report);
    fs.mkdirSync(path.dirname(t), { recursive: true });
    fs.writeFileSync(t, json);
  }
}

function printDiagnostics() {
  say('\n--- diagnostics (sanitized tails) ---');
  say(`hub.log:\n${safeTail(path.join(logsDir, 'hub.log'), 20) || '(empty)'}`);
  say(`tunnel.log:\n${safeTail(path.join(logsDir, 'tunnel.log'), 10) || '(empty)'}`);
  try {
    const nlog = fs.existsSync(path.join(logsDir, 'remote-node.log')) ? fs.readFileSync(path.join(logsDir, 'remote-node.log'), 'utf8') : '';
    if (nlog) say(`remote node.log:\n${nlog.split('\n').map((l) => safeLine(l, 240)).filter(Boolean).slice(-20).join('\n')}`);
  } catch { /* ignore */ }
}

async function main() {
  const startedAt = new Date().toISOString();
  const startedMs = Date.now();
  say('M6.7 cross-machine acceptance: Mac Hub ↔ remote Linux Node over SSH reverse tunnel');
  say(`repo: ${repoRoot}`);
  say(`run:  ${runDir}`);
  say(`remote dir: ${remoteDir} (${opts.sshHost})`);
  say(`port: ${opts.port || 'auto (30000–39999)'}  timeout: ${opts.timeoutMs / 1000}s  remote idle TTL: ${opts.idleTtlMs}ms`);

  let setupError = null;
  let buildEvidence = [];
  try {
    buildEvidence = await buildBinaries();
    for (const line of buildEvidence) say(`build: ${line}`);
    await startHub(state.hubBin);
    await waitLocalAutoNode();
    await startTunnel();
    // initial remote node dir cleanup is guarded: remoteDir must be unique/new
    const pre = await sshRun(`if [ -e ${shq(remoteDir)} ]; then echo exists; else echo absent; fi`, { timeoutMs: 10_000 });
    if (pre.stdout.trim() !== 'absent') throw new CheckError(`remote dir already exists (refusing to touch): ${remoteDir}`);
    const mk = await sshRun(`mkdir -p ${shq(remoteDir)} && echo ok`, { timeoutMs: 15_000 });
    if (mk.code !== 0) throw new CheckError(`cannot create remote dir: ${short(mk.stderr, 200)}`);
  } catch (err) {
    setupError = err;
    warn(`\nSETUP FAILED: ${err.message}`);
    printDiagnostics();
  }

  const results = [];
  if (!setupError) {
    for (const def of stepDefs) {
      const evidence = [];
      const ev = (line) => {
        evidence.push(line);
        if (opts.verbose) say(`  [${def.id}] ${line}`);
      };
      say(`┌─ ${def.id}: ${def.title}`);
      const t0 = Date.now();
      try {
        await def.run({ ev });
        results.push({ id: def.id, title: def.title, status: 'PASS', durationMs: Date.now() - t0, evidence });
        say(`└─ ${def.id} PASS (${Date.now() - t0}ms)`);
      } catch (err) {
        const isCheck = err instanceof CheckError;
        results.push({
          id: def.id, title: def.title, status: 'FAIL', durationMs: Date.now() - t0, evidence,
          error: err.message, errorKind: isCheck ? 'acceptance/contract' : 'harness/environment',
        });
        say(`└─ ${def.id} FAIL (${Date.now() - t0}ms): ${err.message}`);
        try { fs.appendFileSync(path.join(logsDir, 'remote-node.log'), await remoteLog()); } catch { /* ignore */ }
        printDiagnostics();
      }
      say('');
    }
  }

  // Best-effort snapshot of old /tmp/ag-s4 processes AFTER our run (untouched check).
  try {
    state.oldProcsAfter = await sshRun("ps -eo pid=,etime=,args= | grep 'agent-groups node run' | grep -v 'ag-cross-' | grep -v grep || true", { timeoutMs: 15_000 });
  } catch { /* ignore */ }

  const cleanup = await cleanupAll();
  const passed = results.filter((r) => r.status === 'PASS').length;
  const failed = results.filter((r) => r.status === 'FAIL').length;
  const ok = !setupError && failed === 0 && results.length === stepDefs.length;

  // ----- summary ----------------------------------------------------------
  say('════════════════════════════════════════════════════════════════════');
  say('SUMMARY');
  say(`hub:    ${state.base || '(not started)'}  data: ${path.join(runDir, 'hub-data')}`);
  say(`remote: ${opts.sshHost} ${remoteDir}  node=${state.remoteNodeId || '-'}  platform=${state.remoteNode ? `${state.remoteNode.platform}/${state.remoteNode.arch}` : '-'}`);
  say(`local:  ${os.hostname()} (${process.platform}/${process.arch}); auto local node=${state.localNodeId || '(not observed)'}`);
  if (setupError) say(`SETUP FAILED: ${setupError.message}`);
  say('');
  if (results.length) {
    say('STEP  RESULT  TIME   TITLE');
    for (const r of results) say(`${r.id.padEnd(5)} ${r.status.padEnd(6)} ${String(Math.round(r.durationMs)).padStart(5)}ms  ${r.title}`);
    say('');
    for (const r of results) {
      say(`--- ${r.id} ${r.status} — ${r.title}`);
      for (const e of r.evidence) say(`  • ${e}`);
      if (r.error) say(`  ✗ ${r.error}`);
      say('');
    }
  }
  say(`cleanup: ${cleanup.notes.join('; ') || 'no live processes to stop'}`);
  say(`leftover local processes: ${cleanup.remainingLocal.length ? cleanup.remainingLocal.map((p) => `${p.pid} ${safeLine(p.command, 80)}`).join(' | ') : 'none'}`);
  say(`leftover remote node processes: ${cleanup.remainingRemote.length ? cleanup.remainingRemote.join(' | ') : 'none'}`);
  say(`RESULT: ${ok ? 'ALL PASS' : setupError ? 'SETUP FAILED' : `${failed} FAILED / ${passed} PASSED`} (${((Date.now() - startedMs) / 1000).toFixed(1)}s)`);

  const keepDir = opts.keep || !ok || cleanup.remainingLocal.length > 0;
  const report = {
    ok, phase: setupError ? 'setup' : 'steps', startedAt, finishedAt: new Date().toISOString(),
    runDir, remoteDir, sshHost: opts.sshHost, port: state.port, idleTtlMs: opts.idleTtlMs,
    local: state.localInfo, remote: state.remoteInfo,
    localNodeId: state.localNodeId || '',
    nodes: { local: state.localNode || null, remote: state.remoteNode || null },
    agentId: state.agentId || '', roomId: state.roomId || '', sessionId: state.sessionId || '',
    markers: state.markers, build: state.build, tunnel: { port: state.port, localHealth: state.localHealth || null, remoteHealth: state.remoteHealth || null },
    oldAgS4Procs: { before: state.oldProcsBefore || '', after: state.oldProcsAfter || '' },
    steps: results, setupError: setupError ? setupError.message : null, cleanup, kept: keepDir,
  };
  writeReport(report);
  if (!keepDir) {
    // Successful run: remove our own temp dirs only (both are unique ag-cross-*)
    try {
      const abs = path.resolve(runDir);
      if (abs.startsWith(path.resolve(TMP_BASE) + path.sep) && path.basename(abs).startsWith('ag-cross-')) fs.rmSync(abs, { recursive: true, force: true });
    } catch { /* ignore */ }
    try {
      if (remoteDir.startsWith('/tmp/ag-cross-')) await sshRun(`rm -rf ${shq(remoteDir)}`, { timeoutMs: 15_000 });
    } catch { /* ignore */ }
    say('temp dirs removed (success; use --keep to retain them)');
    if (opts.report) say(`report: ${path.resolve(opts.report)}`);
  } else {
    say(`run dir kept for evidence: ${runDir}`);
    say(`remote dir kept for evidence: ${remoteDir}`);
    if (opts.report) say(`report: ${path.resolve(opts.report)}`);
  }
  if (setupError) return 2;
  return failed === 0 ? 0 : 1;
}

main()
  .then((code) => { process.exitCode = code; })
  .catch(async (err) => {
    warn(`\nHARNESS ERROR: ${err && err.stack ? err.stack : err}`);
    try {
      const c = await cleanupAll();
      warn(`cleanup notes: ${c.notes.join('; ')}`);
    } catch { /* best effort */ }
    warn(`run dir kept: ${runDir}; remote dir: ${remoteDir}`);
    process.exitCode = 2;
  });
